package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chessrobot/mcp-server/internal/engine"
	"github.com/chessrobot/mcp-server/internal/game"
	"github.com/chessrobot/mcp-server/internal/robot"
)

// TestMain lets the test binary double as a fake UCI engine so the engine
// endpoints can be exercised without a Stockfish install.
func TestMain(m *testing.M) {
	if os.Getenv("GO_FAKE_ENGINE") == "1" {
		fakeEngine()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeEngine() {
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		switch line := strings.TrimSpace(in.Text()); {
		case line == "uci":
			fmt.Fprintln(out, "id name FakeFish 1.0")
			fmt.Fprintln(out, "id author tests")
			fmt.Fprintln(out, "uciok")
		case line == "isready":
			fmt.Fprintln(out, "readyok")
		case strings.HasPrefix(line, "go"):
			fmt.Fprintln(out, "info depth 1 multipv 1 score cp 20 nodes 20 nps 20000 time 1 pv e2e4 e7e5")
			fmt.Fprintln(out, "bestmove e2e4 ponder e7e5")
		case line == "quit":
			return
		}
		out.Flush()
	}
}

// newTestServer builds an API server with a dry-run robot, a logical game and
// an optional engine backed by the fake engine process.
func newTestServer(t *testing.T, withEngine bool) (*Server, *game.Game) {
	t.Helper()

	controller := robot.NewController(nil, robot.DefaultConfig(), robot.DefaultDimensions())
	g := game.New(controller)

	var eng *engine.Engine
	if withEngine {
		e := engine.New(engine.Options{
			Path: os.Args[0],
			Env:  append(os.Environ(), "GO_FAKE_ENGINE=1"),
		})
		if err := e.Start(); err != nil {
			t.Fatalf("start fake engine: %v", err)
		}
		t.Cleanup(func() { _ = e.Close() })
		eng = e
	}

	return NewServer(Options{Engine: eng, Game: g, Robot: controller}), g
}

// do performs an HTTP request against the server handler.
func do(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v (body=%s)", rec.Body.String(), err, rec.Body.String())
	}
	return v
}

func TestHealth(t *testing.T) {
	s, _ := newTestServer(t, false)
	rec := do(t, s, http.MethodGet, "/api/health", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	got := decode[struct {
		Status string `json:"status"`
		DryRun bool   `json:"dry_run"`
	}](t, rec)
	if got.Status != "ok" || !got.DryRun {
		t.Errorf("health = %+v", got)
	}
}

func TestBoardAndMove(t *testing.T) {
	s, g := newTestServer(t, false)

	rec := do(t, s, http.MethodGet, "/api/board", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("board status = %d", rec.Code)
	}
	board := decode[game.State](t, rec)
	if board.SideToMove != "white" || !strings.HasPrefix(board.FEN, "rnbqkbnr") {
		t.Errorf("initial board = %+v", board)
	}

	// Play a legal move (execute=false so no hardware is consulted).
	rec = do(t, s, http.MethodPost, "/api/move", `{"move":"e2e4","execute":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("move status = %d, body=%s", rec.Code, rec.Body.String())
	}
	mv := decode[game.MoveResult](t, rec)
	if mv.SAN != "e4" || mv.Move != "e2e4" {
		t.Errorf("move result = %+v", mv)
	}
	if mv.State.SideToMove != "black" {
		t.Errorf("side to move after e4 = %s", mv.State.SideToMove)
	}
	if got := g.FEN(); !strings.HasPrefix(got, "rnbqkbnr/pppppppp/8/8/4P3") {
		t.Errorf("fen after e4 = %s", got)
	}

	// An illegal move is rejected with 422.
	rec = do(t, s, http.MethodPost, "/api/move", `{"move":"e2e5"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("illegal move status = %d, want 422", rec.Code)
	}
}

func TestMovesEndpoint(t *testing.T) {
	s, _ := newTestServer(t, false)

	rec := do(t, s, http.MethodGet, "/api/moves", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	all := decode[struct {
		Moves []string `json:"moves"`
	}](t, rec)
	if len(all.Moves) != 20 {
		t.Errorf("startpos has %d moves, want 20", len(all.Moves))
	}

	rec = do(t, s, http.MethodGet, "/api/moves?square=e2", "")
	one := decode[struct {
		Moves []string `json:"moves"`
	}](t, rec)
	if len(one.Moves) != 2 {
		t.Errorf("e2 has %d moves, want 2 (%v)", len(one.Moves), one.Moves)
	}

	rec = do(t, s, http.MethodGet, "/api/moves?square=z9", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad square status = %d, want 400", rec.Code)
	}
}

func TestBoardResetAndLoad(t *testing.T) {
	s, _ := newTestServer(t, false)

	do(t, s, http.MethodPost, "/api/move", `{"move":"e2e4","execute":false}`)
	rec := do(t, s, http.MethodPost, "/api/board/reset", "")
	st := decode[game.State](t, rec)
	if !strings.HasPrefix(st.FEN, "rnbqkbnr/pppppppp") {
		t.Errorf("after reset fen = %s", st.FEN)
	}

	rec = do(t, s, http.MethodPost, "/api/board/load", `{"fen":"8/8/8/8/8/8/8/K6k w - - 0 1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("load status = %d, body=%s", rec.Code, rec.Body.String())
	}

	rec = do(t, s, http.MethodPost, "/api/board/load", `{"fen":"not a fen"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad fen status = %d, want 400", rec.Code)
	}
}

func TestRobotEndpointsDryRun(t *testing.T) {
	s, _ := newTestServer(t, false)

	rec := do(t, s, http.MethodGet, "/api/robot/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	if rec = do(t, s, http.MethodPost, "/api/robot/home", ""); rec.Code != http.StatusOK {
		t.Errorf("home status = %d", rec.Code)
	}
	if rec = do(t, s, http.MethodPost, "/api/robot/calibrate", ""); rec.Code != http.StatusOK {
		t.Errorf("calibrate status = %d", rec.Code)
	}
	if rec = do(t, s, http.MethodPost, "/api/robot/grip", `{"action":"close"}`); rec.Code != http.StatusOK {
		t.Errorf("grip status = %d", rec.Code)
	}
	if rec = do(t, s, http.MethodPost, "/api/robot/grip", `{"action":"squeeze"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("bad grip status = %d, want 400", rec.Code)
	}
	if rec = do(t, s, http.MethodPost, "/api/robot/move", `{"from":"a1","to":"a2"}`); rec.Code != http.StatusOK {
		t.Errorf("robot move status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec = do(t, s, http.MethodPost, "/api/robot/raw", `{"command":"M114"}`); rec.Code != http.StatusOK {
		t.Errorf("raw status = %d", rec.Code)
	}
}

func TestEngineUnavailable(t *testing.T) {
	s, _ := newTestServer(t, false)
	rec := do(t, s, http.MethodPost, "/api/engine/analyze", `{"fen":"startpos"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestEngineEndpoints(t *testing.T) {
	s, _ := newTestServer(t, true)

	rec := do(t, s, http.MethodGet, "/api/engine", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("engine info status = %d", rec.Code)
	}
	info := decode[map[string]string](t, rec)
	if info["name"] != "FakeFish 1.0" {
		t.Errorf("engine name = %q", info["name"])
	}

	rec = do(t, s, http.MethodPost, "/api/engine/bestmove", `{"fen":"startpos","depth":2}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("bestmove status = %d, body=%s", rec.Code, rec.Body.String())
	}
	bm := decode[struct {
		BestMove string `json:"best_move"`
	}](t, rec)
	if bm.BestMove != "e2e4" {
		t.Errorf("best move = %q, want e2e4", bm.BestMove)
	}

	rec = do(t, s, http.MethodPost, "/api/engine/analyze", `{"fen":"startpos","depth":2}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("analyze status = %d, body=%s", rec.Code, rec.Body.String())
	}
	an := decode[analyzeResponse](t, rec)
	if an.BestMove != "e2e4" || len(an.Lines) == 0 {
		t.Errorf("analyze = %+v", an)
	}

	// Engine plays the current position and records the move.
	rec = do(t, s, http.MethodPost, "/api/engine/play", `{"depth":2,"execute":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("play status = %d, body=%s", rec.Code, rec.Body.String())
	}
	play := decode[struct {
		Move game.MoveResult `json:"move"`
	}](t, rec)
	if play.Move.SAN != "e4" {
		t.Errorf("played move = %+v", play.Move)
	}
}

func TestCORSPreflight(t *testing.T) {
	s, _ := newTestServer(t, false)
	rec := do(t, s, http.MethodOptions, "/api/board", "")
	if rec.Code != http.StatusNoContent {
		t.Errorf("preflight status = %d, want 204", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("missing CORS header")
	}
}

func TestIndexPage(t *testing.T) {
	s, _ := newTestServer(t, false)
	rec := do(t, s, http.MethodGet, "/", "")
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("ChessRobot Server")) {
		t.Errorf("index status = %d", rec.Code)
	}
	rec = do(t, s, http.MethodGet, "/nope", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown path status = %d, want 404", rec.Code)
	}
}
