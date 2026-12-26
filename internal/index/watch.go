package index

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

// watcher turns inotify events into debounced folder refreshes.
type watcher struct {
	ix *Indexer
	fw *fsnotify.Watcher

	mu        sync.Mutex
	dirs      map[string]bool
	pending   map[[2]string]time.Time // (disk, folder) → when to refresh
	hitLimit  bool
	warnedMax bool
}

func newWatcher(ix *Indexer) (*watcher, error) {
	fw, err := fsnotify.NewBufferedWatcher(4096)
	if err != nil {
		return nil, err
	}
	return &watcher{ix: ix, fw: fw, dirs: map[string]bool{}, pending: map[[2]string]time.Time{}}, nil
}

func (w *watcher) add(dir string) {
	w.mu.Lock()
	if w.dirs[dir] || w.hitLimit {
		w.mu.Unlock()
		return
	}
	w.mu.Unlock()
	if err := w.fw.Add(dir); err != nil {
		w.mu.Lock()
		defer w.mu.Unlock()
		if errors.Is(err, syscall.ENOSPC) {
			w.hitLimit = true
			slog.Warn("index: inotify watch limit reached; raise fs.inotify.max_user_watches (see deploy/host-setup.md). Periodic rescans still work.",
				"watched", len(w.dirs))
		}
		return
	}
	w.mu.Lock()
	w.dirs[dir] = true
	w.mu.Unlock()
}

// forget drops a moved or deleted folder and everything below it.
func (w *watcher) forget(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for d := range w.dirs {
		if d == dir || strings.HasPrefix(d, dir+string(filepath.Separator)) {
			delete(w.dirs, d)
			_ = w.fw.Remove(d)
		}
	}
}

func (w *watcher) watching(dir string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dirs[dir]
}

func (w *watcher) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.dirs)
}

func (w *watcher) limited() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hitLimit
}

// locate maps an absolute path to its disk and the disk-relative folder that contains it.
func (w *watcher) locate(p string) (disk, dir string, ok bool) {
	rel, err := filepath.Rel(w.ix.root, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", "", false
	}
	parts := strings.SplitN(filepath.ToSlash(rel), "/", 2)
	if len(parts) < 2 {
		return "", "", false // the disk folder itself
	}
	return parts[0], parentOf(parts[1]), true
}

func (w *watcher) run(ctx context.Context) {
	defer w.fw.Close()
	// Runs only while folders wait to be refreshed: nothing wakes an idle server.
	const every = 500 * time.Millisecond
	tick := time.NewTimer(every)
	tick.Stop()
	defer tick.Stop()
	ticking := false
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			// Only for watched folders: forget goes through every one of them,
			// too much to do for each file when a big folder is deleted.
			if (ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename)) && w.watching(ev.Name) {
				w.forget(ev.Name)
			}
			disk, dir, ok := w.locate(ev.Name)
			if !ok {
				continue
			}
			w.mu.Lock()
			// Wait for a second of quiet so a big copy triggers few refreshes.
			w.pending[[2]string{disk, dir}] = time.Now().Add(time.Second)
			w.mu.Unlock()
			if !ticking {
				ticking = true
				tick.Reset(every)
			}
		case err, ok := <-w.fw.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				slog.Warn("index: inotify overflow, rescanning all disks")
				w.ix.mu.Lock()
				clear(w.ix.mounted) // the next tick rescans every mounted disk
				w.ix.mu.Unlock()
			} else {
				slog.Warn("index: watcher", "err", err)
			}
		case now := <-tick.C:
			var due [][2]string
			w.mu.Lock()
			for k, at := range w.pending {
				if now.After(at) {
					due = append(due, k)
					delete(w.pending, k)
				}
			}
			left := len(w.pending)
			w.mu.Unlock()
			for _, k := range due {
				changed, at, err := w.ix.refreshDir(ctx, k[0], k[1])
				if err != nil {
					slog.Warn("index: refresh", "disk", k[0], "dir", k[1], "err", err)
				}
				if changed && w.ix.OnChange != nil {
					w.ix.OnChange(k[0], at)
				}
			}
			if ticking = left > 0; ticking {
				tick.Reset(every)
			}
		}
	}
}
