package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yw0nam/yui-memory/internal/dream"
	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/vault"
)

const (
	aliceKey = "mcp-key-alice"
	bobKey   = "mcp-key-bob"
)

type mcpTestEnv struct {
	url   string
	svc   *service.Service
	vault *vault.Store
	index *index.Store
	root  string
}

func newMCPTestEnv(t *testing.T) *mcpTestEnv {
	t.Helper()
	root := t.TempDir()
	v, err := vault.NewStore(root)
	if err != nil {
		t.Fatalf("vault.NewStore: %v", err)
	}
	idx, err := index.Open(filepath.Join(t.TempDir(), "index.db"), index.Options{})
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := idx.Close(); err != nil {
			t.Errorf("index.Close: %v", err)
		}
	})
	svc := service.New(v, idx, dream.NewRunner(v))
	auth := policy.NewAuthenticator([]model.APIKeyBinding{
		{
			Key:       aliceKey,
			Character: "alice",
			CrossRead: []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"shared"}}},
		},
		{Key: bobKey, Character: "bob"},
	})
	handler := NewHandler(svc, "1.2.3")
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, err := auth.AuthenticateToken(r.Header.Get("X-API-Key"))
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, r.WithContext(policy.WithPrincipal(r.Context(), principal)))
	})
	ts := httptest.NewServer(protected)
	t.Cleanup(ts.Close)
	return &mcpTestEnv{url: ts.URL, svc: svc, vault: v, index: idx, root: root}
}

type apiKeyRoundTripper struct {
	base http.RoundTripper
	key  string
}

func (rt apiKeyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-API-Key", rt.key)
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func connectSession(t *testing.T, endpoint, key string) *mcp.ClientSession {
	t.Helper()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             endpoint + "/mcp",
		HTTPClient:           &http.Client{Transport: apiKeyRoundTripper{base: http.DefaultTransport, key: key}},
		DisableStandaloneSSE: true,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "yui-memory-test", Version: "1.0.0"}, nil)
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("mcp Connect: %v", err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("session.Close: %v", err)
		}
	})
	return session
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	return res
}

func toolErrorText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	var parts []string
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func decodeToolJSON[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool returned error: %s", toolErrorText(t, res))
	}
	if len(res.Content) == 0 {
		t.Fatal("tool returned no content")
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("tool content type = %T, want *mcp.TextContent", res.Content[0])
	}
	var out T
	if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
		t.Fatalf("decode tool JSON %q: %v", text.Text, err)
	}
	return out
}

func TestListToolsExactSevenToolsAndSchemas(t *testing.T) {
	env := newMCPTestEnv(t)
	session := connectSession(t, env.url, aliceKey)
	result, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	wantNames := []string{
		"memory_forget", "memory_grep", "memory_list",
		"memory_read", "memory_recall", "memory_update", "memory_write",
	}
	if strings.Join(names, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("tools = %v, want %v", names, wantNames)
	}

	wantFields := map[string][]string{
		"memory_recall": {"categories", "confirm_ask_first", "explicit", "include_cross_read", "max_tokens", "query", "scope"},
		"memory_list":   {"category", "cursor", "glob", "include_invalid", "limit", "scope", "sort", "status"},
		"memory_grep":   {"case_sensitive", "category", "context_lines", "glob", "include_invalid", "max_matches", "query", "regex", "scope"},
		"memory_read":   {"character", "confirm", "end_line", "id", "path", "start_line"},
		"memory_write":  {"affect_resolved", "body", "category", "due_at", "occurred_at", "recall_policy", "resolution_note", "slug", "status", "supersedes", "tags", "title", "triggers"},
		"memory_update": {"affect_resolved", "body", "due_at", "id", "mode", "recall_policy", "resolution_note", "status", "tags", "title", "triggers"},
		"memory_forget": {"hard_delete", "id"},
	}
	for _, tool := range result.Tools {
		schema, ok := tool.InputSchema.(map[string]any)
		if !ok {
			t.Errorf("%s InputSchema type = %T, want map", tool.Name, tool.InputSchema)
			continue
		}
		props, ok := schema["properties"].(map[string]any)
		if !ok {
			t.Errorf("%s properties type = %T, want map", tool.Name, schema["properties"])
			continue
		}
		gotFields := make([]string, 0, len(props))
		for name := range props {
			gotFields = append(gotFields, name)
		}
		sort.Strings(gotFields)
		want := wantFields[tool.Name]
		if strings.Join(gotFields, ",") != strings.Join(want, ",") {
			t.Errorf("%s fields = %v, want %v", tool.Name, gotFields, want)
		}
	}
}

func TestFiveToolFlowAndSOULGuard(t *testing.T) {
	env := newMCPTestEnv(t)
	if err := os.MkdirAll(filepath.Join(env.root, "alice", "core"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	soulPath := filepath.Join(env.root, "alice", "core", "SOUL.md")
	soulOriginal := []byte("---\nid: soul-mcp-id\ntitle: Soul\n---\nkeep me\n")
	if err := os.WriteFile(soulPath, soulOriginal, 0o644); err != nil {
		t.Fatalf("WriteFile(SOUL): %v", err)
	}
	session := connectSession(t, env.url, aliceKey)

	written := decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_write", map[string]any{
		"category":      "semantic",
		"slug":          "tea",
		"title":         "Tea",
		"body":          "mcp body canaryalpha",
		"tags":          []string{"drink"},
		"triggers":      []string{"teatime"},
		"recall_policy": "normal",
	}))
	if written.Character != "alice" || written.RelPath != "semantic/tea.md" || written.ID == "" {
		t.Fatalf("memory_write note = %+v, want alice semantic/tea.md with ID", written)
	}
	if written.Title != "Tea" || written.Body != "mcp body canaryalpha" {
		t.Errorf("memory_write title/body = %q/%q, want Tea/mcp body canaryalpha", written.Title, written.Body)
	}
	if strings.Join(written.Tags, ",") != "drink" || strings.Join(written.Triggers, ",") != "teatime" {
		t.Errorf("memory_write tags=%v triggers=%v, want drink/teatime", written.Tags, written.Triggers)
	}

	recalled := decodeToolJSON[model.RecallResponse](t, callTool(t, session, "memory_recall", map[string]any{
		"query": "canaryalpha",
	}))
	if len(recalled.Items) != 1 || recalled.Items[0].ID != written.ID || recalled.Items[0].SourceCharacter != "alice" {
		t.Errorf("memory_recall items = %+v, want written note", recalled.Items)
	}
	if recalled.Items[0].Body != "mcp body canaryalpha" {
		t.Errorf("memory_recall body = %q, want mcp body canaryalpha", recalled.Items[0].Body)
	}

	updated := decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_update", map[string]any{
		"id":            written.ID,
		"mode":          "append",
		"body":          "more flavor canarybeta",
		"title":         "Tea Updated",
		"tags":          []string{"drink", "warm"},
		"recall_policy": "ask_first",
	}))
	if updated.Title != "Tea Updated" || updated.Body != "mcp body canaryalpha\nmore flavor canarybeta" {
		t.Errorf("memory_update = %+v, want appended body and updated title", updated)
	}
	if strings.Join(updated.Tags, ",") != "drink,warm" {
		t.Errorf("memory_update tags = %v, want drink,warm", updated.Tags)
	}
	if updated.RecallPolicy != model.RecallPolicyAskFirst {
		t.Errorf("memory_update recall_policy = %q, want ask_first", updated.RecallPolicy)
	}

	redacted := decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_read", map[string]any{
		"id": written.ID,
	}))
	if redacted.Body != "" || redacted.Title != "Tea Updated" {
		t.Errorf("memory_read unconfirmed = %+v, want redacted body with title", redacted)
	}
	full := decodeToolJSON[model.NoteView](t, callTool(t, session, "memory_read", map[string]any{
		"id":      written.ID,
		"confirm": true,
	}))
	if full.Body != "mcp body canaryalpha\nmore flavor canarybeta" {
		t.Errorf("memory_read confirmed body = %q, want full body", full.Body)
	}

	softDeleted := decodeToolJSON[vault.DeleteResult](t, callTool(t, session, "memory_forget", map[string]any{
		"id": written.ID,
	}))
	if softDeleted.ID != written.ID || softDeleted.HardDeleted || softDeleted.InvalidAt == nil {
		t.Errorf("memory_forget soft = %+v, want id hard_deleted=false invalid_at", softDeleted)
	}
	afterSoft := decodeToolJSON[model.RecallResponse](t, callTool(t, session, "memory_recall", map[string]any{
		"query": "canarybeta",
	}))
	if len(afterSoft.Items) != 0 {
		t.Errorf("memory_recall after soft forget items = %+v, want none", afterSoft.Items)
	}

	hardDeleted := decodeToolJSON[vault.DeleteResult](t, callTool(t, session, "memory_forget", map[string]any{
		"id":          written.ID,
		"hard_delete": true,
	}))
	if hardDeleted.ID != written.ID || !hardDeleted.HardDeleted {
		t.Errorf("memory_forget hard = %+v, want hard_deleted=true", hardDeleted)
	}
	missing := callTool(t, session, "memory_read", map[string]any{"id": written.ID})
	if !missing.IsError || !strings.Contains(toolErrorText(t, missing), "not found") {
		t.Errorf("memory_read after hard delete IsError=%v text=%q, want not found error", missing.IsError, toolErrorText(t, missing))
	}

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{
			name: "memory_write",
			args: map[string]any{"category": "core", "slug": "SOUL", "title": "Soul", "body": "hacked"},
		},
		{
			name: "memory_update",
			args: map[string]any{"id": "soul-mcp-id", "body": "hacked"},
		},
		{
			name: "memory_forget",
			args: map[string]any{"id": "soul-mcp-id", "hard_delete": true},
		},
	} {
		res := callTool(t, session, tc.name, tc.args)
		if !res.IsError || !strings.Contains(toolErrorText(t, res), "soul is read-only") {
			t.Errorf("%s on SOUL IsError=%v text=%q, want soul read-only error", tc.name, res.IsError, toolErrorText(t, res))
		}
	}
	after, err := os.ReadFile(soulPath)
	if err != nil {
		t.Fatalf("ReadFile(SOUL): %v", err)
	}
	if string(after) != string(soulOriginal) {
		t.Errorf("SOUL file changed to %q, want original", string(after))
	}
}

func TestMCPCrossReadAndReadPolicy(t *testing.T) {
	env := newMCPTestEnv(t)
	alice := connectSession(t, env.url, aliceKey)
	bob := connectSession(t, env.url, bobKey)

	shared := decodeToolJSON[model.NoteView](t, callTool(t, bob, "memory_write", map[string]any{
		"category": "semantic",
		"slug":     "shared-cross",
		"title":    "Shared Cross",
		"body":     "shared token crossalpha",
		"tags":     []string{"shared"},
	}))
	private := decodeToolJSON[model.NoteView](t, callTool(t, bob, "memory_write", map[string]any{
		"category": "semantic",
		"slug":     "private-cross",
		"title":    "Private Cross",
		"body":     "private token crossbeta",
		"tags":     []string{"private"},
	}))
	scoped := decodeToolJSON[model.NoteView](t, callTool(t, bob, "memory_write", map[string]any{
		"category":      "semantic",
		"slug":          "scoped-cross",
		"title":         "Scoped Cross",
		"body":          "scoped token crossgamma",
		"tags":          []string{"shared"},
		"recall_policy": "scoped_implicit",
	}))

	recalled := decodeToolJSON[model.RecallResponse](t, callTool(t, alice, "memory_recall", map[string]any{
		"query":              "crossalpha",
		"scope":              "private",
		"include_cross_read": true,
	}))
	if len(recalled.Items) != 1 || recalled.Items[0].ID != shared.ID || recalled.Items[0].SourceCharacter != "bob" {
		t.Errorf("cross memory_recall = %+v, want shared bob item", recalled.Items)
	}

	for _, tc := range []struct {
		name  string
		query string
		id    string
	}{
		{name: "private tag", query: "crossbeta", id: private.ID},
		{name: "scoped policy", query: "crossgamma", id: scoped.ID},
	} {
		res := decodeToolJSON[model.RecallResponse](t, callTool(t, alice, "memory_recall", map[string]any{
			"query":              tc.query,
			"scope":              "private",
			"include_cross_read": true,
		}))
		for _, item := range res.Items {
			if item.ID == tc.id {
				t.Errorf("%s: cross-read item %+v leaked", tc.name, item)
			}
		}
	}

	read := decodeToolJSON[model.NoteView](t, callTool(t, alice, "memory_read", map[string]any{
		"id":        shared.ID,
		"character": "bob",
	}))
	if read.Character != "bob" || read.Body != "shared token crossalpha" {
		t.Errorf("cross memory_read = %+v, want bob shared body", read)
	}
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{name: "disallowed tag", args: map[string]any{"id": private.ID, "character": "bob"}},
		{name: "scoped policy", args: map[string]any{"id": scoped.ID, "character": "bob", "confirm": true}},
		{name: "no cross rule", args: map[string]any{"id": shared.ID, "character": "charlie"}},
	} {
		res := callTool(t, alice, "memory_read", tc.args)
		if !res.IsError || !strings.Contains(toolErrorText(t, res), "forbidden") {
			t.Errorf("%s memory_read IsError=%v text=%q, want forbidden error", tc.name, res.IsError, toolErrorText(t, res))
		}
	}
}

func TestToolErrMasksInternalErrors(t *testing.T) {
	if err := toolErr(nil); err != nil {
		t.Errorf("toolErr(nil) = %v, want nil", err)
	}
	sentinels := []error{
		model.ErrSoulReadOnly,
		model.ErrCrossWriteForbidden,
		model.ErrForbidden,
		model.ErrNotFound,
		model.ErrConflict,
		model.ErrInvalidCategory,
		model.ErrInvalidFrontmatter,
		model.ErrInvalidInput,
		model.ErrPathEscape,
		model.ErrUnauthorized,
	}
	for _, sentinel := range sentinels {
		if got := toolErr(sentinel); !errors.Is(got, sentinel) {
			t.Errorf("toolErr(%v) = %v, want sentinel", sentinel, got)
		}
		wrapped := fmt.Errorf("open /secret/vault/note.md: %w", sentinel)
		if got := toolErr(wrapped); !errors.Is(got, sentinel) {
			t.Errorf("toolErr(wrapped %v) = %v, want sentinel", sentinel, got)
		}
	}
	raw := errors.New("open /secret/path/index.db: sqlite busy")
	got := toolErr(raw)
	if got == nil || got.Error() != "internal error" {
		t.Fatalf("toolErr(raw) = %v, want internal error", got)
	}
	if strings.Contains(got.Error(), "secret") || strings.Contains(got.Error(), "sqlite") {
		t.Errorf("toolErr(raw) leaked detail: %q", got.Error())
	}
}

func TestMCPToolMasksInternalServiceError(t *testing.T) {
	env := newMCPTestEnv(t)
	session := connectSession(t, env.url, aliceKey)
	if err := env.index.Close(); err != nil {
		t.Fatalf("index.Close: %v", err)
	}
	res := callTool(t, session, "memory_recall", map[string]any{"query": "anything"})
	if !res.IsError {
		t.Fatalf("memory_recall after index close IsError=false, want tool error")
	}
	text := strings.TrimSpace(toolErrorText(t, res))
	if text != "internal error" {
		t.Errorf("tool error text = %q, want internal error", text)
	}
}

func TestInitializeReportsServerVersion(t *testing.T) {
	env := newMCPTestEnv(t)
	session := connectSession(t, env.url, aliceKey)
	got := session.InitializeResult().ServerInfo
	if got.Name != "yui-memory" || got.Version != "1.2.3" {
		t.Errorf("serverInfo = %s %s, want yui-memory 1.2.3", got.Name, got.Version)
	}
}
