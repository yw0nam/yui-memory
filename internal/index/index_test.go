package index

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

func noteID(character, relPath string) string {
	return "id-" + character + "-" + strings.ReplaceAll(relPath, "/", "-")
}

func makeNote(character, relPath string, category model.Category, title, body string) model.Note {
	return model.Note{
		Character: character,
		RelPath:   relPath,
		Category:  category,
		Frontmatter: model.Frontmatter{
			ID:           noteID(character, relPath),
			Title:        title,
			RecallPolicy: model.RecallPolicyNormal,
		},
		Body: body,
	}
}

func recallReq(character, query string) model.RecallQuery {
	return model.RecallQuery{
		Principal: model.Principal{Character: character},
		Query:     query,
		Scope:     model.ScopePrivate,
		MaxTokens: 4000,
	}
}

func itemPaths(res model.RecallResponse) []string {
	out := make([]string, 0, len(res.Items))
	for _, item := range res.Items {
		out = append(out, item.RelPath)
	}
	return out
}

func findItem(res model.RecallResponse, relPath string) (model.RecallItem, bool) {
	for _, item := range res.Items {
		if item.RelPath == relPath {
			return item, true
		}
	}
	return model.RecallItem{}, false
}

type stubEmbedder struct {
	model string
	dim   int
	fn    func(ctx context.Context, text string) ([]float32, error)
	calls atomic.Int64
}

func (s *stubEmbedder) Model() string { return s.model }
func (s *stubEmbedder) Dim() int      { return s.dim }
func (s *stubEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	s.calls.Add(1)
	if s.fn != nil {
		return s.fn(ctx, text)
	}
	return make([]float32, s.dim), nil
}

type stubReranker struct {
	fn func(ctx context.Context, query string, docs []string) ([]model.RerankScore, error)
}

func (s *stubReranker) Rerank(ctx context.Context, query string, docs []string) ([]model.RerankScore, error) {
	return s.fn(ctx, query, docs)
}

func TestRebuildParityUpsertAndDelete(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")
	notes := []model.Note{
		makeNote("alice", "semantic/coffee.md", model.CategorySemantic, "Morning coffee", "coffee ritual with pour over"),
		makeNote("alice", "semantic/tea.md", model.CategorySemantic, "Evening tea", "tea ceremony"),
	}

	store, err := Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Rebuild(ctx, "alice", notes); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	first, err := store.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if got := itemPaths(first); len(got) != 1 || got[0] != "semantic/coffee.md" {
		t.Fatalf("Recall() paths = %v, want [semantic/coffee.md]", got)
	}
	if first.Items[0].Lane != "hybrid" {
		t.Fatalf("Lane = %q, want hybrid", first.Items[0].Lane)
	}
	if first.Items[0].SourceCharacter != "alice" {
		t.Fatalf("SourceCharacter = %q, want alice", first.Items[0].SourceCharacter)
	}
	path, err := store.ResolvePathByID(ctx, "alice", noteID("alice", "semantic/coffee.md"))
	if err != nil || path != "semantic/coffee.md" {
		t.Fatalf("ResolvePathByID() = %q, %v; want semantic/coffee.md, nil", path, err)
	}
	if _, err := store.ResolvePathByID(ctx, "alice", "missing-id"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("ResolvePathByID(missing) error = %v, want ErrNotFound", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(dbPath + suffix)
	}
	store, err = Open(dbPath, Options{})
	if err != nil {
		t.Fatalf("Open() after delete error = %v", err)
	}
	if err := store.Rebuild(ctx, "alice", notes); err != nil {
		t.Fatalf("Rebuild() after delete error = %v", err)
	}
	second, err := store.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall() after rebuild error = %v", err)
	}
	if !reflect.DeepEqual(first.Items, second.Items) || first.TotalTokens != second.TotalTokens ||
		first.SanitizedQuery != second.SanitizedQuery || first.Degraded != second.Degraded {
		t.Fatalf("rebuild parity mismatch:\nfirst=%#v\nsecond=%#v", first, second)
	}

	updated := makeNote("alice", "semantic/coffee.md", model.CategorySemantic, "Espresso machine", "espresso machine notes")
	if err := store.UpsertNote(ctx, updated); err != nil {
		t.Fatalf("UpsertNote() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "espresso"))
	if err != nil {
		t.Fatalf("Recall(espresso) error = %v", err)
	}
	if item, ok := findItem(res, "semantic/coffee.md"); !ok || item.Title != "Espresso machine" {
		t.Fatalf("Recall(espresso) = %#v, want updated coffee note", res.Items)
	}
	res, err = store.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall(coffee) error = %v", err)
	}
	if _, ok := findItem(res, "semantic/coffee.md"); ok {
		t.Fatalf("Recall(coffee) returned stale body after upsert: %#v", res.Items)
	}

	if err := store.DeleteNote(ctx, "alice", "semantic/coffee.md", false); err != nil {
		t.Fatalf("DeleteNote(soft) error = %v", err)
	}
	res, err = store.Recall(ctx, recallReq("alice", "espresso"))
	if err != nil {
		t.Fatalf("Recall after soft delete error = %v", err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("Recall after soft delete = %#v, want empty", res.Items)
	}
	if _, err := store.ResolvePathByID(ctx, "alice", updated.Frontmatter.ID); err != nil {
		t.Fatalf("ResolvePathByID after soft delete error = %v, want path retained", err)
	}

	if err := store.DeleteNote(ctx, "alice", "semantic/coffee.md", true); err != nil {
		t.Fatalf("DeleteNote(hard) error = %v", err)
	}
	if _, err := store.ResolvePathByID(ctx, "alice", updated.Frontmatter.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("ResolvePathByID after hard delete error = %v, want ErrNotFound", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestRecallCJKTriggersAndShortFallback(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	ja := makeNote("alice", "semantic/ja.md", model.CategorySemantic, "東京タワー", "東京タワーでデートした")
	ja.Frontmatter.Tags = []string{"旅行"}
	ko := makeNote("alice", "semantic/ko.md", model.CategorySemantic, "서울 여행", "서울에서 커피를 마셨다")
	en := makeNote("alice", "semantic/en.md", model.CategorySemantic, "Morning coffee", "morning coffee ritual")
	cat := makeNote("alice", "semantic/cat.md", model.CategorySemantic, "猫が好き", "ねこ")
	cat.Frontmatter.Tags = []string{"ペット"}
	misc := makeNote("alice", "semantic/misc.md", model.CategorySemantic, "Other", "nothing here")
	misc.Frontmatter.Triggers = []string{"締め切り"}
	if err := store.Rebuild(ctx, "alice", []model.Note{ja, ko, en, cat, misc}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}

	tests := []struct {
		query string
		want  string
	}{
		{query: "東京タ", want: "semantic/ja.md"},
		{query: "東京", want: "semantic/ja.md"},
		{query: "서울에", want: "semantic/ko.md"},
		{query: "서울", want: "semantic/ko.md"},
		{query: "coffee", want: "semantic/en.md"},
		{query: "猫", want: "semantic/cat.md"},
		{query: "ペッ", want: "semantic/cat.md"},
		{query: "締め", want: "semantic/misc.md"},
	}
	for _, tt := range tests {
		res, err := store.Recall(ctx, recallReq("alice", tt.query))
		if err != nil {
			t.Fatalf("Recall(%q) error = %v", tt.query, err)
		}
		if _, ok := findItem(res, tt.want); !ok {
			t.Errorf("Recall(%q) paths = %v, want %s", tt.query, itemPaths(res), tt.want)
		}
	}
	res, err := store.Recall(ctx, recallReq("alice", "zzzz"))
	if err != nil {
		t.Fatalf("Recall(zzzz) error = %v", err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("Recall(zzzz) = %v, want no items", itemPaths(res))
	}
}

func TestRecallDeterministicLanes(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	pinned := makeNote("alice", "core/PINNED.md", model.CategoryCore, "Pinned", strings.Repeat("p", 3000))
	proc := makeNote("alice", "procedural/deadline.md", model.CategoryProcedural, "Deadline response", "stay calm")
	proc.Frontmatter.Triggers = []string{"締め切り", "deadline"}
	dueSoon := makeNote("alice", "prospective/due-soon.md", model.CategoryProspective, "Call friend", "remember call")
	dueSoon.Frontmatter.Status = model.ProspectiveStatusOpen
	dueSoon.Frontmatter.DueAt = timePtr(now.Add(12 * time.Hour))
	far := makeNote("alice", "prospective/far.md", model.CategoryProspective, "Far future", "far future")
	far.Frontmatter.Status = model.ProspectiveStatusOpen
	far.Frontmatter.DueAt = timePtr(now.Add(48 * time.Hour))
	farTrigger := makeNote("alice", "prospective/far-trigger.md", model.CategoryProspective, "Triggered future", "triggered future")
	farTrigger.Frontmatter.Status = model.ProspectiveStatusOpen
	farTrigger.Frontmatter.DueAt = timePtr(now.Add(72 * time.Hour))
	farTrigger.Frontmatter.Triggers = []string{"anniversary"}
	completed := makeNote("alice", "prospective/completed.md", model.CategoryProspective, "Done", "already done")
	completed.Frontmatter.Status = model.ProspectiveStatusCompleted
	completed.Frontmatter.DueAt = timePtr(now.Add(time.Hour))

	if err := store.Rebuild(ctx, "alice", []model.Note{pinned, proc, dueSoon, far, farTrigger, completed}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	req := recallReq("alice", "明日は締め切り DEADLINE")
	req.Now = now
	res, err := store.Recall(ctx, req)
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	pinnedItem, ok := findItem(res, "core/PINNED.md")
	if !ok || pinnedItem.Lane != "pinned" {
		t.Fatalf("pinned item = %#v, present=%v; want lane pinned", pinnedItem, ok)
	}
	if pinnedItem.TokenCount > 400 || len([]rune(pinnedItem.Body)) >= 3000 {
		t.Fatalf("pinned item not capped: tokens=%d bodyRunes=%d", pinnedItem.TokenCount, len([]rune(pinnedItem.Body)))
	}
	procItem, ok := findItem(res, "procedural/deadline.md")
	if !ok || procItem.Lane != "trigger" {
		t.Fatalf("procedural trigger item = %#v, present=%v; want lane trigger", procItem, ok)
	}
	dueItem, ok := findItem(res, "prospective/due-soon.md")
	if !ok || dueItem.Lane != "prospective" {
		t.Fatalf("due prospective item = %#v, present=%v; want lane prospective", dueItem, ok)
	}
	for _, absent := range []string{"prospective/far.md", "prospective/far-trigger.md", "prospective/completed.md"} {
		if _, ok := findItem(res, absent); ok {
			t.Errorf("unexpected deterministic item %s in %v", absent, itemPaths(res))
		}
	}

	req2 := recallReq("alice", "anniversary")
	req2.Now = now
	res2, err := store.Recall(ctx, req2)
	if err != nil {
		t.Fatalf("Recall(anniversary) error = %v", err)
	}
	if item, ok := findItem(res2, "prospective/far-trigger.md"); !ok || item.Lane != "prospective" {
		t.Fatalf("triggered prospective item = %#v, present=%v; want lane prospective", item, ok)
	}
}

func timePtr(t time.Time) *time.Time { return &t }

func TestRecallExcludesStaleDreamsAndAppliesPolicy(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	staleAt := time.Now().Add(-time.Hour).UTC()

	active := makeNote("alice", "semantic/active.md", model.CategorySemantic, "Coffee active", "coffee active body")
	active.Frontmatter.Tags = []string{"public"}
	stale := makeNote("alice", "semantic/stale.md", model.CategorySemantic, "Coffee stale", "coffee stale body")
	stale.Frontmatter.InvalidAt = &staleAt
	dream := makeNote("alice", "dreams/2026-12-16.md", model.CategoryDreams, "Coffee dream", "coffee dream body")
	ask := makeNote("alice", "semantic/ask.md", model.CategorySemantic, "Coffee ask", "secret ask body")
	ask.Frontmatter.RecallPolicy = model.RecallPolicyAskFirst
	explicit := makeNote("alice", "semantic/explicit.md", model.CategorySemantic, "Coffee explicit", "explicit body")
	explicit.Frontmatter.RecallPolicy = model.RecallPolicyScopedExplicit
	implicit := makeNote("alice", "semantic/implicit.md", model.CategorySemantic, "Coffee implicit", "implicit body")
	implicit.Frontmatter.RecallPolicy = model.RecallPolicyScopedImplicit
	crossPublic := makeNote("bob", "semantic/cross.md", model.CategorySemantic, "Coffee cross", "cross body")
	crossPublic.Frontmatter.Tags = []string{"public"}
	crossPrivate := makeNote("bob", "semantic/privatecross.md", model.CategorySemantic, "Coffee privatecross", "private cross body")
	crossPrivate.Frontmatter.Tags = []string{"private"}
	if err := store.Rebuild(ctx, "alice", []model.Note{active, stale, dream, ask, explicit, implicit}); err != nil {
		t.Fatalf("Rebuild(alice) error = %v", err)
	}
	if err := store.Rebuild(ctx, "bob", []model.Note{crossPublic, crossPrivate}); err != nil {
		t.Fatalf("Rebuild(bob) error = %v", err)
	}

	res, err := store.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if _, ok := findItem(res, "semantic/active.md"); !ok {
		t.Fatalf("active note missing from %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/stale.md"); ok {
		t.Fatalf("stale note leaked into %v", itemPaths(res))
	}
	if _, ok := findItem(res, "dreams/2026-12-16.md"); ok {
		t.Fatalf("dream note leaked into %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/explicit.md"); ok {
		t.Fatalf("scoped_explicit note leaked without explicit flag: %v", itemPaths(res))
	}
	askItem, ok := findItem(res, "semantic/ask.md")
	if !ok || !askItem.Redacted || askItem.Body != "" || askItem.Title != "Coffee ask" {
		t.Fatalf("ask_first item = %#v, present=%v; want redacted stub", askItem, ok)
	}
	if _, ok := findItem(res, "semantic/implicit.md"); !ok {
		t.Fatalf("scoped_implicit note missing in private scope: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/cross.md"); ok {
		t.Fatalf("cross-read note leaked without include_cross_read: %v", itemPaths(res))
	}

	reqConfirm := recallReq("alice", "coffee")
	reqConfirm.ConfirmAskFirst = []string{ask.Frontmatter.ID}
	resConfirm, err := store.Recall(ctx, reqConfirm)
	if err != nil {
		t.Fatalf("Recall(confirm) error = %v", err)
	}
	if item, ok := findItem(resConfirm, "semantic/ask.md"); !ok || item.Redacted || item.Body != "secret ask body" {
		t.Fatalf("confirmed ask_first item = %#v, present=%v; want full body", item, ok)
	}

	reqExplicit := recallReq("alice", "coffee")
	reqExplicit.Explicit = true
	resExplicit, err := store.Recall(ctx, reqExplicit)
	if err != nil {
		t.Fatalf("Recall(explicit) error = %v", err)
	}
	if _, ok := findItem(resExplicit, "semantic/explicit.md"); !ok {
		t.Fatalf("scoped_explicit note missing when explicit: %v", itemPaths(resExplicit))
	}

	reqGroup := recallReq("alice", "coffee")
	reqGroup.Scope = model.ScopeGroup
	resGroup, err := store.Recall(ctx, reqGroup)
	if err != nil {
		t.Fatalf("Recall(group) error = %v", err)
	}
	if _, ok := findItem(resGroup, "semantic/implicit.md"); ok {
		t.Fatalf("scoped_implicit note leaked in group scope: %v", itemPaths(resGroup))
	}

	reqCross := recallReq("alice", "coffee")
	reqCross.Principal.CrossRead = []model.CrossReadRule{{Character: "bob", AllowedTags: []string{"public"}}}
	reqCross.IncludeCrossRead = true
	resCross, err := store.Recall(ctx, reqCross)
	if err != nil {
		t.Fatalf("Recall(cross) error = %v", err)
	}
	crossItem, ok := findItem(resCross, "semantic/cross.md")
	if !ok || crossItem.SourceCharacter != "bob" {
		t.Fatalf("cross-read item = %#v, present=%v; want source bob", crossItem, ok)
	}
	if _, ok := findItem(resCross, "semantic/privatecross.md"); ok {
		t.Fatalf("cross-read tag-disallowed note leaked: %v", itemPaths(resCross))
	}
}

func TestRecallSanitizesQuery(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	coffee := makeNote("alice", "semantic/coffee.md", model.CategorySemantic, "Coffee", "coffee notes")
	tool := makeNote("alice", "semantic/tool.md", model.CategorySemantic, "ToolMemory", "secret tool")
	if err := store.Rebuild(ctx, "alice", []model.Note{coffee, tool}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	raw := "hello\n<client_context>\ntool: memory_search\n</client_context>\ncoffee time"
	res, err := store.Recall(ctx, recallReq("alice", raw))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if res.SanitizedQuery != "hello\n\ncoffee time" {
		t.Fatalf("SanitizedQuery = %q, want %q", res.SanitizedQuery, "hello\n\ncoffee time")
	}
	if _, ok := findItem(res, "semantic/coffee.md"); !ok {
		t.Fatalf("coffee note missing after sanitize: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/tool.md"); ok {
		t.Fatalf("client_context noise matched tool note: %v", itemPaths(res))
	}

	noiseOnly, err := store.Recall(ctx, recallReq("alice", "<client_context>\ntool: memory_search\n</client_context>"))
	if err != nil {
		t.Fatalf("Recall(noise only) error = %v", err)
	}
	if noiseOnly.SanitizedQuery != "" || len(noiseOnly.Items) != 0 {
		t.Fatalf("noise-only recall = %#v, want empty sanitized query and items", noiseOnly)
	}
}

func link(target string) model.Wikilink {
	return model.Wikilink{Target: target, Raw: "[[" + target + "]]"}
}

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

func TestRecallVectorHybridOfflineAndDegraded(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")
	staleAt := time.Now().Add(-time.Hour).UTC()
	embedder := &stubEmbedder{model: "stub-v1", dim: 4, fn: func(_ context.Context, text string) ([]float32, error) {
		switch {
		case strings.Contains(text, "vectorcue"), strings.Contains(text, "alpha"), strings.Contains(text, "stale"), strings.Contains(text, "dream"):
			return []float32{1, 0, 0, 0}, nil
		case strings.Contains(text, "beta"):
			return []float32{0, 1, 0, 0}, nil
		default:
			return []float32{0, 0, 1, 0}, nil
		}
	}}
	store, err := Open(dbPath, Options{Embedder: embedder})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	a := makeNote("alice", "semantic/a.md", model.CategorySemantic, "Alpha", "alpha body")
	b := makeNote("alice", "semantic/b.md", model.CategorySemantic, "Beta", "beta body")
	stale := makeNote("alice", "semantic/stale.md", model.CategorySemantic, "Stale alpha", "stale")
	stale.Frontmatter.InvalidAt = &staleAt
	dream := makeNote("alice", "dreams/2026-12-16.md", model.CategoryDreams, "Dream alpha", "dream")
	if err := store.Rebuild(ctx, "alice", []model.Note{a, b, stale, dream}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "vectorcue"))
	if err != nil {
		t.Fatalf("Recall(vectorcue) error = %v", err)
	}
	if len(res.Items) == 0 || res.Items[0].RelPath != "semantic/a.md" {
		t.Fatalf("vector recall items = %#v, want semantic/a.md first", res.Items)
	}
	if _, ok := findItem(res, "semantic/stale.md"); ok {
		t.Fatalf("stale note leaked into vector recall: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "dreams/2026-12-16.md"); ok {
		t.Fatalf("dream note leaked into vector recall: %v", itemPaths(res))
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	offline, err := Open(filepath.Join(t.TempDir(), "offline.db"), Options{})
	if err != nil {
		t.Fatalf("Open(offline) error = %v", err)
	}
	if err := offline.Rebuild(ctx, "alice", []model.Note{a, b}); err != nil {
		t.Fatalf("Rebuild(offline) error = %v", err)
	}
	offlineRes, err := offline.Recall(ctx, recallReq("alice", "alpha"))
	if err != nil {
		t.Fatalf("Recall(offline) error = %v", err)
	}
	if _, ok := findItem(offlineRes, "semantic/a.md"); !ok || offlineRes.Degraded {
		t.Fatalf("offline recall = %#v, want semantic/a.md and Degraded=false", offlineRes)
	}
	if err := offline.Close(); err != nil {
		t.Fatalf("Close(offline) error = %v", err)
	}

	failing := &stubEmbedder{model: "fail", dim: 4, fn: func(_ context.Context, _ string) ([]float32, error) {
		return nil, errors.New("embedder offline")
	}}
	degradedStore, err := Open(filepath.Join(t.TempDir(), "degraded.db"), Options{Embedder: failing})
	if err != nil {
		t.Fatalf("Open(degraded) error = %v", err)
	}
	defer degradedStore.Close()
	if err := degradedStore.Rebuild(ctx, "alice", []model.Note{a}); err != nil {
		t.Fatalf("Rebuild(degraded) error = %v", err)
	}
	degradedRes, err := degradedStore.Recall(ctx, recallReq("alice", "alpha"))
	if err != nil {
		t.Fatalf("Recall(degraded) error = %v", err)
	}
	if _, ok := findItem(degradedRes, "semantic/a.md"); !ok {
		t.Fatalf("degraded lexical recall missing note: %v", itemPaths(degradedRes))
	}
	if !degradedRes.Degraded {
		t.Fatal("Degraded = false, want true after embedder failure")
	}
}

func TestAsyncDimensionDriftRebuildAndCleanClose(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")
	notes := []model.Note{
		makeNote("alice", "semantic/a.md", model.CategorySemantic, "Alpha", "alpha body"),
		makeNote("alice", "semantic/b.md", model.CategorySemantic, "Beta", "beta body"),
	}
	first := &stubEmbedder{model: "m1", dim: 4, fn: func(_ context.Context, _ string) ([]float32, error) {
		return []float32{1, 0, 0, 0}, nil
	}}
	store, err := Open(dbPath, Options{Embedder: first})
	if err != nil {
		t.Fatalf("Open(m1) error = %v", err)
	}
	if err := store.Rebuild(ctx, "alice", notes); err != nil {
		t.Fatalf("Rebuild(m1) error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close(m1) error = %v", err)
	}

	gate := make(chan struct{})
	var noteCalls atomic.Int64
	second := &stubEmbedder{model: "m2", dim: 8, fn: func(c context.Context, text string) ([]float32, error) {
		if strings.Contains(text, "QUERY") {
			return []float32{1, 0, 0, 0, 0, 0, 0, 0}, nil
		}
		noteCalls.Add(1)
		select {
		case <-gate:
		case <-c.Done():
			return nil, c.Err()
		}
		if strings.Contains(text, "Alpha") {
			return []float32{1, 0, 0, 0, 0, 0, 0, 0}, nil
		}
		return []float32{0, 1, 0, 0, 0, 0, 0, 0}, nil
	}}
	start := time.Now()
	driftStore, err := Open(dbPath, Options{Embedder: second})
	if err != nil {
		t.Fatalf("Open(m2) error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Open(m2) took %v, want async return while drift rebuild blocked", elapsed)
	}
	lexical, err := driftStore.Recall(ctx, recallReq("alice", "QUERY alpha"))
	if err != nil {
		t.Fatalf("Recall(lexical during drift) error = %v", err)
	}
	if _, ok := findItem(lexical, "semantic/a.md"); !ok {
		t.Fatalf("FTS recall failed during drift rebuild: %v", itemPaths(lexical))
	}
	close(gate)

	deadline := time.Now().Add(3 * time.Second)
	var vectorRes model.RecallResponse
	for time.Now().Before(deadline) {
		vectorRes, err = driftStore.Recall(ctx, recallReq("alice", "QUERY vectoronly"))
		if err != nil {
			t.Fatalf("Recall(vector during drift) error = %v", err)
		}
		if len(vectorRes.Items) > 0 && vectorRes.Items[0].RelPath == "semantic/a.md" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(vectorRes.Items) == 0 || vectorRes.Items[0].RelPath != "semantic/a.md" {
		t.Fatalf("vector recall after async drift rebuild = %#v, want semantic/a.md", vectorRes.Items)
	}
	if err := driftStore.Close(); err != nil {
		t.Fatalf("Close(m2) error = %v", err)
	}

	var reopenedNoteCalls atomic.Int64
	third := &stubEmbedder{model: "m2", dim: 8, fn: func(_ context.Context, text string) ([]float32, error) {
		if !strings.Contains(text, "QUERY") {
			reopenedNoteCalls.Add(1)
		}
		if strings.Contains(text, "Alpha") {
			return []float32{1, 0, 0, 0, 0, 0, 0, 0}, nil
		}
		return []float32{0, 1, 0, 0, 0, 0, 0, 0}, nil
	}}
	reopened, err := Open(dbPath, Options{Embedder: third})
	if err != nil {
		t.Fatalf("Open(reopened) error = %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if calls := reopenedNoteCalls.Load(); calls != 0 {
		t.Fatalf("reopened store re-embedded %d notes, want metadata persisted with no drift", calls)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close(reopened) error = %v", err)
	}

	// Close must cancel and await a blocked background drift rebuild.
	blockPath := filepath.Join(t.TempDir(), "block.db")
	base := &stubEmbedder{model: "b1", dim: 4, fn: func(_ context.Context, _ string) ([]float32, error) {
		return []float32{1, 0, 0, 0}, nil
	}}
	baseStore, err := Open(blockPath, Options{Embedder: base})
	if err != nil {
		t.Fatalf("Open(base) error = %v", err)
	}
	if err := baseStore.Rebuild(ctx, "alice", []model.Note{notes[0]}); err != nil {
		t.Fatalf("Rebuild(base) error = %v", err)
	}
	if err := baseStore.Close(); err != nil {
		t.Fatalf("Close(base) error = %v", err)
	}
	started := make(chan struct{}, 1)
	blocking := &stubEmbedder{model: "b2", dim: 8, fn: func(c context.Context, _ string) ([]float32, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-c.Done():
			return nil, c.Err()
		case <-time.After(10 * time.Second):
			return []float32{1, 0, 0, 0, 0, 0, 0, 0}, nil
		}
	}}
	blockStore, err := Open(blockPath, Options{Embedder: blocking})
	if err != nil {
		t.Fatalf("Open(blocking) error = %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("background drift rebuild did not start")
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- blockStore.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close(blocking) error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close() did not cancel and await blocked drift rebuild")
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

func TestHardDeletePurgesCanaryBytes(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")
	const canary = "CANARY_PURGE_ME_7b1c"
	embedder := &stubEmbedder{model: "e", dim: 4, fn: func(_ context.Context, _ string) ([]float32, error) {
		return []float32{1, 0, 0, 0}, nil
	}}
	store, err := Open(dbPath, Options{Embedder: embedder})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	canaryNote := makeNote("alice", "semantic/canary.md", model.CategorySemantic, "Canary "+canary, "payload "+canary)
	canaryNote.Frontmatter.Tags = []string{canary}
	canaryNote.Frontmatter.Triggers = []string{canary}
	canaryNote.Wikilinks = []model.Wikilink{link("other")}
	other := makeNote("alice", "semantic/other.md", model.CategorySemantic, "Other note", "unaffected body")
	if err := store.Rebuild(ctx, "alice", []model.Note{canaryNote, other}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", canary))
	if err != nil {
		t.Fatalf("Recall(canary) error = %v", err)
	}
	if _, ok := findItem(res, "semantic/canary.md"); !ok {
		t.Fatalf("canary note missing before delete: %v", itemPaths(res))
	}
	if err := store.DeleteNote(ctx, "alice", "semantic/canary.md", true); err != nil {
		t.Fatalf("DeleteNote(hard) error = %v", err)
	}
	assertNoCanaryBytes(t, dbPath, canary)
	if _, err := store.ResolvePathByID(ctx, "alice", canaryNote.Frontmatter.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("ResolvePathByID after hard delete error = %v, want ErrNotFound", err)
	}
	res, err = store.Recall(ctx, recallReq("alice", canary))
	if err != nil {
		t.Fatalf("Recall(after delete) error = %v", err)
	}
	if _, ok := findItem(res, "semantic/canary.md"); ok {
		t.Fatalf("canary note still recallable after hard delete: %v", itemPaths(res))
	}
	res, err = store.Recall(ctx, recallReq("alice", "unaffected"))
	if err != nil {
		t.Fatalf("Recall(other) error = %v", err)
	}
	if _, ok := findItem(res, "semantic/other.md"); !ok {
		t.Fatalf("other note disappeared after hard delete: %v", itemPaths(res))
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	assertNoCanaryBytes(t, dbPath, canary)
}

func assertNoCanaryBytes(t *testing.T, dbPath, canary string) {
	t.Helper()
	for _, path := range []string{dbPath, dbPath + "-wal"} {
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if bytes.Contains(data, []byte(canary)) {
			t.Fatalf("%s still contains canary bytes after hard delete", path)
		}
	}
}

func TestRecallPacksGreedilyWithinMaxTokens(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	huge := makeNote("alice", "semantic/huge.md", model.CategorySemantic, "Coffee huge", strings.Repeat("x", 4000))
	small := makeNote("alice", "semantic/small.md", model.CategorySemantic, "Coffee small", "small coffee")
	if err := store.Rebuild(ctx, "alice", []model.Note{huge, small}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	req := recallReq("alice", "coffee")
	req.MaxTokens = 20
	res, err := store.Recall(ctx, req)
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if res.TotalTokens > 20 {
		t.Fatalf("TotalTokens = %d, want <= 20", res.TotalTokens)
	}
	if _, ok := findItem(res, "semantic/huge.md"); ok {
		t.Fatalf("huge note should not fit budget: %v", itemPaths(res))
	}
	smallItem, ok := findItem(res, "semantic/small.md")
	if !ok {
		t.Fatalf("small note should fit remaining budget: %v", itemPaths(res))
	}
	if smallItem.TokenCount != res.TotalTokens {
		t.Fatalf("small TokenCount = %d, TotalTokens = %d; want equal", smallItem.TokenCount, res.TotalTokens)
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

func TestRecallVectorPerCharacterPartition(t *testing.T) {
	ctx := context.Background()
	embedder := &stubEmbedder{model: "part-v1", dim: 4, fn: func(_ context.Context, text string) ([]float32, error) {
		switch {
		case strings.Contains(text, "vectorcrowd"):
			return []float32{1, 0, 0, 0}, nil
		case strings.Contains(text, "Alpha"):
			return []float32{0.8, 0.6, 0, 0}, nil
		default:
			return []float32{1, 0, 0, 0}, nil
		}
	}}
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{Embedder: embedder})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	alpha := makeNote("alice", "semantic/a.md", model.CategorySemantic, "Alpha", "alpha body")
	if err := store.Rebuild(ctx, "alice", []model.Note{alpha}); err != nil {
		t.Fatalf("Rebuild(alice) error = %v", err)
	}
	other := make([]model.Note, 0, 30)
	for i := 0; i < 30; i++ {
		note := makeNote("bob", fmt.Sprintf("semantic/beta-%02d.md", i), model.CategorySemantic, fmt.Sprintf("Beta %02d", i), "beta body")
		other = append(other, note)
	}
	if err := store.Rebuild(ctx, "bob", other); err != nil {
		t.Fatalf("Rebuild(bob) error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "vectorcrowd"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if _, ok := findItem(res, "semantic/a.md"); !ok {
		t.Fatalf("alice vector match crowded out by other character vectors: %v", itemPaths(res))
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

func TestConcurrentRecallAndUpsert(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	initial := []model.Note{
		makeNote("alice", "semantic/note-00.md", model.CategorySemantic, "Coffee zero", "coffee body zero"),
		makeNote("alice", "semantic/note-01.md", model.CategorySemantic, "Coffee one", "coffee body one"),
		makeNote("alice", "semantic/note-02.md", model.CategorySemantic, "Coffee two", "coffee body two"),
	}
	if err := store.Rebuild(ctx, "alice", initial); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if _, err := store.Recall(ctx, recallReq("alice", fmt.Sprintf("coffee %d", (g+i)%3))); err != nil {
					errCh <- err
					return
				}
			}
		}(g)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 15; i++ {
			note := makeNote("alice", fmt.Sprintf("semantic/note-%02d.md", i%5), model.CategorySemantic,
				fmt.Sprintf("Coffee update %d", i), fmt.Sprintf("coffee body %d", i))
			if err := store.UpsertNote(ctx, note); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent Recall/Upsert error = %v", err)
		}
	}
	final := makeNote("alice", "semantic/final.md", model.CategorySemantic, "Zebra final", "zebra final body")
	if err := store.UpsertNote(ctx, final); err != nil {
		t.Fatalf("UpsertNote(final) error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "zebra"))
	if err != nil {
		t.Fatalf("Recall(zebra) error = %v", err)
	}
	if _, ok := findItem(res, "semantic/final.md"); !ok {
		t.Fatalf("final upsert missing after concurrent run: %v", itemPaths(res))
	}
}

func TestRecallShortLatinNoFallbackButCJKFallback(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	latin := makeNote("alice", "semantic/latin.md", model.CategorySemantic, "This is my story", "is my body")
	cat := makeNote("alice", "semantic/cat.md", model.CategorySemantic, "猫が好き", "ねこ")
	ko := makeNote("alice", "semantic/ko.md", model.CategorySemantic, "서울 여행", "서울에서")
	if err := store.Rebuild(ctx, "alice", []model.Note{latin, cat, ko}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	for _, query := range []string{"is", "my"} {
		res, err := store.Recall(ctx, recallReq("alice", query))
		if err != nil {
			t.Fatalf("Recall(%q) error = %v", query, err)
		}
		if _, ok := findItem(res, "semantic/latin.md"); ok {
			t.Fatalf("short Latin query %q triggered fallback noise: %v", query, itemPaths(res))
		}
		if len(res.Items) != 0 {
			t.Fatalf("short Latin query %q returned items: %v", query, itemPaths(res))
		}
	}
	for _, tt := range []struct{ query, want string }{
		{query: "猫", want: "semantic/cat.md"},
		{query: "서울", want: "semantic/ko.md"},
	} {
		res, err := store.Recall(ctx, recallReq("alice", tt.query))
		if err != nil {
			t.Fatalf("Recall(%q) error = %v", tt.query, err)
		}
		if _, ok := findItem(res, tt.want); !ok {
			t.Fatalf("CJK short query %q paths = %v, want %s", tt.query, itemPaths(res), tt.want)
		}
	}
}

func TestUpsertAndRebuildCleanStaleVecWhenNotReady(t *testing.T) {
	ctx := context.Background()
	embedder := &stubEmbedder{model: "clean-v1", dim: 4, fn: func(_ context.Context, _ string) ([]float32, error) {
		return []float32{1, 0, 0, 0}, nil
	}}
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{Embedder: embedder})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	note := makeNote("alice", "semantic/note.md", model.CategorySemantic, "Alpha", "alpha body")
	if err := store.Rebuild(ctx, "alice", []model.Note{note}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	if got := countVecRows(t, store); got != 1 {
		t.Fatalf("vec rows after rebuild = %d, want 1", got)
	}
	store.vecReady.Store(false)
	updated := note
	updated.Frontmatter.Title = "Alpha updated"
	updated.Body = "alpha updated body"
	if err := store.UpsertNote(ctx, updated); err != nil {
		t.Fatalf("UpsertNote() error = %v", err)
	}
	if got := countVecRows(t, store); got != 0 {
		t.Fatalf("vec rows after upsert while not ready = %d, want 0", got)
	}
	store.vecReady.Store(true)
	if err := store.Rebuild(ctx, "alice", []model.Note{updated}); err != nil {
		t.Fatalf("Rebuild(ready) error = %v", err)
	}
	if got := countVecRows(t, store); got != 1 {
		t.Fatalf("vec rows after ready rebuild = %d, want 1", got)
	}
	store.vecReady.Store(false)
	if err := store.Rebuild(ctx, "alice", []model.Note{updated}); err != nil {
		t.Fatalf("Rebuild(not ready) error = %v", err)
	}
	if got := countVecRows(t, store); got != 0 {
		t.Fatalf("vec rows after rebuild while not ready = %d, want 0", got)
	}
}

func countVecRows(t *testing.T, store *Store) int {
	t.Helper()
	var count int
	if err := store.writer.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM notes_vec`).Scan(&count); err != nil {
		t.Fatalf("count notes_vec: %v", err)
	}
	return count
}

func TestRebuildSkipsDuplicateNoteIDs(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	first := makeNote("alice", "semantic/first.md", model.CategorySemantic, "Coffee first", "first body")
	dup := makeNote("alice", "semantic/second.md", model.CategorySemantic, "Coffee duplicate", "second body")
	dup.Frontmatter.ID = first.Frontmatter.ID
	if err := store.Rebuild(ctx, "alice", []model.Note{first, dup}); err != nil {
		t.Fatalf("Rebuild() error = %v, want duplicate note_id skipped", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "coffee"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if _, ok := findItem(res, "semantic/first.md"); !ok {
		t.Fatalf("first note missing: %v", itemPaths(res))
	}
	if _, ok := findItem(res, "semantic/second.md"); ok {
		t.Fatalf("duplicate note was inserted: %v", itemPaths(res))
	}
	path, err := store.ResolvePathByID(ctx, "alice", first.Frontmatter.ID)
	if err != nil || path != "semantic/first.md" {
		t.Fatalf("ResolvePathByID() = %q, %v; want semantic/first.md", path, err)
	}
}

func TestRecallEmbedTimeoutDegradesWithinBound(t *testing.T) {
	ctx := context.Background()
	embedder := &stubEmbedder{model: "slow-v1", dim: 4, fn: func(c context.Context, text string) ([]float32, error) {
		if strings.Contains(text, "slowquery") {
			select {
			case <-c.Done():
				return nil, c.Err()
			case <-time.After(2 * time.Second):
				return []float32{1, 0, 0, 0}, nil
			}
		}
		return []float32{1, 0, 0, 0}, nil
	}}
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{Embedder: embedder})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	note := makeNote("alice", "semantic/alpha.md", model.CategorySemantic, "Alpha", "alpha body")
	if err := store.Rebuild(ctx, "alice", []model.Note{note}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	start := time.Now()
	res, err := store.Recall(ctx, recallReq("alice", "slowquery alpha"))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("Recall() took %v, want embed timeout bound near 500ms", elapsed)
	}
	if !res.Degraded {
		t.Fatal("Degraded = false, want true on embed timeout")
	}
	if _, ok := findItem(res, "semantic/alpha.md"); !ok {
		t.Fatalf("lexical result missing under embed timeout: %v", itemPaths(res))
	}
}

func TestOpenTypedNilEmbedderAndReranker(t *testing.T) {
	ctx := context.Background()
	var nilEmbedder *stubEmbedder
	var nilReranker *stubReranker
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{Embedder: nilEmbedder, Reranker: nilReranker})
	if err != nil {
		t.Fatalf("Open() with typed nil dependencies error = %v", err)
	}
	defer store.Close()
	note := makeNote("alice", "semantic/alpha.md", model.CategorySemantic, "Alpha", "alpha body")
	if err := store.Rebuild(ctx, "alice", []model.Note{note}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "alpha"))
	if err != nil {
		t.Fatalf("Recall() error = %v", err)
	}
	if _, ok := findItem(res, "semantic/alpha.md"); !ok || res.Degraded {
		t.Fatalf("Recall() = %#v, want alpha note and Degraded=false", res)
	}
}

func TestRecallAfterCloseReturnsError(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := store.Recall(context.Background(), recallReq("alice", "coffee")); err == nil {
		t.Fatal("Recall() after Close error = nil, want error")
	}
	if _, err := store.readerStmt(context.Background(), "SELECT 1"); err == nil {
		t.Fatal("readerStmt() after Close error = nil, want error")
	}
}

func TestAsyncDriftRebuildDoesNotHoldWriteLockDuringEmbed(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")
	first := &stubEmbedder{model: "lock-m1", dim: 4, fn: func(_ context.Context, _ string) ([]float32, error) {
		return []float32{1, 0, 0, 0}, nil
	}}
	initial := []model.Note{
		makeNote("alice", "semantic/note-a.md", model.CategorySemantic, "Note A", "alpha body"),
		makeNote("alice", "semantic/note-b.md", model.CategorySemantic, "Note B", "bravo body"),
	}
	store, err := Open(dbPath, Options{Embedder: first})
	if err != nil {
		t.Fatalf("Open(m1) error = %v", err)
	}
	if err := store.Rebuild(ctx, "alice", initial); err != nil {
		t.Fatalf("Rebuild(m1) error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close(m1) error = %v", err)
	}

	enteredFirst := make(chan struct{}, 1)
	gateFirst := make(chan struct{})
	enteredNew := make(chan struct{}, 1)
	gateNew := make(chan struct{})
	second := &stubEmbedder{model: "lock-m2", dim: 8, fn: func(c context.Context, text string) ([]float32, error) {
		switch {
		case strings.Contains(text, "Note A"):
			select {
			case enteredFirst <- struct{}{}:
			default:
			}
			select {
			case <-gateFirst:
			case <-c.Done():
				return nil, c.Err()
			}
			return []float32{1, 0, 0, 0, 0, 0, 0, 0}, nil
		case strings.Contains(text, "Note D"):
			select {
			case enteredNew <- struct{}{}:
			default:
			}
			select {
			case <-gateNew:
			case <-c.Done():
				return nil, c.Err()
			}
			return []float32{0, 1, 0, 0, 0, 0, 0, 0}, nil
		default:
			return []float32{0, 0, 1, 0, 0, 0, 0, 0}, nil
		}
	}}
	driftStore, err := Open(dbPath, Options{Embedder: second})
	if err != nil {
		t.Fatalf("Open(m2) error = %v", err)
	}
	select {
	case <-enteredFirst:
	case <-time.After(2 * time.Second):
		_ = driftStore.Close()
		t.Fatal("background rebuild did not start first embed")
	}
	noteD := makeNote("alice", "semantic/note-d.md", model.CategorySemantic, "Note D", "delta body")
	if err := driftStore.UpsertNote(context.Background(), noteD); err != nil {
		close(gateFirst)
		_ = driftStore.Close()
		t.Fatalf("UpsertNote(D) while first embed blocked error = %v", err)
	}
	close(gateFirst)
	select {
	case <-enteredNew:
	case <-time.After(2 * time.Second):
		close(gateNew)
		_ = driftStore.Close()
		t.Fatal("background rebuild did not embed note added during first pass")
	}
	noteE := makeNote("alice", "semantic/note-e.md", model.CategorySemantic, "Note E", "echo body")
	errCh := make(chan error, 1)
	go func() {
		c, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		errCh <- driftStore.UpsertNote(c, noteE)
	}()
	select {
	case err := <-errCh:
		if err != nil {
			close(gateNew)
			_ = driftStore.Close()
			t.Fatalf("UpsertNote(E) while background embed blocked error = %v; write lock held across Embed", err)
		}
	case <-time.After(500 * time.Millisecond):
		close(gateNew)
		upErr := <-errCh
		_ = driftStore.Close()
		t.Fatalf("UpsertNote(E) blocked while background embed in progress (err=%v); write lock held across Embed", upErr)
	}
	close(gateNew)
	deadline := time.Now().Add(3 * time.Second)
	for !driftStore.vecReady.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !driftStore.vecReady.Load() {
		_ = driftStore.Close()
		t.Fatal("drift rebuild did not finish after releasing gates")
	}
	if err := driftStore.Close(); err != nil {
		t.Fatalf("Close(m2) error = %v", err)
	}
}
