package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ClientConfig configures the HTTP client that talks to the Python sidecar.
type ClientConfig struct {
	// URL is the sidecar base URL, e.g. "http://127.0.0.1:8756".
	URL string
	// Timeout bounds a single request.
	Timeout time.Duration
	// Conf is the default detection confidence when a request does not set one.
	Conf float64
}

// Client is the production Detector: it delegates YOLOv8 inference to the
// Python sidecar over JSON/HTTP.
type Client struct {
	cfg  ClientConfig
	http *http.Client

	mu    sync.Mutex
	model string
}

// NewClient creates a sidecar client.
func NewClient(cfg ClientConfig) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Conf <= 0 {
		cfg.Conf = 0.25
	}
	return &Client{
		cfg:  cfg,
		http: &http.Client{Timeout: cfg.Timeout},
	}
}

// URL returns the sidecar base URL.
func (c *Client) URL() string { return c.cfg.URL }

// Name reports the model label reported by the sidecar (or a default).
func (c *Client) Name() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.model != "" {
		return c.model
	}
	return "yolov8n"
}

func (c *Client) setModel(model string) {
	if model == "" {
		return
	}
	c.mu.Lock()
	c.model = model
	c.mu.Unlock()
}

// doJSON performs a JSON request against the sidecar.
func (c *Client) doJSON(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("vision: encode %s: %w", path, err)
		}
		reader = bytes.NewReader(buf)
	}

	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.cfg.URL, "/")+path, reader)
	if err != nil {
		return fmt.Errorf("vision: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("vision: sidecar %s: %w", path, err)
	}
	defer resp.Body.Close()

	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("vision: sidecar %s: %s", path, msg)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("vision: decode %s: %w", path, err)
		}
	}
	return nil
}

// Health returns the sidecar status.
func (c *Client) Health(ctx context.Context) (Info, error) {
	var info Info
	if err := c.doJSON(ctx, http.MethodGet, "/health", nil, &info); err != nil {
		return Info{}, err
	}
	c.setModel(info.Model)
	return info, nil
}

type detectRequest struct {
	Image      string  `json:"image"`
	Confidence float64 `json:"confidence"`
}

type detectResponse struct {
	Detections []Detection `json:"detections"`
	Model      string      `json:"model"`
}

// Detect runs inference on a JPEG frame.
func (c *Client) Detect(ctx context.Context, jpeg []byte, confidence float64) ([]Detection, error) {
	if len(jpeg) == 0 {
		return nil, errors.New("vision: empty frame")
	}
	if confidence <= 0 {
		confidence = c.cfg.Conf
	}
	req := detectRequest{
		Image:      base64.StdEncoding.EncodeToString(jpeg),
		Confidence: confidence,
	}
	var resp detectResponse
	if err := c.doJSON(ctx, http.MethodPost, "/detect", req, &resp); err != nil {
		return nil, err
	}
	c.setModel(resp.Model)
	return resp.Detections, nil
}

// Train starts a training run on the sidecar.
func (c *Client) Train(ctx context.Context, req TrainRequest) (TrainJob, error) {
	var job TrainJob
	if err := c.doJSON(ctx, http.MethodPost, "/train", req, &job); err != nil {
		return TrainJob{}, err
	}
	return job, nil
}

// TrainStatus reports the progress of a training run.
func (c *Client) TrainStatus(ctx context.Context, id string) (TrainJob, error) {
	path := "/train/status"
	if id != "" {
		path += "?id=" + url.QueryEscape(id)
	}
	var job TrainJob
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &job); err != nil {
		return TrainJob{}, err
	}
	return job, nil
}

// Dataset returns statistics about the training dataset.
func (c *Client) Dataset(ctx context.Context) (DatasetStats, error) {
	var st DatasetStats
	if err := c.doJSON(ctx, http.MethodGet, "/dataset", nil, &st); err != nil {
		return DatasetStats{}, err
	}
	return st, nil
}

// AddSample stores one labelled image in the dataset.
func (c *Client) AddSample(ctx context.Context, s Sample) error {
	return c.doJSON(ctx, http.MethodPost, "/dataset/sample", s, nil)
}
