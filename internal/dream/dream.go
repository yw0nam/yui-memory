package dream

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/vault"
)

const dreamWatermarkSource = "dream"

type Runner struct {
	vault *vault.Store
	now   func() time.Time
}

func NewRunner(v *vault.Store) *Runner {
	return &Runner{vault: v, now: time.Now}
}

func (r *Runner) Run(_ context.Context, character string) (model.DreamReport, error) {
	if r == nil || r.vault == nil {
		return model.DreamReport{}, model.ErrInvalidInput
	}
	now := time.Now
	if r.now != nil {
		now = r.now
	}
	at := now().UTC()

	notes, invalidCount, err := r.vault.ListNotesWithStats(character)
	if err != nil {
		return model.DreamReport{}, err
	}
	scanned, stale, duplicateGroups := analyze(notes, at)

	date := at.Format("2006-01-02")
	relPath := "dreams/" + date + ".md"
	title := "Dream " + date
	cursor := at.Format(time.RFC3339)
	body := renderSummary(character, at, scanned, stale, duplicateGroups, invalidCount, cursor)

	if _, err := r.vault.ReadNote(character, relPath); err == nil {
		if _, err := r.vault.UpdateNote(character, relPath, vault.UpdateNoteRequest{
			Mode:  vault.UpdateModeReplace,
			Title: &title,
			Body:  &body,
		}); err != nil {
			return model.DreamReport{}, err
		}
	} else if errors.Is(err, model.ErrNotFound) {
		if _, err := r.vault.CreateNote(character, vault.CreateNoteRequest{
			Category: model.CategoryDreams,
			RelPath:  relPath,
			Title:    title,
			Body:     body,
		}); err != nil {
			return model.DreamReport{}, err
		}
	} else {
		return model.DreamReport{}, err
	}

	watermark := model.Watermark{
		Source:    dreamWatermarkSource,
		Cursor:    cursor,
		UpdatedAt: at,
	}
	saved, err := r.vault.SetWatermark(character, watermark)
	if err != nil {
		return model.DreamReport{}, err
	}
	return model.DreamReport{
		Character:               character,
		DreamRelPath:            relPath,
		ScannedNotes:            scanned,
		StaleCount:              stale,
		DuplicateGroups:         duplicateGroups,
		InvalidFrontmatterCount: invalidCount,
		Watermark:               saved,
		RanAt:                   at,
	}, nil
}

func analyze(notes []model.Note, now time.Time) (scanned, stale, duplicateGroups int) {
	nonDream := make([]model.Note, 0, len(notes))
	for _, note := range notes {
		if note.Category == model.CategoryDreams {
			continue
		}
		nonDream = append(nonDream, note)
	}
	scanned = len(nonDream)
	for _, note := range nonDream {
		if note.Frontmatter.InvalidAt != nil {
			stale++
			continue
		}
		if note.Category == model.CategoryProspective &&
			note.Frontmatter.Status == model.ProspectiveStatusOpen &&
			note.Frontmatter.DueAt != nil &&
			note.Frontmatter.DueAt.Before(now) {
			stale++
		}
	}
	duplicateGroups = countDuplicateGroups(nonDream)
	return scanned, stale, duplicateGroups
}

func countDuplicateGroups(notes []model.Note) int {
	parent := make([]int, len(notes))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		if parent[i] != i {
			parent[i] = find(parent[i])
		}
		return parent[i]
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}
	byTitle := make(map[string]int, len(notes))
	byBody := make(map[string]int, len(notes))
	for i, note := range notes {
		if key := normalizeKey(note.Frontmatter.Title); key != "" {
			if first, ok := byTitle[key]; ok {
				union(first, i)
			} else {
				byTitle[key] = i
			}
		}
		if key := normalizeKey(note.Body); key != "" {
			if first, ok := byBody[key]; ok {
				union(first, i)
			} else {
				byBody[key] = i
			}
		}
	}
	sizes := make(map[int]int, len(notes))
	for i := range notes {
		sizes[find(i)]++
	}
	groups := 0
	for _, size := range sizes {
		if size > 1 {
			groups++
		}
	}
	return groups
}

func normalizeKey(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func renderSummary(character string, at time.Time, scanned, stale, duplicates, invalidFrontmatter int, cursor string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Dream %s\n\n", at.Format("2006-01-02"))
	fmt.Fprintf(&b, "- Character: %s\n", character)
	fmt.Fprintf(&b, "- Ran at: %s\n", at.Format(time.RFC3339))
	fmt.Fprintf(&b, "- Scanned notes: %d\n", scanned)
	fmt.Fprintf(&b, "- Stale notes: %d\n", stale)
	fmt.Fprintf(&b, "- Duplicate groups: %d\n", duplicates)
	if invalidFrontmatter > 0 {
		fmt.Fprintf(&b, "- Invalid frontmatter: %d\n", invalidFrontmatter)
	}
	fmt.Fprintf(&b, "- Watermark: %s\n", cursor)
	return b.String()
}
