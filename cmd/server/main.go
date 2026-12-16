// Command server runs the chess robot as an HTTP/JSON service.
//
// On start it opens the serial link to the Marlin board (unless --dry-run),
// launches a Stockfish process for analysis (unless --no-engine) and serves a
// REST API on the configured address.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/chessrobot/mcp-server/internal/api"
	"github.com/chessrobot/mcp-server/internal/camera"
	"github.com/chessrobot/mcp-server/internal/config"
	"github.com/chessrobot/mcp-server/internal/engine"
	"github.com/chessrobot/mcp-server/internal/game"
	"github.com/chessrobot/mcp-server/internal/hmi"
	"github.com/chessrobot/mcp-server/internal/marlin"
	"github.com/chessrobot/mcp-server/internal/robot"
	"github.com/chessrobot/mcp-server/internal/serial"
	"github.com/chessrobot/mcp-server/internal/vision"
)

func main() {
	portName := flag.String("port", "", "Serial port for the Marlin board (overrides config)")
	baudRate := flag.Int("baud", 0, "Baud rate for serial communication (overrides config)")
	configFile := flag.String("config", "config.json", "Path to configuration file")
	dryRun := flag.Bool("dry-run", false, "Run without serial connection (for testing)")
	httpAddr := flag.String("http", "", "HTTP listen address, e.g. :8080 (overrides config)")
	enginePath := flag.String("engine", "", "Path to the Stockfish executable (overrides config)")
	noEngine := flag.Bool("no-engine", false, "Do not start the Stockfish engine")
	cameraDevice := flag.String("camera", "", "Camera device or URL, e.g. /dev/video0 or 'mock' (overrides config)")
	noCamera := flag.Bool("no-camera", false, "Do not open the USB camera")
	noVision := flag.Bool("no-vision", false, "Do not start piece recognition")
	visionURL := flag.String("vision-url", "", "URL of a running vision sidecar (overrides config)")
	visionPort := flag.Int("vision-port", 0, "Port for the auto-started vision sidecar (overrides config)")
	flag.Parse()

	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ltime | log.Lshortfile)

	log.Println("=== ChessRobot HTTP Server ===")

	cfg, err := config.Load(*configFile)
	if err != nil {
		log.Printf("Warning: could not load config %q: %v, using defaults", *configFile, err)
		cfg = config.DefaultConfig()
	}

	if *portName != "" {
		cfg.Serial.Port = *portName
	}
	if *baudRate != 0 {
		cfg.Serial.BaudRate = *baudRate
	}
	if *enginePath != "" {
		cfg.Engine.Path = *enginePath
	}

	log.Printf("Serial: %s @ %d baud, dry-run: %v", cfg.Serial.Port, cfg.Serial.BaudRate, *dryRun)

	// Serial link and Marlin client.
	var conn *serial.Connection
	var client *marlin.Client
	if !*dryRun {
		conn, err = serial.NewConnection(serial.Config{
			PortName: cfg.Serial.Port,
			BaudRate: cfg.Serial.BaudRate,
			Timeout:  time.Duration(cfg.Serial.TimeoutMs) * time.Millisecond,
		})
		if err != nil {
			log.Fatalf("Failed to open serial connection: %v", err)
		}
		defer conn.Close()

		client = marlin.NewClient(conn, cfg.Marlin.UseChecksums)
		if cfg.Marlin.Handshake {
			conn.Flush()
			if info, err := client.FirmwareInfo(); err != nil {
				log.Printf("Warning: Marlin handshake (M115) failed: %v", err)
			} else {
				log.Printf("Marlin: %s", strings.ReplaceAll(info, "\n", " | "))
			}
		}
	} else {
		log.Println("Running in DRY-RUN mode - no serial connection")
	}

	controller := robot.NewController(client, armConfig(cfg), robot.ArmDimensions{
		BaseHeight:     cfg.ArmDimensions.BaseHeight,
		ShoulderOffset: cfg.ArmDimensions.ShoulderOffset,
		UpperArm:       cfg.ArmDimensions.UpperArm,
		Forearm:        cfg.ArmDimensions.Forearm,
		ToolOffset:     cfg.ArmDimensions.ToolOffset,
		ToolDrop:       cfg.ArmDimensions.ToolDrop,
	})

	theGame := game.New(controller)

	// Stockfish engine.
	var eng *engine.Engine
	if !*noEngine && cfg.Engine.Enabled {
		eng = engine.New(engine.Options{
			Path:       cfg.Engine.Path,
			Threads:    cfg.Engine.Threads,
			Hash:       cfg.Engine.Hash,
			MultiPV:    cfg.Engine.MultiPV,
			SkillLevel: cfg.Engine.SkillLevel,
			UCIElo:     cfg.Engine.UCIElo,
			MoveTime:   time.Duration(cfg.Engine.MoveTimeMs) * time.Millisecond,
			Depth:      cfg.Engine.Depth,
		})
		if err := eng.Start(); err != nil {
			log.Printf("Warning: engine disabled: %v", err)
			eng = nil
		} else {
			log.Printf("Stockfish: %s", eng.Name())
			defer eng.Close()
		}
	} else {
		log.Println("Stockfish engine disabled")
	}

	// USB camera and piece recognition (YOLOv8-nano). Both degrade gracefully:
	// a missing camera or sidecar disables only the related endpoints.
	vs := setupVision(cfg, *cameraDevice, *noCamera, *noVision, *visionURL, *visionPort)
	if vs.sidecar != nil {
		defer vs.sidecar.Stop()
	}

	// Local front panel: 16x4 LCD and three buttons over USB HID. It shares the
	// game, robot and engine instances with the HTTP API, so local and web
	// control operate on the same state.
	var localHMI *hmi.HMI
	if cfg.HMI.Enabled {
		localHMI = setupHMI(cfg, theGame, controller, eng)
		if vs.service != nil {
			localHMI.SetVision(vs.service)
		}
	} else {
		log.Println("Local HMI disabled")
	}

	opts := api.Options{
		Engine:       eng,
		Game:         theGame,
		Robot:        controller,
		Camera:       vs.camera,
		Vision:       vs.service,
		VisionClient: vs.client,
	}
	if localHMI != nil {
		opts.HMI = localHMI
	}
	srv := api.NewServer(opts)

	addr := cfg.Server.Address()
	if *httpAddr != "" {
		addr = *httpAddr
	}
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("HTTP API listening on http://%s", addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("Shutting down...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("Graceful shutdown failed: %v", err)
	}
	if localHMI != nil {
		localHMI.Stop()
	}
	log.Println("Stopped")
}

// visionSetup bundles the objects built by setupVision.
type visionSetup struct {
	camera  *camera.Camera
	service *vision.Service
	client  *vision.Client
	sidecar *vision.Sidecar
}

// setupVision builds the camera and the piece-recognition pipeline. Every part
// degrades gracefully: a missing camera or sidecar disables only the related
// endpoints while the rest of the server keeps running.
func setupVision(cfg *config.Config, device string, noCamera, noVision bool, urlOverride string, portOverride int) visionSetup {
	var out visionSetup

	if cfg.Camera.Enabled && !noCamera {
		if device != "" {
			cfg.Camera.Device = device
		}
		out.camera = camera.New(camera.Config{
			Device:      cfg.Camera.Device,
			InputFormat: cfg.Camera.InputFormat,
			Width:       cfg.Camera.Width,
			Height:      cfg.Camera.Height,
			FPS:         cfg.Camera.FPS,
			FFmpegPath:  cfg.Camera.FFmpegPath,
			Mock:        cfg.Camera.Mock,
		})
		switch st := out.camera.Status(); {
		case st.Mock:
			log.Printf("Camera: mock mode (%dx%d)", st.Width, st.Height)
		case st.Available:
			log.Printf("Camera: %s (%dx%d)", st.Device, st.Width, st.Height)
		default:
			log.Printf("Warning: camera %q unavailable (ffmpeg missing); /api/camera reports it", st.Device)
		}
	} else {
		log.Println("Camera disabled")
	}

	if !cfg.Vision.Enabled || noVision {
		log.Println("Vision disabled")
		return out
	}

	url := strings.TrimSpace(cfg.Vision.URL)
	if urlOverride != "" {
		url = urlOverride
	}
	port := cfg.Vision.Port
	if portOverride != 0 {
		port = portOverride
	}

	if url == "" && cfg.Vision.AutoStart {
		sc, err := vision.StartSidecar(vision.SidecarConfig{
			Python:    cfg.Vision.Python,
			Script:    cfg.Vision.Script,
			Port:      port,
			Model:     cfg.Vision.Model,
			Weights:   cfg.Vision.Weights,
			ImageSize: cfg.Vision.ImageSize,
			Dataset:   cfg.Vision.DatasetDir,
			Epochs:    cfg.Vision.Epochs,
		})
		if err != nil {
			log.Printf("Warning: vision sidecar unavailable (%v); vision endpoints report 503", err)
			return out
		}
		out.sidecar = sc
		url = sc.URL()
	}
	if url == "" {
		log.Println("Warning: no vision sidecar URL and auto_start off; vision endpoints report 503")
		return out
	}

	out.client = vision.NewClient(vision.ClientConfig{URL: url, Conf: cfg.Vision.Confidence})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if info, err := out.client.Health(ctx); err != nil {
		log.Printf("Warning: vision sidecar not ready at %s: %v", url, err)
	} else {
		log.Printf("Vision: %s (%d classes) at %s", info.Model, len(info.Classes), url)
	}

	rec := vision.NewRecognizer(out.client, calibrationFromConfig(cfg.Vision.Calibration), cfg.Vision.Confidence)

	// Only hand the camera to the service when it exists: a typed nil pointer
	// would become a non-nil FrameSource and panic on Grab.
	var frames vision.FrameSource
	if out.camera != nil {
		frames = out.camera
	}
	out.service = vision.NewService(frames, rec)
	return out
}

// calibrationFromConfig converts the file calibration into a vision.Calibration.
func calibrationFromConfig(cc config.CalibrationConfig) vision.Calibration {
	var cal vision.Calibration
	for i, c := range cc.Corners {
		cal.Corners[i] = vision.Point{X: c[0], Y: c[1]}
	}
	return cal
}

// armConfig maps the file configuration onto the robot's arm configuration.
func armConfig(cfg *config.Config) robot.ArmConfig {
	return robot.ArmConfig{
		BoardOriginX:    cfg.Robot.BoardOriginX,
		BoardOriginY:    cfg.Robot.BoardOriginY,
		SquareSize:      cfg.Robot.SquareSize,
		HomeX:           cfg.Robot.Home.X,
		HomeY:           cfg.Robot.Home.Y,
		HomeZ:           cfg.Robot.Home.Z,
		ZTravel:         cfg.Robot.ZTravel,
		ZPick:           cfg.Robot.ZPick,
		ZPlace:          cfg.Robot.ZPlace,
		Feedrate:        cfg.Marlin.FeedrateUnitsMin,
		HomeAxes:        cfg.Marlin.HomeAxes,
		ServoIndex:      cfg.Servo.Index,
		ServoOpenAngle:  cfg.Servo.OpenAngle,
		ServoCloseAngle: cfg.Servo.CloseAngle,
		Limits: robot.JointLimits{
			BaseMin:     cfg.Joints.Base.MinDeg,
			BaseMax:     cfg.Joints.Base.MaxDeg,
			ShoulderMin: cfg.Joints.Shoulder.MinDeg,
			ShoulderMax: cfg.Joints.Shoulder.MaxDeg,
			ElbowMin:    cfg.Joints.Elbow.MinDeg,
			ElbowMax:    cfg.Joints.Elbow.MaxDeg,
			ElbowUp:     cfg.Joints.ElbowUp,
		},
		TrayX:       cfg.Robot.Tray.X,
		TrayY:       cfg.Robot.Tray.Y,
		TrayStepX:   cfg.Robot.Tray.StepX,
		TrayStepY:   cfg.Robot.Tray.StepY,
		TrayColumns: cfg.Robot.Tray.Columns,
		TrayZ:       cfg.Robot.Tray.Z,
	}
}

// setupHMI builds and starts the local front panel. The display falls back to a
// console mirror and the buttons to an idle source when their HID devices are
// unavailable, so the server always starts.
func setupHMI(cfg *config.Config, g *game.Game, r *robot.Controller, eng *engine.Engine) *hmi.HMI {
	hcfg := hmi.Config{
		Enabled:   cfg.HMI.Enabled,
		Width:     cfg.HMI.Width,
		Height:    cfg.HMI.Height,
		LongPress: time.Duration(cfg.HMI.LongPressMs) * time.Millisecond,
		Refresh:   time.Duration(cfg.HMI.RefreshMs) * time.Millisecond,
		Backlight: cfg.HMI.Backlight,
	}

	// Display: a real HID LCD when configured, otherwise mirror frames to the log.
	var display hmi.Display = hmi.NewConsoleDisplay(nil)
	if cfg.HMI.DisplayDevice != "" {
		if d, err := hmi.OpenHIDDisplay(cfg.HMI.DisplayDevice, cfg.HMI.Width, cfg.HMI.Height, nil); err != nil {
			log.Printf("Warning: HID display unavailable (%v); mirroring to log", err)
		} else {
			display = d
		}
	}

	// Buttons: a real HID device when configured, otherwise idle.
	var source hmi.Source = hmi.NewNullSource()
	if cfg.HMI.Device != "" {
		s, err := hmi.OpenHID(hmi.HIDConfig{
			Path:       cfg.HMI.Device,
			ReportSize: cfg.HMI.ReportSize,
			Bits: hmi.ButtonMap{
				OK:   cfg.HMI.Buttons.OK,
				Next: cfg.HMI.Buttons.Next,
				Prev: cfg.HMI.Buttons.Prev,
			},
		}, nil)
		if err != nil {
			log.Printf("Warning: HID buttons unavailable (%v); display-only mode", err)
		} else {
			source = s
		}
	}

	var engineForHMI hmi.Engine
	if eng != nil {
		engineForHMI = eng
	}
	panel := hmi.New(hcfg, display, source, g, r, engineForHMI, nil)
	panel.Start(context.Background())
	return panel
}
