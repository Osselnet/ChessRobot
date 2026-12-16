package chess

import "testing"

func mustFEN(t *testing.T, fen string) *Board {
	t.Helper()
	b := &Board{}
	if err := b.LoadFEN(fen); err != nil {
		t.Fatalf("LoadFEN(%q): %v", fen, err)
	}
	return b
}

func TestFENRoundTrip(t *testing.T) {
	fens := []string{
		StartFEN,
		"r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
		"8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
		"rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",
	}
	for _, fen := range fens {
		if got := mustFEN(t, fen).FEN(); got != fen {
			t.Errorf("FEN round trip mismatch:\n got %q\nwant %q", got, fen)
		}
	}
}

func TestStatus(t *testing.T) {
	tests := []struct {
		name, fen, want string
	}{
		{"startpos", StartFEN, "playing"},
		// Fool's mate: White is checkmated.
		{"checkmate", "rnb1kbnr/pppp1ppp/8/4p3/6Pq/5P2/PPPPP2P/RNBQKBNR w KQkq - 1 3", "checkmate"},
		// Black king on h8 with no legal move and no check.
		{"stalemate", "7k/5Q2/6K1/8/8/8/8/8 b - - 0 1", "stalemate"},
		// K vs K.
		{"draw_material", "8/8/4k3/8/8/3K4/8/8 w - - 0 1", "draw_material"},
	}
	for _, tc := range tests {
		if got := mustFEN(t, tc.fen).Status(); got != tc.want {
			t.Errorf("%s: Status() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSAN(t *testing.T) {
	tests := []struct {
		name, fen, uci, wantSAN string
	}{
		{"pawn push", StartFEN, "e2e4", "e4"},
		{"knight", StartFEN, "g1f3", "Nf3"},
		{"castling short", "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1", "e1g1", "O-O"},
		{"castling long", "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1", "e1c1", "O-O-O"},
		{"promotion", "8/P7/8/8/8/8/8/K5k1 w - - 0 1", "a7a8q", "a8=Q"},
		{"check", "4k3/8/8/8/8/8/8/4K2R w K - 0 1", "h1h8", "Rh8+"},
		// Fool's mate delivered by the queen.
		{"mate", "rnbqkbnr/pppp1ppp/8/4p3/6P1/5P2/PPPPP2P/RNBQKBNR b KQkq g3 0 2", "d8h4", "Qh4#"},
	}
	for _, tc := range tests {
		b := mustFEN(t, tc.fen)
		m, err := b.MoveFromUCI(tc.uci)
		if err != nil {
			t.Errorf("%s: MoveFromUCI(%q): %v", tc.name, tc.uci, err)
			continue
		}
		if got := b.SAN(m); got != tc.wantSAN {
			t.Errorf("%s: SAN(%s) = %q, want %q", tc.name, tc.uci, got, tc.wantSAN)
		}
	}
}

func TestApplyMoveRejectsIllegal(t *testing.T) {
	b := NewBoard()
	// e2-e5 is not a legal pawn move.
	err := b.ApplyMove(Move{From: SquareIndex(4, 1), To: SquareIndex(4, 4)})
	if err == nil {
		t.Fatal("ApplyMove accepted an illegal move")
	}
	// The board must be unchanged.
	if got := b.FEN(); got != StartFEN {
		t.Errorf("board changed after rejected move: %q", got)
	}

	m, err := b.MoveFromUCI("e2e4")
	if err != nil {
		t.Fatalf("MoveFromUCI(e2e4): %v", err)
	}
	if err := b.ApplyMove(m); err != nil {
		t.Fatalf("ApplyMove(e2e4): %v", err)
	}
	if b.SideToMove() != Black {
		t.Errorf("side to move = %v, want black", b.SideToMove())
	}
	if _, err := b.MoveFromUCI("e2e5"); err == nil {
		t.Error("MoveFromUCI accepted an illegal move")
	}
}

func TestPhysicalFlags(t *testing.T) {
	// En-passant capture: white pawn on e5, black just played d7-d5.
	b := mustFEN(t, "8/8/8/3pP3/8/8/8/K6k w - d6 0 2")
	m, err := b.MoveFromUCI("e5d6")
	if err != nil {
		t.Fatalf("MoveFromUCI(e5d6): %v", err)
	}
	if !m.EnPassant || !m.Capture {
		t.Errorf("expected an en-passant capture, got %+v", m)
	}
	if got := m.CapturedSquare(); got != SquareIndex(3, 4) { // d5
		t.Errorf("CapturedSquare() = %d (%s), want d5", got, SquareName(got))
	}

	// Castling reports both the king and rook squares.
	b2 := mustFEN(t, "r3k2r/8/8/8/8/8/8/R3K2R w KQkq - 0 1")
	cm, err := b2.MoveFromUCI("e1g1")
	if err != nil {
		t.Fatalf("MoveFromUCI(e1g1): %v", err)
	}
	if !cm.Castle || cm.RookFrom != SquareIndex(7, 0) || cm.RookTo != SquareIndex(5, 0) {
		t.Errorf("unexpected castling flags: %+v", cm)
	}

	// Promotion reports the promotion piece.
	b3 := mustFEN(t, "8/P7/8/8/8/8/8/K6k w - - 0 1")
	pm, err := b3.MoveFromUCI("a7a8n")
	if err != nil {
		t.Fatalf("MoveFromUCI(a7a8n): %v", err)
	}
	if pm.Promotion != Knight {
		t.Errorf("Promotion = %v, want knight", pm.Promotion)
	}
}
