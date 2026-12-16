package hmi

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/chessrobot/mcp-server/internal/game"
	"github.com/chessrobot/mcp-server/internal/robot"
)

// Engine is the subset of the UCI engine the HMI uses to play a move.
type Engine interface {
	BestMove(fen string, moves []string) (string, error)
	Name() string
}

// Vision is the subset of the piece-recognition service the HMI uses to sync
// the logical board with the physical one.
type Vision interface {
	// ScanBoard captures a frame from the camera and returns the recognised
	// position as a FEN string.
	ScanBoard() (string, error)
}

// Config controls the local display and buttons.
type Config struct {
	// Enabled turns the local UI on.
	Enabled bool
	// Width and Height are the LCD dimensions in characters (16x4 by default).
	Width  int
	Height int
	// LongPress is how long a button must be held to count as a long press
	// (emergency stop). Defaults to 800ms.
	LongPress time.Duration
	// Refresh is how often the idle screen is redrawn from the shared game
	// state, so web-driven changes appear on the LCD. Defaults to 500ms.
	Refresh time.Duration
	// Backlight is the initial backlight state.
	Backlight bool
}

// withDefaults fills unset fields.
func (c Config) withDefaults() Config {
	if c.Width <= 0 {
		c.Width = 16
	}
	if c.Height <= 0 {
		c.Height = 4
	}
	if c.LongPress <= 0 {
		c.LongPress = 800 * time.Millisecond
	}
	if c.Refresh <= 0 {
		c.Refresh = 500 * time.Millisecond
	}
	return c
}

// HMI drives the local display and buttons. It shares the game, robot and
// engine instances with the HTTP API, so a move played locally is visible to
// web clients and vice versa.
type HMI struct {
	cfg     Config
	display Display
	source  Source
	game    *game.Game
	robot   *robot.Controller
	engine  Engine
	vision  Vision
	log     *log.Logger

	events chan Event
	wake   chan struct{}

	mu       sync.Mutex
	menuOpen bool
	cursor   int
	busy     bool
	busyMsg  string
	message  string
	msgUntil time.Time
	lastMove string
	lastErr  string
	backlit  bool
	pending  map[Button]time.Time

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New builds an HMI. display, source, engine and logger may be nil; sensible
// no-op implementations are substituted.
func New(cfg Config, display Display, source Source, g *game.Game, r *robot.Controller, eng Engine, logger *log.Logger) *HMI {
	if display == nil {
		display = NoopDisplay{}
	}
	if logger == nil {
		logger = log.Default()
	}
	c := cfg.withDefaults()
	return &HMI{
		cfg:     c,
		display: display,
		source:  source,
		game:    g,
		robot:   r,
		engine:  eng,
		log:     logger,
		events:  make(chan Event, 64),
		wake:    make(chan struct{}, 1),
		backlit: c.Backlight,
		pending: make(map[Button]time.Time),
	}
}

// SetVision attaches the piece-recognition service used by the "Scan board"
// menu entry. Call it before Start.
func (h *HMI) SetVision(v Vision) { h.vision = v }

// Start launches the background loops. It returns immediately.
func (h *HMI) Start(ctx context.Context) {
	ctx, h.cancel = context.WithCancel(ctx)
	_ = h.display.Backlight(h.cfg.Backlight)

	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.sourceLoop(ctx)
	}()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.eventLoop(ctx)
	}()
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.renderLoop(ctx)
	}()

	h.log.Printf("hmi: started (%dx%d display)", h.cfg.Width, h.cfg.Height)
}

// Stop shuts the loops down and releases the input source.
func (h *HMI) Stop() {
	if h.cancel != nil {
		h.cancel()
	}
	if h.source != nil {
		_ = h.source.Close()
	}
	h.wg.Wait()
	_ = h.display.Clear()
}

// sourceLoop forwards events produced by the input source into the internal
// queue.
func (h *HMI) sourceLoop(ctx context.Context) {
	if h.source == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-h.source.Events():
			if !ok {
				return
			}
			h.Inject(e)
		}
	}
}

// Inject queues a button event for processing. It is used by the HID source,
// by tests and by the web API's /api/hmi/event endpoint.
func (h *HMI) Inject(e Event) error {
	if e.At.IsZero() {
		e.At = time.Now()
	}
	select {
	case h.events <- e:
		return nil
	default:
		return fmt.Errorf("hmi: event queue full")
	}
}

// eventLoop applies deb/ long-press logic and dispatches actions.
func (h *HMI) eventLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-h.events:
			h.handleEvent(e)
		}
	}
}

// handleEvent turns raw press/release events into actions, emitting a long
// press (emergency stop) when the button was held long enough.
func (h *HMI) handleEvent(e Event) {
	switch e.Kind {
	case KindPress:
		h.mu.Lock()
		h.pending[e.Button] = e.At
		h.mu.Unlock()
	case KindLong:
		h.mu.Lock()
		delete(h.pending, e.Button)
		h.mu.Unlock()
		h.dispatch(Event{Button: e.Button, Kind: KindLong, At: e.At})
	case KindRelease:
		h.mu.Lock()
		at, ok := h.pending[e.Button]
		delete(h.pending, e.Button)
		threshold := h.cfg.LongPress
		h.mu.Unlock()
		if !ok {
			return
		}
		if e.At.Sub(at) >= threshold {
			h.dispatch(Event{Button: e.Button, Kind: KindLong, At: e.At})
			return
		}
		h.dispatch(Event{Button: e.Button, Kind: KindPress, At: e.At})
	}
}
