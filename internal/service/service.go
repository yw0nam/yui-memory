package service

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/vault"
)

var ErrDreamUnavailable = errors.New("dream runner unavailable")

var ErrIndexUnavailable = errors.New("index unavailable")

type DreamRunner interface {
	Run(ctx context.Context, character string) (model.DreamReport, error)
}

type RebuildResult struct {
	Character    string `json:"character"`
	RebuiltNotes int    `json:"rebuilt_notes"`
}

type Service struct {
	vault *vault.Store
	index *index.Store
	dream DreamRunner

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

func New(v *vault.Store, idx *index.Store, dreamer DreamRunner) *Service {
	return &Service{
		vault: v,
		index: idx,
		dream: dreamer,
		locks: make(map[string]*sync.Mutex),
	}
}

func (s *Service) lockCharacter(character string) func() {
	s.locksMu.Lock()
	if s.locks == nil {
		s.locks = make(map[string]*sync.Mutex)
	}
	lock, ok := s.locks[character]
	if !ok {
		lock = &sync.Mutex{}
		s.locks[character] = lock
	}
	s.locksMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

func normalizeContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *Service) Recall(ctx context.Context, p model.Principal, req model.RecallQuery) (model.RecallResponse, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return model.RecallResponse{}, model.ErrUnauthorized
	}
	if s.index == nil {
		return model.RecallResponse{}, ErrIndexUnavailable
	}
	req.Principal = p
	return s.index.Recall(ctx, req)
}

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
		if _, ok := crossReadRule(p, target); !ok {
			return model.Note{}, model.ErrForbidden
		}
		note, err := s.readResolved(ctx, target, idOrPath)
		if err != nil {
			return model.Note{}, err
		}
		if note.Frontmatter.InvalidAt != nil {
			return model.Note{}, model.ErrNotFound
		}
		if note.Category == model.CategoryCore || note.Category == model.CategoryDreams {
			return model.Note{}, model.ErrForbidden
		}
		recallPolicy := note.Frontmatter.RecallPolicy
		if recallPolicy == "" {
			recallPolicy = model.RecallPolicyNormal
		}
		item := model.RecallItem{
			ID:              note.Frontmatter.ID,
			RelPath:         note.RelPath,
			Category:        note.Category,
			Title:           note.Frontmatter.Title,
			Body:            note.Body,
			SourceCharacter: target,
			RecallPolicy:    recallPolicy,
			Tags:            note.Frontmatter.Tags,
			OccurredAt:      note.Frontmatter.OccurredAt,
			DueAt:           note.Frontmatter.DueAt,
			Status:          note.Frontmatter.Status,
		}
		if _, keep := policy.FilterRecalledItem(p, item, model.ScopePrivate, false, false); !keep {
			return model.Note{}, model.ErrForbidden
		}
		return note, nil
	}
	note, err := s.readResolved(ctx, p.Character, idOrPath)
	if err != nil {
		return model.Note{}, err
	}
	recallPolicy := note.Frontmatter.RecallPolicy
	if recallPolicy == "" {
		recallPolicy = model.RecallPolicyNormal
	}
	if recallPolicy == model.RecallPolicyAskFirst && !confirm {
		note.Body = ""
		note.Wikilinks = nil
	}
	return note, nil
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

func (s *Service) RunDream(ctx context.Context, p model.Principal) (model.DreamReport, error) {
	ctx = normalizeContext(ctx)
	if p.Character == "" {
		return model.DreamReport{}, model.ErrUnauthorized
	}
	if s.dream == nil {
		return model.DreamReport{}, ErrDreamUnavailable
	}
	unlock := s.lockCharacter(p.Character)
	defer unlock()
	report, err := s.dream.Run(ctx, p.Character)
	if err != nil {
		return report, err
	}
	if report.DreamRelPath != "" && s.index != nil {
		note, err := s.vault.ReadNote(p.Character, report.DreamRelPath)
		if err != nil {
			return report, err
		}
		if err := s.upsert(ctx, note); err != nil {
			return report, err
		}
	}
	return report, nil
}

func (s *Service) GetWatermark(_ context.Context, p model.Principal, source string) (model.Watermark, error) {
	if p.Character == "" {
		return model.Watermark{}, model.ErrUnauthorized
	}
	return s.vault.GetWatermark(p.Character, source)
}

func (s *Service) SetWatermark(_ context.Context, p model.Principal, wm model.Watermark) (model.Watermark, error) {
	if p.Character == "" {
		return model.Watermark{}, model.ErrUnauthorized
	}
	unlock := s.lockCharacter(p.Character)
	defer unlock()
	return s.vault.SetWatermark(p.Character, wm)
}

func (s *Service) RebuildIndex(ctx context.Context, p model.Principal) (RebuildResult, error) {
	if p.Character == "" {
		return RebuildResult{}, model.ErrUnauthorized
	}
	return s.RebuildCharacter(ctx, p.Character)
}

func (s *Service) RebuildCharacter(ctx context.Context, character string) (RebuildResult, error) {
	ctx = normalizeContext(ctx)
	if character == "" {
		return RebuildResult{}, model.ErrInvalidInput
	}
	unlock := s.lockCharacter(character)
	defer unlock()
	notes, err := s.vault.ListNotes(character)
	if err != nil {
		return RebuildResult{}, err
	}
	if s.index != nil {
		if err := s.index.Rebuild(ctx, character, notes); err != nil {
			return RebuildResult{}, err
		}
	}
	return RebuildResult{Character: character, RebuiltNotes: len(notes)}, nil
}

func (s *Service) RebuildAll(ctx context.Context, characters []string) ([]RebuildResult, error) {
	ctx = normalizeContext(ctx)
	results := make([]RebuildResult, 0, len(characters))
	for _, character := range characters {
		if err := s.vault.EnsureCharacter(character); err != nil {
			return results, err
		}
		result, err := s.RebuildCharacter(ctx, character)
		if err != nil {
			return results, err
		}
		results = append(results, result)
	}
	return results, nil
}

func (s *Service) SyncPath(ctx context.Context, character, relPath string) error {
	ctx = normalizeContext(ctx)
	if strings.TrimSpace(character) == "" || strings.TrimSpace(relPath) == "" {
		return model.ErrInvalidInput
	}
	if !strings.HasSuffix(strings.ToLower(relPath), ".md") {
		return nil
	}
	unlock := s.lockCharacter(character)
	defer unlock()
	note, err := s.vault.ReadNote(character, relPath)
	if err == nil {
		if s.index != nil {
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

func (s *Service) upsert(ctx context.Context, note model.Note) error {
	if s.index == nil {
		return nil
	}
	return s.index.UpsertNote(ctx, note)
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
	if strings.ContainsAny(raw, `/\`) || strings.HasSuffix(strings.ToLower(raw), ".md") {
		note, err := s.vault.ReadNote(character, raw)
		if err == nil {
			return note, nil
		}
		if errors.Is(err, model.ErrPathEscape) {
			return model.Note{}, err
		}
		if !errors.Is(err, model.ErrNotFound) && !errors.Is(err, model.ErrInvalidCategory) && !errors.Is(err, model.ErrInvalidInput) {
			return model.Note{}, err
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
	if strings.ContainsAny(raw, `/\`) || strings.HasSuffix(strings.ToLower(raw), ".md") {
		note, err := s.vault.ReadNote(character, raw)
		if err == nil {
			return note.RelPath, nil
		}
		if errors.Is(err, model.ErrPathEscape) {
			return "", err
		}
		if !errors.Is(err, model.ErrNotFound) && !errors.Is(err, model.ErrInvalidCategory) && !errors.Is(err, model.ErrInvalidInput) {
			return "", err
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
