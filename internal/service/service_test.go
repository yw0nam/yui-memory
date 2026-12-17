package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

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
