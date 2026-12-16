package vision

import (
	"strings"
	"testing"

	"github.com/chessrobot/mcp-server/internal/chess"
)

// axisAligned returns a calibration for a board drawn in an 800x800 image with
// White at the bottom: a8 top-left, h1 bottom-right.
func axisAligned() Calibration {
	return Calibration{Corners: [4]Point{
		{X: 0, Y: 0}, {X: 800, Y: 0}, {X: 800, Y: 800}, {X: 0, Y: 800},
	}}
}

func TestCalibrationSet(t *testing.T) {
	if !axisAligned().Set() {
		t.Error("axis-aligned quad should be valid")
	}
	if (Calibration{}).Set() {
		t.Error("zero calibration must be invalid")
	}
}

func TestSquareCenters(t *testing.T) {
	cal := axisAligned()
	if got := cal.SquareSize(); got != 100 {
		t.Errorf("square size = %v, want 100", got)
	}

	cases := []struct {
		file, rank int
		want       Point
	}{
		{0, 0, Point{50, 750}},  // a1
		{7, 0, Point{750, 750}}, // h1
		{0, 7, Point{50, 50}},   // a8
		{7, 7, Point{750, 50}},  // h8
	}
	for _, tc := range cases {
		got, err := cal.SquareCenter(tc.file, tc.rank)
		if err != nil {
			t.Fatalf("center(%d,%d): %v", tc.file, tc.rank, err)
		}
		if got != tc.want {
			t.Errorf("center(%d,%d) = %+v, want %+v", tc.file, tc.rank, got, tc.want)
		}
	}
}

func TestSquareAt(t *testing.T) {
	cal := axisAligned()
	file, rank, ok := cal.SquareAt(Point{X: 750, Y: 750})
	if !ok || file != 7 || rank != 0 {
		t.Errorf("SquareAt(h1) = (%d,%d,%v)", file, rank, ok)
	}
	if _, _, ok := cal.SquareAt(Point{X: 4000, Y: 4000}); ok {
		t.Error("a point far off the board should not map to a square")
	}
}

func TestRecognizeStartPosition(t *testing.T) {
	cal := axisAligned()
	dets := StartPositionDetections(cal)
	res, err := cal.RecognizeBoard(dets, "w")
	if err != nil {
		t.Fatalf("recognize: %v", err)
	}
	want := strings.Split(chess.StartFEN, " ")[0]
	if got := strings.Split(res.FEN, " ")[0]; got != want {
		t.Errorf("placement = %s, want %s", got, want)
	}
	if len(res.Board) != 32 {
		t.Errorf("recognised %d pieces, want 32", len(res.Board))
	}
	if res.Board["e1"] != "white_king" || res.Board["d8"] != "black_queen" {
		t.Errorf("unexpected board: e1=%q d8=%q", res.Board["e1"], res.Board["d8"])
	}
}

func TestRecognizeBoardHighestConfidenceWins(t *testing.T) {
	cal := axisAligned()
	low, _ := DetectionAt(cal, 4, 3, "white_pawn", 0.4)
	high, _ := DetectionAt(cal, 4, 3, "black_knight", 0.9)
	res, err := cal.RecognizeBoard([]Detection{low, high}, "w")
	if err != nil {
		t.Fatalf("recognize: %v", err)
	}
	if res.Board["e4"] != "black_knight" {
		t.Errorf("e4 = %q, want black_knight", res.Board["e4"])
	}
	if len(res.Ignored) != 1 {
		t.Errorf("ignored = %d, want 1", len(res.Ignored))
	}
}

func TestRecognizeBoardSideToMove(t *testing.T) {
	cal := axisAligned()
	res, err := cal.RecognizeBoard(nil, "black")
	if err != nil {
		t.Fatalf("recognize: %v", err)
	}
	if !strings.HasSuffix(res.FEN, " b - - 0 1") {
		t.Errorf("fen = %s, want black to move", res.FEN)
	}
}

func TestParseClass(t *testing.T) {
	valid := map[string]chess.Piece{
		"wP":           {Type: chess.Pawn, Color: chess.White},
		"bN":           {Type: chess.Knight, Color: chess.Black},
		"white_queen":  {Type: chess.Queen, Color: chess.White},
		"black-king":   {Type: chess.King, Color: chess.Black},
		"white bishop": {Type: chess.Bishop, Color: chess.White},
		"br":           {Type: chess.Rook, Color: chess.Black},
	}
	for name, want := range valid {
		got, ok := ParseClass(name)
		if !ok || got != want {
			t.Errorf("ParseClass(%q) = %+v, %v; want %+v", name, got, ok, want)
		}
	}
	for _, bad := range []string{"", "x", "white_dragon", "pawn"} {
		if _, ok := ParseClass(bad); ok {
			t.Errorf("ParseClass(%q) should fail", bad)
		}
	}
}
