package api

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// How share links and upload requests are used, and an email to their owner
// when they are: "Your link was opened", "3 files were uploaded". Emails go
// only when email is set up and the owner has an address, at most once an
// hour per link, and a burst of uses (a folder of files uploaded, a link
// opened by several people at once) makes one email.

var (
	// linkMailWait is how long after a use the email goes, so that a burst
	// of uses becomes one email.
	linkMailWait = 2 * time.Minute
	// linkMailEvery is the least time between two emails about one link.
	linkMailEvery = time.Hour
	// sendLinkMail sends one email (swapped in tests).
	sendLinkMail = func(ctx context.Context, s *Server, to, subject, body string) error {
		return s.Notify.MailTo(ctx, to, subject, body)
	}
	linkMails sync.Map // linkMailKey → *time.Timer: an email waiting to go
)

type linkMailKey struct {
	s    *Server
	kind string // "share" or "upload"
	id   int64
}

// linkMailAt is when an email about a use at now goes, given when the last
// one went (zero: never).
func linkMailAt(now, last time.Time) time.Time {
	at := now.Add(linkMailWait)
	if !last.IsZero() {
		if next := last.Add(linkMailEvery); next.After(at) {
			at = next
		}
	}
	return at
}

func unixTime(v sql.NullInt64) *time.Time {
	if !v.Valid || v.Int64 == 0 {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

// canLinkMail says whether emails about links can reach this person, and
// if not why.
func (s *Server) canLinkMail(ctx context.Context, uid int64) (bool, string) {
	if !s.Notify.Load(ctx).CanMail() {
		return false, "email isn't set up on this server: ask an admin"
	}
	var email string
	s.DB.QueryRowContext(ctx, `SELECT email FROM users WHERE id = ?`, uid).Scan(&email)
	if email == "" {
		return false, "add your email address in Account first"
	}
	return true, ""
}

// checkLinkEmail answers 400 unless the user can be emailed about a link.
func (s *Server) checkLinkEmail(w http.ResponseWriter, r *http.Request) bool {
	if ok, why := s.canLinkMail(r.Context(), userFrom(r).ID); !ok {
		fail(w, http.StatusBadRequest, "can't email you: "+why)
		return false
	}
	return true
}

// linkEmailInfo tells the web app whether to offer "Email me…".
func (s *Server) linkEmailInfo(w http.ResponseWriter, r *http.Request) {
	ok, why := s.canLinkMail(r.Context(), userFrom(r).ID)
	writeJSON(w, http.StatusOK, map[string]any{"canEmail": ok, "reason": why})
}

// countView counts someone opening a share link: once per browser every 12
// hours, not each time the page is loaded again.
func (s *Server) countView(w http.ResponseWriter, r *http.Request, sh *share) {
	name := "browsy_seen_" + strconv.FormatInt(sh.ID, 10)
	if _, err := r.Cookie(name); err == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "1", Path: "/api/s/" + sh.Token, MaxAge: 12 * 3600, HttpOnly: true,
		Secure: s.secureCookie(r), SameSite: http.SameSiteLaxMode,
	})
	s.DB.Exec(`UPDATE shares SET views = views + 1, last_view_at = ?, unnotified = unnotified + notify WHERE id = ?`, time.Now().Unix(), sh.ID)
	if sh.Notify {
		s.linkUsed("share", sh.ID)
	}
}

// linkUsed sets an email about the link going, unless one is waiting.
func (s *Server) linkUsed(kind string, id int64) {
	table := map[string]string{"share": "shares", "upload": "upload_requests"}[kind]
	var notified sql.NullInt64
	if s.DB.QueryRow(`SELECT notified_at FROM `+table+` WHERE id = ?`, id).Scan(&notified) != nil {
		return
	}
	var last time.Time
	if notified.Valid {
		last = time.Unix(notified.Int64, 0)
	}
	key := linkMailKey{s, kind, id}
	t := time.AfterFunc(time.Until(linkMailAt(time.Now(), last)), func() {
		linkMails.Delete(key)
		s.sendLinkMail(kind, id)
	})
	if _, waiting := linkMails.LoadOrStore(key, t); waiting {
		t.Stop()
	}
}

// sendLinkMail emails the owner about the uses since the last email.
func (s *Server) sendLinkMail(kind string, id int64) {
	if s.bg.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.bg, 2*time.Minute)
	defer cancel()
	var uid, n int64
	var notify bool
	var subject, body, disk, p, label string
	var email string
	switch kind {
	case "share":
		var views, downloads int64
		var mod string
		if s.DB.QueryRowContext(ctx, `SELECT s.user_id, s.disk, s.path, s.module, s.label, s.notify, s.unnotified, s.views, s.downloads, u.email
			FROM shares s JOIN users u ON u.id = s.user_id WHERE s.id = ?`, id).
			Scan(&uid, &disk, &p, &mod, &label, &notify, &n, &views, &downloads, &email) != nil {
			return
		}
		name := itemName(disk, p, label)
		where := joinDisk(disk, p)
		if mod, ok := module.Get(mod); ok {
			where = mod.Name
		}
		subject = fmt.Sprintf("Your link to “%s” was opened", name)
		body = fmt.Sprintf("Someone opened your share link to “%s” (%s).\n\n%s since the last email. In all it was opened %s and downloaded %s.\n",
			name, where, timesWord(n, "It was opened"), timesN(views), timesN(downloads))
	case "upload":
		var files, bytes int64
		if s.DB.QueryRowContext(ctx, `SELECT r.user_id, r.disk, r.path, r.label, r.notify, r.unnotified, r.files, r.bytes, u.email
			FROM upload_requests r JOIN users u ON u.id = r.user_id WHERE r.id = ?`, id).
			Scan(&uid, &disk, &p, &label, &notify, &n, &files, &bytes, &email) != nil {
			return
		}
		name := itemName(disk, p, label)
		subject = fmt.Sprintf("%s uploaded to “%s”", filesWord(n, true), name)
		body = fmt.Sprintf("%s uploaded through your upload link to “%s” (%s).\n\nIn all, %s (%s) came through this link.\n",
			filesWord(n, true), name, joinDisk(disk, p), filesWord(files, false), humanBytes(bytes))
	default:
		return
	}
	if !notify || n == 0 || email == "" || !s.Notify.Load(ctx).CanMail() {
		return
	}
	if s.Cfg.BaseURL != "" {
		body += "\nYour links: " + s.Cfg.BaseURL + "/shares\n"
	}
	body += "\nYou get this email because you asked to hear when this link is used. Turn it off under Shares.\n"
	table := map[string]string{"share": "shares", "upload": "upload_requests"}[kind]
	// Marked first: an email that fails is not sent again and again.
	s.DB.Exec(`UPDATE `+table+` SET notified_at = ?, unnotified = 0 WHERE id = ?`, time.Now().Unix(), id)
	if err := sendLinkMail(ctx, s, email, subject, body); err != nil {
		slog.Warn("link email", "kind", kind, "id", id, "err", err)
	}
}

func itemName(disk, p, label string) string {
	switch {
	case label != "":
		return label
	case p == "":
		return disk
	}
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}

func joinDisk(disk, p string) string {
	if p == "" {
		return disk
	}
	return disk + "/" + p
}

func timesN(n int64) string {
	switch n {
	case 1:
		return "once"
	case 2:
		return "twice"
	}
	return fmt.Sprintf("%d times", n)
}

func timesWord(n int64, what string) string { return what + " " + timesN(n) }

func filesWord(n int64, verb bool) string {
	s := fmt.Sprintf("%d files", n)
	if n == 1 {
		s = "1 file"
	}
	if verb {
		if n == 1 {
			return s + " was"
		}
		return s + " were"
	}
	return s
}
