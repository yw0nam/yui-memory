package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yw0nam/yui-memory/internal/model"
)

func TestStoreRejectsPathEscape(t *testing.T) {
	store, root := newTestStore(t)
	if err := store.EnsureCharacter("bob"); err != nil {
		t.Fatalf("EnsureCharacter bob: %v", err)
	}
	_, err := store.CreateNote("bob", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/secret.md",
		Title:    "Secret",
		Body:     "other character secret",
	})
	if err != nil {
		t.Fatalf("CreateNote bob: %v", err)
	}
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/own.md",
		Title:    "Own",
		Body:     "own body",
	}); err != nil {
		t.Fatalf("CreateNote alice: %v", err)
	}

	if err := store.EnsureCharacter("../bob"); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("EnsureCharacter traversal error = %v, want ErrInvalidInput", err)
	}

	for _, relPath := range []string{
		"../../bob/semantic/secret.md",
		"../bob/semantic/secret.md",
		"semantic/../../bob/semantic/secret.md",
		"/etc/passwd",
	} {
		if _, err := store.ReadNote("alice", relPath); !errors.Is(err, model.ErrPathEscape) {
			t.Errorf("ReadNote(%q) error = %v, want ErrPathEscape", relPath, err)
		}
	}

	symlinkFile := filepath.Join(root, "alice", "semantic", "link.md")
	if err := os.Symlink(filepath.Join(root, "bob", "semantic", "secret.md"), symlinkFile); err != nil {
		t.Fatalf("symlink file: %v", err)
	}
	if _, err := store.ReadNote("alice", "semantic/link.md"); !errors.Is(err, model.ErrPathEscape) {
		t.Fatalf("ReadNote symlink file error = %v, want ErrPathEscape", err)
	}
	if _, err := store.UpdateNote("alice", "semantic/link.md", UpdateNoteRequest{
		Title: ptr("Pwned"),
	}); !errors.Is(err, model.ErrPathEscape) {
		t.Fatalf("UpdateNote symlink file error = %v, want ErrPathEscape", err)
	}

	symlinkDir := filepath.Join(root, "alice", "semantic", "escape")
	if err := os.Symlink(filepath.Join(root, "bob", "semantic"), symlinkDir); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	if _, err := store.ReadNote("alice", "semantic/escape/secret.md"); !errors.Is(err, model.ErrPathEscape) {
		t.Fatalf("ReadNote symlink dir error = %v, want ErrPathEscape", err)
	}
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/escape/pwned.md",
		Title:    "Pwned",
		Body:     "escaped",
	}); !errors.Is(err, model.ErrPathEscape) {
		t.Fatalf("CreateNote symlink dir error = %v, want ErrPathEscape", err)
	}
	if _, err := os.Stat(filepath.Join(root, "bob", "semantic", "pwned.md")); !os.IsNotExist(err) {
		t.Fatalf("escaped file exists outside character root: stat err = %v", err)
	}
}

func TestStoreSoulReadOnly(t *testing.T) {
	store, root := newTestStore(t)
	soulRel := "core/SOUL.md"
	soulPath := filepath.Join(root, "alice", filepath.FromSlash(soulRel))
	soulContent := "---\nid: " + soulID + "\ntitle: Soul\n---\n\nImmutable self.\n"
	writeRaw(t, soulPath, soulContent)

	for _, relPath := range []string{"core/SOUL.md", "./core/SOUL.md", `core\SOUL.md`} {
		if _, err := store.CreateNote("alice", CreateNoteRequest{
			Category: model.CategoryCore,
			RelPath:  relPath,
			Title:    "New Soul",
			Body:     "overwrite",
		}); !errors.Is(err, model.ErrSoulReadOnly) {
			t.Errorf("CreateNote(%q) error = %v, want ErrSoulReadOnly", relPath, err)
		}
		if _, err := store.UpdateNote("alice", relPath, UpdateNoteRequest{
			Title: ptr("Changed"),
		}); !errors.Is(err, model.ErrSoulReadOnly) {
			t.Errorf("UpdateNote(%q) error = %v, want ErrSoulReadOnly", relPath, err)
		}
		if _, err := store.DeleteNote("alice", relPath, false); !errors.Is(err, model.ErrSoulReadOnly) {
			t.Errorf("DeleteNote soft(%q) error = %v, want ErrSoulReadOnly", relPath, err)
		}
		if _, err := store.DeleteNote("alice", relPath, true); !errors.Is(err, model.ErrSoulReadOnly) {
			t.Errorf("DeleteNote hard(%q) error = %v, want ErrSoulReadOnly", relPath, err)
		}
	}
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategoryCore,
		Slug:     "SOUL",
		Title:    "New Soul",
		Body:     "overwrite",
	}); !errors.Is(err, model.ErrSoulReadOnly) {
		t.Fatalf("CreateNote slug SOUL error = %v, want ErrSoulReadOnly", err)
	}

	_, err := store.CreateNote("alice", CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    "semantic/replacement.md",
		Title:      "Replacement",
		Body:       "new fact",
		Supersedes: []string{soulID},
	})
	if !errors.Is(err, model.ErrSoulReadOnly) {
		t.Fatalf("CreateNote supersedes SOUL error = %v, want ErrSoulReadOnly", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", "semantic", "replacement.md")); !os.IsNotExist(err) {
		t.Fatalf("replacement note written despite SOUL supersedes refusal: stat err = %v", err)
	}

	got, err := os.ReadFile(soulPath)
	if err != nil {
		t.Fatalf("read SOUL: %v", err)
	}
	if string(got) != soulContent {
		t.Fatalf("SOUL content mutated:\n%s", got)
	}
}

func TestStoreRejectsReservedSegmentsOnWrite(t *testing.T) {
	store, _ := newTestStore(t)
	reservedPaths := []string{
		"semantic/.git/note.md",
		"semantic/.obsidian/note.md",
		"semantic/.yui-tmp-abc.md",
		"semantic/.yui-tmp-abc",
	}
	for _, relPath := range reservedPaths {
		if _, err := store.CreateNote("alice", CreateNoteRequest{
			Category: model.CategorySemantic,
			RelPath:  relPath,
			Title:    "Reserved",
			Body:     "Reserved body.",
		}); !errors.Is(err, model.ErrInvalidInput) {
			t.Errorf("CreateNote(%q) error = %v, want ErrInvalidInput", relPath, err)
		}
	}
	existing, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/ok.md",
		Title:    "OK",
		Body:     "OK body.",
	})
	if err != nil {
		t.Fatalf("CreateNote ok: %v", err)
	}
	for _, relPath := range reservedPaths {
		if _, err := store.UpdateNote("alice", existing.RelPath, UpdateNoteRequest{
			Title: ptr("Renamed"),
		}); err != nil {
			t.Fatalf("sanity UpdateNote ok: %v", err)
		}
		if _, err := store.UpdateNote("alice", relPath, UpdateNoteRequest{
			Title: ptr("Reserved"),
		}); !errors.Is(err, model.ErrInvalidInput) {
			t.Errorf("UpdateNote(%q) error = %v, want ErrInvalidInput", relPath, err)
		}
	}
}
