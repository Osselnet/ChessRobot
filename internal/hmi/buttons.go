// Package hmi drives a local user interface for the chess robot: a 16x4 text
// display and three buttons attached to a small USB HID microcontroller.
//
// The HMI shares the game, robot and engine instances with the HTTP API, so
// the local (buttons) and remote (web) controls always operate on the same
// state: a move played from the browser updates the LCD, and a move triggered
// from the buttons shows up on the next /api/board poll.
package hmi

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Button identifies one of the three physical buttons.
type Button int

const (
	// ButtonOK is the primary action: it opens the menu and confirms the
	// highlighted entry.
	ButtonOK Button = iota
	// ButtonNext moves the selection down (next menu entry).
	ButtonNext
	// ButtonPrev moves the selection up (previous menu entry).
	ButtonPrev
)

func (b Button) String() string {
	switch b {
	case ButtonOK:
		return "ok"
	case ButtonNext:
		return "next"
	case ButtonPrev:
		return "prev"
	}
	return fmt.Sprintf("button(%d)", int(b))
}

// ParseButton parses "ok", "next" or "prev" (case-insensitive).
func ParseButton(s string) (Button, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ok", "select", "enter":
		return ButtonOK, nil
	case "next", "down":
		return ButtonNext, nil
	case "prev", "previous", "up":
		return ButtonPrev, nil
	}
	return 0, fmt.Errorf("unknown button %q (want ok, next or prev)", s)
}

// EventKind distinguishes a press from a release and a long press.
type EventKind int

const (
	// KindPress is emitted when a button goes down.
	KindPress EventKind = iota
	// KindRelease is emitted when a button goes back up.
	KindRelease
	// KindLong is emitted when a button is held past the long-press threshold.
	KindLong
)

func (k EventKind) String() string {
	switch k {
	case KindPress:
		return "press"
	case KindRelease:
		return "release"
	case KindLong:
		return "long"
	}
	return fmt.Sprintf("kind(%d)", int(k))
}

// ParseEventKind parses "press", "release" or "long" (an empty string is a press).
func ParseEventKind(s string) (EventKind, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "press", "down":
		return KindPress, nil
	case "release", "up":
		return KindRelease, nil
	case "long":
		return KindLong, nil
	}
	return 0, fmt.Errorf("unknown event kind %q (want press, release or long)", s)
}

// Event is a single button event.
type Event struct {
	Button Button
	Kind   EventKind
	At     time.Time
}

// Source produces button events until it is closed.
type Source interface {
	Events() <-chan Event
	Close() error
}

// ButtonMap maps the three buttons onto bit positions in the HID input report.
type ButtonMap struct {
	OK   uint `json:"ok_bit"`
	Next uint `json:"next_bit"`
	Prev uint `json:"prev_bit"`
}

// DefaultButtonMap is the reference wiring: OK = bit 0, NEXT = bit 1, PREV = bit 2.
func DefaultButtonMap() ButtonMap { return ButtonMap{OK: 0, Next: 1, Prev: 2} }

type buttonBit struct {
	bit    uint
	button Button
}

// bits returns the configured bit mappings ordered by bit index.
func (m ButtonMap) bits() []buttonBit {
	out := []buttonBit{{m.OK, ButtonOK}, {m.Next, ButtonNext}, {m.Prev, ButtonPrev}}
	sort.Slice(out, func(i, j int) bool { return out[i].bit < out[j].bit })
	return out
}

// MockSource is an in-memory Source used by tests.
type MockSource struct {
	ch   chan Event
	once sync.Once
}

// NewMockSource returns a source whose events can be queued with Emit.
func NewMockSource() *MockSource { return &MockSource{ch: make(chan Event, 32)} }

// Events returns the receive side of the event channel.
func (m *MockSource) Events() <-chan Event { return m.ch }

// Emit queues an event for the consumer.
func (m *MockSource) Emit(e Event) error {
	select {
	case m.ch <- e:
		return nil
	default:
		return fmt.Errorf("hmi: event buffer full")
	}
}

// Close releases the source.
func (m *MockSource) Close() error {
	m.once.Do(func() { close(m.ch) })
	return nil
}
