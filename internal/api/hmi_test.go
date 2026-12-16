package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/chessrobot/mcp-server/internal/game"
	"github.com/chessrobot/mcp-server/internal/hmi"
	"github.com/chessrobot/mcp-server/internal/robot"
)

func TestHMIUnavailable(t *testing.T) {
	s, _ := newTestServer(t, false)
	rec := do(t, s, http.MethodGet, "/api/hmi", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	rec = do(t, s, http.MethodPost, "/api/hmi/event", `{"button":"ok"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("event status = %d, want 503", rec.Code)
	}
}

func TestHMIEndpoints(t *testing.T) {
	ctrl := robot.NewController(nil, robot.DefaultConfig(), robot.DefaultDimensions())
	g := game.New(ctrl)
	panel := hmi.New(
		hmi.Config{Width: 16, Height: 4, Refresh: 20 * time.Millisecond},
		hmi.NewMemoryDisplay(),
		hmi.NewMockSource(),
		g, ctrl, nil, nil,
	)
	panel.Start(context.Background())
	t.Cleanup(panel.Stop)

	s := NewServer(Options{Game: g, Robot: ctrl, HMI: panel})

	rec := do(t, s, http.MethodGet, "/api/hmi", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	snap := decode[hmi.Snapshot](t, rec)
	if len(snap.Screen) != 4 {
		t.Fatalf("screen = %v", snap.Screen)
	}
	if snap.MenuOpen {
		t.Fatalf("menu should start closed: %+v", snap)
	}

	// Simulate a physical OK press: the menu should open shortly after.
	rec = do(t, s, http.MethodPost, "/api/hmi/event", `{"button":"ok"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("event status = %d, body=%s", rec.Code, rec.Body.String())
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		rec = do(t, s, http.MethodGet, "/api/hmi", "")
		snap = decode[hmi.Snapshot](t, rec)
		if snap.MenuOpen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("menu never opened: %+v", snap)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Unknown buttons are rejected.
	rec = do(t, s, http.MethodPost, "/api/hmi/event", `{"button":"bogus"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad button status = %d, want 400", rec.Code)
	}
}
