package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Passkeys (WebAuthn). They only work over HTTPS (tailscale serve) or on
// localhost. The relying party is the host Browsy is reached at, or the host
// of BROWSY_BASE_URL when set; a passkey made for one host name does not
// work on another.

const errNoRP = "passkeys need Browsy to be opened by its name (like myserver.your-tailnet.ts.net) over HTTPS, not by an IP address"

type ceremony struct {
	data   webauthn.SessionData
	userID int64 // registration only
	// The activation that adds the passkey (activation.go): it is good for
	// that one alone, and not for the account's own page.
	activation string
	ip         string // slotKey of whoever started it
	wide       string // wideKey of whoever started it
	created    time.Time
	expires    time.Time
}

type ceremonies struct {
	mu        sync.Mutex
	m         map[string]ceremony
	lastPrune time.Time
	starts    *auth.Throttle // ceremonies started per slotKey, a minute
}

// Pending ceremonies are capped, in all and per network (slotKey: an IPv4
// /24 or IPv6 /48), and each network may start only a few a minute:
// starting a login one needs no login. When all are taken, a login
// ceremony makes room as app logins do (pickEvictee: the oldest of the
// wider network holding the most, none in its first slotGrace unless its
// network holds clearly more); with none that may go, 429. Registrations
// (logged in) are never pushed out by others, so each account keeps at
// most maxRegistrationsPerUser: a new one replaces its own oldest.
const (
	maxCeremonies           = 1000
	maxCeremoniesPerIP      = 10
	maxRegistrationsPerUser = 3
)

// put keeps a ceremony for five minutes, or reports false when too many are
// pending. key and wide are the starter's slotKey and wideKey.
func (c *ceremonies) put(cer ceremony, key, wide string) (string, bool) {
	b := make([]byte, 18)
	rand.Read(b)
	id := base64.RawURLEncoding.EncodeToString(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]ceremony{}
	}
	if c.starts == nil {
		c.starts = newStartLimit()
	}
	now := time.Now()
	if now.Sub(c.lastPrune) > 30*time.Second || len(c.m) >= maxCeremonies {
		c.lastPrune = now
		for k, v := range c.m {
			if now.After(v.expires) {
				delete(c.m, k)
			}
		}
	}
	n := 0
	var logins []slotEntry  // login ceremonies, which may make room
	ownOldest, own := "", 0 // this account's registrations
	for k, v := range c.m {
		if v.ip == key && now.Before(v.expires) {
			n++
		}
		if v.userID == 0 {
			logins = append(logins, slotEntry{id: k, key: v.ip, wide: v.wide, created: v.created})
		} else if cer.userID != 0 && v.userID == cer.userID {
			own++
			if ownOldest == "" || v.created.Before(c.m[ownOldest].created) {
				ownOldest = k
			}
		}
	}
	if n >= maxCeremoniesPerIP || !allowStart(c.starts, key) {
		return "", false
	}
	if cer.userID != 0 && own >= maxRegistrationsPerUser {
		delete(c.m, ownOldest)
	}
	if len(c.m) >= maxCeremonies {
		victim := pickEvictee(logins, key, wide, now)
		if victim == "" {
			return "", false
		}
		delete(c.m, victim)
	}
	cer.ip, cer.wide, cer.created, cer.expires = key, wide, now, now.Add(5*time.Minute)
	c.m[id] = cer
	return id, true
}

// take returns a ceremony once.
func (c *ceremonies) take(id string) (ceremony, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cer, ok := c.m[id]
	delete(c.m, id)
	if !ok || time.Now().After(cer.expires) {
		return ceremony{}, false
	}
	return cer, true
}

func (s *Server) relyingParty(r *http.Request) (*webauthn.WebAuthn, error) {
	host, origins := r.Host, []string{}
	if s.Cfg.BaseURL != "" {
		if u, err := url.Parse(s.Cfg.BaseURL); err == nil && u.Host != "" {
			host = u.Host
			origins = append(origins, u.Scheme+"://"+u.Host)
		}
	}
	origins = append(origins, "https://"+host, "http://"+host)
	id := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		id = h
	}
	return webauthn.New(&webauthn.Config{
		RPID:          id,
		RPDisplayName: "Browsy",
		RPOrigins:     origins,
	})
}

type passkeyUser struct {
	id     int64
	handle []byte
	name   string
	creds  []webauthn.Credential
}

func (u *passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u *passkeyUser) WebAuthnName() string                       { return u.name }
func (u *passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u *passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

// loadPasskeyUser loads a user and their passkeys, giving them a random
// WebAuthn handle the first time.
func (s *Server) loadPasskeyUser(where string, arg any) (*passkeyUser, error) {
	u := &passkeyUser{}
	err := s.DB.QueryRow(`SELECT id, username, webauthn_id FROM users WHERE `+auth.Active("users")+` AND `+where, arg).Scan(&u.id, &u.name, &u.handle)
	if err != nil {
		return nil, err
	}
	if len(u.handle) == 0 {
		u.handle = make([]byte, 32)
		rand.Read(u.handle)
		if _, err := s.DB.Exec(`UPDATE users SET webauthn_id = ? WHERE id = ?`, u.handle, u.id); err != nil {
			return nil, err
		}
	}
	rows, err := s.DB.Query(`SELECT data FROM passkeys WHERE user_id = ?`, u.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		var c webauthn.Credential
		if rows.Scan(&data) == nil && json.Unmarshal([]byte(data), &c) == nil {
			u.creds = append(u.creds, c)
		}
	}
	return u, rows.Err()
}

type passkeyView struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"createdAt"`
	LastUsed  *time.Time `json:"lastUsed,omitempty"`
}

func (s *Server) passkeysList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.Query(`SELECT id, name, created_at, last_used FROM passkeys WHERE user_id = ? ORDER BY created_at`, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	out := []passkeyView{}
	for rows.Next() {
		var id []byte
		var created int64
		var used sql.NullInt64
		var v passkeyView
		if err := rows.Scan(&id, &v.Name, &created, &used); err != nil {
			failErr(w, err)
			return
		}
		v.ID = base64.RawURLEncoding.EncodeToString(id)
		v.CreatedAt = time.Unix(created, 0).UTC()
		if used.Valid {
			t := time.Unix(used.Int64, 0).UTC()
			v.LastUsed = &t
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) passkeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if !s.requireConfirmed(w, r) {
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		fail(w, http.StatusBadRequest, errNoRP)
		return
	}
	u, err := s.loadPasskeyUser("id = ?", userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	var exclude []protocol.CredentialDescriptor
	for _, c := range u.creds {
		exclude = append(exclude, c.Descriptor())
	}
	opts, data, err := rp.BeginRegistration(u,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
			UserVerification: protocol.VerificationRequired,
		}),
		webauthn.WithExclusions(exclude),
	)
	if err != nil {
		failErr(w, err)
		return
	}
	id, ok := s.passkeyCeremonies.put(ceremony{data: *data, userID: u.id}, slotKey(r), wideKey(r))
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many passkey requests, try again in a few minutes")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "options": opts})
}

// finishRequest rebuilds the request with only the credential as its body,
// which is what the library parses.
func finishRequest(r *http.Request, credential json.RawMessage) *http.Request {
	r2 := r.Clone(r.Context())
	r2.Body = io.NopCloser(bytes.NewReader(credential))
	r2.ContentLength = int64(len(credential))
	return r2
}

// passkeyReply is what the browser made, for a ceremony.
type passkeyReply struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	Credential json.RawMessage `json:"credential"`
}

func passkeyName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Passkey"
	}
	if len(name) > 60 {
		name = name[:60]
	}
	return name
}

func (s *Server) passkeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	var req passkeyReply
	if !readJSON(w, r, &req) {
		return
	}
	cer, ok := s.passkeyCeremonies.take(req.ID)
	if !ok || cer.userID != userFrom(r).ID || cer.activation != "" {
		fail(w, http.StatusBadRequest, "the request expired, try again")
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		failErr(w, err)
		return
	}
	u, err := s.loadPasskeyUser("id = ?", cer.userID)
	if err != nil {
		failErr(w, err)
		return
	}
	cred, err := rp.FinishRegistration(u, cer.data, finishRequest(r, req.Credential))
	if err != nil {
		fail(w, http.StatusBadRequest, "the passkey could not be verified: "+protocolError(err))
		return
	}
	name := passkeyName(req.Name)
	data, _ := json.Marshal(cred)
	if _, err := s.DB.Exec(`INSERT INTO passkeys(id, user_id, name, data, created_at) VALUES (?,?,?,?,?)`,
		cred.ID, u.id, name, string(data), time.Now().Unix()); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "passkey_added", "", "", map[string]string{"name": name})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func protocolError(err error) string {
	var pe *protocol.Error
	if errors.As(err, &pe) && pe.DevInfo != "" {
		return pe.DevInfo
	}
	return err.Error()
}

func (s *Server) passkeyRename(w http.ResponseWriter, r *http.Request) {
	id, err := base64.RawURLEncoding.DecodeString(chi.URLParam(r, "id"))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct{ Name string }
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 60 {
		fail(w, http.StatusBadRequest, "name must be 1 to 60 characters")
		return
	}
	res, err := s.DB.Exec(`UPDATE passkeys SET name = ? WHERE id = ? AND user_id = ?`, name, id, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusNotFound, "no such passkey")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) passkeyDelete(w http.ResponseWriter, r *http.Request) {
	id, err := base64.RawURLEncoding.DecodeString(chi.URLParam(r, "id"))
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid id")
		return
	}
	res, err := s.DB.Exec(`DELETE FROM passkeys WHERE id = ? AND user_id = ?`, id, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusNotFound, "no such passkey")
		return
	}
	s.audit(r, "passkey_removed", "", "", nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- login ----

func (s *Server) passkeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	rp, err := s.relyingParty(r)
	if err != nil {
		fail(w, http.StatusBadRequest, errNoRP)
		return
	}
	opts, data, err := rp.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		failErr(w, err)
		return
	}
	id, ok := s.passkeyCeremonies.put(ceremony{data: *data}, slotKey(r), wideKey(r))
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many passkey requests, try again in a few minutes")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "options": opts})
}

func (s *Server) passkeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID         string          `json:"id"`
		Credential json.RawMessage `json:"credential"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ipKey := "ip:" + throttleIP(r)
	if s.Throttle.Blocked(ipKey) {
		fail(w, http.StatusTooManyRequests, "too many failed attempts, try again in a few minutes")
		return
	}
	cer, ok := s.passkeyCeremonies.take(req.ID)
	if !ok {
		fail(w, http.StatusBadRequest, "the request expired, try again")
		return
	}
	rp, err := s.relyingParty(r)
	if err != nil {
		failErr(w, err)
		return
	}
	var found *passkeyUser
	user, cred, err := rp.FinishPasskeyLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
		u, err := s.loadPasskeyUser("webauthn_id = ?", userHandle)
		if err != nil {
			return nil, errors.New("unknown passkey")
		}
		found = u
		return u, nil
	}, cer.data, finishRequest(r, req.Credential))
	if err != nil || user == nil || found == nil {
		s.Throttle.Fail(ipKey)
		fail(w, http.StatusUnauthorized, "this passkey is not registered with Browsy")
		return
	}
	// Keep the sign counter and flags current.
	if data, err := json.Marshal(cred); err == nil {
		s.DB.Exec(`UPDATE passkeys SET data = ?, last_used = ? WHERE id = ? AND user_id = ?`, string(data), time.Now().Unix(), cred.ID, found.id)
	}
	if err := s.Sessions.Create(w, r, found.id); err != nil {
		failErr(w, err)
		return
	}
	var pwHash string
	s.DB.QueryRow(`SELECT pw_hash FROM users WHERE id = ?`, found.id).Scan(&pwHash)
	s.markKnownDevice(w, r, found.id, pwHash)
	r = r.WithContext(context.WithValue(r.Context(), userKey, &auth.User{ID: found.id, Username: found.name}))
	s.audit(r, "login", "", "", map[string]any{"username": found.name, "ip": clientIP(r), "outside": !fromHome(r), "passkey": true})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
