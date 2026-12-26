package books

import (
	"database/sql"
	"errors"
	"net/http"
)

type bookmark struct {
	ID      int64   `json:"id"`
	At      int64   `json:"at"`
	Frac    float64 `json:"frac"`
	Label   string  `json:"label"`
	Note    string  `json:"note,omitempty"`
	Created int64   `json:"created"` // unix seconds
}

const maxBookmarks = 1000 // of a person in a file

// fileAt finds a book's file that the person can read. If there is none, it
// has answered.
func (l *library) fileAt(w http.ResponseWriter, r *http.Request, disk, path string) (int64, bool) {
	cond, args, err := l.Readable(r)
	var file int64
	if err == nil {
		err = l.DB().QueryRowContext(r.Context(), `SELECT f.id FROM books_files f WHERE f.disk = ? AND f.path = ? AND f.missing_since IS NULL AND `+cond,
			append([]any{disk, path}, args...)...).Scan(&file)
	}
	if errors.Is(err, sql.ErrNoRows) {
		l.Fail(w, http.StatusNotFound, "no such book")
		return 0, false
	}
	if err != nil {
		l.Error(w, err)
		return 0, false
	}
	return file, true
}

func (l *library) bookmarks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if file, ok := l.fileAt(w, r, q.Get("disk"), q.Get("path")); ok {
		l.showBookmarks(w, r, file)
	}
}

func (l *library) showBookmarks(w http.ResponseWriter, r *http.Request, file int64) {
	rows, err := l.DB().QueryContext(r.Context(), `SELECT id, at, frac, label, note, created_at FROM books_bookmarks
		WHERE file_id = ? AND user_id = ? ORDER BY at, frac, id`, file, l.User(r).ID)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer rows.Close()
	out := []bookmark{}
	for rows.Next() {
		var b bookmark
		if err := rows.Scan(&b.ID, &b.At, &b.Frac, &b.Label, &b.Note, &b.Created); err != nil {
			l.Error(w, err)
			return
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, out)
}

func (l *library) bookmarkAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk, Path  string
		At          int64
		Frac        float64
		Label, Note string
	}
	if !l.Read(w, r, &req) {
		return
	}
	if req.At < 0 || req.At > 1e8 || !(req.Frac >= 0 && req.Frac <= 1) {
		l.Fail(w, http.StatusBadRequest, "no such place")
		return
	}
	file, ok := l.fileAt(w, r, req.Disk, req.Path)
	if !ok {
		return
	}
	res, err := l.DB().ExecContext(r.Context(), `INSERT INTO books_bookmarks(user_id, file_id, at, frac, label, note)
		SELECT ?1, ?2, ?3, ?4, ?5, ?6 WHERE (SELECT count(*) FROM books_bookmarks WHERE user_id = ?1 AND file_id = ?2) < ?7`,
		l.User(r).ID, file, req.At, req.Frac, clip(line(req.Label), 300), clip(req.Note, 2000), maxBookmarks)
	if err != nil {
		l.Error(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		l.Fail(w, http.StatusConflict, "this book has too many bookmarks: remove some first")
		return
	}
	l.showBookmarks(w, r, file)
}

// bookmarkChange writes a note on one of the person's bookmarks, or with
// DELETE removes it.
func (l *library) bookmarkChange(w http.ResponseWriter, r *http.Request) {
	id, me := idParam(r, "id"), l.User(r).ID
	var res sql.Result
	var err error
	if r.Method == http.MethodDelete {
		res, err = l.DB().ExecContext(r.Context(), `DELETE FROM books_bookmarks WHERE id = ? AND user_id = ?`, id, me)
	} else {
		var req struct{ Note string }
		if !l.Read(w, r, &req) {
			return
		}
		res, err = l.DB().ExecContext(r.Context(), `UPDATE books_bookmarks SET note = ? WHERE id = ? AND user_id = ?`, clip(req.Note, 2000), id, me)
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		l.Fail(w, http.StatusNotFound, "no such bookmark")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
