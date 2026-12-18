package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"sort"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

type listCursorPayload struct {
	Offset int    `json:"o"`
	Sort   string `json:"s"`
}

func (s *Service) ListNotes(ctx context.Context, p model.Principal, query model.ListNotesQuery) (model.ListNotesResponse, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return model.ListNotesResponse{}, model.ErrUnauthorized
	}
	parsed, err := listParseQuery(query)
	if err != nil {
		return model.ListNotesResponse{}, err
	}
	candidates, err := s.listLoadCandidates(ctx, p.Character, parsed)
	if err != nil {
		return model.ListNotesResponse{}, err
	}
	filtered, err := listFilterCandidates(p, candidates, parsed)
	if err != nil {
		return model.ListNotesResponse{}, err
	}
	listSortSummaries(filtered, parsed.sortMode)
	return listPaginate(filtered, parsed), nil
}

type listParsedQuery struct {
	category       model.Category
	status         model.ProspectiveStatus
	glob           string
	includeInvalid bool
	includeDreams  bool
	scope          model.Scope
	sortMode       model.ListSort
	limit          int
	offset         int
}

func listParseQuery(query model.ListNotesQuery) (listParsedQuery, error) {
	scope, err := policy.NormalizeBrowseScope(query.Scope)
	if err != nil {
		return listParsedQuery{}, err
	}
	if err := listValidateCategory(query.Category); err != nil {
		return listParsedQuery{}, err
	}
	if err := listValidateStatus(query.Status); err != nil {
		return listParsedQuery{}, err
	}
	glob, err := ValidateGlob(query.Glob)
	if err != nil {
		return listParsedQuery{}, err
	}
	sortMode, err := listNormalizeSort(query.Sort)
	if err != nil {
		return listParsedQuery{}, err
	}
	offset, err := listDecodeCursor(query.Cursor, sortMode)
	if err != nil {
		return listParsedQuery{}, err
	}
	limit := query.Limit
	if limit <= 0 {
		limit = model.DefaultListLimit
	} else if limit > model.MaxListLimit {
		limit = model.MaxListLimit
	}
	return listParsedQuery{
		category:       query.Category,
		status:         query.Status,
		glob:           glob,
		includeInvalid: query.IncludeInvalid,
		includeDreams:  policy.ShouldIncludeDreams(query.Category, glob),
		scope:          scope,
		sortMode:       sortMode,
		limit:          limit,
		offset:         offset,
	}, nil
}

func listValidateCategory(cat model.Category) error {
	switch cat {
	case "", model.CategoryCore, model.CategoryEpisodic, model.CategorySemantic,
		model.CategoryProcedural, model.CategoryProspective, model.CategoryDreams:
		return nil
	default:
		return model.ErrInvalidCategory
	}
}

func listValidateStatus(status model.ProspectiveStatus) error {
	switch status {
	case "", model.ProspectiveStatusOpen, model.ProspectiveStatusCompleted,
		model.ProspectiveStatusCancelled, model.ProspectiveStatusSnoozed:
		return nil
	default:
		return model.ErrInvalidInput
	}
}

func listNormalizeSort(sortMode model.ListSort) (model.ListSort, error) {
	switch sortMode {
	case "", model.ListSortUpdatedDesc:
		return model.ListSortUpdatedDesc, nil
	case model.ListSortPathAsc, model.ListSortOccurredDesc:
		return sortMode, nil
	default:
		return "", model.ErrInvalidInput
	}
}

func listDecodeCursor(raw string, sortMode model.ListSort) (int, error) {
	if raw == "" {
		return 0, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return 0, model.ErrInvalidInput
	}
	var payload listCursorPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return 0, model.ErrInvalidInput
	}
	if payload.Offset < 0 || payload.Sort != string(sortMode) {
		return 0, model.ErrInvalidInput
	}
	return payload.Offset, nil
}

func listEncodeCursor(offset int, sortMode model.ListSort) string {
	data, _ := json.Marshal(listCursorPayload{Offset: offset, Sort: string(sortMode)})
	return base64.RawURLEncoding.EncodeToString(data)
}

func (s *Service) listLoadCandidates(ctx context.Context, character string, parsed listParsedQuery) ([]model.NoteSummary, error) {
	if s.index != nil {
		return s.index.ListNoteMeta(ctx, character, parsed.category, parsed.status, parsed.includeInvalid, parsed.includeDreams)
	}
	notes, err := s.vault.ListNotes(character)
	if err != nil {
		return nil, err
	}
	out := make([]model.NoteSummary, 0, len(notes))
	for _, note := range notes {
		if !listMatchesBasicFilters(note, parsed) {
			continue
		}
		out = append(out, listNoteToSummary(note))
	}
	return out, nil
}

func listMatchesBasicFilters(note model.Note, parsed listParsedQuery) bool {
	if parsed.category != "" && note.Category != parsed.category {
		return false
	}
	if parsed.status != "" && note.Frontmatter.Status != parsed.status {
		return false
	}
	if !parsed.includeInvalid && note.Frontmatter.InvalidAt != nil {
		return false
	}
	if !parsed.includeDreams && note.Category == model.CategoryDreams {
		return false
	}
	return true
}

func listNoteToSummary(note model.Note) model.NoteSummary {
	updatedAt := note.ModTime
	if updatedAt.IsZero() {
		updatedAt = note.Frontmatter.UpdatedAt
	}
	return model.NoteSummary{
		ID:           note.Frontmatter.ID,
		RelPath:      note.RelPath,
		Category:     note.Category,
		Title:        note.Frontmatter.Title,
		Tags:         note.Frontmatter.Tags,
		RecallPolicy: effectiveRecallPolicy(note),
		Status:       note.Frontmatter.Status,
		Priority:     note.Frontmatter.Priority,
		OccurredAt:   note.Frontmatter.OccurredAt,
		DueAt:        note.Frontmatter.DueAt,
		InvalidAt:    note.Frontmatter.InvalidAt,
		UpdatedAt:    updatedAt,
		SizeBytes:    note.SizeBytes,
	}
}

func listFilterCandidates(p model.Principal, candidates []model.NoteSummary, parsed listParsedQuery) ([]model.NoteSummary, error) {
	filtered := make([]model.NoteSummary, 0, len(candidates))
	for _, item := range candidates {
		if !policy.CanList(p, p.Character, item.RecallPolicy, parsed.scope) {
			continue
		}
		matched, err := MatchGlob(parsed.glob, item.RelPath)
		if err != nil {
			return nil, err
		}
		if !matched {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered, nil
}

func listSortSummaries(items []model.NoteSummary, sortMode model.ListSort) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch sortMode {
		case model.ListSortPathAsc:
			if a.RelPath != b.RelPath {
				return a.RelPath < b.RelPath
			}
			return a.ID < b.ID
		case model.ListSortOccurredDesc:
			if cmp := listCompareTimePtrDesc(a.OccurredAt, b.OccurredAt); cmp != 0 {
				return cmp < 0
			}
			return listCompareUpdatedDesc(a, b)
		default:
			return listCompareUpdatedDesc(a, b)
		}
	})
}

func listCompareUpdatedDesc(a, b model.NoteSummary) bool {
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	if a.RelPath != b.RelPath {
		return a.RelPath < b.RelPath
	}
	return a.ID < b.ID
}

func listCompareTimePtrDesc(a, b *time.Time) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return 1
	}
	if b == nil {
		return -1
	}
	if a.After(*b) {
		return -1
	}
	if a.Before(*b) {
		return 1
	}
	return 0
}

func listPaginate(filtered []model.NoteSummary, parsed listParsedQuery) model.ListNotesResponse {
	total := len(filtered)
	if parsed.offset >= total {
		return model.ListNotesResponse{Items: []model.NoteSummary{}, Total: total}
	}
	end := parsed.offset + parsed.limit
	nextCursor := ""
	if end < total {
		nextCursor = listEncodeCursor(end, parsed.sortMode)
	} else {
		end = total
	}
	page := make([]model.NoteSummary, end-parsed.offset)
	copy(page, filtered[parsed.offset:end])
	return model.ListNotesResponse{
		Items:      page,
		NextCursor: nextCursor,
		Total:      total,
	}
}
