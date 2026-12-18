package index

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

func TestRecallVectorExcludesSoulAndDriftSkipsEmbedding(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "index.db")

	var mu sync.Mutex
	var firstEmbedded []string
	recordFirst := func(text string) {
		mu.Lock()
		firstEmbedded = append(firstEmbedded, text)
		mu.Unlock()
	}
	firstEmbedder := &stubEmbedder{model: "soul-m1", dim: 4, fn: func(_ context.Context, text string) ([]float32, error) {
		if text != "soulquery" && text != "soulupsert" {
			recordFirst(text)
		}
		if strings.Contains(text, "soul") {
			return []float32{1, 0, 0, 0}, nil
		}
		return []float32{0, 1, 0, 0}, nil
	}}
	store, err := Open(dbPath, Options{Embedder: firstEmbedder})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	soul := makeNote("alice", "core/SOUL.md", model.CategoryCore, "Soul identity", "soulvector companion voice")
	soul.Frontmatter.Triggers = []string{"soultrig"}
	user := makeNote("alice", "semantic/user.md", model.CategorySemantic, "User profile", "user profile body")
	if err := store.Rebuild(ctx, "alice", []model.Note{soul, user}); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	res, err := store.Recall(ctx, recallReq("alice", "soulquery"))
	if err != nil {
		t.Fatalf("Recall(soulquery) error = %v", err)
	}
	if _, ok := findItem(res, "core/SOUL.md"); ok {
		t.Fatalf("vector recall leaked core/SOUL.md: %v", itemPaths(res))
	}
	updated := soul
	updated.Body = "soulupsert companion voice"
	if err := store.UpsertNote(ctx, updated); err != nil {
		t.Fatalf("UpsertNote() error = %v", err)
	}
	res, err = store.Recall(ctx, recallReq("alice", "soulupsert"))
	if err != nil {
		t.Fatalf("Recall(soulupsert) error = %v", err)
	}
	if _, ok := findItem(res, "core/SOUL.md"); ok {
		t.Fatalf("upsert lexical recall leaked core/SOUL.md: %v", itemPaths(res))
	}
	mu.Lock()
	snapshot := append([]string(nil), firstEmbedded...)
	mu.Unlock()
	assertNoSoulEmbedText(t, "first store", snapshot)
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	var secondMu sync.Mutex
	var secondEmbedded []string
	secondEmbedder := &stubEmbedder{model: "soul-m2", dim: 8, fn: func(_ context.Context, text string) ([]float32, error) {
		if text != "soulquery" {
			secondMu.Lock()
			secondEmbedded = append(secondEmbedded, text)
			secondMu.Unlock()
		}
		if strings.Contains(text, "soul") {
			return []float32{1, 0, 0, 0, 0, 0, 0, 0}, nil
		}
		return []float32{0, 1, 0, 0, 0, 0, 0, 0}, nil
	}}
	driftStore, err := Open(dbPath, Options{Embedder: secondEmbedder})
	if err != nil {
		t.Fatalf("Open(drift) error = %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !driftStore.vecReady.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !driftStore.vecReady.Load() {
		_ = driftStore.Close()
		t.Fatal("drift rebuild did not finish")
	}
	secondMu.Lock()
	snapshot = append([]string(nil), secondEmbedded...)
	secondMu.Unlock()
	assertNoSoulEmbedText(t, "drift rebuild", snapshot)
	embeddedUser := false
	for _, text := range snapshot {
		if strings.Contains(text, "User profile") {
			embeddedUser = true
		}
	}
	if !embeddedUser {
		_ = driftStore.Close()
		t.Fatalf("drift rebuild embedded %#v, want User profile", snapshot)
	}
	res, err = driftStore.Recall(ctx, recallReq("alice", "soulquery"))
	if err != nil {
		_ = driftStore.Close()
		t.Fatalf("Recall(drift soulquery) error = %v", err)
	}
	if _, ok := findItem(res, "core/SOUL.md"); ok {
		_ = driftStore.Close()
		t.Fatalf("drift vector recall leaked core/SOUL.md: %v", itemPaths(res))
	}
	if err := driftStore.Close(); err != nil {
		t.Fatalf("Close(drift) error = %v", err)
	}
}

func assertNoSoulEmbedText(t *testing.T, label string, embedded []string) {
	t.Helper()
	for _, text := range embedded {
		for _, marker := range []string{"Soul identity", "soulvector", "soulupsert"} {
			if strings.Contains(text, marker) {
				t.Fatalf("%s embedded core/SOUL.md text %q", label, text)
			}
		}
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
