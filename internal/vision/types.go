// Package vision recognises chess pieces on the physical board.
//
// Detection is delegated to a YOLOv8-nano model served by a small Python
// sidecar (see vision/service.py, which wraps ultralytics). The Go side owns
// everything else: capturing a frame from the USB camera, mapping detection
// boxes onto the 64 board squares through a four-corner calibration, turning the
// result into a FEN string, and orchestrating dataset collection and training.
//
// The package degrades gracefully like the Stockfish engine: when the sidecar is
// unavailable the endpoints report 503 while the rest of the server keeps
// working. A deterministic Detector implementation is provided for tests and
// dry-run mode.
package vision

import "math"

// Point is a position in image pixel coordinates.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Box is a detection bounding box in image pixel coordinates.
type Box struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

// Center returns the box centre.
func (b Box) Center() Point {
	return Point{X: (b.X1 + b.X2) / 2, Y: (b.Y1 + b.Y2) / 2}
}

// Width returns the box width in pixels.
func (b Box) Width() float64 { return math.Abs(b.X2 - b.X1) }

// Height returns the box height in pixels.
func (b Box) Height() float64 { return math.Abs(b.Y2 - b.Y1) }

// Detection is a single piece detected by the model.
//
// Class names follow the convention "wP", "bN", ... or their long form
// ("white_pawn", "black_knight", ...). Both are accepted when mapping a
// detection onto a board square.
type Detection struct {
	Class      string  `json:"class"`
	Confidence float64 `json:"confidence"`
	Box        Box     `json:"box"`
}

// Info describes the state of the vision sidecar.
type Info struct {
	Ready   bool     `json:"ready"`
	Model   string   `json:"model"`
	Weights string   `json:"weights"`
	Classes []string `json:"classes"`
	Device  string   `json:"device"`
	Trained bool     `json:"trained"`
}

// TrainRequest configures a training run.
type TrainRequest struct {
	// Dataset is the dataset directory (YOLO layout) to train on.
	Dataset string `json:"dataset"`
	// BaseModel is the starting checkpoint (default "yolov8n.pt").
	BaseModel string `json:"base_model"`
	// Epochs, ImageSize and Batch map onto ultralytics training arguments.
	Epochs    int `json:"epochs"`
	ImageSize int `json:"imgsz"`
	Batch     int `json:"batch"`
	// Name labels the run directory.
	Name string `json:"name"`
}

// TrainJob reports the progress of a training run.
type TrainJob struct {
	ID        string  `json:"id"`
	Status    string  `json:"status"` // queued | running | done | failed
	Progress  float64 `json:"progress"`
	Message   string  `json:"message"`
	Weights   string  `json:"weights"`
	Epochs    int     `json:"epochs"`
	StartedAt string  `json:"started_at,omitempty"`
}

// DatasetStats summarises a YOLO dataset directory.
type DatasetStats struct {
	Path       string         `json:"path"`
	Classes    []string       `json:"classes"`
	TrainCount int            `json:"train_count"`
	ValCount   int            `json:"val_count"`
	PerClass   map[string]int `json:"per_class"`
}

// Sample is one labelled training image (image + YOLO boxes).
//
// Image is the frame as base64 (JPEG or PNG); Boxes are the labelled pieces in
// image pixel coordinates; Split selects the destination folder ("train" or
// "val"); Name is an optional file stem.
type Sample struct {
	Image string      `json:"image"`
	Boxes []Detection `json:"boxes"`
	Split string      `json:"split"`
	Name  string      `json:"name"`
}
