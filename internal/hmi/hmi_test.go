package hmi

import (
	"io"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/chessrobot/mcp-server/internal/game"
	"github.com/chessrobot/mcp-server/internal/robot"
)

func testLogger() *log.Logger { return log.New(io.Discard, "", 0) }

func newTestHMI(t *testing.T) (*HMI, *game.Game, *MemoryDisplay, *MockSource) {
	t.Helper()
	ctrl := robot.NewController(nil, robot.DefaultConfig(), robot.DefaultDimensions())
	g := game.New(ctrl)
	disp := NewMemoryDisplay()
	src := NewMockSource()
	h := New(Config{Width: 16, Height: 4, LongPress: 50 * time.Millisecond}, disp, src, g, ctrl, nil, testLogger())
	return h, g, disp, src
}

// click sends a short press (press then immediate release).
func click(h *HMI, b Button) {
	now := time.Now()
	h.handleEvent(Event{Button: b, Kind: KindPress, At: now})
	h.handleEvent(Event{Button: b, Kind: KindRelease, At: now.Add(time.Millisecond)})
}

func TestPadLineAndScreen(t *testing.T) {
	if got := padLine("ab", 4); got != "ab  " {
		t.Errorf("padLine pad = %q", got)
	}
	if got := padLine("abcdef", 4); got != "abcd" {
		t.Errorf("padLine truncate = %q", got)
	}
	scr := padScreen([]string{"x"}, 3, 4)
	if len(scr) != 4 {
		t.Fatalf("padScreen height = %d", len(scr))
	}
	for i, l := range scr {
		if runeLen(l) != 3 {
			t.Errorf("line %d width = %d (%q)", i, runeLen(l), l)
		}
	}
}

func TestParseButtonAndKind(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Button
	}{{"ok", ButtonOK}, {"NEXT", ButtonNext}, {"prev", ButtonPrev}, {"up", ButtonPrev}} {
		got, err := ParseButton(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseButton(%q) = %v, %v", tc.in, got, err)
		}
	}
	if _, err := ParseButton("sideways"); err == nil {
		t.Error("ParseButton accepted an invalid button")
	}
	if k, err := ParseEventKind(""); err != nil || k != KindPress {
		t.Errorf("ParseEventKind(\"\") = %v, %v", k, err)
	}
	if k, err := ParseEventKind("long"); err != nil || k != KindLong {
		t.Errorf("ParseEventKind(long) = %v, %v", k, err)
	}
}

func TestBitSet(t *testing.T) {
	buf := []byte{0b0000_0101, 0b0000_0010}
	if !bitSet(buf, len(buf), 0) || !bitSet(buf, len(buf), 2) {
		t.Error("expected bits 0 and 2 set")
	}
	if bitSet(buf, len(buf), 1) {
		t.Error("bit 1 should be clear")
	}
	if !bitSet(buf, len(buf), 9) {
		t.Error("bit 9 should be set in the second byte")
	}
	if bitSet(buf, len(buf), 100) {
		t.Error("out-of-range bit should be false")
	}
}

func TestHIDSourceProcess(t *testing.T) {
	s := &HIDSource{
		cfg:   HIDConfig{ReportSize: 8, Bits: DefaultButtonMap(), Debounce: time.Millisecond}.withDefaults(),
		ch:    make(chan Event, 8),
		state: map[Button]bool{},
		last:  map[Button]time.Time{},
	}

	s.process([]byte{0x01, 0, 0, 0, 0, 0, 0, 0}, 8) // OK down
	ev := <-s.ch
	if ev.Button != ButtonOK || ev.Kind != KindPress {
		t.Fatalf("first event = %+v", ev)
	}

	time.Sleep(2 * time.Millisecond)
	s.process([]byte{0x01, 0, 0, 0, 0, 0, 0, 0}, 8) // no change: no event
	select {
	case e := <-s.ch:
		t.Fatalf("unexpected event on unchanged report: %+v", e)
	default:
	}

	time.Sleep(2 * time.Millisecond)
	s.process([]byte{0x00, 0, 0, 0, 0, 0, 0, 0}, 8) // OK up
	ev = <-s.ch
	if ev.Button != ButtonOK || ev.Kind != KindRelease {
		t.Fatalf("release event = %+v", ev)
	}
}

func TestMenuNavigation(t *testing.T) {
	h, _, disp, _ := newTestHMI(t)

	// Idle screen shows the game state.
	h.renderOnce()
	if !strings.HasPrefix(disp.Lines()[0], "ChessRobot") {
		t.Fatalf("idle line 0 = %q", disp.Lines()[0])
	}

	// OK opens the menu.
	click(h, ButtonOK)
	h.renderOnce()
	snap := h.Snapshot()
	if !snap.MenuOpen || snap.Cursor != 0 {
		t.Fatalf("menu not opened: %+v", snap)
	}
	if !strings.HasPrefix(disp.Lines()[0], "Menu") {
		t.Fatalf("menu title = %q", disp.Lines()[0])
	}
	if !strings.Contains(strings.Join(disp.Lines(), "\n"), "> New game") {
		t.Fatalf("cursor not on first item: %v", disp.Lines())
	}

	// NEXT moves the cursor down.
	click(h, ButtonNext)
	h.renderOnce()
	if got := h.Snapshot().Cursor; got != 1 {
		t.Fatalf("cursor after next = %d", got)
	}
	if !strings.Contains(strings.Join(disp.Lines(), "\n"), "> Engine move") {
		t.Fatalf("cursor not moved: %v", disp.Lines())
	}

	// PREV wraps back to the last item.
	click(h, ButtonPrev)
	click(h, ButtonPrev)
	if got := h.Snapshot().Cursor; got != len(h.menuItems())-1 {
		t.Fatalf("wrap cursor = %d", got)
	}
}

func TestLongPressEmergencyStop(t *testing.T) {
	h, _, _, _ := newTestHMI(t)
	now := time.Now()
	h.handleEvent(Event{Button: ButtonOK, Kind: KindPress, At: now})
	h.handleEvent(Event{Button: ButtonOK, Kind: KindRelease, At: now.Add(200 * time.Millisecond)})

	snap := h.Snapshot()
	if snap.Message != "EMERGENCY STOP" {
		t.Fatalf("message = %q, want emergency stop", snap.Message)
	}
	if snap.MenuOpen {
		t.Fatal("long press should not open the menu")
	}
}

func TestSharedStateReflectedOnScreen(t *testing.T) {
	h, g, disp, _ := newTestHMI(t)

	// A move made through the shared game (as the web API would) must show up.
	if _, err := g.Move("e2e4", false); err != nil {
		t.Fatalf("move: %v", err)
	}
	h.renderOnce()
	screen := strings.Join(disp.Lines(), "\n")
	if !strings.Contains(screen, "Last: e4") {
		t.Fatalf("screen missing last move:\n%s", screen)
	}
	if !strings.Contains(screen, "Black") {
		t.Fatalf("screen missing side to move:\n%s", screen)
	}
}

func TestNewGameResetsBoard(t *testing.T) {
	h, g, _, _ := newTestHMI(t)
	if _, err := g.Move("e2e4", false); err != nil {
		t.Fatalf("move: %v", err)
	}
	items := h.menuItems()
	items[0].run(h) // "New game"
	if got := g.FEN(); !strings.HasPrefix(got, "rnbqkbnr/pppppppp") {
		t.Fatalf("fen after new game = %s", got)
	}
}

func TestInjectQueue(t *testing.T) {
	h, _, _, src := newTestHMI(t)
	if err := src.Emit(Event{Button: ButtonNext, Kind: KindPress}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	// Inject takes an event and queues it (non-blocking).
	if err := h.Inject(Event{Button: ButtonOK, Kind: KindPress}); err != nil {
		t.Fatalf("inject: %v", err)
	}
}
