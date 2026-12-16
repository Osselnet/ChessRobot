package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/chessrobot/mcp-server/internal/camera"
	"github.com/chessrobot/mcp-server/internal/game"
	"github.com/chessrobot/mcp-server/internal/robot"
	"github.com/chessrobot/mcp-server/internal/vision"
)

// testCalibration is a board drawn in an 800x800 image, White at the bottom.
func testCalibration() vision.Calibration {
	return vision.Calibration{Corners: [4]vision.Point{
		{X: 0, Y: 0}, {X: 800, Y: 0}, {X: 800, Y: 800}, {X: 0, Y: 800},
	}}
}

// newVisionServer builds an API server with a mock camera and a mock detector
// reporting the standard opening position.
func newVisionServer(t *testing.T) (*Server, *game.Game) {
	t.Helper()
	controller := robot.NewController(nil, robot.DefaultConfig(), robot.DefaultDimensions())
	g := game.New(controller)

	cal := testCalibration()
	cam := camera.New(camera.Config{Mock: true, Width: 200, Height: 200})
	det := vision.NewMockDetector("mock-yolov8n", vision.StartPositionDetections(cal))
	svc := vision.NewService(cam, vision.NewRecognizer(det, cal, 0.25))

	return NewServer(Options{Camera: cam, Vision: svc, Game: g, Robot: controller}), g
}

func TestCameraEndpoints(t *testing.T) {
	s, _ := newVisionServer(t)

	rec := do(t, s, http.MethodGet, "/api/camera", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("camera status = %d", rec.Code)
	}
	st := decode[struct {
		Available bool `json:"available"`
		Mock      bool `json:"mock"`
	}](t, rec)
	if !st.Available || !st.Mock {
		t.Errorf("camera status = %+v", st)
	}

	rec = do(t, s, http.MethodPost, "/api/camera/snapshot", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("snapshot status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/jpeg") {
		t.Errorf("content-type = %q", ct)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte{0xFF, 0xD8}) {
		t.Error("snapshot is not a JPEG")
	}
}

func TestCameraUnavailable(t *testing.T) {
	s, _ := newTestServer(t, false)
	if rec := do(t, s, http.MethodGet, "/api/camera", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

func TestVisionScan(t *testing.T) {
	s, g := newVisionServer(t)

	rec := do(t, s, http.MethodPost, "/api/vision/scan", `{"apply":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("scan status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Result struct {
			FEN string `json:"fen"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode scan: %v", err)
	}
	if !strings.HasPrefix(resp.Result.FEN, "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR") {
		t.Errorf("fen = %s", resp.Result.FEN)
	}

	// Applying the scan (the default) loads the position into the game.
	rec = do(t, s, http.MethodPost, "/api/vision/scan", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("scan+apply status = %d", rec.Code)
	}
	if got := g.FEN(); !strings.HasPrefix(got, "rnbqkbnr/pppppppp") {
		t.Errorf("game fen after scan = %s", got)
	}
}

func TestVisionInfoAndDetect(t *testing.T) {
	s, _ := newVisionServer(t)

	rec := do(t, s, http.MethodGet, "/api/vision", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("info status = %d", rec.Code)
	}
	info := decode[struct {
		Detector   string `json:"detector"`
		Calibrated bool   `json:"calibrated"`
	}](t, rec)
	if info.Detector != "mock-yolov8n" || !info.Calibrated {
		t.Errorf("info = %+v", info)
	}

	rec = do(t, s, http.MethodPost, "/api/vision/detect", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("detect status = %d, body=%s", rec.Code, rec.Body.String())
	}
	d := decode[struct {
		Count int `json:"count"`
	}](t, rec)
	if d.Count != 32 {
		t.Errorf("detect count = %d, want 32", d.Count)
	}
}

func TestVisionCalibrate(t *testing.T) {
	s, _ := newVisionServer(t)

	body := `{"corners":[[10,20],[610,20],[610,620],[10,620]],"confidence":0.4}`
	rec := do(t, s, http.MethodPost, "/api/vision/calibrate", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("calibrate status = %d, body=%s", rec.Code, rec.Body.String())
	}
	out := decode[struct {
		Calibrated bool    `json:"calibrated"`
		Confidence float64 `json:"confidence"`
	}](t, rec)
	if !out.Calibrated || out.Confidence != 0.4 {
		t.Errorf("calibrate = %+v", out)
	}

	// A degenerate quad is rejected.
	rec = do(t, s, http.MethodPost, "/api/vision/calibrate", `{"corners":[[5,5],[5,5],[5,5],[5,5]]}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("degenerate status = %d, want 400", rec.Code)
	}
}

func TestVisionTrainingUnavailable(t *testing.T) {
	s, _ := newVisionServer(t)
	rec := do(t, s, http.MethodPost, "/api/vision/train", `{"epochs":1}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("train status = %d, want 503", rec.Code)
	}
}
