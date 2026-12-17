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

	"gopkg.in/yaml.v3"

	"github.com/yw0nam/yui-memory/internal/model"
)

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
