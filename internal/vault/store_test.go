package vault

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
	"gopkg.in/yaml.v3"

	"github.com/yw0nam/yui-memory/internal/model"
)

const soulID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.EnsureCharacter("alice"); err != nil {
		t.Fatalf("EnsureCharacter: %v", err)
	}
	return store, root
}

func ptr[T any](v T) *T {
	return &v
}

func writeRaw(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestNewStoreRejectsEmptyRoot(t *testing.T) {
	if _, err := NewStore(""); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("NewStore(\"\") error = %v, want ErrInvalidInput", err)
	}
}

func TestStoreCreateDefaultsAndValidation(t *testing.T) {
	store, _ := newTestStore(t)
	note, err := store.CreateNote("alice", CreateNoteRequest{
		Category:       model.CategorySemantic,
		RelPath:        "semantic/facts.md",
		Title:          "Facts",
		Body:           "Some facts.",
		Triggers:       []string{"  hello ", "", "hello", "ｈｅｌｌｏ"},
		ResolutionNote: "calmed down",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := ulid.Parse(note.Frontmatter.ID); err != nil {
		t.Fatalf("assigned id %q is not a ULID: %v", note.Frontmatter.ID, err)
	}
	if note.Frontmatter.CreatedAt.IsZero() || note.Frontmatter.UpdatedAt.IsZero() {
		t.Fatalf("timestamps not assigned: created=%v updated=%v", note.Frontmatter.CreatedAt, note.Frontmatter.UpdatedAt)
	}
	if note.Frontmatter.ValidAt == nil || note.Frontmatter.ValidAt.IsZero() {
		t.Fatalf("valid_at = %v, want auto-assigned timestamp", note.Frontmatter.ValidAt)
	}
	if note.Frontmatter.RecallPolicy != model.RecallPolicyNormal {
		t.Fatalf("recall_policy = %q, want normal", note.Frontmatter.RecallPolicy)
	}
	if note.Frontmatter.AffectResolved == nil || !*note.Frontmatter.AffectResolved {
		t.Fatalf("affect_resolved = %v, want true with resolution_note", note.Frontmatter.AffectResolved)
	}
	if !reflect.DeepEqual(note.Frontmatter.Triggers, []string{"hello"}) {
		t.Fatalf("triggers = %v, want [hello]", note.Frontmatter.Triggers)
	}

	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.Category("misc"),
		RelPath:  "misc/note.md",
		Title:    "Bad",
		Body:     "bad",
	}); !errors.Is(err, model.ErrInvalidCategory) {
		t.Fatalf("unknown category error = %v, want ErrInvalidCategory", err)
	}
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "episodic/mismatch.md",
		Title:    "Mismatch",
		Body:     "bad",
	}); !errors.Is(err, model.ErrInvalidCategory) {
		t.Fatalf("category/path mismatch error = %v, want ErrInvalidCategory", err)
	}
	if _, err := store.ReadNote("alice", "misc/note.md"); !errors.Is(err, model.ErrInvalidCategory) {
		t.Fatalf("ReadNote unknown category error = %v, want ErrInvalidCategory", err)
	}
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/facts.md",
		Title:    "Duplicate",
		Body:     "duplicate",
	}); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("duplicate create error = %v, want ErrConflict", err)
	}
}

func TestStoreReadByIDAndTriggers(t *testing.T) {
	store, _ := newTestStore(t)
	note, err := store.CreateNote("alice", CreateNoteRequest{
		Category:     model.CategoryProcedural,
		RelPath:      "procedural/comfort.md",
		Title:        "Comfort",
		Body:         "Pat head.",
		RecallPolicy: model.RecallPolicyScopedImplicit,
		Triggers:     []string{"  tired ", "ｓａｄ"},
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	byID, err := store.ReadNoteByID("alice", note.Frontmatter.ID)
	if err != nil {
		t.Fatalf("ReadNoteByID: %v", err)
	}
	if byID.RelPath != note.RelPath {
		t.Fatalf("ReadNoteByID rel_path = %q, want %q", byID.RelPath, note.RelPath)
	}
	if !reflect.DeepEqual(byID.Frontmatter.Triggers, []string{"tired", "sad"}) {
		t.Fatalf("triggers = %v, want [tired sad]", byID.Frontmatter.Triggers)
	}
	if byID.Frontmatter.RecallPolicy != model.RecallPolicyScopedImplicit {
		t.Fatalf("recall_policy = %q, want scoped_implicit", byID.Frontmatter.RecallPolicy)
	}
	if _, err := store.ReadNoteByID("alice", "01ARZ3NDEKTSV4RRFFQ69G5FAW"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("ReadNoteByID missing error = %v, want ErrNotFound", err)
	}
}

func TestStoreNoTempFilesAfterWrites(t *testing.T) {
	store, root := newTestStore(t)
	note, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/temp-check.md",
		Title:    "Temp",
		Body:     "body",
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if _, err := store.UpdateNote("alice", note.RelPath, UpdateNoteRequest{Title: ptr("Updated")}); err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}
	if _, err := store.DeleteNote("alice", note.RelPath, false); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	var found []string
	err = filepath.WalkDir(filepath.Join(root, "alice"), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if strings.HasPrefix(entry.Name(), ".yui-tmp-") {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
	if len(found) != 0 {
		t.Fatalf("leftover temp files: %v", found)
	}
}

func TestStoreTimestampsUTC(t *testing.T) {
	store, _ := newTestStore(t)
	now := time.Now().UTC()
	note, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategoryProspective,
		RelPath:  "prospective/promise.md",
		Title:    "Promise",
		Body:     "Remember this.",
		DueAt:    &now,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if note.Frontmatter.Status != model.ProspectiveStatusOpen {
		t.Fatalf("prospective default status = %q, want open", note.Frontmatter.Status)
	}
	if note.Frontmatter.DueAt == nil || !note.Frontmatter.DueAt.Equal(now) {
		t.Fatalf("due_at = %v, want %v", note.Frontmatter.DueAt, now)
	}
}

func TestStoreDuplicateIDGuard(t *testing.T) {
	store, root := newTestStore(t)
	const duplicateID = "01ARZ3NDEKTSV4RRFFQ69G5FAY"
	first, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/first.md",
		ID:       duplicateID,
		Title:    "First",
		Body:     "First body.",
	})
	if err != nil {
		t.Fatalf("CreateNote first: %v", err)
	}
	if first.Frontmatter.ID != duplicateID {
		t.Fatalf("first id = %q, want %q", first.Frontmatter.ID, duplicateID)
	}
	_, err = store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/second.md",
		ID:       duplicateID,
		Title:    "Second",
		Body:     "Second body.",
	})
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("duplicate ID create error = %v, want ErrConflict", err)
	}
	if _, err := os.Stat(filepath.Join(root, "alice", "semantic", "second.md")); !os.IsNotExist(err) {
		t.Fatalf("duplicate ID second note exists: stat err = %v", err)
	}
}

func TestStoreVirtualFallbackIDOnWrite(t *testing.T) {
	store, root := newTestStore(t)
	relPath := "semantic/plain.md"
	writeRaw(t, filepath.Join(root, "alice", filepath.FromSlash(relPath)), "# Plain\n\nBody.\n")
	read, err := store.ReadNote("alice", relPath)
	if err != nil {
		t.Fatalf("ReadNote plain: %v", err)
	}
	if read.Frontmatter.ID != "path:"+relPath {
		t.Fatalf("read fallback id = %q, want path:%s", read.Frontmatter.ID, relPath)
	}
	updated, err := store.UpdateNote("alice", relPath, UpdateNoteRequest{
		Title: ptr("Plain Updated"),
	})
	if err != nil {
		t.Fatalf("UpdateNote plain: %v", err)
	}
	if strings.HasPrefix(updated.Frontmatter.ID, "path:") {
		t.Fatalf("updated id = %q, want fresh ULID", updated.Frontmatter.ID)
	}
	if _, err := ulid.Parse(updated.Frontmatter.ID); err != nil {
		t.Fatalf("updated id %q is not a ULID: %v", updated.Frontmatter.ID, err)
	}
	content, err := os.ReadFile(filepath.Join(root, "alice", filepath.FromSlash(relPath)))
	if err != nil {
		t.Fatalf("read updated plain: %v", err)
	}
	var stored struct {
		ID string `yaml:"id"`
	}
	if err := yaml.Unmarshal([]byte(extractFrontmatter(t, string(content))), &stored); err != nil {
		t.Fatalf("unmarshal updated plain: %v", err)
	}
	if stored.ID != updated.Frontmatter.ID || strings.HasPrefix(stored.ID, "path:") {
		t.Fatalf("stored id = %q, want %q without path: prefix", stored.ID, updated.Frontmatter.ID)
	}
	second, err := store.UpdateNote("alice", relPath, UpdateNoteRequest{
		Title: ptr("Plain Updated Again"),
	})
	if err != nil {
		t.Fatalf("UpdateNote plain second: %v", err)
	}
	if second.Frontmatter.ID != updated.Frontmatter.ID {
		t.Fatalf("second update id = %q, want stable %q", second.Frontmatter.ID, updated.Frontmatter.ID)
	}

	missingIDRel := "semantic/no-id.md"
	writeRaw(t, filepath.Join(root, "alice", filepath.FromSlash(missingIDRel)),
		"---\ntitle: No ID\n---\n\nBody.\n")
	missingRead, err := store.ReadNote("alice", missingIDRel)
	if err != nil {
		t.Fatalf("ReadNote missing id: %v", err)
	}
	if missingRead.Frontmatter.ID != "path:"+missingIDRel {
		t.Fatalf("missing id fallback = %q, want path:%s", missingRead.Frontmatter.ID, missingIDRel)
	}
	missingUpdated, err := store.UpdateNote("alice", missingIDRel, UpdateNoteRequest{
		Tags: []string{"tagged"},
	})
	if err != nil {
		t.Fatalf("UpdateNote missing id: %v", err)
	}
	if _, err := ulid.Parse(missingUpdated.Frontmatter.ID); err != nil {
		t.Fatalf("missing-id update assigned %q, want ULID: %v", missingUpdated.Frontmatter.ID, err)
	}
}

func TestStoreListNotesIgnoresDotPathsAndCleansTemps(t *testing.T) {
	store, root := newTestStore(t)
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/zeta.md",
		Title:    "Zeta",
		Body:     "zeta body",
	}); err != nil {
		t.Fatalf("CreateNote zeta: %v", err)
	}
	if _, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategoryEpisodic,
		RelPath:  "episodic/alpha.md",
		Title:    "Alpha",
		Body:     "alpha body",
	}); err != nil {
		t.Fatalf("CreateNote alpha: %v", err)
	}
	if _, err := store.SetWatermark("alice", model.Watermark{Source: "hermes", Cursor: "1"}); err != nil {
		t.Fatalf("SetWatermark: %v", err)
	}

	charRoot := filepath.Join(root, "alice")
	writeRaw(t, filepath.Join(charRoot, ".git", "notes.md"), "# git note")
	writeRaw(t, filepath.Join(charRoot, ".git", ".yui-tmp-keep"), "do not touch")
	writeRaw(t, filepath.Join(charRoot, ".obsidian", "workspace.md"), "# obsidian")
	writeRaw(t, filepath.Join(charRoot, ".yui-tmp-stale"), "stale")
	writeRaw(t, filepath.Join(charRoot, "semantic", ".yui-tmp-nested.md"), "stale nested")

	if err := store.EnsureCharacter("alice"); err != nil {
		t.Fatalf("EnsureCharacter cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(charRoot, ".yui-tmp-stale")); !os.IsNotExist(err) {
		t.Fatalf("root temp file not cleaned: stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(charRoot, "semantic", ".yui-tmp-nested.md")); !os.IsNotExist(err) {
		t.Fatalf("nested temp file not cleaned: stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(charRoot, ".git", ".yui-tmp-keep")); err != nil {
		t.Fatalf(".git temp file was touched: %v", err)
	}

	notes, err := store.ListNotes("alice")
	if err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	gotPaths := make([]string, len(notes))
	for i, note := range notes {
		gotPaths[i] = note.RelPath
	}
	wantPaths := []string{"episodic/alpha.md", "semantic/zeta.md"}
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Fatalf("ListNotes paths = %v, want %v", gotPaths, wantPaths)
	}
	if notes[0].Category != model.CategoryEpisodic || notes[1].Category != model.CategorySemantic {
		t.Fatalf("ListNotes categories = %v, %v", notes[0].Category, notes[1].Category)
	}
}

func extractFrontmatter(t *testing.T, content string) string {
	t.Helper()
	if !strings.HasPrefix(content, "---\n") {
		t.Fatalf("content missing opening frontmatter delimiter:\n%s", content)
	}
	rest := content[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		t.Fatalf("content missing closing frontmatter delimiter:\n%s", content)
	}
	return rest[:end]
}

func fileInfoModTime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.ModTime()
}
