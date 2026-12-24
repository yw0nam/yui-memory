package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/vault"
)

func TestWatermarksRebuildAndSync(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	p := model.Principal{Character: "alice"}
	if err := stack.vault.EnsureCharacter("alice"); err != nil {
		t.Fatalf("EnsureCharacter: %v", err)
	}

	set, err := stack.svc.SetWatermark(ctx, p, model.Watermark{
		Source:     "hermes",
		Cursor:     "turn-1",
		LastTurnID: "turn-id-1",
	})
	if err != nil {
		t.Fatalf("SetWatermark: %v", err)
	}
	if set.Source != "hermes" || set.Cursor != "turn-1" || set.LastTurnID != "turn-id-1" || set.UpdatedAt.IsZero() {
		t.Errorf("SetWatermark = %+v, want hermes/turn-1/turn-id-1 with updated_at", set)
	}
	got, err := stack.svc.GetWatermark(ctx, p, "hermes")
	if err != nil {
		t.Fatalf("GetWatermark: %v", err)
	}
	if got.Cursor != "turn-1" || got.LastTurnID != "turn-id-1" {
		t.Errorf("GetWatermark = %+v, want cursor turn-1 turn-id-1", got)
	}
	if _, err := stack.svc.GetWatermark(ctx, p, "missing"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetWatermark(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := stack.svc.SetWatermark(ctx, p, model.Watermark{Source: "", Cursor: "x"}); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("SetWatermark(empty source) error = %v, want ErrInvalidInput", err)
	}

	if err := os.MkdirAll(filepath.Join(stack.vaultDir, "alice", "semantic"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	externalPath := filepath.Join(stack.vaultDir, "alice", "semantic", "external.md")
	if err := os.WriteFile(externalPath, []byte("# External\n\nexternal betax body\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(external): %v", err)
	}
	if err := stack.svc.SyncPath(ctx, "alice", "semantic/external.md"); err != nil {
		t.Fatalf("SyncPath(external): %v", err)
	}
	rel, err := stack.index.ResolvePathByID(ctx, "alice", "path:semantic/external.md")
	if err != nil {
		t.Fatalf("ResolvePathByID(external): %v", err)
	}
	if rel != "semantic/external.md" {
		t.Errorf("ResolvePathByID(external) = %q, want semantic/external.md", rel)
	}
	res, err := stack.svc.Recall(ctx, p, model.RecallQuery{Query: "external betax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(external): %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "path:semantic/external.md" {
		t.Errorf("Recall(external) items = %+v, want path:semantic/external.md", res.Items)
	}
	if err := os.Remove(externalPath); err != nil {
		t.Fatalf("Remove(external): %v", err)
	}
	if err := stack.svc.SyncPath(ctx, "alice", "semantic/external.md"); err != nil {
		t.Fatalf("SyncPath(removed): %v", err)
	}
	if _, err := stack.index.ResolvePathByID(ctx, "alice", "path:semantic/external.md"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ResolvePathByID after removal = %v, want ErrNotFound", err)
	}

	eventPath := filepath.Join(stack.vaultDir, "alice", "semantic", "event.md")
	if err := os.WriteFile(eventPath, []byte("# Event\n\nevent etax body\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(event): %v", err)
	}
	if err := stack.svc.SyncEventPaths(ctx, []string{"alice/semantic/event.md", "README.md"}); err != nil {
		t.Fatalf("SyncEventPaths: %v", err)
	}
	res, err = stack.svc.Recall(ctx, p, model.RecallQuery{Query: "event etax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(event): %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "path:semantic/event.md" {
		t.Errorf("Recall(event) items = %+v, want path:semantic/event.md", res.Items)
	}

	rebuildNote, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/rebuild.md",
		Title:    "Rebuild",
		Body:     "rebuild zetax body",
	})
	if err != nil {
		t.Fatalf("CreateNote(rebuild): %v", err)
	}
	if err := stack.index.DeleteNote(ctx, "alice", "semantic/rebuild.md", true); err != nil {
		t.Fatalf("index.DeleteNote(rebuild): %v", err)
	}
	rebuildResult, err := stack.svc.RebuildIndex(ctx, p)
	if err != nil {
		t.Fatalf("RebuildIndex: %v", err)
	}
	if rebuildResult.Character != "alice" || rebuildResult.RebuiltNotes != 2 {
		t.Errorf("RebuildIndex = %+v, want alice 2 notes", rebuildResult)
	}
	rel, err = stack.index.ResolvePathByID(ctx, "alice", rebuildNote.Frontmatter.ID)
	if err != nil {
		t.Fatalf("ResolvePathByID after rebuild: %v", err)
	}
	if rel != "semantic/rebuild.md" {
		t.Errorf("ResolvePathByID after rebuild = %q, want semantic/rebuild.md", rel)
	}
}

type fakeDreamRunner struct {
	vault *vault.Store

	delay time.Duration

	mu        sync.Mutex
	calls     int
	active    int
	maxActive int
}

func (f *fakeDreamRunner) Run(_ context.Context, character string) (model.DreamReport, error) {
	f.mu.Lock()
	f.calls++
	f.active++
	if f.active > f.maxActive {
		f.maxActive = f.active
	}
	f.mu.Unlock()
	time.Sleep(f.delay)
	f.mu.Lock()
	f.active--
	f.mu.Unlock()

	const rel = "dreams/2026-12-17.md"
	title := "Dream 2026-12-17"
	body := "# Dream\n\nScanned notes: 1\n"
	if _, err := f.vault.ReadNote(character, rel); errors.Is(err, model.ErrNotFound) {
		if _, err := f.vault.CreateNote(character, vault.CreateNoteRequest{
			Category: model.CategoryDreams,
			RelPath:  rel,
			Title:    title,
			Body:     body,
		}); err != nil {
			return model.DreamReport{}, err
		}
	} else if err != nil {
		return model.DreamReport{}, err
	} else if _, err := f.vault.UpdateNote(character, rel, vault.UpdateNoteRequest{
		Mode:  vault.UpdateModeReplace,
		Title: &title,
		Body:  &body,
	}); err != nil {
		return model.DreamReport{}, err
	}
	return model.DreamReport{
		Character:    character,
		DreamRelPath: rel,
		ScannedNotes: 1,
		Watermark:    model.Watermark{Source: "dream", Cursor: "2026-12-17T00:00:00Z"},
		RanAt:        time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
	}, nil
}

func TestRunDreamLocksPerCharacterAndUpsertsDreamNote(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	fake := &fakeDreamRunner{vault: stack.vault, delay: 15 * time.Millisecond}
	stack.svc = New(stack.vault, stack.index, fake)
	p := model.Principal{Character: "alice"}

	report, err := stack.svc.RunDream(ctx, p)
	if err != nil {
		t.Fatalf("RunDream: %v", err)
	}
	if report.Character != "alice" || report.DreamRelPath != "dreams/2026-12-17.md" {
		t.Errorf("RunDream report = %+v, want alice dreams/2026-12-17.md", report)
	}
	note, err := stack.vault.ReadNote("alice", "dreams/2026-12-17.md")
	if err != nil {
		t.Fatalf("ReadNote(dream): %v", err)
	}
	rel, err := stack.index.ResolvePathByID(ctx, "alice", note.Frontmatter.ID)
	if err != nil {
		t.Fatalf("ResolvePathByID(dream): %v", err)
	}
	if rel != "dreams/2026-12-17.md" {
		t.Errorf("ResolvePathByID(dream) = %q, want dreams/2026-12-17.md", rel)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := stack.svc.RunDream(ctx, p); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent RunDream error = %v", err)
	}
	fake.mu.Lock()
	calls, maxActive := fake.calls, fake.maxActive
	fake.mu.Unlock()
	if calls != 5 {
		t.Errorf("dream calls = %d, want 5", calls)
	}
	if maxActive != 1 {
		t.Errorf("max concurrent dream runs = %d, want 1", maxActive)
	}

	unavailable := New(stack.vault, stack.index, nil)
	if _, err := unavailable.RunDream(ctx, p); !errors.Is(err, ErrDreamUnavailable) {
		t.Errorf("RunDream without runner error = %v, want ErrDreamUnavailable", err)
	}
}

type blockingDreamRunner struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingDreamRunner) Run(ctx context.Context, character string) (model.DreamReport, error) {
	b.once.Do(func() { close(b.started) })
	select {
	case <-b.release:
	case <-ctx.Done():
		return model.DreamReport{}, ctx.Err()
	}
	return model.DreamReport{Character: character, RanAt: time.Now().UTC()}, nil
}

func TestSetWatermarkSerializesWithRunDream(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	blocker := &blockingDreamRunner{started: make(chan struct{}), release: make(chan struct{})}
	stack.svc = New(stack.vault, stack.index, blocker)
	p := model.Principal{Character: "alice"}

	dreamDone := make(chan error, 1)
	go func() {
		_, err := stack.svc.RunDream(ctx, p)
		dreamDone <- err
	}()
	select {
	case <-blocker.started:
	case <-time.After(time.Second):
		t.Fatal("RunDream did not start")
	}
	wmDone := make(chan error, 1)
	go func() {
		_, err := stack.svc.SetWatermark(ctx, p, model.Watermark{Source: "race", Cursor: "cursor-1"})
		wmDone <- err
	}()
	select {
	case err := <-wmDone:
		t.Fatalf("SetWatermark completed while RunDream held the character lock: err=%v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(blocker.release)
	if err := <-dreamDone; err != nil {
		t.Fatalf("RunDream error: %v", err)
	}
	if err := <-wmDone; err != nil {
		t.Fatalf("SetWatermark error: %v", err)
	}
	wm, err := stack.svc.GetWatermark(ctx, p, "race")
	if err != nil {
		t.Fatalf("GetWatermark: %v", err)
	}
	if wm.Cursor != "cursor-1" {
		t.Errorf("watermark cursor = %q, want cursor-1", wm.Cursor)
	}
}

func TestSyncEventPathsJoinsErrorsAndContinues(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	p := model.Principal{Character: "alice"}
	if err := os.MkdirAll(filepath.Join(stack.vaultDir, "alice", "semantic"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stack.vaultDir, "alice", "semantic", "bad.md"), []byte("---\ntitle: [unclosed\n---\nbody\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(bad): %v", err)
	}
	if err := os.WriteFile(filepath.Join(stack.vaultDir, "alice", "semantic", "valid.md"), []byte("# Valid\n\nsyncjoin token\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(valid): %v", err)
	}
	err := stack.svc.SyncEventPaths(ctx, []string{
		"alice/semantic/bad.md",
		"alice/semantic/valid.md",
		"alice/../escape.md",
	})
	if !errors.Is(err, model.ErrInvalidFrontmatter) {
		t.Errorf("SyncEventPaths error = %v, want ErrInvalidFrontmatter", err)
	}
	if !errors.Is(err, model.ErrPathEscape) {
		t.Errorf("SyncEventPaths error = %v, want joined ErrPathEscape", err)
	}
	res, recallErr := stack.svc.Recall(ctx, p, model.RecallQuery{Query: "syncjoin token", Scope: model.ScopePrivate})
	if recallErr != nil {
		t.Fatalf("Recall(valid): %v", recallErr)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "path:semantic/valid.md" {
		t.Errorf("Recall(valid) items = %+v, want path:semantic/valid.md", res.Items)
	}
}

func TestRebuildAllEnsuresCharactersAndRebuilds(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	aliceNote, err := stack.vault.CreateNote("alice", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/a.md",
		Title:    "A",
		Body:     "a body",
	})
	if err != nil {
		t.Fatalf("CreateNote(alice): %v", err)
	}
	bobNote, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/n.md",
		Title:    "N",
		Body:     "n body",
	})
	if err != nil {
		t.Fatalf("CreateNote(bob): %v", err)
	}
	results, err := stack.svc.RebuildAll(ctx, []string{"alice", "fresh", "bob"})
	if err != nil {
		t.Fatalf("RebuildAll: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("RebuildAll results len = %d, want 3 (%+v)", len(results), results)
	}
	if results[0] != (RebuildResult{Character: "alice", RebuiltNotes: 1}) ||
		results[1] != (RebuildResult{Character: "fresh", RebuiltNotes: 0}) ||
		results[2] != (RebuildResult{Character: "bob", RebuiltNotes: 1}) {
		t.Errorf("RebuildAll results = %+v, want alice=1 fresh=0 bob=1", results)
	}
	if _, err := os.Stat(filepath.Join(stack.vaultDir, "fresh")); err != nil {
		t.Errorf("fresh character dir missing after RebuildAll: %v", err)
	}
	rel, err := stack.index.ResolvePathByID(ctx, "alice", aliceNote.Frontmatter.ID)
	if err != nil || rel != "semantic/a.md" {
		t.Errorf("ResolvePathByID(alice) = %q, err=%v, want semantic/a.md", rel, err)
	}
	rel, err = stack.index.ResolvePathByID(ctx, "bob", bobNote.Frontmatter.ID)
	if err != nil || rel != "semantic/n.md" {
		t.Errorf("ResolvePathByID(bob) = %q, err=%v, want semantic/n.md", rel, err)
	}
}

func TestRunDreamEveryReportsAtOnceAndAgain(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stack := newTestStack(t, nil)
	for _, character := range []string{"alice", "bob"} {
		if err := stack.vault.EnsureCharacter(character); err != nil {
			t.Fatalf("EnsureCharacter(%s): %v", character, err)
		}
	}
	runs := map[string]int{}
	stack.svc.RunDreamEvery(ctx, 5*time.Millisecond, []string{"alice", "../bad", "bob"}, func(character string, report model.DreamReport, err error) {
		if character == "../bad" {
			if err == nil {
				t.Error("../bad: error = nil, want an error")
			}
			return
		}
		if err != nil {
			t.Errorf("%s: %v", character, err)
			cancel()
			return
		}
		if _, statErr := os.Stat(filepath.Join(stack.vaultDir, character, report.DreamRelPath)); statErr != nil {
			t.Errorf("%s report: %v", character, statErr)
		}
		runs[character]++
		if runs["bob"] == 2 {
			cancel()
		}
	})
	if runs["alice"] != 2 || runs["bob"] != 2 {
		t.Errorf("runs = %v, want 2 each", runs)
	}
}
