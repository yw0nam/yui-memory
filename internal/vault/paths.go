package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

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
		return resolveExplicitCreateRelPath(req)
	}
	return resolveDefaultCreateRelPath(req, id, now)
}

func resolveExplicitCreateRelPath(req CreateNoteRequest) (string, model.Category, error) {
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

func resolveDefaultCreateRelPath(req CreateNoteRequest, id string, now time.Time) (string, model.Category, error) {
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

func resolveCreateTarget(root *os.Root, character string, req CreateNoteRequest, id, relPath string) (string, error) {
	if req.ID != "" {
		if _, err := findNoteByID(root, character, req.ID); err == nil {
			return "", model.ErrConflict
		} else if !errors.Is(err, model.ErrNotFound) {
			return "", err
		}
	}
	if _, err := root.Lstat(relPath); err == nil {
		if req.RelPath != "" || req.Slug != "" {
			return "", model.ErrConflict
		}
		suffix := strings.ToLower(id)
		if len(suffix) > 8 {
			suffix = suffix[len(suffix)-8:]
		}
		disambiguated := strings.TrimSuffix(relPath, ".md") + "-" + suffix + ".md"
		if _, err2 := root.Lstat(disambiguated); err2 == nil {
			return "", model.ErrConflict
		} else if mapped := mapRootError(err2); !errors.Is(mapped, os.ErrNotExist) {
			return "", mapped
		}
		return disambiguated, nil
	} else if mapped := mapRootError(err); !errors.Is(mapped, os.ErrNotExist) {
		return "", mapped
	}
	return relPath, nil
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
		op, err := supersedeWrite(root, target, now)
		if err != nil {
			return nil, err
		}
		ops = append(ops, op)
	}
	return ops, nil
}

func supersedeWrite(root *os.Root, target model.Note, now time.Time) (pendingWrite, error) {
	data, _, err := readRawFile(root, target.RelPath)
	if err != nil {
		return pendingWrite{}, err
	}
	parsed, err := parseMarkdown(data)
	if err != nil {
		return pendingWrite{}, err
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
		return pendingWrite{}, err
	}
	return pendingWrite{relPath: target.RelPath, content: rendered}, nil
}
