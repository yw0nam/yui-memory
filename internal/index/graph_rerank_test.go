package index

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

func TestRecallHubDampeningSpecialHubAndRareEntity(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	seed := makeNote("alice", "semantic/seed.md", model.CategorySemantic, "Orchid seed", "orchid")
	seed.Wikilinks = []model.Wikilink{link("semantic/user"), link("rare")}
	hub := makeNote("alice", "semantic/user.md", model.CategorySemantic, "User profile", "user hub")
	hub.Wikilinks = []model.Wikilink{link("z-hidden")}
	rare := makeNote("alice", "semantic/entities/rare.md", model.CategorySemantic, "Rare entity", "rare")
	rare.Wikilinks = []model.Wikilink{link("target-leaf")}
	leaf := makeNote("alice", "semantic/entities/target-leaf.md", model.CategorySemantic, "Target leaf", "leaf")
	hidden := makeNote("alice", "semantic/z-hidden.md", model.CategorySemantic, "Hidden z", "hidden")
	if err := store.Rebuild(ctx, "alice", []model.Note{seed, hub, rare, leaf, hidden}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "orchid"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if item, ok := findItem(res, "semantic/seed.md"); !ok || item.Lane != "hybrid" {
		t.Fatalf("seed = %#v, present=%v; want hybrid", item, ok)
	}
	if item, ok := findItem(res, "semantic/user.md"); !ok || item.Lane != "graph" {
		t.Fatalf("hub 1-hop = %#v, present=%v; want graph", item, ok)
	}
	if _, ok := findItem(res, "semantic/entities/rare.md"); !ok {
		t.Fatalf("rare 1-hop missing: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/entities/target-leaf.md"); !ok {
		t.Fatalf("rare-entity 2-hop target missing: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/z-hidden.md"); ok {
		t.Fatalf("2-hop through semantic/user.md hub was not blocked: %v", itemPaths(res))
	}
}

func TestRecallHubDampeningByDegree(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	seed := makeNote("alice", "semantic/seed2.md", model.CategorySemantic, "Jasmine seed", "jasmine")
	seed.Wikilinks = []model.Wikilink{link("hub2")}
	hub := makeNote("alice", "semantic/hub2.md", model.CategorySemantic, "Hub two", "hub")
	hub.Wikilinks = []model.Wikilink{link("hidden2")}
	hidden := makeNote("alice", "semantic/hidden2.md", model.CategorySemantic, "Hidden two", "hidden")
	notes := []model.Note{seed, hub, hidden}
	for i := 0; i < 16; i++ {
		extra := makeNote("alice", "semantic/extra-"+string(rune('a'+i))+".md", model.CategorySemantic, "Extra", "extra")
		extra.Wikilinks = []model.Wikilink{link("hub2")}
		notes = append(notes, extra)
	}
	if err := store.Rebuild(ctx, "alice", notes); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "jasmine"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if _, ok := findItem(res, "semantic/hub2.md"); !ok {
		t.Fatalf("degree hub 1-hop missing: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/hidden2.md"); ok {
		t.Fatalf("2-hop through degree hub was not blocked: %v", itemPaths(res))
	}
}

func TestRerankerTimeoutFallbackAndSuccess(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")
	notes := []model.Note{
		makeNote("alice", "semantic/one.md", model.CategorySemantic, "Coffee one", "coffee body one"),
		makeNote("alice", "semantic/two.md", model.CategorySemantic, "Coffee two", "coffee body two"),
		makeNote("alice", "semantic/three.md", model.CategorySemantic, "Coffee three", "coffee body three"),
	}
	baselineStore, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open(baseline) error = %v", err)
	}
	if err := baselineStore.Rebuild(ctx, "alice", notes); err != nil {
		t.Fatalf("Rebuild(baseline) error = %v", err)
	}
	baseRes, err := baselineStore.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall(baseline) error = %v", err)
	}
	basePaths := itemPaths(baseRes)
	if len(basePaths) != 3 {
		t.Fatalf("baseline paths = %v, want 3 items", basePaths)
	}
	if err := baselineStore.Close(); err != nil {
		t.Fatalf("Close(baseline) error = %v", err)
	}

	slow := &stubReranker{fn: func(c context.Context, _ string, _ []string) ([]model.RerankScore, error) {
		select {
		case <-c.Done():
			return nil, c.Err()
		case <-time.After(800 * time.Millisecond):
			return []model.RerankScore{{Index: 0, Score: 1}}, nil
		}
	}}
	slowStore, err := Open(dbPath, Options{Reranker: slow})
	if err != nil {
		t.Fatalf("Open(slow) error = %v", err)
	}
	start := time.Now()
	slowRes, err := slowStore.Recall(ctx, recallReq("alice", "coffee"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Recall(slow) error = %v", err)
	}
	if elapsed > 600*time.Millisecond {
		t.Fatalf("Recall(slow) took %v, want 300ms reranker timeout fallback", elapsed)
	}
	if !slowRes.Degraded {
		t.Fatal("Degraded = false, want true on reranker timeout")
	}
	if got := itemPaths(slowRes); !reflect.DeepEqual(got, basePaths) {
		t.Fatalf("timeout fallback order = %v, want baseline %v", got, basePaths)
	}
	if err := slowStore.Close(); err != nil {
		t.Fatalf("Close(slow) error = %v", err)
	}

	var seenDocs int
	fast := &stubReranker{fn: func(_ context.Context, query string, docs []string) ([]model.RerankScore, error) {
		if query != "coffee" {
			t.Errorf("rerank query = %q, want coffee", query)
		}
		seenDocs = len(docs)
		return []model.RerankScore{
			{Index: 2, Score: 0.99},
			{Index: 0, Score: 0.5},
			{Index: 1, Score: 0.1},
		}, nil
	}}
	fastStore, err := Open(dbPath, Options{Reranker: fast})
	if err != nil {
		t.Fatalf("Open(fast) error = %v", err)
	}
	fastRes, err := fastStore.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall(fast) error = %v", err)
	}
	if fastRes.Degraded {
		t.Fatal("Degraded = true for successful reranker")
	}
	if seenDocs != 3 {
		t.Fatalf("reranker docs = %d, want 3", seenDocs)
	}
	wantOrder := []string{basePaths[2], basePaths[0], basePaths[1]}
	if got := itemPaths(fastRes); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("reranked order = %v, want %v", got, wantOrder)
	}
	if err := fastStore.Close(); err != nil {
		t.Fatalf("Close(fast) error = %v", err)
	}

	errRerank := &stubReranker{fn: func(_ context.Context, _ string, _ []string) ([]model.RerankScore, error) {
		return nil, errors.New("rerank down")
	}}
	errStore, err := Open(dbPath, Options{Reranker: errRerank})
	if err != nil {
		t.Fatalf("Open(error reranker) error = %v", err)
	}
	defer errStore.Close()
	errRes, err := errStore.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall(error reranker) error = %v", err)
	}
	if !errRes.Degraded {
		t.Fatal("Degraded = false, want true on reranker error")
	}
	if got := itemPaths(errRes); !reflect.DeepEqual(got, basePaths) {
		t.Fatalf("error fallback order = %v, want baseline %v", got, basePaths)
	}
}

func TestRecallRerankerNeverReceivesRedactedBodies(t *testing.T) {
	ctx := context.Background()
	public := makeNote("alice", "semantic/public.md", model.CategorySemantic, "Coffee public", "PUBLIC_BODY_OK")
	ask := makeNote("alice", "semantic/ask.md", model.CategorySemantic, "Coffee ask", "SECRET_ASK_BODY_9f2")
	ask.Frontmatter.RecallPolicy = model.RecallPolicyAskFirst
	explicit := makeNote("alice", "semantic/explicit.md", model.CategorySemantic, "Coffee explicit", "SECRET_EXPLICIT_BODY")
	explicit.Frontmatter.RecallPolicy = model.RecallPolicyScopedExplicit
	crossPrivate := makeNote("bob", "semantic/privatecross.md", model.CategorySemantic, "Coffee cross", "SECRET_CROSS_BODY")
	crossPrivate.Frontmatter.Tags = []string{"private"}

	var seenDocs []string
	reranker := &stubReranker{fn: func(_ context.Context, _ string, docs []string) ([]model.RerankScore, error) {
		seenDocs = append([]string(nil), docs...)
		return nil, errors.New("stop rerank")
	}}
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{Reranker: reranker})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	if err := store.Rebuild(ctx, "alice", []model.Note{public, ask, explicit}); err != nil {
		t.Fatalf("Rebuild(alice) error = %v", err)
	}
	if err := store.Rebuild(ctx, "bob", []model.Note{crossPrivate}); err != nil {
		t.Fatalf("Rebuild(bob) error = %v", err)
	}
	req := recallReq("alice", "coffee")
	req.Principal.CrossRead = []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"public"}}}
	req.IncludeCrossRead = true
	res, err := store.Recall(ctx, req)
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if len(seenDocs) == 0 {
		t.Fatal("reranker received no docs")
	}
	joined := strings.Join(seenDocs, "\n---\n")
	for _, secret := range []string{"SECRET_ASK_BODY_9f2", "SECRET_EXPLICIT_BODY", "SECRET_CROSS_BODY"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("reranker docs leaked %q: %#v", secret, seenDocs)
		}
	}
	if !strings.Contains(joined, "PUBLIC_BODY_OK") {
		t.Fatalf("reranker docs missing public body: %#v", seenDocs)
	}
	askItem, ok := findItem(res, "semantic/ask.md")
	if !ok || !askItem.Redacted || askItem.Body != "" {
		t.Fatalf("ask_first item = %#v, present=%v; want redacted stub", askItem, ok)
	}
	if _, ok := findItem(res, "semantic/explicit.md"); ok {
		t.Fatalf("scoped_explicit note leaked: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/privatecross.md"); ok {
		t.Fatalf("disallowed cross-read note leaked: %v", itemPaths(res))
	}
}

func TestRecallSeedOutranksGraphNeighbor(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	seed := makeNote("alice", "semantic/seed.md", model.CategorySemantic, "Orchid seed", "orchid")
	seed.Wikilinks = []model.Wikilink{link("neighbor")}
	neighbor := makeNote("alice", "semantic/neighbor.md", model.CategorySemantic, "Neighbor", "neighbor body")
	notes := []model.Note{seed, neighbor}
	for i := 0; i < 10; i++ {
		notes = append(notes, makeNote("alice", fmt.Sprintf("semantic/filler-%02d.md", i), model.CategorySemantic, "Filler", "filler body"))
	}
	if err := store.Rebuild(ctx, "alice", notes); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "orchid"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	seedIdx, neighborIdx := -1, -1
	for i, item := range res.Items {
		switch item.RelPath {
		case "semantic/seed.md":
			seedIdx = i
		case "semantic/neighbor.md":
			neighborIdx = i
		}
	}
	if seedIdx < 0 || neighborIdx < 0 {
		t.Fatalf("missing seed or neighbor in %v", itemPaths(res))
	}
	if seedIdx > neighborIdx {
		t.Fatalf("graph neighbor outranked direct seed: %v", itemPaths(res))
	}
}
