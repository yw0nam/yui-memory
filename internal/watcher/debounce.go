package watcher

import (
	"context"
	"sort"
	"time"
)

type debouncer struct {
	w       *Watcher
	pending map[string]struct{}
	timer   *time.Timer
	timerC  <-chan time.Time
}

func newDebouncer(w *Watcher) *debouncer {
	return &debouncer{
		w:       w,
		pending: make(map[string]struct{}),
	}
}

func (d *debouncer) stop() {
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
		d.timerC = nil
	}
}

func (d *debouncer) reset() {
	d.stop()
	d.timer = time.NewTimer(d.w.debounce)
	d.timerC = d.timer.C
}

func (d *debouncer) add(path string) {
	d.pending[path] = struct{}{}
	d.reset()
}

func (d *debouncer) flush(ctx context.Context) bool {
	d.stop()
	if len(d.pending) == 0 {
		return true
	}
	paths := make([]string, 0, len(d.pending))
	for path := range d.pending {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	d.pending = make(map[string]struct{})
	select {
	case d.w.events <- Event{Paths: paths}:
		return true
	case <-ctx.Done():
		return false
	case <-d.w.stop:
		return false
	}
}
