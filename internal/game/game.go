// Package game couples the chess rules engine with the physical robot arm.
//
// The game owns the authoritative position and fixes who plays which colour.
// One side is played by the human, who moves the pieces by hand and has the
// move entered through the API or recognised by the camera; the other side is
// played by the engine, and its moves are executed on the hardware
// (pick-and-place, including moving any captured piece to the tray) before
// being recorded on the board, so the physical and logical states stay in step.
// The engine never plays nor suggests moves for the human's side.
package game

import (
	"fmt"
	"strings"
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

// Game is the authoritative chess game tied to the arm. The human always plays
// one side on their own; the engine plays the other one and the arm moves its
// pieces.
type Game struct {
	mu       sync.Mutex
	board    *chess.Board
	robot    Robot
	human    chess.Color
	captured []chess.Piece
	san      []string
}

// New creates a game in the standard opening position with White as the human's
// side. r may be nil for a purely logical game (no hardware moves).
func New(r Robot) *Game {
	return &Game{board: chess.NewBoard(), robot: r, human: chess.White}
}

// ParseColor converts "white"/"black" (any case, "w"/"b") to a chess colour.
func ParseColor(s string) (chess.Color, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "w", "white":
		return chess.White, nil
	case "b", "black":
		return chess.Black, nil
	}
	return chess.NoColor, fmt.Errorf("invalid colour %q: want \"white\" or \"black\"", s)
}

// opposite returns the other colour; NoColor counts as White.
func opposite(c chess.Color) chess.Color {
	if c == chess.Black {
		return chess.White
	}
	if c == chess.White {
		return chess.Black
	}
	return chess.White
}

// State is a JSON-friendly snapshot of the game.
type State struct {
	FEN           string            `json:"fen"`
	SideToMove    string            `json:"side_to_move"`
	HumanSide     string            `json:"human_side"`
	RobotSide     string            `json:"robot_side"`
	HumanToMove   bool              `json:"human_to_move"`
	RobotToMove   bool              `json:"robot_to_move"`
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
	over := g.board.IsGameOver()
	side := g.board.SideToMove()
	return State{
		FEN:           g.board.FEN(),
		SideToMove:    side.String(),
		HumanSide:     g.human.String(),
		RobotSide:     opposite(g.human).String(),
		HumanToMove:   !over && side == g.human,
		RobotToMove:   !over && side != g.human,
		Status:        g.board.Status(),
		InCheck:       g.board.InCheck(),
		GameOver:      over,
		Halfmove:      g.board.HalfmoveClock(),
		Fullmove:      g.board.FullmoveNumber(),
		LegalMoves:    moves,
		Board:         g.board.BoardState(),
		Ascii:         g.board.String(),
		MoveHistory:   append([]string(nil), g.san...),
		CapturedCount: len(g.captured),
	}
}

// HumanColor returns the side the human plays.
func (g *Game) HumanColor() chess.Color {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.human
}

// RobotColor returns the side the arm plays; it is the engine's side too.
func (g *Game) RobotColor() chess.Color {
	g.mu.Lock()
	defer g.mu.Unlock()
	return opposite(g.human)
}

// HumanToMove reports whether the human is to move. Only then may a human move
// be entered and the engine keeps out of the way.
func (g *Game) HumanToMove() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.board.IsGameOver() && g.board.SideToMove() == g.human
}

// RobotToMove reports whether the robot is to move. Only then may the engine
// search the game position and play its move on the arm.
func (g *Game) RobotToMove() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.board.IsGameOver() && g.board.SideToMove() != g.human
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

// Reset returns the game to the standard opening position, keeping the colours
// the game was started with. To change the human's colour, start a new game.
func (g *Game) Reset() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.resetLocked()
}

// NewGame starts a fresh game with the given human colour. The colour is chosen
// before the game starts: the human then plays it and the engine plays the
// other one, moving its pieces with the arm, for the whole game.
func (g *Game) NewGame(human chess.Color) (State, error) {
	if human != chess.White && human != chess.Black {
		return State{}, fmt.Errorf("invalid human colour %s: want \"white\" or \"black\"", human)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.human = human
	return g.resetLocked(), nil
}

func (g *Game) resetLocked() State {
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

// SyncResult reports how a position scanned from the physical board was
// reconciled with the game.
type SyncResult struct {
	// Applied is set when the game changed (a move was recognised or the
	// position was loaded); it is false when the scan matched the game as is.
	Applied bool `json:"applied"`
	// Move and SAN are the human move recognised in the scan, when the scanned
	// position was exactly the position that move leads to.
	Move string `json:"move,omitempty"`
	SAN  string `json:"san,omitempty"`
	// Loaded is set when no single human move explained the scan, so the whole
	// scanned position replaced the game state.
	Loaded bool   `json:"loaded"`
	Note   string `json:"note,omitempty"`
	State  State  `json:"state"`
}

// SyncFEN reconciles the game with a position scanned from the physical board.
// When the scan is exactly the position a single legal human move leads to,
// that move is recorded (keeping the SAN history), which is how a move made by
// hand is fixed by the camera. Otherwise the scanned position replaces the game
// state.
func (g *Game) SyncFEN(fen string) (SyncResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	scanned := &chess.Board{}
	if err := scanned.LoadFEN(fen); err != nil {
		return SyncResult{}, err
	}
	if PositionKey(g.board.FEN()) == PositionKey(scanned.FEN()) {
		return SyncResult{Note: "position unchanged", State: g.stateLocked()}, nil
	}

	humanTurn := g.board.SideToMove() == g.human && !g.board.IsGameOver()
	if humanTurn {
		if m, ok := singleMoveTo(g.board, scanned); ok {
			res, err := g.applyLocked(m.UCI(), false)
			if err != nil {
				return SyncResult{}, err
			}
			return SyncResult{Applied: true, Move: res.Move, SAN: res.SAN, State: res.State}, nil
		}
	}

	g.board = scanned
	g.captured = nil
	g.san = nil
	note := "position loaded from the scan"
	if humanTurn {
		note = "no single human move matched; position loaded from the scan"
	}
	return SyncResult{Applied: true, Loaded: true, Note: note, State: g.stateLocked()}, nil
}

// singleMoveTo reports the unique legal move of cur whose result is the scanned
// position. Only the piece placement is compared: a camera cannot see castling
// rights or the en-passant target, and the side to move in the scan is what the
// caller guessed rather than what was recognised.
func singleMoveTo(cur, scanned *chess.Board) (chess.Move, bool) {
	want := placementKey(scanned.FEN())
	var found chess.Move
	matches := 0
	for _, m := range cur.LegalMoves() {
		next := cur.Clone()
		if err := next.ApplyMove(m); err != nil {
			continue
		}
		if placementKey(next.FEN()) != want {
			continue
		}
		matches++
		if matches > 1 {
			return chess.Move{}, false
		}
		found = m
	}
	return found, matches == 1
}

// PositionKey reduces a FEN to the fields a player can observe: the piece
// placement and the side to move. Two FENs with the same key are the same turn
// of the same game, which is what callers need to tell a live game position
// from a position loaded for analysis.
func PositionKey(fen string) string {
	f := strings.Fields(fen)
	if len(f) < 2 {
		return strings.TrimSpace(fen)
	}
	return f[0] + " " + f[1]
}

// placementKey reduces a FEN to its piece placement field.
func placementKey(fen string) string {
	f := strings.Fields(fen)
	if len(f) == 0 {
		return fen
	}
	return f[0]
}

// HumanMove records a move the human played. The human moves the pieces by
// hand, so the arm is never asked to execute it (execute stays false in the
// result). It fails when it is not the human's turn: the robot's side is moved
// by the arm, not entered by hand.
func (g *Game) HumanMove(uci string) (MoveResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.board.IsGameOver() {
		return MoveResult{}, fmt.Errorf("game is over: %s", g.board.Status())
	}
	if g.board.SideToMove() != g.human {
		return MoveResult{}, fmt.Errorf("not the human's turn: %s to move", g.board.SideToMove().String())
	}
	return g.applyLocked(uci, false)
}

// EngineMove plays a move the engine chose for the robot's side, executing it
// on the arm unless execute is false (dry inspection). It fails when it is the
// human's turn: the engine only ever plays the robot's side.
func (g *Game) EngineMove(uci string, execute bool) (MoveResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.board.IsGameOver() {
		return MoveResult{}, fmt.Errorf("game is over: %s", g.board.Status())
	}
	if g.board.SideToMove() == g.human {
		return MoveResult{}, fmt.Errorf("not the robot's turn: %s to move", g.human.String())
	}
	return g.applyLocked(uci, execute)
}

// applyLocked resolves uci against the legal moves, executes it on the robot
// when execute is true, and records it on the board. The caller must hold g.mu
// and have checked whose turn it is.
func (g *Game) applyLocked(uci string, execute bool) (MoveResult, error) {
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
