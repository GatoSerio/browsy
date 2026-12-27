package books

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// A year of reading: the books finished, the time spent, and the goal.

// Between two places kept this far apart the person was reading: a long page
// takes minutes, while an audiobook says where it is all the time.
const (
	longestPage  = 5 * time.Minute
	longestHeard = 30 * time.Second
)

// timeSpent adds the time since the place in a file was last kept. It takes
// the time now, the person and the file.
const timeSpent = `INSERT INTO books_hours(user_id, hour, read, heard)
	SELECT p.user_id, ?1 / 3600000, iif(f.format IN ('m4b', 'mp3'), 0, (?1 - p.updated_at + 500) / 1000), iif(f.format IN ('m4b', 'mp3'), (?1 - p.updated_at + 500) / 1000, 0)
	FROM books_places p JOIN books_files f ON f.id = p.file_id
	WHERE p.user_id = ?2 AND p.file_id = ?3 AND ?1 - p.updated_at BETWEEN 1 AND iif(f.format IN ('m4b', 'mp3'), ?4, ?5)
	ON CONFLICT(user_id, hour) DO UPDATE SET read = read + excluded.read, heard = heard + excluded.heard`

type yearBook struct {
	ID      int64     `json:"id"`
	Title   string    `json:"title"`
	Authors string    `json:"authors"`
	Day     string    `json:"day"`
	Book    *bookInfo `json:"book,omitempty"` // if it is here
}

type yearRead struct {
	Year   int         `json:"year"`
	Years  []int       `json:"years"` // that have something, and this one
	Goal   int         `json:"goal"`
	Books  []*yearBook `json:"books"`
	Done   [12]int     `json:"done"`  // books by month
	Read   [12]int     `json:"read"`  // seconds
	Heard  [12]int     `json:"heard"` // seconds
	Days   int         `json:"days"`
	Streak int         `json:"streak"` // days in a row, up to today or yesterday
	Most   int         `json:"most"`   // in a row, in the year
	Today  int         `json:"today"`  // seconds
	Since  string      `json:"since"`  // the day time began to be counted
}

func zoneOf(r *http.Request) *time.Location {
	if z, err := time.LoadLocation(r.URL.Query().Get("zone")); err == nil {
		return z
	}
	return time.UTC
}

func (l *library) year(w http.ResponseWriter, r *http.Request) {
	me, zone := l.User(r).ID, zoneOf(r)
	now := time.Now().In(zone)
	out := yearRead{Year: int(num(r, "year")), Years: []int{now.Year()}, Books: []*yearBook{}}
	if out.Year == 0 {
		out.Year = now.Year()
	}
	has := func(y int) {
		if !slices.Contains(out.Years, y) {
			out.Years = append(out.Years, y)
		}
	}
	fail := func(err error) bool {
		if err != nil {
			l.Error(w, err)
		}
		return err != nil
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT id, coalesce(book_id, 0), title, authors, at FROM books_finished WHERE user_id = ? ORDER BY at DESC, id DESC`, me)
	if fail(err) {
		return
	}
	defer rows.Close()
	ids, of := []int64{}, map[*yearBook]int64{}
	for rows.Next() {
		b := &yearBook{}
		var book, at int64
		if fail(rows.Scan(&b.ID, &book, &b.Title, &b.Authors, &at)) {
			return
		}
		t := time.Unix(at, 0).In(zone)
		has(t.Year())
		if t.Year() != out.Year {
			continue
		}
		b.Day = t.Format(time.DateOnly)
		out.Done[t.Month()-1]++
		out.Books = append(out.Books, b)
		if book > 0 {
			ids, of[b] = append(ids, book), book
		}
	}
	if fail(rows.Err()) {
		return
	}
	rows.Close()
	if len(ids) > 0 {
		here, _, err := l.search(r, filter{author: -1, shelf: -1, ids: ids, limit: int64(len(ids))})
		if fail(err) {
			return
		}
		for _, b := range out.Books {
			if i := slices.IndexFunc(here, func(x *bookInfo) bool { return x.ID == of[b] }); i >= 0 {
				b.Book = here[i]
			}
		}
	}

	hours, err := l.DB().QueryContext(r.Context(), `SELECT hour, read, heard FROM books_hours WHERE user_id = ? ORDER BY hour`, me)
	if fail(err) {
		return
	}
	defer hours.Close()
	row, last := 0, time.Time{} // days in a row, up to the last one
	mine := 0                   // of them, in the year
	for hours.Next() {
		var hour int64
		var read, heard int
		if fail(hours.Scan(&hour, &read, &heard)) {
			return
		}
		t := time.Unix(hour*3600, 0).In(zone)
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		if out.Since == "" {
			out.Since = day.Format(time.DateOnly)
		}
		has(t.Year())
		if !day.Equal(last) {
			if day.AddDate(0, 0, -1).Equal(last) {
				row, mine = row+1, mine+1
			} else {
				row, mine = 1, 1
			}
			if last.Year() != day.Year() {
				mine = 1
			}
			last = day
			if t.Year() == out.Year {
				out.Days++
				out.Most = max(out.Most, mine)
			}
		}
		if t.Year() == out.Year {
			out.Read[t.Month()-1] += read
			out.Heard[t.Month()-1] += heard
		}
		if day.Format(time.DateOnly) == now.Format(time.DateOnly) {
			out.Today += read + heard
		}
	}
	if fail(hours.Err()) {
		return
	}
	hours.Close()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if today.Equal(last) || today.AddDate(0, 0, -1).Equal(last) {
		out.Streak = row
	}
	if fail(l.DB().QueryRowContext(r.Context(), `SELECT coalesce((SELECT books FROM books_goals WHERE user_id = ? AND year = ?), 0)`, me, out.Year).Scan(&out.Goal)) {
		return
	}
	slices.SortFunc(out.Years, func(a, b int) int { return b - a })
	l.JSON(w, http.StatusOK, out)
}

// goalPut says how many books the person wants to read in a year; 0 for none.
func (l *library) goalPut(w http.ResponseWriter, r *http.Request) {
	var req struct{ Year, Books int }
	if !l.Read(w, r, &req) {
		return
	}
	if req.Year < 1970 || req.Year > 9999 || req.Books < 0 || req.Books > 10000 {
		l.Fail(w, http.StatusBadRequest, "say how many books, up to 10,000")
		return
	}
	q := `INSERT INTO books_goals(user_id, year, books) VALUES (?1, ?2, ?3) ON CONFLICT DO UPDATE SET books = excluded.books`
	if req.Books == 0 {
		q = `DELETE FROM books_goals WHERE user_id = ?1 AND year = ?2 AND ?3 = 0`
	}
	if _, err := l.DB().ExecContext(r.Context(), q, l.User(r).ID, req.Year, req.Books); err != nil {
		l.Error(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// finishedPut adds a book read elsewhere, says when one was finished, or
// takes it out of the list.
func (l *library) finishedPut(w http.ResponseWriter, r *http.Request) {
	me := l.User(r).ID
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	var at int64
	var req struct{ Title, Authors, Day string }
	if r.Method != http.MethodDelete {
		if !l.Read(w, r, &req) {
			return
		}
		day, err := time.ParseInLocation(time.DateOnly, req.Day, zoneOf(r))
		if err != nil || day.Year() < 1900 || day.After(time.Now().Add(24*time.Hour)) {
			l.Fail(w, http.StatusBadRequest, "choose the day it was finished")
			return
		}
		at = day.Add(12 * time.Hour).Unix()
	}
	var q string
	args := []any{me, id}
	switch r.Method {
	case http.MethodDelete:
		q = `DELETE FROM books_finished WHERE user_id = ? AND id = ?`
	case http.MethodPut:
		q, args = `UPDATE books_finished SET at = ? WHERE user_id = ? AND id = ?`, []any{at, me, id}
	default:
		title, authors := line(req.Title), line(req.Authors)
		if strings.TrimSpace(title) == "" {
			l.Fail(w, http.StatusBadRequest, "a book needs a title")
			return
		}
		q, args = `INSERT INTO books_finished(user_id, title, authors, at) VALUES (?, ?, ?, ?)`, []any{me, title, authors, at}
	}
	res, err := l.DB().ExecContext(r.Context(), q, args...)
	if err != nil {
		l.Error(w, err)
		return
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		l.Fail(w, http.StatusNotFound, "not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
