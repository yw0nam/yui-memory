package embed

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientEmbedSuccess(t *testing.T) {
	var gotPath, gotAuth, gotMethod string
	var gotBody struct {
		Model string `json:"model"`
		Input string `json:"input"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": []float64{3, 4}}},
		})
	}))
	defer srv.Close()

	client := NewClient(Config{
		BaseURL: srv.URL,
		APIKey:  "secret-embed-key",
		Model:   "text-embedding-test",
		Dim:     2,
	})
	if client.Model() != "text-embedding-test" {
		t.Fatalf("Model() = %q, want %q", client.Model(), "text-embedding-test")
	}
	if client.Dim() != 2 {
		t.Fatalf("Dim() = %d, want 2", client.Dim())
	}

	vec, err := client.Embed(context.Background(), "hello world")
	if err != nil {
		t.Fatalf("Embed() error = %v", err)
	}
	if gotMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", gotMethod)
	}
	if gotPath != "/v1/embeddings" {
		t.Errorf("path = %q, want /v1/embeddings", gotPath)
	}
	if gotAuth != "Bearer secret-embed-key" {
		t.Errorf("Authorization = %q, want Bearer secret-embed-key", gotAuth)
	}
	if gotBody.Model != "text-embedding-test" || gotBody.Input != "hello world" {
		t.Errorf("request body = %+v, want model text-embedding-test input hello world", gotBody)
	}
	if len(vec) != 2 {
		t.Fatalf("len(vec) = %d, want 2", len(vec))
	}
	if math.Abs(float64(vec[0])-0.6) > 1e-5 || math.Abs(float64(vec[1])-0.8) > 1e-5 {
		t.Fatalf("normalized vector = %v, want [0.6 0.8]", vec)
	}
}

func TestClientEmbedNilSafeAndNotConfigured(t *testing.T) {
	var nilClient *Client
	if nilClient.Model() != "" {
		t.Fatalf("nil Model() = %q, want empty", nilClient.Model())
	}
	if nilClient.Dim() != 0 {
		t.Fatalf("nil Dim() = %d, want 0", nilClient.Dim())
	}
	if _, err := nilClient.Embed(context.Background(), "text"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("nil Embed() error = %v, want ErrNotConfigured", err)
	}

	empty := NewClient(Config{})
	if _, err := empty.Embed(context.Background(), "text"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("unconfigured Embed() error = %v, want ErrNotConfigured", err)
	}
}

func TestClientEmbedErrorsNeverLeakAPIKey(t *testing.T) {
	const key = "super-secret-embed-key"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream rejected "+key, http.StatusInternalServerError)
	}))
	defer srv.Close()

	client := NewClient(Config{BaseURL: srv.URL, APIKey: key, Model: "m", Dim: 2})
	_, err := client.Embed(context.Background(), "text")
	if err == nil {
		t.Fatal("Embed() error = nil, want upstream failure")
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("error %q leaks API key", err)
	}
}

func TestClientEmbedRejectsWrongDimension(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": []float64{1, 2, 3}}},
		})
	}))
	defer srv.Close()

	client := NewClient(Config{BaseURL: srv.URL, Model: "m", Dim: 2})
	_, err := client.Embed(context.Background(), "text")
	if err == nil {
		t.Fatal("Embed() error = nil, want dimension mismatch error")
	}
	if !strings.Contains(err.Error(), "dimension") {
		t.Fatalf("Embed() error = %q, want dimension mismatch", err)
	}
}

func TestClientEmbedBoundedTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(2 * time.Second):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{{"embedding": []float64{1, 0}}},
			})
		}
	}))
	defer srv.Close()

	client := NewClient(Config{
		BaseURL: srv.URL,
		Model:   "m",
		Dim:     2,
		Timeout: 60 * time.Millisecond,
	})
	start := time.Now()
	_, err := client.Embed(context.Background(), "text")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("Embed() error = nil, want timeout error")
	}
	if elapsed > time.Second {
		t.Fatalf("Embed() took %v, want bounded by configured timeout", elapsed)
	}
}
