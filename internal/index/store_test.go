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

func timePtr(t time.Time) *time.Time { return &t }

func link(target string) model.Wikilink {
	return model.Wikilink{Target: target, Raw: "[[" + target + "]]"}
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

func countVecRows(t *testing.T, store *Store) int {
	t.Helper()
	var count int
	if err := store.writer.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM notes_vec`).Scan(&count); err != nil {
		t.Fatalf("count notes_vec: %v", err)
	}
	return count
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
