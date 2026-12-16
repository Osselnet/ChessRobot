package vision

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/chessrobot/mcp-server/internal/chess"
)

// Calibration maps board squares onto image pixels.
//
// Corners are the four outer corners of the playing area, ordered clockwise
// starting from the corner nearest square a8:
//
//	Corners[0] near a8 (top-left when White is at the bottom)
//	Corners[1] near h8 (top-right)
//	Corners[2] near h1 (bottom-right)
//	Corners[3] near a1 (bottom-left)
//
// Square centres are obtained by bilinear interpolation of the four corners,
// which is accurate for a fixed overhead camera and needs only a one-time
// calibration (see the /api/vision/calibrate endpoint).
type Calibration struct {
	Corners [4]Point `json:"corners"`
}

// Set reports whether the calibration holds a usable, non-degenerate quad.
func (c Calibration) Set() bool {
	// An all-zero calibration (the config default) means "not calibrated". A
	// single corner may legitimately sit at the image origin (0,0), so only
	// reject the quad when every corner is at the origin.
	zero := 0
	for _, p := range c.Corners {
		if p.X == 0 && p.Y == 0 {
			zero++
		}
	}
	if zero == len(c.Corners) {
		return false
	}
	return c.SquareSize() >= 1
}

// SquareSize returns the average side length of one square in pixels.
func (c Calibration) SquareSize() float64 {
	c0, c1, c2, c3 := c.Corners[0], c.Corners[1], c.Corners[2], c.Corners[3]
	top := math.Hypot(c1.X-c0.X, c1.Y-c0.Y)
	right := math.Hypot(c2.X-c1.X, c2.Y-c1.Y)
	bottom := math.Hypot(c3.X-c2.X, c3.Y-c2.Y)
	left := math.Hypot(c0.X-c3.X, c0.Y-c3.Y)
	return (top + right + bottom + left) / 4 / 8
}

// SquareCenter returns the pixel position of the centre of a square.
func (c Calibration) SquareCenter(file, rank int) (Point, error) {
	if file < 0 || file > 7 || rank < 0 || rank > 7 {
		return Point{}, fmt.Errorf("vision: square out of range (file=%d rank=%d)", file, rank)
	}
	if !c.Set() {
		return Point{}, errors.New("vision: board calibration is not set")
	}
	// u runs a..h left to right, v runs rank 8..1 top to bottom.
	u := (float64(file) + 0.5) / 8
	v := (float64(7-rank) + 0.5) / 8
	top := lerpPoint(c.Corners[0], c.Corners[1], u)
	bottom := lerpPoint(c.Corners[3], c.Corners[2], u)
	return lerpPoint(top, bottom, v), nil
}

// SquareAt maps an image point to the nearest square. ok is false when the
// point is too far from any square centre (i.e. off the board).
func (c Calibration) SquareAt(p Point) (file, rank int, ok bool) {
	if !c.Set() {
		return 0, 0, false
	}
	bestDist := math.Inf(1)
	for f := 0; f < 8; f++ {
		for r := 0; r < 8; r++ {
			center, err := c.SquareCenter(f, r)
			if err != nil {
				continue
			}
			if d := math.Hypot(center.X-p.X, center.Y-p.Y); d < bestDist {
				bestDist, file, rank = d, f, r
			}
		}
	}
	if bestDist > c.SquareSize()*0.75 {
		return 0, 0, false
	}
	return file, rank, true
}

// Result is the outcome of recognising a board from detections.
type Result struct {
	FEN        string             `json:"fen"`
	Board      map[string]string  `json:"board"`
	Confidence map[string]float64 `json:"confidence"`
	Detections []Detection        `json:"detections"`
	Ignored    []Detection        `json:"ignored,omitempty"` // off-board or unknown class
}

// RecognizeBoard maps detections onto squares and builds a FEN string. When two
// detections claim the same square the more confident one wins.
func (c Calibration) RecognizeBoard(dets []Detection, sideToMove string) (Result, error) {
	if !c.Set() {
		return Result{}, errors.New("vision: board calibration is not set")
	}

	var letters [64]byte
	var conf [64]float64
	var best [64]*Detection
	board := make(map[string]string, 64)
	confMap := make(map[string]float64, 64)
	ignored := make([]Detection, 0)

	for i := range dets {
		d := dets[i]
		piece, ok := ParseClass(d.Class)
		if !ok {
			ignored = append(ignored, d)
			continue
		}
		file, rank, ok := c.SquareAt(d.Box.Center())
		if !ok {
			ignored = append(ignored, d)
			continue
		}
		sq := rank*8 + file
		if letters[sq] != 0 {
			if conf[sq] >= d.Confidence {
				// The detection already on the square is at least as
				// confident, so this one is ignored.
				ignored = append(ignored, d)
				continue
			}
			// A more confident detection replaces the previous winner, which
			// is now ignored.
			ignored = append(ignored, *best[sq])
		}
		winner := d
		best[sq] = &winner
		letters[sq] = pieceLetter(piece)
		conf[sq] = d.Confidence
		name := chess.SquareToNotation(file, rank)
		board[name] = ClassLabel(piece)
		confMap[name] = d.Confidence
	}

	side := "w"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sideToMove)), "b") {
		side = "b"
	}

	return Result{
		FEN:        placementFEN(letters) + " " + side + " - - 0 1",
		Board:      board,
		Confidence: confMap,
		Detections: dets,
		Ignored:    ignored,
	}, nil
}

// ParseClass converts a detector class name to a chess piece. It accepts both
// "wP" and "white_pawn" style names (case- and separator-insensitive).
func ParseClass(name string) (chess.Piece, bool) {
	s := strings.ToLower(strings.TrimSpace(name))
	s = strings.NewReplacer("_", "", "-", "", " ", "").Replace(s)
	if s == "" {
		return chess.Piece{}, false
	}

	var color chess.Color
	switch {
	case strings.HasPrefix(s, "white"):
		color, s = chess.White, s[len("white"):]
	case strings.HasPrefix(s, "black"):
		color, s = chess.Black, s[len("black"):]
	case strings.HasPrefix(s, "w"):
		color, s = chess.White, s[1:]
	case strings.HasPrefix(s, "b"):
		color, s = chess.Black, s[1:]
	default:
		return chess.Piece{}, false
	}

	var t chess.PieceType
	switch s {
	case "pawn", "p":
		t = chess.Pawn
	case "rook", "r":
		t = chess.Rook
	case "knight", "n":
		t = chess.Knight
	case "bishop", "b":
		t = chess.Bishop
	case "queen", "q":
		t = chess.Queen
	case "king", "k":
		t = chess.King
	default:
		return chess.Piece{}, false
	}
	return chess.Piece{Type: t, Color: color}, true
}

// ClassLabel renders a piece in the long class-name form, e.g. "white_pawn".
func ClassLabel(p chess.Piece) string {
	return p.Color.String() + "_" + p.Type.String()
}

// pieceLetter returns the FEN letter for a piece, or 0 for an empty piece.
func pieceLetter(p chess.Piece) byte {
	var ch byte
	switch p.Type {
	case chess.Pawn:
		ch = 'P'
	case chess.Knight:
		ch = 'N'
	case chess.Bishop:
		ch = 'B'
	case chess.Rook:
		ch = 'R'
	case chess.Queen:
		ch = 'Q'
	case chess.King:
		ch = 'K'
	default:
		return 0
	}
	if p.Color == chess.Black {
		ch = ch - 'A' + 'a'
	}
	return ch
}

// placementFEN run-length encodes the board letters into the FEN placement
// field (rank 8 first).
func placementFEN(letters [64]byte) string {
	var sb strings.Builder
	for rank := 7; rank >= 0; rank-- {
		empty := 0
		for file := 0; file < 8; file++ {
			ch := letters[rank*8+file]
			if ch == 0 {
				empty++
				continue
			}
			if empty > 0 {
				sb.WriteString(strconv.Itoa(empty))
				empty = 0
			}
			sb.WriteByte(ch)
		}
		if empty > 0 {
			sb.WriteString(strconv.Itoa(empty))
		}
		if rank > 0 {
			sb.WriteByte('/')
		}
	}
	return sb.String()
}

func lerpPoint(a, b Point, t float64) Point {
	return Point{X: a.X + (b.X-a.X)*t, Y: a.Y + (b.Y-a.Y)*t}
}
