package index

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/GatoSerio/browsy/internal/db"
)

type Query struct {
	Text    string
	Content bool     // search the text inside files instead of names and paths
	Disks   []string // only these disks (required: the caller's accessible disks)
	// Scopes narrows disks to some folders: allowed folders ("" = all of it)
	// minus denied ones inside them. A disk in Disks without a scope is searched whole.
	Scopes  map[string]Scope
	In      string   // only what is inside this folder (with one disk)
	Named   []string // only files with a name like one of these, as SQL's LIKE: "%.md"
	Kind    string   // folder|image|video|audio|pdf|text|archive|other, or "" for all
	MinSize int64
	MaxSize int64 // 0 = no limit
	After   int64 // unix seconds, 0 = no limit
	Before  int64
	Sort    string // relevance|name|size|mtime|-size|-mtime
	Limit   int
	Offset  int
	// Tags and colour labels are each person's own (TagUser): every one of
	// Tags must be on a file, Label is its colour, and with TagWords the
	// words typed also find files with a tag that starts with them.
	TagUser  int64
	Tags     []string
	Label    string
	TagWords bool
}

// Scope is the part of a disk a search may return.
type Scope struct {
	Allow []string
	Deny  []string
}

// scopeSQL is the condition for one disk's scope (f.path in an allowed folder
// and in no denied one).
func scopeSQL(disk string, sc Scope) (string, []any) {
	in := func(p string) (string, []any) {
		if p == "" {
			return "1", nil
		}
		return db.Under("f.path", p)
	}
	var allow []string
	args := []any{disk}
	for _, a := range sc.Allow {
		c, x := in(a)
		allow = append(allow, c)
		args = append(args, x...)
	}
	if len(allow) == 0 {
		return "0", nil
	}
	cond := `(f.disk = ? AND (` + strings.Join(allow, " OR ") + `)`
	for _, d := range sc.Deny {
		c, x := in(d)
		cond += ` AND NOT ` + c
		args = append(args, x...)
	}
	return cond + `)`, args
}

// ScopesSQL is the condition for rows of a table f (columns disk and path)
// on one of these disks and in its scope; a disk without one counts whole.
func ScopesSQL(disks []string, scopes map[string]Scope) (string, []any) {
	if len(disks) == 0 {
		return "0", nil
	}
	var ors []string
	var args []any
	for _, d := range disks {
		sc, ok := scopes[d]
		if !ok {
			sc = Scope{Allow: []string{""}}
		}
		c, x := scopeSQL(d, sc)
		ors = append(ors, c)
		args = append(args, x...)
	}
	return `(` + strings.Join(ors, " OR ") + `)`, args
}

type Hit struct {
	Disk   string    `json:"disk"`
	Path   string    `json:"path"`
	Parent string    `json:"parent"`
	Name   string    `json:"name"`
	IsDir  bool      `json:"isDir"`
	Size   int64     `json:"size"`
	MTime  time.Time `json:"mtime"`
	Kind   string    `json:"kind"`
	// Snippet is text around the match, for content searches. Matched words
	// are wrapped in \x01 and \x02.
	Snippet string `json:"snippet,omitempty"`
	// The searcher's own tags and colour label on it (filled in by the API).
	Tags  []string `json:"tags,omitempty"`
	Label string   `json:"label,omitempty"`
}

type Result struct {
	Hits   []Hit `json:"hits"`
	Total  int   `json:"total"` // capped at maxCount
	More   bool  `json:"more"`  // total was capped
	TookMS int64 `json:"tookMs"`
}

const maxCount = 10000

// ftsQuery turns what the user typed into an FTS5 query: every word must
// match the start of a word in the name or path. "IMG_2023 beach" becomes
// "IMG_2023"* "beach"*, and FTS5 splits IMG_2023 into the phrase "img 2023".
func ftsQuery(text string) string {
	var terms []string
	for _, w := range strings.Fields(text) {
		if !strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		terms = append(terms, `"`+strings.ReplaceAll(w, `"`, `""`)+`"*`)
	}
	return strings.Join(terms, " ")
}

func (ix *Indexer) Search(ctx context.Context, q Query) (*Result, error) {
	start := time.Now()
	res := &Result{Hits: []Hit{}}
	if len(q.Disks) == 0 {
		return res, nil
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}

	var from, order string
	var where []string
	var args []any
	match := ftsQuery(q.Text)
	if q.Content && match == "" {
		return res, nil
	}
	tagWords := !q.Content && match != "" && q.TagWords && ix.tagsMatch(ctx, q.TagUser, q.Text)
	if tagWords {
		// Each word matches the name or path, or starts one of the person's
		// tags on the file. Files matching by name rank first, by relevance.
		from = `files f LEFT JOIN (SELECT rowid AS rid, bm25(files_fts, 10.0, 1.0) AS rank FROM files_fts WHERE files_fts MATCH ?) m ON m.rid = f.id`
		args = append(args, match)
		for _, w := range strings.Fields(q.Text) {
			m := ftsQuery(w)
			if m == "" {
				continue
			}
			where = append(where, `(f.id IN (SELECT rowid FROM files_fts WHERE files_fts MATCH ?) OR EXISTS (SELECT 1 FROM file_tags t
				WHERE t.user_id = ? AND t.disk = f.disk AND t.path = f.path AND t.tag LIKE ? ESCAPE '\'))`)
			args = append(args, m, q.TagUser, likePrefix(w))
		}
	} else if q.Content {
		from = `content_fts JOIN files f ON f.id = content_fts.rowid`
		where = append(where, `content_fts MATCH ?`)
		args = append(args, match)
	} else if match != "" {
		from = `files_fts JOIN files f ON f.id = files_fts.rowid`
		where = append(where, `files_fts MATCH ?`)
		args = append(args, match)
	} else if strings.TrimSpace(q.Text) != "" {
		return res, nil // only punctuation typed
	} else {
		from = `files f`
	}
	c, x := ScopesSQL(q.Disks, q.Scopes)
	where = append(where, c)
	args = append(args, x...)
	if q.In != "" {
		c, x := db.Inside("f.path", q.In)
		where = append(where, c)
		args = append(args, x...)
	}
	for _, t := range q.Tags {
		where = append(where, `EXISTS (SELECT 1 FROM file_tags t WHERE t.user_id = ? AND t.disk = f.disk AND t.path = f.path AND t.tag = ?)`)
		args = append(args, q.TagUser, t)
	}
	if q.Label != "" {
		where = append(where, `EXISTS (SELECT 1 FROM file_labels l WHERE l.user_id = ? AND l.disk = f.disk AND l.path = f.path AND l.color = ?)`)
		args = append(args, q.TagUser, q.Label)
	}
	if len(q.Named) > 0 {
		like := make([]string, len(q.Named))
		for i, n := range q.Named {
			like[i] = `f.name LIKE ?`
			args = append(args, n)
		}
		where = append(where, `f.is_dir = 0 AND (`+strings.Join(like, " OR ")+`)`)
	}
	if q.Kind != "" {
		where = append(where, `f.kind = ?`)
		args = append(args, q.Kind)
	}
	if q.MinSize > 0 {
		where = append(where, `f.size >= ?`)
		args = append(args, q.MinSize)
	}
	if q.MaxSize > 0 {
		where = append(where, `f.size <= ?`)
		args = append(args, q.MaxSize)
	}
	if q.After > 0 {
		where = append(where, `f.mtime >= ?`)
		args = append(args, q.After)
	}
	if q.Before > 0 {
		where = append(where, `f.mtime < ?`)
		args = append(args, q.Before)
	}
	switch q.Sort {
	case "name":
		order = `f.name COLLATE NOCASE`
	case "size":
		order = `f.size`
	case "-size":
		order = `f.size DESC`
	case "mtime":
		order = `f.mtime`
	case "-mtime":
		order = `f.mtime DESC`
	default:
		if q.Content {
			order = `bm25(content_fts)`
		} else if tagWords {
			order = `COALESCE(m.rank, 0)`
		} else if match != "" {
			// Matches in the name count ten times more than matches in the path.
			order = `bm25(files_fts, 10.0, 1.0)`
		} else {
			order = `f.mtime DESC`
		}
	}
	cond := strings.Join(where, " AND ")

	if err := ix.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM `+from+` WHERE `+cond+` LIMIT `+strconv.Itoa(maxCount+1)+`)`, args...).
		Scan(&res.Total); err != nil {
		return nil, err
	}
	if res.Total > maxCount {
		res.Total, res.More = maxCount, true
	}

	snippet := `''`
	if q.Content {
		snippet = `snippet(content_fts, 0, char(1), char(2), '…', 24)`
	}
	rows, err := ix.db.QueryContext(ctx, `SELECT f.disk, f.path, f.parent, f.name, f.is_dir, f.size, f.mtime, f.kind, `+snippet+` FROM `+from+
		` WHERE `+cond+` ORDER BY `+order+`, f.id LIMIT ? OFFSET ?`, append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h Hit
		var mt int64
		if err := rows.Scan(&h.Disk, &h.Path, &h.Parent, &h.Name, &h.IsDir, &h.Size, &mt, &h.Kind, &h.Snippet); err != nil {
			return nil, err
		}
		h.MTime = time.Unix(mt, 0).UTC()
		res.Hits = append(res.Hits, h)
	}
	res.TookMS = time.Since(start).Milliseconds()
	return res, rows.Err()
}

// tagsMatch says whether any word starts one of the person's tags.
func (ix *Indexer) tagsMatch(ctx context.Context, user int64, text string) bool {
	if user == 0 {
		return false
	}
	var conds []string
	args := []any{user}
	for _, w := range strings.Fields(text) {
		conds = append(conds, `tag LIKE ? ESCAPE '\'`)
		args = append(args, likePrefix(w))
	}
	if len(conds) == 0 {
		return false
	}
	var n int
	ix.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM file_tags WHERE user_id = ? AND (`+strings.Join(conds, " OR ")+`))`, args...).Scan(&n)
	return n == 1
}

// likePrefix is a LIKE pattern for text starting with w.
func likePrefix(w string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
}
