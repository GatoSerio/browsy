package index

import (
	"context"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// Storage by category: what a whole disk holds, in a few groups people
// recognise (videos, photos, music, documents, archives, backups, other).
// Backups are counted once: a video inside a backup folder is a backup, not
// a video.

// The categories, in the order they are shown.
var CategoryOrder = []string{"videos", "photos", "music", "documents", "archives", "backups", "other"}

// Folder names that hold backups (any letter case): files anywhere inside
// them are backups.
var backupFolders = []string{"backup", "backups", "time machine", "time machine backups", "windowsimagebackup"}

// Folder name endings of backup bundles (Time Machine, macOS disk bundles).
var backupBundles = []string{".backupdb", ".backupbundle", ".sparsebundle"}

// File extensions of backup files: .bak copies, Veeam, Acronis, Windows
// Backup, Ghost, Macrium, ShadowProtect, Symantec, QuickBooks.
var backupExts = []string{"bak", "bkp", "bck", "backup", "vbk", "vib", "vrb", "vbm", "tib", "tibx", "bkf", "gho", "ghs", "mrimg", "spf", "v2i", "qbb", "wbcat"}

type Category struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Files int64  `json:"files"`
}

type Categories struct {
	Disk       string     `json:"disk"`
	Size       int64      `json:"size"`
	Files      int64      `json:"files"`
	Categories []Category `json:"categories"` // every category, in CategoryOrder
	Indexed    bool       `json:"indexed"`    // false while the first scan has not finished
}

type catEntry struct {
	version  int64
	roots    string
	computed time.Time
	c        *Categories
}

type catCache struct {
	mu    sync.Mutex
	disks map[string]*catEntry
	sf    singleflight.Group
}

// DiskCategories sums a disk's files by category from the index. backupRoots
// are folders on this disk that hold backups (scheduled-copy destinations;
// "" is the whole disk). Like the usage totals, the result is reused until
// the index changes, and recomputed at most every 30 seconds while it keeps
// changing.
func (ix *Indexer) DiskCategories(ctx context.Context, disk string, backupRoots []string) (*Categories, error) {
	roots := make([]string, 0, len(backupRoots))
	for _, r := range backupRoots {
		roots = append(roots, strings.Trim(path.Clean("/"+r), "/"))
	}
	slices.Sort(roots)
	roots = slices.Compact(roots)
	key := strings.Join(roots, "\x00")
	ver := ix.Version(disk)

	ix.cats.mu.Lock()
	if ix.cats.disks == nil {
		ix.cats.disks = map[string]*catEntry{}
	}
	cur := ix.cats.disks[disk]
	ix.cats.mu.Unlock()
	if cur != nil && cur.roots == key && (cur.version == ver || time.Since(cur.computed) < 30*time.Second) {
		return cur.c, nil
	}
	v, err, _ := ix.cats.sf.Do(disk+"\x01"+key, func() (any, error) {
		c, err := ix.computeCategories(ctx, disk, roots)
		if err != nil {
			return nil, err
		}
		ix.cats.mu.Lock()
		ix.cats.disks[disk] = &catEntry{version: ver, roots: key, computed: time.Now(), c: c}
		ix.cats.mu.Unlock()
		return c, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*Categories), nil
}

// backupCond is the SQL condition for a file that is a backup. Everything
// in it is a fixed pattern except the roots, which are bound.
func backupCond(roots []string) (string, []any) {
	var or []string
	var args []any
	for _, r := range roots {
		if r == "" {
			return "1", nil // the whole disk holds backups
		}
		or = append(or, "(path >= ? AND path < ?)") // everything under r/ ('0' sorts after '/')
		args = append(args, r+"/", r+"0")
	}
	for _, f := range backupFolders {
		or = append(or, "('/' || path) LIKE '%/"+f+"/%'") // LIKE ignores ASCII case
	}
	for _, b := range backupBundles {
		or = append(or, "path LIKE '%"+b+"/%'")
	}
	for _, e := range backupExts {
		or = append(or, "name LIKE '%."+e+"'")
	}
	return strings.Join(or, " OR "), args
}

func (ix *Indexer) computeCategories(ctx context.Context, disk string, roots []string) (*Categories, error) {
	cond, args := backupCond(roots)
	q := `SELECT CASE
		WHEN ` + cond + ` THEN 'backups'
		WHEN kind = 'video' THEN 'videos'
		WHEN kind = 'image' THEN 'photos'
		WHEN kind = 'audio' THEN 'music'
		WHEN kind IN ('pdf', 'document', 'text') THEN 'documents'
		WHEN kind = 'archive' THEN 'archives'
		ELSE 'other' END AS cat, SUM(size), COUNT(*)
		FROM files WHERE disk = ? AND is_dir = 0 GROUP BY cat`
	rows, err := ix.db.QueryContext(ctx, q, append(args, disk)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	got := map[string]Category{}
	c := &Categories{Disk: disk, Categories: []Category{}}
	for rows.Next() {
		var k Category
		if err := rows.Scan(&k.Name, &k.Size, &k.Files); err != nil {
			return nil, err
		}
		got[k.Name] = k
		c.Size += k.Size
		c.Files += k.Files
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, name := range CategoryOrder {
		k := got[name]
		k.Name = name
		c.Categories = append(c.Categories, k)
	}
	c.Indexed = ix.Scanned(disk)
	return c, nil
}
