package api

import (
	"context"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/db"
)

// Tags and colour labels: each person's own words and one colour on any
// file or folder they can open, shown in the file list and the details
// panel, and searchable ("tag:holidays", or a tag's first letters). Like
// favorites they follow renames and moves (moveGrants), stay when the item
// goes to the trash (and come back with it), and are left out of answers
// while the item is gone or the person can't open it.

var labelColors = map[string]bool{"red": true, "orange": true, "yellow": true, "green": true, "blue": true, "purple": true, "gray": true}

const (
	maxTagsPerItem = 20
	maxTagLen      = 40
)

// cleanTag tidies a tag as typed: spaces collapsed, no control characters,
// no "#" in front, at most 40 characters. "" if nothing is left.
func cleanTag(t string) string {
	t = strings.Join(strings.FieldsFunc(t, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	t = strings.TrimLeft(t, "#")
	t = strings.Trim(t, ",")
	if rs := []rune(t); len(rs) > maxTagLen {
		t = strings.TrimSpace(string(rs[:maxTagLen]))
	}
	return t
}

// cleanTags tidies a list of tags, without repeats (ignoring case).
func cleanTags(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = cleanTag(t)
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	return out
}

type itemTags struct {
	Tags  []string `json:"tags"`
	Label string   `json:"label"`
}

// ---- reading ----

// tagsIn returns the user's tags and labels on the items directly inside
// folder dir, by name.
func (s *Server) tagsIn(ctx context.Context, u *auth.User, disk, dir string) map[string]*itemTags {
	out := map[string]*itemTags{}
	cond, args := "path NOT LIKE '%/%'", []any{u.ID, disk}
	if dir != "" {
		c, a := db.Inside("path", dir)
		cond = c + ` AND instr(substr(path, ?), '/') = 0`
		args = append(append(args, a...), utf8.RuneCountInString(dir)+2) // substr counts characters
	}
	get := func(name string) *itemTags {
		if out[name] == nil {
			out[name] = &itemTags{Tags: []string{}}
		}
		return out[name]
	}
	if rows, err := s.DB.QueryContext(ctx, `SELECT path, tag FROM file_tags WHERE user_id = ? AND disk = ? AND `+cond+` ORDER BY created_at, rowid`, args...); err == nil {
		for rows.Next() {
			var p, t string
			if rows.Scan(&p, &t) == nil {
				it := get(path.Base(p))
				it.Tags = append(it.Tags, t)
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.QueryContext(ctx, `SELECT path, color FROM file_labels WHERE user_id = ? AND disk = ? AND `+cond, args...); err == nil {
		for rows.Next() {
			var p, c string
			if rows.Scan(&p, &c) == nil {
				get(path.Base(p)).Label = c
			}
		}
		rows.Close()
	}
	return out
}

func (s *Server) tagsOf(ctx context.Context, u *auth.User, disk, rel string) *itemTags {
	it := &itemTags{Tags: []string{}}
	if rows, err := s.DB.QueryContext(ctx, `SELECT tag FROM file_tags WHERE user_id = ? AND disk = ? AND path = ? ORDER BY created_at, rowid`, u.ID, disk, rel); err == nil {
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil {
				it.Tags = append(it.Tags, t)
			}
		}
		rows.Close()
	}
	s.DB.QueryRowContext(ctx, `SELECT color FROM file_labels WHERE user_id = ? AND disk = ? AND path = ?`, u.ID, disk, rel).Scan(&it.Label)
	return it
}

// tagsFolder answers the tags and labels of a folder's items, by name.
func (s *Server) tagsFolder(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	root, abs, ok := s.resolveTo(w, r, q.Get("disk"), q.Get("path"), Read, true)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.tagsIn(r.Context(), userFrom(r), q.Get("disk"), relTo(root, abs)))
}

// tagsItem answers one item's tags and label.
func (s *Server) tagsItem(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	root, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.tagsOf(r.Context(), userFrom(r), q.Get("disk"), relTo(root, abs)))
}

// tagsList lists the person's tags, most used first, for suggestions and
// the search filter.
func (s *Server) tagsList(w http.ResponseWriter, r *http.Request) {
	out, err := s.tagsUsed(r.Context(), userFrom(r))
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type tagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

func (s *Server) tagsUsed(ctx context.Context, u *auth.User) ([]tagCount, error) {
	out := []tagCount{}
	rows, err := s.DB.QueryContext(ctx, `SELECT tag, COUNT(*) FROM file_tags WHERE user_id = ? GROUP BY tag ORDER BY COUNT(*) DESC, tag LIMIT 500`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t tagCount
		if err := rows.Scan(&t.Tag, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---- changing ----

// tagTarget checks that u may tag disk/rel (they can open it) and returns
// the path as stored.
func (s *Server) tagTarget(w http.ResponseWriter, r *http.Request, disk, rel string) (string, bool) {
	root, abs, ok := s.resolve(w, r, disk, rel, Read)
	if !ok {
		return "", false
	}
	if _, err := os.Lstat(abs); err != nil {
		fail(w, http.StatusNotFound, "not found")
		return "", false
	}
	return relTo(root, abs), true
}

func (s *Server) setTags(ctx context.Context, u *auth.User, disk, rel string, tags []string, label *string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if tags != nil {
		if _, err := tx.Exec(`DELETE FROM file_tags WHERE user_id = ? AND disk = ? AND path = ?`, u.ID, disk, rel); err != nil {
			return err
		}
		now := time.Now().Unix()
		for _, t := range tags {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO file_tags(user_id, disk, path, tag, created_at) VALUES (?,?,?,?,?)`, u.ID, disk, rel, t, now); err != nil {
				return err
			}
		}
	}
	if label != nil {
		if *label == "" {
			_, err = tx.Exec(`DELETE FROM file_labels WHERE user_id = ? AND disk = ? AND path = ?`, u.ID, disk, rel)
		} else {
			_, err = tx.Exec(`INSERT INTO file_labels(user_id, disk, path, color) VALUES (?,?,?,?)
				ON CONFLICT(user_id, disk, path) DO UPDATE SET color = excluded.color`, u.ID, disk, rel, *label)
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func validLabel(w http.ResponseWriter, label *string) bool {
	if label != nil && *label != "" && !labelColors[*label] {
		fail(w, http.StatusBadRequest, "unknown colour")
		return false
	}
	return true
}

// tagsSet replaces one item's tags and/or sets its label ("" removes it).
func (s *Server) tagsSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk  string   `json:"disk"`
		Path  string   `json:"path"`
		Tags  []string `json:"tags"`  // nil: unchanged
		Label *string  `json:"label"` // nil: unchanged
	}
	if !readJSON(w, r, &req) || !validLabel(w, req.Label) {
		return
	}
	var tags []string
	if req.Tags != nil {
		tags = cleanTags(req.Tags)
		if len(tags) > maxTagsPerItem {
			fail(w, http.StatusBadRequest, "at most 20 tags on one item")
			return
		}
	}
	rel, ok := s.tagTarget(w, r, req.Disk, req.Path)
	if !ok {
		return
	}
	if err := s.setTags(r.Context(), userFrom(r), req.Disk, rel, tags, req.Label); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.tagsOf(r.Context(), userFrom(r), req.Disk, rel))
}

// tagsBatch adds and removes tags, and sets a label, on several items of a folder.
func (s *Server) tagsBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk   string   `json:"disk"`
		Dir    string   `json:"dir"`
		Names  []string `json:"names"`
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
		Label  *string  `json:"label"`
	}
	if !readJSON(w, r, &req) || !validLabel(w, req.Label) || !validNames(w, req.Names) {
		return
	}
	if len(req.Names) == 0 || len(req.Names) > 5000 {
		fail(w, http.StatusBadRequest, "choose between 1 and 5000 items")
		return
	}
	add, remove := cleanTags(req.Add), cleanTags(req.Remove)
	u := userFrom(r)
	var list []string
	for _, n := range uniq(req.Names) {
		rel, ok := s.tagTarget(w, r, req.Disk, path.Join(cleanRel(req.Dir), n))
		if !ok {
			return
		}
		list = append(list, rel)
	}
	for _, rel := range list {
		if err := s.retag(r.Context(), u, req.Disk, rel, add, remove, req.Label); err != nil {
			failErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"changed": len(list)})
}

// retag adds and removes some of one item's tags, which cleanTags tidied.
func (s *Server) retag(ctx context.Context, u *auth.User, disk, rel string, add, remove []string, label *string) error {
	drop := map[string]bool{}
	for _, t := range remove {
		drop[strings.ToLower(t)] = true
	}
	var next []string
	for _, t := range append(s.tagsOf(ctx, u, disk, rel).Tags, add...) {
		if !drop[strings.ToLower(t)] {
			next = append(next, t)
		}
	}
	next = cleanTags(next)
	return s.setTags(ctx, u, disk, rel, next[:min(len(next), maxTagsPerItem)], label)
}

// addHitTags fills in the user's tags and labels on search results.
func (s *Server) addHitTags(ctx context.Context, u *auth.User, hits []hitRef) {
	if len(hits) == 0 {
		return
	}
	var n int
	s.DB.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM file_tags WHERE user_id = ?) + (SELECT COUNT(*) FROM file_labels WHERE user_id = ?)`, u.ID, u.ID).Scan(&n)
	if n == 0 {
		return
	}
	want := map[string][]int{}
	for i, h := range hits {
		want[h.disk+"\x00"+h.path] = append(want[h.disk+"\x00"+h.path], i)
	}
	if rows, err := s.DB.QueryContext(ctx, `SELECT disk, path, tag FROM file_tags WHERE user_id = ? ORDER BY created_at, rowid`, u.ID); err == nil {
		for rows.Next() {
			var d, p, t string
			if rows.Scan(&d, &p, &t) == nil {
				for _, i := range want[d+"\x00"+p] {
					*hits[i].tags = append(*hits[i].tags, t)
				}
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.QueryContext(ctx, `SELECT disk, path, color FROM file_labels WHERE user_id = ?`, u.ID); err == nil {
		for rows.Next() {
			var d, p, c string
			if rows.Scan(&d, &p, &c) == nil {
				for _, i := range want[d+"\x00"+p] {
					*hits[i].label = c
				}
			}
		}
		rows.Close()
	}
}

type hitRef struct {
	disk, path string
	tags       *[]string
	label      *string
}

// quotedTag is a tag with spaces in a search: tag:"summer trip" or
// #"summer trip", with straight or curly quotes (phone keyboards type curly
// ones), double or single. A quote not yet closed runs to the end, so results
// follow while the tag is still being typed.
var quotedTag = regexp.MustCompile(`(?i)(?:^|\s)(?:tag:|#)(?:"([^"]*)(?:"|$)|“([^”]*)(?:”|$)|'([^']*)(?:'|$)|‘([^’]*)(?:’|$))`)

// searchTagTerms takes "tag:x", tag:"x y" and "label:red" out of what was typed.
func searchTagTerms(text string) (rest string, tags []string, label string) {
	text = quotedTag.ReplaceAllStringFunc(text, func(m string) string {
		g := quotedTag.FindStringSubmatch(m)
		if t := cleanTag(g[1] + g[2] + g[3] + g[4]); t != "" {
			tags = append(tags, t)
		}
		return " "
	})
	var words []string
	for _, w := range strings.Fields(text) {
		lw := strings.ToLower(w)
		switch {
		case strings.HasPrefix(lw, "tag:") && len(w) > 4:
			if t := cleanTag(w[4:]); t != "" {
				tags = append(tags, t)
			}
		case strings.HasPrefix(lw, "#") && len(w) > 1:
			if t := cleanTag(w); t != "" {
				tags = append(tags, t)
			}
		case strings.HasPrefix(lw, "label:") && labelColors[lw[6:]]:
			label = lw[6:]
		default:
			words = append(words, w)
		}
	}
	return strings.Join(words, " "), tags, label
}
