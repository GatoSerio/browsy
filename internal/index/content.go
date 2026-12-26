package index

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/extract"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Content search: a background worker reads the text of text files, PDFs
// and Office documents into content_files, one file at a time, so it never
// competes much with people using the disks. Each row records the size and
// mtime of the version it read; a changed file is read again.

const contentKinds = `('text', 'pdf', 'document')`

// RunContent keeps the content index up to date until ctx ends.
func (ix *Indexer) RunContent(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second): // let the first scans start
	}
	for {
		n, err := ix.contentBatch(ctx, 100)
		if err != nil && ctx.Err() == nil {
			slog.Warn("content index", "err", err)
		}
		wait := 2 * time.Second
		if n == 0 {
			wait = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// contentBatch reads up to limit files whose text is missing or stale and
// returns how many it handled.
func (ix *Indexer) contentBatch(ctx context.Context, limit int) (int, error) {
	// Only mounted disks: an offline disk keeps its text until it returns.
	list, err := disks.List(ix.root, ix.requireMount)
	if err != nil {
		return 0, err
	}
	var args []any
	for _, d := range list {
		if d.Mounted {
			args = append(args, d.Name)
		}
	}
	if len(args) == 0 {
		return 0, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	rows, err := ix.db.QueryContext(ctx, `SELECT f.id, f.disk, f.path, f.name, f.kind, f.size, f.mtime
		FROM files f LEFT JOIN content_files c ON c.file_id = f.id
		WHERE f.kind IN `+contentKinds+` AND f.size > 0 AND f.disk IN (`+ph+`)
		  AND (c.file_id IS NULL OR c.size != f.size OR c.mtime != f.mtime)
		LIMIT ?`, append(args, limit)...)
	if err != nil {
		return 0, err
	}
	type item struct {
		id                     int64
		disk, path, name, kind string
		size, mtime            int64
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.disk, &it.path, &it.name, &it.kind, &it.size, &it.mtime); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	done := 0
	for _, it := range items {
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		root := disks.Dir(ix.root, it.disk)
		body := ""
		if extract.Searchable(it.name, it.kind) {
			abs, err := fsx.Resolve(root, it.path)
			if err == nil {
				body, err = readText(ctx, abs, it.name, it.kind)
			}
			if err != nil && ctx.Err() != nil {
				return done, ctx.Err()
			}
		}
		// Files without text get an empty row too, so they are not read
		// again until they change.
		if _, err := ix.db.ExecContext(ctx, `INSERT INTO content_files(file_id, size, mtime, body) VALUES (?,?,?,?)
			ON CONFLICT(file_id) DO UPDATE SET size = excluded.size, mtime = excluded.mtime, body = excluded.body`,
			it.id, it.size, it.mtime, body); err != nil {
			return done, err
		}
		done++
	}
	return done, nil
}

// readTimeout bounds the time spent reading one file's text.
var readTimeout = 30 * time.Second

// readText reads one file's text within readTimeout. A crafted file that
// crashes the reader is logged and skipped, not fatal to the indexer.
func readText(ctx context.Context, abs, name, kind string) (body string, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("content index: reader crashed", "path", abs, "panic", r)
			body, err = "", extract.ErrNoText
		}
	}()
	cctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return readTextFn(cctx, abs, name, kind)
}

// readTextFn is swapped in tests.
var readTextFn = extract.Text

// ContentStatus says how much of the content index is done.
type ContentStatus struct {
	Enabled bool  `json:"enabled"`
	Files   int64 `json:"files"`   // files whose text can be searched
	Pending int64 `json:"pending"` // files still to read
}

func (ix *Indexer) ContentStatus(ctx context.Context, disks []string) (ContentStatus, error) {
	st := ContentStatus{Enabled: true}
	if len(disks) == 0 {
		return st, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(disks)), ",")
	args := make([]any, len(disks))
	for i, d := range disks {
		args[i] = d
	}
	err := ix.db.QueryRowContext(ctx, `SELECT
			COUNT(*),
			COALESCE(SUM(c.file_id IS NULL OR c.size != f.size OR c.mtime != f.mtime), 0)
		FROM files f LEFT JOIN content_files c ON c.file_id = f.id
		WHERE f.kind IN `+contentKinds+` AND f.size > 0 AND f.disk IN (`+ph+`)`, args...).Scan(&st.Files, &st.Pending)
	return st, err
}

// ContentBatchForTest reads one batch of files right away.
func (ix *Indexer) ContentBatchForTest(ctx context.Context) (int, error) {
	return ix.contentBatch(ctx, 100)
}
