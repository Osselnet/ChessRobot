// Package api exposes the chess robot over an HTTP/JSON REST interface.
//
// It is the "external server" front end: it wraps the Stockfish analysis
// engine, the physical robot arm and the chess game state behind simple JSON
// endpoints, so any client (web UI, Raspberry Pi service, script) can drive
// the system without speaking MCP.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chessrobot/mcp-server/internal/camera"
	"github.com/chessrobot/mcp-server/internal/chess"
	"github.com/chessrobot/mcp-server/internal/engine"
	"github.com/chessrobot/mcp-server/internal/game"
	"github.com/chessrobot/mcp-server/internal/hmi"
	"github.com/chessrobot/mcp-server/internal/robot"
	"github.com/chessrobot/mcp-server/internal/vision"
)

const maxBodyBytes = 1 << 20 // 1 MiB

// HMI is the local front panel (16x4 display + buttons) the API can observe
// and drive, so the web UI can mirror and simulate the physical controls.
type HMI interface {
	Snapshot() hmi.Snapshot
	Inject(e hmi.Event) error
}

// Server is the HTTP API.
type Server struct {
	engine  *engine.Engine
	game    *game.Game
	robot   *robot.Controller
	hmi     HMI
	camera  *camera.Camera
	vision  *vision.Service
	vclient *vision.Client
	log     *log.Logger
	start   time.Time

	// engineMu serialises searches: a UCI engine handles one search at a time.
	engineMu sync.Mutex
}

// Options configures a Server. Engine may be nil when Stockfish is unavailable.
type Options struct {
	Engine *engine.Engine
	Game   *game.Game
	Robot  *robot.Controller
	HMI    HMI
	Camera *camera.Camera
	Vision *vision.Service
	// VisionClient is the sidecar client used for training and dataset
	// management; it may be nil when the sidecar is unavailable.
	VisionClient *vision.Client
	Logger       *log.Logger
}

// NewServer creates an API server.
func NewServer(opts Options) *Server {
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	return &Server{
		engine:  opts.Engine,
		game:    opts.Game,
		robot:   opts.Robot,
		hmi:     opts.HMI,
		camera:  opts.Camera,
		vision:  opts.Vision,
		vclient: opts.VisionClient,
		log:     logger,
		start:   time.Now(),
	}
}

// Handler builds the http.Handler with all routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", s.handleHealth)

	mux.HandleFunc("GET /api/board", s.handleBoard)
	mux.HandleFunc("GET /api/moves", s.handleMoves)
	mux.HandleFunc("POST /api/board/reset", s.handleBoardReset)
	mux.HandleFunc("POST /api/board/load", s.handleBoardLoad)
	mux.HandleFunc("POST /api/game/new", s.handleGameNew)
	mux.HandleFunc("POST /api/move", s.handleMove)

	mux.HandleFunc("GET /api/robot/status", s.handleRobotStatus)
	mux.HandleFunc("POST /api/robot/home", s.handleRobotHome)
	mux.HandleFunc("POST /api/robot/calibrate", s.handleRobotCalibrate)
	mux.HandleFunc("POST /api/robot/grip", s.handleRobotGrip)
	mux.HandleFunc("POST /api/robot/move", s.handleRobotMove)
	mux.HandleFunc("POST /api/robot/raw", s.handleRobotRaw)

	mux.HandleFunc("GET /api/engine", s.handleEngineInfo)
	mux.HandleFunc("POST /api/engine/analyze", s.handleEngineAnalyze)
	mux.HandleFunc("POST /api/engine/bestmove", s.handleEngineBestMove)
	mux.HandleFunc("POST /api/engine/play", s.handleEnginePlay)

	mux.HandleFunc("GET /api/camera", s.handleCamera)
	mux.HandleFunc("POST /api/camera/snapshot", s.handleCameraSnapshot)
	mux.HandleFunc("GET /api/vision", s.handleVision)
	mux.HandleFunc("POST /api/vision/detect", s.handleVisionDetect)
	mux.HandleFunc("POST /api/vision/scan", s.handleVisionScan)
	mux.HandleFunc("POST /api/vision/calibrate", s.handleVisionCalibrate)
	mux.HandleFunc("POST /api/vision/train", s.handleVisionTrain)
	mux.HandleFunc("GET /api/vision/train/status", s.handleVisionTrainStatus)
	mux.HandleFunc("GET /api/vision/dataset", s.handleVisionDataset)
	mux.HandleFunc("POST /api/vision/dataset/sample", s.handleVisionDatasetSample)

	mux.HandleFunc("GET /api/hmi", s.handleHMI)
	mux.HandleFunc("POST /api/hmi/event", s.handleHMIEvent)

	mux.HandleFunc("GET /", s.handleIndex)

	return withCORS(withRecovery(mux, s.log))
}

// ---------------------------------------------------------------------------
// Middleware
// ---------------------------------------------------------------------------

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func withRecovery(next http.Handler, logger *log.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				logger.Printf("api: panic serving %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------
// JSON helpers
// ---------------------------------------------------------------------------

func decodeJSON(w http.ResponseWriter, r *http.Request, dst interface{}) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil // empty body: all fields optional
		}
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("api: encode response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) badRequest(w http.ResponseWriter, err error) {
	writeError(w, http.StatusBadRequest, err.Error())
}

// ---------------------------------------------------------------------------
// System endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	type health struct {
		Status      string `json:"status"`
		UptimeS     int64  `json:"uptime_s"`
		Engine      bool   `json:"engine"`
		EngineID    string `json:"engine_name,omitempty"`
		Camera      bool   `json:"camera"`
		Vision      bool   `json:"vision"`
		VisionReady bool   `json:"vision_ready"`
		DryRun      bool   `json:"dry_run"`
		SideToMove  string `json:"side_to_move"`
	}
	h := health{
		Status:  "ok",
		UptimeS: int64(time.Since(s.start).Seconds()),
		Engine:  s.engine != nil,
		Camera:  s.camera != nil,
		Vision:  s.vision != nil,
		DryRun:  s.game != nil && s.game.DryRun(),
	}
	if s.engine != nil {
		h.EngineID = s.engine.Name()
	}
	if s.vision != nil && s.vision.Recognizer() != nil {
		h.VisionReady = s.vision.Recognizer().Name() != "" && s.vision.Recognizer().Name() != "none"
	}
	if s.game != nil {
		h.SideToMove = s.game.State().SideToMove
	}
	writeJSON(w, http.StatusOK, h)
}

// ---------------------------------------------------------------------------
// Board / game endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.game.State())
}

func (s *Server) handleMoves(w http.ResponseWriter, r *http.Request) {
	square := strings.TrimSpace(r.URL.Query().Get("square"))
	if square == "" {
		writeJSON(w, http.StatusOK, map[string]any{"moves": s.game.LegalMoves()})
		return
	}
	file, rank, err := chessParseSquare(square)
	if err != nil {
		s.badRequest(w, err)
		return
	}
	moves, err := s.game.LegalMovesFrom(file, rank)
	if err != nil {
		s.badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"square": square, "moves": moves})
}

// handleBoardReset returns the board to the opening position, keeping the
// colours the game was started with.
func (s *Server) handleBoardReset(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.game.Reset())
}

// handleGameNew starts a new game and fixes the human's colour. The colour is
// chosen before the game starts and then holds for the whole game: the human
// plays it and the engine plays the other side. Use /api/board/reset to restart
// with the same colours.
func (s *Server) handleGameNew(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HumanColor string `json:"human_color"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	color := s.game.HumanColor()
	if strings.TrimSpace(req.HumanColor) != "" {
		c, err := game.ParseColor(req.HumanColor)
		if err != nil {
			s.badRequest(w, err)
			return
		}
		color = c
	}
	state, err := s.game.NewGame(color)
	if err != nil {
		s.badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

// handleBoardLoad loads an arbitrary position. The colours chosen for the game
// are kept: whether it is the human's or the robot's turn follows the side to
// move of the loaded FEN, so a position may be inspected or set up for a
// post-mortem without changing who plays which side.
func (s *Server) handleBoardLoad(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FEN string `json:"fen"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if strings.TrimSpace(req.FEN) == "" {
		s.badRequest(w, errors.New("'fen' is required"))
		return
	}
	state, err := s.game.LoadFEN(req.FEN)
	if err != nil {
		s.badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

// handleMove records a move made by the human. The human moves the pieces by
// hand, so the arm is never asked to execute the move here, and moves for the
// robot's side are refused: those are played by the engine through
// /api/engine/play or the local panel.
func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Move string `json:"move"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if strings.TrimSpace(req.Move) == "" {
		s.badRequest(w, errors.New("'move' is required (e.g. 'e2e4')"))
		return
	}

	res, err := s.game.HumanMove(req.Move)
	if err != nil {
		status := http.StatusUnprocessableEntity
		if s.game.State().RobotToMove {
			status = http.StatusForbidden
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ---------------------------------------------------------------------------
// Robot endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleRobotStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.robot.GetStatus()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	base, shoulder, elbow, posErr := s.robot.GetPosition()
	reachMin, reachMax := s.robot.ReachEnvelope()
	resp := map[string]any{
		"status":     status,
		"dry_run":    s.robot.DryRun(),
		"joints_deg": map[string]float64{"base": base, "shoulder": shoulder, "elbow": elbow},
		"reach_mm":   map[string]float64{"min": reachMin, "max": reachMax},
	}
	if posErr != nil {
		resp["position_error"] = posErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRobotHome(w http.ResponseWriter, r *http.Request) {
	if err := s.robot.HomeRobot(); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "homed"})
}

func (s *Server) handleRobotCalibrate(w http.ResponseWriter, r *http.Request) {
	if err := s.robot.CalibrateRobot(); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	endstops, _ := s.robot.Endstops()
	writeJSON(w, http.StatusOK, map[string]any{"status": "calibrated", "endstops": endstops})
}

func (s *Server) handleRobotGrip(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if err := s.robot.GripPiece(strings.ToLower(strings.TrimSpace(req.Action))); err != nil {
		s.badRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "action": req.Action})
}

func (s *Server) handleRobotMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	fromFile, fromRank, err := chessParseSquare(req.From)
	if err != nil {
		s.badRequest(w, err)
		return
	}
	toFile, toRank, err := chessParseSquare(req.To)
	if err != nil {
		s.badRequest(w, err)
		return
	}
	if err := s.robot.MovePiece(fromFile, fromRank, toFile, toRank); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "moved", "from": req.From, "to": req.To})
}

func (s *Server) handleRobotRaw(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Command string `json:"command"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if strings.TrimSpace(req.Command) == "" {
		s.badRequest(w, errors.New("'command' is required"))
		return
	}
	resp, err := s.robot.SendRaw(req.Command)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"response": resp})
}

// ---------------------------------------------------------------------------
// Engine endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleEngineInfo(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "stockfish engine is not available")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"name":   s.engine.Name(),
		"author": s.engine.Author(),
	})
}

// analyzeRequest is the shared body of the analysis endpoints.
type analyzeRequest struct {
	FEN        string   `json:"fen"`
	Moves      []string `json:"moves"`
	Depth      int      `json:"depth"`
	MoveTimeMs int      `json:"movetime_ms"`
	Nodes      int64    `json:"nodes"`
	MultiPV    int      `json:"multipv"`
	Execute    *bool    `json:"execute"`
}

func (req analyzeRequest) limits() engine.Limits {
	return engine.Limits{
		Depth:    req.Depth,
		MoveTime: time.Duration(req.MoveTimeMs) * time.Millisecond,
		Nodes:    req.Nodes,
	}
}

func (s *Server) handleEngineAnalyze(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "stockfish engine is not available")
		return
	}
	var req analyzeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if err := s.rejectHintForHuman(req.FEN); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}

	infos, best, err := s.analyse(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, analysisResponse(best, infos))
}

// rejectHintForHuman refuses engine analysis of the human's turn. The human
// plays alone: the engine is there to move the robot's pieces, not to advise
// the opponent. An explicit FEN for any other position (a drill, a post-mortem)
// is still allowed.
func (s *Server) rejectHintForHuman(fen string) error {
	fen = strings.TrimSpace(fen)
	gameFEN := s.game.FEN()
	if fen == "" {
		fen = gameFEN
	}
	if game.PositionKey(fen) != game.PositionKey(gameFEN) {
		return nil
	}
	if s.game.HumanToMove() {
		return errors.New("engine analysis of the human's turn is disabled: the human plays without hints")
	}
	return nil
}

func (s *Server) analyse(req analyzeRequest) ([]engine.Info, string, error) {
	s.engineMu.Lock()
	defer s.engineMu.Unlock()

	if req.MultiPV > 0 {
		if err := s.engine.SetOption("MultiPV", strconv.Itoa(req.MultiPV)); err != nil {
			return nil, "", err
		}
	}

	var infos []engine.Info
	best, err := s.engine.Analyse(req.FEN, req.Moves, req.limits(), func(i engine.Info) {
		if i.HasScore || len(i.PV) > 0 {
			infos = append(infos, i)
		}
	})
	if err != nil {
		return nil, "", err
	}
	return infos, best, nil
}

// analysisResponse builds the JSON payload shared by the analysis endpoints.
type analyzeResponse struct {
	BestMove string        `json:"best_move"`
	Final    engine.Info   `json:"final"`
	Score    string        `json:"score"`
	Lines    []engine.Info `json:"lines"`
}

func analysisResponse(best string, infos []engine.Info) analyzeResponse {
	resp := analyzeResponse{BestMove: best, Lines: infos}
	if len(infos) > 0 {
		last := infos[len(infos)-1]
		resp.Final = last
		resp.Score = last.ScoreString()
	}
	return resp
}

func (s *Server) handleEngineBestMove(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "stockfish engine is not available")
		return
	}
	var req analyzeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if err := s.rejectHintForHuman(req.FEN); err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	infos, best, err := s.analyse(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	resp := analysisResponse(best, infos)
	writeJSON(w, http.StatusOK, map[string]any{
		"best_move": resp.BestMove,
		"score":     resp.Score,
		"final":     resp.Final,
	})
}

// handleEnginePlay asks the engine to play the robot's side. The engine only
// ever moves the robot's pieces: the request is refused when the human is to
// move, so the engine cannot be used to suggest moves for the human. When
// execute is true (the default) the move is also played on the robot.
func (s *Server) handleEnginePlay(w http.ResponseWriter, r *http.Request) {
	if s.engine == nil {
		writeError(w, http.StatusServiceUnavailable, "stockfish engine is not available")
		return
	}
	if !s.game.RobotToMove() {
		writeError(w, http.StatusConflict, "the engine plays only the robot's side: it is the human's turn")
		return
	}
	var req analyzeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	// The position always comes from the game: the engine's turn is the
	// robot's turn, and no other position may be played onto the board.
	req.FEN = s.game.FEN()

	infos, best, err := s.analyse(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	execute := true
	if req.Execute != nil {
		execute = *req.Execute
	}

	result := map[string]any{
		"analysis": analysisResponse(best, infos),
	}
	if best != "" && best != "(none)" {
		mv, err := s.game.EngineMove(best, execute)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		result["move"] = mv
	}
	writeJSON(w, http.StatusOK, result)
}

// ---------------------------------------------------------------------------
// Camera endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleCamera(w http.ResponseWriter, r *http.Request) {
	if s.camera == nil {
		writeError(w, http.StatusServiceUnavailable, "camera is not available")
		return
	}
	writeJSON(w, http.StatusOK, s.camera.Status())
}

// handleCameraSnapshot grabs a frame and returns it as image/jpeg.
func (s *Server) handleCameraSnapshot(w http.ResponseWriter, r *http.Request) {
	if s.camera == nil {
		writeError(w, http.StatusServiceUnavailable, "camera is not available")
		return
	}
	frame, err := s.camera.Grab()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(frame)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(frame)
}

// ---------------------------------------------------------------------------
// Vision endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleVision(w http.ResponseWriter, r *http.Request) {
	if s.vision == nil {
		writeError(w, http.StatusServiceUnavailable, "vision is not available")
		return
	}
	resp := map[string]any{}
	if rec := s.vision.Recognizer(); rec != nil {
		cal := rec.Calibration()
		resp["detector"] = rec.Name()
		resp["calibration"] = cal
		resp["calibrated"] = cal.Set()
		resp["confidence"] = rec.Confidence()
	} else {
		resp["detector"] = "none"
	}
	if s.vclient != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if info, err := s.vclient.Health(ctx); err == nil {
			resp["model"] = info
		} else {
			resp["model_error"] = err.Error()
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleVisionDetect detects pieces in a supplied frame (base64) or in a fresh
// camera frame.
func (s *Server) handleVisionDetect(w http.ResponseWriter, r *http.Request) {
	if s.vision == nil {
		writeError(w, http.StatusServiceUnavailable, "vision is not available")
		return
	}
	rec := s.vision.Recognizer()
	if rec == nil {
		writeError(w, http.StatusServiceUnavailable, "vision detector is not available")
		return
	}
	var req struct {
		Image      string  `json:"image"`
		Confidence float64 `json:"confidence"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if req.Confidence > 0 {
		rec.SetConfidence(req.Confidence)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var (
		dets []vision.Detection
		err  error
	)
	if strings.TrimSpace(req.Image) != "" {
		frame, derr := decodeBase64Image(req.Image)
		if derr != nil {
			s.badRequest(w, derr)
			return
		}
		dets, err = rec.Detect(ctx, frame)
	} else {
		dets, err = s.vision.Detect(ctx)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"detections": dets, "count": len(dets)})
}

// handleVisionScan recognises the whole board. With apply (the default) the
// scanned position is reconciled with the game: a move the human made by hand is
// recognised and recorded, anything else loads the position as it was scanned.
func (s *Server) handleVisionScan(w http.ResponseWriter, r *http.Request) {
	if s.vision == nil {
		writeError(w, http.StatusServiceUnavailable, "vision is not available")
		return
	}
	rec := s.vision.Recognizer()
	if rec == nil {
		writeError(w, http.StatusServiceUnavailable, "vision detector is not available")
		return
	}
	var req struct {
		Image      string `json:"image"`
		SideToMove string `json:"side_to_move"`
		Apply      *bool  `json:"apply"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	// The side to move after the scan is the human's side when the scan fixes a
	// human move; the detector is asked for it so the result FEN is complete.
	side := strings.TrimSpace(req.SideToMove)
	if side == "" && s.game != nil {
		side = s.game.RobotColor().String()
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var (
		res vision.Result
		err error
	)
	if strings.TrimSpace(req.Image) != "" {
		frame, derr := decodeBase64Image(req.Image)
		if derr != nil {
			s.badRequest(w, derr)
			return
		}
		res, err = rec.Scan(ctx, frame, side)
	} else {
		res, err = s.vision.Scan(ctx, side)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	resp := map[string]any{"result": res}
	apply := true
	if req.Apply != nil {
		apply = *req.Apply
	}
	if apply && s.game != nil {
		sync, lerr := s.game.SyncFEN(res.FEN)
		if lerr != nil {
			resp["apply_error"] = lerr.Error()
		} else {
			resp["state"] = sync.State
			resp["applied"] = sync
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleVisionCalibrate reads or sets the board corner calibration.
func (s *Server) handleVisionCalibrate(w http.ResponseWriter, r *http.Request) {
	if s.vision == nil {
		writeError(w, http.StatusServiceUnavailable, "vision is not available")
		return
	}
	rec := s.vision.Recognizer()
	if rec == nil {
		writeError(w, http.StatusServiceUnavailable, "vision detector is not available")
		return
	}
	var req struct {
		Corners    [4][2]float64 `json:"corners"`
		Confidence *float64      `json:"confidence"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	if req.Confidence != nil {
		rec.SetConfidence(*req.Confidence)
	}

	set := false
	for _, c := range req.Corners {
		if c[0] != 0 || c[1] != 0 {
			set = true
			break
		}
	}
	if set {
		var cal vision.Calibration
		for i, c := range req.Corners {
			cal.Corners[i] = vision.Point{X: c[0], Y: c[1]}
		}
		if !cal.Set() {
			s.badRequest(w, errors.New("corners do not form a valid board quad"))
			return
		}
		rec.SetCalibration(cal)
	}

	cal := rec.Calibration()
	writeJSON(w, http.StatusOK, map[string]any{
		"calibration": cal,
		"calibrated":  cal.Set(),
		"confidence":  rec.Confidence(),
	})
}

// ---------------------------------------------------------------------------
// Training and dataset endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleVisionTrain(w http.ResponseWriter, r *http.Request) {
	if s.vclient == nil {
		writeError(w, http.StatusServiceUnavailable, "vision sidecar is not available")
		return
	}
	var req vision.TrainRequest
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	job, err := s.vclient.Train(ctx, req)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleVisionTrainStatus(w http.ResponseWriter, r *http.Request) {
	if s.vclient == nil {
		writeError(w, http.StatusServiceUnavailable, "vision sidecar is not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	job, err := s.vclient.TrainStatus(ctx, r.URL.Query().Get("id"))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleVisionDataset(w http.ResponseWriter, r *http.Request) {
	if s.vclient == nil {
		writeError(w, http.StatusServiceUnavailable, "vision sidecar is not available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	stats, err := s.vclient.Dataset(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// handleVisionDatasetSample stores one labelled frame in the training dataset.
func (s *Server) handleVisionDatasetSample(w http.ResponseWriter, r *http.Request) {
	if s.vclient == nil {
		writeError(w, http.StatusServiceUnavailable, "vision sidecar is not available")
		return
	}
	var sample vision.Sample
	if err := decodeJSON(w, r, &sample); err != nil {
		s.badRequest(w, err)
		return
	}
	if strings.TrimSpace(sample.Image) == "" {
		s.badRequest(w, errors.New("'image' is required (base64 JPEG/PNG)"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if err := s.vclient.AddSample(ctx, sample); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "stored"})
}

// decodeBase64Image decodes a raw base64 image or a data: URL.
func decodeBase64Image(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "data:") {
		if i := strings.Index(s, ","); i >= 0 {
			s = s[i+1:]
		}
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("invalid base64 image: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("empty image")
	}
	return data, nil
}

// ---------------------------------------------------------------------------
// Local HMI endpoints
// ---------------------------------------------------------------------------

// handleHMI returns the local panel state (rendered screen + menu state).
func (s *Server) handleHMI(w http.ResponseWriter, r *http.Request) {
	if s.hmi == nil {
		writeError(w, http.StatusServiceUnavailable, "local HMI is not enabled")
		return
	}
	writeJSON(w, http.StatusOK, s.hmi.Snapshot())
}

// handleHMIEvent injects a button event as if the physical button was pressed.
// A "press" (the default) is delivered as a full click (press then release);
// "long" triggers the long-press action (emergency stop).
func (s *Server) handleHMIEvent(w http.ResponseWriter, r *http.Request) {
	if s.hmi == nil {
		writeError(w, http.StatusServiceUnavailable, "local HMI is not enabled")
		return
	}
	var req struct {
		Button string `json:"button"`
		Kind   string `json:"kind"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.badRequest(w, err)
		return
	}
	btn, err := hmi.ParseButton(req.Button)
	if err != nil {
		s.badRequest(w, err)
		return
	}
	kind, err := hmi.ParseEventKind(req.Kind)
	if err != nil {
		s.badRequest(w, err)
		return
	}

	now := time.Now()
	switch kind {
	case hmi.KindLong:
		err = s.hmi.Inject(hmi.Event{Button: btn, Kind: hmi.KindLong, At: now})
	default:
		err = s.hmi.Inject(hmi.Event{Button: btn, Kind: hmi.KindPress, At: now})
		if err == nil {
			err = s.hmi.Inject(hmi.Event{Button: btn, Kind: hmi.KindRelease, At: now.Add(time.Millisecond)})
		}
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "queued", "button": btn.String()})
}

// ---------------------------------------------------------------------------
// Index / status page
// ---------------------------------------------------------------------------

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, indexHTML)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// chessParseSquare converts algebraic notation ("e4") to file/rank.
func chessParseSquare(s string) (int, int, error) {
	sq, err := chess.ParseSquare(s)
	if err != nil {
		return 0, 0, err
	}
	return chess.FileOf(sq), chess.RankOf(sq), nil
}

const indexHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>ChessRobot Server</title>
<style>
 body{font-family:system-ui,Segoe UI,Arial,sans-serif;max-width:760px;margin:2rem auto;padding:0 1rem;color:#1a1a1a}
 pre{background:#f4f4f4;padding:1rem;border-radius:6px;overflow:auto}
 code{background:#f4f4f4;padding:.1rem .3rem;border-radius:3px}
 table{border-collapse:collapse;width:100%}td,th{border:1px solid #ddd;padding:.4rem .6rem;text-align:left}
</style>
</head>
<body>
<h1>ChessRobot Server</h1>
<p>HTTP/JSON API wrapping Stockfish, the robot arm and the chess game state.</p>
<h2>Endpoints</h2>
<table>
<tr><th>Method</th><th>Path</th><th>Description</th></tr>
<tr><td>GET</td><td><code>/api/health</code></td><td>Server, engine and robot status</td></tr>
<tr><td>GET</td><td><code>/api/board</code></td><td>Current position, legal moves, status</td></tr>
<tr><td>GET</td><td><code>/api/moves?square=e2</code></td><td>Legal moves (optionally from a square)</td></tr>
<tr><td>POST</td><td><code>/api/board/reset</code></td><td>Reset to the opening position, keeping the colours</td></tr>
<tr><td>POST</td><td><code>/api/board/load</code></td><td>Load a position from FEN</td></tr>
<tr><td>POST</td><td><code>/api/game/new</code></td><td>New game; pick the human's colour (<code>{"human_color":"black"}</code>)</td></tr>
<tr><td>POST</td><td><code>/api/move</code></td><td>Record a move the human played by hand (no arm)</td></tr>
<tr><td>GET</td><td><code>/api/robot/status</code></td><td>Robot status and joint angles</td></tr>
<tr><td>POST</td><td><code>/api/robot/home</code></td><td>Home the arm (G28)</td></tr>
<tr><td>POST</td><td><code>/api/robot/calibrate</code></td><td>Home and report endstops</td></tr>
<tr><td>POST</td><td><code>/api/robot/grip</code></td><td>Open/close the gripper servo</td></tr>
<tr><td>POST</td><td><code>/api/robot/move</code></td><td>Raw physical move between squares</td></tr>
<tr><td>POST</td><td><code>/api/robot/raw</code></td><td>Send a raw G-code command</td></tr>
<tr><td>GET</td><td><code>/api/engine</code></td><td>Engine name and author</td></tr>
<tr><td>POST</td><td><code>/api/engine/analyze</code></td><td>Analyse a position (refused on the human's turn)</td></tr>
<tr><td>POST</td><td><code>/api/engine/bestmove</code></td><td>Best move for a position (refused on the human's turn)</td></tr>
<tr><td>POST</td><td><code>/api/engine/play</code></td><td>Engine plays the robot's side on the arm (<code>{"execute":false}</code> to move it logically only)</td></tr>
<tr><td>GET</td><td><code>/api/camera</code></td><td>USB camera status</td></tr>
<tr><td>POST</td><td><code>/api/camera/snapshot</code></td><td>Grab a frame (image/jpeg)</td></tr>
<tr><td>GET</td><td><code>/api/vision</code></td><td>Detector, model and calibration state</td></tr>
<tr><td>POST</td><td><code>/api/vision/detect</code></td><td>Detect pieces in a frame</td></tr>
<tr><td>POST</td><td><code>/api/vision/scan</code></td><td>Recognise the board; record a human move or load the FEN</td></tr>
<tr><td>POST</td><td><code>/api/vision/calibrate</code></td><td>Get/set the board corner calibration</td></tr>
<tr><td>POST</td><td><code>/api/vision/train</code></td><td>Train the YOLOv8-nano model</td></tr>
<tr><td>GET</td><td><code>/api/vision/train/status</code></td><td>Training progress</td></tr>
<tr><td>GET</td><td><code>/api/vision/dataset</code></td><td>Dataset statistics</td></tr>
<tr><td>POST</td><td><code>/api/vision/dataset/sample</code></td><td>Add a labelled training image</td></tr>
<tr><td>GET</td><td><code>/api/hmi</code></td><td>Local panel screen and menu state</td></tr>
<tr><td>POST</td><td><code>/api/hmi/event</code></td><td>Simulate a local button press</td></tr>
</table>
<h2>Example</h2>
<pre>curl -s -XPOST localhost:8080/api/game/new \
  -H 'Content-Type: application/json' -d '{"human_color":"black"}'
curl -s -XPOST localhost:8080/api/engine/play \
  -H 'Content-Type: application/json' -d '{"movetime_ms":500}'</pre>
</body>
</html>
`
