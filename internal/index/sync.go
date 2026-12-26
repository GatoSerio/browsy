package index

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
)

// Sync support (phase 7a): stable IDs across moves and a change feed.

// The change feed keeps 90 days and at most two million changes.
const (
	ChangesKeep    = 90 * 24 * time.Hour
	ChangesMaxRows = 2_000_000
)

// Moved records that fromDisk/from was renamed or moved to toDisk/to, so the
// entry and everything below it keep their IDs. Call it right after the
// rename on disk and before the folders are refreshed. Rows already at the
// destination are replaced. If the source isn't indexed it does nothing; the
// refresh then treats the item as new.
func (ix *Indexer) Moved(ctx context.Context, fromDisk, from, toDisk, to string) error {
	if from == "" || to == "" || (fromDisk == toDisk && (from == to || strings.HasPrefix(to+"/", from+"/") || strings.HasPrefix(from+"/", to+"/"))) {
		return nil
	}
	defer ix.bump(toDisk)
	if fromDisk != toDisk {
		defer ix.bump(fromDisk)
	}
	tx, err := ix.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM files WHERE disk = ? AND path = ?`, fromDisk, from).Scan(&n); err != nil || n == 0 {
		return err
	}
	under, uargs := db.Under("path", to)
	if _, err := tx.ExecContext(ctx, `DELETE FROM files WHERE disk = ? AND `+under, append([]any{toDisk}, uargs...)...); err != nil {
		return err
	}
	// Index destination folders that aren't yet, so the feed never moves an
	// entry into a folder clients haven't heard of.
	var missing []string
	for p := parentOf(to); p != ""; p = parentOf(p) {
		var n int
		tx.QueryRowContext(ctx, `SELECT count(*) FROM files WHERE disk = ? AND path = ?`, toDisk, p).Scan(&n)
		if n > 0 {
			break
		}
		missing = append(missing, p)
	}
	gen := time.Now().UnixNano()
	for i := len(missing) - 1; i >= 0; i-- {
		info, err := os.Lstat(filepath.Join(disks.Dir(ix.root, toDisk), filepath.FromSlash(missing[i])))
		if err != nil {
			continue
		}
		r := toRow(missing[i], info)
		if _, err := tx.ExecContext(ctx, `INSERT INTO files(disk, path, parent, name, is_dir, size, mtime, kind, seen)
			VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(disk, path) DO NOTHING`,
			toDisk, r.path, r.parent, r.name, r.isDir, r.size, r.mtime, r.kind, gen); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE files SET disk = ?, path = ?, parent = ?, name = ?, kind = ?, seen = ? WHERE disk = ? AND path = ?`,
		toDisk, to, parentOf(to), path.Base(to), kindOfRow(ctx, tx, fromDisk, from, path.Base(to)), gen, fromDisk, from); err != nil {
		return err
	}
	// Descendants: swap the prefix of path and parent. They count as seen
	// now: a scan running meanwhile may already be past their new place.
	cut := utf8.RuneCountInString(from) + 1 // substr counts characters
	inside, iargs := db.Inside("path", from)
	if _, err := tx.ExecContext(ctx, `UPDATE files SET disk = ?, path = ? || substr(path, ?),
			parent = CASE WHEN parent = ? THEN ? ELSE ? || substr(parent, ?) END, seen = ?
		WHERE disk = ? AND `+inside,
		append([]any{toDisk, to + "/", cut + 1, from, to, to + "/", cut + 1, gen, fromDisk}, iargs...)...); err != nil {
		return err
	}
	// Content and image hashes move along: the bytes did not change, so the
	// duplicate and similar-image finders need not read the files again.
	// They stay valid only while size and mtime still match the index.
	for _, table := range []string{"hashes", "image_hashes"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE disk = ? AND `+under, append([]any{toDisk}, uargs...)...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET disk = ?, path = ? WHERE disk = ? AND path = ?`, toDisk, to, fromDisk, from); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET disk = ?, path = ? || substr(path, ?) WHERE disk = ? AND `+inside,
			append([]any{toDisk, to + "/", cut + 1, fromDisk}, iargs...)...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// kindOfRow works out the kind for a renamed entry (the extension may change).
func kindOfRow(ctx context.Context, tx *sql.Tx, disk, p, newName string) string {
	var isDir bool
	tx.QueryRowContext(ctx, `SELECT is_dir FROM files WHERE disk = ? AND path = ?`, disk, p).Scan(&isDir)
	return Kind(newName, isDir)
}

// Entry is one indexed file or folder, as sync clients see it.
type Entry struct {
	ID    int64  `json:"id"`
	Disk  string `json:"disk"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"` // unix seconds
	ETag  string `json:"etag,omitempty"`
}

// IndexETag is the weak validator for an entry known only from the index:
// size and whole-second modification time.
func IndexETag(size, mtime int64) string {
	return `W/"` + strconv.FormatInt(size, 16) + "-" + strconv.FormatInt(mtime, 16) + `"`
}

// Change is one entry of the change feed.
type Change struct {
	Seq     int64  `json:"seq"`
	Op      string `json:"op"` // create|update|move|delete
	ID      int64  `json:"id"`
	Disk    string `json:"disk"`
	Path    string `json:"path"`
	OldDisk string `json:"oldDisk,omitempty"`
	OldPath string `json:"oldPath,omitempty"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	Mtime   int64  `json:"mtime"`
	ETag    string `json:"etag,omitempty"`
}

// ErrCursorExpired means changes after the cursor were pruned: the client must
// list everything again.
var ErrCursorExpired = errors.New("cursor too old: list everything again")

// Cursor returns the newest change and the oldest cursor still served.
func (ix *Indexer) Cursor(ctx context.Context) (latest, floor int64, err error) {
	err = ix.db.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM changes`).Scan(&latest)
	if err != nil {
		return
	}
	floor = ix.floor(ctx)
	if latest < floor {
		latest = floor
	}
	return
}

func (ix *Indexer) floor(ctx context.Context) int64 {
	var v string
	ix.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'sync_floor'`).Scan(&v)
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

// Changes returns up to limit changes after cursor on the given disks. A move
// between a listed and an unlisted disk is reported as a create or delete.
func (ix *Indexer) Changes(ctx context.Context, cursor int64, disks []string, limit int) (out []Change, next int64, more bool, err error) {
	if cursor < ix.floor(ctx) {
		return nil, cursor, false, ErrCursorExpired
	}
	out = []Change{}
	next = cursor
	if limit <= 0 || limit > 5000 {
		limit = 1000
	}
	allowed := map[string]bool{}
	for _, d := range disks {
		allowed[d] = true
	}
	// Read in batches so changes on other disks don't starve the result, but
	// don't scan without end in one request.
	stopped := false // left rows unread: at the limit or out of batches
	for batch := 0; ; batch++ {
		if batch == 20 {
			stopped = true
			break
		}
		rows, err := ix.db.QueryContext(ctx, `SELECT seq, op, file_id, disk, path, coalesce(old_disk, ''), coalesce(old_path, ''), is_dir, size, mtime
			FROM changes WHERE seq > ? ORDER BY seq LIMIT ?`, next, limit)
		if err != nil {
			return nil, cursor, false, err
		}
		n := 0
		for len(out) < limit && rows.Next() {
			var c Change
			if err := rows.Scan(&c.Seq, &c.Op, &c.ID, &c.Disk, &c.Path, &c.OldDisk, &c.OldPath, &c.IsDir, &c.Size, &c.Mtime); err != nil {
				rows.Close()
				return nil, cursor, false, err
			}
			n++
			next = c.Seq
			if c.Op == "move" && allowed[c.Disk] != allowed[c.OldDisk] {
				if allowed[c.Disk] {
					c.Op, c.OldDisk, c.OldPath = "create", "", ""
				} else {
					c.Op, c.Disk, c.Path, c.OldDisk, c.OldPath = "delete", c.OldDisk, c.OldPath, "", ""
				}
			}
			if !allowed[c.Disk] {
				continue
			}
			if !c.IsDir && c.Op != "delete" {
				c.ETag = IndexETag(c.Size, c.Mtime)
			}
			out = append(out, c)
		}
		rows.Close()
		if len(out) == limit {
			stopped = true
			break
		}
		if n < limit {
			break
		}
	}
	// Only report more when this page stopped early; a change written just
	// now is simply picked up by the next request.
	if stopped {
		ix.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM changes WHERE seq > ?)`, next).Scan(&more)
	}
	return out, next, more, nil
}

// List returns indexed entries of one disk (optionally below a folder) in ID
// order, starting after the given ID.
func (ix *Indexer) List(ctx context.Context, disk, under string, after int64, limit int) ([]Entry, bool, error) {
	if limit <= 0 || limit > 10000 {
		limit = 5000
	}
	q := `SELECT id, path, is_dir, size, mtime FROM files WHERE disk = ? AND id > ?`
	args := []any{disk, after}
	if under != "" {
		inside, iargs := db.Inside("path", under)
		q += ` AND ` + inside
		args = append(args, iargs...)
	}
	q += ` ORDER BY id LIMIT ?`
	args = append(args, limit+1)
	rows, err := ix.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		e := Entry{Disk: disk}
		if err := rows.Scan(&e.ID, &e.Path, &e.IsDir, &e.Size, &e.Mtime); err != nil {
			return nil, false, err
		}
		if !e.IsDir {
			e.ETag = IndexETag(e.Size, e.Mtime)
		}
		out = append(out, e)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}

// Lookup finds an entry by ID or by disk and path.
func (ix *Indexer) Lookup(ctx context.Context, id int64, disk, p string) (*Entry, error) {
	e := &Entry{}
	var err error
	if id > 0 {
		err = ix.db.QueryRowContext(ctx, `SELECT id, disk, path, is_dir, size, mtime FROM files WHERE id = ?`, id).
			Scan(&e.ID, &e.Disk, &e.Path, &e.IsDir, &e.Size, &e.Mtime)
	} else {
		err = ix.db.QueryRowContext(ctx, `SELECT id, disk, path, is_dir, size, mtime FROM files WHERE disk = ? AND path = ?`, disk, p).
			Scan(&e.ID, &e.Disk, &e.Path, &e.IsDir, &e.Size, &e.Mtime)
	}
	if err != nil {
		return nil, err
	}
	if !e.IsDir {
		e.ETag = IndexETag(e.Size, e.Mtime)
	}
	return e, nil
}

// PruneChanges drops changes older than maxAge and keeps at most maxRows.
// Clients with an older cursor are told to list everything again.
func (ix *Indexer) PruneChanges(ctx context.Context, maxAge time.Duration, maxRows int64) error {
	var latest, cutAge, cut int64
	if err := ix.db.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM changes`).Scan(&latest); err != nil {
		return err
	}
	ix.db.QueryRowContext(ctx, `SELECT coalesce(max(seq), 0) FROM changes WHERE at < ?`, time.Now().Add(-maxAge).Unix()).Scan(&cutAge)
	cut = max(cutAge, latest-maxRows)
	if cut <= ix.floor(ctx) {
		return nil
	}
	if _, err := ix.db.ExecContext(ctx, `DELETE FROM changes WHERE seq <= ?`, cut); err != nil {
		return err
	}
	_, err := ix.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES ('sync_floor', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.FormatInt(cut, 10))
	return err
}
