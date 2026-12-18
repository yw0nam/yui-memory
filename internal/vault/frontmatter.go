package vault

import (
	"os"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/yw0nam/yui-memory/internal/model"
)

func createFrontmatter(req CreateNoteRequest, id string, category model.Category, relPath string, now time.Time) model.Frontmatter {
	fm := model.Frontmatter{
		ID:             id,
		Title:          req.Title,
		Tags:           cloneStrings(req.Tags),
		CreatedAt:      req.CreatedAt,
		UpdatedAt:      req.UpdatedAt,
		OccurredAt:     cloneTimePtr(req.OccurredAt),
		ValidAt:        cloneTimePtr(req.ValidAt),
		Supersedes:     cloneStrings(req.Supersedes),
		RecallPolicy:   req.RecallPolicy,
		AffectPAD:      cloneAffectPAD(req.AffectPAD),
		AffectResolved: cloneBoolPtr(req.AffectResolved),
		ResolutionNote: req.ResolutionNote,
		Triggers:       normalizeTriggers(req.Triggers),
		Priority:       req.Priority,
		DueAt:          cloneTimePtr(req.DueAt),
		Status:         req.Status,
	}
	if fm.CreatedAt.IsZero() {
		fm.CreatedAt = now
	}
	if fm.UpdatedAt.IsZero() {
		fm.UpdatedAt = now
	}
	if fm.ValidAt == nil {
		validAt := now
		fm.ValidAt = &validAt
	}
	if fm.RecallPolicy == "" {
		fm.RecallPolicy = model.RecallPolicyNormal
	}
	if category == model.CategoryProspective && fm.Status == "" {
		fm.Status = model.ProspectiveStatusOpen
	}
	applyFrontmatterDefaults(&fm, relPath, req.Body)
	return fm
}

func applyUpdatePatch(fm *model.Frontmatter, body *string, patch UpdateNoteRequest) error {
	if patch.Mode != "" && patch.Mode != UpdateModeAppend && patch.Mode != UpdateModeReplace {
		return model.ErrInvalidInput
	}
	if patch.Body != nil {
		if patch.Mode == UpdateModeAppend {
			*body = appendBody(*body, *patch.Body)
		} else {
			*body = *patch.Body
		}
	}
	if patch.Title != nil {
		fm.Title = *patch.Title
	}
	if patch.Tags != nil {
		fm.Tags = cloneStrings(patch.Tags)
	}
	if patch.Triggers != nil {
		fm.Triggers = normalizeTriggers(patch.Triggers)
	}
	if patch.Supersedes != nil {
		fm.Supersedes = appendUniqueStrings(fm.Supersedes, patch.Supersedes)
	}
	if patch.RecallPolicy != nil {
		fm.RecallPolicy = *patch.RecallPolicy
	}
	if patch.OccurredAt != nil {
		fm.OccurredAt = cloneTimePtr(patch.OccurredAt)
	}
	if patch.ValidAt != nil {
		fm.ValidAt = cloneTimePtr(patch.ValidAt)
	}
	if patch.DueAt != nil {
		fm.DueAt = cloneTimePtr(patch.DueAt)
	}
	if patch.Status != nil {
		fm.Status = *patch.Status
	}
	if patch.AffectPAD != nil {
		fm.AffectPAD = cloneAffectPAD(patch.AffectPAD)
	}
	if patch.AffectResolved != nil {
		fm.AffectResolved = cloneBoolPtr(patch.AffectResolved)
	}
	if patch.ResolutionNote != nil {
		fm.ResolutionNote = *patch.ResolutionNote
	}
	if patch.Priority != nil {
		fm.Priority = *patch.Priority
	}
	return nil
}

func prepareUpdatedFrontmatter(parsed *parsedMarkdown, rel string, patch UpdateNoteRequest) (model.Frontmatter, string, time.Time, error) {
	fm := parsed.frontmatter
	if fm.ID == "" {
		fm.ID = ulid.Make().String()
	}
	applyFrontmatterDefaults(&fm, rel, parsed.body)
	body := parsed.body
	if err := applyUpdatePatch(&fm, &body, patch); err != nil {
		return model.Frontmatter{}, "", time.Time{}, err
	}
	now := time.Now().UTC()
	if fm.CreatedAt.IsZero() {
		fm.CreatedAt = now
	}
	fm.UpdatedAt = now
	applyFrontmatterDefaults(&fm, rel, body)
	if err := validateWriteFrontmatter(fm); err != nil {
		return model.Frontmatter{}, "", time.Time{}, err
	}
	return fm, body, now, nil
}

func softDeleteNoteFromRoot(root *os.Root, rel string, data []byte, loc *time.Location) (DeleteResult, error) {
	parsed, err := parseMarkdownInLocation(data, loc)
	if err != nil {
		return DeleteResult{}, err
	}
	fm := parsed.frontmatter
	if fm.ID == "" {
		fm.ID = ulid.Make().String()
	}
	applyFrontmatterDefaults(&fm, rel, parsed.body)
	now := time.Now().UTC()
	if fm.InvalidAt == nil {
		invalidAt := now
		fm.InvalidAt = &invalidAt
	}
	fm.UpdatedAt = now
	if err := validateWriteFrontmatter(fm); err != nil {
		return DeleteResult{}, err
	}
	rendered, err := renderMarkdown(&parsed, fm, parsed.body)
	if err != nil {
		return DeleteResult{}, err
	}
	if err := stageAndCommitWrites(root, []pendingWrite{{relPath: rel, content: rendered}}); err != nil {
		return DeleteResult{}, err
	}
	return DeleteResult{ID: fm.ID, RelPath: rel, HardDeleted: false, InvalidAt: cloneTimePtr(fm.InvalidAt)}, nil
}

func appendBody(existing, addition string) string {
	if addition == "" {
		return existing
	}
	if existing == "" {
		return addition
	}
	if strings.HasSuffix(existing, "\n") {
		return existing + addition
	}
	return existing + "\n" + addition
}

func appendUniqueStrings(existing, additions []string) []string {
	if len(existing) == 0 && len(additions) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(existing)+len(additions))
	out := make([]string, 0, len(existing)+len(additions))
	for _, item := range existing {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	for _, item := range additions {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func cloneStrings(input []string) []string {
	if input == nil {
		return nil
	}
	out := make([]string, len(input))
	copy(out, input)
	return out
}

func cloneTimePtr(input *time.Time) *time.Time {
	if input == nil {
		return nil
	}
	v := *input
	return &v
}

func cloneBoolPtr(input *bool) *bool {
	if input == nil {
		return nil
	}
	v := *input
	return &v
}

func cloneAffectPAD(input *model.AffectPAD) *model.AffectPAD {
	if input == nil {
		return nil
	}
	v := *input
	return &v
}
