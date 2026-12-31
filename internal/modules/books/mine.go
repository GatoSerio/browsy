package books

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
)

// What a person means to read, has read and thought of it, and what comes
// next in their series.

// readBefore is the condition for books (alias b) the person has finished,
// in one of its files; its argument is the person.
const readBefore = `EXISTS (SELECT 1 FROM books_places p JOIN books_files f ON f.id = p.file_id
	WHERE f.book_id = b.id AND f.missing_since IS NULL AND p.user_id = ? AND p.finished = 1)`

const wanted = `EXISTS (SELECT 1 FROM books_mine m WHERE m.book_id = b.id AND m.user_id = ? AND m.want = 1)`

const starsOf = `COALESCE((SELECT m.stars FROM books_mine m WHERE m.book_id = b.id AND m.user_id = ?), 0)`

// narrowed has the conditions a list can be narrowed to. Every ? is the
// person. A book being read again is "reading", not "read".
var narrowed = map[string]string{
	"reading": readingNow,
	"read":    readBefore + ` AND NOT ` + readingNow,
	"want":    wanted + ` AND NOT ` + readingNow + ` AND NOT ` + readBefore,
	"unread":  `NOT ` + readingNow + ` AND NOT ` + readBefore,
}

// repeated is the person once for each ? in a condition.
func repeated(cond string, user int64) []any {
	return slices.Repeat([]any{user}, strings.Count(cond, "?"))
}

// mine changes the person's stars for a book and whether they want to read it.
func (l *library) mine(w http.ResponseWriter, r *http.Request) {
	b, ok := l.find(w, r)
	if !ok {
		return
	}
	var req struct {
		Stars *int
		Want  *bool
	}
	if !l.Read(w, r, &req) {
		return
	}
	if req.Stars != nil && (*req.Stars < 0 || *req.Stars > 5) {
		l.Fail(w, http.StatusBadRequest, "give 1 to 5 stars, or 0 for none")
		return
	}
	if err := setMine(r.Context(), l.DB(), l.User(r).ID, b.ID, req.Stars, req.Want); err != nil {
		l.Error(w, err)
		return
	}
	l.book(w, r)
}

// setMine keeps them; nil leaves one as it is.
func setMine(ctx context.Context, db interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}, user, book int64, stars *int, want *bool) error {
	_, err := db.ExecContext(ctx, `INSERT INTO books_mine(user_id, book_id, stars, want) VALUES (?1, ?2, COALESCE(?3, 0), COALESCE(?4, 0))
		ON CONFLICT(user_id, book_id) DO UPDATE SET stars = COALESCE(?3, stars), want = COALESCE(?4, want)`, user, book, stars, want)
	return err
}

type seriesInfo struct {
	Name    string `json:"name"`
	Books   int    `json:"books"`
	Read    int    `json:"read"`
	Missing []int  `json:"missing,omitempty"` // whole numbers up to the last one here that aren't
	Next    int64  `json:"next,omitempty"`    // the book to read next, if any is left

	reading bool
	last    int64 // when one was last finished
}

// Above this, the numbers are more likely years or issues than gaps.
const maxMissing = 30

// seriesInfos is every series the person can see, with where they are in it.
func (l *library) seriesInfos(r *http.Request) ([]*seriesInfo, error) {
	cond, args, err := l.visible(r)
	if err != nil {
		return nil, err
	}
	me := l.User(r).ID
	rows, err := l.DB().QueryContext(r.Context(), `SELECT b.id, b.series, b.series_sort, b.series_index, `+readingNow+`, `+readBefore+`,
		COALESCE((SELECT max(p.updated_at) FROM books_places p JOIN books_files f ON f.id = p.file_id WHERE f.book_id = b.id AND p.user_id = ? AND p.finished = 1), 0)
		FROM books_books b WHERE b.series != '' AND `+cond+` ORDER BY b.series_sort, b.series_index, b.sort_title, b.id`, slices.Concat([]any{me, me, me}, args)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*seriesInfo{}
	var s *seriesInfo
	var key string
	var held []float64
	var after bool // past the last one read, nothing chosen yet
	end := func() {
		if s != nil {
			s.Missing = gaps(held)
		}
	}
	for rows.Next() {
		var id, last int64
		var name, sort string
		var index float64
		var reading, read bool
		if err := rows.Scan(&id, &name, &sort, &index, &reading, &read, &last); err != nil {
			return nil, err
		}
		if s == nil || sort != key {
			end()
			s, key, held, after = &seriesInfo{Name: name}, sort, nil, true
			out = append(out, s)
		}
		s.Books++
		s.Name = min(s.Name, name) // as the other lists call it
		held = append(held, index)
		s.reading = s.reading || reading
		s.last = max(s.last, last)
		switch {
		case read && !reading:
			s.Read++
			// What was skipped before it stays skipped.
			s.Next, after = 0, true
		case after:
			s.Next, after = id, false
		}
	}
	end()
	return out, rows.Err()
}

// gaps are the whole numbers from 1 to the highest held that aren't held.
func gaps(held []float64) []int {
	var top float64
	for _, x := range held {
		top = max(top, x)
	}
	if top > 1000 {
		return nil
	}
	var out []int
	for n := 1; n < int(top); n++ {
		if !slices.Contains(held, float64(n)) {
			if out = append(out, n); len(out) > maxMissing {
				return nil
			}
		}
	}
	return out
}

func (l *library) series(w http.ResponseWriter, r *http.Request) {
	out, err := l.seriesInfos(r)
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, out)
}

// nextUp is the next book of each series the person has read from and isn't
// in the middle of, the last read first.
func (l *library) nextUp(r *http.Request, limit int) ([]*bookInfo, error) {
	all, err := l.seriesInfos(r)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(s *seriesInfo) bool { return s.Read == 0 || s.Next == 0 || s.reading })
	slices.SortStableFunc(all, func(a, b *seriesInfo) int { return int(min(max(b.last-a.last, -1), 1)) })
	out := []*bookInfo{}
	for _, s := range all[:min(len(all), limit)] {
		b, err := l.load(r, s.Next)
		if err != nil {
			return nil, err
		}
		out = append(out, &b.bookInfo)
	}
	return out, nil
}
