package index

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
)

type cachedNote struct {
	note            model.Note
	key             noteKey
	titleNorm       string
	tagsNorm        string
	triggersNorm    string
	triggerPatterns []string
}

type charCache struct {
	entries []cachedNote
	byID    map[string]model.Note
}

func cachedNoteFor(note model.Note) cachedNote {
	entry := cachedNote{
		note:         note,
		key:          noteKey{character: note.Character, id: note.Frontmatter.ID},
		titleNorm:    normalizeMatchText(note.Frontmatter.Title),
		tagsNorm:     normalizeMatchText(strings.Join(note.Frontmatter.Tags, "\n")),
		triggersNorm: normalizeMatchText(strings.Join(note.Frontmatter.Triggers, "\n")),
	}
	for _, trigger := range note.Frontmatter.Triggers {
		normalized := normalizeMatchText(strings.TrimSpace(trigger))
		if normalized != "" {
			entry.triggerPatterns = append(entry.triggerPatterns, normalized)
		}
	}
	return entry
}

func (s *Store) loadCharCache(ctx context.Context, character string) (*charCache, error) {
	rows, err := s.readerQuery(ctx,
		`SELECT `+noteColumns+` FROM notes WHERE character = ? AND invalid_at IS NULL AND category != 'dreams' ORDER BY id`,
		character)
	if err != nil {
		return nil, err
	}
	loaded := &charCache{
		byID: make(map[string]model.Note),
	}
	for rows.Next() {
		note, err := scanNote(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		if policy.IsSoulPath(note.RelPath) {
			continue
		}
		loaded.entries = append(loaded.entries, cachedNoteFor(note))
		loaded.byID[note.Frontmatter.ID] = note
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	return loaded, nil
}

func (s *Store) installCharCache(ctx context.Context, character string, gen uint64, loaded *charCache) (*charCache, bool, error) {
	s.genMu.Lock()
	if s.gens[character] != gen {
		s.genMu.Unlock()
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	s.charMu.Lock()
	if existing, ok := s.charCache[character]; ok {
		s.charMu.Unlock()
		s.genMu.Unlock()
		return existing, false, nil
	}
	s.charCache[character] = loaded
	s.charMu.Unlock()
	s.genMu.Unlock()
	return loaded, false, nil
}

func (s *Store) charCacheFor(ctx context.Context, character string) (*charCache, error) {
	var lastLoaded *charCache
	for attempt := 0; attempt < 3; attempt++ {
		s.charMu.RLock()
		cache, ok := s.charCache[character]
		s.charMu.RUnlock()
		if ok {
			return cache, nil
		}
		gen := s.currentGen(character)
		loaded, err := s.loadCharCache(ctx, character)
		if err != nil {
			return nil, err
		}
		lastLoaded = loaded
		cache, retry, err := s.installCharCache(ctx, character, gen, loaded)
		if err != nil {
			return nil, err
		}
		if retry {
			continue
		}
		return cache, nil
	}
	if lastLoaded != nil {
		return lastLoaded, nil
	}
	return nil, errors.New("index: cache load retries exhausted")
}

func (s *Store) notesByKeys(ctx context.Context, keys []noteKey) (map[noteKey]model.Note, error) {
	out := make(map[noteKey]model.Note, len(keys))
	caches := make(map[string]*charCache)
	for _, key := range keys {
		if key.character == "" || key.id == "" {
			continue
		}
		cache, ok := caches[key.character]
		if !ok {
			var err error
			cache, err = s.charCacheFor(ctx, key.character)
			if err != nil {
				return nil, err
			}
			caches[key.character] = cache
		}
		if note, ok := cache.byID[key.id]; ok {
			out[key] = note
		}
	}
	return out, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func stringArgs(values []string) []any {
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return args
}

func (s *Store) searchFTS(ctx context.Context, chars []string, filter categoryFilter, terms []string) ([]noteKey, error) {
	args := []any{buildFTSQuery(terms)}
	args = append(args, stringArgs(chars)...)
	where := `notes_fts MATCH ? AND n.invalid_at IS NULL AND n.character IN (` + placeholders(len(chars)) + `)`
	catSQL, catArgs := filter.sqlClause("n")
	where += catSQL
	args = append(args, catArgs...)
	query := `SELECT n.character, n.note_id FROM notes_fts JOIN notes n ON n.id = notes_fts.rowid WHERE ` +
		where + ` ORDER BY bm25(notes_fts), n.id LIMIT ` + strconv.Itoa(ftsResultLimit)
	rows, err := s.readerQuery(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []noteKey
	seen := make(map[noteKey]struct{})
	for rows.Next() {
		var character, id string
		if err := rows.Scan(&character, &id); err != nil {
			return nil, err
		}
		key := noteKey{character: character, id: id}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		list = append(list, key)
	}
	return list, rows.Err()
}

type fallbackMatch struct {
	key   noteKey
	rank  int
	order int
}

func fallbackRank(entry *cachedNote, normalizedTerm string) int {
	switch {
	case strings.Contains(entry.titleNorm, normalizedTerm):
		return 0
	case strings.Contains(entry.tagsNorm, normalizedTerm):
		return 1
	case strings.Contains(entry.triggersNorm, normalizedTerm):
		return 2
	}
	return -1
}

func (s *Store) collectFallbackMatches(ctx context.Context, chars []string, filter categoryFilter, normalizedTerm string) ([]fallbackMatch, error) {
	var matches []fallbackMatch
	order := 0
	for _, character := range chars {
		cache, err := s.charCacheFor(ctx, character)
		if err != nil {
			return nil, err
		}
		for idx := range cache.entries {
			entry := &cache.entries[idx]
			if !filter.allows(entry.note.Category) {
				order++
				continue
			}
			if rank := fallbackRank(entry, normalizedTerm); rank >= 0 {
				matches = append(matches, fallbackMatch{key: entry.key, rank: rank, order: order})
			}
			order++
		}
	}
	return matches, nil
}

func sortFallbackMatches(matches []fallbackMatch) {
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].rank != matches[j].rank {
			return matches[i].rank < matches[j].rank
		}
		return matches[i].order < matches[j].order
	})
}

func appendFallbackMatches(list []noteKey, seen map[noteKey]struct{}, matches []fallbackMatch) []noteKey {
	for i, m := range matches {
		if i >= fallbackResultLimit {
			break
		}
		if _, ok := seen[m.key]; ok {
			continue
		}
		seen[m.key] = struct{}{}
		list = append(list, m.key)
	}
	return list
}

func (s *Store) searchFallback(ctx context.Context, chars []string, filter categoryFilter, shortTerms []string) ([]noteKey, error) {
	var list []noteKey
	seen := make(map[noteKey]struct{})
	for _, term := range shortTerms {
		matches, err := s.collectFallbackMatches(ctx, chars, filter, normalizeMatchText(term))
		if err != nil {
			return nil, err
		}
		sortFallbackMatches(matches)
		list = appendFallbackMatches(list, seen, matches)
	}
	return list, nil
}

type vectorHit struct {
	key  noteKey
	dist float64
}

func rankVectorHits(hits []vectorHit) []noteKey {
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].dist != hits[j].dist {
			return hits[i].dist < hits[j].dist
		}
		if hits[i].key.character != hits[j].key.character {
			return hits[i].key.character < hits[j].key.character
		}
		return hits[i].key.id < hits[j].key.id
	})
	list := make([]noteKey, 0, len(hits))
	seen := make(map[noteKey]struct{}, len(hits))
	for _, h := range hits {
		if _, ok := seen[h.key]; ok {
			continue
		}
		seen[h.key] = struct{}{}
		list = append(list, h.key)
	}
	return list
}

func (s *Store) searchVector(ctx context.Context, chars []string, filter categoryFilter, vec []float32) ([]noteKey, error) {
	blob := encodeVector(vec)
	var hits []vectorHit
	var firstErr error
	for _, character := range chars {
		catSQL, catArgs := filter.sqlClause("n")
		query := `SELECT n.character, n.note_id, v.distance FROM notes_vec v JOIN notes n ON n.id = v.note_id WHERE v.character = ? AND v.embedding MATCH ? AND k = ? AND n.invalid_at IS NULL AND n.character = ?` +
			catSQL + ` ORDER BY v.distance`
		args := []any{character, blob, vecKNN, character}
		args = append(args, catArgs...)
		rows, err := s.readerQuery(ctx, query, args...)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for rows.Next() {
			var char, id string
			var dist float64
			if err := rows.Scan(&char, &id, &dist); err != nil {
				_ = rows.Close()
				return nil, err
			}
			hits = append(hits, vectorHit{key: noteKey{character: char, id: id}, dist: dist})
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	if len(hits) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return rankVectorHits(hits), nil
}
