package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/vault"
)

type testStack struct {
	svc      *Service
	vault    *vault.Store
	index    *index.Store
	vaultDir string
}

func newTestStack(t *testing.T, dreamer DreamRunner) *testStack {
	t.Helper()
	vaultDir := t.TempDir()
	v, err := vault.NewStore(vaultDir)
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
	return &testStack{svc: New(v, idx, dreamer), vault: v, index: idx, vaultDir: vaultDir}
}

func strPtr(v string) *string { return &v }

func TestNoteLifecycleSyncsVaultAndIndex(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	p := model.Principal{Character: "alice"}

	oldNote, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/old.md",
		Title:    "Old Drink",
		Body:     "stale alphax fact",
	})
	if err != nil {
		t.Fatalf("CreateNote(old): %v", err)
	}
	if oldNote.Character != "alice" || oldNote.RelPath != "semantic/old.md" {
		t.Fatalf("old note = %+v, want alice semantic/old.md", oldNote)
	}
	if oldNote.Frontmatter.ID == "" {
		t.Fatal("old note ID is empty")
	}

	newNote, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    "semantic/new.md",
		Title:      "New Drink",
		Body:       "current betax fact",
		Supersedes: []string{oldNote.Frontmatter.ID},
	})
	if err != nil {
		t.Fatalf("CreateNote(new): %v", err)
	}
	reloadedOld, err := stack.vault.ReadNote("alice", "semantic/old.md")
	if err != nil {
		t.Fatalf("ReadNote(old): %v", err)
	}
	if reloadedOld.Frontmatter.InvalidAt == nil {
		t.Fatal("superseded old note has nil invalid_at")
	}
	res, err := stack.svc.Recall(ctx, p, model.RecallQuery{Query: "alphax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(alphax): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("stale superseded note recalled: %+v", res.Items)
	}
	res, err = stack.svc.Recall(ctx, p, model.RecallQuery{Query: "betax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(betax): %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("Recall(betax) items = %+v, want 1 item", res.Items)
	}
	if res.Items[0].ID != newNote.Frontmatter.ID || res.Items[0].SourceCharacter != "alice" || res.Items[0].Body != "current betax fact" {
		t.Errorf("recalled item = %+v, want new note", res.Items[0])
	}

	updated, err := stack.svc.UpdateNote(ctx, p, newNote.Frontmatter.ID, vault.UpdateNoteRequest{
		Mode: vault.UpdateModeAppend,
		Body: strPtr("extra gammax"),
	})
	if err != nil {
		t.Fatalf("UpdateNote(append): %v", err)
	}
	if updated.Body != "current betax fact\nextra gammax" {
		t.Errorf("updated body = %q, want current betax fact\\nextra gammax", updated.Body)
	}
	res, err = stack.svc.Recall(ctx, p, model.RecallQuery{Query: "gammax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(gammax): %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Body != "current betax fact\nextra gammax" {
		t.Errorf("Recall(gammax) = %+v, want updated body", res.Items)
	}

	target, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/target.md",
		Title:    "Target",
		Body:     "target thetax fact",
	})
	if err != nil {
		t.Fatalf("CreateNote(target): %v", err)
	}
	if _, err := stack.svc.UpdateNote(ctx, p, newNote.Frontmatter.ID, vault.UpdateNoteRequest{
		Supersedes: []string{target.Frontmatter.ID},
	}); err != nil {
		t.Fatalf("UpdateNote(supersedes): %v", err)
	}
	reloadedTarget, err := stack.vault.ReadNote("alice", "semantic/target.md")
	if err != nil {
		t.Fatalf("ReadNote(target): %v", err)
	}
	if reloadedTarget.Frontmatter.InvalidAt == nil {
		t.Fatal("update-superseded target has nil invalid_at")
	}
	res, err = stack.svc.Recall(ctx, p, model.RecallQuery{Query: "thetax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(thetax): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("update-superseded target recalled: %+v", res.Items)
	}

	deleted, err := stack.svc.DeleteNote(ctx, p, newNote.Frontmatter.ID, false)
	if err != nil {
		t.Fatalf("DeleteNote(soft): %v", err)
	}
	if deleted.ID != newNote.Frontmatter.ID || deleted.RelPath != "semantic/new.md" || deleted.HardDeleted || deleted.InvalidAt == nil {
		t.Errorf("soft delete result = %+v, want id/path hard_deleted=false invalid_at set", deleted)
	}
	res, err = stack.svc.Recall(ctx, p, model.RecallQuery{Query: "gammax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(gammax after soft delete): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("soft deleted note recalled: %+v", res.Items)
	}
	softRead, err := stack.svc.ReadNote(ctx, p, newNote.Frontmatter.ID, "", true)
	if err != nil {
		t.Fatalf("ReadNote(soft deleted): %v", err)
	}
	if softRead.Frontmatter.InvalidAt == nil {
		t.Error("soft deleted note readable with nil invalid_at")
	}

	purged, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/purge.md",
		Title:    "Purge",
		Body:     "purge omegax fact",
	})
	if err != nil {
		t.Fatalf("CreateNote(purge): %v", err)
	}
	hardResult, err := stack.svc.DeleteNote(ctx, p, purged.Frontmatter.ID, true)
	if err != nil {
		t.Fatalf("DeleteNote(hard): %v", err)
	}
	if hardResult.ID != purged.Frontmatter.ID || hardResult.RelPath != "semantic/purge.md" || !hardResult.HardDeleted {
		t.Errorf("hard delete result = %+v, want id/path hard_deleted=true", hardResult)
	}
	if _, err := stack.index.ResolvePathByID(ctx, "alice", purged.Frontmatter.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ResolvePathByID after hard delete = %v, want ErrNotFound", err)
	}
	res, err = stack.svc.Recall(ctx, p, model.RecallQuery{Query: "omegax", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(omegax): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("hard deleted note recalled: %+v", res.Items)
	}
	if _, err := stack.vault.ReadNoteByID("alice", purged.Frontmatter.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("vault ReadNoteByID after hard delete = %v, want ErrNotFound", err)
	}
}

func TestReadNoteAppliesOwnAndCrossReadPolicy(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	alice := model.Principal{Character: "alice"}

	ownNormal, err := stack.svc.CreateNote(ctx, alice, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/own-normal.md",
		Title:    "Own Normal",
		Body:     "own normal body",
	})
	if err != nil {
		t.Fatalf("CreateNote(own normal): %v", err)
	}
	ownAsk, err := stack.svc.CreateNote(ctx, alice, vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/own-ask.md",
		Title:        "Own Ask",
		Body:         "own ask secret",
		RecallPolicy: model.RecallPolicyAskFirst,
	})
	if err != nil {
		t.Fatalf("CreateNote(own ask): %v", err)
	}

	if err := stack.vault.EnsureCharacter("bob"); err != nil {
		t.Fatalf("EnsureCharacter(bob): %v", err)
	}
	bobNormal, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/cross-normal.md",
		Title:    "Cross Normal",
		Body:     "cross normal body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross normal): %v", err)
	}
	bobPrivate, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/cross-private.md",
		Title:    "Cross Private",
		Body:     "cross private body",
		Tags:     []string{"private"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross private): %v", err)
	}
	bobScoped, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/cross-scoped.md",
		Title:        "Cross Scoped",
		Body:         "cross scoped body",
		Tags:         []string{"shared"},
		RecallPolicy: model.RecallPolicyScopedImplicit,
	})
	if err != nil {
		t.Fatalf("CreateNote(cross scoped): %v", err)
	}
	bobAsk, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/cross-ask.md",
		Title:        "Cross Ask",
		Body:         "cross ask body",
		Tags:         []string{"shared"},
		RecallPolicy: model.RecallPolicyAskFirst,
	})
	if err != nil {
		t.Fatalf("CreateNote(cross ask): %v", err)
	}
	bobCore, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategoryCore,
		RelPath:  "core/PINNED.md",
		Title:    "Cross Core",
		Body:     "cross core body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross core): %v", err)
	}
	bobDreams, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategoryDreams,
		RelPath:  "dreams/2026-12-16.md",
		Title:    "Cross Dream",
		Body:     "cross dream body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross dreams): %v", err)
	}
	bobSoft, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/cross-soft.md",
		Title:    "Cross Soft",
		Body:     "cross soft body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(cross soft): %v", err)
	}
	if _, err := stack.vault.DeleteNote("bob", bobSoft.RelPath, false); err != nil {
		t.Fatalf("DeleteNote(cross soft): %v", err)
	}
	if _, err := stack.svc.RebuildCharacter(ctx, "bob"); err != nil {
		t.Fatalf("RebuildCharacter(bob): %v", err)
	}

	principal := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"shared"}}},
	}

	normal, err := stack.svc.ReadNote(ctx, principal, ownNormal.Frontmatter.ID, "", false)
	if err != nil {
		t.Fatalf("ReadNote(own normal): %v", err)
	}
	if normal.Body != "own normal body" {
		t.Errorf("own normal Body = %q, want own normal body", normal.Body)
	}
	byPath, err := stack.svc.ReadNote(ctx, principal, "semantic/own-normal.md", "", false)
	if err != nil {
		t.Fatalf("ReadNote(by path): %v", err)
	}
	if byPath.Frontmatter.ID != ownNormal.Frontmatter.ID {
		t.Errorf("ReadNote(by path) ID = %q, want %q", byPath.Frontmatter.ID, ownNormal.Frontmatter.ID)
	}

	redacted, err := stack.svc.ReadNote(ctx, principal, ownAsk.Frontmatter.ID, "", false)
	if err != nil {
		t.Fatalf("ReadNote(own ask unconfirmed): %v", err)
	}
	if redacted.Body != "" || redacted.Frontmatter.ID != ownAsk.Frontmatter.ID || redacted.Frontmatter.Title != "Own Ask" {
		t.Errorf("redacted own ask = %+v, want empty body with metadata", redacted)
	}
	confirmed, err := stack.svc.ReadNote(ctx, principal, ownAsk.Frontmatter.ID, "", true)
	if err != nil {
		t.Fatalf("ReadNote(own ask confirmed): %v", err)
	}
	if confirmed.Body != "own ask secret" {
		t.Errorf("confirmed own ask Body = %q, want own ask secret", confirmed.Body)
	}

	cross, err := stack.svc.ReadNote(ctx, principal, bobNormal.Frontmatter.ID, "bob", false)
	if err != nil {
		t.Fatalf("ReadNote(cross normal): %v", err)
	}
	if cross.Body != "cross normal body" || cross.Character != "bob" {
		t.Errorf("cross normal = %+v, want bob cross normal body", cross)
	}
	for _, tc := range []struct {
		name      string
		id        string
		character string
		confirm   bool
	}{
		{name: "disallowed tag", id: bobPrivate.Frontmatter.ID, character: "bob"},
		{name: "scoped cross", id: bobScoped.Frontmatter.ID, character: "bob", confirm: true},
		{name: "ask_first cross", id: bobAsk.Frontmatter.ID, character: "bob", confirm: true},
		{name: "no cross rule", id: bobNormal.Frontmatter.ID, character: "charlie", confirm: true},
	} {
		_, err := stack.svc.ReadNote(ctx, principal, tc.id, tc.character, tc.confirm)
		if !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: error = %v, want ErrForbidden", tc.name, err)
		}
	}
	if _, err := stack.svc.ReadNote(ctx, principal, bobSoft.Frontmatter.ID, "bob", true); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("soft-deleted cross read error = %v, want ErrNotFound", err)
	}
	for _, tc := range []struct {
		name string
		id   string
	}{
		{name: "core cross", id: bobCore.Frontmatter.ID},
		{name: "dreams cross", id: bobDreams.Frontmatter.ID},
	} {
		if _, err := stack.svc.ReadNote(ctx, principal, tc.id, "bob", true); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s read error = %v, want ErrForbidden", tc.name, err)
		}
	}
	if _, err := stack.svc.ReadNote(ctx, principal, "missing-id", "", false); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ReadNote(missing) error = %v, want ErrNotFound", err)
	}
}

func TestRecallAppliesPrincipalAndCrossReadPolicy(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	if err := stack.vault.EnsureCharacter("bob"); err != nil {
		t.Fatalf("EnsureCharacter(bob): %v", err)
	}
	shared, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/shared.md",
		Title:    "Shared Cross",
		Body:     "crosstoken shared body",
		Tags:     []string{"shared"},
	})
	if err != nil {
		t.Fatalf("CreateNote(shared): %v", err)
	}
	if _, err := stack.vault.CreateNote("bob", vault.CreateNoteRequest{
		Category:     model.CategorySemantic,
		RelPath:      "semantic/hidden.md",
		Title:        "Hidden Cross",
		Body:         "scopedtoken hidden body",
		Tags:         []string{"shared"},
		RecallPolicy: model.RecallPolicyScopedImplicit,
	}); err != nil {
		t.Fatalf("CreateNote(hidden): %v", err)
	}
	if _, err := stack.svc.RebuildCharacter(ctx, "bob"); err != nil {
		t.Fatalf("RebuildCharacter: %v", err)
	}
	principal := model.Principal{
		Character: "alice",
		CrossRead: []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"shared"}}},
	}

	res, err := stack.svc.Recall(ctx, principal, model.RecallQuery{Query: "crosstoken", Scope: model.ScopePrivate})
	if err != nil {
		t.Fatalf("Recall(no cross): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("Recall(no cross) items = %+v, want none", res.Items)
	}
	res, err = stack.svc.Recall(ctx, principal, model.RecallQuery{Query: "crosstoken", Scope: model.ScopePrivate, IncludeCrossRead: true})
	if err != nil {
		t.Fatalf("Recall(cross): %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != shared.Frontmatter.ID || res.Items[0].SourceCharacter != "bob" {
		t.Errorf("Recall(cross) items = %+v, want shared bob item", res.Items)
	}
	res, err = stack.svc.Recall(ctx, principal, model.RecallQuery{Query: "scopedtoken", Scope: model.ScopePrivate, IncludeCrossRead: true})
	if err != nil {
		t.Fatalf("Recall(scoped cross): %v", err)
	}
	if len(res.Items) != 0 {
		t.Errorf("Recall(scoped cross) items = %+v, want scoped stripped", res.Items)
	}
}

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

func TestCreateAndMutateRejectSOULAndMissingPrincipal(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	p := model.Principal{Character: "alice"}

	if _, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category: model.CategoryCore,
		RelPath:  "core/SOUL.md",
		Title:    "Soul",
		Body:     "hacked",
	}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Errorf("CreateNote(SOUL rel_path) error = %v, want ErrSoulReadOnly", err)
	}
	if _, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category: model.CategoryCore,
		Slug:     "SOUL",
		Title:    "Soul",
		Body:     "hacked",
	}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Errorf("CreateNote(SOUL slug) error = %v, want ErrSoulReadOnly", err)
	}
	if err := os.MkdirAll(filepath.Join(stack.vaultDir, "alice", "core"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	soulPath := filepath.Join(stack.vaultDir, "alice", "core", "SOUL.md")
	original := []byte("---\nid: soul-id\ntitle: Soul\n---\noriginal soul\n")
	if err := os.WriteFile(soulPath, original, 0o644); err != nil {
		t.Fatalf("WriteFile(SOUL): %v", err)
	}
	if _, err := stack.svc.UpdateNote(ctx, p, "soul-id", vault.UpdateNoteRequest{Body: strPtr("hacked")}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Errorf("UpdateNote(SOUL) error = %v, want ErrSoulReadOnly", err)
	}
	if _, err := stack.svc.DeleteNote(ctx, p, "soul-id", true); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Errorf("DeleteNote(SOUL) error = %v, want ErrSoulReadOnly", err)
	}
	after, err := os.ReadFile(soulPath)
	if err != nil {
		t.Fatalf("ReadFile(SOUL): %v", err)
	}
	if string(after) != string(original) {
		t.Errorf("SOUL file changed to %q, want original", string(after))
	}

	empty := model.Principal{}
	if _, err := stack.svc.CreateNote(ctx, empty, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		Title:    "No Principal",
		Body:     "body",
	}); !errors.Is(err, model.ErrCrossWriteForbidden) {
		t.Errorf("CreateNote(empty principal) error = %v, want ErrCrossWriteForbidden", err)
	}
}

func TestSupersedesRejectsSOULBeforeVaultWrite(t *testing.T) {
	ctx := context.Background()
	stack := newTestStack(t, nil)
	p := model.Principal{Character: "alice"}
	if err := os.MkdirAll(filepath.Join(stack.vaultDir, "alice", "core"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	soulPath := filepath.Join(stack.vaultDir, "alice", "core", "SOUL.md")
	soulOriginal := []byte("---\nid: soul-id\ntitle: Soul\n---\noriginal soul\n")
	if err := os.WriteFile(soulPath, soulOriginal, 0o644); err != nil {
		t.Fatalf("WriteFile(SOUL): %v", err)
	}
	existing, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/taken.md",
		Title:    "Taken",
		Body:     "existing body",
	})
	if err != nil {
		t.Fatalf("CreateNote(existing): %v", err)
	}
	if _, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    existing.RelPath,
		Title:      "Attacker",
		Body:       "attacker body",
		Supersedes: []string{"soul-id"},
	}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Errorf("CreateNote(conflicting path + SOUL supersedes) error = %v, want ErrSoulReadOnly", err)
	}
	if _, err := stack.svc.CreateNote(ctx, p, vault.CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    "semantic/attacker.md",
		Title:      "Attacker",
		Body:       "attacker body",
		Supersedes: []string{"soul-id"},
	}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Errorf("CreateNote(SOUL supersedes) error = %v, want ErrSoulReadOnly", err)
	}
	if _, err := stack.vault.ReadNote("alice", "semantic/attacker.md"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ReadNote(attacker) error = %v, want ErrNotFound", err)
	}
	if _, err := stack.svc.UpdateNote(ctx, p, existing.Frontmatter.ID, vault.UpdateNoteRequest{
		Mode:       "bogus",
		Body:       strPtr("changed"),
		Supersedes: []string{"soul-id"},
	}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Errorf("UpdateNote(invalid mode + SOUL supersedes) error = %v, want ErrSoulReadOnly", err)
	}
	reloaded, err := stack.vault.ReadNote("alice", existing.RelPath)
	if err != nil {
		t.Fatalf("ReadNote(existing): %v", err)
	}
	if reloaded.Body != "existing body" {
		t.Errorf("existing body changed to %q, want existing body", reloaded.Body)
	}
	after, err := os.ReadFile(soulPath)
	if err != nil {
		t.Fatalf("ReadFile(SOUL): %v", err)
	}
	if string(after) != string(soulOriginal) {
		t.Errorf("SOUL file changed to %q, want original", string(after))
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

func TestRecallWithoutIndexReturnsError(t *testing.T) {
	stack := newTestStack(t, nil)
	svc := New(stack.vault, nil, nil)
	_, err := svc.Recall(context.Background(), model.Principal{Character: "alice"}, model.RecallQuery{Query: "x"})
	if !errors.Is(err, ErrIndexUnavailable) {
		t.Errorf("Recall without index error = %v, want ErrIndexUnavailable", err)
	}
}
