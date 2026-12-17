package vault

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

const (
	UpdateModeAppend  = "append"
	UpdateModeReplace = "replace"
)

type Store struct {
	vaultRoot string
	locksMu   sync.Mutex
	charLocks map[string]*sync.Mutex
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
	return &Store{vaultRoot: abs, charLocks: make(map[string]*sync.Mutex)}, nil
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

	if req.ID != "" {
		if _, err := findNoteByID(root, character, req.ID); err == nil {
			return model.Note{}, model.ErrConflict
		} else if !errors.Is(err, model.ErrNotFound) {
			return model.Note{}, err
		}
	}
	if _, err := root.Lstat(relPath); err == nil {
		if req.RelPath != "" || req.Slug != "" {
			return model.Note{}, model.ErrConflict
		}
		suffix := strings.ToLower(id)
		if len(suffix) > 8 {
			suffix = suffix[len(suffix)-8:]
		}
		relPath = strings.TrimSuffix(relPath, ".md") + "-" + suffix + ".md"
		if _, err2 := root.Lstat(relPath); err2 == nil {
			return model.Note{}, model.ErrConflict
		} else if mapped := mapRootError(err2); !errors.Is(mapped, os.ErrNotExist) {
			return model.Note{}, mapped
		}
	} else if mapped := mapRootError(err); !errors.Is(mapped, os.ErrNotExist) {
		return model.Note{}, mapped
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
	ops := make([]pendingWrite, 0, 1+len(superOps))
	ops = append(ops, pendingWrite{relPath: relPath, content: rendered})
	ops = append(ops, superOps...)
	if err := stageAndCommitWrites(root, ops); err != nil {
		return model.Note{}, err
	}
	return readNoteFromRoot(root, character, relPath, category)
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
	return readNoteFromRoot(root, character, rel, category)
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
	return findNoteByID(root, character, id)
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
	parsed, err := parseMarkdown(data)
	if err != nil {
		return model.Note{}, err
	}
	fm := parsed.frontmatter
	if fm.ID == "" {
		fm.ID = ulid.Make().String()
	}
	applyFrontmatterDefaults(&fm, rel, parsed.body)
	body := parsed.body
	if err := applyUpdatePatch(&fm, &body, patch); err != nil {
		return model.Note{}, err
	}
	now := time.Now().UTC()
	if fm.CreatedAt.IsZero() {
		fm.CreatedAt = now
	}
	fm.UpdatedAt = now
	applyFrontmatterDefaults(&fm, rel, body)
	if err := validateWriteFrontmatter(fm); err != nil {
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
	ops := make([]pendingWrite, 0, 1+len(superOps))
	ops = append(ops, pendingWrite{relPath: rel, content: rendered})
	ops = append(ops, superOps...)
	if err := stageAndCommitWrites(root, ops); err != nil {
		return model.Note{}, err
	}
	return readNoteFromRoot(root, character, rel, category)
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
		id := ""
		if parsed, parseErr := parseMarkdown(data); parseErr == nil {
			fm := parsed.frontmatter
			applyFrontmatterDefaults(&fm, rel, parsed.body)
			id = fm.ID
		}
		if err := root.Remove(rel); err != nil {
			mapped := mapRootError(err)
			if errors.Is(mapped, os.ErrNotExist) {
				return DeleteResult{}, model.ErrNotFound
			}
			return DeleteResult{}, mapped
		}
		return DeleteResult{ID: id, RelPath: rel, HardDeleted: true}, nil
	}

	parsed, err := parseMarkdown(data)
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

func (s *Store) ListNotes(character string) ([]model.Note, error) {
	if err := validateCharacter(character); err != nil {
		return nil, err
	}
	root, err := s.openCharacterRoot(character)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	defer root.Close()
	return listNotesFromRoot(root, character)
}

func (s *Store) ensureCharacterDir(character string) error {
	dir, err := s.characterDir(character)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return model.ErrPathEscape
		}
		if !info.IsDir() {
			return model.ErrInvalidInput
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.MkdirAll(dir, 0o755)
}

func (s *Store) characterDir(character string) (string, error) {
	if err := validateCharacter(character); err != nil {
		return "", err
	}
	return filepath.Join(s.vaultRoot, character), nil
}

func (s *Store) openCharacterRoot(character string) (*os.Root, error) {
	dir, err := s.characterDir(character)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, model.ErrNotFound
		}
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, model.ErrPathEscape
	}
	if !info.IsDir() {
		return nil, model.ErrNotFound
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, mapRootError(err)
	}
	return root, nil
}

func validateCharacter(character string) error {
	if character == "" || character == "." || character == ".." || strings.HasPrefix(character, ".") {
		return model.ErrInvalidInput
	}
	for _, r := range character {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			continue
		}
		return model.ErrInvalidInput
	}
	return nil
}

func normalizeNoteRelPath(relPath string) (string, error) {
	if relPath == "" {
		return "", model.ErrInvalidInput
	}
	if strings.ContainsRune(relPath, 0) {
		return "", model.ErrPathEscape
	}
	normalized := strings.ReplaceAll(relPath, `\`, "/")
	if strings.HasPrefix(normalized, "/") {
		return "", model.ErrPathEscape
	}
	parts := strings.Split(normalized, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", model.ErrPathEscape
		}
		cleanParts = append(cleanParts, part)
	}
	if len(cleanParts) == 0 {
		return "", model.ErrPathEscape
	}
	clean := strings.Join(cleanParts, "/")
	if !strings.HasSuffix(strings.ToLower(clean), ".md") {
		clean += ".md"
	}
	return clean, nil
}

func validateWritableRelPath(relPath string) error {
	for _, segment := range strings.Split(relPath, "/") {
		if segment == ".git" || segment == ".obsidian" || strings.HasPrefix(segment, ".yui-tmp-") {
			return model.ErrInvalidInput
		}
	}
	return nil
}

func isValidCategory(category model.Category) bool {
	switch category {
	case model.CategoryCore,
		model.CategoryEpisodic,
		model.CategorySemantic,
		model.CategoryProcedural,
		model.CategoryProspective,
		model.CategoryDreams:
		return true
	default:
		return false
	}
}

func categoryFromRelPath(relPath string) (model.Category, error) {
	slash := strings.IndexByte(relPath, '/')
	if slash <= 0 {
		return "", model.ErrInvalidCategory
	}
	category := model.Category(relPath[:slash])
	if !isValidCategory(category) {
		return "", model.ErrInvalidCategory
	}
	return category, nil
}

func resolveCreateRelPath(req CreateNoteRequest, id string, now time.Time) (string, model.Category, error) {
	if req.RelPath != "" {
		rel, err := normalizeNoteRelPath(req.RelPath)
		if err != nil {
			return "", "", err
		}
		if err := validateWritableRelPath(rel); err != nil {
			return "", "", err
		}
		if policy.IsSoulPath(rel) {
			return "", "", model.ErrSoulReadOnly
		}
		category, err := categoryFromRelPath(rel)
		if err != nil {
			return "", "", err
		}
		if req.Category != "" && (!isValidCategory(req.Category) || req.Category != category) {
			return "", "", model.ErrInvalidCategory
		}
		return rel, category, nil
	}
	if !isValidCategory(req.Category) {
		return "", "", model.ErrInvalidCategory
	}
	slug := slugify(req.Slug)
	if slug == "" {
		slug = slugify(req.Title)
	}
	if slug == "" {
		slug = strings.ToLower(id)
	}
	var rel string
	switch req.Category {
	case model.CategoryEpisodic:
		date := now
		if req.OccurredAt != nil {
			date = *req.OccurredAt
		}
		rel = "episodic/" + date.Format("2006") + "/" + date.Format("01") + "/" + date.Format("2006-01-02") + "_" + slug + ".md"
	case model.CategoryDreams:
		if strings.TrimSpace(req.Slug) == "" && strings.TrimSpace(req.Title) == "" {
			rel = "dreams/" + now.Format("2006-01-02") + ".md"
		} else {
			rel = "dreams/" + slug + ".md"
		}
	default:
		rel = string(req.Category) + "/" + slug + ".md"
	}
	if err := validateWritableRelPath(rel); err != nil {
		return "", "", err
	}
	if policy.IsSoulPath(rel) {
		return "", "", model.ErrSoulReadOnly
	}
	return rel, req.Category, nil
}

func slugify(input string) string {
	normalized := strings.TrimSpace(normalizeText(input))
	var b strings.Builder
	lastSeparator := false
	for _, r := range normalized {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
			lastSeparator = false
		case r == '_' || r == '-':
			if b.Len() > 0 && !lastSeparator {
				b.WriteRune(r)
				lastSeparator = true
			}
		default:
			if b.Len() > 0 && !lastSeparator {
				b.WriteRune('-')
				lastSeparator = true
			}
		}
	}
	return strings.Trim(b.String(), "-_")
}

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

func (s *Store) prepareSupersedeWrites(root *os.Root, character string, ids []string, now time.Time, selfRel string) ([]pendingWrite, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(ids))
	ops := make([]pendingWrite, 0, len(ids))
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, model.ErrInvalidInput
		}
		target, err := findNoteByID(root, character, id)
		if err != nil {
			return nil, err
		}
		if policy.IsSoulPath(target.RelPath) {
			return nil, model.ErrSoulReadOnly
		}
		if selfRel != "" && target.RelPath == selfRel {
			return nil, model.ErrInvalidInput
		}
		if seen[target.RelPath] {
			continue
		}
		seen[target.RelPath] = true
		data, _, err := readRawFile(root, target.RelPath)
		if err != nil {
			return nil, err
		}
		parsed, err := parseMarkdown(data)
		if err != nil {
			return nil, err
		}
		fm := parsed.frontmatter
		if fm.ID == "" {
			fm.ID = ulid.Make().String()
		}
		applyFrontmatterDefaults(&fm, target.RelPath, parsed.body)
		if fm.InvalidAt == nil {
			invalidAt := now
			fm.InvalidAt = &invalidAt
		}
		fm.UpdatedAt = now
		rendered, err := renderMarkdown(&parsed, fm, parsed.body)
		if err != nil {
			return nil, err
		}
		ops = append(ops, pendingWrite{relPath: target.RelPath, content: rendered})
	}
	return ops, nil
}

func readNoteFromRoot(root *os.Root, character, relPath string, category model.Category) (model.Note, error) {
	data, info, err := readRawFile(root, relPath)
	if err != nil {
		return model.Note{}, err
	}
	parsed, err := parseMarkdown(data)
	if err != nil {
		return model.Note{}, err
	}
	fm := parsed.frontmatter
	applyFrontmatterDefaults(&fm, relPath, parsed.body)
	sum := sha256.Sum256(data)
	return model.Note{
		Character:   character,
		RelPath:     relPath,
		Category:    category,
		Frontmatter: fm,
		Body:        parsed.body,
		Wikilinks:   extractWikilinks(parsed.body),
		ContentHash: hex.EncodeToString(sum[:]),
		ModTime:     info.ModTime(),
		SizeBytes:   int64(len(data)),
	}, nil
}

func readRawFile(root *os.Root, relPath string) ([]byte, os.FileInfo, error) {
	f, err := root.Open(relPath)
	if err != nil {
		mapped := mapRootError(err)
		if errors.Is(mapped, os.ErrNotExist) {
			return nil, nil, model.ErrNotFound
		}
		return nil, nil, mapped
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, mapRootError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, model.ErrNotFound
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, mapRootError(err)
	}
	return data, info, nil
}

func listNotesFromRoot(root *os.Root, character string) ([]model.Note, error) {
	var notes []model.Note
	if err := walkNotes(root, character, ".", true, &notes); err != nil {
		return nil, err
	}
	sort.Slice(notes, func(i, j int) bool {
		return notes[i].RelPath < notes[j].RelPath
	})
	return notes, nil
}

func walkNotes(root *os.Root, character, dir string, top bool, notes *[]model.Note) error {
	f, err := root.Open(dir)
	if err != nil {
		mapped := mapRootError(err)
		if errors.Is(mapped, os.ErrNotExist) {
			if top {
				return nil
			}
			return model.ErrNotFound
		}
		return mapped
	}
	entries, readErr := f.ReadDir(-1)
	closeErr := f.Close()
	if readErr != nil {
		return mapRootError(readErr)
	}
	if closeErr != nil {
		return mapRootError(closeErr)
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == ".git" || name == ".obsidian" || name == ".yui-state.json" || strings.HasPrefix(name, ".yui-tmp-") {
			continue
		}
		rel := name
		if dir != "." {
			rel = dir + "/" + name
		}
		if top {
			if !entry.IsDir() || !isValidCategory(model.Category(name)) {
				continue
			}
		}
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if entry.IsDir() {
			if err := walkNotes(root, character, rel, false, notes); err != nil {
				return err
			}
			continue
		}
		if entry.Type()&os.ModeType != 0 {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		category, err := categoryFromRelPath(rel)
		if err != nil {
			continue
		}
		note, err := readNoteFromRoot(root, character, rel, category)
		if err != nil {
			if errors.Is(err, model.ErrPathEscape) || errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrInvalidFrontmatter) {
				continue
			}
			return err
		}
		*notes = append(*notes, note)
	}
	return nil
}

func findNoteByID(root *os.Root, character, id string) (model.Note, error) {
	notes, err := listNotesFromRoot(root, character)
	if err != nil {
		return model.Note{}, err
	}
	for _, note := range notes {
		if note.Frontmatter.ID == id {
			return note, nil
		}
	}
	return model.Note{}, model.ErrNotFound
}

type stagedWrite struct {
	tempRel   string
	targetRel string
}

func stageAndCommitWrites(root *os.Root, ops []pendingWrite) error {
	if len(ops) == 0 {
		return nil
	}
	staged := make([]stagedWrite, 0, len(ops))
	cleanup := func() {
		for _, item := range staged {
			_ = root.Remove(item.tempRel)
		}
	}
	for _, op := range ops {
		dir := path.Dir(op.relPath)
		if dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				cleanup()
				return mapRootError(err)
			}
		}
		suffix, err := tempSuffix()
		if err != nil {
			cleanup()
			return err
		}
		tempName := ".yui-tmp-" + suffix
		tempRel := tempName
		if dir != "." {
			tempRel = dir + "/" + tempName
		}
		f, err := root.OpenFile(tempRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			cleanup()
			return mapRootError(err)
		}
		writeErr := writeFileContent(f, op.content)
		closeErr := f.Close()
		if writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			_ = root.Remove(tempRel)
			cleanup()
			return mapRootError(writeErr)
		}
		staged = append(staged, stagedWrite{tempRel: tempRel, targetRel: op.relPath})
	}
	parentDirs := make([]string, 0, len(staged))
	seenDirs := make(map[string]bool, len(staged))
	for i, item := range staged {
		if err := root.Rename(item.tempRel, item.targetRel); err != nil {
			for _, remaining := range staged[i:] {
				_ = root.Remove(remaining.tempRel)
			}
			return mapRootError(err)
		}
		dir := path.Dir(item.targetRel)
		if !seenDirs[dir] {
			seenDirs[dir] = true
			parentDirs = append(parentDirs, dir)
		}
	}
	for _, dir := range parentDirs {
		dirFile, err := root.Open(dir)
		if err != nil {
			return mapRootError(err)
		}
		syncErr := dirFile.Sync()
		closeErr := dirFile.Close()
		if syncErr != nil {
			return mapRootError(syncErr)
		}
		if closeErr != nil {
			return mapRootError(closeErr)
		}
	}
	return nil
}

func writeFileContent(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func tempSuffix() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func mapRootError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, model.ErrPathEscape) {
		return model.ErrPathEscape
	}
	if strings.Contains(err.Error(), "path escapes from parent") {
		return model.ErrPathEscape
	}
	return err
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
