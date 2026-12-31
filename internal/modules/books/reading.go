package books

import (
	"context"
	"database/sql"
	"net/http"
	"time"
)

// Where a person is in the books they read and listen to.

type spot struct {
	At       int64   `json:"at"`
	Frac     float64 `json:"frac,omitempty"`
	Progress float64 `json:"progress"`
	Finished bool    `json:"finished,omitempty"`
	Updated  int64   `json:"updated"` // unix milliseconds
}

// readingNow is the condition for books (alias b) the person has started
// and not finished; its argument is the person.
const readingNow = `EXISTS (SELECT 1 FROM books_places p JOIN books_files f ON f.id = p.file_id
	WHERE f.book_id = b.id AND f.missing_since IS NULL AND p.user_id = ? AND p.progress > 0 AND p.finished = 0)`

const lastRead = `(SELECT max(p.updated_at) FROM books_places p JOIN books_files f ON f.id = p.file_id WHERE f.book_id = b.id AND p.user_id = ? AND p.finished = 0) DESC, b.id`

// home is what the person would go on with, and what is new.
func (l *library) home(w http.ResponseWriter, r *http.Request) {
	reading, _, err := l.search(r, filter{author: -1, shelf: -1, reading: true, limit: 12})
	if err != nil {
		l.Error(w, err)
		return
	}
	added, _, err := l.search(r, filter{author: -1, shelf: -1, sort: "added", limit: 12})
	if err != nil {
		l.Error(w, err)
		return
	}
	next, err := l.nextUp(r, 12)
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, map[string]any{"reading": reading, "next": next, "added": added})
}

// placePut keeps where the person is in a file.
func (l *library) placePut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk, Path     string
		At             int64
		Frac, Progress float64
		Finished       bool
	}
	if !l.Read(w, r, &req) {
		return
	}
	if req.At < 0 || req.At > 1e8 || req.Frac < 0 || req.Frac > 1 || req.Progress < 0 || req.Progress > 1 {
		l.Fail(w, http.StatusBadRequest, "no such place")
		return
	}
	file, ok := l.fileAt(w, r, req.Disk, req.Path)
	if !ok {
		return
	}
	me, now := l.User(r).ID, time.Now().UnixMilli()
	if _, err := l.DB().ExecContext(r.Context(), timeSpent, now, me, file, longestHeard.Milliseconds(), longestPage.Milliseconds()); err != nil {
		l.Error(w, err)
		return
	}
	// Only opening a finished book doesn't start it again.
	_, err := l.DB().ExecContext(r.Context(), `INSERT INTO books_places(user_id, file_id, at, frac, progress, finished, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(user_id, file_id) DO UPDATE SET at = excluded.at, frac = excluded.frac, progress = excluded.progress,
				finished = excluded.finished, updated_at = excluded.updated_at
			WHERE NOT (finished = 1 AND excluded.finished = 0 AND excluded.progress < 0.005)`,
		me, file, req.At, req.Frac, req.Progress, req.Finished, now)
	if err != nil {
		l.Error(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// finish marks a book as read, or with DELETE forgets it was ever opened.
func (l *library) finish(w http.ResponseWriter, r *http.Request) {
	b, ok := l.find(w, r)
	if !ok {
		return
	}
	if err := setRead(r.Context(), l.DB(), l.User(r).ID, b.ID, r.Method != http.MethodDelete, time.Now()); err != nil {
		l.Error(w, err)
		return
	}
	l.book(w, r)
}

// setRead: they finished a book then, or not this last time. The diary
// (books_finished) follows by itself.
func setRead(ctx context.Context, db interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}, user, book int64, on bool, at time.Time) error {
	if on {
		_, err := db.ExecContext(ctx, `INSERT INTO books_places(user_id, file_id, at, progress, finished, updated_at)
			SELECT ?, id, 0, 1, 1, ? FROM books_files WHERE book_id = ? AND missing_since IS NULL
			ON CONFLICT(user_id, file_id) DO UPDATE SET at = 0, frac = 0, progress = 1, finished = 1, updated_at = excluded.updated_at`, user, at.UnixMilli(), book)
		return err
	}
	_, err := db.ExecContext(ctx, `DELETE FROM books_places WHERE user_id = ? AND file_id IN (SELECT id FROM books_files WHERE book_id = ?)`, user, book)
	if err == nil {
		_, err = db.ExecContext(ctx, `DELETE FROM books_finished WHERE id = (SELECT id FROM books_finished WHERE user_id = ? AND book_id = ? ORDER BY at DESC LIMIT 1)`, user, book)
	}
	return err
}
