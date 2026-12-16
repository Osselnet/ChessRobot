package hmi

import (
	"fmt"
	"log"
	"os"
	"sync"
)

// HIDDisplay writes the screen to a text LCD behind a USB HID bridge.
//
// Protocol (one output report per row, so it fits a 64-byte HID packet):
//
//	byte 0     report id: 0x01 = text row, 0x02 = backlight
//	row report: byte 1 = row index (0-based), bytes 2.. = row text (ASCII,
//	            exactly Width bytes)
//	backlight:  byte 1 = 0x00 off / 0x01 on
//
// The exact report layout depends on the controller firmware; adjust
// reportID/header bytes here if your board differs.
type HIDDisplay struct {
	file   *os.File
	width  int
	height int
	log    *log.Logger
	mu     sync.Mutex
}

// OpenHIDDisplay opens the LCD write device. width/height default to 16x4.
func OpenHIDDisplay(path string, width, height int, logger *log.Logger) (*HIDDisplay, error) {
	if path == "" {
		return nil, fmt.Errorf("hmi: no display device path configured")
	}
	if width <= 0 {
		width = 16
	}
	if height <= 0 {
		height = 4
	}
	if logger == nil {
		logger = log.Default()
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("hmi: open display %s: %w", path, err)
	}
	logger.Printf("hmi: HID display on %s (%dx%d)", path, width, height)
	return &HIDDisplay{file: f, width: width, height: height, log: logger}, nil
}

// Show implements Display.
func (d *HIDDisplay) Show(lines []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	lines = padScreen(lines, d.width, d.height)
	for row := 0; row < d.height; row++ {
		report := make([]byte, 2+d.width)
		report[0] = 0x01
		report[1] = byte(row)
		copy(report[2:], []byte(lines[row]))
		if _, err := d.file.Write(report); err != nil {
			return fmt.Errorf("hmi: display write row %d: %w", row, err)
		}
	}
	return nil
}

// Clear implements Display.
func (d *HIDDisplay) Clear() error {
	blank := make([]string, d.height)
	return d.Show(blank)
}

// Backlight implements Display.
func (d *HIDDisplay) Backlight(on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	b := byte(0x00)
	if on {
		b = 0x01
	}
	if _, err := d.file.Write([]byte{0x02, b}); err != nil {
		return fmt.Errorf("hmi: display backlight: %w", err)
	}
	return nil
}

// Close implements Display.
func (d *HIDDisplay) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.file.Close()
}
