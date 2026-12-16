package game

import (
	"strings"
	"testing"

	"github.com/chessrobot/mcp-server/internal/chess"
	"github.com/chessrobot/mcp-server/internal/robot"
)

// fakeRobot records the pick-and-place calls the game makes.
type fakeRobot struct {
	moves  []string
	dryRun bool
	tray   []int
}

func (f *fakeRobot) MovePiece(fromFile, fromRank, toFile, toRank int) error {
	f.moves = append(f.moves, squareName(fromFile, fromRank)+squareName(toFile, toRank))
	return nil
}

func (f *fakeRobot) MovePieceToPoint(fromFile, fromRank int, _ robot.Point) error {
	f.moves = append(f.moves, squareName(fromFile, fromRank)+"->tray")
	return nil
}

func (f *fakeRobot) TrayPoint(index int) robot.Point {
	f.tray = append(f.tray, index)
	return robot.Point{}
}

func (f *fakeRobot) DryRun() bool { return f.dryRun }

func squareName(file, rank int) string {
	return string(rune('a'+file)) + string(rune('1'+rank))
}

func TestDefaultSides(t *testing.T) {
	g := New(nil)
	if got := g.HumanColor(); got != chess.White {
		t.Fatalf("human colour = %v, want white", got)
	}
	if got := g.RobotColor(); got != chess.Black {
		t.Fatalf("robot colour = %v, want black", got)
	}
	st := g.State()
	if !st.HumanToMove || st.RobotToMove {
		t.Errorf("human_to_move = %v, robot_to_move = %v", st.HumanToMove, st.RobotToMove)
	}
	if st.HumanSide != "white" || st.RobotSide != "black" {
		t.Errorf("human_side = %q, robot_side = %q", st.HumanSide, st.RobotSide)
	}
}

func TestNewGameChoosesColour(t *testing.T) {
	g := New(nil)
	st, err := g.NewGame(chess.Black)
	if err != nil {
		t.Fatalf("new game: %v", err)
	}
	if st.HumanSide != "black" || st.RobotSide != "white" {
		t.Fatalf("sides = human %q robot %q", st.HumanSide, st.RobotSide)
	}
	// The colour is fixed for the whole game: a reset keeps it.
	if got := g.Reset(); got.HumanSide != "black" {
		t.Errorf("human side after reset = %q", got.HumanSide)
	}
	if _, err := g.NewGame(chess.NoColor); err == nil {
		t.Error("NewGame accepted NoColor")
	}
}

func TestHumanMoveRecordsWithoutRobot(t *testing.T) {
	r := &fakeRobot{}
	g := New(r)

	res, err := g.HumanMove("e2e4")
	if err != nil {
		t.Fatalf("human move: %v", err)
	}
	if res.Executed {
		t.Error("a human move must not be executed by the arm")
	}
	if len(r.moves) != 0 {
		t.Errorf("robot was asked to move for the human: %v", r.moves)
	}
	if !strings.HasPrefix(g.FEN(), "rnbqkbnr/pppppppp/8/8/4P3") {
		t.Errorf("fen after e4 = %s", g.FEN())
	}

	// With the robot to move, a human move is refused.
	if _, err := g.HumanMove("e7e5"); err == nil {
		t.Error("HumanMove accepted a move for the robot's side")
	}
}

func TestEngineMoveRunsOnRobot(t *testing.T) {
	r := &fakeRobot{}
	g := New(r)
	if _, err := g.HumanMove("e2e4"); err != nil {
		t.Fatalf("human move: %v", err)
	}

	// The engine may not move the human's side.
	if _, err := g.EngineMove("d2d4", true); err == nil {
		t.Error("EngineMove accepted a move for the human's side")
	}

	res, err := g.EngineMove("e7e5", true)
	if err != nil {
		t.Fatalf("engine move: %v", err)
	}
	if res.SAN != "e5" {
		t.Errorf("san = %q", res.SAN)
	}
	if len(r.moves) != 1 || r.moves[0] != "e7e5" {
		t.Errorf("robot moves = %v, want [e7e5]", r.moves)
	}
	if !g.HumanToMove() {
		t.Error("after the engine reply the human should be to move")
	}
}
func TestEngineCaptureGoesToTray(t *testing.T) {
	r := &fakeRobot{}
	g := New(r)
	// The engine takes a human piece: e4, d5, a3, dxe4 sends the pawn to the
	// tray, which is what the arm does on a capture.
	steps := []struct{ human, robot string }{
		{"e2e4", "d7d5"},
		{"a2a3", "d5e4"},
	}
	for _, s := range steps {
		if _, err := g.HumanMove(s.human); err != nil {
			t.Fatalf("human move %s: %v", s.human, err)
		}
		if _, err := g.EngineMove(s.robot, true); err != nil {
			t.Fatalf("engine move %s: %v", s.robot, err)
		}
	}
	if len(r.tray) == 0 {
		t.Errorf("a capture was not moved to the tray (moves=%v)", r.moves)
	}
}

func TestSyncFENRecognisesHumanMove(t *testing.T) {
	g := New(nil)

	// The human plays e2e4 by hand; the camera reports the new position.
	const afterE4 = "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq - 0 1"
	res, err := g.SyncFEN(afterE4)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Move != "e2e4" || res.SAN != "e4" {
		t.Fatalf("sync = %+v", res)
	}
	if res.Loaded {
		t.Error("a recognised human move must be recorded, not loaded")
	}
	if got := g.State().MoveHistory; len(got) != 1 || got[0] != "e4" {
		t.Errorf("move history = %v", got)
	}

	// Scanning the position as it stands changes nothing.
	res, err = g.SyncFEN(afterE4)
	if err != nil {
		t.Fatalf("sync unchanged: %v", err)
	}
	if res.Applied || res.Move != "" {
		t.Errorf("unchanged sync = %+v", res)
	}
}

func TestSyncFENLoadsUnknownPosition(t *testing.T) {
	g := New(nil)

	// No single human move leads to this position: it is loaded as scanned.
	res, err := g.SyncFEN("8/8/8/8/8/8/8/K6k w - - 0 1")
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if !res.Loaded || !res.Applied {
		t.Fatalf("sync = %+v", res)
	}
	if got := g.FEN(); !strings.HasPrefix(got, "8/8/8/8/8/8/8/K6k") {
		t.Errorf("fen after load = %s", got)
	}
}

func TestSyncFENIgnoresRobotSide(t *testing.T) {
	g := New(nil)
	if _, err := g.HumanMove("e2e4"); err != nil {
		t.Fatalf("human move: %v", err)
	}

	// The robot's side is moved by the arm, so a scan that still shows White
	// to move is loaded rather than mistaken for a human move.
	res, err := g.SyncFEN("rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 0 1")
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if res.Move != "" {
		t.Errorf("sync recorded a human move for the robot's side: %+v", res)
	}
}

func TestParseColor(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want chess.Color
	}{{"white", chess.White}, {"WHITE", chess.White}, {" w ", chess.White}, {"black", chess.Black}, {"b", chess.Black}} {
		got, err := ParseColor(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseColor(%q) = %v, %v", tc.in, got, err)
		}
	}
	if _, err := ParseColor("green"); err == nil {
		t.Error("ParseColor accepted an invalid colour")
	}
}
