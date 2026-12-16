package hmi

import (
	"log"
	"strings"
	"sync"
)

// Display is a text output device: the 16x4 LCD, or a stand-in during tests,
// dry-runs and when no HID device is attached.
type Display interface {
	// Show draws the given lines; every line is already padded to the display
	// width and the slice has exactly the display height entries.
	Show(lines []string) error
	// Clear blanks the display.
	Clear() error
	// Backlight turns the LCD backlight on or off.
	Backlight(on bool) error
	// Close releases the display.
	Close() error
}

// NoopDisplay discards all output.
type NoopDisplay struct{}

// Show implements Display.
func (NoopDisplay) Show([]string) error { return nil }

// Clear implements Display.
func (NoopDisplay) Clear() error { return nil }

// Backlight implements Display.
func (NoopDisplay) Backlight(bool) error { return nil }

// Close implements Display.
func (NoopDisplay) Close() error { return nil }

// ConsoleDisplay logs the rendered screen. It is used when the HMI runs without
// a HID device (dry-run, or a missing/unplugged device), so the local UI can be
// exercised over SSH.
type ConsoleDisplay struct {
	logger *log.Logger
	mu     sync.Mutex
	last   []string
}

// NewConsoleDisplay creates a display that writes the screen to logger.
func NewConsoleDisplay(logger *log.Logger) *ConsoleDisplay {
	if logger == nil {
		logger = log.Default()
	}
	return &ConsoleDisplay{logger: logger}
}

// Show implements Display.
func (d *ConsoleDisplay) Show(lines []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if equalLines(d.last, lines) {
		return nil
	}
	d.last = append([]string(nil), lines...)
	d.logger.Printf("hmi: screen\n%s", formatBox(lines))
	return nil
}

// Clear implements Display.
func (d *ConsoleDisplay) Clear() error {
	return d.Show(nil)
}

// Backlight implements Display.
func (d *ConsoleDisplay) Backlight(bool) error { return nil }

// Close implements Display.
func (d *ConsoleDisplay) Close() error { return nil }

// MemoryDisplay keeps the most recent screen in memory; it is used by tests.
type MemoryDisplay struct {
	mu    sync.Mutex
	lines []string
}

// NewMemoryDisplay creates an empty in-memory display.
func NewMemoryDisplay() *MemoryDisplay { return &MemoryDisplay{} }

// Show implements Display.
func (d *MemoryDisplay) Show(lines []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lines = append([]string(nil), lines...)
	return nil
}

// Lines returns a copy of the last rendered screen.
func (d *MemoryDisplay) Lines() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.lines...)
}

// Clear implements Display.
func (d *MemoryDisplay) Clear() error { return d.Show(nil) }

// Backlight implements Display.
func (d *MemoryDisplay) Backlight(bool) error { return nil }

// Close implements Display.
func (d *MemoryDisplay) Close() error { return nil }

// formatBox renders a screen as "| line" rows for logging.
func formatBox(lines []string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("| ")
		b.WriteString(l)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
