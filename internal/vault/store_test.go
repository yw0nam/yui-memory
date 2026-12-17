package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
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

func TestStorePreservesUnknownFrontmatter(t *testing.T) {
	store, root := newTestStore(t)
	raw := `---
id: ` + soulID + `
title: Old Title
tags:
  - sea
aliases:
  - salt
  - tide
cssclasses:
  - wide
  - muted
custom:
  level: 3
  nested:
    - one
    - two
created_at: 2026-01-01T00:00:00Z
updated_at: 2026-01-01T00:00:00Z
recall_policy: normal
---

Old body.
`
	relPath := "semantic/entities/sea.md"
	absPath := filepath.Join(root, "alice", filepath.FromSlash(relPath))
	writeRaw(t, absPath, raw)

	updated, err := store.UpdateNote("alice", relPath, UpdateNoteRequest{
		Title: ptr("New Title"),
		Body:  ptr("New body."),
	})
	if err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}
	if updated.Frontmatter.Title != "New Title" {
		t.Fatalf("returned title = %q, want New Title", updated.Frontmatter.Title)
	}

	content, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("read updated file: %v", err)
	}
	frontmatter := extractFrontmatter(t, string(content))
	var decoded struct {
		ID         string   `yaml:"id"`
		Title      string   `yaml:"title"`
		Tags       []string `yaml:"tags"`
		Aliases    []string `yaml:"aliases"`
		CSSClasses []string `yaml:"cssclasses"`
		Custom     struct {
			Level  int      `yaml:"level"`
			Nested []string `yaml:"nested"`
		} `yaml:"custom"`
	}
	if err := yaml.Unmarshal([]byte(frontmatter), &decoded); err != nil {
		t.Fatalf("unmarshal updated frontmatter: %v\n%s", err, frontmatter)
	}
	if decoded.ID != soulID {
		t.Errorf("id = %q, want %q", decoded.ID, soulID)
	}
	if decoded.Title != "New Title" {
		t.Errorf("title = %q, want New Title", decoded.Title)
	}
	if !reflect.DeepEqual(decoded.Tags, []string{"sea"}) {
		t.Errorf("tags = %v, want [sea]", decoded.Tags)
	}
	if !reflect.DeepEqual(decoded.Aliases, []string{"salt", "tide"}) {
		t.Errorf("aliases = %v, want [salt tide]", decoded.Aliases)
	}
	if !reflect.DeepEqual(decoded.CSSClasses, []string{"wide", "muted"}) {
		t.Errorf("cssclasses = %v, want [wide muted]", decoded.CSSClasses)
	}
	if decoded.Custom.Level != 3 || !reflect.DeepEqual(decoded.Custom.Nested, []string{"one", "two"}) {
		t.Errorf("custom = %+v, want level 3 nested [one two]", decoded.Custom)
	}
	contentStr := string(content)
	if !strings.Contains(contentStr, "aliases:\n  - salt\n  - tide\n") {
		t.Errorf("updated file did not preserve literal aliases YAML:\n%s", contentStr)
	}
	if !strings.Contains(contentStr, "cssclasses:\n  - wide\n  - muted\n") {
		t.Errorf("updated file did not preserve literal cssclasses YAML:\n%s", contentStr)
	}
	if !strings.Contains(contentStr, "New body.") {
		t.Errorf("updated file missing new body:\n%s", contentStr)
	}
}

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

func TestStoreWatermarks(t *testing.T) {
	store, root := newTestStore(t)
	if _, err := store.GetWatermark("alice", "hermes"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("GetWatermark missing error = %v, want ErrNotFound", err)
	}

	first, err := store.SetWatermark("alice", model.Watermark{
		Source:     "hermes",
		Cursor:     "turn-10",
		LastTurnID: "t-abc",
	})
	if err != nil {
		t.Fatalf("SetWatermark hermes: %v", err)
	}
	if first.UpdatedAt.IsZero() {
		t.Fatal("SetWatermark did not assign updated_at")
	}
	if _, err := store.SetWatermark("alice", model.Watermark{
		Source:     "openclaw",
		Cursor:     "turn-20",
		LastTurnID: "t-xyz",
	}); err != nil {
		t.Fatalf("SetWatermark openclaw: %v", err)
	}

	hermes, err := store.GetWatermark("alice", "hermes")
	if err != nil {
		t.Fatalf("GetWatermark hermes: %v", err)
	}
	if hermes.Cursor != "turn-10" || hermes.LastTurnID != "t-abc" || hermes.Source != "hermes" {
		t.Fatalf("hermes watermark = %+v, want cursor turn-10 last_turn_id t-abc", hermes)
	}
	openclaw, err := store.GetWatermark("alice", "openclaw")
	if err != nil {
		t.Fatalf("GetWatermark openclaw: %v", err)
	}
	if openclaw.Cursor != "turn-20" || openclaw.LastTurnID != "t-xyz" {
		t.Fatalf("openclaw watermark = %+v, want cursor turn-20 last_turn_id t-xyz", openclaw)
	}

	statePath := filepath.Join(root, "alice", ".yui-state.json")
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read .yui-state.json: %v", err)
	}
	var state map[string]model.Watermark
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("unmarshal .yui-state.json: %v", err)
	}
	if len(state) != 2 {
		t.Fatalf("watermark entries = %d, want 2", len(state))
	}
	if state["hermes"].Cursor != "turn-10" || state["openclaw"].Cursor != "turn-20" {
		t.Fatalf("state = %+v, want both sources keyed by source", state)
	}
	if _, err := store.SetWatermark("alice", model.Watermark{Source: "hermes", Cursor: "turn-11"}); err != nil {
		t.Fatalf("SetWatermark update hermes: %v", err)
	}
	if err := store.EnsureCharacter("bob"); err != nil {
		t.Fatalf("EnsureCharacter bob: %v", err)
	}
	if _, err := store.GetWatermark("bob", "hermes"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("cross-character watermark error = %v, want ErrNotFound", err)
	}
	if _, err := store.GetWatermark("alice", "openclaw"); err != nil {
		t.Fatalf("openclaw watermark lost after update: %v", err)
	}
	if matches, err := filepath.Glob(filepath.Join(root, "alice", ".yui-tmp-*")); err != nil || len(matches) != 0 {
		t.Fatalf("stale temp files after watermark write: %v (err %v)", matches, err)
	}
}

func TestStoreHandAuthoredMarkdown(t *testing.T) {
	store, root := newTestStore(t)
	raw := "# Memories of the sea\n\nSee [[semantic/user|the user]] and [[procedural/comfort#steps]].\n"
	relPath := "episodic/2026/12/2026-12-17_sea.md"
	absPath := filepath.Join(root, "alice", filepath.FromSlash(relPath))
	writeRaw(t, absPath, raw)

	note, err := store.ReadNote("alice", relPath)
	if err != nil {
		t.Fatalf("ReadNote: %v", err)
	}
	if note.Frontmatter.ID != "path:"+relPath {
		t.Fatalf("fallback id = %q, want path:%s", note.Frontmatter.ID, relPath)
	}
	if note.Frontmatter.Title != "Memories of the sea" {
		t.Fatalf("fallback title = %q, want Memories of the sea", note.Frontmatter.Title)
	}
	if note.Frontmatter.RecallPolicy != model.RecallPolicyNormal {
		t.Fatalf("fallback recall_policy = %q, want normal", note.Frontmatter.RecallPolicy)
	}
	if note.Category != model.CategoryEpisodic {
		t.Fatalf("category = %q, want episodic", note.Category)
	}
	if note.Body != raw {
		t.Fatalf("body = %q, want raw markdown preserved", note.Body)
	}
	sum := sha256.Sum256([]byte(raw))
	if note.ContentHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("content_hash = %q, want %q", note.ContentHash, hex.EncodeToString(sum[:]))
	}
	if note.SizeBytes != int64(len(raw)) {
		t.Fatalf("size_bytes = %d, want %d", note.SizeBytes, len(raw))
	}
	if !note.ModTime.Equal(fileInfoModTime(t, absPath)) {
		t.Fatalf("mod_time = %v, want %v", note.ModTime, fileInfoModTime(t, absPath))
	}

	// Listing a hand-authored note must also leave the file untouched.
	if _, err := store.ListNotes("alice"); err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	after, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("read raw after: %v", err)
	}
	if string(after) != raw {
		t.Fatalf("hand-authored note mutated on read:\n%s", after)
	}

	noHeadingRel := "semantic/quiet-notes.md"
	writeRaw(t, filepath.Join(root, "alice", filepath.FromSlash(noHeadingRel)), "Just plain notes.")
	noHeading, err := store.ReadNote("alice", noHeadingRel)
	if err != nil {
		t.Fatalf("ReadNote no heading: %v", err)
	}
	if noHeading.Frontmatter.Title != "quiet-notes" {
		t.Fatalf("filename fallback title = %q, want quiet-notes", noHeading.Frontmatter.Title)
	}
}

func TestStoreExtractsWikilinks(t *testing.T) {
	store, _ := newTestStore(t)
	body := "Links: [[semantic/user]], [[semantic/user|User]], [[procedural/comfort#steps]], [[procedural/comfort#steps|Comfort]]."
	note, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/links.md",
		Title:    "Links",
		Body:     body,
	})
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	want := []model.Wikilink{
		{Raw: "[[semantic/user]]", Target: "semantic/user"},
		{Raw: "[[semantic/user|User]]", Target: "semantic/user", Alias: "User"},
		{Raw: "[[procedural/comfort#steps]]", Target: "procedural/comfort", Heading: "steps"},
		{Raw: "[[procedural/comfort#steps|Comfort]]", Target: "procedural/comfort", Heading: "steps", Alias: "Comfort"},
	}
	if !reflect.DeepEqual(note.Wikilinks, want) {
		t.Fatalf("wikilinks = %#v, want %#v", note.Wikilinks, want)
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

func TestStoreResilientObsidianParsing(t *testing.T) {
	store, root := newTestStore(t)
	valid, err := store.CreateNote("alice", CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/valid.md",
		Title:    "Valid",
		Body:     "Valid body.",
	})
	if err != nil {
		t.Fatalf("CreateNote valid: %v", err)
	}

	charRoot := filepath.Join(root, "alice")
	writeRaw(t, filepath.Join(charRoot, "semantic", "bad.md"),
		"---\nid: [unclosed\ntitle: Broken\n---\n\nBroken body\n")
	writeRaw(t, filepath.Join(charRoot, "semantic", "scalar.md"),
		"---\nid: 01ARZ3NDEKTSV4RRFFQ69G5FAA\ntitle: Scalar\ntags: sea\n---\n\nScalar body\n")
	rulesRaw := "---\n\n# Horizontal Rules\n\nSome prose.\n\n---\n\nTail\n"
	writeRaw(t, filepath.Join(charRoot, "semantic", "rules.md"), rulesRaw)
	writeRaw(t, filepath.Join(charRoot, "semantic", "bom.md"),
		"\ufeff---\nid: 01ARZ3NDEKTSV4RRFFQ69G5FAB\ntitle: BOM Note\ntags:\n  - bom\n---\n\nBOM body\n")

	notes, err := store.ListNotes("alice")
	if err != nil {
		t.Fatalf("ListNotes with malformed sibling: %v", err)
	}
	byPath := make(map[string]model.Note, len(notes))
	for _, note := range notes {
		byPath[note.RelPath] = note
	}
	if _, ok := byPath["semantic/bad.md"]; ok {
		t.Fatal("malformed YAML note was listed instead of skipped")
	}
	if _, ok := byPath["semantic/valid.md"]; !ok {
		t.Fatalf("valid note missing from ListNotes: %v", byPath)
	}
	scalar, ok := byPath["semantic/scalar.md"]
	if !ok {
		t.Fatal("scalar tags note missing from ListNotes")
	}
	if !reflect.DeepEqual(scalar.Frontmatter.Tags, []string{"sea"}) {
		t.Fatalf("scalar tags = %v, want [sea]", scalar.Frontmatter.Tags)
	}
	rules, ok := byPath["semantic/rules.md"]
	if !ok {
		t.Fatal("horizontal rules note missing from ListNotes")
	}
	if rules.Frontmatter.ID != "path:semantic/rules.md" || rules.Frontmatter.Title != "Horizontal Rules" {
		t.Fatalf("rules fallback = id %q title %q", rules.Frontmatter.ID, rules.Frontmatter.Title)
	}
	if rules.Body != rulesRaw {
		t.Fatalf("rules body = %q, want full raw content %q", rules.Body, rulesRaw)
	}
	bom, ok := byPath["semantic/bom.md"]
	if !ok {
		t.Fatal("BOM note missing from ListNotes")
	}
	if bom.Frontmatter.ID != "01ARZ3NDEKTSV4RRFFQ69G5FAB" || bom.Frontmatter.Title != "BOM Note" {
		t.Fatalf("BOM frontmatter = id %q title %q", bom.Frontmatter.ID, bom.Frontmatter.Title)
	}
	if !reflect.DeepEqual(bom.Frontmatter.Tags, []string{"bom"}) || bom.Body != "\nBOM body\n" {
		t.Fatalf("BOM note = tags %v body %q", bom.Frontmatter.Tags, bom.Body)
	}

	byID, err := store.ReadNoteByID("alice", valid.Frontmatter.ID)
	if err != nil {
		t.Fatalf("ReadNoteByID with malformed sibling: %v", err)
	}
	if byID.RelPath != "semantic/valid.md" {
		t.Fatalf("ReadNoteByID rel_path = %q, want semantic/valid.md", byID.RelPath)
	}
	if _, err := store.ReadNoteByID("alice", "01ARZ3NDEKTSV4RRFFQ69G5FAA"); err != nil {
		t.Fatalf("ReadNoteByID scalar-tags note: %v", err)
	}

	replacement, err := store.CreateNote("alice", CreateNoteRequest{
		Category:   model.CategorySemantic,
		RelPath:    "semantic/replacement.md",
		Title:      "Replacement",
		Body:       "Replacement body.",
		Supersedes: []string{valid.Frontmatter.ID},
	})
	if err != nil {
		t.Fatalf("CreateNote supersedes with malformed sibling: %v", err)
	}
	if replacement.RelPath != "semantic/replacement.md" {
		t.Fatalf("replacement rel_path = %q", replacement.RelPath)
	}
	reloaded, err := store.ReadNote("alice", "semantic/valid.md")
	if err != nil {
		t.Fatalf("ReadNote superseded target: %v", err)
	}
	if reloaded.Frontmatter.InvalidAt == nil {
		t.Fatal("superseded target invalid_at is nil")
	}
}

func TestStoreConcurrentWatermarks(t *testing.T) {
	store, _ := newTestStore(t)
	sources := []string{"hermes", "openclaw", "dream"}
	const rounds = 8
	for round := 0; round < rounds; round++ {
		character := fmt.Sprintf("concurrent%d", round)
		if err := store.EnsureCharacter(character); err != nil {
			t.Fatalf("EnsureCharacter %s: %v", character, err)
		}
		start := make(chan struct{})
		errs := make(chan error, len(sources))
		var wg sync.WaitGroup
		for _, source := range sources {
			wg.Add(1)
			go func(src string) {
				defer wg.Done()
				<-start
				_, err := store.SetWatermark(character, model.Watermark{
					Source:     src,
					Cursor:     "cursor-" + src,
					LastTurnID: "turn-" + src,
				})
				if err != nil {
					errs <- err
				}
			}(source)
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d SetWatermark: %v", round, err)
		}
		for _, source := range sources {
			watermark, err := store.GetWatermark(character, source)
			if err != nil {
				t.Fatalf("round %d GetWatermark(%s): %v", round, source, err)
			}
			if watermark.Cursor != "cursor-"+source || watermark.LastTurnID != "turn-"+source {
				t.Fatalf("round %d watermark %s = %+v, want cursor-%s turn-%s", round, source, watermark, source, source)
			}
		}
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
