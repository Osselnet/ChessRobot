// Package game couples the chess rules engine with the physical robot arm.
//
// The game owns the authoritative position. A move is first executed on the
// hardware (pick-and-place, including moving any captured piece to the tray)
// and then recorded on the board, so the physical and logical states stay in
// step.
package game

import (
	"fmt"
	"sync"

	"github.com/chessrobot/mcp-server/internal/chess"
	"github.com/chessrobot/mcp-server/internal/robot"
)

// Robot is the subset of the arm controller the game needs.
type Robot interface {
	MovePiece(fromFile, fromRank, toFile, toRank int) error
	MovePieceToPoint(fromFile, fromRank int, target robot.Point) error
	TrayPoint(index int) robot.Point
	DryRun() bool
}

// Game is the authoritative chess game tied to the arm.
type Game struct {
	mu       sync.Mutex
	board    *chess.Board
	robot    Robot
	captured []chess.Piece
	san      []string
}

// New creates a game in the standard opening position. r may be nil for a
// purely logical game (no hardware moves).
func New(r Robot) *Game {
	return &Game{board: chess.NewBoard(), robot: r}
}

// State is a JSON-friendly snapshot of the game.
type State struct {
	FEN           string            `json:"fen"`
	SideToMove    string            `json:"side_to_move"`
	Status        string            `json:"status"`
	InCheck       bool              `json:"in_check"`
	GameOver      bool              `json:"game_over"`
	Halfmove      int               `json:"halfmove_clock"`
	Fullmove      int               `json:"fullmove_number"`
	LegalMoves    []string          `json:"legal_moves"`
	Board         map[string]string `json:"board"`
	Ascii         string            `json:"ascii"`
	MoveHistory   []string          `json:"move_history"`
	CapturedCount int               `json:"captured_count"`
}

// MoveResult describes the outcome of a single move.
type MoveResult struct {
	Move      string `json:"move"`
	SAN       string `json:"san"`
	Executed  bool   `json:"executed"`
	Captured  string `json:"captured,omitempty"`
	Castle    bool   `json:"castle,omitempty"`
	EnPassant bool   `json:"en_passant,omitempty"`
	Promotion string `json:"promotion,omitempty"`
	State     State  `json:"state"`
}

// DryRun reports whether hardware moves are simulated only.
func (g *Game) DryRun() bool { return g.robot == nil || g.robot.DryRun() }

// State returns a snapshot of the current game.
func (g *Game) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stateLocked()
}

func (g *Game) stateLocked() State {
	legal := g.board.LegalMoves()
	moves := make([]string, 0, len(legal))
	for _, m := range legal {
		moves = append(moves, m.UCI())
	}
	return State{
		FEN:           g.board.FEN(),
		SideToMove:    g.board.SideToMove().String(),
		Status:        g.board.Status(),
		InCheck:       g.board.InCheck(),
		GameOver:      g.board.IsGameOver(),
		Halfmove:      g.board.HalfmoveClock(),
		Fullmove:      g.board.FullmoveNumber(),
		LegalMoves:    moves,
		Board:         g.board.BoardState(),
		Ascii:         g.board.String(),
		MoveHistory:   append([]string(nil), g.san...),
		CapturedCount: len(g.captured),
	}
}

// FEN returns the current position in Forsyth-Edwards Notation.
func (g *Game) FEN() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.board.FEN()
}

// LegalMoves returns every legal move in UCI notation.
func (g *Game) LegalMoves() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.legalLocked(-1)
}

// LegalMovesFrom returns legal moves originating on the given square.
func (g *Game) LegalMovesFrom(file, rank int) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if file < 0 || file > 7 || rank < 0 || rank > 7 {
		return nil, fmt.Errorf("square out of range")
	}
	return g.legalLocked(chess.SquareIndex(file, rank)), nil
}

func (g *Game) legalLocked(from int) []string {
	out := make([]string, 0, 32)
	for _, m := range g.board.LegalMoves() {
		if from >= 0 && m.From != from {
			continue
		}
		out = append(out, m.UCI())
	}
	return out
}

// Reset returns the game to the standard opening position.
func (g *Game) Reset() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.board = chess.NewBoard()
	g.captured = nil
	g.san = nil
	return g.stateLocked()
}

// LoadFEN replaces the position. The physical board is not touched; use this
// to tell the server what is actually set up on the table.
func (g *Game) LoadFEN(fen string) (State, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	b := &chess.Board{}
	if err := b.LoadFEN(fen); err != nil {
		return State{}, err
	}
	g.board = b
	g.captured = nil
	g.san = nil
	return g.stateLocked(), nil
}

// Move resolves uci against the legal moves, executes it on the robot when
// execute is true, and records it on the board.
func (g *Game) Move(uci string, execute bool) (MoveResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	m, err := g.board.MoveFromUCI(uci)
	if err != nil {
		return MoveResult{}, err
	}

	res := MoveResult{
		Move:      m.UCI(),
		SAN:       g.board.SAN(m),
		Castle:    m.Castle,
		EnPassant: m.EnPassant,
	}
	if m.Capture {
		res.Captured = chess.PieceName(g.board.PieceAt(m.CapturedSquare()))
	}
	if m.Promotion != chess.Empty {
		res.Promotion = m.Promotion.String()
	}

	if execute && g.robot != nil {
		if err := g.executePhysical(m); err != nil {
			return res, fmt.Errorf("robot: %w", err)
		}
		res.Executed = !g.robot.DryRun()
	}

	if m.Capture {
		g.captured = append(g.captured, g.board.PieceAt(m.CapturedSquare()))
	}
	if err := g.board.ApplyMove(m); err != nil {
		return res, err
	}
	g.san = append(g.san, res.SAN)

	res.State = g.stateLocked()
	return res, nil
}

// executePhysical performs the pick-and-place for m on the arm.
func (g *Game) executePhysical(m chess.Move) error {
	if m.Capture {
		sq := m.CapturedSquare()
		target := g.robot.TrayPoint(len(g.captured))
		if err := g.robot.MovePieceToPoint(chess.FileOf(sq), chess.RankOf(sq), target); err != nil {
			return err
		}
	}
	if err := g.robot.MovePiece(chess.FileOf(m.From), chess.RankOf(m.From), chess.FileOf(m.To), chess.RankOf(m.To)); err != nil {
		return err
	}
	if m.Castle {
		if err := g.robot.MovePiece(chess.FileOf(m.RookFrom), chess.RankOf(m.RookFrom), chess.FileOf(m.RookTo), chess.RankOf(m.RookTo)); err != nil {
			return err
		}
	}
	return nil
}
