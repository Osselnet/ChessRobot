package hmi

import (
	"fmt"
	"log"
	"os"
	"sync"
	"time"
)

// HIDConfig configures the USB HID button reader.
type HIDConfig struct {
	// Path is the HID device node. On Linux a hidraw device such as
	// "/dev/hidraw0" works directly; the firmware must expose the buttons as a
	// bitfield inside a fixed-size input report.
	Path string
	// ReportSize is the input report length in bytes (default 8).
	ReportSize int
	// Bits maps each button onto a bit position in the report.
	Bits ButtonMap
	// Debounce is the minimum interval between reports of the same button; a
	// small value rejects contact bounce (default 20ms).
	Debounce time.Duration
}

func (c HIDConfig) withDefaults() HIDConfig {
	if c.ReportSize <= 0 {
		c.ReportSize = 8
	}
	if c.Debounce <= 0 {
		c.Debounce = 20 * time.Millisecond
	}
	if c.Bits == (ButtonMap{}) {
		c.Bits = DefaultButtonMap()
	}
	return c
}

// HIDSource reads button presses from a USB HID device.
//
// It is intentionally dependency-free: the device is opened as a plain file
// and read in fixed-size report chunks. On Linux that matches a hidraw node
// (/dev/hidrawN) whose report carries the three buttons as a bitfield.
type HIDSource struct {
	cfg  HIDConfig
	file *os.File
	log  *log.Logger

	ch   chan Event
	done chan struct{}
	once sync.Once

	mu    sync.Mutex
	state map[Button]bool
	last  map[Button]time.Time
}

// OpenHID opens the HID device described by cfg and starts a reader goroutine.
func OpenHID(cfg HIDConfig, logger *log.Logger) (*HIDSource, error) {
	cfg = cfg.withDefaults()
	if cfg.Path == "" {
		return nil, fmt.Errorf("hmi: no HID device path configured")
	}
	if logger == nil {
		logger = log.Default()
	}
	f, err := os.OpenFile(cfg.Path, os.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("hmi: open HID %s: %w", cfg.Path, err)
	}
	s := &HIDSource{
		cfg:   cfg,
		file:  f,
		log:   logger,
		ch:    make(chan Event, 32),
		done:  make(chan struct{}),
		state: make(map[Button]bool),
		last:  make(map[Button]time.Time),
	}
	go s.readLoop()
	logger.Printf("hmi: HID buttons on %s (%d-byte reports)", cfg.Path, cfg.ReportSize)
	return s, nil
}

// Events returns the channel of button events.
func (s *HIDSource) Events() <-chan Event { return s.ch }

// readLoop polls the device for reports until Close is called.
func (s *HIDSource) readLoop() {
	buf := make([]byte, s.cfg.ReportSize)
	for {
		n, err := s.file.Read(buf)
		if n > 0 {
			s.process(buf, n)
		}
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			// A read error on hidraw is usually transient (EAGAIN/unplug);
			// pause briefly and retry rather than spinning.
			s.log.Printf("hmi: HID read error: %v", err)
			select {
			case <-s.done:
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
}

// process debounces a report and emits press/release events on transitions.
func (s *HIDSource) process(buf []byte, n int) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, bb := range s.cfg.Bits.bits() {
		pressed := bitSet(buf, n, bb.bit)
		if pressed == s.state[bb.button] {
			continue
		}
		if now.Sub(s.last[bb.button]) < s.cfg.Debounce {
			continue
		}
		s.state[bb.button] = pressed
		s.last[bb.button] = now
		kind := KindRelease
		if pressed {
			kind = KindPress
		}
		select {
		case s.ch <- Event{Button: bb.button, Kind: kind, At: now}:
		default:
			// Drop the event if the consumer is behind; the display refresh
			// will resynchronise the visible state.
		}
	}
}

// Close stops the reader and releases the device.
func (s *HIDSource) Close() error {
	var err error
	s.once.Do(func() {
		close(s.done)
		err = s.file.Close()
	})
	return err
}

// bitSet reports whether the given bit index is set in the first n bytes.
func bitSet(buf []byte, n int, bit uint) bool {
	idx := int(bit / 8)
	if idx >= n || idx < 0 {
		return false
	}
	return buf[idx]&(1<<(bit%8)) != 0
}

// NullSource never produces events; it is used when the buttons are disabled.
type NullSource struct {
	ch   chan Event
	once sync.Once
}

// NewNullSource returns an idle source.
func NewNullSource() *NullSource { return &NullSource{ch: make(chan Event)} }

// Events returns a channel that never receives anything.
func (s *NullSource) Events() <-chan Event { return s.ch }

// Close closes the channel.
func (s *NullSource) Close() error {
	s.once.Do(func() { close(s.ch) })
	return nil
}
