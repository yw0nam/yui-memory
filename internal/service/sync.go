package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
)

func (s *Service) SyncPath(ctx context.Context, character, relPath string) error {
	ctx = normalizeContext(ctx)
	if strings.TrimSpace(character) == "" || strings.TrimSpace(relPath) == "" {
		return model.ErrInvalidInput
	}
	if model.IsIgnoredRelPath(relPath) {
		if model.IsSyncConflictPath(relPath) {
			slog.Warn("ignoring sync conflict file", "character", character, "rel_path", relPath)
		}
		return nil
	}
	if !strings.HasSuffix(strings.ToLower(relPath), ".md") {
		return nil
	}
	unlock := s.lockCharacter(character)
	defer unlock()
	note, err := s.vault.ReadNote(character, relPath)
	if err == nil {
		if s.index != nil {
			if s.isDuplicateLiveID(ctx, character, note) {
				return nil
			}
			return s.index.UpsertNote(ctx, note)
		}
		return nil
	}
	if errors.Is(err, model.ErrNotFound) {
		if s.index != nil {
			return s.index.DeleteNote(ctx, character, relPath, true)
		}
		return nil
	}
	if errors.Is(err, model.ErrInvalidCategory) || errors.Is(err, model.ErrInvalidInput) {
		return nil
	}
	return err
}

func (s *Service) SyncEventPaths(ctx context.Context, paths []string) error {
	ctx = normalizeContext(ctx)
	var errs []error
	for _, raw := range paths {
		cleaned := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "./")
		slash := strings.IndexByte(cleaned, '/')
		if slash <= 0 {
			continue
		}
		character := cleaned[:slash]
		relPath := cleaned[slash+1:]
		if relPath == "" {
			continue
		}
		if err := s.SyncPath(ctx, character, relPath); err != nil {
			if errors.Is(err, model.ErrInvalidInput) || errors.Is(err, model.ErrInvalidCategory) {
				continue
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) isDuplicateLiveID(ctx context.Context, character string, note model.Note) bool {
	if note.Frontmatter.ID == "" {
		return false
	}
	existingPath, err := s.index.ResolvePathByID(ctx, character, note.Frontmatter.ID)
	if err != nil || existingPath == "" || existingPath == note.RelPath {
		return false
	}
	existing, err := s.vault.ReadNote(character, existingPath)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return false
		}
		slog.Warn("preserving existing indexed path while unreadable",
			"character", character,
			"id", note.Frontmatter.ID,
			"existing_path", existingPath,
			"duplicate_path", note.RelPath,
		)
		return true
	}
	if existing.Frontmatter.ID != note.Frontmatter.ID {
		return false
	}
	slog.Warn("ignoring duplicate note id; keeping existing path",
		"character", character,
		"id", note.Frontmatter.ID,
		"existing_path", existingPath,
		"duplicate_path", note.RelPath,
	)
	return true
}
