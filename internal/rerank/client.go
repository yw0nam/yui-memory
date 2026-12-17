package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

var ErrNotConfigured = errors.New("rerank: not configured")

const (
	defaultTimeout    = 300 * time.Millisecond
	maxResponseBytes  = 16 << 20
	qwen3DocRuneLimit = 4000
	qwen3Prefix       = "<|im_start|>system\nJudge whether the Document meets the requirements based on the Query and the Instruct provided. Note that the answer can only be \"yes\" or \"no\".<|im_end|>\n<|im_start|>user\n"
	qwen3Suffix       = "<|im_end|>\n<|im_start|>assistant\n<think>\n\n</think>\n\n"
	qwen3Instruction  = "Given a web search query, retrieve relevant passages that answer the query"
)

type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
}

type Client struct {
	baseURL    string
	apiKey     string
	model      string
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
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (c *Client) Rerank(ctx context.Context, query string, docs []string) ([]model.RerankScore, error) {
	if c == nil || c.baseURL == "" {
		return nil, ErrNotConfigured
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if len(docs) == 0 {
		return []model.RerankScore{}, nil
	}
	payload, err := json.Marshal(c.buildPayload(query, docs))
	if err != nil {
		return nil, fmt.Errorf("rerank: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("/v1/rerank"), bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("rerank: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank: request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("rerank: upstream status %d", resp.StatusCode)
	}
	var parsed struct {
		Results []struct {
			Index          int      `json:"index"`
			RelevanceScore float64  `json:"relevance_score"`
			Score          *float64 `json:"score"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("rerank: decode response: %w", err)
	}
	scores := make([]model.RerankScore, 0, len(parsed.Results))
	for _, result := range parsed.Results {
		score := result.RelevanceScore
		if result.Score != nil {
			score = *result.Score
		}
		scores = append(scores, model.RerankScore{Index: result.Index, Score: score})
	}
	return scores, nil
}

func (c *Client) buildPayload(query string, docs []string) map[string]any {
	reqQuery := query
	reqDocs := docs
	if isQwen3RerankerModel(c.model) && !strings.Contains(query, "<|im_start|>") {
		cleanQuery := stripChatTokens(query)
		reqQuery = qwen3Prefix + "<Instruct>: " + qwen3Instruction + "\n<Query>: " + cleanQuery + "\n"
		reqDocs = make([]string, len(docs))
		for i, doc := range docs {
			// Rune cap is an approximate budget; CJK documents may use more tokens per rune.
			cleanDoc := truncateRunes(stripChatTokens(doc), qwen3DocRuneLimit)
			reqDocs[i] = "<Document>: " + cleanDoc + qwen3Suffix
		}
	}
	return map[string]any{
		"model":     c.model,
		"query":     reqQuery,
		"documents": reqDocs,
		"top_n":     len(docs),
	}
}

func isQwen3RerankerModel(model string) bool {
	lower := strings.ToLower(model)
	return strings.Contains(lower, "qwen3-reranker") || strings.Contains(lower, "qwen3_reranker")
}

func stripChatTokens(s string) string {
	r := strings.NewReplacer(
		"<|im_start|>", "",
		"<|im_end|>", "",
		"<think>", "",
		"</think>", "",
	)
	return r.Replace(s)
}

func truncateRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func (c *Client) endpoint(path string) string {
	if strings.HasSuffix(c.baseURL, "/v1") && strings.HasPrefix(path, "/v1/") {
		return c.baseURL + strings.TrimPrefix(path, "/v1")
	}
	return c.baseURL + path
}
