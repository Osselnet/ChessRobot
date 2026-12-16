package engine

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary double as a fake UCI engine. This keeps the
// engine tests hermetic: no Stockfish install is required.
func TestMain(m *testing.M) {
	if os.Getenv("GO_FAKE_ENGINE") == "1" {
		fakeEngine()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeEngine speaks just enough UCI for the client tests.
func fakeEngine() {
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		switch line := strings.TrimSpace(in.Text()); {
		case line == "uci":
			fmt.Fprintln(out, "id name FakeFish 1.0")
			fmt.Fprintln(out, "id author tests")
			fmt.Fprintln(out, "option name Skill Level type spin default 20 min 0 max 20")
			fmt.Fprintln(out, "uciok")
		case line == "isready":
			fmt.Fprintln(out, "readyok")
		case strings.HasPrefix(line, "setoption"):
			fmt.Fprintf(out, "info string applied %s\n", line)
		case strings.HasPrefix(line, "go"):
			fmt.Fprintln(out, "info depth 1 seldepth 1 multipv 1 score cp 24 nodes 20 nps 20000 time 1 pv e2e4 e7e5")
			fmt.Fprintln(out, "info depth 2 score mate 3 nodes 40 time 2 pv e2e4")
			fmt.Fprintln(out, "bestmove e2e4 ponder e7e5")
		case line == "quit":
			return
		}
		out.Flush()
	}
}

func newFakeEngine(t *testing.T, opts Options) *Engine {
	t.Helper()
	opts.Path = os.Args[0]
	opts.Env = append(os.Environ(), "GO_FAKE_ENGINE=1")
	e := New(opts)
	if err := e.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = e.Close() })
	return e
}

func TestStartAndBestMove(t *testing.T) {
	e := newFakeEngine(t, Options{MoveTime: 100 * time.Millisecond, Threads: 1, Hash: 16, SkillLevel: 5})

	if got := e.Name(); got != "FakeFish 1.0" {
		t.Errorf("Name() = %q, want %q", got, "FakeFish 1.0")
	}
	if got := e.Author(); got != "tests" {
		t.Errorf("Author() = %q, want %q", got, "tests")
	}

	var infos []Info
	mv, err := e.Analyse("startpos", nil, Limits{Depth: 2}, func(i Info) { infos = append(infos, i) })
	if err != nil {
		t.Fatalf("Analyse: %v", err)
	}
	if mv != "e2e4" {
		t.Errorf("bestmove = %q, want e2e4", mv)
	}
	if len(infos) < 2 {
		t.Fatalf("expected at least 2 info updates, got %d", len(infos))
	}
	first, last := infos[0], infos[len(infos)-1]
	if !first.HasScore || first.ScoreCP != 24 || first.Depth != 1 || first.MultiPV != 1 {
		t.Errorf("first info = %+v", first)
	}
	if got := first.ScoreString(); got != "+0.24" {
		t.Errorf("first ScoreString() = %q, want +0.24", got)
	}
	if !last.HasMate || last.ScoreMate != 3 {
		t.Errorf("last info = %+v", last)
	}
	if got := last.ScoreString(); got != "#3" {
		t.Errorf("last ScoreString() = %q, want #3", got)
	}
	if len(first.PV) != 2 || first.PV[0] != "e2e4" {
		t.Errorf("PV = %v", first.PV)
	}

	if err := e.NewGame(); err != nil {
		t.Fatalf("NewGame: %v", err)
	}
	if err := e.SetPosition("", []string{"e2e4"}); err != nil {
		t.Fatalf("SetPosition: %v", err)
	}
	if err := e.IsReady(); err != nil {
		t.Fatalf("IsReady: %v", err)
	}
	if _, err := e.BestMove("startpos", nil); err != nil {
		t.Fatalf("BestMove: %v", err)
	}
}

func TestParseInfo(t *testing.T) {
	tests := []struct {
		line string
		want Info
	}{
		{
			line: "info depth 12 seldepth 15 multipv 2 score cp -34 nodes 12345 nps 100000 hashfull 12 tbhits 1 time 123 pv d2d4 d7d5",
			want: Info{Depth: 12, SelDepth: 15, MultiPV: 2, ScoreCP: -34, HasScore: true, Nodes: 12345, NPS: 100000, TimeMs: 123, PV: []string{"d2d4", "d7d5"}},
		},
		{
			line: "info depth 3 score mate -2 nodes 40 time 2 pv h7h8q",
			want: Info{Depth: 3, ScoreMate: -2, HasMate: true, HasScore: true, Nodes: 40, TimeMs: 2, PV: []string{"h7h8q"}},
		},
		{
			line: "info string NNUE evaluation using nn-abcdef.nnue",
			want: Info{},
		},
		{
			line: "info depth",
			want: Info{},
		},
		{
			line: "info score cp",
			want: Info{HasScore: true},
		},
	}

	for _, tc := range tests {
		got := ParseInfo(tc.line)
		if got.Depth != tc.want.Depth || got.SelDepth != tc.want.SelDepth || got.MultiPV != tc.want.MultiPV ||
			got.ScoreCP != tc.want.ScoreCP || got.ScoreMate != tc.want.ScoreMate || got.HasScore != tc.want.HasScore ||
			got.HasMate != tc.want.HasMate || got.Nodes != tc.want.Nodes || got.NPS != tc.want.NPS || got.TimeMs != tc.want.TimeMs {
			t.Errorf("ParseInfo(%q) = %+v, want %+v", tc.line, got, tc.want)
		}
		if len(got.PV) != len(tc.want.PV) {
			t.Errorf("ParseInfo(%q).PV = %v, want %v", tc.line, got.PV, tc.want.PV)
			continue
		}
		for i := range got.PV {
			if got.PV[i] != tc.want.PV[i] {
				t.Errorf("ParseInfo(%q).PV[%d] = %q, want %q", tc.line, i, got.PV[i], tc.want.PV[i])
			}
		}
	}
}

func TestFindBinary(t *testing.T) {
	if _, err := FindBinary("definitely-not-a-real-engine-xyz"); err == nil {
		t.Error("FindBinary accepted a missing explicit path")
	}
	if p, err := FindBinary(os.Args[0]); err != nil || p != os.Args[0] {
		t.Errorf("FindBinary(os.Args[0]) = %q, %v", p, err)
	}
}

func TestScoreString(t *testing.T) {
	if got := (Info{}).ScoreString(); got != "" {
		t.Errorf("ScoreString() = %q, want empty", got)
	}
	if got := (Info{HasScore: true, HasMate: true, ScoreMate: -4}).ScoreString(); got != "#-4" {
		t.Errorf("ScoreString() = %q, want #-4", got)
	}
}
