package chess

import (
	"fmt"
	"strings"
)

// Move is a single chess move between two square indices. Promotion is Empty
// for ordinary moves. The remaining fields are derived by the move generator
// and are used when executing the move on the physical robot arm.
type Move struct {
	From      int
	To        int
	Promotion PieceType

	// Capture reports a normal capture or an en-passant capture.
	Capture bool
	// EnPassant reports an en-passant capture (the captured pawn is not on To).
	EnPassant bool
	// Castle reports a castling move; RookFrom/RookTo give the rook squares.
	Castle   bool
	RookFrom int
	RookTo   int
}

// UCI renders the move in UCI coordinate notation, e.g. "e2e4" or "e7e8q".
func (m Move) UCI() string {
	s := SquareName(m.From) + SquareName(m.To)
	if m.Promotion != Empty {
		s += string(m.Promotion.letter() - 'A' + 'a')
	}
	return s
}

// String implements fmt.Stringer using UCI notation.
func (m Move) String() string { return m.UCI() }

// CapturedSquare returns the square the captured piece stands on, or -1.
func (m Move) CapturedSquare() int {
	if !m.Capture {
		return -1
	}
	if m.EnPassant {
		// The captured pawn sits beside the moving pawn, not on To.
		if rankOf(m.To) == 5 {
			return m.To - 8
		}
		return m.To + 8
	}
	return m.To
}

// undo records everything needed to reverse a move.
type undo struct {
	move       Move
	captured   Piece
	capturedSq int
	castling   uint8
	enPassant  int
	halfmove   int
	fullmove   int
}

// Movement deltas, always expressed as (fileDelta, rankDelta).
var (
	knightDeltas = [8][2]int{{1, 2}, {2, 1}, {2, -1}, {1, -2}, {-1, -2}, {-2, -1}, {-2, 1}, {-1, 2}}
	kingDeltas   = [8][2]int{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}
	rookDirs     = [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}
	bishopDirs   = [4][2]int{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
)

// isSquareAttacked reports whether any piece of colour by attacks square sq.
func (b *Board) isSquareAttacked(sq int, by Color) bool {
	file, rank := fileOf(sq), rankOf(sq)

	// Pawns. A white pawn attacking sq stands one rank below and one file to
	// either side, i.e. on sq-7 (to the right) or sq-9 (to the left).
	if by == White {
		if file < 7 {
			if p := b.pieceAt(sq - 7); p.Type == Pawn && p.Color == White && sq-7 >= 0 {
				return true
			}
		}
		if file > 0 {
			if p := b.pieceAt(sq - 9); p.Type == Pawn && p.Color == White && sq-9 >= 0 {
				return true
			}
		}
	} else {
		if file < 7 {
			if p := b.pieceAt(sq + 9); p.Type == Pawn && p.Color == Black && sq+9 <= 63 {
				return true
			}
		}
		if file > 0 {
			if p := b.pieceAt(sq + 7); p.Type == Pawn && p.Color == Black && sq+7 <= 63 {
				return true
			}
		}
	}

	// Knights.
	for _, d := range knightDeltas {
		nf, nr := file+d[0], rank+d[1]
		if !onBoard(nf, nr) {
			continue
		}
		if p := b.pieceAt(idx(nf, nr)); p.Type == Knight && p.Color == by {
			return true
		}
	}

	// King.
	for _, d := range kingDeltas {
		nf, nr := file+d[0], rank+d[1]
		if !onBoard(nf, nr) {
			continue
		}
		if p := b.pieceAt(idx(nf, nr)); p.Type == King && p.Color == by {
			return true
		}
	}

	// Sliding pieces: rooks/queens along orthogonals, bishops/queens diagonals.
	for _, d := range rookDirs {
		if b.slideHit(file, rank, d[0], d[1], by, Rook) {
			return true
		}
	}
	for _, d := range bishopDirs {
		if b.slideHit(file, rank, d[0], d[1], by, Bishop) {
			return true
		}
	}

	return false
}

// slideHit scans from (file,rank) along (df,dr) and reports whether the first
// piece encountered is of colour by and of the given sliding type or a queen.
func (b *Board) slideHit(file, rank, df, dr int, by Color, sliding PieceType) bool {
	f, r := file+df, rank+dr
	for onBoard(f, r) {
		p := b.pieceAt(idx(f, r))
		if p.Type != Empty {
			return p.Color == by && (p.Type == sliding || p.Type == Queen)
		}
		f += df
		r += dr
	}
	return false
}

// inCheck reports whether the given colour's king is attacked.
func (b *Board) inCheck(c Color) bool {
	sq := b.KingSquare(c)
	if sq < 0 {
		return false
	}
	return b.isSquareAttacked(sq, c.opposite())
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// castleMaskForSquare returns the castling rights that must be cleared when a
// piece moves to or from the given square.
func castleMaskForSquare(sq int) uint8 {
	switch sq {
	case 0:
		return CastleWhiteQueen
	case 4:
		return CastleWhiteKing | CastleWhiteQueen
	case 7:
		return CastleWhiteKing
	case 56:
		return CastleBlackQueen
	case 60:
		return CastleBlackKing | CastleBlackQueen
	case 63:
		return CastleBlackKing
	}
	return 0
}

// doMove applies a pseudo-legal move and returns the data needed to undo it.
func (b *Board) doMove(m Move) undo {
	u := undo{
		move:       m,
		castling:   b.castling,
		enPassant:  b.enPassant,
		halfmove:   b.halfmove,
		fullmove:   b.fullmove,
		capturedSq: -1,
	}

	moving := b.squares[m.From]

	if m.Capture {
		cs := m.CapturedSquare()
		u.captured = b.squares[cs]
		u.capturedSq = cs
		b.squares[cs] = Piece{}
	}

	b.squares[m.To] = moving
	b.squares[m.From] = Piece{}
	if m.Promotion != Empty {
		b.squares[m.To] = Piece{Type: m.Promotion, Color: moving.Color}
	}

	if m.Castle {
		b.squares[m.RookTo] = b.squares[m.RookFrom]
		b.squares[m.RookFrom] = Piece{}
	}

	b.castling &^= castleMaskForSquare(m.From)
	b.castling &^= castleMaskForSquare(m.To)

	if moving.Type == Pawn && abs(rankOf(m.To)-rankOf(m.From)) == 2 {
		b.enPassant = (m.From + m.To) / 2
	} else {
		b.enPassant = -1
	}

	if moving.Type == Pawn || m.Capture {
		b.halfmove = 0
	} else {
		b.halfmove++
	}
	if b.sideToMove == Black {
		b.fullmove++
	}
	b.sideToMove = b.sideToMove.opposite()

	b.history = append(b.history, u)
	return u
}

// undoMove reverses the last doMove.
func (b *Board) undoMove(u undo) {
	m := u.move

	b.sideToMove = b.sideToMove.opposite()
	b.castling = u.castling
	b.enPassant = u.enPassant
	b.halfmove = u.halfmove
	b.fullmove = u.fullmove

	moving := b.squares[m.To]
	if m.Promotion != Empty {
		moving = Piece{Type: Pawn, Color: moving.Color}
	}
	b.squares[m.From] = moving
	b.squares[m.To] = Piece{}

	if m.Castle {
		b.squares[m.RookFrom] = b.squares[m.RookTo]
		b.squares[m.RookTo] = Piece{}
	}
	if u.capturedSq >= 0 {
		b.squares[u.capturedSq] = u.captured
	}

	if n := len(b.history); n > 0 {
		b.history = b.history[:n-1]
	}
}

// ---------------------------------------------------------------------------
// Pseudo-legal move generation
// ---------------------------------------------------------------------------

func (b *Board) generatePseudoLegal() []Move {
	moves := make([]Move, 0, 48)
	us := b.sideToMove
	for from := 0; from < 64; from++ {
		p := b.squares[from]
		if p.Type == Empty || p.Color != us {
			continue
		}
		switch p.Type {
		case Pawn:
			moves = b.genPawn(moves, from, p.Color)
		case Knight:
			moves = b.genStep(moves, from, p.Color, knightDeltas[:])
		case Bishop:
			moves = b.genSlide(moves, from, p.Color, bishopDirs[:])
		case Rook:
			moves = b.genSlide(moves, from, p.Color, rookDirs[:])
		case Queen:
			moves = b.genSlide(moves, from, p.Color, bishopDirs[:])
			moves = b.genSlide(moves, from, p.Color, rookDirs[:])
		case King:
			moves = b.genStep(moves, from, p.Color, kingDeltas[:])
			moves = b.genCastles(moves, from, p.Color)
		}
	}
	return moves
}

func (b *Board) genStep(moves []Move, from int, c Color, deltas [][2]int) []Move {
	f, r := fileOf(from), rankOf(from)
	for _, d := range deltas {
		nf, nr := f+d[0], r+d[1]
		if !onBoard(nf, nr) {
			continue
		}
		to := idx(nf, nr)
		target := b.squares[to]
		if target.Type != Empty && target.Color == c {
			continue
		}
		moves = append(moves, Move{From: from, To: to, Capture: target.Type != Empty})
	}
	return moves
}

func (b *Board) genSlide(moves []Move, from int, c Color, dirs [][2]int) []Move {
	f, r := fileOf(from), rankOf(from)
	for _, d := range dirs {
		nf, nr := f+d[0], r+d[1]
		for onBoard(nf, nr) {
			to := idx(nf, nr)
			target := b.squares[to]
			if target.Type == Empty {
				moves = append(moves, Move{From: from, To: to})
			} else {
				if target.Color != c {
					moves = append(moves, Move{From: from, To: to, Capture: true})
				}
				break
			}
			nf += d[0]
			nr += d[1]
		}
	}
	return moves
}

func (b *Board) genPawn(moves []Move, from int, c Color) []Move {
	f, r := fileOf(from), rankOf(from)
	dir, startRank, promoRank := 1, 1, 7
	if c == Black {
		dir, startRank, promoRank = -1, 6, 0
	}

	if nr := r + dir; onBoard(f, nr) {
		one := idx(f, nr)
		if b.squares[one].Type == Empty {
			moves = addPawnMove(moves, from, one, false, nr == promoRank)
			if r == startRank {
				two := idx(f, r+2*dir)
				if b.squares[two].Type == Empty {
					moves = append(moves, Move{From: from, To: two})
				}
			}
		}
	}

	for _, df := range []int{-1, 1} {
		nf, nr := f+df, r+dir
		if !onBoard(nf, nr) {
			continue
		}
		to := idx(nf, nr)
		target := b.squares[to]
		switch {
		case target.Type != Empty && target.Color != c:
			moves = addPawnMove(moves, from, to, true, nr == promoRank)
		case to == b.enPassant:
			moves = append(moves, Move{From: from, To: to, Capture: true, EnPassant: true})
		}
	}
	return moves
}

// addPawnMove appends a pawn move, expanding promotions into four moves.
func addPawnMove(moves []Move, from, to int, capture, promo bool) []Move {
	if !promo {
		return append(moves, Move{From: from, To: to, Capture: capture})
	}
	for _, pt := range []PieceType{Queen, Rook, Bishop, Knight} {
		moves = append(moves, Move{From: from, To: to, Promotion: pt, Capture: capture})
	}
	return moves
}

func (b *Board) genCastles(moves []Move, from int, c Color) []Move {
	var kingSq, rookK, rookQ int
	var rightsK, rightsQ uint8
	if c == White {
		kingSq, rookK, rookQ = 4, 7, 0
		rightsK, rightsQ = CastleWhiteKing, CastleWhiteQueen
	} else {
		kingSq, rookK, rookQ = 60, 63, 56
		rightsK, rightsQ = CastleBlackKing, CastleBlackQueen
	}
	if from != kingSq {
		return moves
	}
	enemy := c.opposite()

	if b.castling&rightsK != 0 &&
		b.squares[kingSq+1].Type == Empty && b.squares[kingSq+2].Type == Empty &&
		b.squares[rookK] == (Piece{Type: Rook, Color: c}) &&
		!b.isSquareAttacked(kingSq, enemy) &&
		!b.isSquareAttacked(kingSq+1, enemy) &&
		!b.isSquareAttacked(kingSq+2, enemy) {
		moves = append(moves, Move{From: from, To: kingSq + 2, Castle: true, RookFrom: rookK, RookTo: kingSq + 1})
	}

	if b.castling&rightsQ != 0 &&
		b.squares[kingSq-1].Type == Empty && b.squares[kingSq-2].Type == Empty && b.squares[kingSq-3].Type == Empty &&
		b.squares[rookQ] == (Piece{Type: Rook, Color: c}) &&
		!b.isSquareAttacked(kingSq, enemy) &&
		!b.isSquareAttacked(kingSq-1, enemy) &&
		!b.isSquareAttacked(kingSq-2, enemy) {
		moves = append(moves, Move{From: from, To: kingSq - 2, Castle: true, RookFrom: rookQ, RookTo: kingSq - 1})
	}

	return moves
}

// ---------------------------------------------------------------------------
// Legal moves and move application
// ---------------------------------------------------------------------------

// LegalMoves returns every legal move for the side to move.
func (b *Board) LegalMoves() []Move {
	pseudo := b.generatePseudoLegal()
	us := b.sideToMove
	legal := make([]Move, 0, len(pseudo))
	for _, m := range pseudo {
		u := b.doMove(m)
		if !b.inCheck(us) {
			legal = append(legal, m)
		}
		b.undoMove(u)
	}
	return legal
}

// LegalMovesFrom returns the legal moves that start on a square index.
func (b *Board) LegalMovesFrom(from int) []Move {
	var out []Move
	for _, m := range b.LegalMoves() {
		if m.From == from {
			out = append(out, m)
		}
	}
	return out
}

// ApplyMove validates m against the legal move list and plays it.
func (b *Board) ApplyMove(m Move) error {
	for _, legal := range b.LegalMoves() {
		if legal.From == m.From && legal.To == m.To && legal.Promotion == m.Promotion {
			b.doMove(legal)
			return nil
		}
	}
	return fmt.Errorf("illegal move %s", m.UCI())
}

// MoveFromUCI resolves UCI notation (e.g. "e2e4", "e7e8q") to a legal move.
func (b *Board) MoveFromUCI(uci string) (Move, error) {
	uci = strings.ToLower(strings.TrimSpace(uci))
	if len(uci) != 4 && len(uci) != 5 {
		return Move{}, fmt.Errorf("invalid uci move %q", uci)
	}

	from, err := ParseSquare(uci[0:2])
	if err != nil {
		return Move{}, fmt.Errorf("invalid uci move %q: %w", uci, err)
	}
	to, err := ParseSquare(uci[2:4])
	if err != nil {
		return Move{}, fmt.Errorf("invalid uci move %q: %w", uci, err)
	}

	var promo PieceType
	if len(uci) == 5 {
		switch uci[4] {
		case 'q':
			promo = Queen
		case 'r':
			promo = Rook
		case 'b':
			promo = Bishop
		case 'n':
			promo = Knight
		default:
			return Move{}, fmt.Errorf("invalid promotion in %q", uci)
		}
	}

	for _, m := range b.LegalMoves() {
		if m.From == from && m.To == to && m.Promotion == promo {
			return m, nil
		}
	}
	return Move{}, fmt.Errorf("illegal move %q", uci)
}

// ---------------------------------------------------------------------------
// Game status
// ---------------------------------------------------------------------------

// InCheck reports whether the side to move is in check.
func (b *Board) InCheck() bool { return b.inCheck(b.sideToMove) }

// IsCheckmate reports checkmate against the side to move.
func (b *Board) IsCheckmate() bool { return b.InCheck() && len(b.LegalMoves()) == 0 }

// IsStalemate reports stalemate against the side to move.
func (b *Board) IsStalemate() bool { return !b.InCheck() && len(b.LegalMoves()) == 0 }

// IsFiftyMoveDraw reports a claimable fifty-move draw.
func (b *Board) IsFiftyMoveDraw() bool { return b.halfmove >= 100 }

// IsInsufficientMaterial reports a dead position (K vs K, K+minor vs K, or
// K+B vs K+B with bishops on the same colour complex).
func (b *Board) IsInsufficientMaterial() bool {
	knights, bishops := 0, 0
	var bishopSquareColors []int
	for sq, p := range b.squares {
		switch p.Type {
		case Pawn, Rook, Queen:
			return false
		case Knight:
			knights++
		case Bishop:
			bishops++
			bishopSquareColors = append(bishopSquareColors, (fileOf(sq)+rankOf(sq))%2)
		}
	}
	if knights+bishops <= 1 {
		return true
	}
	if knights == 0 && bishops == 2 && bishopSquareColors[0] == bishopSquareColors[1] {
		return true
	}
	return false
}

// Status returns a machine-readable game state: "checkmate", "stalemate",
// "draw_fifty", "draw_material", "check" or "playing".
func (b *Board) Status() string {
	switch {
	case b.IsCheckmate():
		return "checkmate"
	case b.IsStalemate():
		return "stalemate"
	case b.IsFiftyMoveDraw():
		return "draw_fifty"
	case b.IsInsufficientMaterial():
		return "draw_material"
	case b.InCheck():
		return "check"
	default:
		return "playing"
	}
}

// IsGameOver reports whether play has ended.
func (b *Board) IsGameOver() bool {
	switch b.Status() {
	case "checkmate", "stalemate", "draw_fifty", "draw_material":
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// SAN
// ---------------------------------------------------------------------------

// SAN renders a legal move in Standard Algebraic Notation, including the
// check (+) and checkmate (#) suffixes.
func (b *Board) SAN(m Move) string {
	piece := b.pieceAt(m.From)
	var sb strings.Builder

	switch {
	case m.Castle:
		if m.To > m.From {
			sb.WriteString("O-O")
		} else {
			sb.WriteString("O-O-O")
		}
	case piece.Type == Pawn:
		if m.Capture {
			sb.WriteByte(byte('a' + fileOf(m.From)))
			sb.WriteByte('x')
		}
		sb.WriteString(SquareName(m.To))
		if m.Promotion != Empty {
			sb.WriteByte('=')
			sb.WriteByte(m.Promotion.letter())
		}
	default:
		sb.WriteByte(piece.Type.letter())
		sb.WriteString(b.disambiguate(m))
		if m.Capture {
			sb.WriteByte('x')
		}
		sb.WriteString(SquareName(m.To))
	}

	u := b.doMove(m)
	if b.inCheck(b.sideToMove) {
		if len(b.LegalMoves()) == 0 {
			sb.WriteByte('#')
		} else {
			sb.WriteByte('+')
		}
	}
	b.undoMove(u)

	return sb.String()
}

// disambiguate returns the minimal file/rank disambiguation for a piece move.
func (b *Board) disambiguate(m Move) string {
	piece := b.pieceAt(m.From)
	sameFile, sameRank, others := false, false, 0
	for _, lm := range b.LegalMoves() {
		if lm.From == m.From || lm.To != m.To {
			continue
		}
		if b.pieceAt(lm.From).Type != piece.Type {
			continue
		}
		others++
		if fileOf(lm.From) == fileOf(m.From) {
			sameFile = true
		}
		if rankOf(lm.From) == rankOf(m.From) {
			sameRank = true
		}
	}
	if others == 0 {
		return ""
	}
	switch {
	case !sameFile:
		return string(rune('a' + fileOf(m.From)))
	case !sameRank:
		return string(rune('1' + rankOf(m.From)))
	default:
		return SquareName(m.From)
	}
}

// ---------------------------------------------------------------------------
// Exported index helpers used by the robot/physical layer
// ---------------------------------------------------------------------------

// FileOf returns the file (0..7) of a square index.
func FileOf(sq int) int { return fileOf(sq) }

// RankOf returns the rank (0..7) of a square index.
func RankOf(sq int) int { return rankOf(sq) }

// SquareIndex converts file/rank to a square index.
func SquareIndex(file, rank int) int { return idx(file, rank) }

// PieceAt returns the piece on a square index.
func (b *Board) PieceAt(sq int) Piece { return b.pieceAt(sq) }

// PieceName returns e.g. "white_pawn".
func PieceName(p Piece) string { return pieceName(p) }
