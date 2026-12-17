package index

import (
	"context"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
	"github.com/yw0nam/yui-memory/internal/policy"
	"github.com/yw0nam/yui-memory/internal/sanitize"
)

type candidate struct {
	key   noteKey
	note  model.Note
	score float64
	lane  string
	item  model.RecallItem
}

func buildRecallItem(note model.Note, lane string, score float64) model.RecallItem {
	recallPolicy := note.Frontmatter.RecallPolicy
	if recallPolicy == "" {
		recallPolicy = model.RecallPolicyNormal
	}
	tags := append([]string(nil), note.Frontmatter.Tags...)
	item := model.RecallItem{
		ID:              note.Frontmatter.ID,
		RelPath:         note.RelPath,
		Category:        note.Category,
		Title:           note.Frontmatter.Title,
		Body:            note.Body,
		SourceCharacter: note.Character,
		RecallPolicy:    recallPolicy,
		Lane:            lane,
		Score:           score,
		Tags:            tags,
		OccurredAt:      note.Frontmatter.OccurredAt,
		DueAt:           note.Frontmatter.DueAt,
		Status:          note.Frontmatter.Status,
	}
	item.TokenCount = estimateTokens(item.Body)
	return item
}

func sortCandidates(candidates []candidate) {
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.note.RelPath != b.note.RelPath {
			return a.note.RelPath < b.note.RelPath
		}
		if a.key.character != b.key.character {
			return a.key.character < b.key.character
		}
		return a.key.id < b.key.id
	})
}

func triggersMatch(triggers []string, queryNorm string) bool {
	if queryNorm == "" {
		return false
	}
	for _, trigger := range triggers {
		normalized := normalizeMatchText(strings.TrimSpace(trigger))
		if normalized != "" && strings.Contains(queryNorm, normalized) {
			return true
		}
	}
	return false
}

func rrfAdd(scores map[noteKey]float64, list []noteKey) {
	for rank, key := range list {
		scores[key] += 1.0 / float64(rrfK+rank+1)
	}
}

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
	byRel   map[string]int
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
		rows, err := s.readerQuery(ctx,
			`SELECT `+noteColumns+` FROM notes WHERE character = ? AND invalid_at IS NULL AND category != 'dreams' ORDER BY id`,
			character)
		if err != nil {
			return nil, err
		}
		loaded := &charCache{
			byID:  make(map[string]model.Note),
			byRel: make(map[string]int),
		}
		for rows.Next() {
			note, err := scanNote(rows)
			if err != nil {
				_ = rows.Close()
				return nil, err
			}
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
			loaded.entries = append(loaded.entries, entry)
			loaded.byID[note.Frontmatter.ID] = note
			loaded.byRel[strings.ToLower(cleanRelPath(note.RelPath))] = len(loaded.entries) - 1
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		lastLoaded = loaded
		s.genMu.Lock()
		if s.gens[character] != gen {
			s.genMu.Unlock()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		s.charMu.Lock()
		if existing, ok := s.charCache[character]; ok {
			s.charMu.Unlock()
			s.genMu.Unlock()
			return existing, nil
		}
		s.charCache[character] = loaded
		s.charMu.Unlock()
		s.genMu.Unlock()
		return loaded, nil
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

func (s *Store) searchFallback(ctx context.Context, chars []string, filter categoryFilter, shortTerms []string) ([]noteKey, error) {
	var list []noteKey
	seen := make(map[noteKey]struct{})
	type match struct {
		key   noteKey
		rank  int
		order int
	}
	for _, term := range shortTerms {
		normalizedTerm := normalizeMatchText(term)
		var matches []match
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
				rank := -1
				switch {
				case strings.Contains(entry.titleNorm, normalizedTerm):
					rank = 0
				case strings.Contains(entry.tagsNorm, normalizedTerm):
					rank = 1
				case strings.Contains(entry.triggersNorm, normalizedTerm):
					rank = 2
				}
				if rank >= 0 {
					matches = append(matches, match{key: entry.key, rank: rank, order: order})
				}
				order++
			}
		}
		sort.SliceStable(matches, func(i, j int) bool {
			if matches[i].rank != matches[j].rank {
				return matches[i].rank < matches[j].rank
			}
			return matches[i].order < matches[j].order
		})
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
	}
	return list, nil
}

func (s *Store) searchVector(ctx context.Context, chars []string, filter categoryFilter, vec []float32) ([]noteKey, error) {
	blob := encodeVector(vec)
	type hit struct {
		key  noteKey
		dist float64
	}
	var hits []hit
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
			hits = append(hits, hit{key: noteKey{character: char, id: id}, dist: dist})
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
	return list, nil
}

type cachedGraph struct {
	adj map[string][]string
	deg map[string]int
	rel map[string]string
	n   int
}

func (g *cachedGraph) isHub(id string) bool {
	rel := strings.ToLower(cleanRelPath(g.rel[id]))
	if rel == "semantic/user.md" || rel == "semantic/relationship.md" {
		return true
	}
	threshold := hubMinDegree
	if fraction := int(math.Floor(hubDegreeFraction * float64(g.n))); fraction > threshold {
		threshold = fraction
	}
	return g.deg[id] > threshold
}

func (g *cachedGraph) idf(id string) float64 {
	return math.Log(1 + float64(g.n)/(1+float64(g.deg[id])))
}

func (g *cachedGraph) normalizedIDF(id string) float64 {
	denom := math.Log(1 + float64(g.n))
	if denom <= 0 {
		return 0
	}
	return g.idf(id) / denom
}

func (s *Store) graphFor(ctx context.Context, character string) (*cachedGraph, error) {
	var lastLoaded *cachedGraph
	for attempt := 0; attempt < 3; attempt++ {
		s.graphMu.Lock()
		graph, ok := s.graphs[character]
		s.graphMu.Unlock()
		if ok {
			return graph, nil
		}
		gen := s.currentGen(character)
		loaded := &cachedGraph{
			adj: make(map[string][]string),
			deg: make(map[string]int),
			rel: make(map[string]string),
		}
		rows, err := s.readerQuery(ctx, `SELECT note_id, rel_path FROM notes WHERE character = ? AND invalid_at IS NULL AND category != 'dreams'`, character)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id, relPath string
			if err := rows.Scan(&id, &relPath); err != nil {
				_ = rows.Close()
				return nil, err
			}
			loaded.rel[id] = relPath
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
		loaded.n = len(loaded.rel)
		edgeRows, err := s.readerQuery(ctx, `SELECT src_note_id, dst_note_id FROM edges WHERE character = ?`, character)
		if err != nil {
			return nil, err
		}
		for edgeRows.Next() {
			var src, dst string
			if err := edgeRows.Scan(&src, &dst); err != nil {
				_ = edgeRows.Close()
				return nil, err
			}
			if _, ok := loaded.rel[src]; !ok {
				continue
			}
			if _, ok := loaded.rel[dst]; !ok {
				continue
			}
			loaded.adj[src] = append(loaded.adj[src], dst)
			loaded.adj[dst] = append(loaded.adj[dst], src)
		}
		if err := edgeRows.Err(); err != nil {
			_ = edgeRows.Close()
			return nil, err
		}
		_ = edgeRows.Close()
		for id, neighbors := range loaded.adj {
			loaded.deg[id] = len(neighbors)
		}
		lastLoaded = loaded
		s.genMu.Lock()
		if s.gens[character] != gen {
			s.genMu.Unlock()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		s.graphMu.Lock()
		if existing, ok := s.graphs[character]; ok {
			s.graphMu.Unlock()
			s.genMu.Unlock()
			return existing, nil
		}
		s.graphs[character] = loaded
		s.graphMu.Unlock()
		s.genMu.Unlock()
		return loaded, nil
	}
	if lastLoaded != nil {
		return lastLoaded, nil
	}
	return nil, errors.New("index: graph load retries exhausted")
}

type detEntry struct {
	key  noteKey
	item model.RecallItem
}

func (s *Store) deterministicEntries(ctx context.Context, req model.RecallQuery, chars []string, filter categoryFilter, sanitized string, now time.Time, remindWindow time.Duration) ([]detEntry, error) {
	var pinned, triggered, prospective []detEntry
	queryNorm := normalizeMatchText(sanitized)
	cutoff := now.Add(remindWindow)
	for _, character := range chars {
		cache, err := s.charCacheFor(ctx, character)
		if err != nil {
			return nil, err
		}
		for idx := range cache.entries {
			entry := &cache.entries[idx]
			note := entry.note
			if note.Category == model.CategoryCore &&
				note.Character == req.Principal.Character &&
				strings.EqualFold(cleanRelPath(note.RelPath), "core/PINNED.md") &&
				filter.allows(model.CategoryCore) {
				pinnedNote := note
				pinnedNote.Body = truncateToTokenCap(note.Body, pinnedTokenCap)
				pinned = append(pinned, detEntry{
					key:  entry.key,
					item: buildRecallItem(pinnedNote, "pinned", 1.0),
				})
			}
			triggerMatched := queryNorm != "" && triggersMatch(entry.triggerPatterns, queryNorm)
			switch note.Category {
			case model.CategoryProcedural:
				if triggerMatched && filter.allows(model.CategoryProcedural) {
					triggered = append(triggered, detEntry{key: entry.key, item: buildRecallItem(note, "trigger", 0.95)})
				}
			case model.CategoryProspective:
				if !filter.allows(model.CategoryProspective) || note.Frontmatter.Status != model.ProspectiveStatusOpen {
					continue
				}
				due := note.Frontmatter.DueAt != nil && !note.Frontmatter.DueAt.After(cutoff)
				if due || triggerMatched {
					prospective = append(prospective, detEntry{key: entry.key, item: buildRecallItem(note, "prospective", 0.9)})
				}
			}
		}
	}
	entries := make([]detEntry, 0, len(pinned)+len(triggered)+len(prospective))
	entries = append(entries, pinned...)
	entries = append(entries, triggered...)
	entries = append(entries, prospective...)
	return entries, nil
}

func (s *Store) Recall(ctx context.Context, req model.RecallQuery) (model.RecallResponse, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	resp := model.RecallResponse{Items: []model.RecallItem{}}
	sanitized := sanitize.CleanQuery(req.Query)
	resp.SanitizedQuery = sanitized
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	remindWindow := s.opts.RemindWindow
	if remindWindow <= 0 {
		remindWindow = defaultRemindWin
	}
	filter := newCategoryFilter(req.Categories)
	chars := policy.AllowedReadCharacters(req.Principal, req.IncludeCrossRead)
	degraded := false

	var deterministic []detEntry
	if len(chars) > 0 {
		var err error
		deterministic, err = s.deterministicEntries(ctx, req, chars, filter, sanitized, now, remindWindow)
		if err != nil {
			return resp, err
		}
	}

	seedScores := make(map[noteKey]float64)
	if len(chars) > 0 && sanitized != "" {
		ftsTerms, shortTerms := queryTokens(sanitized)
		if len(ftsTerms) > 0 {
			list, err := s.searchFTS(ctx, chars, filter, ftsTerms)
			if err != nil {
				return resp, err
			}
			rrfAdd(seedScores, list)
		}
		if len(shortTerms) > 0 {
			list, err := s.searchFallback(ctx, chars, filter, shortTerms)
			if err != nil {
				return resp, err
			}
			rrfAdd(seedScores, list)
		}
		if s.opts.Embedder != nil && s.opts.Embedder.Dim() > 0 && s.vecReady.Load() {
			embedCtx, cancelEmbed := context.WithTimeout(ctx, recallEmbedTimeout)
			raw, err := s.opts.Embedder.Embed(embedCtx, sanitized)
			cancelEmbed()
			if err != nil {
				degraded = true
			} else if vec, ok := l2Normalize(raw); !ok || len(vec) != s.opts.Embedder.Dim() {
				degraded = true
			} else {
				list, err := s.searchVector(ctx, chars, filter, vec)
				if err != nil {
					degraded = true
				} else {
					rrfAdd(seedScores, list)
				}
			}
		}
	}

	var candidates []candidate
	if len(seedScores) > 0 {
		keys := make([]noteKey, 0, len(seedScores))
		for key := range seedScores {
			keys = append(keys, key)
		}
		notes, err := s.notesByKeys(ctx, keys)
		if err != nil {
			return resp, err
		}
		for key, score := range seedScores {
			note, ok := notes[key]
			if !ok || !filter.allows(note.Category) {
				continue
			}
			candidates = append(candidates, candidate{key: key, note: note, score: score, lane: "hybrid"})
		}
		sortCandidates(candidates)
	}

	if len(candidates) > 0 {
		seedSet := make(map[noteKey]struct{}, len(candidates))
		for _, cand := range candidates {
			seedSet[cand.key] = struct{}{}
		}
		limit := graphSeedLimit
		if len(candidates) < limit {
			limit = len(candidates)
		}
		graphs := make(map[string]*cachedGraph)
		graphScores := make(map[noteKey]float64)
		addGraph := func(character, id string, score float64) {
			if id == "" {
				return
			}
			key := noteKey{character: character, id: id}
			if _, isSeed := seedSet[key]; isSeed {
				return
			}
			if current, ok := graphScores[key]; !ok || score > current {
				graphScores[key] = score
			}
		}
		for i := 0; i < limit; i++ {
			seed := candidates[i]
			char := seed.key.character
			g, ok := graphs[char]
			if !ok {
				var err error
				g, err = s.graphFor(ctx, char)
				if err != nil {
					return resp, err
				}
				graphs[char] = g
			}
			seedID := seed.key.id
			if _, exists := g.rel[seedID]; !exists {
				continue
			}
			for _, bridgeID := range g.adj[seedID] {
				if bridgeID == seedID {
					continue
				}
				if _, exists := g.rel[bridgeID]; !exists {
					continue
				}
				idfBridge := g.normalizedIDF(bridgeID)
				addGraph(char, bridgeID, graphHopScale*seed.score*idfBridge)
				if g.isHub(bridgeID) {
					continue
				}
				for _, targetID := range g.adj[bridgeID] {
					if targetID == seedID || targetID == bridgeID {
						continue
					}
					if _, exists := g.rel[targetID]; !exists {
						continue
					}
					addGraph(char, targetID, graphHopScale*0.5*seed.score*idfBridge*g.normalizedIDF(targetID))
				}
			}
		}
		if len(graphScores) > 0 {
			keys := make([]noteKey, 0, len(graphScores))
			for key := range graphScores {
				keys = append(keys, key)
			}
			notes, err := s.notesByKeys(ctx, keys)
			if err != nil {
				return resp, err
			}
			for key, score := range graphScores {
				note, ok := notes[key]
				if !ok || !filter.allows(note.Category) {
					continue
				}
				candidates = append(candidates, candidate{key: key, note: note, score: score, lane: "graph"})
			}
			sortCandidates(candidates)
		}
	}

	confirm := make(map[string]struct{}, len(req.ConfirmAskFirst))
	for _, id := range req.ConfirmAskFirst {
		confirm[id] = struct{}{}
	}
	if len(candidates) > 0 {
		kept := make([]candidate, 0, len(candidates))
		for _, cand := range candidates {
			item := buildRecallItem(cand.note, cand.lane, cand.score)
			_, confirmed := confirm[item.ID]
			filtered, keep := policy.FilterRecalledItem(req.Principal, item, req.Scope, req.Explicit, confirmed)
			if !keep {
				continue
			}
			if filtered.Redacted && filtered.TokenCount == 0 {
				filtered.TokenCount = estimateTokens(filtered.Title)
			}
			cand.item = filtered
			kept = append(kept, cand)
		}
		candidates = kept
	}

	topN := len(candidates)
	if topN > rerankLimit {
		topN = rerankLimit
	}
	if s.opts.Reranker != nil && topN > 0 && sanitized != "" {
		docs := make([]string, topN)
		for i := 0; i < topN; i++ {
			docs[i] = candidates[i].item.Title + "\n" + candidates[i].item.Body
		}
		rerankCtx, cancel := context.WithTimeout(ctx, rerankTimeout)
		scores, err := s.opts.Reranker.Rerank(rerankCtx, sanitized, docs)
		cancel()
		if err != nil {
			degraded = true
		} else if len(scores) > 0 {
			scoreByIndex := make(map[int]float64, len(scores))
			for _, score := range scores {
				if score.Index < 0 || score.Index >= topN {
					continue
				}
				if current, ok := scoreByIndex[score.Index]; !ok || score.Score > current {
					scoreByIndex[score.Index] = score.Score
				}
			}
			if len(scoreByIndex) > 0 {
				type ranked struct {
					cand  candidate
					index int
					score float64
					has   bool
				}
				top := make([]ranked, topN)
				for i := 0; i < topN; i++ {
					score, ok := scoreByIndex[i]
					updated := candidates[i]
					if ok {
						updated.score = score
					} else {
						updated.score = 0
					}
					updated.item.Score = updated.score
					top[i] = ranked{cand: updated, index: i, score: score, has: ok}
				}
				sort.SliceStable(top, func(i, j int) bool {
					if top[i].has != top[j].has {
						return top[i].has
					}
					if top[i].has && top[i].score != top[j].score {
						return top[i].score > top[j].score
					}
					return top[i].index < top[j].index
				})
				for i := 0; i < topN; i++ {
					candidates[i] = top[i].cand
				}
			}
		}
	}

	seen := make(map[noteKey]struct{}, len(deterministic)+len(candidates))
	items := make([]model.RecallItem, 0, len(deterministic)+len(candidates))
	totalTokens := 0
	addItem := func(key noteKey, item model.RecallItem) {
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		_, confirmed := confirm[item.ID]
		filtered, keep := policy.FilterRecalledItem(req.Principal, item, req.Scope, req.Explicit, confirmed)
		if !keep {
			return
		}
		if filtered.Redacted && filtered.TokenCount == 0 {
			filtered.TokenCount = estimateTokens(filtered.Title)
		}
		if totalTokens+filtered.TokenCount > maxTokens {
			return
		}
		totalTokens += filtered.TokenCount
		items = append(items, filtered)
	}
	for _, entry := range deterministic {
		addItem(entry.key, entry.item)
	}
	for _, cand := range candidates {
		addItem(cand.key, cand.item)
	}
	resp.Items = items
	resp.TotalTokens = totalTokens
	resp.Degraded = degraded
	resp.LatencyMS = time.Since(start).Milliseconds()
	return resp, nil
}
