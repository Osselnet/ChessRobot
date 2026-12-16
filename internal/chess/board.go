// Package chess implements the chess rules used by the robot arm: a mailbox
// board with full legal move generation, FEN (de)serialisation, SAN/UCI move
// notation and game-status detection (check, checkmate, stalemate, draws).
//
// The board is a 64-entry mailbox indexed as rank*8+file, so square 0 is a1,
// square 7 is h1 and square 63 is h8. White pawns move towards higher ranks.
package chess

import (
	"fmt"
	"strconv"
	"strings"
)

// Square identifies a board square by file (0=a..7=h) and rank (0=1..7=8).
type Square struct {
	File int
	Rank int
}

// PieceType enumerates the chess piece kinds. Empty is the zero value.
type PieceType int

const (
	Empty PieceType = iota
	Pawn
	Rook
	Knight
	Bishop
	Queen
	King
)

// Color is a piece colour. NoColor is the zero value.
type Color int

const (
	NoColor Color = iota
	White
	Black
)

// Piece is a piece type together with its colour.
type Piece struct {
	Type  PieceType
	Color Color
}

// Castling rights bitmask.
const (
	CastleWhiteKing uint8 = 1 << iota
	CastleWhiteQueen
	CastleBlackKing
	CastleBlackQueen
	castleAll = CastleWhiteKing | CastleWhiteQueen | CastleBlackKing | CastleBlackQueen
)

// StartFEN is the standard chess opening position.
const StartFEN = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"

// Board holds the full position: piece placement plus move state.
type Board struct {
	squares    [64]Piece
	sideToMove Color
	castling   uint8
	enPassant  int // en-passant target square index, -1 when unavailable
	halfmove   int
	fullmove   int
	history    []undo
}

// ---------------------------------------------------------------------------
// Small helpers
// ---------------------------------------------------------------------------

func idx(file, rank int) int { return rank*8 + file }
func fileOf(sq int) int      { return sq & 7 }
func rankOf(sq int) int      { return sq >> 3 }

func onBoard(file, rank int) bool {
	return file >= 0 && file < 8 && rank >= 0 && rank < 8
}

func (c Color) opposite() Color {
	if c == White {
		return Black
	}
	return White
}

// String returns "white" / "black" / "none".
func (c Color) String() string {
	switch c {
	case White:
		return "white"
	case Black:
		return "black"
	default:
		return "none"
	}
}

// String returns the lowercase piece name, e.g. "knight".
func (t PieceType) String() string {
	switch t {
	case Pawn:
		return "pawn"
	case Rook:
		return "rook"
	case Knight:
		return "knight"
	case Bishop:
		return "bishop"
	case Queen:
		return "queen"
	case King:
		return "king"
	default:
		return "empty"
	}
}

// letter returns the FEN/SAN letter for a piece ('P','N','B','R','Q','K').
func (t PieceType) letter() byte {
	switch t {
	case Pawn:
		return 'P'
	case Knight:
		return 'N'
	case Bishop:
		return 'B'
	case Rook:
		return 'R'
	case Queen:
		return 'Q'
	case King:
		return 'K'
	default:
		return '.'
	}
}

// pieceTypeFromLetter converts a FEN letter to a PieceType.
func pieceTypeFromLetter(ch byte) (PieceType, bool) {
	switch ch {
	case 'p', 'P':
		return Pawn, true
	case 'n', 'N':
		return Knight, true
	case 'b', 'B':
		return Bishop, true
	case 'r', 'R':
		return Rook, true
	case 'q', 'Q':
		return Queen, true
	case 'k', 'K':
		return King, true
	}
	return Empty, false
}

// ---------------------------------------------------------------------------
// Constructors and raw access
// ---------------------------------------------------------------------------

// NewBoard returns a board in the standard opening position.
func NewBoard() *Board {
	b := &Board{}
	if err := b.LoadFEN(StartFEN); err != nil {
		panic("chess: invalid start FEN: " + err.Error())
	}
	return b
}

// NewEmptyBoard returns an empty board with White to move.
func NewEmptyBoard() *Board {
	return &Board{enPassant: -1, sideToMove: White, fullmove: 1}
}

// Clone returns a deep copy of the board.
func (b *Board) Clone() *Board {
	cp := *b
	cp.history = append([]undo(nil), b.history...)
	return &cp
}

// pieceAt returns the piece on a square index.
func (b *Board) pieceAt(sq int) Piece {
	if sq < 0 || sq > 63 {
		return Piece{}
	}
	return b.squares[sq]
}

// setPiece places a piece on a square index.
func (b *Board) setPiece(sq int, p Piece) {
	if sq >= 0 && sq <= 63 {
		b.squares[sq] = p
	}
}

// GetPiece returns the piece at the given file/rank (out-of-range is Empty).
func (b *Board) GetPiece(file, rank int) Piece {
	if !onBoard(file, rank) {
		return Piece{}
	}
	return b.squares[idx(file, rank)]
}

// SetPiece places a piece at the given file/rank.
func (b *Board) SetPiece(file, rank int, piece Piece) {
	if onBoard(file, rank) {
		b.squares[idx(file, rank)] = piece
	}
}

// MovePiece blindly moves whatever sits on the source square to the target
// square, ignoring chess legality. It exists for low-level board plumbing; use
// ApplyMove for rules-checked moves.
func (b *Board) MovePiece(fromFile, fromRank, toFile, toRank int) error {
	if !onBoard(fromFile, fromRank) {
		return fmt.Errorf("invalid source square")
	}
	if !onBoard(toFile, toRank) {
		return fmt.Errorf("invalid target square")
	}

	from, to := idx(fromFile, fromRank), idx(toFile, toRank)
	piece := b.squares[from]
	if piece.Type == Empty {
		return fmt.Errorf("no piece at source square")
	}

	b.squares[from] = Piece{}
	b.squares[to] = piece
	return nil
}

// ---------------------------------------------------------------------------
// Position state accessors
// ---------------------------------------------------------------------------

// SideToMove reports whose turn it is.
func (b *Board) SideToMove() Color { return b.sideToMove }

// CastlingRights returns the castling-rights bitmask.
func (b *Board) CastlingRights() uint8 { return b.castling }

// EnPassantSquare returns the en-passant target index, or -1.
func (b *Board) EnPassantSquare() int { return b.enPassant }

// HalfmoveClock returns the halfmove clock (plies since last pawn move/capture).
func (b *Board) HalfmoveClock() int { return b.halfmove }

// FullmoveNumber returns the fullmove number.
func (b *Board) FullmoveNumber() int { return b.fullmove }

// KingSquare returns the index of the king of the given colour, or -1.
func (b *Board) KingSquare(c Color) int {
	for sq, p := range b.squares {
		if p.Type == King && p.Color == c {
			return sq
		}
	}
	return -1
}

// ---------------------------------------------------------------------------
// Square notation
// ---------------------------------------------------------------------------

// ParseSquareNotation parses algebraic notation (e.g. "e4") to file/rank.
func ParseSquareNotation(notation string) (int, int, error) {
	if len(notation) != 2 {
		return 0, 0, fmt.Errorf("invalid square notation: %s", notation)
	}

	file := int(notation[0] - 'a')
	rank := int(notation[1] - '1')

	if !onBoard(file, rank) {
		return 0, 0, fmt.Errorf("invalid square notation: %s", notation)
	}

	return file, rank, nil
}

// SquareToNotation converts file/rank to algebraic notation.
func SquareToNotation(file, rank int) string {
	return string(rune(int('a')+file)) + string(rune(int('1')+rank))
}

// SquareName converts a square index to algebraic notation.
func SquareName(sq int) string { return SquareToNotation(fileOf(sq), rankOf(sq)) }

// ParseSquare converts algebraic notation to a square index.
func ParseSquare(s string) (int, error) {
	file, rank, err := ParseSquareNotation(strings.ToLower(strings.TrimSpace(s)))
	if err != nil {
		return 0, err
	}
	return idx(file, rank), nil
}

// ---------------------------------------------------------------------------
// Rendering
// ---------------------------------------------------------------------------

// String renders the board as an ASCII diagram (White at the bottom).
func (b *Board) String() string {
	var sb strings.Builder
	sb.WriteString("  a b c d e f g h\n")
	for rank := 7; rank >= 0; rank-- {
		sb.WriteString(strconv.Itoa(rank + 1))
		sb.WriteByte(' ')
		for file := 0; file < 8; file++ {
			p := b.squares[idx(file, rank)]
			ch := byte('.')
			if p.Type != Empty {
				ch = p.Type.letter()
				if p.Color == Black {
					ch = ch - 'A' + 'a'
				}
			}
			sb.WriteByte(ch)
			sb.WriteByte(' ')
		}
		sb.WriteString(strconv.Itoa(rank + 1))
		sb.WriteByte('\n')
	}
	sb.WriteString("  a b c d e f g h\n")
	return sb.String()
}

// BoardState returns a map of square -> piece name, e.g. "e2": "white_pawn".
func (b *Board) BoardState() map[string]string {
	state := make(map[string]string, 64)
	for file := 0; file < 8; file++ {
		for rank := 0; rank < 8; rank++ {
			state[SquareToNotation(file, rank)] = pieceName(b.squares[idx(file, rank)])
		}
	}
	return state
}

// pieceName returns e.g. "white_pawn" or "empty".
func pieceName(p Piece) string {
	if p.Type == Empty {
		return "empty"
	}
	return p.Color.String() + "_" + p.Type.String()
}

// ---------------------------------------------------------------------------
// FEN
// ---------------------------------------------------------------------------

// FEN serialises the position in Forsyth-Edwards Notation.
func (b *Board) FEN() string {
	var sb strings.Builder

	for rank := 7; rank >= 0; rank-- {
		empty := 0
		for file := 0; file < 8; file++ {
			p := b.squares[idx(file, rank)]
			if p.Type == Empty {
				empty++
				continue
			}
			if empty > 0 {
				sb.WriteString(strconv.Itoa(empty))
				empty = 0
			}
			ch := p.Type.letter()
			if p.Color == Black {
				ch = ch - 'A' + 'a'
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

	if b.sideToMove == White {
		sb.WriteString(" w ")
	} else {
		sb.WriteString(" b ")
	}

	if b.castling == 0 {
		sb.WriteByte('-')
	} else {
		if b.castling&CastleWhiteKing != 0 {
			sb.WriteByte('K')
		}
		if b.castling&CastleWhiteQueen != 0 {
			sb.WriteByte('Q')
		}
		if b.castling&CastleBlackKing != 0 {
			sb.WriteByte('k')
		}
		if b.castling&CastleBlackQueen != 0 {
			sb.WriteByte('q')
		}
	}

	if b.enPassant < 0 {
		sb.WriteString(" - ")
	} else {
		sb.WriteByte(' ')
		sb.WriteString(SquareName(b.enPassant))
		sb.WriteByte(' ')
	}

	sb.WriteString(strconv.Itoa(b.halfmove))
	sb.WriteByte(' ')
	sb.WriteString(strconv.Itoa(b.fullmove))
	return sb.String()
}

// LoadFEN replaces the position with the one described by fen.
func (b *Board) LoadFEN(fen string) error {
	fields := strings.Fields(fen)
	if len(fields) < 2 {
		return fmt.Errorf("fen: expected at least 2 fields, got %d", len(fields))
	}

	squares := [64]Piece{}
	rows := strings.Split(fields[0], "/")
	if len(rows) != 8 {
		return fmt.Errorf("fen: expected 8 ranks, got %d", len(rows))
	}
	for i, row := range rows {
		rank := 7 - i
		file := 0
		for j := 0; j < len(row); j++ {
			ch := row[j]
			if ch >= '1' && ch <= '8' {
				file += int(ch - '0')
				continue
			}
			pt, ok := pieceTypeFromLetter(ch)
			if !ok {
				return fmt.Errorf("fen: invalid piece %q", string(ch))
			}
			if !onBoard(file, rank) {
				return fmt.Errorf("fen: too many pieces on rank %d", rank+1)
			}
			color := White
			if ch >= 'a' && ch <= 'z' {
				color = Black
			}
			squares[idx(file, rank)] = Piece{Type: pt, Color: color}
			file++
		}
		if file != 8 {
			return fmt.Errorf("fen: rank %d describes %d files", rank+1, file)
		}
	}

	side := White
	switch fields[1] {
	case "w":
		side = White
	case "b":
		side = Black
	default:
		return fmt.Errorf("fen: invalid side to move %q", fields[1])
	}

	var castling uint8
	if len(fields) > 2 && fields[2] != "-" {
		for _, ch := range fields[2] {
			switch ch {
			case 'K':
				castling |= CastleWhiteKing
			case 'Q':
				castling |= CastleWhiteQueen
			case 'k':
				castling |= CastleBlackKing
			case 'q':
				castling |= CastleBlackQueen
			default:
				return fmt.Errorf("fen: invalid castling field %q", fields[2])
			}
		}
	}

	ep := -1
	if len(fields) > 3 && fields[3] != "-" {
		sq, err := ParseSquare(fields[3])
		if err != nil {
			return fmt.Errorf("fen: invalid en-passant square %q", fields[3])
		}
		ep = sq
	}

	halfmove, fullmove := 0, 1
	if len(fields) > 4 {
		v, err := strconv.Atoi(fields[4])
		if err != nil {
			return fmt.Errorf("fen: invalid halfmove clock %q", fields[4])
		}
		halfmove = v
	}
	if len(fields) > 5 {
		v, err := strconv.Atoi(fields[5])
		if err != nil {
			return fmt.Errorf("fen: invalid fullmove number %q", fields[5])
		}
		fullmove = v
	}

	b.squares = squares
	b.sideToMove = side
	b.castling = castling & castleAll
	b.enPassant = ep
	b.halfmove = halfmove
	b.fullmove = fullmove
	b.history = nil
	return nil
}
