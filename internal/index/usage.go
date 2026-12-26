package index

import (
	"context"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// Agg is the total below a folder.
type Agg struct {
	Size  int64 `json:"size"`
	Files int64 `json:"files"`
	Dirs  int64 `json:"dirs"`
}

type dirTotals struct {
	version  int64
	computed time.Time
	m        map[string]Agg // folder path ("" = disk root) → totals below it
}

type usageCache struct {
	mu    sync.Mutex
	disks map[string]*dirTotals
	sf    singleflight.Group
}

// totals returns the size of every folder on a disk, computed in one pass
// over the index. The result is reused until the index changes, and at most
// recomputed every 30 seconds while it keeps changing (a stale answer is
// fine for a usage chart).
func (ix *Indexer) totals(ctx context.Context, disk string) (map[string]Agg, error) {
	ver := ix.Version(disk)
	ix.usage.mu.Lock()
	if ix.usage.disks == nil {
		ix.usage.disks = map[string]*dirTotals{}
	}
	cur := ix.usage.disks[disk]
	ix.usage.mu.Unlock()
	if cur != nil && (cur.version == ver || time.Since(cur.computed) < 30*time.Second) {
		return cur.m, nil
	}
	v, err, _ := ix.usage.sf.Do(disk, func() (any, error) {
		m, err := ix.computeTotals(ctx, disk)
		if err != nil {
			return nil, err
		}
		ix.usage.mu.Lock()
		ix.usage.disks[disk] = &dirTotals{version: ver, computed: time.Now(), m: m}
		ix.usage.mu.Unlock()
		return m, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(map[string]Agg), nil
}

// FolderTotals gives every folder's total on a disk for the file list, without
// making the list wait long: what is cached comes back at once (refreshed in
// the background when the index has changed), and a first computation is
// waited for at most wait. ok is false when there is nothing to show yet: the
// first scan hasn't finished (totals would be too small), or the computation
// is still running.
func (ix *Indexer) FolderTotals(disk string, wait time.Duration) (m map[string]Agg, ok bool) {
	if !ix.Scanned(disk) {
		return nil, false
	}
	ix.usage.mu.Lock()
	if ix.usage.disks == nil {
		ix.usage.disks = map[string]*dirTotals{}
	}
	cur := ix.usage.disks[disk]
	ix.usage.mu.Unlock()
	if cur != nil {
		if cur.version != ix.Version(disk) && time.Since(cur.computed) >= 30*time.Second {
			go ix.totals(context.Background(), disk)
		}
		return cur.m, true
	}
	done := make(chan map[string]Agg, 1)
	go func() {
		m, _ := ix.totals(context.Background(), disk)
		done <- m
	}()
	select {
	case m := <-done:
		return m, m != nil
	case <-time.After(wait):
		return nil, false
	}
}

// Scanned says whether a disk's first full scan has finished.
func (ix *Indexer) Scanned(disk string) bool {
	var n int
	ix.db.QueryRow(`SELECT COUNT(*) FROM scans WHERE disk = ? AND finished_at IS NOT NULL`, disk).Scan(&n)
	return n > 0
}

func (ix *Indexer) computeTotals(ctx context.Context, disk string) (map[string]Agg, error) {
	rows, err := ix.db.QueryContext(ctx, `SELECT path, parent, is_dir, size FROM files WHERE disk = ?`, disk)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]Agg{"": {}}
	direct := map[string]*Agg{} // what is right inside each folder
	for rows.Next() {
		var rel, parent string
		var isDir bool
		var size int64
		if err := rows.Scan(&rel, &parent, &isDir, &size); err != nil {
			return nil, err
		}
		if _, ok := m[rel]; isDir && !ok {
			m[rel] = Agg{} // so an empty folder has a total too (0)
		}
		d := direct[parent]
		if d == nil {
			d = &Agg{}
			direct[parent] = d
		}
		if isDir {
			d.Dirs++
		} else {
			d.Files++
			d.Size += size
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Each folder's own sum goes to it and every folder above it: once per
	// folder, not once per file.
	for dir, d := range direct {
		for p := dir; ; p = parentOf(p) {
			a := m[p]
			a.Size += d.Size
			a.Files += d.Files
			a.Dirs += d.Dirs
			m[p] = a
			if p == "" {
				break
			}
		}
	}
	return m, nil
}

type UsageEntry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	Files int64  `json:"files"`
	Mtime int64  `json:"mtime"`
}

type KindTotal struct {
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
	Files int64  `json:"files"`
}

type Usage struct {
	Path     string       `json:"path"`
	Total    Agg          `json:"total"`
	Children []UsageEntry `json:"children"` // largest first
	Others   *UsageEntry  `json:"others,omitempty"`
	Kinds    []KindTotal  `json:"kinds"`
	Indexed  bool         `json:"indexed"` // false while the first scan has not finished
}

// Usage returns what takes the space in a folder: its children by total size
// (at most limit, the rest summed as "others") and a breakdown by file kind.
func (ix *Indexer) Usage(ctx context.Context, disk, dir string, limit int) (*Usage, error) {
	dir = strings.Trim(path.Clean("/"+dir), "/")
	m, err := ix.totals(ctx, disk)
	if err != nil {
		return nil, err
	}
	u := &Usage{Path: dir, Total: m[dir], Children: []UsageEntry{}, Kinds: []KindTotal{}}
	var st string
	ix.db.QueryRowContext(ctx, `SELECT status FROM scans WHERE disk = ? AND finished_at IS NOT NULL`, disk).Scan(&st)
	u.Indexed = st != ""

	rows, err := ix.db.QueryContext(ctx, `SELECT name, is_dir, size, mtime FROM files WHERE disk = ? AND parent = ?`, disk, dir)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e UsageEntry
		if err := rows.Scan(&e.Name, &e.IsDir, &e.Size, &e.Mtime); err != nil {
			rows.Close()
			return nil, err
		}
		if e.IsDir {
			a := m[path.Join(dir, e.Name)]
			e.Size, e.Files = a.Size, a.Files
		} else {
			e.Files = 1
		}
		u.Children = append(u.Children, e)
	}
	rows.Close()
	sort.Slice(u.Children, func(i, j int) bool {
		if u.Children[i].Size != u.Children[j].Size {
			return u.Children[i].Size > u.Children[j].Size
		}
		return u.Children[i].Name < u.Children[j].Name
	})
	if limit > 0 && len(u.Children) > limit {
		var o UsageEntry // unnamed; the UI labels it
		for _, c := range u.Children[limit:] {
			o.Size += c.Size
			o.Files += c.Files
		}
		u.Others = &o
		u.Children = u.Children[:limit]
	}

	// By kind, below this folder.
	q := `SELECT kind, SUM(size), COUNT(*) FROM files WHERE disk = ? AND is_dir = 0`
	args := []any{disk}
	if dir != "" {
		q += ` AND path >= ? AND path < ?` // range on the (disk, path) index: everything under dir/
		args = append(args, dir+"/", dir+"0")
	}
	rows, err = ix.db.QueryContext(ctx, q+` GROUP BY kind ORDER BY 2 DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k KindTotal
		if err := rows.Scan(&k.Kind, &k.Size, &k.Files); err != nil {
			return nil, err
		}
		u.Kinds = append(u.Kinds, k)
	}
	return u, rows.Err()
}
