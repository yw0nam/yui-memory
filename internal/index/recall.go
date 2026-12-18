package index

import (
	"context"
	"sort"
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

type detEntry struct {
	key  noteKey
	item model.RecallItem
}

type deterministicLists struct {
	pinned      []detEntry
	triggered   []detEntry
	prospective []detEntry
}

func isPinnedNote(note model.Note, req model.RecallQuery, filter categoryFilter) bool {
	return note.Category == model.CategoryCore &&
		note.Character == req.Principal.Character &&
		strings.EqualFold(cleanRelPath(note.RelPath), "core/PINNED.md") &&
		filter.allows(model.CategoryCore)
}

func (l *deterministicLists) collectEntry(entry *cachedNote, req model.RecallQuery, filter categoryFilter, queryNorm string, cutoff, overdueFloor time.Time) {
	note := entry.note
	if isPinnedNote(note, req, filter) {
		pinnedNote := note
		pinnedNote.Body = truncateToTokenCap(note.Body, pinnedTokenCap)
		l.pinned = append(l.pinned, detEntry{
			key:  entry.key,
			item: buildRecallItem(pinnedNote, "pinned", 1.0),
		})
	}
	triggerMatched := queryNorm != "" && triggersMatch(entry.triggerPatterns, queryNorm)
	switch note.Category {
	case model.CategoryProcedural:
		if triggerMatched && filter.allows(model.CategoryProcedural) {
			l.triggered = append(l.triggered, detEntry{key: entry.key, item: buildRecallItem(note, "trigger", 0.95)})
		}
	case model.CategoryProspective:
		if !filter.allows(model.CategoryProspective) || note.Frontmatter.Status != model.ProspectiveStatusOpen {
			return
		}
		due := note.Frontmatter.DueAt != nil &&
			!note.Frontmatter.DueAt.After(cutoff) &&
			!note.Frontmatter.DueAt.Before(overdueFloor)
		if due || triggerMatched {
			l.prospective = append(l.prospective, detEntry{key: entry.key, item: buildRecallItem(note, "prospective", 0.9)})
		}
	}
}

func sortProspectiveEntries(entries []detEntry, now time.Time) {
	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].item.DueAt, entries[j].item.DueAt
		switch {
		case di != nil && dj != nil:
			distI := absDuration(di.Sub(now))
			distJ := absDuration(dj.Sub(now))
			if distI != distJ {
				return distI < distJ
			}
			if !di.Equal(*dj) {
				return di.After(*dj)
			}
			return entries[i].item.ID < entries[j].item.ID
		case di != nil && dj == nil:
			return true
		case di == nil && dj != nil:
			return false
		default:
			return entries[i].item.ID < entries[j].item.ID
		}
	})
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func (s *Store) deterministicEntries(ctx context.Context, req model.RecallQuery, settings recallWindow) ([]detEntry, error) {
	queryNorm := normalizeMatchText(settings.sanitized)
	cutoff := settings.now.Add(settings.remindWindow)
	overdueFloor := settings.now.Add(-settings.overdueGrace)
	var lists deterministicLists
	for _, character := range settings.chars {
		cache, err := s.charCacheFor(ctx, character)
		if err != nil {
			return nil, err
		}
		for idx := range cache.entries {
			lists.collectEntry(&cache.entries[idx], req, settings.filter, queryNorm, cutoff, overdueFloor)
		}
	}
	sortProspectiveEntries(lists.prospective, settings.now)
	entries := make([]detEntry, 0, len(lists.pinned)+len(lists.triggered)+len(lists.prospective))
	entries = append(entries, lists.pinned...)
	entries = append(entries, lists.triggered...)
	entries = append(entries, lists.prospective...)
	return entries, nil
}

type recallWindow struct {
	sanitized    string
	now          time.Time
	maxTokens    int
	remindWindow time.Duration
	overdueGrace time.Duration
	filter       categoryFilter
	chars        []string
}

func newRecallWindow(req model.RecallQuery, opts Options) recallWindow {
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxTokens
	}
	remindWindow := opts.RemindWindow
	if remindWindow <= 0 {
		remindWindow = defaultRemindWin
	}
	overdueGrace := opts.OverdueGrace
	if !opts.OverdueGraceSet && overdueGrace <= 0 {
		overdueGrace = defaultOverdueGrace
	}
	if overdueGrace < 0 {
		overdueGrace = 0
	}
	return recallWindow{
		sanitized:    sanitize.CleanQuery(req.Query),
		now:          now,
		maxTokens:    maxTokens,
		remindWindow: remindWindow,
		overdueGrace: overdueGrace,
		filter:       newCategoryFilter(req.Categories),
		chars:        policy.AllowedReadCharacters(req.Principal, req.IncludeCrossRead),
	}
}

func (s *Store) loadDeterministicEntries(ctx context.Context, req model.RecallQuery, settings recallWindow) ([]detEntry, error) {
	if len(settings.chars) == 0 {
		return nil, nil
	}
	return s.deterministicEntries(ctx, req, settings)
}

func (s *Store) addLexicalSeeds(ctx context.Context, scores map[noteKey]float64, settings recallWindow, ftsTerms, shortTerms []string) error {
	if len(ftsTerms) > 0 {
		list, err := s.searchFTS(ctx, settings.chars, settings.filter, ftsTerms)
		if err != nil {
			return err
		}
		rrfAdd(scores, list)
	}
	if len(shortTerms) > 0 {
		list, err := s.searchFallback(ctx, settings.chars, settings.filter, shortTerms)
		if err != nil {
			return err
		}
		rrfAdd(scores, list)
	}
	return nil
}

func (s *Store) addVectorSeeds(ctx context.Context, scores map[noteKey]float64, settings recallWindow) bool {
	if s.opts.Embedder == nil || s.opts.Embedder.Dim() <= 0 || !s.vecReady.Load() {
		return false
	}
	embedCtx, cancelEmbed := context.WithTimeout(ctx, recallEmbedTimeout)
	raw, err := s.opts.Embedder.Embed(embedCtx, settings.sanitized)
	cancelEmbed()
	if err != nil {
		return true
	}
	vec, ok := l2Normalize(raw)
	if !ok || len(vec) != s.opts.Embedder.Dim() {
		return true
	}
	list, err := s.searchVector(ctx, settings.chars, settings.filter, vec)
	if err != nil {
		return true
	}
	rrfAdd(scores, list)
	return false
}

func (s *Store) collectSeedScores(ctx context.Context, settings recallWindow) (map[noteKey]float64, bool, error) {
	scores := make(map[noteKey]float64)
	if len(settings.chars) == 0 || settings.sanitized == "" {
		return scores, false, nil
	}
	ftsTerms, shortTerms := queryTokens(settings.sanitized)
	if err := s.addLexicalSeeds(ctx, scores, settings, ftsTerms, shortTerms); err != nil {
		return nil, false, err
	}
	return scores, s.addVectorSeeds(ctx, scores, settings), nil
}

func (s *Store) seedCandidates(ctx context.Context, seedScores map[noteKey]float64, filter categoryFilter) ([]candidate, error) {
	if len(seedScores) == 0 {
		return nil, nil
	}
	keys := make([]noteKey, 0, len(seedScores))
	for key := range seedScores {
		keys = append(keys, key)
	}
	notes, err := s.notesByKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	var candidates []candidate
	for key, score := range seedScores {
		note, ok := notes[key]
		if !ok || !filter.allows(note.Category) {
			continue
		}
		candidates = append(candidates, candidate{key: key, note: note, score: score, lane: "hybrid"})
	}
	sortCandidates(candidates)
	return candidates, nil
}

func confirmSet(ids []string) map[string]struct{} {
	confirm := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		confirm[id] = struct{}{}
	}
	return confirm
}

func filterCandidatesByPolicy(req model.RecallQuery, confirm map[string]struct{}, candidates []candidate) []candidate {
	if len(candidates) == 0 {
		return candidates
	}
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
	return kept
}

type recallPacker struct {
	req         model.RecallQuery
	confirm     map[string]struct{}
	maxTokens   int
	seen        map[noteKey]struct{}
	items       []model.RecallItem
	totalTokens int
}

func (p *recallPacker) add(key noteKey, item model.RecallItem) {
	if _, ok := p.seen[key]; ok {
		return
	}
	p.seen[key] = struct{}{}
	_, confirmed := p.confirm[item.ID]
	filtered, keep := policy.FilterRecalledItem(p.req.Principal, item, p.req.Scope, p.req.Explicit, confirmed)
	if !keep {
		return
	}
	if filtered.Redacted && filtered.TokenCount == 0 {
		filtered.TokenCount = estimateTokens(filtered.Title)
	}
	if p.totalTokens+filtered.TokenCount > p.maxTokens {
		return
	}
	p.totalTokens += filtered.TokenCount
	p.items = append(p.items, filtered)
}

func packRecallItems(req model.RecallQuery, deterministic []detEntry, candidates []candidate, maxTokens int, confirm map[string]struct{}) ([]model.RecallItem, int) {
	packer := recallPacker{
		req:       req,
		confirm:   confirm,
		maxTokens: maxTokens,
		seen:      make(map[noteKey]struct{}, len(deterministic)+len(candidates)),
		items:     make([]model.RecallItem, 0, len(deterministic)+len(candidates)),
	}
	for _, entry := range deterministic {
		packer.add(entry.key, entry.item)
	}
	for _, cand := range candidates {
		packer.add(cand.key, cand.item)
	}
	return packer.items, packer.totalTokens
}

func (s *Store) Recall(ctx context.Context, req model.RecallQuery) (model.RecallResponse, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	resp := model.RecallResponse{Items: []model.RecallItem{}}
	settings := newRecallWindow(req, s.opts)
	resp.SanitizedQuery = settings.sanitized
	deterministic, err := s.loadDeterministicEntries(ctx, req, settings)
	if err != nil {
		return resp, err
	}
	seedScores, degraded, err := s.collectSeedScores(ctx, settings)
	if err != nil {
		return resp, err
	}
	candidates, err := s.seedCandidates(ctx, seedScores, settings.filter)
	if err != nil {
		return resp, err
	}
	candidates, err = s.expandGraph(ctx, candidates, settings.filter)
	if err != nil {
		return resp, err
	}
	confirm := confirmSet(req.ConfirmAskFirst)
	candidates = filterCandidatesByPolicy(req, confirm, candidates)
	candidates, rerankDegraded := s.rerankCandidates(ctx, candidates, settings.sanitized)
	if rerankDegraded {
		degraded = true
	}
	items, totalTokens := packRecallItems(req, deterministic, candidates, settings.maxTokens, confirm)
	resp.Items = items
	resp.TotalTokens = totalTokens
	resp.Degraded = degraded
	resp.LatencyMS = time.Since(start).Milliseconds()
	return resp, nil
}
