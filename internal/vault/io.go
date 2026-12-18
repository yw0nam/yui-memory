package vault

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

func readNoteFromRoot(root *os.Root, character, relPath string, category model.Category, loc *time.Location) (model.Note, error) {
	data, info, err := readRawFile(root, relPath)
	if err != nil {
		return model.Note{}, err
	}
	parsed, err := parseMarkdownInLocation(data, loc)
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

func listNotesFromRoot(root *os.Root, character string, loc *time.Location) ([]model.Note, int, error) {
	var notes []model.Note
	invalidCount := 0
	if err := walkNotes(root, character, ".", true, loc, &notes, &invalidCount); err != nil {
		return nil, 0, err
	}
	sort.Slice(notes, func(i, j int) bool {
		return notes[i].RelPath < notes[j].RelPath
	})
	return notes, invalidCount, nil
}

func walkNotes(root *os.Root, character, dir string, top bool, loc *time.Location, notes *[]model.Note, invalidCount *int) error {
	entries, err := readDirEntries(root, dir, top)
	if err != nil || entries == nil {
		return err
	}
	for _, entry := range entries {
		if err := visitWalkEntry(root, character, dir, top, loc, entry, notes, invalidCount); err != nil {
			return err
		}
	}
	return nil
}

func readDirEntries(root *os.Root, dir string, top bool) ([]os.DirEntry, error) {
	f, err := root.Open(dir)
	if err != nil {
		mapped := mapRootError(err)
		if errors.Is(mapped, os.ErrNotExist) {
			if top {
				return nil, nil
			}
			return nil, model.ErrNotFound
		}
		return nil, mapped
	}
	entries, readErr := f.ReadDir(-1)
	closeErr := f.Close()
	if readErr != nil {
		return nil, mapRootError(readErr)
	}
	if closeErr != nil {
		return nil, mapRootError(closeErr)
	}
	return entries, nil
}

func visitWalkEntry(root *os.Root, character, dir string, top bool, loc *time.Location, entry os.DirEntry, notes *[]model.Note, invalidCount *int) error {
	name := entry.Name()
	if isIgnoredWalkName(name) {
		return nil
	}
	rel := name
	if dir != "." {
		rel = dir + "/" + name
	}
	if top && (!entry.IsDir() || !isValidCategory(model.Category(name))) {
		return nil
	}
	if entry.Type()&os.ModeSymlink != 0 {
		return nil
	}
	if entry.IsDir() {
		return walkNotes(root, character, rel, false, loc, notes, invalidCount)
	}
	if entry.Type()&os.ModeType != 0 {
		return nil
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") {
		return nil
	}
	category, err := categoryFromRelPath(rel)
	if err != nil {
		return nil
	}
	note, err := readNoteFromRoot(root, character, rel, category, loc)
	if err != nil {
		if errors.Is(err, model.ErrInvalidFrontmatter) {
			if invalidCount != nil {
				*invalidCount++
			}
			return nil
		}
		if errors.Is(err, model.ErrPathEscape) || errors.Is(err, model.ErrNotFound) {
			return nil
		}
		return err
	}
	*notes = append(*notes, note)
	return nil
}

func isIgnoredWalkName(name string) bool {
	return model.IsIgnoredSegment(name)
}

func findNoteByID(root *os.Root, character, id string, loc *time.Location) (model.Note, error) {
	notes, _, err := listNotesFromRoot(root, character, loc)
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

func hardDeleteNoteFromRoot(root *os.Root, rel string, data []byte, loc *time.Location) (DeleteResult, error) {
	id := ""
	if parsed, parseErr := parseMarkdownInLocation(data, loc); parseErr == nil {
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

type stagedWrite struct {
	tempRel   string
	targetRel string
}

func stageNoteWrites(root *os.Root, relPath string, rendered []byte, superOps []pendingWrite) error {
	ops := make([]pendingWrite, 0, 1+len(superOps))
	ops = append(ops, pendingWrite{relPath: relPath, content: rendered})
	ops = append(ops, superOps...)
	return stageAndCommitWrites(root, ops)
}

func stageAndCommitWrites(root *os.Root, ops []pendingWrite) error {
	if len(ops) == 0 {
		return nil
	}
	staged, err := stageWriteOps(root, ops)
	if err != nil {
		return err
	}
	if err := commitStagedWrites(root, staged); err != nil {
		return err
	}
	return syncStagedParentDirs(root, staged)
}

func stageWriteOps(root *os.Root, ops []pendingWrite) ([]stagedWrite, error) {
	staged := make([]stagedWrite, 0, len(ops))
	for _, op := range ops {
		item, err := stageWriteOp(root, op)
		if err != nil {
			cleanupStagedWrites(root, staged)
			return nil, err
		}
		staged = append(staged, item)
	}
	return staged, nil
}

func stageWriteOp(root *os.Root, op pendingWrite) (stagedWrite, error) {
	dir := path.Dir(op.relPath)
	if dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return stagedWrite{}, mapRootError(err)
		}
	}
	suffix, err := tempSuffix()
	if err != nil {
		return stagedWrite{}, err
	}
	tempRel := ".yui-tmp-" + suffix
	if dir != "." {
		tempRel = dir + "/" + tempRel
	}
	f, err := root.OpenFile(tempRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return stagedWrite{}, mapRootError(err)
	}
	writeErr := writeFileContent(f, op.content)
	closeErr := f.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		_ = root.Remove(tempRel)
		return stagedWrite{}, mapRootError(writeErr)
	}
	return stagedWrite{tempRel: tempRel, targetRel: op.relPath}, nil
}

func cleanupStagedWrites(root *os.Root, staged []stagedWrite) {
	for _, item := range staged {
		_ = root.Remove(item.tempRel)
	}
}

func commitStagedWrites(root *os.Root, staged []stagedWrite) error {
	for i, item := range staged {
		if err := root.Rename(item.tempRel, item.targetRel); err != nil {
			for _, remaining := range staged[i:] {
				_ = root.Remove(remaining.tempRel)
			}
			return mapRootError(err)
		}
	}
	return nil
}

func syncStagedParentDirs(root *os.Root, staged []stagedWrite) error {
	seenDirs := make(map[string]bool, len(staged))
	for _, item := range staged {
		dir := path.Dir(item.targetRel)
		if seenDirs[dir] {
			continue
		}
		seenDirs[dir] = true
		if err := syncRootDir(root, dir); err != nil {
			return err
		}
	}
	return nil
}

func syncRootDir(root *os.Root, dir string) error {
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
