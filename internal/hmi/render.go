package hmi

import (
	"context"
	"time"
)

// Snapshot is a JSON-friendly view of the local UI, exposed by the web API so
// a browser can mirror the LCD and inject button events.
type Snapshot struct {
	MenuOpen  bool     `json:"menu_open"`
	Cursor    int      `json:"cursor"`
	Busy      bool     `json:"busy"`
	BusyMsg   string   `json:"busy_message,omitempty"`
	Message   string   `json:"message,omitempty"`
	LastError string   `json:"last_error,omitempty"`
	LastMove  string   `json:"last_move,omitempty"`
	Backlight bool     `json:"backlight"`
	Screen    []string `json:"screen"`
}

// Snapshot returns the current UI state and rendered screen.
func (h *HMI) Snapshot() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	snap := Snapshot{
		MenuOpen:  h.menuOpen,
		Cursor:    h.cursor,
		Busy:      h.busy,
		BusyMsg:   h.busyMsg,
		LastError: h.lastErr,
		LastMove:  h.lastMove,
		Backlight: h.backlit,
		Screen:    append([]string(nil), h.renderLocked()...),
	}
	if time.Now().Before(h.msgUntil) {
		snap.Message = h.message
	}
	return snap
}

// renderLoop redraws the display on a timer and whenever an action requests it.
func (h *HMI) renderLoop(ctx context.Context) {
	ticker := time.NewTicker(h.cfg.Refresh)
	defer ticker.Stop()
	h.renderOnce()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.renderOnce()
		case <-h.wake:
			h.renderOnce()
		}
	}
}

// renderOnce renders and pushes a frame to the display.
func (h *HMI) renderOnce() {
	h.mu.Lock()
	lines := h.renderLocked()
	h.mu.Unlock()
	if err := h.display.Show(lines); err != nil {
		h.log.Printf("hmi: display error: %v", err)
	}
}

// renderLocked builds the current screen. The caller must hold h.mu.
func (h *HMI) renderLocked() []string {
	w, ht := h.cfg.Width, h.cfg.Height
	var lines []string
	switch {
	case h.busy:
		lines = []string{"ChessRobot", h.busyMsg, "Please wait...", ""}
	case h.menuOpen:
		rows := ht - 1
		items := h.menuItems()
		win, off := visibleWindow(items, h.cursor, rows)
		lines = append([]string{"Menu"}, h.menuLines(win, h.cursor, off, rows)...)
	default:
		lines = h.idleLines()
	}
	return padScreen(lines, w, ht)
}

// idleLines renders the default status screen from the shared game state, so
// moves made from the web UI appear on the LCD.
func (h *HMI) idleLines() []string {
	side := "?"
	turn := "No game"
	last := "Last: -"
	robotLine := "OK=menu"

	if h.game != nil {
		st := h.game.State()
		side = titleCase(st.SideToMove)
		// The sides are fixed before the game starts, so the panel names the
		// player of the side it is now up to move.
		who := "you"
		if st.RobotToMove {
			who = "robot"
		}
		turn = side + ": " + who
		switch st.Status {
		case "check":
			turn = side + ": check"
		case "checkmate":
			turn = side + " is mated"
		case "stalemate":
			turn = "Stalemate"
		case "draw_fifty", "draw_material":
			turn = "Draw"
		}
		if n := len(st.MoveHistory); n > 0 {
			last = "Last: " + st.MoveHistory[n-1]
		}
	}

	if time.Now().Before(h.msgUntil) && h.message != "" {
		last = h.message
	} else if h.lastMove != "" {
		last = "Played: " + h.lastMove
	}

	if h.robot != nil && !h.robot.DryRun() {
		robotLine = "OK=menu  ARM"
	} else {
		robotLine = "OK=menu  DRY"
	}

	return []string{"ChessRobot", turn, last, robotLine}
}
