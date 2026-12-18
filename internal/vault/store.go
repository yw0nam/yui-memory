package vault

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

const (
	UpdateModeAppend  = "append"
	UpdateModeReplace = "replace"
)

type Store struct {
	vaultRoot  string
	defaultLoc *time.Location
	locksMu    sync.Mutex
	charLocks  map[string]*sync.Mutex
}

type CreateNoteRequest struct {
	Category       model.Category
	RelPath        string
	Slug           string
	ID             string
	Title          string
	Body           string
	Tags           []string
	Triggers       []string
	Supersedes     []string
	RecallPolicy   model.RecallPolicy
	OccurredAt     *time.Time
	ValidAt        *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	DueAt          *time.Time
	Status         model.ProspectiveStatus
	AffectPAD      *model.AffectPAD
	AffectResolved *bool
	ResolutionNote string
	Priority       int
}

type UpdateNoteRequest struct {
	Mode           string
	Title          *string
	Body           *string
	Tags           []string
	Triggers       []string
	Supersedes     []string
	RecallPolicy   *model.RecallPolicy
	OccurredAt     *time.Time
	ValidAt        *time.Time
	DueAt          *time.Time
	Status         *model.ProspectiveStatus
	AffectPAD      *model.AffectPAD
	AffectResolved *bool
	ResolutionNote *string
	Priority       *int
}

type DeleteResult struct {
	ID          string     `json:"id"`
	RelPath     string     `json:"rel_path"`
	HardDeleted bool       `json:"hard_deleted"`
	InvalidAt   *time.Time `json:"invalid_at,omitempty"`
}

type pendingWrite struct {
	relPath string
	content []byte
}

func NewStore(vaultRoot string) (*Store, error) {
	return NewStoreWithLocation(vaultRoot, time.UTC)
}

func NewStoreWithLocation(vaultRoot string, loc *time.Location) (*Store, error) {
	if strings.TrimSpace(vaultRoot) == "" {
		return nil, model.ErrInvalidInput
	}
	abs, err := filepath.Abs(vaultRoot)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, model.ErrInvalidInput
	}
	if loc == nil {
		loc = time.UTC
	}
	return &Store{vaultRoot: abs, defaultLoc: loc, charLocks: make(map[string]*sync.Mutex)}, nil
}

func (s *Store) location() *time.Location {
	if s != nil && s.defaultLoc != nil {
		return s.defaultLoc
	}
	return time.UTC
}

func (s *Store) lockCharacter(character string) func() {
	s.locksMu.Lock()
	if s.charLocks == nil {
		s.charLocks = make(map[string]*sync.Mutex)
	}
	lock, ok := s.charLocks[character]
	if !ok {
		lock = &sync.Mutex{}
		s.charLocks[character] = lock
	}
	s.locksMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

func (s *Store) EnsureCharacter(character string) error {
	if err := s.ensureCharacterDir(character); err != nil {
		return err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return mapRootError(walkErr)
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasPrefix(entry.Name(), ".yui-tmp-") {
			return nil
		}
		if err := root.Remove(p); err != nil {
			mapped := mapRootError(err)
			if errors.Is(mapped, os.ErrNotExist) {
				return nil
			}
			return mapped
		}
		return nil
	})
}

func (s *Store) CreateNote(character string, req CreateNoteRequest) (model.Note, error) {
	if err := validateCharacter(character); err != nil {
		return model.Note{}, err
	}
	unlock := s.lockCharacter(character)
	defer unlock()
	now := time.Now().UTC()
	id := req.ID
	if id == "" {
		id = ulid.Make().String()
	}
	relPath, category, err := resolveCreateRelPath(req, id, now)
	if err != nil {
		return model.Note{}, err
	}
	if policy.IsSoulPath(relPath) {
		return model.Note{}, model.ErrSoulReadOnly
	}
	if err := s.ensureCharacterDir(character); err != nil {
		return model.Note{}, err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		return model.Note{}, err
	}
	defer root.Close()

	relPath, err = resolveCreateTarget(root, character, req, id, relPath, s.location())
	if err != nil {
		return model.Note{}, err
	}
	fm := createFrontmatter(req, id, category, relPath, now)
	if err := validateWriteFrontmatter(fm); err != nil {
		return model.Note{}, err
	}
	superOps, err := s.prepareSupersedeWrites(root, character, req.Supersedes, now, relPath)
	if err != nil {
		return model.Note{}, err
	}
	rendered, err := renderMarkdown(nil, fm, req.Body)
	if err != nil {
		return model.Note{}, err
	}
	if err := stageNoteWrites(root, relPath, rendered, superOps); err != nil {
		return model.Note{}, err
	}
	return readNoteFromRoot(root, character, relPath, category, s.location())
}

func (s *Store) ReadNote(character, relPath string) (model.Note, error) {
	if err := validateCharacter(character); err != nil {
		return model.Note{}, err
	}
	rel, err := normalizeNoteRelPath(relPath)
	if err != nil {
		return model.Note{}, err
	}
	category, err := categoryFromRelPath(rel)
	if err != nil {
		return model.Note{}, err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		return model.Note{}, err
	}
	defer root.Close()
	return readNoteFromRoot(root, character, rel, category, s.location())
}

func (s *Store) ReadNoteByID(character, id string) (model.Note, error) {
	if err := validateCharacter(character); err != nil {
		return model.Note{}, err
	}
	if strings.TrimSpace(id) == "" {
		return model.Note{}, model.ErrInvalidInput
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return model.Note{}, model.ErrNotFound
		}
		return model.Note{}, err
	}
	defer root.Close()
	return findNoteByID(root, character, id, s.location())
}

func (s *Store) UpdateNote(character, relPath string, patch UpdateNoteRequest) (model.Note, error) {
	if err := validateCharacter(character); err != nil {
		return model.Note{}, err
	}
	unlock := s.lockCharacter(character)
	defer unlock()
	rel, err := normalizeNoteRelPath(relPath)
	if err != nil {
		return model.Note{}, err
	}
	if err := validateWritableRelPath(rel); err != nil {
		return model.Note{}, err
	}
	if policy.IsSoulPath(rel) {
		return model.Note{}, model.ErrSoulReadOnly
	}
	category, err := categoryFromRelPath(rel)
	if err != nil {
		return model.Note{}, err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		return model.Note{}, err
	}
	defer root.Close()

	data, _, err := readRawFile(root, rel)
	if err != nil {
		return model.Note{}, err
	}
	parsed, err := parseMarkdownInLocation(data, s.location())
	if err != nil {
		return model.Note{}, err
	}
	fm, body, now, err := prepareUpdatedFrontmatter(&parsed, rel, patch)
	if err != nil {
		return model.Note{}, err
	}
	superOps, err := s.prepareSupersedeWrites(root, character, patch.Supersedes, now, rel)
	if err != nil {
		return model.Note{}, err
	}
	rendered, err := renderMarkdown(&parsed, fm, body)
	if err != nil {
		return model.Note{}, err
	}
	if err := stageNoteWrites(root, rel, rendered, superOps); err != nil {
		return model.Note{}, err
	}
	return readNoteFromRoot(root, character, rel, category, s.location())
}

func (s *Store) DeleteNote(character, relPath string, hardDelete bool) (DeleteResult, error) {
	if err := validateCharacter(character); err != nil {
		return DeleteResult{}, err
	}
	unlock := s.lockCharacter(character)
	defer unlock()
	rel, err := normalizeNoteRelPath(relPath)
	if err != nil {
		return DeleteResult{}, err
	}
	if policy.IsSoulPath(rel) {
		return DeleteResult{}, model.ErrSoulReadOnly
	}
	if _, err := categoryFromRelPath(rel); err != nil {
		return DeleteResult{}, err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		return DeleteResult{}, err
	}
	defer root.Close()

	data, _, err := readRawFile(root, rel)
	if err != nil {
		return DeleteResult{}, err
	}
	if hardDelete {
		return hardDeleteNoteFromRoot(root, rel, data, s.location())
	}
	return softDeleteNoteFromRoot(root, rel, data, s.location())
}

func (s *Store) ListNotes(character string) ([]model.Note, error) {
	notes, _, err := s.ListNotesWithStats(character)
	return notes, err
}

func (s *Store) ListNotesWithStats(character string) ([]model.Note, int, error) {
	if err := validateCharacter(character); err != nil {
		return nil, 0, err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	defer root.Close()
	return listNotesFromRoot(root, character, s.location())
}
