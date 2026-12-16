package vision

import (
	"context"
	"errors"
)

// errNoDetector is returned when the recognizer has no detector attached.
var errNoDetector = errors.New("vision: detector is not available")

// FrameSource supplies JPEG frames; *camera.Camera implements it.
type FrameSource interface {
	Grab() ([]byte, error)
}

// Service ties a frame source (the USB camera) to a Recognizer. It is the single
// object the HTTP API and the local panel share.
type Service struct {
	cam FrameSource
	rec *Recognizer
}

// NewService creates a vision service. cam and rec may be nil; the individual
// operations then report a clear error instead of panicking.
func NewService(cam FrameSource, rec *Recognizer) *Service {
	return &Service{cam: cam, rec: rec}
}

// Camera returns the frame source (may be nil).
func (s *Service) Camera() FrameSource { return s.cam }

// Recognizer returns the recognizer (may be nil).
func (s *Service) Recognizer() *Recognizer { return s.rec }

// Grab captures a frame from the camera.
func (s *Service) Grab() ([]byte, error) {
	if s.cam == nil {
		return nil, errors.New("vision: no camera configured")
	}
	return s.cam.Grab()
}

// Detect captures a frame and runs piece detection on it.
func (s *Service) Detect(ctx context.Context) ([]Detection, error) {
	if s.rec == nil {
		return nil, errNoDetector
	}
	frame, err := s.Grab()
	if err != nil {
		return nil, err
	}
	return s.rec.Detect(ctx, frame)
}

// Scan captures a frame and recognises the whole board.
func (s *Service) Scan(ctx context.Context, sideToMove string) (Result, error) {
	if s.rec == nil {
		return Result{}, errNoDetector
	}
	frame, err := s.Grab()
	if err != nil {
		return Result{}, err
	}
	return s.rec.Scan(ctx, frame, sideToMove)
}

// ScanBoard captures a frame and returns the recognised FEN, using White to
// move. It satisfies the local panel's Vision interface.
func (s *Service) ScanBoard() (string, error) {
	res, err := s.Scan(context.Background(), "w")
	if err != nil {
		return "", err
	}
	return res.FEN, nil
}
