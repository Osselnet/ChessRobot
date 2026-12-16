// Package engine implements a minimal UCI client for the Stockfish chess
// engine. The engine runs as a child process on the same machine (typically a
// Raspberry Pi that also drives the robot arm over USB serial).
package engine

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Info is a snapshot of the engine's analysis of the current position.
type Info struct {
	Depth     int      `json:"depth"`
	SelDepth  int      `json:"seldepth"`
	MultiPV   int      `json:"multipv"`
	ScoreCP   int      `json:"score_cp"`
	ScoreMate int      `json:"score_mate"`
	HasScore  bool     `json:"has_score"`
	HasMate   bool     `json:"has_mate"`
	Nodes     int64    `json:"nodes"`
	NPS       int64    `json:"nps"`
	TimeMs    int64    `json:"time_ms"`
	PV        []string `json:"pv"`
}

// ScoreString renders the score for display, e.g. "+0.24" or "#3".
func (i Info) ScoreString() string {
	if !i.HasScore {
		return ""
	}
	if i.HasMate {
		if i.ScoreMate >= 0 {
			return fmt.Sprintf("#%d", i.ScoreMate)
		}
		return fmt.Sprintf("#-%d", -i.ScoreMate)
	}
	return fmt.Sprintf("%+.2f", float64(i.ScoreCP)/100)
}

// Limits describes how long/how deep the engine should search.
type Limits struct {
	MoveTime time.Duration
	Depth    int
	Nodes    int64
	Infinite bool
	Timeout  time.Duration
}

func (l Limits) command() string {
	switch {
	case l.Infinite:
		return "go infinite"
	case l.Depth > 0:
		return fmt.Sprintf("go depth %d", l.Depth)
	case l.Nodes > 0:
		return fmt.Sprintf("go nodes %d", l.Nodes)
	case l.MoveTime > 0:
		return fmt.Sprintf("go movetime %d", l.MoveTime.Milliseconds())
	default:
		return "go movetime 1000"
	}
}

// Options configures the engine process and its UCI options.
type Options struct {
	// Path is the engine executable. When empty, FindBinary is used.
	Path string
	// Args are extra process arguments (also used to launch a fake engine in tests).
	Args []string
	// Env is an optional process environment override (used by tests).
	Env []string

	Threads    int
	Hash       int
	MultiPV    int
	SkillLevel int // 0..20; negative leaves the engine default
	UCIElo     int // 0 leaves the engine default
	ShowWDL    bool

	MoveTime time.Duration
	Depth    int
}

// Engine is a running UCI engine process.
type Engine struct {
	opts Options

	cmd   *exec.Cmd
	stdin io.WriteCloser

	mu sync.Mutex
	// searchMu serialises whole searches: a UCI engine handles one search at a
	// time, and concurrent callers would otherwise mix up bestmove delivery.
	searchMu sync.Mutex
	name     string
	author   string
	infoCb   func(Info)
	uciOK    chan struct{}
	readyOK  chan struct{}
	bestMove chan string
	closed   bool
}

// New creates an engine handle. Call Start to launch the process.
func New(opts Options) *Engine {
	return &Engine{opts: opts}
}

// Start launches the engine process and performs the UCI handshake.
func (e *Engine) Start() error {
	path := e.opts.Path
	if path == "" {
		var err error
		path, err = FindBinary("")
		if err != nil {
			return err
		}
	}

	cmd := exec.Command(path, e.opts.Args...)
	if e.opts.Env != nil {
		cmd.Env = e.opts.Env
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("engine: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("engine: stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("engine: start %s: %w", path, err)
	}

	e.cmd = cmd
	e.stdin = stdin
	e.uciOK = make(chan struct{}, 1)
	e.readyOK = make(chan struct{}, 1)
	e.bestMove = make(chan string, 1)

	go e.readLoop(stdout)

	if err := e.write("uci"); err != nil {
		return err
	}
	if err := e.waitSignal(e.uciOK, 15*time.Second, "uciok"); err != nil {
		return err
	}
	if err := e.applyOptions(); err != nil {
		return err
	}
	return e.IsReady()
}

// readLoop consumes the engine's stdout until the process exits.
func (e *Engine) readLoop(stdout io.Reader) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		e.handleLine(strings.TrimRight(sc.Text(), "\r\n"))
	}
}

// handleLine dispatches a single UCI output line.
func (e *Engine) handleLine(line string) {
	switch {
	case strings.HasPrefix(line, "id name "):
		e.mu.Lock()
		e.name = strings.TrimSpace(line[len("id name "):])
		e.mu.Unlock()
	case strings.HasPrefix(line, "id author "):
		e.mu.Lock()
		e.author = strings.TrimSpace(line[len("id author "):])
		e.mu.Unlock()
	case line == "uciok":
		signal(e.uciOK)
	case line == "readyok":
		signal(e.readyOK)
	case strings.HasPrefix(line, "info "):
		e.mu.Lock()
		cb := e.infoCb
		e.mu.Unlock()
		if cb != nil {
			cb(ParseInfo(line))
		}
	case strings.HasPrefix(line, "bestmove"):
		fields := strings.Fields(line)
		mv := ""
		if len(fields) > 1 {
			mv = fields[1]
		}
		e.mu.Lock()
		ch := e.bestMove
		e.mu.Unlock()
		signalString(ch, mv)
	}
}

// signal performs a non-blocking send on a one-slot channel.
func signal(ch chan struct{}) {
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

// signalString performs a non-blocking send of a value on a one-slot channel.
func signalString(ch chan string, v string) {
	if ch == nil {
		return
	}
	select {
	case ch <- v:
	default:
	}
}

// drain empties a buffered signal channel.
func drain(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func (e *Engine) write(cmd string) error {
	e.mu.Lock()
	closed, w := e.closed, e.stdin
	e.mu.Unlock()
	if closed || w == nil {
		return fmt.Errorf("engine: not running")
	}
	if _, err := io.WriteString(w, cmd+"\n"); err != nil {
		return fmt.Errorf("engine: write %q: %w", cmd, err)
	}
	return nil
}

func (e *Engine) waitSignal(ch chan struct{}, timeout time.Duration, what string) error {
	select {
	case <-ch:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("engine: timeout waiting for %s", what)
	}
}

// applyOptions pushes the configured UCI options to the engine.
func (e *Engine) applyOptions() error {
	set := func(name, value string) error { return e.SetOption(name, value) }

	if e.opts.Threads > 0 {
		if err := set("Threads", strconv.Itoa(e.opts.Threads)); err != nil {
			return err
		}
	}
	if e.opts.Hash > 0 {
		if err := set("Hash", strconv.Itoa(e.opts.Hash)); err != nil {
			return err
		}
	}
	if e.opts.MultiPV > 0 {
		if err := set("MultiPV", strconv.Itoa(e.opts.MultiPV)); err != nil {
			return err
		}
	}
	if e.opts.SkillLevel >= 0 && e.opts.SkillLevel <= 20 {
		if err := set("Skill Level", strconv.Itoa(e.opts.SkillLevel)); err != nil {
			return err
		}
	}
	if e.opts.UCIElo > 0 {
		if err := set("UCI_LimitStrength", "true"); err != nil {
			return err
		}
		if err := set("UCI_Elo", strconv.Itoa(e.opts.UCIElo)); err != nil {
			return err
		}
	}
	if e.opts.ShowWDL {
		if err := set("UCI_ShowWDL", "true"); err != nil {
			return err
		}
	}
	return nil
}

// SetOption sets a UCI option.
func (e *Engine) SetOption(name, value string) error {
	return e.write(fmt.Sprintf("setoption name %s value %s", name, value))
}

// IsReady blocks until the engine has processed all pending commands.
func (e *Engine) IsReady() error {
	drain(e.readyOK)
	if err := e.write("isready"); err != nil {
		return err
	}
	return e.waitSignal(e.readyOK, 15*time.Second, "readyok")
}

// NewGame tells the engine a new game has started.
func (e *Engine) NewGame() error {
	if err := e.write("ucinewgame"); err != nil {
		return err
	}
	return e.IsReady()
}

// SetPosition sets the position to analyse. An empty fen means the start
// position; moves are appended as the move list.
func (e *Engine) SetPosition(fen string, moves []string) error {
	cmd := "position startpos"
	if fen != "" && fen != "startpos" {
		cmd = "position fen " + fen
	}
	if len(moves) > 0 {
		cmd += " moves " + strings.Join(moves, " ")
	}
	return e.write(cmd)
}

// Go starts a search and blocks until the engine reports a best move. Searches
// are serialised, so concurrent callers (the HTTP API and the local HMI) are
// safe.
func (e *Engine) Go(limits Limits) (string, error) {
	e.searchMu.Lock()
	defer e.searchMu.Unlock()
	return e.goSearch(limits)
}

// goSearch runs a single search; the caller must hold searchMu.
func (e *Engine) goSearch(limits Limits) (string, error) {
	bm := make(chan string, 1)
	e.mu.Lock()
	e.bestMove = bm
	e.mu.Unlock()

	if err := e.write(limits.command()); err != nil {
		return "", err
	}

	timeout := limits.Timeout
	if timeout <= 0 {
		switch {
		case limits.Depth > 0:
			timeout = 5 * time.Minute
		case limits.Nodes > 0:
			timeout = 5 * time.Minute
		case limits.MoveTime > 0:
			timeout = limits.MoveTime + 15*time.Second
		default:
			timeout = 30 * time.Second
		}
	}

	select {
	case mv := <-bm:
		return mv, nil
	case <-time.After(timeout):
		_ = e.write("stop")
		select {
		case mv := <-bm:
			return mv, nil
		case <-time.After(15 * time.Second):
			return "", fmt.Errorf("engine: timeout waiting for bestmove")
		}
	}
}

// BestMove analyses the position with the configured limits and returns the
// engine's move in UCI notation.
func (e *Engine) BestMove(fen string, moves []string) (string, error) {
	return e.Analyse(fen, moves, Limits{MoveTime: e.opts.MoveTime, Depth: e.opts.Depth}, nil)
}

// Analyse streams engine info to cb (when non-nil) while searching, and
// returns the best move.
func (e *Engine) Analyse(fen string, moves []string, limits Limits, cb func(Info)) (string, error) {
	e.searchMu.Lock()
	defer e.searchMu.Unlock()

	e.mu.Lock()
	e.infoCb = cb
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.infoCb = nil
		e.mu.Unlock()
	}()

	if err := e.SetPosition(fen, moves); err != nil {
		return "", err
	}
	return e.goSearch(limits)
}

// Stop asks the engine to stop the current search.
func (e *Engine) Stop() error { return e.write("stop") }

// Name returns the engine's self-reported name.
func (e *Engine) Name() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.name
}

// Author returns the engine's self-reported author.
func (e *Engine) Author() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.author
}

// Close shuts the engine down, releasing the process.
func (e *Engine) Close() error {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	w, cmd := e.stdin, e.cmd
	e.mu.Unlock()

	if w != nil {
		_, _ = io.WriteString(w, "quit\n")
		_ = w.Close()
	}
	if cmd == nil || cmd.Process == nil {
		return nil
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		return nil
	}
}

// FindBinary locates a Stockfish executable. An explicit path wins; otherwise
// PATH and the usual Linux install locations are searched.
func FindBinary(explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			return "", fmt.Errorf("engine: %s: %w", explicit, err)
		}
		return explicit, nil
	}

	names := []string{"stockfish"}
	if runtime.GOOS == "windows" {
		names = []string{"stockfish.exe", "stockfish"}
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}

	fallbacks := []string{
		"/usr/games/stockfish",
		"/usr/bin/stockfish",
		"/usr/local/bin/stockfish",
		"/opt/stockfish/stockfish",
		"stockfish",
		"stockfish.exe",
	}
	for _, c := range fallbacks {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}

	return "", fmt.Errorf("engine: stockfish binary not found; install it or set engine.path")
}

// ---------------------------------------------------------------------------
// UCI info parsing
// ---------------------------------------------------------------------------

// ParseInfo parses a UCI "info" line into an Info snapshot. Unknown or
// malformed tokens are ignored.
func ParseInfo(line string) Info {
	var in Info
	tokens := strings.Fields(line)
	for i := 0; i < len(tokens); i++ {
		switch tokens[i] {
		case "depth":
			in.Depth = atoi(token(tokens, i+1))
			i++
		case "seldepth":
			in.SelDepth = atoi(token(tokens, i+1))
			i++
		case "multipv":
			in.MultiPV = atoi(token(tokens, i+1))
			i++
		case "nodes":
			in.Nodes = atoi64(token(tokens, i+1))
			i++
		case "nps":
			in.NPS = atoi64(token(tokens, i+1))
			i++
		case "time":
			in.TimeMs = atoi64(token(tokens, i+1))
			i++
		case "score":
			switch token(tokens, i+1) {
			case "cp":
				in.ScoreCP = atoi(token(tokens, i+2))
				in.HasScore = true
				i += 2
			case "mate":
				in.ScoreMate = atoi(token(tokens, i+2))
				in.HasMate = true
				in.HasScore = true
				i += 2
			}
		case "pv":
			in.PV = append([]string(nil), tokens[i+1:]...)
			i = len(tokens)
		case "string":
			i = len(tokens)
		}
	}
	return in
}

func token(tokens []string, i int) string {
	if i < 0 || i >= len(tokens) {
		return ""
	}
	return tokens[i]
}

func atoi(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}

func atoi64(s string) int64 {
	v, _ := strconv.ParseInt(s, 10, 64)
	return v
}
