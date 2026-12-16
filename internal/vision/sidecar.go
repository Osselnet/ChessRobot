package vision

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// SidecarConfig configures the managed Python vision service.
type SidecarConfig struct {
	// Python is the interpreter; empty picks "python" on Windows and "python3"
	// elsewhere.
	Python string
	// Script is the path to vision/service.py.
	Script string
	// Host and Port the service listens on.
	Host string
	Port int
	// Model is the base checkpoint ("yolov8n.pt"); empty uses the sidecar default.
	Model string
	// Weights is a trained checkpoint to load instead of the base model.
	Weights string
	// ImageSize is the inference/training image size in pixels (0 = default).
	ImageSize int
	// Dataset is the YOLO dataset directory (empty = sidecar default).
	Dataset string
	// Epochs is the default training length (0 = sidecar default).
	Epochs int
	// Args are extra arguments forwarded to the service. They are appended last,
	// so they can override the flags above.
	Args []string
	// Logger receives the child's log lines; defaults to the standard logger.
	Logger *log.Logger
}

// Sidecar is a supervised Python process serving the YOLOv8 model. The server
// starts it on boot (when vision.auto_start is set) and stops it on shutdown,
// mirroring how Stockfish is managed.
type Sidecar struct {
	cfg SidecarConfig
	cmd *exec.Cmd
	url string
	log *log.Logger
}

// StartSidecar launches the Python service and waits until it answers /health.
func StartSidecar(cfg SidecarConfig) (*Sidecar, error) {
	if strings.TrimSpace(cfg.Python) == "" {
		if runtime.GOOS == "windows" {
			cfg.Python = "python"
		} else {
			cfg.Python = "python3"
		}
	}
	if strings.TrimSpace(cfg.Script) == "" {
		cfg.Script = "vision/service.py"
	}
	if strings.TrimSpace(cfg.Host) == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Port <= 0 {
		cfg.Port = 8756
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}

	if _, err := os.Stat(cfg.Script); err != nil {
		return nil, fmt.Errorf("vision: sidecar script not found: %s", cfg.Script)
	}

	args := []string{cfg.Script, "--host", cfg.Host, "--port", strconv.Itoa(cfg.Port)}
	if s := strings.TrimSpace(cfg.Model); s != "" {
		args = append(args, "--model", s)
	}
	if s := strings.TrimSpace(cfg.Weights); s != "" {
		args = append(args, "--weights", s)
	}
	if s := strings.TrimSpace(cfg.Dataset); s != "" {
		args = append(args, "--dataset", s)
	}
	if cfg.ImageSize > 0 {
		args = append(args, "--imgsz", strconv.Itoa(cfg.ImageSize))
	}
	if cfg.Epochs > 0 {
		args = append(args, "--epochs", strconv.Itoa(cfg.Epochs))
	}
	args = append(args, cfg.Args...)
	cmd := exec.Command(cfg.Python, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("vision: start sidecar: %w", err)
	}

	s := &Sidecar{
		cfg: cfg,
		cmd: cmd,
		url: fmt.Sprintf("http://%s:%d", cfg.Host, cfg.Port),
		log: logger,
	}
	if err := s.waitReady(60 * time.Second); err != nil {
		s.Stop()
		return nil, err
	}
	logger.Printf("vision: sidecar ready at %s (pid %d)", s.url, cmd.Process.Pid)
	return s, nil
}

// URL returns the sidecar base URL.
func (s *Sidecar) URL() string { return s.url }

// waitReady polls /health until the service answers or the deadline passes.
func (s *Sidecar) waitReady(timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/health", nil)
		if err == nil {
			if resp, err := client.Do(req); err == nil {
				resp.Body.Close()
				cancel()
				if resp.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
		cancel()
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("vision: sidecar did not become ready in time")
}

// Stop terminates the sidecar process.
func (s *Sidecar) Stop() {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return
	}
	if err := s.cmd.Process.Kill(); err != nil && s.log != nil {
		s.log.Printf("vision: stop sidecar: %v", err)
	}
	_, _ = s.cmd.Process.Wait()
}
