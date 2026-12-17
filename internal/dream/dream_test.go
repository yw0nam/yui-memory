package dream

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/vault"
)

func newTestRunner(t *testing.T, now time.Time) (*Runner, *vault.Store) {
	t.Helper()
	v, err := vault.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("vault.NewStore: %v", err)
	}
	r := NewRunner(v)
	r.now = func() time.Time { return now }
	return r, v
}

func TestRunCountsStaleDuplicatesAndIsIdempotent(t *testing.T) {
	fixed := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	r, v := newTestRunner(t, fixed)
	ctx := context.Background()
	if err := v.EnsureCharacter("alice"); err != nil {
		t.Fatalf("EnsureCharacter: %v", err)
	}

	for _, rel := range []string{"semantic/tea-a.md", "semantic/tea-b.md"} {
		if _, err := v.CreateNote("alice", vault.CreateNoteRequest{
			Category: model.CategorySemantic,
			RelPath:  rel,
			Title:    "Tea Preference",
			Body:     "likes jasmine tea",
		}); err != nil {
			t.Fatalf("CreateNote(%s): %v", rel, err)
		}
	}
	stale, err := v.CreateNote("alice", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/stale.md",
		Title:    "Old Address",
		Body:     "old address",
	})
	if err != nil {
		t.Fatalf("CreateNote(stale): %v", err)
	}
	if _, err := v.DeleteNote("alice", stale.RelPath, false); err != nil {
		t.Fatalf("DeleteNote(stale): %v", err)
	}
	overdue := fixed.Add(-time.Hour)
	if _, err := v.CreateNote("alice", vault.CreateNoteRequest{
		Category: model.CategoryProspective,
		RelPath:  "prospective/call.md",
		Title:    "Call",
		Body:     "call mom",
		DueAt:    &overdue,
		Status:   model.ProspectiveStatusOpen,
	}); err != nil {
		t.Fatalf("CreateNote(overdue): %v", err)
	}
	future := fixed.Add(24 * time.Hour)
	if _, err := v.CreateNote("alice", vault.CreateNoteRequest{
		Category: model.CategoryProspective,
		RelPath:  "prospective/anniversary.md",
		Title:    "Anniversary",
		Body:     "anniversary soon",
		DueAt:    &future,
		Status:   model.ProspectiveStatusOpen,
	}); err != nil {
		t.Fatalf("CreateNote(future): %v", err)
	}

	report, err := r.Run(ctx, "alice")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if report.Character != "alice" {
		t.Errorf("Character = %q, want alice", report.Character)
	}
	if report.DreamRelPath != "dreams/2026-12-17.md" {
		t.Errorf("DreamRelPath = %q, want dreams/2026-12-17.md", report.DreamRelPath)
	}
	if report.ScannedNotes != 5 {
		t.Errorf("ScannedNotes = %d, want 5", report.ScannedNotes)
	}
	if report.StaleCount != 2 {
		t.Errorf("StaleCount = %d, want 2", report.StaleCount)
	}
	if report.DuplicateGroups != 1 {
		t.Errorf("DuplicateGroups = %d, want 1", report.DuplicateGroups)
	}
	if report.Watermark.Source != "dream" {
		t.Errorf("Watermark.Source = %q, want dream", report.Watermark.Source)
	}
	if report.Watermark.Cursor != "2026-12-17T10:00:00Z" {
		t.Errorf("Watermark.Cursor = %q, want 2026-12-17T10:00:00Z", report.Watermark.Cursor)
	}
	if !report.Watermark.UpdatedAt.Equal(fixed) {
		t.Errorf("Watermark.UpdatedAt = %v, want %v", report.Watermark.UpdatedAt, fixed)
	}
	if !report.RanAt.Equal(fixed) {
		t.Errorf("RanAt = %v, want %v", report.RanAt, fixed)
	}

	note, err := v.ReadNote("alice", "dreams/2026-12-17.md")
	if err != nil {
		t.Fatalf("ReadNote(dream): %v", err)
	}
	if note.Category != model.CategoryDreams {
		t.Errorf("dream note Category = %q, want dreams", note.Category)
	}
	if note.Frontmatter.Title != "Dream 2026-12-17" {
		t.Errorf("dream note Title = %q, want Dream 2026-12-17", note.Frontmatter.Title)
	}
	for _, want := range []string{
		"Scanned notes: 5",
		"Stale notes: 2",
		"Duplicate groups: 1",
		"Watermark: 2026-12-17T10:00:00Z",
	} {
		if !strings.Contains(note.Body, want) {
			t.Errorf("dream body missing %q:\n%s", want, note.Body)
		}
	}
	wm, err := v.GetWatermark("alice", "dream")
	if err != nil {
		t.Fatalf("GetWatermark: %v", err)
	}
	if wm.Source != report.Watermark.Source || wm.Cursor != report.Watermark.Cursor || wm.LastTurnID != report.Watermark.LastTurnID || !wm.UpdatedAt.Equal(report.Watermark.UpdatedAt) {
		t.Errorf("GetWatermark = %+v, want %+v", wm, report.Watermark)
	}

	second, err := r.Run(ctx, "alice")
	if err != nil {
		t.Fatalf("second Run() error = %v", err)
	}
	if second.DreamRelPath != report.DreamRelPath {
		t.Errorf("second DreamRelPath = %q, want %q", second.DreamRelPath, report.DreamRelPath)
	}
	if second.ScannedNotes != 5 || second.StaleCount != 2 || second.DuplicateGroups != 1 {
		t.Errorf("second report = %+v, want same counts 5/2/1", second)
	}
	noteAgain, err := v.ReadNote("alice", "dreams/2026-12-17.md")
	if err != nil {
		t.Fatalf("ReadNote(dream again): %v", err)
	}
	if noteAgain.Frontmatter.ID != note.Frontmatter.ID {
		t.Errorf("dream note ID changed from %q to %q", note.Frontmatter.ID, noteAgain.Frontmatter.ID)
	}
	notes, err := v.ListNotes("alice")
	if err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	dreamNotes := 0
	for _, n := range notes {
		if n.Category == model.CategoryDreams {
			dreamNotes++
		}
	}
	if dreamNotes != 1 {
		t.Errorf("dream note count = %d, want 1", dreamNotes)
	}
}

func TestRunCreatesDatedNoteAndAdvancesWatermark(t *testing.T) {
	first := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	r, v := newTestRunner(t, first)
	ctx := context.Background()
	if err := v.EnsureCharacter("alice"); err != nil {
		t.Fatalf("EnsureCharacter: %v", err)
	}
	if _, err := v.CreateNote("alice", vault.CreateNoteRequest{
		Category: model.CategorySemantic,
		RelPath:  "semantic/note.md",
		Title:    "Note",
		Body:     "body",
	}); err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	firstReport, err := r.Run(ctx, "alice")
	if err != nil {
		t.Fatalf("Run(day1): %v", err)
	}
	if firstReport.DreamRelPath != "dreams/2026-12-17.md" {
		t.Errorf("day1 DreamRelPath = %q, want dreams/2026-12-17.md", firstReport.DreamRelPath)
	}
	later := first.Add(24 * time.Hour)
	r.now = func() time.Time { return later }
	secondReport, err := r.Run(ctx, "alice")
	if err != nil {
		t.Fatalf("Run(day2): %v", err)
	}
	if secondReport.DreamRelPath != "dreams/2026-12-18.md" {
		t.Errorf("day2 DreamRelPath = %q, want dreams/2026-12-18.md", secondReport.DreamRelPath)
	}
	if secondReport.Watermark.Cursor != "2026-12-18T10:00:00Z" {
		t.Errorf("day2 Watermark.Cursor = %q, want 2026-12-18T10:00:00Z", secondReport.Watermark.Cursor)
	}
	wm, err := v.GetWatermark("alice", "dream")
	if err != nil {
		t.Fatalf("GetWatermark: %v", err)
	}
	if wm.Cursor != "2026-12-18T10:00:00Z" {
		t.Errorf("stored watermark cursor = %q, want 2026-12-18T10:00:00Z", wm.Cursor)
	}
}
