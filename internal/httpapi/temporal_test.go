package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/yw0nam/yui-memory/internal/dream"
	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/service"
	"github.com/yw0nam/yui-memory/internal/vault"
)

func newTestEnvWithLocation(t *testing.T, loc *time.Location) *testEnv {
	t.Helper()
	root := t.TempDir()
	v, err := vault.NewStoreWithLocation(root, loc)
	if err != nil {
		t.Fatalf("vault.NewStoreWithLocation: %v", err)
	}
	idx, err := index.Open(filepath.Join(t.TempDir(), "index.db"), index.Options{})
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	svc := service.New(v, idx, dream.NewRunner(v))
	bindings := []model.APIKeyBinding{
		{Key: testAPIKey, Character: "alice"},
		{Key: bobAPIKey, Character: "bob"},
	}
	auth := policy.NewAuthenticator(bindings)
	logBuf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ts := httptest.NewServer(NewServer(svc, auth, nil, logger))
	t.Cleanup(func() {
		ts.Close()
		if err := idx.Close(); err != nil {
			t.Errorf("index.Close: %v", err)
		}
	})
	return &testEnv{url: ts.URL, svc: svc, vault: v, index: idx, root: root, logBuf: logBuf}
}

func createNoteHTTP(t *testing.T, env *testEnv, payload map[string]any) model.NoteView {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal note: %v", err)
	}
	status, body := doRaw(t, http.MethodPost, env.url+"/v1/notes", testAPIKey, string(raw))
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/notes status = %d, body = %s", status, string(body))
	}
	return decodeBody[model.NoteView](t, body)
}

func recallHTTP(t *testing.T, env *testEnv, payload map[string]any) model.RecallResponse {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal recall: %v", err)
	}
	status, body := doRaw(t, http.MethodPost, env.url+"/v1/recall", testAPIKey, string(raw))
	if status != http.StatusOK {
		t.Fatalf("POST /v1/recall status = %d, body = %s", status, string(body))
	}
	return decodeBody[model.RecallResponse](t, body)
}

func TestRecallProspectiveOverdueGraceAndBudget(t *testing.T) {
	env := newTestEnv(t, nil)
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// Bulk stale reminders created earlier (lower IDs) must not crowd out hybrid results.
	longBody := strings.Repeat("stale reminder filler text ", 10)
	for i := 0; i < 6; i++ {
		createNoteHTTP(t, env, map[string]any{
			"category": "prospective",
			"title":    fmt.Sprintf("Ancient Overdue %d", i),
			"body":     longBody,
			"due_at":   now.Add(-time.Duration(20+i) * 24 * time.Hour).Format(time.RFC3339),
			"status":   "open",
		})
	}
	boundaryIn := createNoteHTTP(t, env, map[string]any{
		"category": "prospective",
		"title":    "Exact Grace Boundary",
		"body":     "Due exactly seven days ago.",
		"due_at":   now.Add(-7 * 24 * time.Hour).Format(time.RFC3339),
		"status":   "open",
	})
	upcoming := createNoteHTTP(t, env, map[string]any{
		"category": "prospective",
		"title":    "Upcoming Standup",
		"body":     "Team standup in six hours.",
		"due_at":   now.Add(6 * time.Hour).Format(time.RFC3339),
		"status":   "open",
	})
	pastGrace := createNoteHTTP(t, env, map[string]any{
		"category": "prospective",
		"title":    "Expired Reminder",
		"body":     "Due seven days and one second ago.",
		"due_at":   now.Add(-7*24*time.Hour - time.Second).Format(time.RFC3339),
		"status":   "open",
	})
	pastTriggered := createNoteHTTP(t, env, map[string]any{
		"category": "prospective",
		"title":    "Dentist Followup",
		"body":     "Book dental checkup.",
		"due_at":   now.Add(-21 * 24 * time.Hour).Format(time.RFC3339),
		"status":   "open",
		"triggers": []string{"dentist"},
	})
	completedOld := createNoteHTTP(t, env, map[string]any{
		"category": "prospective",
		"title":    "Completed Task",
		"body":     "Already finished.",
		"due_at":   now.Add(-2 * time.Hour).Format(time.RFC3339),
		"status":   "completed",
	})
	noDue := createNoteHTTP(t, env, map[string]any{
		"category": "prospective",
		"title":    "Someday Goal",
		"body":     "No deadline assigned.",
		"status":   "open",
	})
	hybridTarget := createNoteHTTP(t, env, map[string]any{
		"category": "semantic",
		"title":    "Phoenix Deployment Checklist",
		"body":     "Run canary verification before promoting phoenix release.",
	})

	// 1. General query: upcoming & boundaryIn included (newest due_at first),
	// pastGrace/ancient/completedOld/noDue excluded, and hybrid target survives budget.
	res := recallHTTP(t, env, map[string]any{
		"query":      "phoenix release canary",
		"now":        now.Format(time.RFC3339),
		"max_tokens": 220,
	})
	gotIDs := make(map[string]bool, len(res.Items))
	var prospectiveOrder []string
	for _, item := range res.Items {
		gotIDs[item.ID] = true
		if item.Category == model.CategoryProspective {
			prospectiveOrder = append(prospectiveOrder, item.ID)
		}
	}
	if !gotIDs[upcoming.ID] {
		t.Errorf("expected upcoming note %s in recall", upcoming.ID)
	}
	if !gotIDs[boundaryIn.ID] {
		t.Errorf("expected exact 7d boundary note %s in recall", boundaryIn.ID)
	}
	if gotIDs[pastGrace.ID] {
		t.Errorf("expected past-grace note %s to be excluded from auto-recall", pastGrace.ID)
	}
	if gotIDs[pastTriggered.ID] {
		t.Errorf("expected unmentioned past-grace triggered note %s to be excluded", pastTriggered.ID)
	}
	if gotIDs[completedOld.ID] {
		t.Errorf("expected completed note %s to be excluded", completedOld.ID)
	}
	if gotIDs[noDue.ID] {
		t.Errorf("expected no-due note %s to be excluded from auto-recall", noDue.ID)
	}
	if !gotIDs[hybridTarget.ID] {
		t.Errorf("expected hybrid target %s to survive recall budget without stale overdue crowd-out", hybridTarget.ID)
	}
	if len(prospectiveOrder) >= 2 && prospectiveOrder[0] != upcoming.ID {
		t.Errorf("prospective order = %v, want newest due_at (%s) first", prospectiveOrder, upcoming.ID)
	}

	// 2. Trigger match bypasses overdue grace when the user mentions the trigger.
	trigRes := recallHTTP(t, env, map[string]any{
		"query": "I should call the dentist soon",
		"now":   now.Format(time.RFC3339),
	})
	foundTriggered := false
	for _, item := range trigRes.Items {
		if item.ID == pastTriggered.ID {
			foundTriggered = true
			break
		}
	}
	if !foundTriggered {
		t.Errorf("expected past-grace note %s to still recall when trigger matches", pastTriggered.ID)
	}

	// 3. GET /v1/notes remains lossless and still lists past-grace open prospective notes.
	status, body := doRaw(t, http.MethodGet, env.url+"/v1/notes?category=prospective&status=open", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/notes status = %d, body = %s", status, string(body))
	}
	listed := decodeBody[model.ListNotesResponse](t, body)
	foundInList := false
	for _, item := range listed.Items {
		if item.ID == pastGrace.ID {
			foundInList = true
			break
		}
	}
	if !foundInList {
		t.Errorf("expected past-grace note %s to remain visible in GET /v1/notes", pastGrace.ID)
	}
}

func TestSyncConflictAndDuplicateIDPreserveOriginal(t *testing.T) {
	env := newTestEnv(t, nil)
	orig := createNoteHTTP(t, env, map[string]any{
		"category": "semantic",
		"rel_path": "semantic/favorite-tea.md",
		"title":    "Favorite Tea",
		"body":     "Prefers roasted oolong tea in the morning.",
	})
	origDiskPath := filepath.Join(env.root, "alice", filepath.FromSlash(orig.RelPath))
	rawOrig, err := os.ReadFile(origDiskPath)
	if err != nil {
		t.Fatalf("ReadFile original: %v", err)
	}

	conflictRel := "semantic/favorite-tea.sync-conflict-20261218-120000-DEV.md"
	conflictDisk := filepath.Join(env.root, "alice", filepath.FromSlash(conflictRel))
	if err := os.WriteFile(conflictDisk, rawOrig, 0o644); err != nil {
		t.Fatalf("WriteFile conflict: %v", err)
	}
	dupCopyRel := "semantic/favorite-tea-copy.md"
	dupCopyDisk := filepath.Join(env.root, "alice", filepath.FromSlash(dupCopyRel))
	if err := os.WriteFile(dupCopyDisk, rawOrig, 0o644); err != nil {
		t.Fatalf("WriteFile dup copy: %v", err)
	}
	legitRel := "semantic/conflict-resolution.md"
	legitDisk := filepath.Join(env.root, "alice", filepath.FromSlash(legitRel))
	legitContent := "---\nid: 01J00000000000000000000LEG\ntitle: Conflict Resolution Guide\n---\nHow to resolve team disagreements.\n"
	if err := os.WriteFile(legitDisk, []byte(legitContent), 0o644); err != nil {
		t.Fatalf("WriteFile legit: %v", err)
	}

	ctx := context.Background()
	// 1. Conflict file creation + deletion must not evict the original note.
	if err := env.svc.SyncEventPaths(ctx, []string{"alice/" + conflictRel}); err != nil {
		t.Fatalf("SyncEventPaths(conflict create): %v", err)
	}
	if err := os.Remove(conflictDisk); err != nil {
		t.Fatalf("Remove conflict: %v", err)
	}
	if err := env.svc.SyncEventPaths(ctx, []string{"alice/" + conflictRel}); err != nil {
		t.Fatalf("SyncEventPaths(conflict delete): %v", err)
	}
	status, body := doRaw(t, http.MethodGet, env.url+"/v1/notes/"+orig.ID, testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/notes/%s after conflict delete status = %d, body = %s", orig.ID, status, string(body))
	}

	// 2. Duplicate-ID copy (e.g. Obsidian duplicate) must not hijack the original note path.
	if err := env.svc.SyncEventPaths(ctx, []string{
		"alice/" + dupCopyRel,
		"alice/" + legitRel,
	}); err != nil {
		t.Fatalf("SyncEventPaths(dup+legit): %v", err)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/"+orig.ID, testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/notes/%s after dup sync status = %d, body = %s", orig.ID, status, string(body))
	}
	gotOrig := decodeBody[model.NoteView](t, body)
	if gotOrig.RelPath != "semantic/favorite-tea.md" {
		t.Errorf("orig RelPath = %q, want semantic/favorite-tea.md (must not be hijacked by duplicate)", gotOrig.RelPath)
	}

	// Re-create the conflict file AND keep the duplicate copy present during Rebuild
	// so rebuild deduplication must still preserve semantic/favorite-tea.md over
	// semantic/favorite-tea-copy.md (even though '-' sorts before '.').
	if err := os.WriteFile(conflictDisk, rawOrig, 0o644); err != nil {
		t.Fatalf("re-WriteFile conflict: %v", err)
	}
	status, body = doRaw(t, http.MethodPost, env.url+"/v1/index/rebuild", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("POST /v1/index/rebuild status = %d, body = %s", status, string(body))
	}
	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/"+orig.ID, testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/notes/%s after rebuild with dupCopy status = %d, body = %s", orig.ID, status, string(body))
	}
	if rebuiltOrig := decodeBody[model.NoteView](t, body); rebuiltOrig.RelPath != "semantic/favorite-tea.md" {
		t.Errorf("after rebuild with dupCopy, orig RelPath = %q, want semantic/favorite-tea.md", rebuiltOrig.RelPath)
	}
	// Remove dupCopy before dream so only the conflict file tests dream exclusion.
	if err := os.Remove(dupCopyDisk); err != nil {
		t.Fatalf("Remove dupCopy: %v", err)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET /v1/notes status = %d, body = %s", status, string(body))
	}
	listed := decodeBody[model.ListNotesResponse](t, body)
	var seenOrig, seenLegit, seenConflict bool
	for _, item := range listed.Items {
		switch item.RelPath {
		case "semantic/favorite-tea.md":
			seenOrig = true
		case legitRel:
			seenLegit = true
		case conflictRel:
			seenConflict = true
		}
	}
	if !seenOrig {
		t.Errorf("expected original note %q in GET /v1/notes after rebuild", orig.RelPath)
	}
	if !seenLegit {
		t.Errorf("expected legitimate note %q in GET /v1/notes (no false positive on 'conflict')", legitRel)
	}
	if seenConflict {
		t.Errorf("expected Syncthing conflict file %q to be excluded from GET /v1/notes", conflictRel)
	}

	res := recallHTTP(t, env, map[string]any{"query": "roasted oolong tea"})
	foundOrig := false
	for _, item := range res.Items {
		if item.ID == orig.ID && item.RelPath == "semantic/favorite-tea.md" {
			foundOrig = true
			break
		}
	}
	if !foundOrig {
		t.Errorf("expected original note %s to recall after rebuild with conflict file present", orig.ID)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/dream", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("POST /v1/dream status = %d, body = %s", status, string(body))
	}
	report := decodeBody[model.DreamReport](t, body)
	if report.DuplicateGroups != 0 {
		t.Errorf("dream DuplicateGroups = %d, want 0 (conflict file must not count as duplicate)", report.DuplicateGroups)
	}
}

func TestObsidianLocalDatetimeAndDreamInvalidCount(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatalf("LoadLocation(Europe/Berlin): %v", err)
	}
	env := newTestEnvWithLocation(t, berlin)

	charDir := filepath.Join(env.root, "alice")
	for _, sub := range []string{"prospective", "episodic"} {
		if err := os.MkdirAll(filepath.Join(charDir, sub), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}

	// Obsidian Date & time format without seconds or timezone offset.
	obsidianReminder := "---\nid: 01J00000000000000000000OBS\ntitle: Morning Call\ndue_at: 2026-12-20T09:00\nstatus: open\n---\nCall before standup.\n"
	if err := os.WriteFile(filepath.Join(charDir, "prospective", "call.md"), []byte(obsidianReminder), 0o644); err != nil {
		t.Fatalf("WriteFile obsidianReminder: %v", err)
	}
	// Space-separated local datetime with fractional seconds.
	obsidianEpisode := "---\nid: 01J00000000000000000000EPI\ntitle: Evening Walk\noccurred_at: \"2026-12-19 18:30:00.5\"\n---\nWalked by the river.\n"
	if err := os.WriteFile(filepath.Join(charDir, "episodic", "walk.md"), []byte(obsidianEpisode), 0o644); err != nil {
		t.Fatalf("WriteFile obsidianEpisode: %v", err)
	}
	// Genuinely invalid frontmatter should be counted by dream.
	brokenNote := "---\nid: 01J00000000000000000000BAD\ntitle: Broken\ndue_at: not-a-date\n---\nBroken metadata.\n"
	if err := os.WriteFile(filepath.Join(charDir, "prospective", "broken.md"), []byte(brokenNote), 0o644); err != nil {
		t.Fatalf("WriteFile brokenNote: %v", err)
	}

	status, body := doRaw(t, http.MethodPost, env.url+"/v1/index/rebuild", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("POST /v1/index/rebuild status = %d, body = %s", status, string(body))
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/01J00000000000000000000OBS", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET Obsidian reminder status = %d, body = %s", status, string(body))
	}
	rem := decodeBody[model.NoteView](t, body)
	wantDue := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC) // 09:00 CET == 08:00 UTC
	if rem.DueAt == nil || !rem.DueAt.Equal(wantDue) {
		t.Errorf("reminder DueAt = %v, want %v", rem.DueAt, wantDue)
	}

	status, body = doRaw(t, http.MethodGet, env.url+"/v1/notes/01J00000000000000000000EPI", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("GET Obsidian episode status = %d, body = %s", status, string(body))
	}
	epi := decodeBody[model.NoteView](t, body)
	wantOcc := time.Date(2026, 12, 19, 17, 30, 0, 0, time.UTC) // 18:30 CET == 17:30 UTC (truncated to RFC3339 seconds)
	if epi.OccurredAt == nil || !epi.OccurredAt.Equal(wantOcc) {
		t.Errorf("episode OccurredAt = %v, want %v", epi.OccurredAt, wantOcc)
	}

	status, body = doRaw(t, http.MethodPost, env.url+"/v1/dream", testAPIKey, "")
	if status != http.StatusOK {
		t.Fatalf("POST /v1/dream status = %d, body = %s", status, string(body))
	}
	report := decodeBody[model.DreamReport](t, body)
	if report.InvalidFrontmatterCount != 1 {
		t.Errorf("dream InvalidFrontmatterCount = %d, want 1", report.InvalidFrontmatterCount)
	}
}
