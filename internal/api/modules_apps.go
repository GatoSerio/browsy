package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/GatoSerio/browsy/internal/auth"
)

// App passwords that Browsy can read back (module.Host.NewApp). They are
// random, open one module and nothing else, and are sealed with a key in a
// file of its own: a copy of the database alone gives none away.

func (s *Server) appKey() (cipher.AEAD, error) {
	s.appKeyMu.Lock()
	defer s.appKeyMu.Unlock()
	if s.appAEAD != nil {
		return s.appAEAD, nil
	}
	name := filepath.Join(s.Cfg.DataDir, "apps.key")
	key, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		key = make([]byte, 32)
		rand.Read(key)
		// Whole or not at all: half a key would lock every app out for good.
		tmp := name + ".tmp"
		if err = os.WriteFile(tmp, key, 0o600); err == nil {
			err = os.Rename(tmp, name)
		}
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("apps.key is damaged: delete it, and make the app passwords again")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	s.appAEAD, err = cipher.NewGCM(block)
	return s.appAEAD, err
}

// sealPassword seals pw, tied to its hash: it can't be moved to another row.
func (s *Server) sealPassword(pw, hash string) (string, error) {
	g, err := s.appKey()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(g.Seal(nonce, nonce, []byte(pw), []byte(hash))), nil
}

func (s *Server) unsealPassword(sealed, hash string) (string, error) {
	g, err := s.appKey()
	if err != nil {
		return "", err
	}
	b, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(b) < g.NonceSize() {
		return "", errors.New("damaged")
	}
	pw, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], []byte(hash))
	return string(pw), err
}

func (h moduleHost) Seal(secret, what string) (string, error) {
	return h.s.sealPassword(secret, "module:"+h.id+":"+what)
}

func (h moduleHost) Unseal(sealed, what string) (string, error) {
	return h.s.unsealPassword(sealed, "module:"+h.id+":"+what)
}

func (h moduleHost) App(w http.ResponseWriter, r *http.Request, name, password string, proof func(string) bool) (http.ResponseWriter, *http.Request, bool) {
	u, ok := h.app(r, name, password, proof)
	if !ok {
		return w, r, false
	}
	w, r = h.s.throttle(w, r, u)
	return w, r.WithContext(context.WithValue(r.Context(), userKey, u)), true
}

func (h moduleHost) app(r *http.Request, name, password string, proof func(string) bool) (*auth.User, bool) {
	if name == "" {
		if password == "" {
			return nil, false
		}
		return h.byPassword(r, typedAppPassword(password))
	}
	if password == "" && proof == nil {
		return nil, false
	}
	// As basicUser (dav.go): only this module's own passwords are looked at.
	keys := []string{"app:" + strings.ToLower(name) + "|" + throttleIP(r), "ip:" + throttleIP(r)}
	done, ok := h.s.Throttle.BeginWait(r.Context(), keys...)
	if !ok {
		return nil, false
	}
	wrong := true
	defer func() { done(wrong) }()
	u := &auth.User{}
	dest, scanned := auth.UserDest(u)
	err := h.s.DB.QueryRowContext(r.Context(), `SELECT `+auth.UserCols+` FROM users u WHERE u.username = ? AND `+auth.Active("u"), name).Scan(dest...)
	if err != nil {
		wrong = errors.Is(err, sql.ErrNoRows)
		return nil, false
	}
	scanned()
	rows, err := h.s.DB.QueryContext(r.Context(), `SELECT id, hash, sealed FROM app_passwords WHERE user_id = ? AND scope = ?`, u.ID, h.id)
	if err != nil {
		wrong = false // the database, not the password
		return nil, false
	}
	want := hashScopedPassword(h.id, typedAppPassword(password))
	var match int64
	for rows.Next() {
		var id int64
		var hash, sealed string
		if rows.Scan(&id, &hash, &sealed) != nil {
			continue
		}
		if password != "" {
			if subtle.ConstantTimeCompare([]byte(hash), []byte(want)) == 1 {
				match = id
			}
			continue
		}
		if sealed == "" {
			continue
		}
		pw, err := h.s.unsealPassword(sealed, hash)
		if err != nil {
			// A restored database without its apps.key.
			slog.Warn("an app password can't be read back: make it again in Account", "user", u.Username, "err", err)
			continue
		}
		if proof(pw) {
			match = id
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		wrong = false
		return nil, false
	}
	if match == 0 {
		return nil, false
	}
	wrong = false
	if !u.UsesApps() && !u.OnlyHas(h.id) {
		return nil, false
	}
	h.s.Throttle.Reset(keys[0])
	h.s.markAppPasswordUsed(match)
	return u, true
}

// byPassword finds whose app password for this module it is. Not counted as
// a failed login: a revoked device still sends it with every request, and
// 120 random bits can't be guessed.
func (h moduleHost) byPassword(r *http.Request, password string) (*auth.User, bool) {
	u := &auth.User{}
	var id int64
	dest, scanned := auth.UserDest(u)
	err := h.s.DB.QueryRowContext(r.Context(), `SELECT a.id, `+auth.UserCols+`
		FROM app_passwords a JOIN users u ON u.id = a.user_id WHERE a.hash = ? AND a.scope = ? AND `+auth.Active("u"),
		hashScopedPassword(h.id, password), h.id).Scan(append([]any{&id}, dest...)...)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Error("device lookup", "module", h.id, "err", err)
		}
		return nil, false
	}
	scanned()
	if !u.UsesApps() && !u.OnlyHas(h.id) {
		return nil, false
	}
	h.s.markAppPasswordUsed(id)
	return u, true
}
