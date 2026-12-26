package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/mounter"
)

// Mounting and unmounting disks through browsy-mounter, a root service on the
// host (cmd/browsy-mounter). Admins only, and each action needs the admin's
// password again: it changes what is attached to the server.

func (s *Server) mounterClient() *mounter.Client {
	if s.Cfg.MounterSocket == "" {
		return nil
	}
	return mounter.NewClient(s.Cfg.MounterSocket)
}

func (s *Server) mountsStatus(w http.ResponseWriter, r *http.Request) {
	c := s.mounterClient()
	if c == nil || !c.Available() {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "socket": s.Cfg.MounterSocket})
		return
	}
	st, err := c.Status(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"available": true, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "root": st.Root, "disks": st.Disks, "unknown": st.Unknown})
}

func (s *Server) mountsAction(w http.ResponseWriter, r *http.Request) {
	disk := chi.URLParam(r, "disk")
	var req struct{ Action, Password string }
	if !readJSON(w, r, &req) {
		return
	}
	if fsx.ValidName(disk) != nil || (req.Action != "ro" && req.Action != "rw" && req.Action != "unmount") {
		fail(w, http.StatusBadRequest, "invalid request")
		return
	}
	s.syncDisks() // the helper may have just created its folder
	u := userFrom(r)
	// Same limit as other password checks: a stolen session can't guess it.
	done, ok := s.Throttle.Begin(fmt.Sprintf("pw:%d", u.ID))
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many wrong passwords, try again in a few minutes")
		return
	}
	var hash string
	if err := s.DB.QueryRow(`SELECT pw_hash FROM users WHERE id = ?`, u.ID).Scan(&hash); err != nil {
		done(false)
		failErr(w, err)
		return
	}
	good, _ := auth.CheckPassword(hash, req.Password)
	done(!good)
	if !good {
		s.audit(r, "mount_refused", disk, "", map[string]any{"action": req.Action, "reason": "wrong password"})
		fail(w, http.StatusBadRequest, "password is wrong")
		return
	}
	c := s.mounterClient()
	if c == nil || !c.Available() {
		fail(w, http.StatusServiceUnavailable, "the mount helper is not installed")
		return
	}
	wasMounted := disks.IsMountPoint(disks.Dir(s.Cfg.DisksRoot, disk))
	var err error
	if req.Action == "unmount" {
		// Let go of the disk first: stop its scan and its file watches.
		s.Index.Release(disk)
		err = c.Unmount(r.Context(), disk)
	} else {
		err = c.Mount(r.Context(), disk, req.Action)
	}
	s.readOnly.Delete(disk)
	if err != nil {
		var ae *mounter.APIError
		if errors.As(err, &ae) {
			s.audit(r, "mount_failed", disk, "", map[string]any{"action": req.Action, "error": ae.Msg})
			code := ae.Code
			if code == http.StatusForbidden || code == http.StatusUnauthorized {
				code = http.StatusConflict // not the browser's session: the helper's rules
			}
			writeJSON(w, code, map[string]any{"error": ae.Msg, "busy": ae.Busy})
			return
		}
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	mounted := req.Action != "unmount"
	s.Health.Expect(r.Context(), disk, mounted)
	if mounted && !wasMounted {
		s.Index.Rescan(s.bg, disk) // picks up whatever changed while it was away
	}
	s.audit(r, map[bool]string{true: "disk_mounted", false: "disk_unmounted"}[mounted], disk, "", map[string]any{"mode": req.Action})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
