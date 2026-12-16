package hmi

import (
	"fmt"
)

// menuItem is one entry of the on-device menu.
type menuItem struct {
	label string
	run   func(h *HMI)
}

// menuItems is the ordered list of local actions. The menu wraps around, so
// NEXT from the last entry returns to the first and PREV goes the other way.
func (h *HMI) menuItems() []menuItem {
	return []menuItem{
		{"New game", func(h *HMI) {
			h.game.Reset()
			h.setMessage("New game")
		}},
		{"Engine move", func(h *HMI) { h.runEngineMove() }},
		{"Scan board", func(h *HMI) { h.runScanBoard() }},
		{"Home robot", func(h *HMI) {
			h.runAsync("Homing...", func() error { return h.robot.HomeRobot() }, "Homed")
		}},
		{"Calibrate", func(h *HMI) {
			h.runAsync("Calibrating...", func() error { return h.robot.CalibrateRobot() }, "Calibrated")
		}},
		{"Open gripper", func(h *HMI) { h.runGrip(false) }},
		{"Close gripper", func(h *HMI) { h.runGrip(true) }},
		{"Backlight", func(h *HMI) { h.toggleBacklight() }},
		{"About", func(h *HMI) { h.setMessage(h.aboutText()) }},
	}
}

// runEngineMove asks the engine for a move, then plays it via the shared game
// state (so the web API and the LCD stay in sync).
func (h *HMI) runEngineMove() {
	if h.engine == nil {
		h.setMessage("No engine")
		return
	}
	h.runAsync("Thinking...", func() error {
		best, err := h.engine.BestMove(h.game.FEN(), nil)
		if err != nil {
			return err
		}
		if best == "" || best == "(none)" {
			return fmt.Errorf("no move")
		}
		res, err := h.game.Move(best, true)
		if err != nil {
			return err
		}
		h.lastMove = res.SAN
		return nil
	}, "Played")
}

// runScanBoard captures the physical board with the camera, recognises the
// pieces and loads the result into the shared game state.
func (h *HMI) runScanBoard() {
	if h.vision == nil {
		h.setMessage("No camera")
		return
	}
	h.runAsync("Scanning...", func() error {
		fen, err := h.vision.ScanBoard()
		if err != nil {
			return err
		}
		if _, err := h.game.LoadFEN(fen); err != nil {
			return err
		}
		return nil
	}, "Board synced")
}

// runGrip opens (open=true) or closes the gripper servo.
func (h *HMI) runGrip(closed bool) {
	verb := "Open"
	if closed {
		verb = "Close"
	}
	h.runAsync(verb+"ing...", func() error { return h.robot.SetGrip(closed) }, verb+"ed")
}

// toggleBacklight flips the LCD backlight.
func (h *HMI) toggleBacklight() {
	h.mu.Lock()
	h.backlit = !h.backlit
	on := h.backlit
	h.mu.Unlock()
	if h.display != nil {
		_ = h.display.Backlight(on)
	}
	if on {
		h.setMessage("Backlight on")
	} else {
		h.setMessage("Backlight off")
	}
}

// aboutText is shown by the About menu entry.
func (h *HMI) aboutText() string {
	return "ChessRobot HMI"
}

// visibleWindow returns the slice of items that fits on screen together with
// the offset that keeps the cursor visible.
func visibleWindow(items []menuItem, cursor, rows int) ([]menuItem, int) {
	if rows <= 0 {
		rows = 1
	}
	if len(items) <= rows {
		return items, 0
	}
	offset := 0
	if cursor >= rows {
		offset = cursor - rows + 1
	}
	if offset > len(items)-rows {
		offset = len(items) - rows
	}
	return items[offset : offset+rows], offset
}

// menuLines renders the menu with the cursor marked by '>'.
func (h *HMI) menuLines(items []menuItem, cursor, offset, rows int) []string {
	lines := make([]string, 0, rows)
	for i, it := range items {
		marker := "  "
		if offset+i == cursor {
			marker = "> "
		}
		lines = append(lines, marker+it.label)
	}
	return lines
}
