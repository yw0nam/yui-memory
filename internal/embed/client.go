package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

var ErrNotConfigured = errors.New("embed: not configured")

const (
	defaultTimeout   = 5 * time.Second
	maxResponseBytes = 16 << 20
)

type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Dim     int
	Timeout time.Duration
}

type Client struct {
	baseURL    string
	apiKey     string
	model      string
	dim        int
	httpClient *http.Client
}

func NewClient(cfg Config) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		apiKey:     cfg.APIKey,
		model:      cfg.Model,
		dim:        cfg.Dim,
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (c *Client) Model() string {
	if c == nil {
		return ""
	}
	return c.model
}

func (c *Client) Dim() int {
	if c == nil {
		return 0
	}
	return c.dim
}

func (c *Client) Embed(ctx context.Context, text string) ([]float32, error) {
	if c == nil || c.baseURL == "" {
		return nil, ErrNotConfigured
	}
	if ctx == nil {
		ctx = context.Background()
	}
	payload, err := json.Marshal(map[string]any{
		"model": c.model,
		"input": text,
	})
	if err != nil {
		return nil, fmt.Errorf("embed: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("/v1/embeddings"), bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("embed: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embed: request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("embed: upstream status %d", resp.StatusCode)
	}
	var parsed struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("embed: decode response: %w", err)
	}
	if len(parsed.Data) == 0 || len(parsed.Data[0].Embedding) == 0 {
		return nil, errors.New("embed: response missing embedding")
	}
	embedding := parsed.Data[0].Embedding
	if c.dim > 0 && len(embedding) != c.dim {
		return nil, fmt.Errorf("embed: dimension mismatch: got %d, want %d", len(embedding), c.dim)
	}
	vec := make([]float32, len(embedding))
	var sumSquares float64
	for i, value := range embedding {
		vec[i] = float32(value)
		sumSquares += value * value
	}
	if sumSquares == 0 {
		return nil, errors.New("embed: zero vector returned")
	}
	norm := math.Sqrt(sumSquares)
	for i := range vec {
		vec[i] = float32(float64(vec[i]) / norm)
	}
	return vec, nil
}

func (c *Client) endpoint(path string) string {
	if strings.HasSuffix(c.baseURL, "/v1") && strings.HasPrefix(path, "/v1/") {
		return c.baseURL + strings.TrimPrefix(path, "/v1")
	}
	return c.baseURL + path
}
