package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/notify"
)

// Reminders: messages sent later through the alert channels, such as "Shape
// the loaves" at 6:40 from a bread's schedule. The channels are the owner's
// (set on the Admin page), so only admins can set reminders.

const (
	maxRemindersPerGroup = 50
	maxRemindersPerUser  = 500
	maxReminderAhead     = 14 * 24 * time.Hour
	// A reminder more late than this (the server was off) is dropped, not sent.
	reminderStale = time.Hour
)

type reminder struct {
	ID    int64  `json:"id"`
	Group string `json:"group"`
	At    int64  `json:"at"` // unix seconds
	Title string `json:"title"`
	Body  string `json:"body"`
}

// remindersAllowed: whether this person may set reminders, and where they go.
func (s *Server) remindersAllowed(ctx context.Context, r *http.Request) (bool, []string) {
	ch := s.Notify.Load(ctx).Channels()
	if ch == nil {
		ch = []string{}
	}
	return userFrom(r).IsAdmin() && len(ch) > 0, ch
}

func (s *Server) remindersList(w http.ResponseWriter, r *http.Request) {
	allowed, ch := s.remindersAllowed(r.Context(), r)
	out := []reminder{}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT id, grp, at, title, body FROM reminders WHERE user_id = ? ORDER BY at, id`, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var x reminder
		if err := rows.Scan(&x.ID, &x.Group, &x.At, &x.Title, &x.Body); err != nil {
			failErr(w, err)
			return
		}
		out = append(out, x)
	}
	if !userFrom(r).IsAdmin() {
		ch = []string{} // where the owner's alerts go is theirs to know
	}
	writeJSON(w, http.StatusOK, map[string]any{"allowed": allowed, "channels": ch, "reminders": out})
}

// remindersSet replaces the reminders of one group with these.
func (s *Server) remindersSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Group string     `json:"group"`
		Items []reminder `json:"items"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if ok, _ := s.remindersAllowed(r.Context(), r); !ok {
		fail(w, http.StatusForbidden, "reminders go through the alerts set on the Admin page; ask the owner to set them up")
		return
	}
	req.Group = strings.TrimSpace(req.Group)
	if req.Group == "" || len(req.Group) > 500 || !utf8.ValidString(req.Group) {
		fail(w, http.StatusBadRequest, "invalid group")
		return
	}
	if len(req.Items) > maxRemindersPerGroup {
		fail(w, http.StatusBadRequest, "too many reminders")
		return
	}
	now := time.Now()
	for i := range req.Items {
		it := &req.Items[i]
		it.Title = strings.TrimSpace(it.Title)
		at := time.Unix(it.At, 0)
		switch {
		case it.Title == "" || len(it.Title) > 200 || len(it.Body) > 2000 || !utf8.ValidString(it.Title) || !utf8.ValidString(it.Body):
			fail(w, http.StatusBadRequest, "invalid reminder")
			return
		case at.Before(now.Add(-time.Minute)) || at.After(now.Add(maxReminderAhead)):
			fail(w, http.StatusBadRequest, "a reminder must be in the next two weeks")
			return
		}
	}
	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		failErr(w, err)
		return
	}
	defer tx.Rollback()
	uid := userFrom(r).ID
	if _, err := tx.Exec(`DELETE FROM reminders WHERE user_id = ? AND grp = ?`, uid, req.Group); err != nil {
		failErr(w, err)
		return
	}
	var others int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM reminders WHERE user_id = ?`, uid).Scan(&others); err != nil {
		failErr(w, err)
		return
	}
	if others+len(req.Items) > maxRemindersPerUser {
		fail(w, http.StatusBadRequest, "too many reminders set; cancel some first")
		return
	}
	for _, it := range req.Items {
		if _, err := tx.Exec(`INSERT INTO reminders (user_id, grp, at, title, body, created_at) VALUES (?, ?, ?, ?, ?, ?)`, uid, req.Group, it.At, it.Title, it.Body, now.Unix()); err != nil {
			failErr(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": len(req.Items)})
}

func (s *Server) remindersDelete(w http.ResponseWriter, r *http.Request) {
	if _, err := s.DB.ExecContext(r.Context(), `DELETE FROM reminders WHERE user_id = ? AND grp = ?`, userFrom(r).ID, r.URL.Query().Get("group")); err != nil {
		failErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runReminders(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		s.sendDueReminders(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// sendDueReminders sends (and removes) the reminders whose time has come.
// Those of people who are no longer admins, or long overdue, are dropped.
func (s *Server) sendDueReminders(ctx context.Context, now time.Time) int {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.at, r.title, r.body, u.role FROM reminders r JOIN users u ON u.id = r.user_id WHERE r.at <= ? ORDER BY r.at, r.id LIMIT 100`, now.Unix())
	if err != nil {
		return 0
	}
	type due struct {
		reminder
		role string
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.ID, &d.At, &d.Title, &d.Body, &d.role) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	sent := 0
	for _, d := range list {
		// Removed first: a reminder is sent at most once, even if sending fails.
		if res, err := s.DB.ExecContext(ctx, `DELETE FROM reminders WHERE id = ?`, d.ID); err != nil {
			continue
		} else if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if d.role != "admin" || now.Sub(time.Unix(d.At, 0)) > reminderStale {
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := s.Notify.Send(sctx, notify.Message{Title: d.Title, Body: d.Body}); err != nil {
			slog.Warn("reminder not sent", "err", err)
		} else {
			sent++
		}
		cancel()
	}
	return sent
}
