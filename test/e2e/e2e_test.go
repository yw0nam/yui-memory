//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yw0nam/yui-memory/internal/dream"
	"github.com/yw0nam/yui-memory/internal/httpapi"
	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/mcpapi"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/vault"
	"github.com/yw0nam/yui-memory/internal/watcher"
)

const (
	e2eAliceKey = "e2e-key-alice-secret"
	e2eBobKey   = "e2e-key-bob-secret"
	restCanary  = "E2E_REST_CANARY_7c4f9a2b1d8e6f03"
	mcpCanary   = "E2E_MCP_CANARY_1a2b3c4d5e6f7081"
)

type e2eStack struct {
	url     string
	root    string
	dataDir string
	svc     *service.Service
	vault   *vault.Store
	index   *index.Store
}

func newE2EStack(t *testing.T) *e2eStack {
	t.Helper()
	root := t.TempDir()
	dataDir := t.TempDir()
	v, err := vault.NewStore(root)
	if err != nil {
		t.Fatalf("vault.NewStore: %v", err)
	}
	for _, character := range []string{"alice", "bob"} {
		if err := v.EnsureCharacter(character); err != nil {
			t.Fatalf("EnsureCharacter(%s): %v", character, err)
		}
	}
	idx, err := index.Open(filepath.Join(dataDir, "index.db"), index.Options{})
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := idx.Close(); err != nil {
			t.Errorf("index.Close: %v", err)
		}
	})
	svc := service.New(v, idx, dream.NewRunner(v))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	for _, character := range []string{"alice", "bob"} {
		if _, err := svc.RebuildCharacter(ctx, character); err != nil {
			t.Fatalf("RebuildCharacter(%s): %v", character, err)
		}
	}
	auth := policy.NewAuthenticator([]model.APIKeyBinding{
		{
			Key:       e2eAliceKey,
			Character: "alice",
			CrossRead: []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"shared"}}},
		},
		{Key: e2eBobKey, Character: "bob"},
	})
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	handler := httpapi.NewServer(svc, auth, mcpapi.NewHandler(svc, "test"), logger)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	w, err := watcher.New(root, watcher.Options{Debounce: 25 * time.Millisecond})
	if err != nil {
		t.Fatalf("watcher.New: %v", err)
	}
	runDone := make(chan struct{})
	consumeDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_ = w.Run(ctx)
	}()
	go func() {
		defer close(consumeDone)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-w.Events():
				if !ok {
					return
				}
				_ = svc.SyncEventPaths(ctx, ev.Paths)
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		if err := w.Close(); err != nil {
			t.Errorf("watcher.Close: %v", err)
		}
		<-runDone
		<-consumeDone
	})
	return &e2eStack{url: ts.URL, root: root, dataDir: dataDir, svc: svc, vault: v, index: idx}
}

func e2eCall(t *testing.T, method, url, apiKey string, payload any) (int, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, url, body)
	if err != nil {
		t.Fatalf("NewRequest(%s %s): %v", method, url, err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if apiKey != "" {
		req.Header.Set("X-API-Key", apiKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp.StatusCode, data
}

func e2eDecode[T any](t *testing.T, data []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("json.Unmarshal(%s): %v", string(data), err)
	}
	return out
}

type e2eKeyTransport struct {
	key string
}

func (rt e2eKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-API-Key", rt.key)
	return http.DefaultTransport.RoundTrip(clone)
}

func e2eConnect(t *testing.T, baseURL, apiKey string) *mcp.ClientSession {
	t.Helper()
	transport := &mcp.StreamableClientTransport{
		Endpoint:             baseURL + "/mcp",
		HTTPClient:           &http.Client{Transport: e2eKeyTransport{key: apiKey}},
		DisableStandaloneSSE: true,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "yui-memory-e2e", Version: "1.0.0"}, nil)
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

func e2eTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	return res
}

func e2eToolText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatal("tool returned no content")
	}
	var parts []string
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, text.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func e2eDecodeTool[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool returned error: %s", e2eToolText(t, res))
	}
	text := e2eToolText(t, res)
	var out T
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode tool JSON %q: %v", text, err)
	}
	return out
}

func findBytes(t *testing.T, roots []string, needle string) []string {
	t.Helper()
	needleBytes := []byte(needle)
	var hits []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, entry os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if bytes.Contains(data, needleBytes) {
				hits = append(hits, p)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("WalkDir(%s): %v", root, err)
		}
	}
	return hits
}

func TestFullStackRESTMCPAndHardDeleteCanary(t *testing.T) {
	stack := newE2EStack(t)

	for _, path := range []string{"/livez", "/readyz"} {
		status, body := e2eCall(t, http.MethodGet, stack.url+path, "", nil)
		if status != http.StatusOK || strings.TrimSpace(string(body)) != `{"status":"ok"}` {
			t.Errorf("GET %s = %d %q, want 200 {\"status\":\"ok\"}", path, status, string(body))
		}
	}
	status, body := e2eCall(t, http.MethodPost, stack.url+"/v1/recall", "", map[string]any{"query": "x"})
	if status != http.StatusUnauthorized || !strings.Contains(string(body), `"unauthorized"`) {
		t.Errorf("unauth recall = %d %s, want 401 unauthorized", status, body)
	}

	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/notes", e2eAliceKey, map[string]any{
		"category": "semantic",
		"slug":     "old-fact",
		"title":    "Old Fact",
		"body":     "oldfactstale9 body",
	})
	if status != http.StatusCreated {
		t.Fatalf("POST old note status = %d body=%s, want 201", status, body)
	}
	oldNote := e2eDecode[model.NoteView](t, body)

	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/notes", e2eAliceKey, map[string]any{
		"category":   "semantic",
		"slug":       "new-fact",
		"title":      "New Fact",
		"body":       "newfactcurrent9 body",
		"supersedes": []string{oldNote.Frontmatter.ID},
	})
	if status != http.StatusCreated {
		t.Fatalf("POST new note status = %d body=%s, want 201", status, body)
	}
	newNote := e2eDecode[model.NoteView](t, body)

	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/recall", e2eAliceKey, map[string]any{
		"query": "oldfactstale9",
		"scope": "private",
	})
	if status != http.StatusOK {
		t.Fatalf("recall old status = %d body=%s, want 200", status, body)
	}
	if items := e2eDecode[model.RecallResponse](t, body).Items; len(items) != 0 {
		t.Errorf("superseded old fact recalled: %+v", items)
	}
	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/recall", e2eAliceKey, map[string]any{
		"query": "newfactcurrent9",
		"scope": "private",
	})
	if status != http.StatusOK {
		t.Fatalf("recall new status = %d body=%s, want 200", status, body)
	}
	items := e2eDecode[model.RecallResponse](t, body).Items
	if len(items) != 1 || items[0].ID != newNote.Frontmatter.ID || items[0].SourceCharacter != "alice" {
		t.Errorf("recall new items = %+v, want new fact", items)
	}
	status, body = e2eCall(t, http.MethodGet, stack.url+"/v1/notes/"+oldNote.Frontmatter.ID+"?confirm=true", e2eAliceKey, nil)
	if status != http.StatusOK {
		t.Fatalf("GET superseded old note status = %d body=%s, want 200", status, body)
	}
	if old := e2eDecode[model.NoteView](t, body); old.Frontmatter.InvalidAt == nil {
		t.Error("superseded old note has nil invalid_at")
	}
	status, body = e2eCall(t, http.MethodGet, stack.url+"/v1/notes/"+newNote.Frontmatter.ID, e2eAliceKey, nil)
	if status != http.StatusOK || e2eDecode[model.NoteView](t, body).Body != "newfactcurrent9 body" {
		t.Errorf("GET new note status=%d body=%s, want 200 with body", status, body)
	}

	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/notes", e2eAliceKey, map[string]any{
		"category": "semantic",
		"slug":     "temp-note",
		"title":    "Temp Note",
		"body":     "temp start",
	})
	if status != http.StatusCreated {
		t.Fatalf("POST temp note status = %d body=%s, want 201", status, body)
	}
	tempNote := e2eDecode[model.NoteView](t, body)
	status, body = e2eCall(t, http.MethodPatch, stack.url+"/v1/notes/"+tempNote.Frontmatter.ID, e2eAliceKey, map[string]any{
		"mode": "append",
		"body": "appended temp",
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH temp note status = %d body=%s, want 200", status, body)
	}
	if patched := e2eDecode[model.NoteView](t, body); patched.Body != "temp start\nappended temp" {
		t.Errorf("patched temp body = %q, want temp start\\nappended temp", patched.Body)
	}
	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/index/rebuild", e2eAliceKey, nil)
	if status != http.StatusOK {
		t.Fatalf("POST rebuild status = %d body=%s, want 200", status, body)
	}
	rebuild := e2eDecode[struct {
		Character    string `json:"character"`
		RebuiltNotes int    `json:"rebuilt_notes"`
	}](t, body)
	if rebuild.Character != "alice" || rebuild.RebuiltNotes != 3 {
		t.Errorf("rebuild = %+v, want alice 3", rebuild)
	}
	status, body = e2eCall(t, http.MethodDelete, stack.url+"/v1/notes/"+tempNote.Frontmatter.ID+"?hard_delete=true", e2eAliceKey, nil)
	if status != http.StatusOK || !e2eDecode[vault.DeleteResult](t, body).HardDeleted {
		t.Errorf("hard delete temp status=%d body=%s, want 200 hard_deleted=true", status, body)
	}

	status, body = e2eCall(t, http.MethodPut, stack.url+"/v1/watermarks/hermes", e2eAliceKey, map[string]any{
		"cursor":       "cursor-1",
		"last_turn_id": "turn-1",
	})
	if status != http.StatusOK {
		t.Fatalf("PUT watermark status = %d body=%s, want 200", status, body)
	}
	wm := e2eDecode[model.Watermark](t, body)
	if wm.Source != "hermes" || wm.Cursor != "cursor-1" || wm.LastTurnID != "turn-1" {
		t.Errorf("PUT watermark = %+v, want hermes/cursor-1/turn-1", wm)
	}
	status, body = e2eCall(t, http.MethodGet, stack.url+"/v1/watermarks/hermes", e2eAliceKey, nil)
	if status != http.StatusOK || e2eDecode[model.Watermark](t, body).Cursor != "cursor-1" {
		t.Errorf("GET watermark status=%d body=%s, want 200 cursor-1", status, body)
	}

	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/dream", e2eAliceKey, nil)
	if status != http.StatusOK {
		t.Fatalf("POST dream status = %d body=%s, want 200", status, body)
	}
	report := e2eDecode[model.DreamReport](t, body)
	if report.Character != "alice" || report.ScannedNotes != 2 || report.StaleCount != 1 || report.DuplicateGroups != 0 {
		t.Errorf("dream report = %+v, want alice scanned=2 stale=1 dup=0", report)
	}
	if report.Watermark.Source != "dream" || !strings.HasPrefix(report.DreamRelPath, "dreams/") || !strings.HasSuffix(report.DreamRelPath, ".md") {
		t.Errorf("dream report watermark/path = %+v / %q, want dream and dreams/*.md", report.Watermark, report.DreamRelPath)
	}
	dreamPath := filepath.Join(stack.root, "alice", filepath.FromSlash(report.DreamRelPath))
	if data, err := os.ReadFile(dreamPath); err != nil || !strings.Contains(string(data), "Dream") {
		t.Errorf("dream file %s read err=%v, want Dream summary", dreamPath, err)
	}
	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/dream", e2eAliceKey, nil)
	if status != http.StatusOK || e2eDecode[model.DreamReport](t, body).DreamRelPath != report.DreamRelPath {
		t.Errorf("second dream status=%d body=%s, want 200 same path", status, body)
	}

	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/notes", e2eAliceKey, map[string]any{
		"category": "semantic",
		"slug":     "rest-canary",
		"title":    "Rest Canary",
		"body":     restCanary + " body",
	})
	if status != http.StatusCreated {
		t.Fatalf("POST rest canary status = %d body=%s, want 201", status, body)
	}
	restNote := e2eDecode[model.NoteView](t, body)
	if hits := findBytes(t, []string{stack.root}, restCanary); len(hits) == 0 {
		t.Fatal("rest canary not found in vault before delete")
	}
	if hits := findBytes(t, []string{stack.dataDir}, restCanary); len(hits) == 0 {
		t.Fatal("rest canary not found in index before delete")
	}
	status, body = e2eCall(t, http.MethodDelete, stack.url+"/v1/notes/"+restNote.Frontmatter.ID+"?hard_delete=true", e2eAliceKey, nil)
	if status != http.StatusOK || !e2eDecode[vault.DeleteResult](t, body).HardDeleted {
		t.Fatalf("hard delete rest canary status=%d body=%s, want 200 hard_deleted=true", status, body)
	}
	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/recall", e2eAliceKey, map[string]any{
		"query": restCanary,
		"scope": "private",
	})
	if status != http.StatusOK || len(e2eDecode[model.RecallResponse](t, body).Items) != 0 {
		t.Errorf("recall rest canary status=%d body=%s, want 200 no items", status, body)
	}

	status, body = e2eCall(t, http.MethodPost, stack.url+"/v1/notes", e2eAliceKey, map[string]any{
		"category": "core",
		"rel_path": "core/SOUL.md",
		"title":    "Soul",
		"body":     "hacked",
	})
	if status != http.StatusForbidden || !strings.Contains(string(body), `"soul_read_only"`) {
		t.Errorf("POST SOUL = %d %s, want 403 soul_read_only", status, body)
	}

	session := e2eConnect(t, stack.url, e2eAliceKey)
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	wantNames := []string{"memory_forget", "memory_grep", "memory_list", "memory_read", "memory_recall", "memory_update", "memory_write"}
	if strings.Join(names, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("MCP tools = %v, want %v", names, wantNames)
	}

	written := e2eDecodeTool[model.NoteView](t, e2eTool(t, session, "memory_write", map[string]any{
		"category": "semantic",
		"slug":     "mcp-canary",
		"title":    "MCP Canary",
		"body":     mcpCanary + " body",
	}))
	if written.RelPath != "semantic/mcp-canary.md" || written.Body != mcpCanary+" body" {
		t.Fatalf("memory_write = %+v, want semantic/mcp-canary.md with canary body", written)
	}
	if hits := findBytes(t, []string{stack.root}, mcpCanary); len(hits) == 0 {
		t.Fatal("mcp canary not found in vault before delete")
	}
	if hits := findBytes(t, []string{stack.dataDir}, mcpCanary); len(hits) == 0 {
		t.Fatal("mcp canary not found in index before delete")
	}
	recalled := e2eDecodeTool[model.RecallResponse](t, e2eTool(t, session, "memory_recall", map[string]any{
		"query": mcpCanary,
		"scope": "private",
	}))
	if len(recalled.Items) != 1 || recalled.Items[0].ID != written.Frontmatter.ID || recalled.Items[0].Body != mcpCanary+" body" {
		t.Errorf("memory_recall = %+v, want written canary item", recalled.Items)
	}
	updated := e2eDecodeTool[model.NoteView](t, e2eTool(t, session, "memory_update", map[string]any{
		"id":   written.Frontmatter.ID,
		"mode": "append",
		"body": "mcp updated",
	}))
	if updated.Body != mcpCanary+" body\nmcp updated" {
		t.Errorf("memory_update body = %q, want appended mcp updated", updated.Body)
	}
	read := e2eDecodeTool[model.NoteView](t, e2eTool(t, session, "memory_read", map[string]any{
		"id":      written.Frontmatter.ID,
		"confirm": true,
	}))
	listed := e2eDecodeTool[model.ListNotesResponse](t, e2eTool(t, session, "memory_list", map[string]any{
		"glob": "semantic/*.md",
	}))
	if listed.Total == 0 {
		t.Errorf("memory_list returned 0 items, want >= 1")
	}
	grepped := e2eDecodeTool[model.GrepResponse](t, e2eTool(t, session, "memory_grep", map[string]any{
		"query": "mcp updated",
	}))
	if len(grepped.Matches) != 1 || grepped.Matches[0].RelPath != written.RelPath || grepped.Matches[0].Line != 2 {
		t.Errorf("memory_grep = %+v, want match on line 2 of %s", grepped.Matches, written.RelPath)
	}
	readByPath := e2eDecodeTool[model.NoteView](t, e2eTool(t, session, "memory_read", map[string]any{
		"path":       written.RelPath,
		"start_line": 2,
		"end_line":   2,
	}))
	if readByPath.Body != "mcp updated" || readByPath.TotalLines != 2 {
		t.Errorf("memory_read(path, line 2) = %+v, want 'mcp updated'", readByPath)
	}
	if read.Body != mcpCanary+" body\nmcp updated" {
		t.Errorf("memory_read body = %q, want updated body", read.Body)
	}
	forgotten := e2eDecodeTool[vault.DeleteResult](t, e2eTool(t, session, "memory_forget", map[string]any{
		"id":          written.Frontmatter.ID,
		"hard_delete": true,
	}))
	if !forgotten.HardDeleted || forgotten.ID != written.Frontmatter.ID {
		t.Errorf("memory_forget = %+v, want hard_deleted=true", forgotten)
	}
	afterForget := e2eDecodeTool[model.RecallResponse](t, e2eTool(t, session, "memory_recall", map[string]any{
		"query": mcpCanary,
		"scope": "private",
	}))
	if len(afterForget.Items) != 0 {
		t.Errorf("memory_recall after hard delete = %+v, want none", afterForget.Items)
	}
	soulResult := e2eTool(t, session, "memory_write", map[string]any{
		"category": "core",
		"slug":     "SOUL",
		"title":    "Soul",
		"body":     "hacked",
	})
	if !soulResult.IsError || !strings.Contains(e2eToolText(t, soulResult), "soul is read-only") {
		t.Errorf("MCP SOUL write IsError=%v text=%q, want soul read-only", soulResult.IsError, e2eToolText(t, soulResult))
	}

	for _, canary := range []string{restCanary, mcpCanary} {
		if hits := findBytes(t, []string{stack.root, stack.dataDir}, canary); len(hits) != 0 {
			t.Errorf("canary %q survived hard delete in %v", canary, hits)
		}
	}
}

func TestWatcherPicksUpExternalVaultEdit(t *testing.T) {
	stack := newE2EStack(t)
	const token = "externalwatcher9x"
	dir := filepath.Join(stack.root, "alice", "semantic")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	externalPath := filepath.Join(dir, "external.md")
	if err := os.WriteFile(externalPath, []byte("# External Edit\n\n"+token+" body\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	found := false
	var lastStatus int
	var lastBody []byte
	for time.Now().Before(deadline) {
		status, body := e2eCall(t, http.MethodPost, stack.url+"/v1/recall", e2eAliceKey, map[string]any{
			"query": token,
			"scope": "private",
		})
		lastStatus, lastBody = status, body
		if status == http.StatusOK {
			items := e2eDecode[model.RecallResponse](t, body).Items
			if len(items) == 1 && items[0].ID == "path:semantic/external.md" && strings.Contains(items[0].Body, token) {
				found = true
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !found {
		t.Fatalf("watcher did not sync external edit; last status=%d body=%s", lastStatus, lastBody)
	}

	if err := os.Remove(externalPath); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	removed := false
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status, body := e2eCall(t, http.MethodPost, stack.url+"/v1/recall", e2eAliceKey, map[string]any{
			"query": token,
			"scope": "private",
		})
		lastStatus, lastBody = status, body
		if status == http.StatusOK && len(e2eDecode[model.RecallResponse](t, body).Items) == 0 {
			removed = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !removed {
		t.Fatalf("watcher did not sync external delete; last status=%d body=%s", lastStatus, lastBody)
	}
}
