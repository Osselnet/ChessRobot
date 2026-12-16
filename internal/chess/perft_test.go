package chess

import "testing"

// perft counts the leaf nodes of the move tree to the given depth. It is the
// standard correctness test for a move generator.
func perft(b *Board, depth int) int {
	if depth == 0 {
		return 1
	}
	moves := b.LegalMoves()
	if depth == 1 {
		return len(moves)
	}
	nodes := 0
	for _, m := range moves {
		u := b.doMove(m)
		nodes += perft(b, depth-1)
		b.undoMove(u)
	}
	return nodes
}

// TestPerft validates move generation against the well-known perft reference
// values (chessprogramming.org).
func TestPerft(t *testing.T) {
	cases := []struct {
		name   string
		fen    string
		depths []int
		want   []int
	}{
		{
			name:   "startpos",
			fen:    StartFEN,
			depths: []int{1, 2, 3, 4},
			want:   []int{20, 400, 8902, 197281},
		},
		{
			name:   "kiwipete",
			fen:    "r3k2r/p1ppqpb1/bn2pnp1/3PN3/1p2P3/2N2Q1p/PPPBBPPP/R3K2R w KQkq - 0 1",
			depths: []int{1, 2, 3},
			want:   []int{48, 2039, 97862},
		},
		{
			name:   "position3",
			fen:    "8/2p5/3p4/KP5r/1R3p1k/8/4P1P1/8 w - - 0 1",
			depths: []int{1, 2, 3, 4},
			want:   []int{14, 191, 2812, 43238},
		},
		{
			name:   "position4",
			fen:    "r3k2r/Pppp1ppp/1b3nbN/nP6/BBP1P3/q4N2/Pp1P2PP/R2Q1RK1 w kq - 0 1",
			depths: []int{1, 2, 3},
			want:   []int{6, 264, 9467},
		},
		{
			name:   "position5",
			fen:    "rnbq1k1r/pp1Pbppp/2p5/8/2B5/8/PPP1NnPP/RNBQK2R w KQ - 1 8",
			depths: []int{1, 2, 3},
			want:   []int{44, 1486, 62379},
		},
		{
			name:   "position6",
			fen:    "r4rk1/1pp1qppp/p1np1n2/2b1p1B1/2B1P1b1/P1NP1N2/1PP1QPPP/R4RK1 w - - 0 10",
			depths: []int{1, 2, 3},
			want:   []int{46, 2079, 89890},
		},
	}

	for _, tc := range cases {
		b := &Board{}
		if err := b.LoadFEN(tc.fen); err != nil {
			t.Fatalf("%s: LoadFEN(%q) failed: %v", tc.name, tc.fen, err)
		}
		for i, d := range tc.depths {
			if got := perft(b, d); got != tc.want[i] {
				t.Errorf("%s: perft(%d) = %d, want %d", tc.name, d, got, tc.want[i])
			}
		}
	}
}
