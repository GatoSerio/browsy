// Package index keeps a searchable list of every file on every disk.
//
// A full scan walks a disk and upserts each entry with the scan's generation
// number, then deletes rows the scan did not see. Between scans, folders are
// refreshed one at a time: right away after Browsy's own changes, and after
// inotify reports outside changes (Samba, rsync, a shell...). A periodic full
// rescan catches anything inotify missed.
package index

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

const batchSize = 1000

type Indexer struct {
	db           *sql.DB
	root         string
	requireMount bool
	rescanEvery  time.Duration

	versions sync.Map // disk → *atomic.Int64, bumped on every change (usage cache key)
	usage    usageCache
	cats     catCache // storage by category, per disk (categories.go)

	mu       sync.Mutex
	scanning map[string]bool
	cancels  map[string]context.CancelFunc // disk → stops its running scan
	mounted  map[string]bool
	w        *watcher

	treeWake chan struct{} // the index changed: tree tags have work (tree.go)

	// OnChange, if set, is called when a change made outside Browsy (Samba,
	// rsync, a shell) has reached the index: dir is the folder whose contents
	// changed. Set it before Run.
	OnChange func(disk, dir string)
	// OnTouch, if set, is called when anything happened to the files right
	// inside a folder, even if the index shows no difference: a program can
	// write new tags into a song and put its old date back. After OnChange.
	OnTouch func(disk, dir string)
}

func New(db *sql.DB, disksRoot string, requireMount bool, rescanEvery time.Duration) *Indexer {
	ix := &Indexer{db: db, root: disksRoot, requireMount: requireMount, rescanEvery: rescanEvery,
		scanning: map[string]bool{}, cancels: map[string]context.CancelFunc{}, mounted: map[string]bool{},
		treeWake: make(chan struct{}, 1)}
	// Scans interrupted by a restart are redone on start.
	db.Exec(`UPDATE scans SET status = 'failed', error = 'interrupted by restart' WHERE status = 'scanning'`)
	return ix
}

// Run watches for changes and keeps every mounted disk indexed until ctx ends.
func (ix *Indexer) Run(ctx context.Context) {
	w, err := newWatcher(ix)
	if err != nil {
		slog.Warn("index: file watching unavailable, relying on periodic rescans", "err", err)
	} else {
		ix.w = w
		go w.run(ctx)
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var pruned time.Time
	for {
		ix.tick(ctx)
		if time.Since(pruned) > time.Hour {
			pruned = time.Now()
			if err := ix.PruneChanges(ctx, ChangesKeep, ChangesMaxRows); err != nil {
				slog.Warn("index: prune change feed", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tick starts a full scan for disks that were just mounted (including at
// startup, which also sets up file watching) or whose last scan is too old.
func (ix *Indexer) tick(ctx context.Context) {
	list, err := disks.List(ix.root, ix.requireMount)
	if err != nil {
		slog.Error("index: list disks", "err", err)
		return
	}
	for _, d := range list {
		ix.mu.Lock()
		wasMounted := ix.mounted[d.Name]
		ix.mounted[d.Name] = d.Mounted
		ix.mu.Unlock()
		if !d.Mounted {
			if wasMounted && ix.w != nil {
				// Watches on an unmounted disk are gone; forget them so they
				// are set up again when it comes back.
				ix.w.forget(disks.Dir(ix.root, d.Name))
			}
			continue
		}
		due := !wasMounted
		if !due {
			var finished sql.NullTime
			ix.db.QueryRow(`SELECT finished_at FROM scans WHERE disk = ? AND status = 'done'`, d.Name).Scan(&finished)
			due = !finished.Valid || time.Since(finished.Time) > ix.rescanEvery
		}
		if due {
			go ix.ScanDisk(ctx, d.Name)
		}
	}
}

// Release lets go of a disk that is about to be unmounted or remounted: its
// running scan stops and its folders are no longer watched. The next tick
// sees it as newly mounted and scans it again if it is still there.
func (ix *Indexer) Release(disk string) {
	ix.mu.Lock()
	if cancel := ix.cancels[disk]; cancel != nil {
		cancel()
	}
	ix.mounted[disk] = false
	ix.mu.Unlock()
	if ix.w != nil {
		ix.w.forget(disks.Dir(ix.root, disk))
	}
	for i := 0; i < 50; i++ { // wait for the scan to close what it has open
		ix.mu.Lock()
		busy := ix.scanning[disk]
		ix.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Rescan starts a full scan of one disk in the background.
func (ix *Indexer) Rescan(ctx context.Context, disk string) { go ix.ScanDisk(ctx, disk) }

type row struct {
	path, parent, name, kind string
	isDir                    bool
	size, mtime              int64
}

func toRow(rel string, info fs.FileInfo) row {
	r := row{path: rel, parent: parentOf(rel), name: info.Name(), isDir: info.IsDir(), mtime: info.ModTime().Unix()}
	if !r.isDir && info.Mode()&fs.ModeSymlink == 0 { // a link takes no space of its own
		r.size = info.Size()
	}
	r.kind = Kind(r.name, r.isDir)
	return r
}

func parentOf(rel string) string {
	p := path.Dir(rel)
	if p == "." {
		return ""
	}
	return p
}

// Version changes whenever the index of a disk changes.
func (ix *Indexer) Version(disk string) int64 {
	v, _ := ix.versions.LoadOrStore(disk, new(atomic.Int64))
	return v.(*atomic.Int64).Load()
}

func (ix *Indexer) bump(disk string) {
	v, _ := ix.versions.LoadOrStore(disk, new(atomic.Int64))
	v.(*atomic.Int64).Add(1)
	select {
	case ix.treeWake <- struct{}{}:
	default: // already told
	}
}

// upsert writes rows in one transaction, marking them with generation gen.
func (ix *Indexer) upsert(ctx context.Context, disk string, gen int64, rows []row) error {
	if len(rows) == 0 {
		return nil
	}
	defer ix.bump(disk)
	tx, err := ix.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO files(disk, path, parent, name, is_dir, size, mtime, kind, seen)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(disk, path) DO UPDATE SET is_dir = excluded.is_dir, size = excluded.size,
			mtime = excluded.mtime, kind = excluded.kind, seen = excluded.seen`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.ExecContext(ctx, disk, r.path, r.parent, r.name, r.isDir, r.size, r.mtime, r.kind, gen); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ScanDisk indexes a whole disk. Only one scan per disk runs at a time.
func (ix *Indexer) ScanDisk(ctx context.Context, disk string) error {
	ix.mu.Lock()
	if ix.scanning[disk] {
		ix.mu.Unlock()
		return nil
	}
	ix.scanning[disk] = true
	ctx, cancel := context.WithCancel(ctx)
	ix.cancels[disk] = cancel
	ix.mu.Unlock()
	defer func() {
		cancel()
		ix.mu.Lock()
		delete(ix.scanning, disk)
		delete(ix.cancels, disk)
		ix.mu.Unlock()
	}()

	start := time.Now()
	// Generations are timestamps: rows that a folder refresh updates while this
	// scan runs get a newer generation and survive the cleanup at the end.
	gen := start.UnixNano()
	ix.db.Exec(`INSERT INTO scans(disk, status, started_at) VALUES (?, 'scanning', ?)
		ON CONFLICT(disk) DO UPDATE SET status = 'scanning', started_at = excluded.started_at, error = NULL`, disk, start.UTC())
	slog.Info("index: scan started", "disk", disk)

	root := disks.Dir(ix.root, disk)
	var nFiles, nDirs, nBytes int64
	batch := make([]row, 0, batchSize)
	flush := func() error {
		err := ix.upsert(ctx, disk, gen, batch)
		batch = batch[:0]
		return err
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			slog.Debug("index: skip", "path", p, "err", err)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == root {
			ix.watch(p)
			return nil
		}
		rel := filepath.ToSlash(strings.TrimPrefix(p, root+string(filepath.Separator)))
		if strings.HasPrefix(d.Name(), fsx.InternalPrefix) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil // partial copies (.browsy-part-*)
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		r := toRow(rel, info)
		if r.isDir {
			nDirs++
			ix.watch(p)
		} else {
			nFiles++
			nBytes += r.size
		}
		batch = append(batch, r)
		if len(batch) >= batchSize {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	if err == nil {
		_, err = ix.db.ExecContext(ctx, `DELETE FROM files WHERE disk = ? AND seen < ?`, disk, gen)
		ix.bump(disk)
	}
	if err != nil {
		slog.Error("index: scan failed", "disk", disk, "err", err)
		ix.db.Exec(`UPDATE scans SET status = 'failed', finished_at = ?, error = ? WHERE disk = ?`, time.Now().UTC(), err.Error(), disk)
		return err
	}
	ix.db.Exec(`UPDATE scans SET status = 'done', finished_at = ?, files = ?, dirs = ?, bytes = ? WHERE disk = ?`,
		time.Now().UTC(), nFiles, nDirs, nBytes, disk)
	slog.Info("index: scan done", "disk", disk, "files", nFiles, "dirs", nDirs, "took", time.Since(start).Round(time.Millisecond))
	return nil
}

func (ix *Indexer) watch(dir string) {
	if ix.w != nil {
		ix.w.add(dir)
	}
}

// RefreshDir re-reads one folder: new entries are added (new sub-folders are
// scanned completely, e.g. a folder moved in), changed ones updated, and
// vanished ones removed together with everything below them.
func (ix *Indexer) RefreshDir(ctx context.Context, disk, dir string) error {
	_, _, err := ix.refreshDir(ctx, disk, dir)
	return err
}

// Refresh is RefreshDir, also saying whether the index changed.
func (ix *Indexer) Refresh(ctx context.Context, disk, dir string) (changed bool, err error) {
	changed, _, err = ix.refreshDir(ctx, disk, dir)
	return changed, err
}

// refreshDir is RefreshDir, saying whether the index changed and which
// folder was read (a parent, when dir itself is gone).
func (ix *Indexer) refreshDir(ctx context.Context, disk, dir string) (changed bool, at string, err error) {
	if fsx.ValidName(disk) != nil || fsx.IsInternal(dir) {
		return false, dir, nil
	}
	root := disks.Dir(ix.root, disk)
	if ix.requireMount && !disks.IsMountPoint(root) {
		return false, dir, nil
	}
	abs := filepath.Join(root, filepath.FromSlash(dir))
	type sig struct {
		isDir       bool
		size, mtime int64
	}
	// What is known comes before what the disk has: a file moved in between
	// the two would else look gone, and leave the index.
	known := map[string]sig{}
	rows, err := ix.db.QueryContext(ctx, `SELECT name, is_dir, size, mtime FROM files WHERE disk = ? AND parent = ?`, disk, dir)
	if err != nil {
		return false, dir, err
	}
	for rows.Next() {
		var n string
		var g sig
		if rows.Scan(&n, &g.isDir, &g.size, &g.mtime) == nil {
			known[n] = g
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, dir, err // an incomplete list would look like new files
	}

	des, err := os.ReadDir(abs)
	if errors.Is(err, fs.ErrNotExist) {
		// The folder itself is gone: refresh its parent instead.
		if dir == "" {
			return false, dir, nil
		}
		return ix.refreshDir(ctx, disk, parentOf(dir))
	}
	if err != nil {
		return false, dir, err
	}

	gen := time.Now().UnixNano()
	var batch []row
	var newDirs []string
	present := map[string]bool{}
	for _, de := range des {
		if strings.HasPrefix(de.Name(), fsx.InternalPrefix) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		rel := path.Join(dir, de.Name())
		present[de.Name()] = true
		batch = append(batch, toRow(rel, info))
	}
	// A rename inside this folder shows up as one entry gone and one new
	// entry with the same type, size and time: keep its ID (for sync clients)
	// when the match is unambiguous.
	gone := map[sig][]string{}
	for name, g := range known {
		if !present[name] {
			gone[g] = append(gone[g], name)
		}
	}
	if len(gone) > 0 {
		fresh := map[sig][]row{}
		for _, r := range batch {
			if _, ok := known[r.name]; !ok {
				g := sig{r.isDir, r.size, r.mtime}
				fresh[g] = append(fresh[g], r)
			}
		}
		for g, rs := range fresh {
			if len(rs) != 1 || len(gone[g]) != 1 {
				continue
			}
			old := gone[g][0]
			if err := ix.Moved(ctx, disk, path.Join(dir, old), disk, rs[0].path); err != nil {
				return changed, dir, err
			}
			changed = true
			delete(known, old)
			known[rs[0].name] = g
		}
	}
	for _, r := range batch {
		if _, ok := known[r.name]; r.isDir && !ok {
			newDirs = append(newDirs, r.path)
		}
	}
	// Only what is new or different is written: folders are refreshed often
	// (every listing by a Nextcloud app, every file uploaded), mostly
	// unchanged. While the disk is being scanned every row is, so that the
	// clean-up at the scan's end sees that these entries still exist.
	if !ix.isScanning(disk) {
		differs := batch[:0]
		for _, r := range batch {
			if g, ok := known[r.name]; !ok || g != (sig{r.isDir, r.size, r.mtime}) {
				differs = append(differs, r)
			}
		}
		batch = differs
	}
	if err := ix.upsert(ctx, disk, gen, batch); err != nil {
		return changed, dir, err
	}
	changed = changed || len(batch) > 0
	for name := range known {
		if present[name] {
			continue
		}
		rel := path.Join(dir, name)
		under, args := db.Under("path", rel)
		if _, err := ix.db.ExecContext(ctx, `DELETE FROM files WHERE disk = ? AND `+under, append([]any{disk}, args...)...); err != nil {
			return changed, dir, err
		}
		changed = true
		ix.bump(disk)
		// Back since the folder was read (restored, say): another refresh may
		// have seen both the file and its row, and had nothing to do.
		if info, err := os.Lstat(filepath.Join(abs, name)); err == nil {
			r := toRow(rel, info)
			if err := ix.upsert(ctx, disk, time.Now().UnixNano(), []row{r}); err != nil {
				return changed, dir, err
			}
			if r.isDir {
				newDirs = append(newDirs, rel)
			}
		}
	}
	for _, nd := range newDirs {
		if err := ix.indexTree(ctx, disk, nd); err != nil {
			return changed, dir, err
		}
	}
	return changed, dir, nil
}

func (ix *Indexer) isScanning(disk string) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.scanning[disk]
}

// indexTree adds everything below a folder that was just discovered.
func (ix *Indexer) indexTree(ctx context.Context, disk, dir string) error {
	root := disks.Dir(ix.root, disk)
	start := filepath.Join(root, filepath.FromSlash(dir))
	gen := time.Now().UnixNano()
	var batch []row
	err := filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			ix.watch(p)
		}
		if p == start {
			return nil
		}
		if strings.HasPrefix(d.Name(), fsx.InternalPrefix) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		batch = append(batch, toRow(filepath.ToSlash(strings.TrimPrefix(p, root+string(filepath.Separator))), info))
		if len(batch) >= batchSize {
			err := ix.upsert(ctx, disk, gen, batch)
			batch = batch[:0]
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return ix.upsert(ctx, disk, gen, batch)
}

// ---- status ----

type Status struct {
	Disk       string     `json:"disk"`
	Status     string     `json:"status"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Files      int64      `json:"files"`
	Dirs       int64      `json:"dirs"`
	Bytes      int64      `json:"bytes"`
	Error      string     `json:"error,omitempty"`
}

func (ix *Indexer) Status(ctx context.Context) ([]Status, error) {
	rows, err := ix.db.QueryContext(ctx, `SELECT disk, status, started_at, finished_at, files, dirs, bytes, COALESCE(error, '') FROM scans ORDER BY disk`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Status{}
	for rows.Next() {
		var s Status
		var st, fin sql.NullTime
		if err := rows.Scan(&s.Disk, &s.Status, &st, &fin, &s.Files, &s.Dirs, &s.Bytes, &s.Error); err != nil {
			return nil, err
		}
		if st.Valid {
			s.StartedAt = &st.Time
		}
		if fin.Valid {
			s.FinishedAt = &fin.Time
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// WatchInfo reports whether live change detection works and how many folders are watched.
func (ix *Indexer) WatchInfo() (enabled bool, folders int, limited bool) {
	if ix.w == nil {
		return false, 0, false
	}
	return true, ix.w.count(), ix.w.limited()
}
