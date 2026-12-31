package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Favorites, recent files and "shared with me": small per-person lists
// shown on the home page and in the sidebar. Rows that point at something
// gone (deleted, moved outside Browsy, an unplugged disk) or that the
// person can no longer open are left out of the answers, not deleted, so
// they come back with the disk or the access.

type placeItem struct {
	Disk   string    `json:"disk"`
	Path   string    `json:"path"`
	Name   string    `json:"name"`
	IsDir  bool      `json:"isDir"`
	Size   int64     `json:"size"`
	MTime  time.Time `json:"mtime"`
	Action string    `json:"action,omitempty"` // recent: opened, uploaded or edited
	At     time.Time `json:"at"`               // starred, or last opened/changed
}

const recentKeep = 100

// placeInfo checks that a stored path still exists and that u may open it.
// The path is checked as given and where it really leads (links), on a
// mounted disk.
func (s *Server) placeInfo(u *auth.User, disk, rel string) (os.FileInfo, bool) {
	if fsx.IsInternal(rel) || s.accessAt(u, disk, rel) < Read {
		return nil, false
	}
	root, err := (&davFS{s: s, u: u}).root(disk)
	if err != nil {
		return nil, false
	}
	abs, err := fsx.Resolve(root, rel)
	if err != nil {
		return nil, false
	}
	if real := relTo(root, abs); fsx.IsInternal(real) || s.accessAt(u, disk, real) < Read {
		return nil, false
	}
	fi, err := os.Stat(abs)
	return fi, err == nil
}

func (s *Server) placeList(ctx context.Context, u *auth.User, query string, limit int) []placeItem {
	out := []placeItem{}
	rows, err := s.DB.QueryContext(ctx, query, u.ID)
	if err != nil {
		return out
	}
	type row struct {
		disk, path, action string
		at                 int64
	}
	var list []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.disk, &r.path, &r.action, &r.at) == nil {
			list = append(list, r)
		}
	}
	rows.Close()
	for _, r := range list {
		if len(out) >= limit {
			break
		}
		fi, ok := s.placeInfo(u, r.disk, r.path)
		if !ok {
			continue
		}
		name := path.Base(r.path)
		if r.path == "" {
			name = r.disk
		}
		out = append(out, placeItem{Disk: r.disk, Path: r.path, Name: name, IsDir: fi.IsDir(), Size: fi.Size(), MTime: fi.ModTime().UTC(), Action: r.action, At: time.Unix(r.at, 0).UTC()})
	}
	return out
}

// ---- Favorites ----

func (s *Server) favoritesList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	list := s.placeList(r.Context(), u, `SELECT disk, path, '', created_at FROM favorites WHERE user_id = ? ORDER BY created_at DESC, rowid DESC`, 500)
	for i := range list {
		list[i].Action = ""
	}
	writeJSON(w, http.StatusOK, list)
}

type placeReq struct {
	Disk string `json:"disk"`
	Path string `json:"path"`
}

func (s *Server) favoriteSet(w http.ResponseWriter, r *http.Request) {
	var req placeReq
	if !readJSON(w, r, &req) {
		return
	}
	root, abs, ok := s.resolveTo(w, r, req.Disk, req.Path, Read, true)
	if !ok {
		return
	}
	if _, err := os.Stat(abs); err != nil {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	s.setFavorite(userFrom(r), req.Disk, relTo(root, abs), true)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) favoriteDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.setFavorite(userFrom(r), q.Get("disk"), cleanRel(q.Get("path")), false)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setFavorite(u *auth.User, disk, rel string, on bool) error {
	var err error
	if on {
		_, err = s.DB.Exec(`INSERT OR IGNORE INTO favorites(user_id, disk, path, created_at) VALUES (?, ?, ?, ?)`, u.ID, disk, rel, time.Now().Unix())
	} else {
		_, err = s.DB.Exec(`DELETE FROM favorites WHERE user_id = ? AND disk = ? AND path = ?`, u.ID, disk, rel)
	}
	return err
}

// favoritePaths returns the user's favorites as "disk/path", for the
// Nextcloud properties (loaded once per request).
func (s *Server) favoritePaths(ctx context.Context, u *auth.User) map[string]bool {
	out := map[string]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT disk, path FROM favorites WHERE user_id = ?`, u.ID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d, p string
		if rows.Scan(&d, &p) == nil {
			out[d+"/"+p] = true
		}
	}
	return out
}

// ---- Recent ----

func (s *Server) recentList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.recentPlaces(r.Context(), userFrom(r), 50))
}

func (s *Server) recentPlaces(ctx context.Context, u *auth.User, most int) []placeItem {
	return s.placeList(ctx, u, `SELECT disk, path, action, at FROM recent WHERE user_id = ? ORDER BY at DESC, rowid DESC`, most)
}

// recentOpened records a file opened in the viewer.
func (s *Server) recentOpened(w http.ResponseWriter, r *http.Request) {
	var req placeReq
	if !readJSON(w, r, &req) {
		return
	}
	root, abs, ok := s.resolve(w, r, req.Disk, req.Path, Read)
	if !ok {
		return
	}
	if fi, err := os.Stat(abs); err != nil || fi.IsDir() {
		fail(w, http.StatusBadRequest, "not a file")
		return
	}
	s.addRecent(userFrom(r), req.Disk, relTo(root, abs), "opened")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) recentClear(w http.ResponseWriter, r *http.Request) {
	s.DB.Exec(`DELETE FROM recent WHERE user_id = ?`, userFrom(r).ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) addRecent(u *auth.User, disk, rel, action string) {
	if rel == "" {
		return
	}
	s.DB.Exec(`INSERT INTO recent(user_id, disk, path, action, at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(user_id, disk, path) DO UPDATE SET action = excluded.action, at = excluded.at`, u.ID, disk, rel, action, time.Now().Unix())
	s.DB.Exec(`DELETE FROM recent WHERE user_id = ? AND rowid NOT IN
		(SELECT rowid FROM recent WHERE user_id = ? ORDER BY at DESC LIMIT ?)`, u.ID, u.ID, recentKeep)
}

// ---- Shared with me ----

type sharedFolder struct {
	Disk     string `json:"disk"`
	Path     string `json:"path"`
	Name     string `json:"name"` // at the person's top level
	Access   string `json:"access"`
	IsDir    bool   `json:"isDir"`
	From     string `json:"from"`               // the group's name; "" when given to the person
	Owner    string `json:"owner,omitempty"`    // whose home folder it is in
	SharedBy string `json:"sharedBy,omitempty"` // who shared it; "" when an admin did
	Hidden   bool   `json:"hidden,omitempty"`   // taken off the top level
}

// sharedWithMe lists the person's shared folders (toplevel.go): the folders
// opened to them outside their home folder and the disks they see whole.
// Admins see everything and get an empty list.
func (s *Server) sharedWithMe(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	out := []sharedFolder{}
	for _, m := range s.mounts(u) {
		out = append(out, sharedFolder{Disk: m.Disk, Path: m.Path, Name: m.Name, Access: m.Access.String(), IsDir: m.IsDir,
			From: m.Group, Owner: m.Owner, SharedBy: m.SharedBy, Hidden: m.Hidden})
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	writeJSON(w, http.StatusOK, out)
}

// sharedRename renames one of the person's shared folders at their top
// level, takes it off or puts it back, for them only.
func (s *Server) sharedRename(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req struct {
		Disk   string  `json:"disk"`
		Path   string  `json:"path"`
		Name   *string `json:"name"`
		Hidden *bool   `json:"hidden"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.renameMount(r.Context(), u, req.Disk, req.Path, req.Name, req.Hidden); err != nil {
		var bad errBadRequest
		if errors.As(err, &bad) {
			fail(w, http.StatusConflict, bad.Error())
			return
		}
		failErr(w, err)
		return
	}
	s.audit(r, "shared_folder_changed", req.Disk, cleanRel(req.Path), map[string]any{"name": req.Name, "hidden": req.Hidden})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
