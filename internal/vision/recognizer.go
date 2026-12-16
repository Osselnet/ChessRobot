package vision

import (
	"context"
	"sync"
)

// Detector runs YOLOv8 inference on a single JPEG frame.
//
// The production implementation is *Client, which delegates to the Python
// sidecar; tests use MockDetector. Detectors must be safe for concurrent use,
// because the HTTP API and the local panel may scan at the same time.
type Detector interface {
	Detect(ctx context.Context, jpeg []byte, confidence float64) ([]Detection, error)
	Name() string
}

// Recognizer couples a Detector with a board Calibration and a confidence
// threshold, turning a frame into a board recognition result.
type Recognizer struct {
	mu       sync.Mutex
	detector Detector
	cal      Calibration
	conf     float64
}

// NewRecognizer creates a recognizer. A non-positive confidence selects the
// default threshold of 0.25.
func NewRecognizer(detector Detector, cal Calibration, conf float64) *Recognizer {
	if conf <= 0 {
		conf = 0.25
	}
	return &Recognizer{detector: detector, cal: cal, conf: conf}
}

// Detector returns the underlying detector.
func (r *Recognizer) Detector() Detector { return r.detector }

// Name reports the detector label.
func (r *Recognizer) Name() string {
	if r.detector == nil {
		return "none"
	}
	return r.detector.Name()
}

// Calibration returns the current board calibration.
func (r *Recognizer) Calibration() Calibration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cal
}

// SetCalibration replaces the board calibration.
func (r *Recognizer) SetCalibration(cal Calibration) {
	r.mu.Lock()
	r.cal = cal
	r.mu.Unlock()
}

// Confidence returns the detection threshold.
func (r *Recognizer) Confidence() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conf
}

// SetConfidence replaces the detection threshold.
func (r *Recognizer) SetConfidence(v float64) {
	if v <= 0 {
		v = 0.25
	}
	r.mu.Lock()
	r.conf = v
	r.mu.Unlock()
}

// Detect runs inference on a frame.
func (r *Recognizer) Detect(ctx context.Context, jpeg []byte) ([]Detection, error) {
	if r.detector == nil {
		return nil, errNoDetector
	}
	return r.detector.Detect(ctx, jpeg, r.Confidence())
}

// Scan runs inference and maps the result onto the board.
func (r *Recognizer) Scan(ctx context.Context, jpeg []byte, sideToMove string) (Result, error) {
	dets, err := r.Detect(ctx, jpeg)
	if err != nil {
		return Result{}, err
	}
	return r.Calibration().RecognizeBoard(dets, sideToMove)
}
