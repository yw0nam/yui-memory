package watcher

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"
	"time"
)

func waitEvent(t *testing.T, events <-chan Event, timeout time.Duration) Event {
	t.Helper()
	select {
	case ev, ok := <-events:
		if !ok {
			t.Fatal("events channel closed before event")
		}
		return ev
	case <-time.After(timeout):
		t.Fatalf("timed out after %v waiting for watcher event", timeout)
		return Event{}
	}
}

func TestWatcherDebouncesAndCoalescesWrites(t *testing.T) {
	root := t.TempDir()
	charDir := filepath.Join(root, "alice")
	if err := os.MkdirAll(charDir, 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := New(root, Options{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	note1 := filepath.Join(charDir, "note1.md")
	note2 := filepath.Join(charDir, "note2.md")
	if err := os.WriteFile(note1, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if err := os.WriteFile(note1, []byte("one updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	if err := os.WriteFile(note2, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}

	ev := waitEvent(t, w.Events(), 2*time.Second)
	want := []string{"alice/note1.md", "alice/note2.md"}
	sort.Strings(want)
	if !reflect.DeepEqual(ev.Paths, want) {
		t.Fatalf("event paths = %#v, want %#v", ev.Paths, want)
	}
	select {
	case extra := <-w.Events():
		t.Fatalf("unexpected second event after debounce: %#v", extra)
	case <-time.After(350 * time.Millisecond):
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestWatcherIgnoresDotPathsAndWatchesNewSubdirs(t *testing.T) {
	root := t.TempDir()
	charDir := filepath.Join(root, "alice")
	if err := os.MkdirAll(charDir, 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := New(root, Options{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	for _, path := range []string{
		filepath.Join(root, ".git", "config"),
		filepath.Join(root, ".obsidian", "workspace.json"),
		filepath.Join(root, ".stfolder", "marker"),
		filepath.Join(root, ".stversions", "old.md"),
		filepath.Join(root, ".stignore"),
		filepath.Join(charDir, ".DS_Store"),
		filepath.Join(charDir, ".yui-state.json"),
		filepath.Join(charDir, ".yui-tmp-123"),
		filepath.Join(charDir, "semantic", ".syncthing.note.md.tmp"),
		filepath.Join(charDir, "semantic", "~syncthing~note.md.tmp"),
		filepath.Join(charDir, "semantic", "note.sync-conflict-20261218-120000-DEV.md"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("ignored"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case ev := <-w.Events():
		t.Fatalf("ignored path produced event: %#v", ev)
	case <-time.After(400 * time.Millisecond):
	}

	newDir := filepath.Join(charDir, "episodic", "2026")
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	newFile := filepath.Join(newDir, "note.md")
	if err := os.WriteFile(newFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, w.Events(), 2*time.Second)
	want := []string{"alice/episodic/2026/note.md"}
	if !reflect.DeepEqual(ev.Paths, want) {
		t.Fatalf("event paths = %#v, want %#v", ev.Paths, want)
	}

	staged := filepath.Join(t.TempDir(), "staged")
	if err := os.MkdirAll(staged, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "imported.md"), []byte("staged"), 0o644); err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(charDir, "renamed")
	if err := os.Rename(staged, renamed); err != nil {
		t.Fatal(err)
	}
	ev = waitEvent(t, w.Events(), 2*time.Second)
	want = []string{"alice/renamed/imported.md"}
	if !reflect.DeepEqual(ev.Paths, want) {
		t.Fatalf("staged rename event paths = %#v, want %#v", ev.Paths, want)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v", err)
	}
}

func TestWatcherRemoveAndRecreateDirectory(t *testing.T) {
	root := t.TempDir()
	charDir := filepath.Join(root, "alice")
	if err := os.MkdirAll(charDir, 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := New(root, Options{Debounce: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	cycle := filepath.Join(charDir, "cycle")
	if err := os.MkdirAll(cycle, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cycle, "a.md"), []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, w.Events(), 2*time.Second)
	if len(ev.Paths) == 0 || ev.Paths[len(ev.Paths)-1] != "alice/cycle/a.md" {
		// It may also include the directory itself; ensure the file is present.
		found := false
		for _, p := range ev.Paths {
			if p == "alice/cycle/a.md" {
				found = true
			}
		}
		if !found {
			t.Fatalf("first event paths = %#v, want alice/cycle/a.md", ev.Paths)
		}
	}
	if err := os.RemoveAll(cycle); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := os.MkdirAll(cycle, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cycle, "b.md"), []byte("second"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev, ok := <-w.Events():
			if !ok {
				t.Fatal("events channel closed before recreated directory event")
			}
			for _, p := range ev.Paths {
				if p == "alice/cycle/b.md" {
					cancel()
					if err := <-done; err != nil {
						t.Fatalf("Run() error = %v", err)
					}
					return
				}
			}
		case <-deadline:
			cancel()
			runErr := <-done
			t.Fatalf("timed out waiting for event in recreated directory (runErr=%v)", runErr)
		}
	}
}

func TestWatcherCloseIsIdempotentAndStopsRun(t *testing.T) {
	root := t.TempDir()
	w, err := New(root, Options{Debounce: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	time.Sleep(30 * time.Millisecond)
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v, want nil on Close", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not return after Close")
	}
	if _, ok := <-w.Events(); ok {
		t.Fatal("Events() channel remains open after Close")
	}
	if err := w.Close(); err != nil {
		t.Fatalf("third Close() error = %v", err)
	}
}

func TestWatcherCleanStopNoGoroutineLeak(t *testing.T) {
	root := t.TempDir()
	before := runtime.NumGoroutine()
	w, err := New(root, Options{Debounce: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v, want nil on cancel", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not return within 1s of cancel")
	}
	if _, ok := <-w.Events(); ok {
		t.Fatal("Events() channel remains open after shutdown")
	}
	time.Sleep(100 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+2 {
		t.Fatalf("goroutines after stop = %d, before = %d; possible leak", after, before)
	}
}
