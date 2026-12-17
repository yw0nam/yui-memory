package watcher

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const defaultDebounce = 250 * time.Millisecond

type Options struct {
	Debounce time.Duration
}

type Event struct {
	Paths []string
}

type Watcher struct {
	root       string
	debounce   time.Duration
	fw         *fsnotify.Watcher
	events     chan Event
	watchedDir map[string]struct{}

	eventsOnce sync.Once
	closeOnce  sync.Once
	closeErr   error
	stop       chan struct{}
	stopOnce   sync.Once
	done       chan struct{}
	doneOnce   sync.Once
	runMu      sync.Mutex
	running    bool
}

func New(vaultRoot string, opts Options) (*Watcher, error) {
	absRoot, err := filepath.Abs(vaultRoot)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(absRoot); err != nil {
		return nil, err
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	debounce := opts.Debounce
	if debounce <= 0 {
		debounce = defaultDebounce
	}
	w := &Watcher{
		root:       absRoot,
		debounce:   debounce,
		fw:         fw,
		events:     make(chan Event, 16),
		watchedDir: make(map[string]struct{}),
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}
	if _, err := w.watchDirRecursive(absRoot, nil); err != nil {
		_ = fw.Close()
		return nil, err
	}
	return w, nil
}

func (w *Watcher) Events() <-chan Event {
	return w.events
}

func (w *Watcher) closeFW() error {
	w.closeOnce.Do(func() {
		w.closeErr = w.fw.Close()
	})
	return w.closeErr
}

func (w *Watcher) closeEvents() {
	w.eventsOnce.Do(func() {
		close(w.events)
	})
}

func (w *Watcher) Close() error {
	w.stopOnce.Do(func() {
		close(w.stop)
	})
	w.runMu.Lock()
	running := w.running
	w.runMu.Unlock()
	if running {
		<-w.done
	}
	w.closeEvents()
	return w.closeFW()
}

func (w *Watcher) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	w.runMu.Lock()
	w.running = true
	w.runMu.Unlock()
	defer func() {
		w.closeEvents()
		_ = w.closeFW()
		w.runMu.Lock()
		w.running = false
		w.runMu.Unlock()
		w.doneOnce.Do(func() {
			close(w.done)
		})
	}()

	pending := make(map[string]struct{})
	var timer *time.Timer
	var timerC <-chan time.Time
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			timerC = nil
		}
	}
	defer stopTimer()
	resetTimer := func() {
		stopTimer()
		timer = time.NewTimer(w.debounce)
		timerC = timer.C
	}

	flush := func() bool {
		stopTimer()
		if len(pending) == 0 {
			return true
		}
		paths := make([]string, 0, len(pending))
		for path := range pending {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		pending = make(map[string]struct{})
		select {
		case w.events <- Event{Paths: paths}:
			return true
		case <-ctx.Done():
			return false
		case <-w.stop:
			return false
		}
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-w.stop:
			return nil
		case ev, ok := <-w.fw.Events:
			if !ok {
				return nil
			}
			rel, inRoot := w.relativePath(ev.Name)
			if !inRoot || w.ignored(rel) {
				continue
			}
			pruneOp := ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0
			wasDir := w.isWatchedDir(ev.Name)
			if pruneOp {
				w.pruneWatched(ev.Name)
				if wasDir {
					continue
				}
			}
			if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
				if ev.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
					changed, err := w.watchDirRecursive(ev.Name, pending)
					if err == nil && changed {
						resetTimer()
					}
				}
				continue
			}
			pending[rel] = struct{}{}
			resetTimer()
		case _, ok := <-w.fw.Errors:
			if !ok {
				return nil
			}
		case <-timerC:
			if !flush() {
				return nil
			}
		}
	}
}

func (w *Watcher) isWatchedDir(path string) bool {
	_, ok := w.watchedDir[filepath.Clean(path)]
	return ok
}

func (w *Watcher) pruneWatched(path string) {
	clean := filepath.Clean(path)
	prefix := clean + string(filepath.Separator)
	for watched := range w.watchedDir {
		if watched == clean || strings.HasPrefix(watched, prefix) {
			delete(w.watchedDir, watched)
			_ = w.fw.Remove(watched)
		}
	}
}

func (w *Watcher) watchDirRecursive(dir string, pending map[string]struct{}) (bool, error) {
	added := false
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, inRoot := w.relativePath(path)
		if !inRoot {
			return nil
		}
		if entry.IsDir() {
			if rel != "." && rel != "" && w.ignored(rel) {
				return filepath.SkipDir
			}
			if _, ok := w.watchedDir[path]; ok {
				return nil
			}
			if err := w.fw.Add(path); err != nil {
				return err
			}
			w.watchedDir[path] = struct{}{}
			return nil
		}
		if pending != nil && !w.ignored(rel) {
			if _, ok := pending[rel]; !ok {
				pending[rel] = struct{}{}
				added = true
			}
		}
		return nil
	})
	return added, err
}

func (w *Watcher) relativePath(path string) (string, bool) {
	rel, err := filepath.Rel(w.root, path)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func (w *Watcher) ignored(rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, segment := range strings.Split(rel, "/") {
		if segment == ".git" || segment == ".obsidian" {
			return true
		}
		if strings.HasPrefix(segment, ".yui-tmp-") || segment == ".yui-state.json" {
			return true
		}
	}
	return false
}
