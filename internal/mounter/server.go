package mounter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// The API, over a Unix socket:
//
//	GET  /v1/status                      → Status
//	POST /v1/mount   {"disk":…,"mode":"ro"|"rw"}
//	POST /v1/unmount {"disk":…}
//	POST /v1/smart   {"disk":…,"op":"info"|"short"|"long","type":""|"sat"} → SmartResult
//
// Errors are {"error": "...", "busy": [...]} with 404 (unknown disk), 409
// (not plugged in, in use, something else mounted) or 400/403/500.

type peerKey struct{}

// Handler serves the API. Only root and the configured user ids may call it:
// the socket's file mode already says so (its owner, or its group with
// socket-group); the peer check is a second lock, and the only one that
// tells Browsy's user apart from other members of the socket's group.
func (m *Manager) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.Status())
	})
	mux.HandleFunc("POST /v1/mount", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Disk, Mode string }
		if !readReq(w, r, &req) {
			return
		}
		m.reply(w, req.Disk, "mount "+req.Mode, m.Mount(req.Disk, req.Mode))
	})
	mux.HandleFunc("POST /v1/unmount", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Disk string }
		if !readReq(w, r, &req) {
			return
		}
		m.reply(w, req.Disk, "unmount", m.Unmount(req.Disk))
	})
	mux.HandleFunc("POST /v1/smart", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Disk, Op, Type string }
		if !readReq(w, r, &req) {
			return
		}
		res, err := m.Smart(r.Context(), req.Disk, req.Op, req.Type)
		if err != nil {
			m.reply(w, req.Disk, "smart "+req.Op, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uid, ok := r.Context().Value(peerKey{}).(int)
		if !ok || !m.allowed(uid) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "not allowed"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (m *Manager) allowed(uid int) bool {
	if uid == 0 {
		return true
	}
	for _, a := range m.cfg.AllowUIDs {
		if a == uid {
			return true
		}
	}
	return false
}

func (m *Manager) reply(w http.ResponseWriter, disk, what string, err error) {
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	m.Logf("%s: %s refused: %v", disk, what, err)
	var busy *BusyError
	var merr *MountError
	switch {
	case errors.Is(err, ErrUnknownDisk):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.As(err, &busy):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "files on the disk are in use", "busy": busy.Users})
	case errors.Is(err, ErrNotPresent), errors.Is(err, ErrOther):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, ErrNotAllowed):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.As(err, &merr):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
}

func readReq(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// Listen opens the socket: its folder is world-searchable but only root's.
// With socket-group set, the socket is root:<that group>, mode 0660;
// otherwise (older configs) it belongs to the first allowed user, mode
// 0600. It is created with that mode (umask) rather than changed
// afterwards, and its owner is set without following links.
func (m *Manager) Listen() (net.Listener, error) {
	sock := m.cfg.Socket
	dir := filepath.Dir(sock)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if err := os.Chmod(dir, 0o755); err != nil { // the service runs with UMask=0077
			return nil, err
		}
	}
	if err := m.CheckDir(dir); err != nil {
		return nil, err
	}
	os.Remove(sock)
	mask, perm := 0o177, os.FileMode(0o600)
	if m.cfg.SocketGID > 0 {
		mask, perm = 0o117, 0o660
	}
	old := syscall.Umask(mask)
	l, err := net.Listen("unix", sock)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	switch {
	case m.cfg.SocketGID > 0:
		err = os.Lchown(sock, 0, m.cfg.SocketGID)
	case len(m.cfg.AllowUIDs) > 0:
		err = os.Lchown(sock, m.cfg.AllowUIDs[0], -1)
	}
	if err != nil {
		l.Close()
		return nil, err
	}
	if fi, err := os.Lstat(sock); err != nil || fi.Mode().Type() != os.ModeSocket || fi.Mode().Perm() != perm {
		l.Close()
		return nil, fmt.Errorf("%s: not the socket the helper just made (mode %04o)", sock, perm)
	}
	return l, nil
}

// Serve answers on l until ctx ends, putting disks back every few seconds.
func (m *Manager) Serve(ctx context.Context, l net.Listener) error {
	srv := &http.Server{
		Handler:           m.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if uid, ok := peerUID(c); ok {
				return context.WithValue(ctx, peerKey{}, uid)
			}
			return ctx
		},
	}
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			m.Tick()
			select {
			case <-ctx.Done():
				srv.Close()
				return
			case <-t.C:
			}
		}
	}()
	err := srv.Serve(l)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// peerUID is the user id of the process on the other end of the socket.
func peerUID(c net.Conn) (int, bool) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, false
	}
	var cred *syscall.Ucred
	var cerr error
	raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if cerr != nil || cred == nil {
		return 0, false
	}
	return int(cred.Uid), true
}

// ---- client (used by Browsy) ----

type Client struct {
	Socket string
	hc     *http.Client
}

func NewClient(socket string) *Client {
	return &Client{Socket: socket, hc: &http.Client{
		Timeout: 60 * time.Second, // a slow disk can take a while to mount
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}},
	}}
}

// ErrNoHelper: browsy-mounter is not installed (no socket).
var ErrNoHelper = errors.New("the mount helper is not installed")

// Available: is the helper's socket there?
func (c *Client) Available() bool {
	_, err := os.Stat(c.Socket)
	return err == nil
}

// APIError is an error answer from the helper.
type APIError struct {
	Code int
	Msg  string
	Busy []string
}

func (e *APIError) Error() string { return e.Msg }

// Is lets errors.Is(err, ErrUnknownDisk) work on the helper's 404 answer
// (also what an older helper without the route answers).
func (e *APIError) Is(target error) bool {
	return target == ErrUnknownDisk && e.Code == http.StatusNotFound
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://browsy-mounter"+path, rd)
	if err != nil {
		return err
	}
	res, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("the mount helper is not answering: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error string
			Busy  []string
		}
		json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return &APIError{Code: res.StatusCode, Msg: e.Error, Busy: e.Busy}
	}
	if out != nil {
		return json.NewDecoder(res.Body).Decode(out)
	}
	return nil
}

func (c *Client) Status(ctx context.Context) (*Status, error) {
	var st Status
	if err := c.do(ctx, "GET", "/v1/status", nil, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Client) Mount(ctx context.Context, disk, mode string) error {
	return c.do(ctx, "POST", "/v1/mount", map[string]string{"disk": disk, "mode": mode}, nil)
}

func (c *Client) Unmount(ctx context.Context, disk string) error {
	return c.do(ctx, "POST", "/v1/unmount", map[string]string{"disk": disk}, nil)
}

// Smart runs smartctl on a disk through the helper (op "info", "short" or
// "long"; devType "" or "sat"). errors.Is(err, ErrUnknownDisk) when the
// helper does not manage the disk, ErrNoHelper when it is not installed.
func (c *Client) Smart(ctx context.Context, disk, op, devType string) (*SmartResult, error) {
	if !c.Available() {
		return nil, ErrNoHelper
	}
	var res SmartResult
	if err := c.do(ctx, "POST", "/v1/smart", map[string]string{"disk": disk, "op": op, "type": devType}, &res); err != nil {
		return nil, err
	}
	return &res, nil
}
