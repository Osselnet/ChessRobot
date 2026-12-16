package config

import (
	"encoding/json"
	"net"
	"os"
	"strconv"
)

// Config holds the complete application configuration.
type Config struct {
	Server        ServerConfig  `json:"server"`
	Serial        SerialConfig  `json:"serial"`
	Marlin        MarlinConfig  `json:"marlin"`
	Robot         RobotConfig   `json:"robot"`
	ArmDimensions ArmDimensions `json:"arm_dimensions"`
	Stepper       StepperConfig `json:"stepper"`
	Servo         ServoConfig   `json:"servo"`
	Joints        JointsConfig  `json:"joints"`
	Engine        EngineConfig  `json:"engine"`
	Camera        CameraConfig  `json:"camera"`
	Vision        VisionConfig  `json:"vision"`
	HMI           HMIConfig     `json:"hmi"`
}

// ServerConfig holds the HTTP API listener settings.
type ServerConfig struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

// Address returns the host:port the HTTP server should listen on, applying the
// defaults 0.0.0.0:8080 when unset.
func (c ServerConfig) Address() string {
	host := c.Host
	if host == "" {
		host = "0.0.0.0"
	}
	port := c.Port
	if port == 0 {
		port = 8080
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// EngineConfig holds the Stockfish (UCI) engine settings.
type EngineConfig struct {
	// Enabled starts the engine on boot.
	Enabled bool `json:"enabled"`
	// Path is the engine executable; empty auto-detects Stockfish.
	Path string `json:"path"`
	// Threads, Hash, MultiPV map directly onto UCI options.
	Threads int `json:"threads"`
	Hash    int `json:"hash"`
	MultiPV int `json:"multipv"`
	// SkillLevel (0..20) limits the engine's strength; UCIElo (0 = off)
	// caps it to an Elo rating instead.
	SkillLevel int `json:"skill_level"`
	UCIElo     int `json:"uci_elo"`
	// Default search limits when a request specifies none.
	MoveTimeMs int `json:"movetime_ms"`
	Depth      int `json:"depth"`
}

// CameraConfig holds the USB video camera settings.
type CameraConfig struct {
	// Enabled turns camera capture on.
	Enabled bool `json:"enabled"`
	// Device is the camera node ("/dev/video0", a DirectShow name, a capture
	// index) or an MJPEG/snapshot http(s) URL. Empty selects mock mode.
	Device string `json:"device"`
	// InputFormat selects the ffmpeg input: auto|v4l2|dshow|avfoundation|url.
	InputFormat string `json:"input_format"`
	// Resolution and frame rate requested from the camera.
	Width  int `json:"width"`
	Height int `json:"height"`
	FPS    int `json:"fps"`
	// FFmpegPath overrides the ffmpeg executable; empty auto-detects it.
	FFmpegPath string `json:"ffmpeg_path"`
	// Mock forces synthetic frames even when Device is set.
	Mock bool `json:"mock"`
}

// VisionConfig holds the piece-recognition settings.
type VisionConfig struct {
	// Enabled turns piece recognition on.
	Enabled bool `json:"enabled"`
	// URL is a running sidecar; empty means auto-start it (see AutoStart).
	URL string `json:"url"`
	// AutoStart launches vision/service.py on boot when URL is empty.
	AutoStart bool `json:"auto_start"`
	// Python interpreter and sidecar script used for AutoStart.
	Python string `json:"python"`
	Script string `json:"script"`
	Port   int    `json:"port"`
	// Model is the base checkpoint, Weights the trained one.
	Model   string `json:"model"`
	Weights string `json:"weights"`
	// Confidence is the detection threshold (0..1).
	Confidence float64 `json:"confidence"`
	// ImageSize is the inference/training image size in pixels.
	ImageSize int `json:"imgsz"`
	// Epochs is the default training length.
	Epochs int `json:"epochs"`
	// DatasetDir is the YOLO dataset directory (images/labels + data.yaml).
	DatasetDir string `json:"dataset_dir"`
	// Calibration is the board corner calibration in image pixels.
	Calibration CalibrationConfig `json:"calibration"`
}

// CalibrationConfig holds the four board corners in image pixels, ordered
// clockwise from the corner nearest a8 (see vision.Calibration).
type CalibrationConfig struct {
	Corners [4][2]float64 `json:"corners"`
}

type SerialConfig struct {
	Port      string `json:"port"`
	BaudRate  int    `json:"baud_rate"`
	TimeoutMs int    `json:"timeout_ms"`
}

// HMIConfig holds the local display/button front panel settings.
type HMIConfig struct {
	// Enabled turns the local UI (display + buttons) on.
	Enabled bool `json:"enabled"`
	// Device is the HID node the buttons appear on (Linux hidraw, e.g.
	// "/dev/hidraw0"). Leave empty to run without physical buttons.
	Device string `json:"device"`
	// DisplayDevice is the HID node the 16x4 LCD is written to. Leave empty to
	// mirror the screen to the log instead.
	DisplayDevice string `json:"display_device"`
	// ReportSize is the button input report length in bytes.
	ReportSize int `json:"report_size"`
	// Width and Height are the LCD dimensions in characters.
	Width  int `json:"width"`
	Height int `json:"height"`
	// LongPressMs is the long-press threshold (emergency stop).
	LongPressMs int `json:"long_press_ms"`
	// RefreshMs is how often the idle screen is redrawn.
	RefreshMs int `json:"refresh_ms"`
	// Backlight is the initial LCD backlight state.
	Backlight bool `json:"backlight"`
	// Buttons maps the three buttons onto HID report bits.
	Buttons HMIButtonsConfig `json:"buttons"`
}

// HMIButtonsConfig maps buttons to bit positions in the HID input report.
type HMIButtonsConfig struct {
	OK   uint `json:"ok_bit"`
	Next uint `json:"next_bit"`
	Prev uint `json:"prev_bit"`
}

// MarlinConfig holds the Marlin/G-code protocol settings.
type MarlinConfig struct {
	// Handshake sends M115 on startup to verify the firmware.
	Handshake bool `json:"handshake"`
	// UseChecksums enables N-line-number and *checksum framing.
	UseChecksums bool `json:"use_checksums"`
	// HomeAxes lists the axes homed by G28 (e.g. "XYZ").
	HomeAxes string `json:"home_axes"`
	// FeedrateUnitsMin is the G0 feedrate in axis units (joint degrees) per minute.
	FeedrateUnitsMin float64 `json:"feedrate_units_min"`
}

type RobotConfig struct {
	BoardOriginX float64    `json:"board_origin_x_mm"`
	BoardOriginY float64    `json:"board_origin_y_mm"`
	SquareSize   float64    `json:"square_size_mm"`
	Home         Position   `json:"home"`
	ZTravel      float64    `json:"z_travel_mm"`
	ZPick        float64    `json:"z_pick_mm"`
	ZPlace       float64    `json:"z_place_mm"`
	TravelSpeed  int        `json:"travel_speed_mm_s"`
	PickSpeed    int        `json:"pick_speed_mm_s"`
	Tray         TrayConfig `json:"tray"`
}

// TrayConfig describes where captured pieces are stacked (robot coordinates, mm).
type TrayConfig struct {
	X       float64 `json:"x_mm"`
	Y       float64 `json:"y_mm"`
	StepX   float64 `json:"step_x_mm"`
	StepY   float64 `json:"step_y_mm"`
	Columns int     `json:"columns"`
	Z       float64 `json:"z_mm"`
}

type Position struct {
	X float64 `json:"x_mm"`
	Y float64 `json:"y_mm"`
	Z float64 `json:"z_mm"`
}

// ArmDimensions holds the measured geometry of the arm (mm). The defaults model
// the uStepper Robot Arm Rev 4; robot.DefaultDimensions documents where each
// number comes from.
type ArmDimensions struct {
	// BaseHeight is the height of the shoulder (gear) axis above the surface the
	// arm is mounted on (L2 = 73 mm on the Rev 4).
	BaseHeight float64 `json:"base_height_mm"`
	// ShoulderOffset is the radial distance from the base rotation axis to the
	// shoulder axis (Lo = 47 mm). The arm cannot reach inside this radius.
	ShoulderOffset float64 `json:"shoulder_offset_mm"`
	// UpperArm and Forearm are the two links: shoulder->elbow (Al = 182 mm) and
	// elbow->wrist (Au = 188 mm).
	UpperArm float64 `json:"upper_arm_mm"`
	Forearm  float64 `json:"forearm_mm"`
	// ToolOffset and ToolDrop place the tool tip relative to the wrist: outwards
	// and below it. They describe the end effector, not the arm, so measure them
	// for the chess gripper (the stock uStepper gripper is 40 / 70).
	ToolOffset float64 `json:"tool_offset_mm"`
	ToolDrop   float64 `json:"tool_drop_mm"`
}

// StepsPerDeg is the stepper resolution in *joint* degrees of the uStepper Robot
// Arm Rev 4: 200 steps/rev with 16 microsteps is 3200 steps per motor
// revolution, and the GT2 belt reduction is 5.1:1, so one joint degree costs
// 3200/(360/5.1) = 45.333 steps. The Marlin firmware must use the same value in
// DEFAULT_AXIS_STEPS_PER_UNIT.
const StepsPerDeg = 45.3333

type StepperConfig struct {
	StepsPerRev int `json:"steps_per_rev"`
	Microsteps  int `json:"microsteps"`
	MaxSpeedRPM int `json:"max_speed_rpm"`
}

type ServoConfig struct {
	Index      int `json:"index"`
	OpenAngle  int `json:"open_angle_deg"`
	CloseAngle int `json:"close_angle_deg"`
	SpeedMs    int `json:"speed_ms"`
}

// JointsConfig describes the three arm joints and their limits.
type JointsConfig struct {
	Base     JointConfig `json:"base"`
	Shoulder JointConfig `json:"shoulder"`
	Elbow    JointConfig `json:"elbow"`
	ElbowUp  bool        `json:"elbow_up"`
}

// JointConfig describes a single joint axis.
type JointConfig struct {
	Axis        string  `json:"axis"`
	MinDeg      float64 `json:"min_deg"`
	MaxDeg      float64 `json:"max_deg"`
	HomeDeg     float64 `json:"home_deg"`
	StepsPerDeg float64 `json:"steps_per_deg"`
	Invert      bool    `json:"invert"`
}

// Load reads configuration from a JSON file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// DefaultConfig returns a default configuration.
func DefaultConfig() *Config {
	return &Config{
		Server: ServerConfig{
			Host: "0.0.0.0",
			Port: 8080,
		},
		Serial: SerialConfig{
			Port:      "/dev/ttyUSB0",
			BaudRate:  115200,
			TimeoutMs: 15000,
		},
		Marlin: MarlinConfig{
			Handshake:        true,
			UseChecksums:     false,
			HomeAxes:         "XYZ",
			FeedrateUnitsMin: 1800,
		},
		Robot: RobotConfig{
			BoardOriginX: -120.0,
			BoardOriginY: 130.0,
			SquareSize:   30.0,
			Home:         Position{X: 230, Y: 60, Z: 150},
			ZTravel:      100.0,
			ZPick:        5.0,
			ZPlace:       5.0,
			TravelSpeed:  100,
			PickSpeed:    50,
			Tray: TrayConfig{
				X:       170,
				Y:       130,
				StepX:   24,
				StepY:   24,
				Columns: 6,
				Z:       5,
			},
		},
		ArmDimensions: ArmDimensions{
			BaseHeight:     73.0,
			ShoulderOffset: 47.0,
			UpperArm:       182.0,
			Forearm:        188.0,
			ToolOffset:     0.0,
			ToolDrop:       0.0,
		},
		Stepper: StepperConfig{
			StepsPerRev: 200,
			Microsteps:  16,
			MaxSpeedRPM: 300,
		},
		Servo: ServoConfig{
			Index:      0,
			OpenAngle:  0,
			CloseAngle: 90,
			SpeedMs:    500,
		},
		// Limits follow the reach envelope of the reference cell (see
		// robot.DefaultConfig): the shoulder floor of 10 deg is a mechanical
		// limit of the arm, the rest is the range the board, tray and home
		// positions need. HomeDeg is the pose at the mechanical stops
		// (the arm's kinematics note gives 45 deg shoulder / 142 deg elbow).
		Joints: JointsConfig{
			Base:     JointConfig{Axis: "X", MinDeg: 5, MaxDeg: 145, HomeDeg: 0, StepsPerDeg: StepsPerDeg},
			Shoulder: JointConfig{Axis: "Y", MinDeg: 10, MaxDeg: 140, HomeDeg: 45, StepsPerDeg: StepsPerDeg},
			Elbow:    JointConfig{Axis: "Z", MinDeg: -165, MaxDeg: 0, HomeDeg: -38, StepsPerDeg: StepsPerDeg},
			ElbowUp:  true,
		},
		Engine: EngineConfig{
			Enabled:    true,
			Threads:    2,
			Hash:       128,
			MultiPV:    1,
			SkillLevel: 20,
			MoveTimeMs: 1000,
		},
		Camera: CameraConfig{
			Enabled:     true,
			InputFormat: "auto",
			Width:       1280,
			Height:      720,
			FPS:         15,
		},
		Vision: VisionConfig{
			Enabled:    true,
			AutoStart:  true,
			Script:     "vision/service.py",
			Port:       8756,
			Model:      "yolov8n.pt",
			Confidence: 0.25,
			ImageSize:  640,
			Epochs:     100,
			DatasetDir: "datasets/pieces",
		},
		HMI: HMIConfig{
			Enabled:     false,
			Device:      "/dev/hidraw0",
			ReportSize:  8,
			Width:       16,
			Height:      4,
			LongPressMs: 800,
			RefreshMs:   500,
			Backlight:   true,
			Buttons:     HMIButtonsConfig{OK: 0, Next: 1, Prev: 2},
		},
	}
}
