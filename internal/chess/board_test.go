package chess

import (
	"testing"
)

func TestNewBoard(t *testing.T) {
	b := NewBoard()

	// Check white pawn at e2
	piece := b.GetPiece(4, 1) // e2
	if piece.Type != Pawn || piece.Color != White {
		t.Errorf("Expected white pawn at e2, got %v %v", piece.Type, piece.Color)
	}

	// Check black king at e8
	piece = b.GetPiece(4, 7) // e8
	if piece.Type != King || piece.Color != Black {
		t.Errorf("Expected black king at e8, got %v %v", piece.Type, piece.Color)
	}

	// Check empty at e4
	piece = b.GetPiece(4, 3) // e4
	if piece.Type != Empty {
		t.Errorf("Expected empty at e4, got %v", piece.Type)
	}
}

func TestParseSquareNotation(t *testing.T) {
	tests := []struct {
		input    string
		wantFile int
		wantRank int
		wantErr  bool
	}{
		{"e4", 4, 3, false},
		{"a1", 0, 0, false},
		{"h8", 7, 7, false},
		{"d5", 3, 4, false},
		{"", 0, 0, true},
		{"e", 0, 0, true},
		{"e44", 0, 0, true},
		{"i1", 0, 0, true},
		{"a0", 0, 0, true},
	}

	for _, tt := range tests {
		file, rank, err := ParseSquareNotation(tt.input)
		if (err != nil) != tt.wantErr {
			t.Errorf("ParseSquareNotation(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			continue
		}
		if !tt.wantErr {
			if file != tt.wantFile || rank != tt.wantRank {
				t.Errorf("ParseSquareNotation(%q) = (%d, %d), want (%d, %d)",
					tt.input, file, rank, tt.wantFile, tt.wantRank)
			}
		}
	}
}

func TestSquareToNotation(t *testing.T) {
	tests := []struct {
		file, rank int
		want       string
	}{
		{0, 0, "a1"},
		{4, 3, "e4"},
		{7, 7, "h8"},
		{3, 4, "d5"},
	}

	for _, tt := range tests {
		got := SquareToNotation(tt.file, tt.rank)
		if got != tt.want {
			t.Errorf("SquareToNotation(%d, %d) = %q, want %q", tt.file, tt.rank, got, tt.want)
		}
	}
}

func TestMovePiece(t *testing.T) {
	b := NewBoard()

	// Move white pawn from e2 to e4
	err := b.MovePiece(4, 1, 4, 3)
	if err != nil {
		t.Fatalf("MovePiece failed: %v", err)
	}

	// Check e2 is empty
	piece := b.GetPiece(4, 1)
	if piece.Type != Empty {
		t.Errorf("Expected empty at e2 after move, got %v", piece.Type)
	}

	// Check e4 has white pawn
	piece = b.GetPiece(4, 3)
	if piece.Type != Pawn || piece.Color != White {
		t.Errorf("Expected white pawn at e4, got %v %v", piece.Type, piece.Color)
	}
}

func TestBoardString(t *testing.T) {
	b := NewBoard()
	s := b.String()
	if len(s) == 0 {
		t.Error("Board string is empty")
	}
	// Should contain rank numbers
	if s[0] != ' ' {
		t.Error("Board string should start with spaces")
	}
}

func TestBoardState(t *testing.T) {
	b := NewBoard()
	state := b.BoardState()

	if state["e2"] != "white_pawn" {
		t.Errorf("Expected white_pawn at e2, got %s", state["e2"])
	}
	if state["e4"] != "empty" {
		t.Errorf("Expected empty at e4, got %s", state["e4"])
	}
	if state["e8"] != "black_king" {
		t.Errorf("Expected black_king at e8, got %s", state["e8"])
	}
}
