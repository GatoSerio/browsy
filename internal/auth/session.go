package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"time"
)

const (
	CookieName = "browsy_session"
	// HostCookieName is the session cookie over HTTPS. The __Host- prefix
	// makes the browser refuse it unless it is Secure, for this exact host
	// (no Domain) and Path=/: a page on another subdomain, or plain http on
	// the same name, can't set or replace it (cookie tossing). Plain-http
	// logins (at home by IP) keep CookieName: a Secure cookie would be
	// dropped there.
	HostCookieName = "__Host-" + CookieName
	SessionTTL     = 30 * 24 * time.Hour // since last use
	// However often it is used, a session ends this long after the login.
	SessionMaxAge = 90 * 24 * time.Hour
	// Adding a way to log in (passkey, app password, authenticator) needs
	// the password given this recently in the session.
	ConfirmFor = 10 * time.Minute
)

var ErrNoSession = errors.New("no session")

type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	TOTPEnabled bool   `json:"totpEnabled"`
	Clients     string `json:"clients"`   // all | web | apps (see UsesWeb, UsesApps)
	ShowHomes   bool   `json:"showHomes"` // an admin's choice to see everyone's home folders
	Email       string `json:"email"`
	Avatar      int64  `json:"avatar"`    // when their picture was set; 0 = none
	ExpiresAt   int64  `json:"expiresAt"` // unix seconds the account stops working; 0 = never
	Limits      string `json:"-"`         // their own limits, JSON (see api/limits.go)
	Only        string `json:"only"`      // the one module they may use, and nothing else; "" = all of Browsy

	// From the session cookie (unset for app passwords).
	SessionID int64     `json:"-"`
	Confirmed time.Time `json:"-"` // password last given in this session
}

// RecentlyConfirmed reports whether the password was given in this session
// within ConfirmFor.
func (u *User) RecentlyConfirmed() bool {
	return u.SessionID != 0 && time.Since(u.Confirmed) < ConfirmFor
}

func (u *User) IsAdmin() bool { return u.Role == "admin" }

// UsesWeb: the person may use the web app (admins always may).
func (u *User) UsesWeb() bool { return u.IsAdmin() || u.Only == "" && u.Clients != "apps" }

// UsesApps: the person may use app passwords: the Nextcloud apps, the
// network drive and desktop sync (admins always may).
func (u *User) UsesApps() bool { return u.IsAdmin() || u.Only == "" && u.Clients != "web" }

// OnlyHas: a module is all the person may use, and this is the one.
func (u *User) OnlyHas(module string) bool { return !u.IsAdmin() && u.Only != "" && u.Only == module }

// Active is the SQL condition for an account that may be used: not disabled
// and, unless an admin's, not past its end date. a is the users table alias.
func Active(a string) string {
	return "(" + a + ".disabled = 0 AND (" + a + ".role = 'admin' OR " + a + ".expires_at = 0 OR " + a + ".expires_at > CAST(strftime('%s','now') AS INTEGER)))"
}

// UserCols are the users columns every lookup loads, in ScanUser's order.
const UserCols = `u.id, u.username, u.role, u.totp_secret, u.clients, u.show_homes, u.email, u.avatar, u.expires_at, u.limits, u.only_module`

// UserDest is the scan destinations for UserCols; call done after Scan.
func UserDest(u *User) (dest []any, done func()) {
	var totp sql.NullString
	return []any{&u.ID, &u.Username, &u.Role, &totp, &u.Clients, &u.ShowHomes, &u.Email, &u.Avatar, &u.ExpiresAt, &u.Limits, &u.Only}, func() {
		u.TOTPEnabled = totp.Valid && totp.String != ""
	}
}

type Sessions struct {
	DB *sql.DB
	// Secure, if set, decides whether the cookie is HTTPS-only (it should
	// follow the request: a cookie marked Secure over plain http is dropped
	// by the browser). Unset: when the request is HTTPS.
	Secure func(*http.Request) bool
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// Create stores a new session and sets its cookie.
func (s *Sessions) Create(w http.ResponseWriter, r *http.Request, userID int64) error {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	tok := base64.RawURLEncoding.EncodeToString(raw)
	exp := time.Now().Add(SessionTTL).UTC()
	now := time.Now().UTC()
	_, err := s.DB.ExecContext(r.Context(),
		`INSERT INTO sessions(token_hash, user_id, created_at, expires_at, user_agent, ip, confirmed_at, last_seen) VALUES (?,?,?,?,?,?,?,?)`,
		hashToken(tok), userID, now, exp, r.UserAgent(), r.RemoteAddr, now, now)
	if err != nil {
		return err
	}
	secure := s.secure(r)
	name := CookieName
	if secure {
		name = HostCookieName
		// The old name, from before the prefix: replaced by this login.
		if _, err := r.Cookie(CookieName); err == nil {
			http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    tok,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// sessionToken is the request's session cookie. Over https only the
// __Host- one counts: a cookie under the old name may have been set by
// someone else (from another subdomain, or a plain-http page), to log the
// visitor into the setter's account. Plain http logins (at home, by IP)
// use the old name. Sessions from before the prefix need one login again.
func (s *Sessions) sessionToken(r *http.Request) string {
	if c, err := r.Cookie(HostCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	if s.secure(r) {
		return ""
	}
	if c, err := r.Cookie(CookieName); err == nil {
		return c.Value
	}
	return ""
}

// Lookup returns the user for the request's session cookie, extending the
// session when it is more than a day old (sliding expiry).
func (s *Sessions) Lookup(ctx context.Context, r *http.Request) (*User, error) {
	return s.lookup(ctx, r, true)
}

// Check is Lookup without extending the session: for long-lived requests
// making sure it is still good. A page left open is not someone using it.
func (s *Sessions) Check(ctx context.Context, r *http.Request) (*User, error) {
	return s.lookup(ctx, r, false)
}

func (s *Sessions) lookup(ctx context.Context, r *http.Request, extend bool) (*User, error) {
	tok := s.sessionToken(r)
	if tok == "" {
		return nil, ErrNoSession
	}
	h := hashToken(tok)
	var u User
	var exp, created time.Time
	var confirmed, seen sql.NullTime
	dest, done := UserDest(&u)
	err := s.DB.QueryRowContext(ctx, `
		SELECT `+UserCols+`, s.expires_at, s.rowid, s.created_at, s.confirmed_at, s.last_seen
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND `+Active("u"), h).Scan(append(dest, &exp, &u.SessionID, &created, &confirmed, &seen)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if now.After(exp) || now.Sub(created) > SessionMaxAge {
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, h)
		return nil, ErrNoSession
	}
	if extend && (exp.Sub(now) < SessionTTL-24*time.Hour || !seen.Valid || now.Sub(seen.Time) > time.Hour) {
		next := now.Add(SessionTTL)
		if end := created.Add(SessionMaxAge); next.After(end) {
			next = end
		}
		_, _ = s.DB.ExecContext(ctx, `UPDATE sessions SET expires_at = ?, last_seen = ? WHERE token_hash = ?`, next.UTC(), now.UTC(), h)
	}
	u.Confirmed = created
	if confirmed.Valid {
		u.Confirmed = confirmed.Time
	}
	done()
	return &u, nil
}

// Confirm records that the password was just given in a session.
func (s *Sessions) Confirm(ctx context.Context, sessionID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET confirmed_at = ? WHERE rowid = ?`, time.Now().UTC(), sessionID)
	return err
}

// SessionInfo describes a session for the list of logged-in devices.
type SessionInfo struct {
	ID        int64     `json:"id"`
	UserAgent string    `json:"userAgent"`
	IP        string    `json:"ip"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"lastSeen"`
	Current   bool      `json:"current"`
}

// List returns a user's sessions, most recently used first.
func (s *Sessions) List(ctx context.Context, userID, current int64) ([]SessionInfo, error) {
	// Columns read as they are: COALESCE would lose their timestamp type.
	rows, err := s.DB.QueryContext(ctx, `SELECT rowid, user_agent, ip, created_at, last_seen, expires_at
		FROM sessions WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionInfo{}
	now := time.Now()
	for rows.Next() {
		var si SessionInfo
		var ua, ip sql.NullString
		var seen sql.NullTime
		var exp time.Time
		if err := rows.Scan(&si.ID, &ua, &ip, &si.Created, &seen, &exp); err != nil {
			return nil, err
		}
		if now.After(exp) || now.Sub(si.Created) > SessionMaxAge {
			continue
		}
		si.UserAgent, si.IP, si.LastSeen = ua.String, ip.String, si.Created
		if seen.Valid {
			si.LastSeen = seen.Time
		}
		si.Current = si.ID == current
		out = append(out, si)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out, rows.Err()
}

// End ends one of a user's sessions.
func (s *Sessions) End(ctx context.Context, userID, id int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND rowid = ?`, userID, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Sessions) Destroy(w http.ResponseWriter, r *http.Request) {
	for _, name := range []string{HostCookieName, CookieName} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			_, _ = s.DB.ExecContext(r.Context(), `DELETE FROM sessions WHERE token_hash = ?`, hashToken(c.Value))
		}
	}
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	if _, err := r.Cookie(HostCookieName); err == nil {
		// A __Host- cookie is only replaced by one with the same attributes.
		http.SetCookie(w, &http.Cookie{Name: HostCookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	}
}

// DestroyAllFor logs a user out everywhere, optionally keeping the current session.
func (s *Sessions) DestroyAllFor(ctx context.Context, userID int64, keep *http.Request) error {
	if keep != nil {
		if tok := s.sessionToken(keep); tok != "" {
			_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash != ?`, userID, hashToken(tok))
			return err
		}
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

func (s *Sessions) PurgeExpired(ctx context.Context) {
	_, _ = s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, time.Now().UTC())
}

func (s *Sessions) secure(r *http.Request) bool {
	if s.Secure != nil {
		return s.Secure(r)
	}
	return isHTTPS(r)
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
