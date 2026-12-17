package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yw0nam/yui-memory/internal/dream"
	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/vault"
)

const (
	testAPIKey    = "sk-test-secret-key-alice"
	bobAPIKey = "sk-test-secret-key-bob"
)

type testEnv struct {
	url    string
	svc    *service.Service
	vault  *vault.Store
	index  *index.Store
	root   string
	logBuf *bytes.Buffer
}

func newTestEnv(t *testing.T, mcpHandler http.Handler) *testEnv {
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
	svc := service.New(v, idx, dream.NewRunner(v))
	bindings := []model.APIKeyBinding{
		{
			Key:       testAPIKey,
			Character: "alice",
			CrossRead: []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"shared"}}},
		},
		{Key: bobAPIKey, Character: "bob"},
	}
	auth := policy.NewAuthenticator(bindings)
	logBuf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ts := httptest.NewServer(NewServer(svc, auth, mcpHandler, logger))
	t.Cleanup(func() {
		ts.Close()
		if err := idx.Close(); err != nil {
			t.Errorf("index.Close: %v", err)
		}
	})
	return &testEnv{url: ts.URL, svc: svc, vault: v, index: idx, root: root, logBuf: logBuf}
}

func doRaw(t *testing.T, method, url, apiKey, body string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("NewRequest(%s %s): %v", method, url, err)
	}
	if apiKey != "" {
		req.Header.Set("X-API-Key", apiKey)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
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

func decodeBody[T any](t *testing.T, data []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("json.Unmarshal(%s): %v", string(data), err)
	}
	return out
}

type testErrorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func TestProbesAuthAndMCPMount(t *testing.T) {
	env := newTestEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := policy.PrincipalFromContext(r.Context())
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "missing principal")
			return
		}
		_, _ = io.WriteString(w, p.Character)
	}))

	for _, path := range []string{"/livez", "/readyz"} {
		status, body := doRaw(t, http.MethodGet, env.url+path, "", "")
		if status != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", path, status)
		}
		if strings.TrimSpace(string(body)) != `{"status":"ok"}` {
			t.Errorf("GET %s body = %q, want {\"status\":\"ok\"}", path, string(body))
		}
	}
	if status, _ := doRaw(t, http.MethodGet, env.url+"/livez", "wrong-key", ""); status != http.StatusOK {
		t.Errorf("GET /livez with bad key status = %d, want 200", status)
	}

	for _, key := range []string{"", "wrong-key"} {
		status, body := doRaw(t, http.MethodPost, env.url+"/v1/recall", key, `{"query":"x"}`)
		if status != http.StatusUnauthorized {
			t.Errorf("POST /v1/recall key=%q status = %d, want 401", key, status)
		}
		envl := decodeBody[testErrorEnvelope](t, body)
		if envl.Error.Code != "unauthorized" {
			t.Errorf("401 code = %q, want unauthorized", envl.Error.Code)
		}
	}
	req, err := http.NewRequest(http.MethodPost, env.url+"/v1/recall", strings.NewReader(`{"query":"x"}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testAPIKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Bearer recall: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("Bearer recall status = %d, want 200", resp.StatusCode)
	}

	status, body := doRaw(t, http.MethodPost, env.url+"/mcp", "", `{}`)
	if status != http.StatusUnauthorized {
		t.Errorf("POST /mcp without key status = %d, want 401", status)
	}
	if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "unauthorized" {
		t.Errorf("/mcp 401 code = %q, want unauthorized", envl.Error.Code)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/mcp", testAPIKey, `{}`)
	if status != http.StatusOK || string(body) != "alice" {
		t.Errorf("POST /mcp with key status=%d body=%q, want 200 alice", status, string(body))
	}
	debugProbes := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(env.logBuf.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry["level"] != "DEBUG" {
			continue
		}
		if path, ok := entry["path"].(string); ok && (path == "/livez" || path == "/readyz") {
			debugProbes[path] = true
		}
	}
	if !debugProbes["/livez"] || !debugProbes["/readyz"] {
		t.Errorf("probes were not logged at DEBUG:\n%s", env.logBuf.String())
	}
}

func TestNotesWireContractAndStatusErrors(t *testing.T) {
	env := newTestEnv(t, nil)

	status, body := doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey,
		`{"category":"semantic","slug":"favorite-tea","title":"Favorite Tea","body":"likes oolong tea","tags":["preference"],"triggers":["teatime"]}`)
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/notes status = %d body=%s, want 201", status, body)
	}
	note := decodeBody[model.NoteView](t, body)
	if note.Character != "alice" || note.RelPath != "semantic/favorite-tea.md" || note.Category != model.CategorySemantic {
		t.Errorf("created note = %+v, want alice semantic/favorite-tea.md semantic", note)
	}
	if note.ID == "" || note.Title != "Favorite Tea" || note.Body != "likes oolong tea" {
		t.Errorf("created note fields = %+v, want ID, title Favorite Tea, body", note)
	}
	if strings.Join(note.Tags, ",") != "preference" || strings.Join(note.Triggers, ",") != "teatime" {
		t.Errorf("tags=%v triggers=%v, want preference/teatime", note.Tags, note.Triggers)
	}
	if note.RecallPolicy != model.RecallPolicyNormal {
		t.Errorf("default recall_policy = %q, want normal", note.RecallPolicy)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/"+note.ID, testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET note status = %d, want 200", status)
	}
	got := decodeBody[model.NoteView](t, body)
	if got.ID != note.ID || got.Body != "likes oolong tea" {
		t.Errorf("GET note = %+v, want original note", got)
	}

	status, body = doRaw(t, http.MethodPatch, env.url+"/v1/notes/"+note.ID, testAPIKey,
		`{"mode":"append","body":"brewed at 80C","title":"Favorite Tea Updated","tags":["preference","tea"],"recall_policy":"ask_first"}`)
	if status != http.StatusOK {
		t.Fatalf("PATCH note status = %d body=%s, want 200", status, body)
	}
	patched := decodeBody[model.NoteView](t, body)
	if patched.Title != "Favorite Tea Updated" || patched.Body != "likes oolong tea\nbrewed at 80C" {
		t.Errorf("patched note = %+v, want updated title/body", patched)
	}
	if strings.Join(patched.Tags, ",") != "preference,tea" {
		t.Errorf("patched tags = %v, want preference,tea", patched.Tags)
	}
	if patched.RecallPolicy != model.RecallPolicyAskFirst {
		t.Errorf("patched recall_policy = %q, want ask_first", patched.RecallPolicy)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/"+note.ID, testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET ask_first unconfirmed status = %d, want 200", status)
	}
	redacted := decodeBody[model.NoteView](t, body)
	if redacted.Body != "" || redacted.Title != "Favorite Tea Updated" {
		t.Errorf("unconfirmed ask_first note = %+v, want empty body with title", redacted)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/"+note.ID+"?confirm=true", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET ask_first confirmed status = %d, want 200", status)
	}
	confirmed := decodeBody[model.NoteView](t, body)
	if confirmed.Body != "likes oolong tea\nbrewed at 80C" {
		t.Errorf("confirmed body = %q, want full body", confirmed.Body)
	}

	status, body = doRaw(t, http.MethodPatch, env.url+"/v1/notes/"+note.ID, testAPIKey, `{"mode":"bogus","body":"x"}`)
	if status != http.StatusBadRequest {
		t.Errorf("PATCH invalid mode status = %d, want 400", status)
	}
	if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "invalid_input" {
		t.Errorf("invalid mode code = %q, want invalid_input", envl.Error.Code)
	}

	status, body = doRaw(t, http.MethodDelete, env.url+"/v1/notes/"+note.ID, testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("DELETE soft status = %d body=%s, want 200", status, body)
	}
	deleted := decodeBody[vault.DeleteResult](t, body)
	if deleted.ID != note.ID || deleted.RelPath != "semantic/favorite-tea.md" || deleted.HardDeleted || deleted.InvalidAt == nil {
		t.Errorf("soft delete = %+v, want id/path hard_deleted=false invalid_at set", deleted)
	}
	status, body = doRaw(t, http.MethodDelete, env.url+"/v1/notes/"+note.ID+"?hard_delete=true", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("DELETE hard status = %d body=%s, want 200", status, body)
	}
	hardDeleted := decodeBody[vault.DeleteResult](t, body)
	if hardDeleted.ID != note.ID || !hardDeleted.HardDeleted || hardDeleted.InvalidAt != nil {
		t.Errorf("hard delete = %+v, want id hard_deleted=true no invalid_at", hardDeleted)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/"+note.ID+"?confirm=true", testAPIKey, "")
	if status != http.StatusNotFound {
		t.Errorf("GET hard deleted status = %d, want 404", status)
	}
	if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "not_found" {
		t.Errorf("hard deleted GET code = %q, want not_found", envl.Error.Code)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/missing-id", testAPIKey, "")
	if status != http.StatusNotFound || decodeBody[testErrorEnvelope](t, body).Error.Code != "not_found" {
		t.Errorf("GET missing status=%d body=%s, want 404 not_found", status, body)
	}
	status, body = doRaw(t, http.MethodPatch, env.url+"/v1/notes/missing-id", testAPIKey, `{"body":"x"}`)
	if status != http.StatusNotFound || decodeBody[testErrorEnvelope](t, body).Error.Code != "not_found" {
		t.Errorf("PATCH missing status=%d body=%s, want 404 not_found", status, body)
	}
	status, body = doRaw(t, http.MethodDelete, env.url+"/v1/notes/missing-id", testAPIKey, "")
	if status != http.StatusNotFound || decodeBody[testErrorEnvelope](t, body).Error.Code != "not_found" {
		t.Errorf("DELETE missing status=%d body=%s, want 404 not_found", status, body)
	}

	createPayload := `{"category":"semantic","slug":"dup-note","title":"Dup","body":"first"}`
	status, _ = doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey, createPayload)
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/notes(dup first) status = %d, want 201", status)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey, createPayload)
	if status != http.StatusConflict {
		t.Errorf("duplicate POST status = %d, want 409", status)
	}
	if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "conflict" {
		t.Errorf("duplicate POST code = %q, want conflict", envl.Error.Code)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey, `{"category":"bogus","title":"X","body":"Y"}`)
	if status != http.StatusBadRequest || decodeBody[testErrorEnvelope](t, body).Error.Code != "invalid_category" {
		t.Errorf("invalid category status=%d body=%s, want 400 invalid_category", status, body)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey, `{bad`)
	if status != http.StatusBadRequest || decodeBody[testErrorEnvelope](t, body).Error.Code != "invalid_input" {
		t.Errorf("invalid JSON status=%d body=%s, want 400 invalid_input", status, body)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey,
		`{"category":"core","rel_path":"core/SOUL.md","title":"Soul","body":"hacked"}`)
	if status != http.StatusForbidden {
		t.Errorf("POST SOUL status = %d, want 403", status)
	}
	if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "soul_read_only" {
		t.Errorf("POST SOUL code = %q, want soul_read_only", envl.Error.Code)
	}
	if err := os.MkdirAll(filepath.Join(env.root, "alice", "core"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	soulPath := filepath.Join(env.root, "alice", "core", "SOUL.md")
	soulOriginal := []byte("---\nid: soul-api-id\ntitle: Soul\n---\nkeep me\n")
	if err := os.WriteFile(soulPath, soulOriginal, 0o644); err != nil {
		t.Fatalf("WriteFile(SOUL): %v", err)
	}
	status, body = doRaw(t, http.MethodPatch, env.url+"/v1/notes/soul-api-id", testAPIKey, `{"body":"hacked"}`)
	if status != http.StatusForbidden || decodeBody[testErrorEnvelope](t, body).Error.Code != "soul_read_only" {
		t.Errorf("PATCH SOUL status=%d body=%s, want 403 soul_read_only", status, body)
	}
	status, body = doRaw(t, http.MethodDelete, env.url+"/v1/notes/soul-api-id", testAPIKey, "")
	if status != http.StatusForbidden || decodeBody[testErrorEnvelope](t, body).Error.Code != "soul_read_only" {
		t.Errorf("DELETE SOUL status=%d body=%s, want 403 soul_read_only", status, body)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/soul-api-id?character=charlie", testAPIKey, "")
	if status != http.StatusForbidden || decodeBody[testErrorEnvelope](t, body).Error.Code != "forbidden" {
		t.Errorf("cross-read without rule status=%d body=%s, want 403 forbidden", status, body)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey,
		`{"category":"semantic","slug":"attacker-note","title":"Attacker","body":"hacked","supersedes":["soul-api-id"]}`)
	if status != http.StatusForbidden || decodeBody[testErrorEnvelope](t, body).Error.Code != "soul_read_only" {
		t.Errorf("POST supersedes SOUL status=%d body=%s, want 403 soul_read_only", status, body)
	}
	afterSoul, err := os.ReadFile(soulPath)
	if err != nil {
		t.Fatalf("ReadFile(SOUL): %v", err)
	}
	if string(afterSoul) != string(soulOriginal) {
		t.Errorf("SOUL file changed to %q, want original", string(afterSoul))
	}
	if _, err := os.Stat(filepath.Join(env.root, "alice", "semantic", "attacker-note.md")); !os.IsNotExist(err) {
		t.Errorf("attacker note file exists after rejected create: err=%v", err)
	}
}

func TestUnknownFieldsAndNotFoundEnvelope(t *testing.T) {
	env := newTestEnv(t, nil)
	status, body := doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey,
		`{"category":"semantic","title":"X","body":"Y","typo_field":true}`)
	if status != http.StatusBadRequest || decodeBody[testErrorEnvelope](t, body).Error.Code != "invalid_input" {
		t.Errorf("unknown field status=%d body=%s, want 400 invalid_input", status, body)
	}
	for _, tc := range []struct {
		method string
		url    string
		key    string
	}{
		{method: http.MethodGet, url: env.url + "/v1/does-not-exist", key: testAPIKey},
		{method: http.MethodGet, url: env.url + "/not-a-route"},
	} {
		status, body = doRaw(t, tc.method, tc.url, tc.key, "")
		if status != http.StatusNotFound {
			t.Errorf("%s %s status = %d body=%s, want 404 JSON envelope", tc.method, tc.url, status, body)
		}
		if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "not_found" || envl.Error.Message != "not found" {
			t.Errorf("%s %s envelope = %+v, want not_found/not found", tc.method, tc.url, envl)
		}
	}
}

func TestServerErrorLogsCodeWithoutRawError(t *testing.T) {
	env := newTestEnv(t, nil)
	if err := env.index.Close(); err != nil {
		t.Fatalf("index.Close: %v", err)
	}
	const secretQuery = "SECRET_5XX_QUERY_2f9a"
	status, body := doRaw(t, http.MethodPost, env.url+"/v1/recall", testAPIKey, `{"query":"`+secretQuery+`"}`)
	if status != http.StatusInternalServerError {
		t.Fatalf("recall with closed index status = %d body=%s, want 500", status, body)
	}
	if !strings.Contains(string(body), `"code":"internal_error"`) || strings.Contains(string(body), "store closed") {
		t.Errorf("500 response body = %s, want masked internal_error envelope", body)
	}
	logs := env.logBuf.String()
	for _, secret := range []string{testAPIKey, secretQuery, "store closed", "index:"} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs leaked %q:\n%s", secret, logs)
		}
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Errorf("log line is not JSON (%q): %v", line, err)
			continue
		}
		if entry["level"] == "ERROR" && entry["method"] == "POST" && entry["path"] == "/v1/recall" {
			found = true
			if entry["status"] != float64(http.StatusInternalServerError) {
				t.Errorf("5xx log status = %v, want 500", entry["status"])
			}
			if entry["error_code"] != "internal_error" {
				t.Errorf("5xx log error_code = %v, want internal_error", entry["error_code"])
			}
			if entry["character"] != "alice" {
				t.Errorf("5xx log character = %v, want alice", entry["character"])
			}
		}
	}
	if !found {
		t.Errorf("no ERROR log entry for 5xx response:\n%s", logs)
	}
}

func TestRecallCrossReadWatermarksDreamAndRebuild(t *testing.T) {
	env := newTestEnv(t, nil)

	// Own note so the rebuild and dream counts are deterministic.
	status, body := doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey,
		`{"category":"semantic","slug":"own-note","title":"Own Note","body":"own note alpha"}`)
	if status != http.StatusCreated {
		t.Fatalf("POST own note status = %d body=%s, want 201", status, body)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", bobAPIKey,
		`{"category":"semantic","slug":"shared-cross","title":"Shared Cross","body":"crosstoken shared alpha","tags":["shared"]}`)
	if status != http.StatusCreated {
		t.Fatalf("POST bob shared status = %d body=%s, want 201", status, body)
	}
	shared := decodeBody[model.NoteView](t, body)
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", bobAPIKey,
		`{"category":"semantic","slug":"scoped-cross","title":"Scoped Cross","body":"scopedtoken hidden beta","tags":["shared"],"recall_policy":"scoped_implicit"}`)
	if status != http.StatusCreated {
		t.Fatalf("POST bob scoped status = %d body=%s, want 201", status, body)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/notes", bobAPIKey,
		`{"category":"semantic","slug":"ask-cross","title":"Ask Cross","body":"asktoken hidden gamma","tags":["shared"],"recall_policy":"ask_first"}`)
	if status != http.StatusCreated {
		t.Fatalf("POST bob ask status = %d body=%s, want 201", status, body)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/recall", testAPIKey,
		`{"query":"crosstoken","scope":"private"}`)
	if status != http.StatusOK {
		t.Fatalf("POST recall no cross status = %d body=%s, want 200", status, body)
	}
	recall := decodeBody[model.RecallResponse](t, body)
	if len(recall.Items) != 0 {
		t.Errorf("recall without include_cross_read items = %+v, want none", recall.Items)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/recall", testAPIKey,
		`{"query":"crosstoken","scope":"private","include_cross_read":true}`)
	if status != http.StatusOK {
		t.Fatalf("POST recall cross status = %d body=%s, want 200", status, body)
	}
	recall = decodeBody[model.RecallResponse](t, body)
	if len(recall.Items) != 1 || recall.Items[0].ID != shared.ID || recall.Items[0].SourceCharacter != "bob" {
		t.Errorf("cross recall items = %+v, want shared bob item", recall.Items)
	}
	for _, q := range []string{"scopedtoken", "asktoken"} {
		status, body = doRaw(t, http.MethodPost, env.url+"/v1/recall", testAPIKey,
			`{"query":"`+q+`","scope":"private","include_cross_read":true}`)
		if status != http.StatusOK {
			t.Fatalf("POST recall %s status = %d, want 200", q, status)
		}
		if items := decodeBody[model.RecallResponse](t, body).Items; len(items) != 0 {
			t.Errorf("recall %s items = %+v, want stripped", q, items)
		}
	}

	status, body = doRaw(t, http.MethodPut, env.url+"/v1/watermarks/hermes", testAPIKey,
		`{"cursor":"turn-42","last_turn_id":"turn-id-42"}`)
	if status != http.StatusOK {
		t.Fatalf("PUT watermark status = %d body=%s, want 200", status, body)
	}
	wm := decodeBody[model.Watermark](t, body)
	if wm.Source != "hermes" || wm.Cursor != "turn-42" || wm.LastTurnID != "turn-id-42" || wm.UpdatedAt.IsZero() {
		t.Errorf("PUT watermark = %+v, want hermes/turn-42/turn-id-42", wm)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/watermarks/hermes", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET watermark status = %d body=%s, want 200", status, body)
	}
	gotWM := decodeBody[model.Watermark](t, body)
	if gotWM.Cursor != "turn-42" || gotWM.LastTurnID != "turn-id-42" {
		t.Errorf("GET watermark = %+v, want turn-42/turn-id-42", gotWM)
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/watermarks/missing", testAPIKey, "")
	if status != http.StatusNotFound || decodeBody[testErrorEnvelope](t, body).Error.Code != "not_found" {
		t.Errorf("GET missing watermark status=%d body=%s, want 404 not_found", status, body)
	}
	status, body = doRaw(t, http.MethodPut, env.url+"/v1/watermarks/hermes", testAPIKey, `{}`)
	if status != http.StatusBadRequest || decodeBody[testErrorEnvelope](t, body).Error.Code != "invalid_input" {
		t.Errorf("PUT empty watermark status=%d body=%s, want 400 invalid_input", status, body)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/index/rebuild", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("POST rebuild status = %d body=%s, want 200", status, body)
	}
	rebuild := decodeBody[struct {
		Character    string `json:"character"`
		RebuiltNotes int    `json:"rebuilt_notes"`
	}](t, body)
	if rebuild.Character != "alice" || rebuild.RebuiltNotes != 1 {
		t.Errorf("rebuild response = %+v, want alice 1", rebuild)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/dream", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("POST dream status = %d body=%s, want 200", status, body)
	}
	report := decodeBody[model.DreamReport](t, body)
	if report.Character != "alice" || report.ScannedNotes != 1 || report.Watermark.Source != "dream" {
		t.Errorf("dream report = %+v, want alice scanned=1 watermark dream", report)
	}
	if !strings.HasPrefix(report.DreamRelPath, "dreams/") || !strings.HasSuffix(report.DreamRelPath, ".md") {
		t.Errorf("DreamRelPath = %q, want dreams/*.md", report.DreamRelPath)
	}
	if _, err := env.vault.ReadNote("alice", report.DreamRelPath); err != nil {
		t.Errorf("dream note missing from vault: %v", err)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/dream", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("second POST dream status = %d body=%s, want 200", status, body)
	}
	second := decodeBody[model.DreamReport](t, body)
	if second.DreamRelPath != report.DreamRelPath || second.ScannedNotes != 1 {
		t.Errorf("second dream report = %+v, want same path with scanned=1", second)
	}

}

func TestRequestLoggingNeverLeaksSecrets(t *testing.T) {
	env := newTestEnv(t, nil)
	const (
		secretTitle  = "SECRET_TITLE_8f3a"
		secretBody   = "SECRET_BODY_9b2c"
		secretPatch  = "SECRET_PATCHED_7d1e"
		secretRecall = "SECRET_QUERY_4c5d"
	)

	status, body := doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey,
		`{"category":"semantic","slug":"log-note","title":"`+secretTitle+`","body":"`+secretBody+`"}`)
	if status != http.StatusCreated {
		t.Fatalf("POST note status = %d body=%s, want 201", status, body)
	}
	note := decodeBody[model.NoteView](t, body)
	if status, _ := doRaw(t, http.MethodGet, env.url+"/v1/notes/"+note.ID+"?confirm=true", testAPIKey, ""); status != http.StatusOK {
		t.Fatalf("GET note status = %d, want 200", status)
	}
	if status, _ := doRaw(t, http.MethodPatch, env.url+"/v1/notes/"+note.ID, testAPIKey,
		`{"mode":"append","body":"`+secretPatch+`"}`); status != http.StatusOK {
		t.Fatalf("PATCH note status = %d, want 200", status)
	}
	if status, _ := doRaw(t, http.MethodPost, env.url+"/v1/recall", testAPIKey,
		`{"query":"`+secretRecall+`"}`); status != http.StatusOK {
		t.Fatalf("POST recall status = %d, want 200", status)
	}
	if status, _ := doRaw(t, http.MethodDelete, env.url+"/v1/notes/"+note.ID+"?hard_delete=true", testAPIKey, ""); status != http.StatusOK {
		t.Fatalf("DELETE note status = %d, want 200", status)
	}

	logs := env.logBuf.String()
	for _, secret := range []string{testAPIKey, secretTitle, secretBody, secretPatch, secretRecall} {
		if strings.Contains(logs, secret) {
			t.Errorf("logs leaked %q:\n%s", secret, logs)
		}
	}
	lines := strings.Split(strings.TrimSpace(logs), "\n")
	if len(lines) < 5 {
		t.Fatalf("log lines = %d, want >= 5:\n%s", len(lines), logs)
	}
	foundCreate := false
	for _, line := range lines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Errorf("log line is not JSON (%q): %v", line, err)
			continue
		}
		if entry["method"] == "POST" && entry["path"] == "/v1/notes" && entry["status"] == float64(http.StatusCreated) {
			foundCreate = true
			if entry["character"] != "alice" {
				t.Errorf("create log character = %v, want alice", entry["character"])
			}
			if _, ok := entry["latency_ms"].(float64); !ok {
				t.Errorf("create log latency_ms = %v, want number", entry["latency_ms"])
			}
		}
	}
	if !foundCreate {
		t.Errorf("no create request log entry found in:\n%s", logs)
	}
}

func TestBodySizeLimit(t *testing.T) {
	env := newTestEnv(t, nil)
	big := strings.Repeat("a", (2<<20)+1024)
	payload := `{"category":"semantic","title":"Big","body":"` + big + `"}`
	status, body := doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey, payload)
	if status != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized POST status = %d body=%s, want 413", status, body)
	}
	if envl := decodeBody[testErrorEnvelope](t, body); envl.Error.Code != "payload_too_large" {
		t.Errorf("oversized code = %q, want payload_too_large", envl.Error.Code)
	}
}
