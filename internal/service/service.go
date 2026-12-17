package service

import (
	"context"
	"errors"
	"sync"

	"github.com/yw0nam/yui-memory/internal/index"
	"github.com/yw0nam/yui-memory/internal/model"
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

func (s *Service) upsert(ctx context.Context, note model.Note) error {
	if s.index == nil {
		return nil
	}
	return s.index.UpsertNote(ctx, note)
}
