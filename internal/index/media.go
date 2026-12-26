package index

import (
	"context"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
)

// Media lists the files of the given kinds inside a folder of a disk ("" for
// the whole disk), newest first by modification time, at most limit of them;
// more reports whether there were more. With a scope, only files in it are
// listed (as in search).
func (ix *Indexer) Media(ctx context.Context, disk, dir string, kinds []string, scope *Scope, limit int) ([]Hit, bool, error) {
	if len(kinds) == 0 || limit <= 0 {
		return nil, false, nil
	}
	where := []string{`f.disk = ?`, `f.is_dir = 0`, `f.kind IN (?` + strings.Repeat(`,?`, len(kinds)-1) + `)`}
	args := []any{disk}
	for _, k := range kinds {
		args = append(args, k)
	}
	if dir != "" {
		c, x := db.Inside("f.path", dir)
		where = append(where, c)
		args = append(args, x...)
	}
	if scope != nil {
		c, x := scopeSQL(disk, *scope)
		where = append(where, c)
		args = append(args, x...)
	}
	args = append(args, limit+1)
	rows, err := ix.db.QueryContext(ctx, `SELECT f.path, f.parent, f.name, f.size, f.mtime, f.kind FROM files f WHERE `+
		strings.Join(where, " AND ")+` ORDER BY f.mtime DESC, f.path LIMIT ?`, args...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		h := Hit{Disk: disk}
		var mt int64
		if err := rows.Scan(&h.Path, &h.Parent, &h.Name, &h.Size, &mt, &h.Kind); err != nil {
			return nil, false, err
		}
		h.MTime = time.Unix(mt, 0).UTC()
		out = append(out, h)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}

// ByExt lists the files inside a folder of a disk ("" for the whole disk)
// whose names end in one of exts (".epub"), in upper or lower case.
func (ix *Indexer) ByExt(ctx context.Context, disk, dir string, exts []string) ([]Hit, error) {
	if len(exts) == 0 {
		return nil, nil
	}
	where := `f.disk = ? AND f.is_dir = 0`
	args := []any{disk}
	if dir != "" {
		c, x := db.Inside("f.path", dir)
		where += ` AND ` + c
		args = append(args, x...)
	}
	var ors []string
	for _, e := range exts {
		ors = append(ors, `f.name LIKE ? ESCAPE '\'`)
		args = append(args, "%"+strings.TrimSuffix(likePrefix(e), "%"))
	}
	rows, err := ix.db.QueryContext(ctx, `SELECT f.path, f.parent, f.name, f.size, f.mtime, f.kind FROM files f WHERE `+
		where+` AND (`+strings.Join(ors, " OR ")+`) ORDER BY f.path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hit
	for rows.Next() {
		h := Hit{Disk: disk}
		var mt int64
		if err := rows.Scan(&h.Path, &h.Parent, &h.Name, &h.Size, &mt, &h.Kind); err != nil {
			return nil, err
		}
		h.MTime = time.Unix(mt, 0).UTC()
		out = append(out, h)
	}
	return out, rows.Err()
}
