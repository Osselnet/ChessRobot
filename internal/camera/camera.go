// Package camera captures still frames from a USB video camera.
//
// The camera is driven through a short-lived external ffmpeg process (one
// process per grab), so the server needs no CGO video stack and runs on the
// same Raspberry Pi / Windows / macOS hosts as the rest of the project. When no
// device is configured (or mock mode is on) the camera synthesises a frame, so
// the vision pipeline, the HTTP API and the tests all work without hardware.
package camera

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config describes how to reach the camera.
type Config struct {
	// Device is the camera node: "/dev/video0" (Linux), a DirectShow device
	// name (Windows), a capture index (macOS) or an MJPEG/snapshot http(s) URL.
	// Empty selects mock mode.
	Device string
	// InputFormat selects the ffmpeg input: "auto" (default), "v4l2", "dshow",
	// "avfoundation" or "url".
	InputFormat string
	// Width and Height are the requested capture resolution.
	Width  int
	Height int
	// FPS is the requested frame rate (used by some inputs only).
	FPS int
	// FFmpegPath overrides the ffmpeg executable; empty auto-detects it.
	FFmpegPath string
	// Timeout bounds a single grab.
	Timeout time.Duration
	// Mock forces synthetic frames even when Device is set.
	Mock bool
}

// Status is a JSON-friendly snapshot of the camera.
type Status struct {
	Available bool   `json:"available"`
	Device    string `json:"device"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Mock      bool   `json:"mock"`
	FFmpeg    string `json:"ffmpeg,omitempty"`
}

// Camera captures frames from a USB video camera.
type Camera struct {
	cfg Config

	mu            sync.Mutex
	ffmpeg        string
	ffmpegChecked bool
}

// New creates a camera. Unset fields get sensible defaults.
func New(cfg Config) *Camera {
	if cfg.Width <= 0 {
		cfg.Width = 1280
	}
	if cfg.Height <= 0 {
		cfg.Height = 720
	}
	if cfg.FPS <= 0 {
		cfg.FPS = 15
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	if cfg.InputFormat == "" {
		cfg.InputFormat = "auto"
	}
	return &Camera{cfg: cfg}
}

// Mock reports whether frames are synthesised instead of captured.
func (c *Camera) Mock() bool {
	return c.cfg.Mock || strings.TrimSpace(c.cfg.Device) == "" || c.cfg.Device == "mock"
}

// Device returns the configured device string.
func (c *Camera) Device() string { return c.cfg.Device }

// Resolution returns the configured capture size in pixels.
func (c *Camera) Resolution() (int, int) { return c.cfg.Width, c.cfg.Height }

// Available reports whether a grab can be attempted.
func (c *Camera) Available() bool {
	if c.Mock() || c.isURL() {
		return true
	}
	return c.ffmpegPath() != ""
}

// Status returns a snapshot for the HTTP API.
func (c *Camera) Status() Status {
	st := Status{
		Available: c.Available(),
		Device:    c.cfg.Device,
		Width:     c.cfg.Width,
		Height:    c.cfg.Height,
		Mock:      c.Mock(),
	}
	if !c.Mock() && !c.isURL() {
		st.FFmpeg = c.ffmpegPath()
	}
	return st
}

// Grab captures a single frame and returns it as JPEG bytes.
func (c *Camera) Grab() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.Mock():
		return mockFrame(c.cfg.Width, c.cfg.Height)
	case c.isURL():
		return c.grabURL()
	default:
		return c.grabFFmpeg()
	}
}

func (c *Camera) isURL() bool {
	d := strings.ToLower(strings.TrimSpace(c.cfg.Device))
	return strings.HasPrefix(d, "http://") || strings.HasPrefix(d, "https://")
}

// ffmpegPath resolves the ffmpeg executable once.
func (c *Camera) ffmpegPath() string {
	if c.ffmpegChecked {
		return c.ffmpeg
	}
	c.ffmpegChecked = true
	if p := strings.TrimSpace(c.cfg.FFmpegPath); p != "" {
		if _, err := os.Stat(p); err == nil {
			c.ffmpeg = p
			return c.ffmpeg
		}
	}
	c.ffmpeg = FindFFmpeg()
	return c.ffmpeg
}

// FindFFmpeg locates the ffmpeg executable: PATH first, then a few well-known
// locations. It returns an empty string when none is found.
func FindFFmpeg() string {
	for _, name := range []string{"ffmpeg", "ffmpeg.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	for _, p := range []string{
		"/usr/bin/ffmpeg",
		"/usr/local/bin/ffmpeg",
		"/opt/homebrew/bin/ffmpeg",
		`C:\ffmpeg\bin\ffmpeg.exe`,
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// grabFFmpeg runs ffmpeg once and reads a single JPEG frame from its stdout.
func (c *Camera) grabFFmpeg() ([]byte, error) {
	bin := c.ffmpegPath()
	if bin == "" {
		return nil, errors.New("camera: ffmpeg not found; install it or set camera.ffmpeg_path")
	}

	ctx, cancel := context.WithTimeout(context.Background(), c.cfg.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, c.ffmpegArgs()...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("camera: ffmpeg: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("camera: ffmpeg: %w", err)
	}

	frame := extractJPEG(stdout.Bytes())
	if len(frame) == 0 {
		return nil, errors.New("camera: ffmpeg produced no JPEG frame")
	}
	return frame, nil
}

// ffmpegArgs builds the ffmpeg command line for a single-frame grab.
func (c *Camera) ffmpegArgs() []string {
	format := c.cfg.InputFormat
	if format == "auto" {
		switch runtime.GOOS {
		case "windows":
			format = "dshow"
		case "darwin":
			format = "avfoundation"
		default:
			format = "v4l2"
		}
	}

	device := c.cfg.Device
	if format == "dshow" && device != "" {
		if !strings.Contains(device, "=") {
			device = "video=" + device
		}
		// exec.Command runs ffmpeg directly, without a shell, so the quotes
		// used in ffmpeg's shell examples (video="Name") would reach ffmpeg
		// literally and the device would not be found. Strip them.
		device = strings.ReplaceAll(device, `"`, "")
	}

	args := []string{"-hide_banner", "-loglevel", "error", "-f", format}
	size := fmt.Sprintf("%dx%d", c.cfg.Width, c.cfg.Height)
	if format == "avfoundation" {
		args = append(args, "-framerate", strconv.Itoa(c.cfg.FPS), "-video_size", size)
	} else {
		args = append(args, "-video_size", size)
	}
	args = append(args, "-i", device, "-frames:v", "1", "-f", "image2", "-vcodec", "mjpeg", "-")
	return args
}

// grabURL reads a single JPEG frame from an MJPEG stream or snapshot URL.
func (c *Camera) grabURL() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.cfg.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.Device, nil)
	if err != nil {
		return nil, fmt.Errorf("camera: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("camera: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("camera: http %d from %s", resp.StatusCode, c.cfg.Device)
	}

	const maxFrame = 64 << 20
	buf := make([]byte, 0, 256<<10)
	tmp := make([]byte, 32<<10)
	for len(buf) < maxFrame {
		n, err := resp.Body.Read(tmp)
		if n > 0 {
			buf = append(buf, tmp[:n]...)
			if frame := extractJPEG(buf); frame != nil && hasEOI(frame) {
				return frame, nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("camera: read stream: %w", err)
		}
	}
	if frame := extractJPEG(buf); frame != nil && hasEOI(frame) {
		return frame, nil
	}
	return nil, errors.New("camera: no JPEG frame in stream")
}

// extractJPEG returns the first JPEG found in b (from SOI onwards).
func extractJPEG(b []byte) []byte {
	start := bytes.Index(b, []byte{0xFF, 0xD8, 0xFF})
	if start < 0 {
		return nil
	}
	return b[start:]
}

// hasEOI reports whether b contains a JPEG end-of-image marker.
func hasEOI(b []byte) bool {
	return bytes.Index(b, []byte{0xFF, 0xD9}) >= 0
}

// mockFrame renders a deterministic checkerboard JPEG so the pipeline runs
// without a physical camera.
func mockFrame(w, h int) ([]byte, error) {
	if w <= 0 {
		w = 640
	}
	if h <= 0 {
		h = 480
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cell := w / 16
	if cell < 8 {
		cell = 8
	}
	dark := color.RGBA{R: 32, G: 36, B: 40, A: 255}
	light := color.RGBA{R: 216, G: 212, B: 204, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			col := dark
			if ((x/cell)+(y/cell))%2 == 0 {
				col = light
			}
			img.Set(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		return nil, fmt.Errorf("camera: encode mock frame: %w", err)
	}
	return buf.Bytes(), nil
}
