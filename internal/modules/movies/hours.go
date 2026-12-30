package movies

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// An admin can say when a person may watch. They still see what there is;
// playing is refused, and what is playing stops when the time is over.

// span is a part of some days, in minutes from midnight. One that ends
// before it begins goes on into the next day; one that ends when it begins
// is the whole day.
type span struct {
	Days []int `json:"days"` // 0 is Sunday
	From int   `json:"from"`
	To   int   `json:"to"`
}

type hours struct {
	Spans []span `json:"spans"`
	Zone  string `json:"zone"`
}

const maxSpans = 20

func (h hours) valid() bool {
	if len(h.Spans) == 0 || len(h.Spans) > maxSpans {
		return false
	}
	for _, s := range h.Spans {
		if len(s.Days) == 0 || len(s.Days) > 7 || s.From < 0 || s.From >= 24*60 || s.To < 0 || s.To > 24*60 {
			return false
		}
		if slices.ContainsFunc(s.Days, func(d int) bool { return d < 0 || d > 6 }) {
			return false
		}
	}
	_, err := time.LoadLocation(h.Zone)
	return err == nil && h.Zone != "" && h.Zone != "Local"
}

// open tells until when one may watch, from now. If not now, it is when that
// begins, or zero for never.
func (h hours) open(now time.Time) (until time.Time, ok bool) {
	zone, err := time.LoadLocation(h.Zone)
	if err != nil {
		return time.Time{}, false
	}
	now = now.In(zone)
	type part struct{ from, to time.Time }
	var parts []part
	at := func(day, minute int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()+day, 0, minute, 0, 0, zone)
	}
	for day := -1; day <= 8; day++ {
		week := int(at(day, 12*60).Weekday())
		for _, s := range h.Spans {
			if !slices.Contains(s.Days, week) {
				continue
			}
			to := at(day, s.To)
			if s.To <= s.From {
				to = at(day+1, s.To)
			}
			parts = append(parts, part{at(day, s.From), to})
		}
	}
	slices.SortFunc(parts, func(a, b part) int { return a.from.Compare(b.from) })
	var next time.Time
	for _, p := range parts {
		switch {
		case ok && !p.from.After(until): // goes on where the one before ends
			if p.to.After(until) {
				until = p.to
			}
		case !ok && !p.from.After(now) && p.to.After(now):
			until, ok = p.to, true
		case !ok && p.from.After(now) && next.IsZero():
			next = p.from
		}
	}
	if !ok {
		return next, false
	}
	return until, true
}

func (l *library) hoursOf(ctx context.Context, user int64) (h hours, any bool, err error) {
	var spans string
	err = l.DB().QueryRowContext(ctx, `SELECT spans, zone FROM movies_hours WHERE user_id = ?`, user).Scan(&spans, &h.Zone)
	if errors.Is(err, sql.ErrNoRows) {
		return h, false, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(spans), &h.Spans)
	}
	return h, true, err
}

// mayWatch tells whether the person asking may watch now, and until when
// (zero: no end) or else from when (zero: not at all).
func (l *library) mayWatch(r *http.Request) (time.Time, bool, error) {
	u := l.User(r)
	if u.Admin {
		return time.Time{}, true, nil
	}
	h, any, err := l.hoursOf(r.Context(), u.ID)
	if err != nil || !any {
		return time.Time{}, err == nil, err
	}
	until, ok := h.open(time.Now())
	return until, ok, nil
}

var errTimeOver = errors.New("the time to watch is over")

// timed is a file that can be read until the time is over.
type timed struct {
	io.ReadSeeker
	until time.Time
}

func (t timed) Read(b []byte) (int, error) {
	if !time.Now().Before(t.until) {
		return 0, errTimeOver
	}
	return t.ReadSeeker.Read(b)
}

// ---- for admins ----

func (l *library) hoursList(w http.ResponseWriter, r *http.Request) {
	rows, err := l.DB().QueryContext(r.Context(), `SELECT u.id, u.username, coalesce(h.spans, ''), coalesce(h.zone, '') FROM users u
		LEFT JOIN movies_hours h ON h.user_id = u.id WHERE u.role != 'admin' ORDER BY u.username`)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id int64
		var name, spans string
		var h hours
		if err := rows.Scan(&id, &name, &spans, &h.Zone); err != nil {
			l.Error(w, err)
			return
		}
		o := obj{"id": id, "name": name}
		if spans != "" {
			if err := json.Unmarshal([]byte(spans), &h.Spans); err != nil {
				l.Error(w, err)
				return
			}
			o["hours"] = h
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, out)
}

func (l *library) hoursSet(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	var h hours
	if !l.Read(w, r, &h) {
		return
	}
	if !h.valid() {
		l.Fail(w, http.StatusBadRequest, "those hours don't look right")
		return
	}
	spans, _ := json.Marshal(h.Spans)
	res, err := l.DB().ExecContext(r.Context(), `INSERT INTO movies_hours(user_id, spans, zone) SELECT id, ?, ? FROM users WHERE id = ?
		ON CONFLICT (user_id) DO UPDATE SET spans = excluded.spans, zone = excluded.zone`, string(spans), h.Zone, id)
	if err != nil {
		l.Error(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		l.Fail(w, http.StatusNotFound, "no such user")
		return
	}
	l.Audit(r, "movies_hours", "", "", obj{"id": id, "hours": h})
	l.hoursList(w, r)
}

func (l *library) hoursClear(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := l.DB().ExecContext(r.Context(), `DELETE FROM movies_hours WHERE user_id = ?`, id); err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "movies_hours", "", "", obj{"id": id, "hours": nil})
	l.hoursList(w, r)
}
