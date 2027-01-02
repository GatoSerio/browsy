package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Account links let someone choose a password without anyone telling it to
// them: an invite starts a new account that has none yet, a reset replaces
// a forgotten one, and "enroll" makes an account in use ready again, with a
// new second factor (activation.go has the first and the last). A link works
// once and for a while (two days, a week for a reset, an hour when asked for
// from the login page); a newer link for the same person replaces it. Only a
// hash of it is kept. Browsy shows it to the admin to pass on, and emails it
// when email is set up and the person has an address.
//
// The token is behind the # of the address, which browsers don't send: it
// stays out of the logs of proxies, and the page hands it over in the body of
// a request. A reset link never adds or changes a second factor: otherwise
// whoever reads someone's email could get past it.

const (
	activationLinkTTL = 48 * time.Hour
	resetLinkTTL      = 7 * 24 * time.Hour
	forgotLinkTTL     = time.Hour
)

func linkTTL(kind string) time.Duration {
	if activates(kind) {
		return activationLinkTTL
	}
	return resetLinkTTL
}

func hashLink(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

type accountLink struct {
	Kind      string    `json:"kind"` // invite | reset | enroll
	ExpiresAt time.Time `json:"expiresAt"`
	EmailedTo string    `json:"emailedTo,omitempty"`
	URL       string    `json:"url,omitempty"`   // only right after it is made
	QR        string    `json:"qrPng,omitempty"` // the URL as a QR code (data: URL), to open on a phone
}

// qrPNG is text as a QR code, a PNG data: URL ("" if it can't be made).
func qrPNG(text string) string {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return ""
	}
	code, err = barcode.Scale(code, 256, 256)
	if err != nil {
		return ""
	}
	var buf bytes.Buffer
	if png.Encode(&buf, code) != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// newLink makes a link for the user, ending any earlier one.
func (s *Server) newLink(ctx context.Context, uid int64, kind string, ttl time.Duration, by int64) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	tok := base64.RawURLEncoding.EncodeToString(raw)
	exp := time.Now().Add(ttl)
	var byID any
	if by != 0 {
		byID = by
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM account_links WHERE user_id = ?`, uid); err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.Exec(`INSERT INTO account_links(user_id, kind, token_hash, created_at, expires_at, created_by) VALUES (?,?,?,?,?,?)`,
		uid, kind, hashLink(tok), time.Now().Unix(), exp.Unix(), byID); err != nil {
		return "", time.Time{}, err
	}
	return tok, exp, tx.Commit()
}

// linkURL is the address to hand out: the public address when there is one
// (the link is usually opened from outside), else the one the admin is on.
// Only for an admin's links: anyone can send a request with a made-up Host,
// so links asked for without a login use publicLinkURL.
func (s *Server) linkURL(r *http.Request, kind, tok string) string {
	base := s.Cfg.ShareURL
	if base == "" {
		base = s.ncOrigin(r)
	}
	return linkPath(base, kind, tok)
}

// publicLinkURL is the link on the configured public address, or "" when
// there is none.
func (s *Server) publicLinkURL(kind, tok string) string {
	if s.Cfg.ShareURL == "" {
		return ""
	}
	return linkPath(s.Cfg.ShareURL, kind, tok)
}

func linkPath(base, kind, tok string) string {
	if activates(kind) {
		return base + "/join#" + tok
	}
	return base + "/reset#" + tok
}

// userLinks lists each user's live link (admin page).
func (s *Server) userLinks(ctx context.Context) map[int64]*accountLink {
	out := map[int64]*accountLink{}
	rows, err := s.DB.QueryContext(ctx, `SELECT user_id, kind, expires_at, emailed_to FROM account_links WHERE expires_at > ?`, time.Now().Unix())
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var uid, exp int64
		l := &accountLink{}
		if rows.Scan(&uid, &l.Kind, &exp, &l.EmailedTo) == nil {
			l.ExpiresAt = time.Unix(exp, 0)
			out[uid] = l
		}
	}
	return out
}

var errNoMail = errors.New("email is not set up")

// mailLink emails the link to the address.
func (s *Server) mailLink(ctx context.Context, to, username, kind, link string, ttl time.Duration) error {
	if !s.Notify.Load(ctx).CanMail() {
		return errNoMail
	}
	host := link
	if u, err := url.Parse(link); err == nil {
		host = u.Host
	}
	valid := "1 hour"
	if days := int(ttl / (24 * time.Hour)); days > 0 {
		valid = fmt.Sprintf("%d days", days)
	}
	var subject, body string
	switch kind {
	case "invite":
		subject = "Your Browsy account"
		body = fmt.Sprintf("Hello %s,\n\nAn account on Browsy (%s) was made for you. Open this link to choose your password and start using it. Have your phone with you:\n\n%s\n\nThe link works once, for %s. Your username is %s.\n", username, host, link, valid, username)
	case "enroll":
		subject = "Set up your Browsy login again"
		body = fmt.Sprintf("Hello %s,\n\nOpen this link to choose a new password and a new second step for Browsy (%s). Have your phone with you:\n\n%s\n\nThe link works once, for %s. Until you finish, nothing changes. If you didn't expect it, ask who runs Browsy.\n", username, host, link, valid)
	default:
		subject = "Choose a new Browsy password"
		body = fmt.Sprintf("Hello %s,\n\nOpen this link to choose a new password for Browsy (%s):\n\n%s\n\nThe link works once, for %s. If you didn't ask for it, ignore this email: your password stays as it is.\n", username, host, link, valid)
	}
	return s.Notify.MailTo(ctx, to, subject, body)
}

func validEmail(e string) bool {
	if e == "" {
		return true
	}
	a, err := mail.ParseAddress(e)
	return err == nil && a.Address == e && len(e) <= 254
}

// ---- admin ----

// POST /api/admin/users/{id}/link {kind, email}: a new link (invite, reset or
// enroll), emailed to the person's address when email is true.
func (s *Server) adminUserLink(w http.ResponseWriter, r *http.Request) {
	id, ok := s.existingUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Kind  string `json:"kind"`
		Email bool   `json:"email"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	var username, email, hash string
	s.DB.QueryRow(`SELECT username, email, pw_hash FROM users WHERE id = ?`, id).Scan(&username, &email, &hash)
	if hash == "" {
		req.Kind = "invite" // no password yet: it is still an invite
	} else if req.Kind != "reset" && req.Kind != "enroll" {
		fail(w, http.StatusBadRequest, "this account is in use already: make a reset link instead")
		return
	}
	link, err := s.makeLink(r, id, username, email, req.Kind, req.Email)
	if err != nil {
		failShare(w, err)
		return
	}
	writeJSON(w, http.StatusOK, link)
}

// makeLink makes a link and emails it if asked (an admin's request).
func (s *Server) makeLink(r *http.Request, uid int64, username, email, kind string, send bool) (*accountLink, error) {
	if send && email == "" {
		return nil, errBadRequest("they have no email address")
	}
	if send && !s.Notify.Load(r.Context()).CanMail() {
		return nil, errBadRequest("email is not set up (Admin → Alerts)")
	}
	tok, exp, err := s.newLink(r.Context(), uid, kind, linkTTL(kind), userFrom(r).ID)
	if err != nil {
		return nil, err
	}
	link := &accountLink{Kind: kind, ExpiresAt: exp, URL: s.linkURL(r, kind, tok)}
	link.QR = qrPNG(link.URL)
	if send {
		if err := s.mailLink(r.Context(), email, username, kind, link.URL, linkTTL(kind)); err != nil {
			slog.Warn("account link: email failed", "err", err)
			return link, errBadRequest("the link was made, but the email could not be sent: " + err.Error())
		}
		s.DB.Exec(`UPDATE account_links SET emailed_to = ? WHERE user_id = ?`, email, uid)
		link.EmailedTo = email
	}
	s.audit(r, "account_link", "", "", map[string]any{"id": uid, "kind": kind, "emailed": send})
	return link, nil
}

// DELETE /api/admin/users/{id}/link
func (s *Server) adminUserLinkDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := s.existingUser(w, r)
	if !ok {
		return
	}
	s.DB.Exec(`DELETE FROM account_links WHERE user_id = ?`, id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- the person with the link ----

type linkTarget struct {
	userID   int64
	username string
	kind     string
	hasTOTP  bool
	forgot   bool // asked for from the login page, not made by an admin
}

func (s *Server) linkFor(ctx context.Context, tok string) (*linkTarget, bool) {
	if len(tok) < 40 || len(tok) > 64 {
		return nil, false
	}
	return s.linkByHash(ctx, hashLink(tok))
}

func (s *Server) linkByHash(ctx context.Context, hash string) (*linkTarget, bool) {
	var t linkTarget
	var exp int64
	var totp sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT l.user_id, u.username, l.kind, l.expires_at, u.totp_secret, l.created_by IS NULL FROM account_links l
		JOIN users u ON u.id = l.user_id WHERE l.token_hash = ? AND `+auth.Active("u"), hash).Scan(&t.userID, &t.username, &t.kind, &exp, &totp, &t.forgot)
	if err != nil || time.Now().Unix() > exp {
		return nil, false
	}
	t.hasTOTP = totp.Valid && totp.String != ""
	return &t, true
}

// POST /api/account-link/info {token}: what the link is for. Looking doesn't
// spend it: programs that check the links in emails open them too.
func (s *Server) accountLinkInfo(w http.ResponseWriter, r *http.Request) {
	var req struct{ Token string }
	if !readJSON(w, r, &req) {
		return
	}
	t, ok := s.linkFor(r.Context(), req.Token)
	if !ok {
		fail(w, http.StatusNotFound, linkGone)
		return
	}
	var passkeys int // that the link may remove
	if t.kind == "reset" && !t.forgot {
		s.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM passkeys WHERE user_id = ?`, t.userID).Scan(&passkeys)
	}
	writeJSON(w, http.StatusOK, map[string]any{"kind": t.kind, "username": t.username, "passkeys": passkeys})
}

// POST /api/account-link {token, password, removePasskeys}: sets a new
// password and ends the link. It also logs out the browsers that were logged
// in (app passwords stay, so phones keep syncing; two-step login stays as it
// is). With a link from an admin, the person can ask to have their passkeys
// removed too (a lost or stolen device); one anyone can ask for by knowing a
// username touches nothing but the password.
func (s *Server) accountLinkUse(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token          string `json:"token"`
		Password       string `json:"password"`
		RemovePasskeys bool   `json:"removePasskeys"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	t, ok := s.linkFor(r.Context(), req.Token)
	if !ok || t.kind != "reset" {
		fail(w, http.StatusNotFound, linkGone)
		return
	}
	if req.RemovePasskeys && t.forgot {
		fail(w, http.StatusBadRequest, "this link only changes the password")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		failErr(w, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM account_links WHERE token_hash = ?`, hashLink(req.Token))
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusNotFound, linkGone)
		return
	}
	if _, err := tx.Exec(`UPDATE users SET pw_hash = ? WHERE id = ?`, hash, t.userID); err != nil {
		failErr(w, err)
		return
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, t.userID); err != nil {
		failErr(w, err)
		return
	}
	if req.RemovePasskeys {
		if _, err := tx.Exec(`DELETE FROM passkeys WHERE user_id = ?`, t.userID); err != nil {
			failErr(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	s.AccountThrottle.Reset("acct:" + strings.ToLower(t.username))
	r = r.WithContext(context.WithValue(r.Context(), userKey, &auth.User{ID: t.userID, Username: t.username}))
	s.audit(r, "account_link_used", "", "", map[string]any{"kind": t.kind, "ip": clientIP(r), "passkeysRemoved": req.RemovePasskeys})
	writeJSON(w, http.StatusOK, map[string]any{"username": t.username, "totp": t.hasTOTP})
}

// ---- forgot password ----

// forgotLimit keeps the login page's "Forgot password?" from being used
// to flood someone's inbox: one email per account per 10 minutes, and a
// few requests per address.
type forgotLimit struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (f *forgotLimit) allow(key string, every time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == nil {
		f.last = map[string]time.Time{}
	}
	for k, t := range f.last {
		if time.Since(t) > time.Hour {
			delete(f.last, k)
		}
	}
	if t, ok := f.last[key]; ok && time.Since(t) < every {
		return false
	}
	f.last[key] = time.Now()
	return true
}

// POST /api/auth/forgot {username}: emails a reset link to the account's
// address. The answer is the same whether or not the account exists or has
// an address, so it can't be used to find accounts.
func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	const done = "if that account has an email address, a link to choose a new password is on its way"
	// The emailed link needs the public address (BROWSY_SHARE_URL or
	// BROWSY_BASE_URL): the request's own Host could be anyone's site.
	if !s.Notify.Load(r.Context()).CanMail() || s.Cfg.ShareURL == "" {
		fail(w, http.StatusNotFound, "resetting a password by email is not set up: ask an admin to reset your password")
		return
	}
	if !s.forgot.allow("ip:"+clientIP(r), 20*time.Second) {
		fail(w, http.StatusTooManyRequests, "wait a moment and try again")
		return
	}
	name := strings.TrimSpace(req.Username)
	var id int64
	var username, email, hash string
	err := s.DB.QueryRow(`SELECT id, username, email, pw_hash FROM users WHERE (username = ? OR (email != '' AND email = ? COLLATE NOCASE)) AND `+auth.Active("users"),
		name, name).Scan(&id, &username, &email, &hash)
	if err != nil || email == "" || hash == "" || !s.forgot.allow(fmt.Sprintf("u:%d", id), 10*time.Minute) {
		writeJSON(w, http.StatusOK, map[string]string{"message": done})
		return
	}
	tok, _, err := s.newLink(r.Context(), id, "reset", forgotLinkTTL, 0)
	if err != nil {
		failErr(w, err)
		return
	}
	link := s.publicLinkURL("reset", tok)
	r = r.WithContext(context.WithValue(r.Context(), userKey, &auth.User{ID: id, Username: username}))
	s.audit(r, "password_reset_asked", "", "", map[string]string{"ip": clientIP(r)})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.mailLink(ctx, email, username, "reset", link, forgotLinkTTL); err != nil {
			slog.Warn("forgot password: email failed", "user", username, "err", err)
			return
		}
		s.DB.Exec(`UPDATE account_links SET emailed_to = ? WHERE user_id = ?`, email, id)
	}()
	writeJSON(w, http.StatusOK, map[string]string{"message": done})
}
