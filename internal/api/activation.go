package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/notify"
)

// The first login. Where two-step login is required, someone with only a
// password can't log in, and without logging in can't add the second factor.
// So an admin's link (an invite, or "enroll" for an account already in use)
// opens an activation: a quarter of an hour in which the person chooses a
// password, adds a passkey or an authenticator app, and gets recovery codes.
//
// An activation is not a session. It has its own cookie and is kept here, in
// memory, not with the sessions: nothing that asks for a login knows of it, so
// everything but the routes below refuses it without having to be told to.
//
// Nothing is written to the account until the end, when everything is, and the
// link spent, in one transaction. Whoever stops halfway can open the link again
// until it expires; of two browsers with the same link, one gets the account.

const (
	activationTTL = 15 * time.Minute
	// How many a link may have open. One more ends its oldest.
	activationsPerLink = 3

	activationCookie = "browsy_activate"

	// The same for a link that was used, has expired, was revoked or never was.
	linkGone = "this link has expired or was already used"
)

type activation struct {
	link     string // the link's token_hash
	userID   int64
	username string
	kind     string // invite | enroll
	handle   []byte // the account's WebAuthn handle
	created  time.Time

	// What the person chose so far.
	pwHash   string
	offered  *auth.TOTPSetup // shown, not yet proven
	totp     string          // the secret, once a code of it was right
	totpStep int64
	passkey  *newPasskey
	codes    []string // hashes of the recovery codes shown
}

type newPasskey struct {
	id         []byte
	name, data string
}

func (a *activation) factor() string {
	switch {
	case a.passkey != nil:
		return "passkey"
	case a.totp != "":
		return "totp"
	}
	return ""
}

type activations struct {
	mu sync.Mutex
	m  map[string]*activation // hash of the cookie's token → activation
}

func (x *activations) add(tok string, a *activation) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.m == nil {
		x.m = map[string]*activation{}
	}
	oldest, n := "", 0
	for k, v := range x.m {
		if time.Since(v.created) > activationTTL {
			delete(x.m, k)
			continue
		}
		if v.link == a.link {
			n++
			if oldest == "" || v.created.Before(x.m[oldest].created) {
				oldest = k
			}
		}
	}
	if n >= activationsPerLink {
		delete(x.m, oldest)
	}
	x.m[hashLink(tok)] = a
}

// get is a copy of an activation that is still going.
func (x *activations) get(key string) (activation, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	a := x.m[key]
	if a == nil || time.Since(a.created) > activationTTL {
		delete(x.m, key)
		return activation{}, false
	}
	return *a, true
}

func (x *activations) change(key string, f func(*activation)) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if a := x.m[key]; a != nil {
		f(a)
	}
}

// end drops every activation of a link.
func (x *activations) end(link string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for k, v := range x.m {
		if v.link == link {
			delete(x.m, k)
		}
	}
}

func activates(kind string) bool { return kind == "invite" || kind == "enroll" }

// factorNeeded: with "outside" also for someone at home now, who would
// otherwise be locked out on the day they leave.
func (s *Server) factorNeeded(kind string) bool {
	return kind == "enroll" || Require2FAMode(s.Cfg.Require2FA) != "off"
}

// passkeyHere reports whether a passkey made at the address of this request
// would also log in: it belongs to the host of BROWSY_BASE_URL when that is
// set, and an IP address can't have one.
func (s *Server) passkeyHere(r *http.Request) bool {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" || net.ParseIP(strings.Trim(host, "[]")) != nil {
		return false
	}
	if s.Cfg.BaseURL == "" {
		return true
	}
	u, err := url.Parse(s.Cfg.BaseURL)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func (s *Server) setActivationCookie(w http.ResponseWriter, r *http.Request, tok string, maxAge int) {
	secure := s.secureCookie(r)
	name := activationCookie
	if secure {
		name = "__Host-" + name
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: tok, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

// activationOf is the request's activation, or answers that there is none. The
// link is looked up each time: one that was revoked ends it at once.
func (s *Server) activationOf(w http.ResponseWriter, r *http.Request) (string, activation, bool) {
	name := activationCookie
	if s.secureCookie(r) {
		name = "__Host-" + name
	}
	if c, err := r.Cookie(name); err == nil && c.Value != "" {
		key := hashLink(c.Value)
		if a, ok := s.activations.get(key); ok {
			if t, ok := s.linkByHash(r.Context(), a.link); ok && activates(t.kind) {
				return key, a, true
			}
			s.activations.end(a.link)
		}
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "this took too long, or the link was used: open the link again", "activationEnded": true})
	return "", activation{}, false
}

type activationView struct {
	Username     string    `json:"username"`
	Kind         string    `json:"kind"`
	FactorNeeded bool      `json:"factorNeeded"`
	PasskeyHere  bool      `json:"passkeyHere"` // else only an authenticator app
	Password     bool      `json:"password"`    // chosen
	Factor       string    `json:"factor"`      // added: passkey | totp | ""
	Codes        bool      `json:"codes"`       // shown
	EndsAt       time.Time `json:"endsAt"`
}

func (s *Server) viewActivation(r *http.Request, a activation) activationView {
	return activationView{a.username, a.kind, s.factorNeeded(a.kind), s.passkeyHere(r), a.pwHash != "", a.factor(), len(a.codes) > 0, a.created.Add(activationTTL)}
}

// POST /api/activate/start {token}: opens an activation. The link isn't spent.
func (s *Server) activateStart(w http.ResponseWriter, r *http.Request) {
	var req struct{ Token string }
	if !readJSON(w, r, &req) {
		return
	}
	t, ok := s.linkFor(r.Context(), req.Token)
	if !ok || !activates(t.kind) {
		fail(w, http.StatusNotFound, linkGone)
		return
	}
	a := &activation{link: hashLink(req.Token), userID: t.userID, username: t.username, kind: t.kind, created: time.Now()}
	if err := s.DB.QueryRowContext(r.Context(), `SELECT webauthn_id FROM users WHERE id = ?`, t.userID).Scan(&a.handle); err != nil {
		failErr(w, err)
		return
	}
	raw := make([]byte, 32)
	rand.Read(raw)
	tok := base64.RawURLEncoding.EncodeToString(raw)
	if len(a.handle) == 0 {
		a.handle = make([]byte, 32)
		rand.Read(a.handle)
	}
	s.activations.add(tok, a)
	s.setActivationCookie(w, r, tok, int(activationTTL/time.Second))
	writeJSON(w, http.StatusOK, s.viewActivation(r, *a))
}

// GET /api/activate: how far it is.
func (s *Server) activateState(w http.ResponseWriter, r *http.Request) {
	if _, a, ok := s.activationOf(w, r); ok {
		writeJSON(w, http.StatusOK, s.viewActivation(r, a))
	}
}

// POST /api/activate/password {password}
func (s *Server) activatePassword(w http.ResponseWriter, r *http.Request) {
	var req struct{ Password string }
	if !readJSON(w, r, &req) {
		return
	}
	key, _, ok := s.activationOf(w, r)
	if !ok {
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.activations.change(key, func(a *activation) { a.pwHash = hash })
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// POST /api/activate/totp/setup: a secret for an authenticator app. Asked for
// again it is the same: going to the app and back can make a phone load the page
// anew, and by then the app has the first.
func (s *Server) activateTOTPSetup(w http.ResponseWriter, r *http.Request) {
	key, a, ok := s.activationOf(w, r)
	if !ok {
		return
	}
	setup := a.offered
	if setup == nil {
		var err error
		if setup, err = auth.NewTOTP(a.username); err != nil {
			failErr(w, err)
			return
		}
		s.activations.change(key, func(a *activation) { a.offered = setup })
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, setup)
}

// POST /api/activate/totp {code}: proves the app has the secret.
func (s *Server) activateTOTP(w http.ResponseWriter, r *http.Request) {
	var req struct{ Code string }
	if !readJSON(w, r, &req) {
		return
	}
	key, a, ok := s.activationOf(w, r)
	if !ok {
		return
	}
	var step int64
	if ok = a.offered != nil; ok {
		step, ok = auth.TOTPStep(a.offered.Secret, req.Code)
	}
	if !ok {
		fail(w, http.StatusBadRequest, "wrong code, check your phone's clock and try again")
		return
	}
	s.activations.change(key, func(x *activation) { x.totp, x.totpStep = a.offered.Secret, step })
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// POST /api/activate/passkey/begin
func (s *Server) activatePasskeyBegin(w http.ResponseWriter, r *http.Request) {
	key, a, ok := s.activationOf(w, r)
	if !ok {
		return
	}
	if !s.passkeyHere(r) {
		fail(w, http.StatusBadRequest, "a passkey made at this address wouldn't log you in: use an authenticator app")
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		fail(w, http.StatusBadRequest, errNoRP)
		return
	}
	// Passkeys from before go when this is done, so none is left out here.
	opts, data, err := rp.BeginRegistration(&passkeyUser{id: a.userID, handle: a.handle, name: a.username},
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		}))
	if err != nil {
		failErr(w, err)
		return
	}
	id, ok := s.passkeyCeremonies.put(ceremony{data: *data, userID: a.userID, activation: key}, slotKey(r), wideKey(r))
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many passkey requests, try again in a few minutes")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "options": opts})
}

// POST /api/activate/passkey/finish {id, name, credential}
func (s *Server) activatePasskeyFinish(w http.ResponseWriter, r *http.Request) {
	var req passkeyReply
	if !readJSON(w, r, &req) {
		return
	}
	key, a, ok := s.activationOf(w, r)
	if !ok {
		return
	}
	cer, ok := s.passkeyCeremonies.take(req.ID)
	if !ok || cer.activation != key {
		fail(w, http.StatusBadRequest, "the request expired, try again")
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		failErr(w, err)
		return
	}
	cred, err := rp.FinishRegistration(&passkeyUser{id: a.userID, handle: a.handle, name: a.username}, cer.data, finishRequest(r, req.Credential))
	if err != nil {
		fail(w, http.StatusBadRequest, "the passkey could not be verified: "+protocolError(err))
		return
	}
	data, err := json.Marshal(cred)
	if err != nil {
		failErr(w, err)
		return
	}
	pk := &newPasskey{id: cred.ID, name: passkeyName(req.Name), data: string(data)}
	s.activations.change(key, func(a *activation) { a.passkey = pk })
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// POST /api/activate/codes: the recovery codes, shown this once.
func (s *Server) activateCodes(w http.ResponseWriter, r *http.Request) {
	key, a, ok := s.activationOf(w, r)
	if !ok {
		return
	}
	if a.factor() == "" {
		fail(w, http.StatusBadRequest, "add a passkey or an authenticator app first")
		return
	}
	codes, hashes := newRecoveryCodes(a.userID)
	s.activations.change(key, func(a *activation) { a.codes = hashes })
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"codes": codes})
}

// POST /api/activate/finish: writes it all, spends the link and logs in.
func (s *Server) activateFinish(w http.ResponseWriter, r *http.Request) {
	_, a, ok := s.activationOf(w, r)
	if !ok {
		return
	}
	switch {
	case a.pwHash == "":
		fail(w, http.StatusBadRequest, "choose a password first")
		return
	case a.factor() == "" && s.factorNeeded(a.kind):
		fail(w, http.StatusBadRequest, "add a passkey or an authenticator app first")
		return
	case a.factor() != "" && len(a.codes) == 0:
		fail(w, http.StatusBadRequest, "save your recovery codes first")
		return
	}
	if err := s.activate(r.Context(), a, clientIP(r)); errors.Is(err, errLinkGone) {
		fail(w, http.StatusNotFound, linkGone)
		return
	} else if err != nil {
		failErr(w, err)
		return
	}
	s.activations.end(a.link)
	s.setActivationCookie(w, r, "", -1)
	s.AccountThrottle.Reset("acct:" + strings.ToLower(a.username))
	r = r.WithContext(context.WithValue(r.Context(), userKey, &auth.User{ID: a.userID, Username: a.username}))
	s.audit(r, "account_activated", "", "", map[string]any{"kind": a.kind, "factor": a.factor(), "ip": clientIP(r), "outside": !fromHome(r)})
	s.tellActivated(a.username, clientIP(r))
	if err := s.Sessions.Create(w, r, a.userID); err != nil {
		failErr(w, err)
		return
	}
	s.markKnownDevice(w, r, a.userID, a.pwHash)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var errLinkGone = errors.New("the link is gone")

// activate writes what the person chose and spends the link, or does neither.
// What the account had before ends: its sessions, passkeys, authenticator app
// and recovery codes may be with whoever has the lost phone.
func (s *Server) activate(ctx context.Context, a activation, ip string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	one := func(res sql.Result, err error) error {
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.Join(errLinkGone, err)
		}
		return nil
	}
	now := time.Now().Unix()
	if err := one(tx.Exec(`DELETE FROM account_links WHERE token_hash = ? AND user_id = ? AND kind = ? AND expires_at >= ?`, a.link, a.userID, a.kind, now)); err != nil {
		return err
	}
	var totp any
	if a.totp != "" {
		totp = a.totp
	}
	if err := one(tx.Exec(`UPDATE users SET pw_hash = ?, totp_secret = ?, totp_last = ?, webauthn_id = ?, activated_at = ?, activated_ip = ? WHERE id = ? AND `+auth.Active("users"),
		a.pwHash, totp, a.totpStep, a.handle, now, ip, a.userID)); err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM sessions WHERE user_id = ?`, `DELETE FROM passkeys WHERE user_id = ?`} {
		if _, err := tx.Exec(q, a.userID); err != nil {
			return err
		}
	}
	if a.passkey != nil {
		if _, err := tx.Exec(`INSERT INTO passkeys(id, user_id, name, data, created_at) VALUES (?,?,?,?,?)`,
			a.passkey.id, a.userID, a.passkey.name, a.passkey.data, now); err != nil {
			return err
		}
	}
	if err := keepRecoveryCodes(tx, a.userID, a.codes); err != nil {
		return err
	}
	return tx.Commit()
}

// tellActivated lets the admins know through their alerts, if they set any up.
// Their page shows it as well (adminUser.ActivatedAt).
func (s *Server) tellActivated(username, ip string) {
	at := time.Now().Format("2006-01-02 15:04 MST")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.Notify.Send(ctx, notify.Message{
			Title: username + "’s Browsy account is ready",
			Body:  fmt.Sprintf("Someone with the link chose its password on %s, from %s. If it wasn't %s, disable the account under Admin.", at, ip, username),
		}); err != nil {
			slog.Warn("account activated: alert failed", "err", err)
		}
	}()
}

// ---- accounts without a second factor ----

// GET /api/admin/two-factor: what BROWSY_REQUIRE_2FA says, and who has no
// second factor: with "outside" they can't log in from outside.
func (s *Server) adminTwoFactor(w http.ResponseWriter, r *http.Request) {
	type person struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	out := struct {
		Mode    string   `json:"mode"` // off | outside | all
		Without []person `json:"without"`
	}{Require2FAMode(s.Cfg.Require2FA), []person{}}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT u.id, u.username FROM users u WHERE u.pw_hash != '' AND `+auth.Active("u")+` AND NOT `+hasFactor("u")+` ORDER BY u.username`)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.ID, &p.Username); err != nil {
			failErr(w, err)
			return
		}
		out.Without = append(out.Without, p)
	}
	if err := rows.Err(); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
