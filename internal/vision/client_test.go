package vision

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientAgainstFakeSidecar(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Info{Ready: true, Model: "yolov8n", Classes: []string{"wP", "bP"}, Trained: true})
	})
	mux.HandleFunc("/detect", func(w http.ResponseWriter, r *http.Request) {
		var req detectRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode detect: %v", err)
		}
		if req.Image == "" {
			t.Error("detect received an empty image")
		}
		_ = json.NewEncoder(w).Encode(detectResponse{
			Model:      "yolov8n",
			Detections: []Detection{{Class: "wP", Confidence: 0.9, Box: Box{X1: 1, Y1: 2, X2: 3, Y2: 4}}},
		})
	})
	mux.HandleFunc("/train", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TrainJob{ID: "1", Status: "running"})
	})
	mux.HandleFunc("/train/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(TrainJob{ID: r.URL.Query().Get("id"), Status: "done", Weights: "runs/x/best.pt"})
	})
	mux.HandleFunc("/dataset", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(DatasetStats{Path: "datasets/pieces", TrainCount: 5, ValCount: 1})
	})
	mux.HandleFunc("/dataset/sample", func(w http.ResponseWriter, r *http.Request) {
		var s Sample
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			t.Errorf("decode sample: %v", err)
		}
		if s.Image == "" {
			t.Error("sample received an empty image")
		}
		w.WriteHeader(http.StatusOK)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	c := NewClient(ClientConfig{URL: ts.URL, Timeout: 5 * time.Second})
	ctx := context.Background()

	info, err := c.Health(ctx)
	if err != nil || info.Model != "yolov8n" || !info.Trained {
		t.Fatalf("health = %+v, err = %v", info, err)
	}

	dets, err := c.Detect(ctx, []byte{0xFF, 0xD8, 0xFF, 0xD9}, 0)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if len(dets) != 1 || dets[0].Class != "wP" {
		t.Errorf("dets = %+v", dets)
	}
	if c.Name() != "yolov8n" {
		t.Errorf("name = %q, want yolov8n", c.Name())
	}

	job, err := c.Train(ctx, TrainRequest{Dataset: "d", Epochs: 1})
	if err != nil || job.Status != "running" {
		t.Fatalf("train = %+v, err = %v", job, err)
	}
	job, err = c.TrainStatus(ctx, "42")
	if err != nil || job.ID != "42" || job.Status != "done" {
		t.Fatalf("train status = %+v, err = %v", job, err)
	}

	st, err := c.Dataset(ctx)
	if err != nil || st.TrainCount != 5 {
		t.Fatalf("dataset = %+v, err = %v", st, err)
	}
	if err := c.AddSample(ctx, Sample{Image: "abc"}); err != nil {
		t.Fatalf("add sample: %v", err)
	}
}

func TestClientErrorStatus(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer ts.Close()

	c := NewClient(ClientConfig{URL: ts.URL})
	if _, err := c.Health(context.Background()); err == nil {
		t.Error("expected an error for a 500 response")
	}
}

func TestMockDetectorFiltersByConfidence(t *testing.T) {
	cal := axisAligned()
	m := NewMockDetector("", StartPositionDetections(cal))
	dets, err := m.Detect(context.Background(), nil, 0.995)
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if len(dets) != 0 {
		t.Errorf("expected all detections filtered out, got %d", len(dets))
	}
	if m.Name() == "" {
		t.Error("mock detector should have a default name")
	}
}
