package index

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/yw0nam/yui-memory/internal/model"
)

func buildBenchNotes(n int) []model.Note {
	topics := []string{
		"coffee", "garden", "travel", "music", "cooking", "reading", "cycling", "painting",
		"東京タワー", "서울", "photography", "hiking", "knitting", "baking", "astronomy", "poetry",
		"swimming", "calligraphy", "ceramics", "birdwatching", "chess", "dancing", "fishing", "gardening",
	}
	notes := make([]model.Note, 0, n)
	hub := makeNote("alice", "semantic/user.md", model.CategorySemantic, "User profile", "user profile hub")
	notes = append(notes, hub)
	for i := 1; i < n; i++ {
		topic := topics[(i-1)%len(topics)]
		relPath := fmt.Sprintf("semantic/notes/n%05d.md", i)
		category := model.CategorySemantic
		title := fmt.Sprintf("Memory %d %s", i, topic)
		body := fmt.Sprintf("entry %d recalls %s in session %d", i, topic, i%7)
		switch i % 5 {
		case 0:
			category = model.CategoryEpisodic
			relPath = fmt.Sprintf("episodic/2026/12/2026-12-17_n%05d.md", i)
		case 1:
			category = model.CategoryProcedural
			relPath = fmt.Sprintf("procedural/p%05d.md", i)
		case 2:
			category = model.CategoryProspective
			relPath = fmt.Sprintf("prospective/q%05d.md", i)
		}
		note := makeNote("alice", relPath, category, title, body)
		if category == model.CategoryProcedural {
			note.Frontmatter.Triggers = []string{fmt.Sprintf("trigger%d", i%50)}
		}
		if category == model.CategoryProspective {
			note.Frontmatter.Status = model.ProspectiveStatusOpen
		}
		if i%10 == 0 {
			note.Wikilinks = []model.Wikilink{link("user"), link(fmt.Sprintf("n%05d", i-1))}
		}
		notes = append(notes, note)
	}
	return notes
}

func TestRecallLatencyP95(t *testing.T) {
	ctx := context.Background()
	n := 5000
	iterations := 40
	if testing.Short() {
		n = 2000
		iterations = 20
	}
	store, err := Open(filepath.Join(t.TempDir(), "index.db"), Options{})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	notes := buildBenchNotes(n)
	if err := store.Rebuild(ctx, "alice", notes); err != nil {
		t.Fatalf("Rebuild() error = %v", err)
	}
	queries := []string{
		"coffee",
		"東京タワー",
		"서울",
		"trigger7",
		"garden",
		"travel",
		"music",
		"unrelated query zzz",
	}
	for i := 0; i < 3; i++ {
		if _, err := store.Recall(ctx, recallReq("alice", queries[i%len(queries)])); err != nil {
			t.Fatalf("warmup Recall() error = %v", err)
		}
	}
	durations := make([]time.Duration, 0, iterations)
	for i := 0; i < iterations; i++ {
		start := time.Now()
		if _, err := store.Recall(ctx, recallReq("alice", queries[i%len(queries)])); err != nil {
			t.Fatalf("Recall() error = %v", err)
		}
		durations = append(durations, time.Since(start))
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p95Idx := (95*len(durations)+99)/100 - 1
	p95 := durations[p95Idx]
	t.Logf("recall p95=%v over %d notes and %d iterations (p50=%v)", p95, n, iterations, durations[len(durations)/2])
	if p95 > time.Second {
		t.Fatalf("recall p95 = %v over %d notes, want <= 1s", p95, n)
	}
}

func BenchmarkRecall(b *testing.B) {
	ctx := context.Background()
	store, err := Open(filepath.Join(b.TempDir(), "index.db"), Options{})
	if err != nil {
		b.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	if err := store.Rebuild(ctx, "alice", buildBenchNotes(2000)); err != nil {
		b.Fatalf("Rebuild() error = %v", err)
	}
	req := recallReq("alice", "coffee")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.Recall(ctx, req); err != nil {
			b.Fatalf("Recall() error = %v", err)
		}
	}
}
