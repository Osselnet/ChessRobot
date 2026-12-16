package vision

import (
	"context"
	"strings"
)

// MockDetector is a deterministic Detector used by tests and dry-run mode.
type MockDetector struct {
	name string
	dets []Detection
	err  error
}

// NewMockDetector returns a detector that always reports dets.
func NewMockDetector(name string, dets []Detection) *MockDetector {
	if strings.TrimSpace(name) == "" {
		name = "mock-yolov8n"
	}
	return &MockDetector{name: name, dets: dets}
}

// NewFailingDetector returns a detector whose Detect always fails.
func NewFailingDetector(err error) *MockDetector {
	return &MockDetector{name: "mock-yolov8n", err: err}
}

// Name reports the detector label.
func (m *MockDetector) Name() string { return m.name }

// SetDetections replaces the canned detections.
func (m *MockDetector) SetDetections(dets []Detection) { m.dets = dets }

// Detect returns the canned detections, filtered by the confidence threshold.
func (m *MockDetector) Detect(ctx context.Context, jpeg []byte, confidence float64) ([]Detection, error) {
	if m.err != nil {
		return nil, m.err
	}
	out := make([]Detection, 0, len(m.dets))
	for _, d := range m.dets {
		if confidence > 0 && d.Confidence < confidence {
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

// DetectionAt builds a detection centred on a board square with a box roughly a
// third of a square wide, for the given class name.
func DetectionAt(cal Calibration, file, rank int, class string, confidence float64) (Detection, bool) {
	center, err := cal.SquareCenter(file, rank)
	if err != nil {
		return Detection{}, false
	}
	half := cal.SquareSize() / 3
	return Detection{
		Class:      class,
		Confidence: confidence,
		Box: Box{
			X1: center.X - half,
			Y1: center.Y - half,
			X2: center.X + half,
			Y2: center.Y + half,
		},
	}, true
}

// StartPositionDetections returns detections for every piece of the standard
// opening position, useful for tests and for verifying a calibration.
func StartPositionDetections(cal Calibration) []Detection {
	back := []string{"rook", "knight", "bishop", "queen", "king", "bishop", "knight", "rook"}
	out := make([]Detection, 0, 32)
	for file := 0; file < 8; file++ {
		if d, ok := DetectionAt(cal, file, 1, "white_pawn", 0.99); ok {
			out = append(out, d)
		}
		if d, ok := DetectionAt(cal, file, 6, "black_pawn", 0.99); ok {
			out = append(out, d)
		}
		if d, ok := DetectionAt(cal, file, 0, "white_"+back[file], 0.99); ok {
			out = append(out, d)
		}
		if d, ok := DetectionAt(cal, file, 7, "black_"+back[file], 0.99); ok {
			out = append(out, d)
		}
	}
	return out
}
