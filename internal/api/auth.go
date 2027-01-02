package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/go-chi/chi/v5"
)

func (s *Server) userCount() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.userCount()
	if err != nil {
		failErr(w, err)
		return
	}
	mail := n > 0 && s.Notify.Load(r.Context()).CanMail()
	writeJSON(w, http.StatusOK, map[string]bool{
		"needed": n == 0,
		// codeNeeded: setup always asks for the setup code printed in
		// Browsy's log (kept for older pages; the same for everyone).
		"codeNeeded": n == 0,
		// canReset: the login page offers "Forgot password?" (email is set
		// up and the public address is known, for the emailed link).
		"canReset": mail && s.Cfg.ShareURL != "",
		// canMail: admins can email invite and reset links.
		"canMail": mail,
	})
}

// ---- first admin ----

// setupAlphabet has no look-alike characters (0/O, 1/I).
const setupAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// newSetupCode is 16 random characters (80 bits) in groups of four.
func newSetupCode() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	var out strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			out.WriteByte('-')
		}
		out.WriteByte(setupAlphabet[int(c)%len(setupAlphabet)])
	}
	return out.String()
}

// normSetupCode ignores case, spaces and dashes.
func normSetupCode(c string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(c)))
}

// minSetupToken is the shortest BROWSY_SETUP_TOKEN accepted (after
// normSetupCode): shorter ones could be guessed.
const minSetupToken = 16

// Wrong setup codes: 5 per address (crowdIP) in 5 minutes. Past 50 wrong
// ones from everyone in an hour, every try waits setupSlowDelay before its
// answer. The code is never refused outright: the owner, who has it, must
// not be locked out by others' guesses. Guessing stays out of reach
// anyway: the code has at least 80 bits (16 characters of 32 when random;
// BROWSY_SETUP_TOKEN needs 16 or more letters or digits), and with 5 tries
// per address every 5 minutes even a million addresses try about 2^26
// codes an hour.
const (
	setupWrongPerHour = 50
	setupWrongAll     = "setup:all"
	setupSlowDelay    = 2 * time.Second
)

// prepareSetup chooses the setup code while there are no accounts yet:
// BROWSY_SETUP_TOKEN if long enough, else a random one printed in the log.
func (s *Server) prepareSetup() {
	s.setupWrong = auth.NewThrottle(setupWrongPerHour, time.Hour)
	s.setupCode = s.Cfg.SetupToken
	n, err := s.userCount()
	if err != nil || n > 0 {
		return
	}
	if s.setupCode != "" && len(normSetupCode(s.setupCode)) < minSetupToken {
		slog.Warn(fmt.Sprintf("BROWSY_SETUP_TOKEN is ignored: it must have at least %d letters or digits (dashes and spaces don't count), so it can't be guessed; using a random setup code instead", minSetupToken))
		s.setupCode = ""
	}
	if s.setupCode != "" {
		slog.Warn("no admin account yet: open Browsy and enter the setup code from BROWSY_SETUP_TOKEN")
		return
	}
	s.setupCode = newSetupCode()
	slog.Warn("no admin account yet: open Browsy and enter this setup code: " + s.setupCode)
}

func (s *Server) setupCodeOK(code string) bool {
	want := normSetupCode(s.setupCode)
	got := normSetupCode(code)
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// setup creates the first admin. It only works while there are no users,
// and only with the setup code printed in the log (or BROWSY_SETUP_TOKEN):
// whoever reached a fresh install first would otherwise become its admin.
// Being at home is not enough: behind a proxy, "home" is only as good as
// the proxy's headers.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username, Password, Code string
		// The setup page asks for it. Without it (a script), the web app asks
		// the admin at the first login.
		BackupNotice bool `json:"backupNotice"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	// Once set up, say so before anything else: the code no longer
	// matters, and guesses at it shouldn't count against anyone.
	var users int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		failErr(w, err)
		return
	}
	if users > 0 {
		fail(w, http.StatusConflict, "setup already done")
		return
	}
	done, ok := s.Throttle.Begin("setup:" + crowdIP(r))
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many wrong setup codes, try again in a few minutes")
		return
	}
	allDone, ok := s.setupWrong.Begin(setupWrongAll)
	good := s.setupCodeOK(req.Code)
	done(!good)
	if ok {
		allDone(!good)
	} else {
		// Many wrong codes lately: every try is slowed down the same way,
		// right or wrong, and the answer says no more than usual.
		select {
		case <-time.After(setupSlowDelay):
		case <-r.Context().Done():
			return
		}
		if !good {
			slog.Warn("setup: many wrong setup codes from everyone in the last hour; answers are slowed down", "ip", clientIP(r))
		}
	}
	if !good {
		slog.Warn("setup refused: wrong or missing setup code", "ip", clientIP(r))
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":      "enter the setup code from Browsy's log (docker logs browsy)",
			"codeNeeded": true,
		})
		return
	}
	if msg := validUsername(req.Username); msg != "" {
		fail(w, http.StatusBadRequest, msg)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	// Insert only if the table is still empty, atomically.
	res, err := s.DB.Exec(`INSERT INTO users(username, pw_hash, role)
		SELECT ?, ?, 'admin' WHERE NOT EXISTS (SELECT 1 FROM users)`, req.Username, hash)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusConflict, "setup already done")
		return
	}
	id, _ := res.LastInsertId()
	if err := s.Sessions.Create(w, r, id); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "setup", "", "", map[string]any{"admin": req.Username, "ip": clientIP(r), "outside": !fromHome(r)})
	if req.BackupNotice {
		// The account is made: not keeping this only means being asked again.
		if err := s.acceptBackupNotice(r, id, req.Username); err != nil {
			slog.Error("setup: the backup notice was not kept", "err", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// acceptBackupNotice keeps when someone read that Browsy is not a backup.
// For admins, who accept it, it is in the activity log too. The first time counts.
func (s *Server) acceptBackupNotice(r *http.Request, id int64, admin string) error {
	res, err := s.DB.ExecContext(r.Context(), `UPDATE users SET backup_notice = ? WHERE id = ? AND backup_notice = 0`, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 && admin != "" {
		s.audit(r, "backup_notice", "", "", map[string]any{"admin": admin})
	}
	return nil
}

func (s *Server) meBackupNotice(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	admin := ""
	if u.IsAdmin() {
		admin = u.Username
	}
	if err := s.acceptBackupNotice(r, u.ID, admin); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func validUsername(u string) string {
	if len(u) < 2 || len(u) > 32 {
		return "username must be 2–32 characters"
	}
	for _, c := range u {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return "username may contain only letters, digits, . - _"
		}
	}
	return ""
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct{ Username, Password, Code string }
	if !readJSON(w, r, &req) {
		return
	}
	// Failures count per account+address and per address, so one address
	// can't guess much and a stranger can't lock the owner out. A third count
	// per account (all addresses) slows down guessing from many addresses;
	// past it, only browsers that have logged in to the account before may try.
	name := strings.ToLower(req.Username)
	keys := []string{"u:" + name + "|" + throttleIP(r), "ip:" + throttleIP(r)}
	acct := "acct:" + name
	// Each try is reserved before the slow password check, so parallel
	// guesses count too.
	done, ok := s.Throttle.Begin(keys...)
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many failed attempts, try again in a few minutes")
		return
	}
	wrong := false
	defer func() { done(wrong) }()
	// The per-account count is checked before looking the name up, and
	// unknown names count the same way, so the answer never tells which
	// accounts exist.
	acctDone, acctOK := s.AccountThrottle.Begin(acct)
	var id int64
	var hash string
	var totp sql.NullString
	err := s.DB.QueryRow(`SELECT id, pw_hash, totp_secret FROM users WHERE username = ? AND `+auth.Active("users"),
		req.Username).Scan(&id, &hash, &totp)
	found := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		if acctOK {
			acctDone(false)
		}
		failErr(w, err)
		return
	}
	if !acctOK {
		// Locked: only a browser that has logged in to it before may try.
		if !found || hash == "" || !s.isKnownDevice(r, id, hash) {
			fail(w, http.StatusTooManyRequests, "this account had too many failed logins; try again later, or from a device you have used before")
			return
		}
		acctDone = func(failed bool) {
			if failed {
				s.AccountThrottle.Fail(acct)
			}
		}
	}
	acctWrong := false
	defer func() { acctDone(acctWrong) }()
	failed := func() { wrong, acctWrong = true, true }
	// Unknown names and accounts with no password yet (invited) take as
	// long as a real check.
	if !found || hash == "" {
		auth.CheckDummy(req.Password)
		failed()
		fail(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	if ok, _ := auth.CheckPassword(hash, req.Password); !ok {
		failed()
		s.audit(r, "login_failed", "", "", map[string]string{"username": req.Username, "ip": clientIP(r)})
		fail(w, http.StatusUnauthorized, "wrong username or password")
		return
	}
	hasTOTP := totp.Valid && totp.String != ""
	// Someone whose second factor is a passkey, and who can't use it now, gets
	// in with a recovery code.
	second, left := hasTOTP, 0
	if hasTOTP || s.need2FA(r) {
		if left, err = s.recoveryLeft(r.Context(), id); err != nil {
			failErr(w, err)
			return
		}
		second = hasTOTP || left > 0
	}
	if !second && s.need2FA(r) {
		s.audit(r, "login_refused_no_2fa", "", "", map[string]string{"username": req.Username, "ip": clientIP(r)})
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":             "two-step login is required here: log in with a passkey, or ask an admin for a new activation link",
			"twoFactorRequired": true,
		})
		return
	}
	recovery := false
	if second {
		if req.Code == "" {
			msg := "enter the code from your authenticator app"
			if !hasTOTP {
				msg = "log in with your passkey, or enter a recovery code"
			}
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": msg, "totpRequired": true, "recoveryOnly": !hasTOTP})
			return
		}
		if recovery = s.useRecoveryCode(id, req.Code); !recovery && !(hasTOTP && s.useTOTP(id, totp.String, req.Code)) {
			failed()
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "wrong code (each code works once: wait for the next one)", "totpRequired": true, "recoveryOnly": !hasTOTP})
			return
		}
	}
	s.Throttle.Reset(keys[0])
	if err := s.Sessions.Create(w, r, id); err != nil {
		failErr(w, err)
		return
	}
	s.markKnownDevice(w, r, id, hash)
	r = r.WithContext(context.WithValue(r.Context(), userKey, &auth.User{ID: id, Username: req.Username}))
	s.audit(r, "login", "", "", map[string]any{"username": req.Username, "ip": clientIP(r), "outside": !fromHome(r), "recoveryCode": recovery})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "recoveryCode": recovery, "recoveryLeft": max(left-1, 0)})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.Sessions.Destroy(w, r)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	type home struct {
		Disk string `json:"disk"`
		Path string `json:"path"`
	}
	out := struct {
		*auth.User
		Home   *home      `json:"home,omitempty"`
		Space  *quotaInfo `json:"space,omitempty"` // their home folder's use and limit
		Limits Effective  `json:"limits"`          // what applies to them (limits.go)
		// The optional parts that are on, for the menu (modules.go).
		Modules []string `json:"modules"`
		// Whether they have read that Browsy is not a backup.
		BackupNotice bool `json:"backupNotice"`
	}{User: u, Limits: s.limitsFor(r.Context(), u.ID), Modules: s.moduleIDs()}
	if err := s.DB.QueryRowContext(r.Context(), `SELECT backup_notice > 0 FROM users WHERE id = ?`, u.ID).Scan(&out.BackupNotice); err != nil {
		failErr(w, err)
		return
	}
	if !u.IsAdmin() && u.Only != "" {
		out.Modules = slices.DeleteFunc(out.Modules, func(id string) bool { return id != u.Only })
	} else if d, p, ok := s.home(u); ok {
		s.ensureHome(u)
		if s.permsFor(u).Visible(d) {
			out.Home = &home{d, p}
			out.Space = s.quotaOf(r.Context(), u)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// meSettings changes the person's own preferences.
func (s *Server) meSettings(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req struct {
		ShowHomes *bool   `json:"showHomes"` // admins: list the folder with everyone's home folders
		Email     *string `json:"email"`     // where password reset links go
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Email != nil {
		e := strings.TrimSpace(*req.Email)
		if !validEmail(e) {
			fail(w, http.StatusBadRequest, "that email address doesn't look right")
			return
		}
		// A reset link goes there: a stolen session must not redirect it.
		if !s.requireConfirmed(w, r) {
			return
		}
		if _, err := s.DB.Exec(`UPDATE users SET email = ? WHERE id = ?`, e, u.ID); err != nil {
			failErr(w, err)
			return
		}
		s.audit(r, "email_changed", "", "", nil)
	}
	if req.ShowHomes != nil {
		if !u.IsAdmin() {
			fail(w, http.StatusForbidden, "admins only")
			return
		}
		if _, err := s.DB.Exec(`UPDATE users SET show_homes = ? WHERE id = ?`, *req.ShowHomes, u.ID); err != nil {
			failErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// changePassword also ends any invite or reset link for the account, and
// removes its passkeys when asked (a lost or stolen device).
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req struct {
		Current, New   string
		RemovePasskeys bool `json:"removePasskeys"`
	}
	if !readJSON(w, r, &req) || !s.checkOwnPassword(w, r, req.Current, "current password is wrong") {
		return
	}
	nh, err := auth.HashPassword(req.New)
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
	qs := []string{`UPDATE users SET pw_hash = ? WHERE id = ?`, `DELETE FROM account_links WHERE user_id = ?`}
	if req.RemovePasskeys {
		qs = append(qs, `DELETE FROM passkeys WHERE user_id = ?`)
	}
	for i, q := range qs {
		args := []any{u.ID}
		if i == 0 {
			args = []any{nh, u.ID}
		}
		if _, err := tx.Exec(q, args...); err != nil {
			failErr(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	_ = s.Sessions.DestroyAllFor(r.Context(), u.ID, r) // log out other devices
	s.audit(r, "password_changed", "", "", map[string]bool{"passkeysRemoved": req.RemovePasskeys})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) totpSetup(w http.ResponseWriter, r *http.Request) {
	setup, err := auth.NewTOTP(userFrom(r).Username)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, setup)
}

func (s *Server) totpEnable(w http.ResponseWriter, r *http.Request) {
	var req struct{ Secret, Code string }
	if !readJSON(w, r, &req) || !s.requireConfirmed(w, r) {
		return
	}
	step, ok := auth.TOTPStep(req.Secret, req.Code)
	if !ok {
		fail(w, http.StatusBadRequest, "wrong code, check your phone's clock and try again")
		return
	}
	if _, err := s.DB.Exec(`UPDATE users SET totp_secret = ?, totp_last = ? WHERE id = ?`, req.Secret, step, userFrom(r).ID); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "totp_enabled", "", "", nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) totpDisable(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req struct{ Password string }
	if !readJSON(w, r, &req) || !s.checkOwnPassword(w, r, req.Password, "password is wrong") {
		return
	}
	if _, err := s.DB.Exec(`UPDATE users SET totp_secret = NULL WHERE id = ?`, u.ID); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "totp_disabled", "", "", nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- confirming the password ----

// checkOwnPassword checks the logged-in user's password, with the same
// limits as logging in (a stolen session must not allow guessing it), and
// counts as a confirmation in the session.
func (s *Server) checkOwnPassword(w http.ResponseWriter, r *http.Request, pw, wrongMsg string) bool {
	u := userFrom(r)
	done, ok := s.Throttle.Begin(fmt.Sprintf("pw:%d", u.ID))
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many wrong passwords, try again in a few minutes")
		return false
	}
	var hash string
	if err := s.DB.QueryRow(`SELECT pw_hash FROM users WHERE id = ?`, u.ID).Scan(&hash); err != nil {
		done(false)
		failErr(w, err)
		return false
	}
	ok, _ = auth.CheckPassword(hash, pw)
	done(!ok)
	if !ok {
		fail(w, http.StatusBadRequest, wrongMsg)
		return false
	}
	if u.SessionID != 0 {
		s.Sessions.Confirm(r.Context(), u.SessionID)
		u.Confirmed = time.Now()
	}
	return true
}

// requireConfirmed refuses, with reauth set, unless the password was given
// in this session in the last few minutes. Adding a way to log in needs it:
// a stolen session (or a browser left open) can't make itself permanent.
func (s *Server) requireConfirmed(w http.ResponseWriter, r *http.Request) bool {
	if userFrom(r).RecentlyConfirmed() {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"error": "enter your password again to continue", "reauth": true})
	return false
}

// POST /api/me/confirm {password}
func (s *Server) confirmPassword(w http.ResponseWriter, r *http.Request) {
	var req struct{ Password string }
	if !readJSON(w, r, &req) || !s.checkOwnPassword(w, r, req.Password, "wrong password") {
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// useTOTP checks a code and makes sure it (or an earlier one) is not used
// again.
func (s *Server) useTOTP(userID int64, secret, code string) bool {
	step, ok := auth.TOTPStep(secret, code)
	if !ok {
		return false
	}
	res, err := s.DB.Exec(`UPDATE users SET totp_last = ? WHERE id = ? AND totp_last < ?`, step, userID, step)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// ---- sessions ----

func (s *Server) sessionsList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	list, err := s.Sessions.List(r.Context(), u.ID, u.SessionID)
	if err != nil {
		failErr(w, err)
		return
	}
	type item struct {
		auth.SessionInfo
		Device string `json:"device"`
	}
	out := make([]item, 0, len(list))
	for _, si := range list {
		if host, _, err := net.SplitHostPort(si.IP); err == nil {
			si.IP = host
		}
		out = append(out, item{si, browserName(si.UserAgent)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) sessionEnd(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	ok, err := s.Sessions.End(r.Context(), userFrom(r).ID, id)
	if err != nil {
		failErr(w, err)
		return
	}
	if !ok {
		fail(w, http.StatusNotFound, "no such session")
		return
	}
	s.audit(r, "session_ended", "", "", map[string]int64{"id": id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// browserName names a logged-in browser from its user agent, as
// "Mac · Firefox". It matches deviceName in the web app's Account page.
func browserName(ua string) string {
	has := func(s string) bool { return strings.Contains(ua, s) }
	osName := "Unknown device"
	switch {
	case has("iPhone"):
		osName = "iPhone"
	case has("iPad"):
		osName = "iPad"
	case has("Android"):
		osName = "Android"
	case has("Mac"):
		osName = "Mac"
	case has("Windows"):
		osName = "Windows"
	case has("Linux"):
		osName = "Linux"
	}
	browser := ""
	switch {
	case has("Edg/"):
		browser = "Edge"
	case has("Firefox/"):
		browser = "Firefox"
	case has("Chrome/"):
		browser = "Chrome"
	case has("Safari/"):
		browser = "Safari"
	}
	if browser == "" {
		return osName
	}
	return osName + " · " + browser
}
