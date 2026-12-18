package index

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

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

func TestRecallExcludesSoulWhileBrowseRetainsIt(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	soul := makeNote("alice", "core/SOUL.md", model.CategoryCore, "Soul identity 東京", "soulunique steady companion voice")
	soul.Frontmatter.Triggers = []string{"soultrig"}
	soul.Wikilinks = []model.Wikilink{link("semantic/user")}
	user := makeNote("alice", "semantic/user.md", model.CategorySemantic, "User profile", "userprofile chronicle")
	user.Wikilinks = []model.Wikilink{link("core/SOUL")}
	if err := store.Rebuild(ctx, "alice", []model.Note{soul, user}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	assertSoulExcludedFromRecall(t, store, "soulunique")
	assertSoulBrowseAccess(t, store, soul)

	updated := soul
	updated.Body = "soulupsert steady companion voice"
	if err := store.UpsertNote(ctx, updated); err != nil {
		t.Fatalf("UpsertNote() error = %v", err)
	}
	assertSoulExcludedFromRecall(t, store, "soulupsert")
	assertSoulBrowseAccess(t, store, updated)
}

func assertSoulExcludedFromRecall(t *testing.T, store *Store, soulKeyword string) {
	t.Helper()
	ctx := context.Background()
	for _, query := range []string{soulKeyword, "東京", "soultrig", "userprofile"} {
		res, err := store.Recall(ctx, recallReq("alice", query))
		if err != nil {
			t.Fatalf("Recall(%q) error = %v", query, err)
		}
		if _, ok := findItem(res, "core/SOUL.md"); ok {
			t.Errorf("Recall(%q) returned core/SOUL.md in %v", query, itemPaths(res))
		}
		if query == "userprofile" {
			if _, ok := findItem(res, "semantic/user.md"); !ok {
				t.Fatalf("Recall(%q) missing semantic/user.md seed: %v", query, itemPaths(res))
			}
		}
	}
}

func assertSoulBrowseAccess(t *testing.T, store *Store, soul model.Note) {
	t.Helper()
	ctx := context.Background()
	metas, err := store.ListNoteMeta(ctx, "alice", "", "", false, false)
	if err != nil {
		t.Fatalf("ListNoteMeta() error = %v", err)
	}
	soulMeta, ok := findSummary(metas, "core/SOUL.md")
	if !ok || soulMeta.Title != soul.Frontmatter.Title || soulMeta.Category != model.CategoryCore {
		t.Fatalf("ListNoteMeta() core/SOUL.md = %#v, present=%v; want title %q", soulMeta, ok, soul.Frontmatter.Title)
	}
	var soulBody string
	err = store.StreamNoteBodies(ctx, "alice", "", false, false, func(row IndexedBodyRow) (bool, error) {
		if row.Summary.RelPath == "core/SOUL.md" {
			soulBody = row.Body
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("StreamNoteBodies() error = %v", err)
	}
	if soulBody != soul.Body {
		t.Fatalf("StreamNoteBodies() core/SOUL.md body = %q, want %q", soulBody, soul.Body)
	}
	backlinks, err := store.ListBacklinks(ctx, "alice", soul.Frontmatter.ID, false, 0)
	if err != nil {
		t.Fatalf("ListBacklinks() error = %v", err)
	}
	found := false
	for _, backlink := range backlinks {
		if backlink.Ref.RelPath == "semantic/user.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("ListBacklinks(core/SOUL.md) = %#v, want semantic/user.md", backlinks)
	}
}

func findSummary(metas []model.NoteSummary, relPath string) (model.NoteSummary, bool) {
	for _, meta := range metas {
		if meta.RelPath == relPath {
			return meta, true
		}
	}
	return model.NoteSummary{}, false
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
