package vault

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

func TestStoreSupersedesAtomicInvalidation(t *testing.T) {
	store, root := newTestStore(t)
	oldNote, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/user.md",
		Title:    "User likes tea",
		Body:     "Likes green tea.",
	})
	if err != nil {
		t.Fatalf("CreateNote old: %v", err)
	}

	newNote, err := store.CreateNote("alice", CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    "semantic/entities/updated.md",
		Title:      "User likes coffee",
		Body:       "Likes black coffee.",
		Supersedes: []string{oldNote.Frontmatter.ID},
	})
	if err != nil {
		t.Fatalf("CreateNote replacement: %v", err)
	}
	if !reflect.DeepEqual(newNote.Frontmatter.Supersedes, []string{oldNote.Frontmatter.ID}) {
		t.Fatalf("new supersedes = %v, want [%s]", newNote.Frontmatter.Supersedes, oldNote.Frontmatter.ID)
	}
	reloadedOld, err := store.ReadNote("alice", "semantic/user.md")
	if err != nil {
		t.Fatalf("ReadNote old: %v", err)
	}
	if reloadedOld.Frontmatter.InvalidAt == nil {
		t.Fatal("superseded note invalid_at is nil, want timestamp")
	}
	if reloadedOld.Body != "Likes green tea." {
		t.Fatalf("superseded body = %q, want preserved original", reloadedOld.Body)
	}

	second, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/second.md",
		Title:    "Second",
		Body:     "second body",
	})
	if err != nil {
		t.Fatalf("CreateNote second: %v", err)
	}
	missingID := "01ARZ3NDEKTSV4RRFFQ69G5FAW"
	_, err = store.CreateNote("alice", CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    "semantic/third.md",
		Title:      "Third",
		Body:       "third body",
		Supersedes: []string{second.Frontmatter.ID, missingID},
	})
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("CreateNote missing supersedes error = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", "semantic", "third.md")); !os.IsNotExist(err) {
		t.Fatalf("third note written despite missing supersedes: stat err = %v", err)
	}
	reloadedSecond, err := store.ReadNote("alice", "semantic/second.md")
	if err != nil {
		t.Fatalf("ReadNote second: %v", err)
	}
	if reloadedSecond.Frontmatter.InvalidAt != nil {
		t.Fatalf("second note invalidated despite failed supersedes create: %v", reloadedSecond.Frontmatter.InvalidAt)
	}
}

func TestStoreSoftAndHardDelete(t *testing.T) {
	store, root := newTestStore(t)
	note, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategoryProcedural,
		RelPath:  "procedural/comfort.md",
		Title:    "Comfort",
		Body:     "Pat head softly.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	soft, err := store.DeleteNote("alice", note.RelPath, false)
	if err != nil {
		t.Fatalf("DeleteNote soft: %v", err)
	}
	if soft.HardDeleted {
		t.Fatal("soft delete reported hard_deleted=true")
	}
	if soft.InvalidAt == nil {
		t.Fatal("soft delete invalid_at is nil")
	}
	if soft.ID != note.Frontmatter.ID || soft.RelPath != note.RelPath {
		t.Fatalf("soft delete result = %+v, want id %s rel_path %s", soft, note.Frontmatter.ID, note.RelPath)
	}
	reloaded, err := store.ReadNote("alice", note.RelPath)
	if err != nil {
		t.Fatalf("ReadNote after soft delete: %v", err)
	}
	if reloaded.Frontmatter.InvalidAt == nil || !reloaded.Frontmatter.InvalidAt.Equal(*soft.InvalidAt) {
		t.Fatalf("reloaded invalid_at = %v, want %v", reloaded.Frontmatter.InvalidAt, soft.InvalidAt)
	}

	hard, err := store.DeleteNote("alice", note.RelPath, true)
	if err != nil {
		t.Fatalf("DeleteNote hard: %v", err)
	}
	if !hard.HardDeleted {
		t.Fatal("hard delete reported hard_deleted=false")
	}
	if hard.InvalidAt != nil {
		t.Fatalf("hard delete invalid_at = %v, want nil", hard.InvalidAt)
	}
	if _, err := store.ReadNote("alice", note.RelPath); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("ReadNote after hard delete error = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", filepath.FromSlash(note.RelPath))); !os.IsNotExist(err) {
		t.Fatalf("hard deleted file still exists: stat err = %v", err)
	}
}

func TestStoreUpdateAppendAndSupersedes(t *testing.T) {
	store, _ := newTestStore(t)
	note, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategoryProcedural,
		RelPath:  "procedural/routine.md",
		Title:    "Routine",
		Body:     "First step.",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	updated, err := store.UpdateNote("alice", note.RelPath, UpdateNoteRequest{
		Mode: "append",
		Body: ptr("Second step."),
	})
	if err != nil {
		t.Fatalf("UpdateNote append: %v", err)
	}
	if updated.Body != "First step.\nSecond step." {
		t.Fatalf("appended body = %q, want newline-separated steps", updated.Body)
	}
	if updated.Frontmatter.ID != note.Frontmatter.ID {
		t.Fatalf("id changed on update: %q -> %q", note.Frontmatter.ID, updated.Frontmatter.ID)
	}
	if updated.Frontmatter.CreatedAt.IsZero() || updated.Frontmatter.UpdatedAt.Before(note.Frontmatter.UpdatedAt) {
		t.Fatalf("timestamps invalid after update: %+v", updated.Frontmatter)
	}
	if _, err := store.UpdateNote("alice", note.RelPath, UpdateNoteRequest{Mode: "bogus"}); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidInput", err)
	}

	target, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/target.md",
		Title:    "Target",
		Body:     "target body",
	})
	if err != nil {
		t.Fatalf("CreateNote target: %v", err)
	}
	if _, err := store.UpdateNote("alice", note.RelPath, UpdateNoteRequest{
		Supersedes: []string{target.Frontmatter.ID},
	}); err != nil {
		t.Fatalf("UpdateNote supersedes: %v", err)
	}
	reloaded, err := store.ReadNote("alice", target.RelPath)
	if err != nil {
		t.Fatalf("ReadNote target: %v", err)
	}
	if reloaded.Frontmatter.InvalidAt == nil {
		t.Fatal("update supersedes did not stamp invalid_at")
	}
}

func TestStoreUpdateSupersedesAppendsAndDeduplicates(t *testing.T) {
	store, root := newTestStore(t)
	noteA, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/a.md",
		Title:    "A",
		Body:     "A body.",
	})
	if err != nil {
		t.Fatalf("CreateNote A: %v", err)
	}
	noteB, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/b.md",
		Title:    "B",
		Body:     "B body.",
	})
	if err != nil {
		t.Fatalf("CreateNote B: %v", err)
	}
	noteC, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/c.md",
		Title:    "C",
		Body:     "C body.",
	})
	if err != nil {
		t.Fatalf("CreateNote C: %v", err)
	}
	updated, err := store.UpdateNote("alice", noteA.RelPath, UpdateNoteRequest{
		Supersedes: []string{noteB.Frontmatter.ID},
	})
	if err != nil {
		t.Fatalf("UpdateNote supersedes B: %v", err)
	}
	if !reflect.DeepEqual(updated.Frontmatter.Supersedes, []string{noteB.Frontmatter.ID}) {
		t.Fatalf("supersedes after B = %v, want [%s]", updated.Frontmatter.Supersedes, noteB.Frontmatter.ID)
	}
	updated, err = store.UpdateNote("alice", noteA.RelPath, UpdateNoteRequest{
		Supersedes: []string{noteC.Frontmatter.ID, noteB.Frontmatter.ID, noteC.Frontmatter.ID},
	})
	if err != nil {
		t.Fatalf("UpdateNote supersedes C: %v", err)
	}
	wantSupersedes := []string{noteB.Frontmatter.ID, noteC.Frontmatter.ID}
	if !reflect.DeepEqual(updated.Frontmatter.Supersedes, wantSupersedes) {
		t.Fatalf("supersedes after C = %v, want %v", updated.Frontmatter.Supersedes, wantSupersedes)
	}

	soulPath := filepath.Join(root, "alice", "core", "SOUL.md")
	soulContent := "---\nid: " + soulID + "\ntitle: Soul\n---\n\nImmutable self.\n"
	writeRaw(t, soulPath, soulContent)
	if _, err := store.UpdateNote("alice", noteA.RelPath, UpdateNoteRequest{
		Supersedes: []string{soulID},
	}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Fatalf("UpdateNote supersedes SOUL error = %v, want ErrSoulReadOnly", err)
	}
	reloaded, err := store.ReadNote("alice", noteA.RelPath)
	if err != nil {
		t.Fatalf("ReadNote A: %v", err)
	}
	if !reflect.DeepEqual(reloaded.Frontmatter.Supersedes, wantSupersedes) {
		t.Fatalf("supersedes changed after failed SOUL update: %v, want %v", reloaded.Frontmatter.Supersedes, wantSupersedes)
	}
}

func TestStoreHardDeleteWithoutParsing(t *testing.T) {
	store, root := newTestStore(t)
	relPath := "procedural/corrupt.md"
	writeRaw(t, filepath.Join(root, "alice", filepath.FromSlash(relPath)),
		"---\nid: [broken\n---\n\nUnreadable body.\n")
	result, err := store.DeleteNote("alice", relPath, true)
	if err != nil {
		t.Fatalf("DeleteNote hard corrupt: %v", err)
	}
	if !result.HardDeleted || result.ID != "" || result.RelPath != relPath {
		t.Fatalf("hard delete result = %+v, want hard_deleted true id empty rel_path %s", result, relPath)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", filepath.FromSlash(relPath))); !os.IsNotExist(err) {
		t.Fatalf("corrupt file still exists after hard delete: %v", err)
	}
}

func TestStorePreservesExistingInvalidAt(t *testing.T) {
	store, root := newTestStore(t)
	wantInvalidAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	targetRel := "semantic/already-superseded.md"
	targetID := "01ARZ3NDEKTSV4RRFFQ69G5FAC"
	writeRaw(t, filepath.Join(root, "alice", filepath.FromSlash(targetRel)),
		"---\nid: "+targetID+"\ntitle: Old\ninvalid_at: 2026-01-02T03:04:05Z\n---\n\nOld body\n")
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    "semantic/replacement.md",
		Title:      "Replacement",
		Body:       "Replacement body.",
		Supersedes: []string{targetID},
	}); err != nil {
		t.Fatalf("CreateNote supersedes already invalid: %v", err)
	}
	reloaded, err := store.ReadNote("alice", targetRel)
	if err != nil {
		t.Fatalf("ReadNote superseded target: %v", err)
	}
	if reloaded.Frontmatter.InvalidAt == nil || !reloaded.Frontmatter.InvalidAt.Equal(wantInvalidAt) {
		t.Fatalf("superseded invalid_at = %v, want preserved %v", reloaded.Frontmatter.InvalidAt, wantInvalidAt)
	}

	softRel := "semantic/already-soft.md"
	softID := "01ARZ3NDEKTSV4RRFFQ69G5FAD"
	writeRaw(t, filepath.Join(root, "alice", filepath.FromSlash(softRel)),
		"---\nid: "+softID+"\ntitle: Old Soft\ninvalid_at: 2026-01-02T03:04:05Z\n---\n\nOld soft body\n")
	result, err := store.DeleteNote("alice", softRel, false)
	if err != nil {
		t.Fatalf("DeleteNote soft already invalid: %v", err)
	}
	if result.InvalidAt == nil || !result.InvalidAt.Equal(wantInvalidAt) {
		t.Fatalf("soft delete result invalid_at = %v, want preserved %v", result.InvalidAt, wantInvalidAt)
	}
	reloadedSoft, err := store.ReadNote("alice", softRel)
	if err != nil {
		t.Fatalf("ReadNote soft deleted: %v", err)
	}
	if reloadedSoft.Frontmatter.InvalidAt == nil || !reloadedSoft.Frontmatter.InvalidAt.Equal(wantInvalidAt) {
		t.Fatalf("soft delete invalid_at = %v, want preserved %v", reloadedSoft.Frontmatter.InvalidAt, wantInvalidAt)
	}
}

func TestStoreCreateAutoPathDisambiguatesSupersedesWithSameTitle(t *testing.T) {
	store, _ := newTestStore(t)
	first, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		Title:    "呼び方",
		Body:     "old name",
	})
	if err != nil {
		t.Fatalf("CreateNote first: %v", err)
	}
	second, err := store.CreateNote("alice", CreateNoteRequest{
		Category:   model.CategorySemantic,
		Title:      "呼び方",
		Body:       "new name",
		Supersedes: []string{first.Frontmatter.ID},
	})
	if err != nil {
		t.Fatalf("CreateNote second with same CJK title: %v", err)
	}
	if second.RelPath == first.RelPath {
		t.Fatalf("expected distinct rel_path, both got %q", second.RelPath)
	}
	reloaded, err := store.ReadNote("alice", first.RelPath)
	if err != nil {
		t.Fatalf("ReadNote first: %v", err)
	}
	if reloaded.Frontmatter.InvalidAt == nil {
		t.Fatal("first note was not invalidated by same-title supersede")
	}
}
