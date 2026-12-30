package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/push"
)

// Notices on someone's devices, also with Browsy closed (internal/push).
// Each person turns them on in each browser.

const maxPushDevices = 20

const pushKeyFor = "push"

// pushKey is what notices are signed with. A new one means that no browser
// takes them until its page is opened again.
func (s *Server) pushKey(ctx context.Context) (push.Key, error) {
	s.pushMu.Lock()
	defer s.pushMu.Unlock()
	var sealed string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'push_key'`).Scan(&sealed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return push.Key{}, err
	}
	if err == nil {
		if plain, err := s.unsealPassword(sealed, pushKeyFor); err == nil {
			return push.ReadKey(plain)
		}
		slog.Warn("push: the key can't be read, making another")
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM push_devices`); err != nil { // they know the old one
			return push.Key{}, err
		}
	}
	k, err := push.NewKey()
	if err != nil {
		return k, err
	}
	if sealed, err = s.sealPassword(k.String(), pushKeyFor); err != nil {
		return k, err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES ('push_key', ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, sealed)
	return k, err
}

// pushGet is the key for the browser, and whether this login has notices on.
func (s *Server) pushGet(w http.ResponseWriter, r *http.Request) {
	k, err := s.pushKey(r.Context())
	if err != nil {
		failErr(w, err)
		return
	}
	var on, all int
	if err := s.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FILTER (WHERE s.rowid = ?), COUNT(*) FROM push_devices d JOIN sessions s ON s.token_hash = d.session WHERE d.user_id = ?`,
		userFrom(r).SessionID, userFrom(r).ID).Scan(&on, &all); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": k.Public(), "on": on > 0, "devices": all})
}

func (s *Server) pushPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	d := push.Device{Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth}
	if !d.Valid() {
		fail(w, http.StatusBadRequest, "Browsy can't send notices to this browser")
		return
	}
	u := userFrom(r)
	// One login is one browser: what it had before is no more.
	if _, err := s.DB.ExecContext(r.Context(), `DELETE FROM push_devices WHERE session = (SELECT token_hash FROM sessions WHERE rowid = ?)`, u.SessionID); err != nil {
		failErr(w, err)
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), `INSERT INTO push_devices(endpoint, session, user_id, p256dh, auth, created_at)
		SELECT ?, token_hash, user_id, ?, ?, ? FROM sessions WHERE rowid = ? AND user_id = ?
		ON CONFLICT (endpoint) DO UPDATE SET session = excluded.session, user_id = excluded.user_id, p256dh = excluded.p256dh, auth = excluded.auth`,
		d.Endpoint, d.P256dh, d.Auth, time.Now().Unix(), u.SessionID, u.ID); err != nil {
		failErr(w, err)
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), `DELETE FROM push_devices WHERE user_id = ? AND endpoint NOT IN (SELECT endpoint FROM push_devices WHERE user_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?)`, u.ID, u.ID, maxPushDevices); err != nil {
		failErr(w, err)
		return
	}
	s.pushGet(w, r)
}

func (s *Server) pushDelete(w http.ResponseWriter, r *http.Request) {
	if _, err := s.DB.ExecContext(r.Context(), `DELETE FROM push_devices WHERE user_id = ? AND session = (SELECT token_hash FROM sessions WHERE rowid = ?)`, userFrom(r).ID, userFrom(r).SessionID); err != nil {
		failErr(w, err)
		return
	}
	s.pushGet(w, r)
}

// tell sends a notice to all of a person's devices, and says how many got it.
func (s *Server) tell(ctx context.Context, user int64, n module.Notice) (int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.endpoint, d.p256dh, d.auth FROM push_devices d JOIN sessions s ON s.token_hash = d.session JOIN users u ON u.id = d.user_id
		WHERE d.user_id = ? AND s.expires_at > ? AND `+auth.Active("u"), user, time.Now().UTC())
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var devices []push.Device
	for rows.Next() {
		var d push.Device
		if err := rows.Scan(&d.Endpoint, &d.P256dh, &d.Auth); err != nil {
			return 0, err
		}
		devices = append(devices, d)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()
	if len(devices) == 0 {
		return 0, nil
	}
	k, err := s.pushKey(ctx)
	if err != nil {
		return 0, err
	}
	text, _ := json.Marshal(n)
	got := 0
	for _, d := range devices {
		switch err := push.Send(ctx, k, d, text); {
		case err == nil:
			got++
		case errors.Is(err, push.ErrGone):
			if _, err := s.DB.ExecContext(ctx, `DELETE FROM push_devices WHERE endpoint = ?`, d.Endpoint); err != nil {
				return got, err
			}
		default:
			slog.Warn("push: not sent", "err", err)
		}
	}
	return got, nil
}

func (h moduleHost) Tell(ctx context.Context, user int64, n module.Notice) (int, error) {
	return h.s.tell(ctx, user, n)
}
