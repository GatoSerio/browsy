package index

import (
	"context"
	"database/sql"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
)

// Tree tags: for every folder, the seq of the newest change anywhere below
// it, derived from the change feed. Folder ETags for the Nextcloud client are
// built from them (see api/nextcloud.go).

var treeMu sync.Mutex // one catch-up at a time

// RunTree keeps tree tags up to date until ctx ends.
func (ix *Indexer) RunTree(ctx context.Context) {
	// Woken when the index changes, so an idle server does nothing. The
	// slow tick covers rows changed without the indexer (a space renamed).
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := ix.CatchUpTree(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("index: tree tags", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-ix.treeWake:
			// Changes come in bursts: take a second's worth together.
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

// CatchUpTree applies every change not yet reflected in the tree tags. It is
// cheap when there is nothing new, so request handlers call it too.
func (ix *Indexer) CatchUpTree(ctx context.Context) error {
	treeMu.Lock()
	defer treeMu.Unlock()
	for {
		n, err := ix.treeBatch(ctx, 5000)
		if err != nil || n == 0 {
			return err
		}
	}
}

func (ix *Indexer) treeCursor(ctx context.Context) int64 {
	var v string
	ix.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'tree_cursor'`).Scan(&v)
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

type treeKey struct{ disk, path string }

func (ix *Indexer) treeBatch(ctx context.Context, limit int) (int, error) {
	cursor := ix.treeCursor(ctx)
	rows, err := ix.db.QueryContext(ctx, `SELECT seq, op, disk, path, coalesce(old_disk, ''), coalesce(old_path, ''), is_dir
		FROM changes WHERE seq > ? ORDER BY seq LIMIT ?`, cursor, limit)
	if err != nil {
		return 0, err
	}
	type change struct {
		seq                              int64
		op, disk, path, oldDisk, oldPath string
		isDir                            bool
	}
	var list []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.seq, &c.op, &c.disk, &c.path, &c.oldDisk, &c.oldPath, &c.isDir); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return 0, err
	}

	tx, err := ix.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	pending := map[treeKey]int64{}
	touch := func(disk, p string, self bool, seq int64) {
		if !self {
			p = parentOf(p)
		}
		for {
			k := treeKey{disk, p}
			if seq > pending[k] {
				pending[k] = seq
			}
			if p == "" {
				return
			}
			p = parentOf(p)
		}
	}
	// forget drops the tags of a folder that is gone (or moved away), so a
	// different folder later at the same path starts afresh.
	forget := func(disk, p string) error {
		for k := range pending {
			if k.disk == disk && (k.path == p || strings.HasPrefix(k.path, p+"/")) {
				delete(pending, k)
			}
		}
		under, args := db.Under("path", p)
		_, err := tx.ExecContext(ctx, `DELETE FROM tree_seq WHERE disk = ? AND `+under, append([]any{disk}, args...)...)
		return err
	}
	for _, c := range list {
		switch c.op {
		case "delete":
			if c.isDir && c.path != "" {
				if err := forget(c.disk, c.path); err != nil {
					return 0, err
				}
			}
			touch(c.disk, c.path, false, c.seq)
		case "move":
			if c.isDir && c.oldPath != "" {
				if err := forget(c.oldDisk, c.oldPath); err != nil {
					return 0, err
				}
			}
			touch(c.oldDisk, c.oldPath, false, c.seq)
			touch(c.disk, c.path, c.isDir, c.seq)
		default: // create, update
			touch(c.disk, c.path, c.isDir, c.seq)
		}
	}
	for k, seq := range pending {
		if _, err := tx.ExecContext(ctx, `INSERT INTO tree_seq(disk, path, seq) VALUES (?,?,?)
			ON CONFLICT(disk, path) DO UPDATE SET seq = max(seq, excluded.seq)`, k.disk, k.path, seq); err != nil {
			return 0, err
		}
	}
	last := list[len(list)-1].seq
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES ('tree_cursor', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.FormatInt(last, 10)); err != nil {
		return 0, err
	}
	return len(list), tx.Commit()
}

// TreeSeq returns the tree tag of a folder (0 if nothing below it has
// changed since tags were first recorded).
func (ix *Indexer) TreeSeq(ctx context.Context, disk, dir string) int64 {
	var n sql.NullInt64
	ix.db.QueryRowContext(ctx, `SELECT seq FROM tree_seq WHERE disk = ? AND path = ?`, disk, dir).Scan(&n)
	return n.Int64
}
