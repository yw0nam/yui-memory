package service

import (
	"context"
	"errors"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/vault"
)

func (s *Service) CreateNote(ctx context.Context, p model.Principal, req vault.CreateNoteRequest) (model.Note, error) {
	ctx = normalizeContext(ctx)
	if err := policy.CanWrite(p, p.Character, req.RelPath); err != nil {
		return model.Note{}, err
	}
	unlock := s.lockCharacter(p.Character)
	defer unlock()
	if err := s.checkSupersedes(p, p.Character, req.Supersedes); err != nil {
		return model.Note{}, err
	}
	note, err := s.vault.CreateNote(p.Character, req)
	if err != nil {
		return model.Note{}, err
	}
	if err := s.upsert(ctx, note); err != nil {
		return note, err
	}
	if err := s.upsertSuperseded(ctx, p.Character, req.Supersedes); err != nil {
		return note, err
	}
	return note, nil
}

func (s *Service) ReadNote(ctx context.Context, p model.Principal, idOrPath, character string, confirm bool) (model.Note, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return model.Note{}, model.ErrUnauthorized
	}
	target := character
	if target == "" {
		target = p.Character
	}
	if target != p.Character {
		return s.readCrossCharacter(ctx, p, target, idOrPath)
	}
	return s.readOwnNote(ctx, p.Character, idOrPath, confirm)
}

func (s *Service) readCrossCharacter(ctx context.Context, p model.Principal, target, idOrPath string) (model.Note, error) {
	if _, ok := crossReadRule(p, target); !ok {
		return model.Note{}, model.ErrForbidden
	}
	note, err := s.readResolved(ctx, target, idOrPath)
	if err != nil {
		return model.Note{}, err
	}
	return validateCrossReadNote(p, target, note)
}

func validateCrossReadNote(p model.Principal, target string, note model.Note) (model.Note, error) {
	if note.Frontmatter.InvalidAt != nil {
		return model.Note{}, model.ErrNotFound
	}
	if note.Category == model.CategoryCore || note.Category == model.CategoryDreams {
		return model.Note{}, model.ErrForbidden
	}
	item := model.RecallItem{
		ID:              note.Frontmatter.ID,
		RelPath:         note.RelPath,
		Category:        note.Category,
		Title:           note.Frontmatter.Title,
		Body:            note.Body,
		SourceCharacter: target,
		RecallPolicy:    effectiveRecallPolicy(note),
		Tags:            note.Frontmatter.Tags,
		OccurredAt:      note.Frontmatter.OccurredAt,
		DueAt:           note.Frontmatter.DueAt,
		Status:          note.Frontmatter.Status,
	}
	filtered, keep := policy.FilterRecalledItem(p, item, model.ScopePrivate, false, false)
	if !keep || filtered.Redacted {
		return model.Note{}, model.ErrForbidden
	}
	return note, nil
}

func (s *Service) readOwnNote(ctx context.Context, character, idOrPath string, confirm bool) (model.Note, error) {
	note, err := s.readResolved(ctx, character, idOrPath)
	if err != nil {
		return model.Note{}, err
	}
	if effectiveRecallPolicy(note) == model.RecallPolicyAskFirst && !confirm {
		note.Body = ""
		note.Wikilinks = nil
	}
	return note, nil
}

func effectiveRecallPolicy(note model.Note) model.RecallPolicy {
	if note.Frontmatter.RecallPolicy == "" {
		return model.RecallPolicyNormal
	}
	return note.Frontmatter.RecallPolicy
}

func (s *Service) UpdateNote(ctx context.Context, p model.Principal, idOrPath string, patch vault.UpdateNoteRequest) (model.Note, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return model.Note{}, model.ErrCrossWriteForbidden
	}
	unlock := s.lockCharacter(p.Character)
	defer unlock()
	relPath, err := s.resolveRelPath(ctx, p.Character, idOrPath)
	if err != nil {
		return model.Note{}, err
	}
	if err := policy.CanWrite(p, p.Character, relPath); err != nil {
		return model.Note{}, err
	}
	if err := s.checkSupersedes(p, p.Character, patch.Supersedes); err != nil {
		return model.Note{}, err
	}
	note, err := s.vault.UpdateNote(p.Character, relPath, patch)
	if err != nil {
		return model.Note{}, err
	}
	if err := s.upsert(ctx, note); err != nil {
		return note, err
	}
	if err := s.upsertSuperseded(ctx, p.Character, patch.Supersedes); err != nil {
		return note, err
	}
	return note, nil
}

func (s *Service) DeleteNote(ctx context.Context, p model.Principal, idOrPath string, hardDelete bool) (vault.DeleteResult, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return vault.DeleteResult{}, model.ErrCrossWriteForbidden
	}
	unlock := s.lockCharacter(p.Character)
	defer unlock()
	relPath, err := s.resolveRelPath(ctx, p.Character, idOrPath)
	if err != nil {
		return vault.DeleteResult{}, err
	}
	if err := policy.CanWrite(p, p.Character, relPath); err != nil {
		return vault.DeleteResult{}, err
	}
	result, err := s.vault.DeleteNote(p.Character, relPath, hardDelete)
	if err != nil {
		return vault.DeleteResult{}, err
	}
	if s.index != nil {
		if err := s.index.DeleteNote(ctx, p.Character, relPath, hardDelete); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (s *Service) upsertSuperseded(ctx context.Context, character string, ids []string) error {
	for _, id := range ids {
		note, err := s.vault.ReadNoteByID(character, id)
		if err != nil {
			return err
		}
		if err := s.upsert(ctx, note); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) readResolved(ctx context.Context, character, idOrPath string) (model.Note, error) {
	raw := strings.TrimSpace(idOrPath)
	if raw == "" {
		return model.Note{}, model.ErrInvalidInput
	}
	if isPathLike(raw) {
		note, found, err := s.readPathLike(character, raw)
		if err != nil || found {
			return note, err
		}
	}
	if s.index != nil {
		relPath, err := s.index.ResolvePathByID(ctx, character, raw)
		if err == nil {
			return s.vault.ReadNote(character, relPath)
		}
		if !errors.Is(err, model.ErrNotFound) {
			return model.Note{}, err
		}
	}
	return s.vault.ReadNoteByID(character, raw)
}

func (s *Service) resolveRelPath(ctx context.Context, character, idOrPath string) (string, error) {
	raw := strings.TrimSpace(idOrPath)
	if raw == "" {
		return "", model.ErrInvalidInput
	}
	if isPathLike(raw) {
		note, found, err := s.readPathLike(character, raw)
		if err != nil {
			return "", err
		}
		if found {
			return note.RelPath, nil
		}
	}
	if s.index != nil {
		relPath, err := s.index.ResolvePathByID(ctx, character, raw)
		if err == nil {
			return relPath, nil
		}
		if !errors.Is(err, model.ErrNotFound) {
			return "", err
		}
	}
	note, err := s.vault.ReadNoteByID(character, raw)
	if err != nil {
		return "", err
	}
	return note.RelPath, nil
}

func isPathLike(raw string) bool {
	return strings.ContainsAny(raw, `/\`) || strings.HasSuffix(strings.ToLower(raw), ".md")
}

func (s *Service) readPathLike(character, raw string) (model.Note, bool, error) {
	note, err := s.vault.ReadNote(character, raw)
	if err == nil {
		return note, true, nil
	}
	if errors.Is(err, model.ErrPathEscape) {
		return model.Note{}, false, err
	}
	if !errors.Is(err, model.ErrNotFound) && !errors.Is(err, model.ErrInvalidCategory) && !errors.Is(err, model.ErrInvalidInput) {
		return model.Note{}, false, err
	}
	return model.Note{}, false, nil
}

func (s *Service) checkSupersedes(p model.Principal, character string, ids []string) error {
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return model.ErrInvalidInput
		}
		note, err := s.vault.ReadNoteByID(character, id)
		if err != nil {
			return err
		}
		if err := policy.CanWrite(p, character, note.RelPath); err != nil {
			return err
		}
	}
	return nil
}

func crossReadRule(p model.Principal, character string) (model.CrossReadRule, bool) {
	for _, rule := range p.CrossRead {
		if rule.Character == character {
			return rule, true
		}
	}
	return model.CrossReadRule{}, false
}
