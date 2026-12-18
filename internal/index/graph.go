package index

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"

	"github.com/yw0nam/yui-memory/internal/policy"
)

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

func (s *Store) loadGraphNodes(ctx context.Context, character string, loaded *cachedGraph) error {
	rows, err := s.readerQuery(ctx, `SELECT note_id, rel_path FROM notes WHERE character = ? AND invalid_at IS NULL AND category != 'dreams'`, character)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, relPath string
		if err := rows.Scan(&id, &relPath); err != nil {
			_ = rows.Close()
			return err
		}
		if policy.IsSoulPath(relPath) {
			continue
		}
		loaded.rel[id] = relPath
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	loaded.n = len(loaded.rel)
	return nil
}

func (s *Store) loadGraphEdges(ctx context.Context, character string, loaded *cachedGraph) error {
	rows, err := s.readerQuery(ctx, `SELECT src_note_id, dst_note_id FROM edges WHERE character = ?`, character)
	if err != nil {
		return err
	}
	for rows.Next() {
		var src, dst string
		if err := rows.Scan(&src, &dst); err != nil {
			_ = rows.Close()
			return err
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
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	for id, neighbors := range loaded.adj {
		loaded.deg[id] = len(neighbors)
	}
	return nil
}

func (s *Store) loadCachedGraph(ctx context.Context, character string) (*cachedGraph, error) {
	loaded := &cachedGraph{
		adj: make(map[string][]string),
		deg: make(map[string]int),
		rel: make(map[string]string),
	}
	if err := s.loadGraphNodes(ctx, character, loaded); err != nil {
		return nil, err
	}
	if err := s.loadGraphEdges(ctx, character, loaded); err != nil {
		return nil, err
	}
	return loaded, nil
}

func (s *Store) installGraph(ctx context.Context, character string, gen uint64, loaded *cachedGraph) (*cachedGraph, bool, error) {
	s.genMu.Lock()
	if s.gens[character] != gen {
		s.genMu.Unlock()
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	s.graphMu.Lock()
	if existing, ok := s.graphs[character]; ok {
		s.graphMu.Unlock()
		s.genMu.Unlock()
		return existing, false, nil
	}
	s.graphs[character] = loaded
	s.graphMu.Unlock()
	s.genMu.Unlock()
	return loaded, false, nil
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
		loaded, err := s.loadCachedGraph(ctx, character)
		if err != nil {
			return nil, err
		}
		lastLoaded = loaded
		graph, retry, err := s.installGraph(ctx, character, gen, loaded)
		if err != nil {
			return nil, err
		}
		if retry {
			continue
		}
		return graph, nil
	}
	if lastLoaded != nil {
		return lastLoaded, nil
	}
	return nil, errors.New("index: graph load retries exhausted")
}

func addGraphScore(graphScores map[noteKey]float64, seedSet map[noteKey]struct{}, character, id string, score float64) {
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

func expandSeedGraph(g *cachedGraph, character string, seed candidate, seedSet map[noteKey]struct{}, graphScores map[noteKey]float64) {
	seedID := seed.key.id
	if _, exists := g.rel[seedID]; !exists {
		return
	}
	for _, bridgeID := range g.adj[seedID] {
		if bridgeID == seedID {
			continue
		}
		if _, exists := g.rel[bridgeID]; !exists {
			continue
		}
		idfBridge := g.normalizedIDF(bridgeID)
		addGraphScore(graphScores, seedSet, character, bridgeID, graphHopScale*seed.score*idfBridge)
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
			score := graphHopScale * 0.5 * seed.score * idfBridge * g.normalizedIDF(targetID)
			addGraphScore(graphScores, seedSet, character, targetID, score)
		}
	}
}

func (s *Store) expandGraphSeeds(ctx context.Context, candidates []candidate, seedSet map[noteKey]struct{}) (map[noteKey]float64, error) {
	limit := graphSeedLimit
	if len(candidates) < limit {
		limit = len(candidates)
	}
	graphs := make(map[string]*cachedGraph)
	graphScores := make(map[noteKey]float64)
	for i := 0; i < limit; i++ {
		seed := candidates[i]
		character := seed.key.character
		g, ok := graphs[character]
		if !ok {
			var err error
			g, err = s.graphFor(ctx, character)
			if err != nil {
				return nil, err
			}
			graphs[character] = g
		}
		expandSeedGraph(g, character, seed, seedSet, graphScores)
	}
	return graphScores, nil
}

func (s *Store) expandGraph(ctx context.Context, candidates []candidate, filter categoryFilter) ([]candidate, error) {
	if len(candidates) == 0 {
		return candidates, nil
	}
	seedSet := make(map[noteKey]struct{}, len(candidates))
	for _, cand := range candidates {
		seedSet[cand.key] = struct{}{}
	}
	graphScores, err := s.expandGraphSeeds(ctx, candidates, seedSet)
	if err != nil {
		return nil, err
	}
	if len(graphScores) == 0 {
		return candidates, nil
	}
	keys := make([]noteKey, 0, len(graphScores))
	for key := range graphScores {
		keys = append(keys, key)
	}
	notes, err := s.notesByKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	for key, score := range graphScores {
		note, ok := notes[key]
		if !ok || !filter.allows(note.Category) {
			continue
		}
		candidates = append(candidates, candidate{key: key, note: note, score: score, lane: "graph"})
	}
	sortCandidates(candidates)
	return candidates, nil
}

type rerankRanked struct {
	cand  candidate
	index int
	score float64
	has   bool
}

func reorderCandidates(candidates []candidate, topN int, scoreByIndex map[int]float64) {
	top := make([]rerankRanked, topN)
	for i := 0; i < topN; i++ {
		score, ok := scoreByIndex[i]
		updated := candidates[i]
		if ok {
			updated.score = score
		} else {
			updated.score = 0
		}
		updated.item.Score = updated.score
		top[i] = rerankRanked{cand: updated, index: i, score: score, has: ok}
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

func (s *Store) rerankCandidates(ctx context.Context, candidates []candidate, sanitized string) ([]candidate, bool) {
	topN := len(candidates)
	if topN > rerankLimit {
		topN = rerankLimit
	}
	if s.opts.Reranker == nil || topN == 0 || sanitized == "" {
		return candidates, false
	}
	docs := make([]string, topN)
	for i := 0; i < topN; i++ {
		docs[i] = candidates[i].item.Title + "\n" + candidates[i].item.Body
	}
	rerankCtx, cancel := context.WithTimeout(ctx, rerankTimeout)
	scores, err := s.opts.Reranker.Rerank(rerankCtx, sanitized, docs)
	cancel()
	if err != nil {
		return candidates, true
	}
	if len(scores) == 0 {
		return candidates, false
	}
	scoreByIndex := make(map[int]float64, len(scores))
	for _, score := range scores {
		if score.Index < 0 || score.Index >= topN {
			continue
		}
		if current, ok := scoreByIndex[score.Index]; !ok || score.Score > current {
			scoreByIndex[score.Index] = score.Score
		}
	}
	if len(scoreByIndex) == 0 {
		return candidates, false
	}
	reorderCandidates(candidates, topN, scoreByIndex)
	return candidates, false
}
