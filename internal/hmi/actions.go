package hmi

import (
	"time"
)

// dispatch turns a debounced button event into an action.
func (h *HMI) dispatch(e Event) {
	switch e.Kind {
	case KindLong:
		h.emergencyStop()
	case KindPress:
		h.handlePress(e.Button)
	}
}

// handlePress implements navigation when the menu is open and opens the menu
// from the idle screen.
func (h *HMI) handlePress(b Button) {
	h.mu.Lock()
	if h.busy {
		h.mu.Unlock()
		return
	}
	menuOpen := h.menuOpen
	h.mu.Unlock()

	if !menuOpen {
		if b == ButtonOK {
			h.mu.Lock()
			h.menuOpen = true
			h.cursor = 0
			h.mu.Unlock()
			h.requestRender()
		}
		return
	}

	items := h.menuItems()
	switch b {
	case ButtonNext:
		h.mu.Lock()
		h.cursor = (h.cursor + 1) % len(items)
		h.mu.Unlock()
		h.requestRender()
	case ButtonPrev:
		h.mu.Lock()
		h.cursor = (h.cursor - 1 + len(items)) % len(items)
		h.mu.Unlock()
		h.requestRender()
	case ButtonOK:
		h.mu.Lock()
		cur := h.cursor
		h.menuOpen = false
		h.mu.Unlock()
		items[cur].run(h)
		h.requestRender()
	}
}

// runAsync runs a possibly slow action in the background while showing a
// "busy" screen, so both buttons and the web API remain responsive.
func (h *HMI) runAsync(busyMsg string, fn func() error, done string) {
	h.mu.Lock()
	if h.busy {
		h.mu.Unlock()
		return
	}
	h.busy = true
	h.busyMsg = busyMsg
	h.mu.Unlock()
	h.requestRender()

	go func() {
		err := fn()
		h.mu.Lock()
		h.busy = false
		if err != nil {
			h.lastErr = err.Error()
			h.message = "Err: " + err.Error()
			h.msgUntil = time.Now().Add(4 * time.Second)
		} else {
			h.lastErr = ""
			h.message = done
			h.msgUntil = time.Now().Add(3 * time.Second)
		}
		h.mu.Unlock()
		h.log.Printf("hmi: %s -> %v", busyMsg, err)
		h.requestRender()
	}()
}

// setMessage shows a transient message on the idle screen.
func (h *HMI) setMessage(msg string) {
	h.mu.Lock()
	h.message = msg
	h.msgUntil = time.Now().Add(3 * time.Second)
	h.mu.Unlock()
	h.requestRender()
}

// emergencyStop drives the robot emergency stop; it is triggered by a long
// press of any button.
func (h *HMI) emergencyStop() {
	h.log.Printf("hmi: emergency stop (long press)")
	var err error
	if h.robot != nil {
		err = h.robot.EmergencyStop()
	}
	if err != nil {
		h.setMessage("EStop err")
		return
	}
	h.setMessage("EMERGENCY STOP")
}

// requestRender nudges the render loop to redraw immediately.
func (h *HMI) requestRender() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}
