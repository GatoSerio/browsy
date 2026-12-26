package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

type Access int

const (
	NoAccess Access = iota
	Read
	Write
)

func parseAccess(s string) Access {
	switch s {
	case "read":
		return Read
	case "write":
		return Write
	}
	return NoAccess
}

func (a Access) String() string {
	return [...]string{"none", "read", "write"}[a]
}

// syncDisks records the folders under the disks root as they are now.
func (s *Server) syncDisks() error {
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		return err
	}
	return s.rememberDisks(list)
}

// rememberDisks records every folder under the disks root in the disks
// table, so permissions can refer to it, with the type of the mounted ones,
// and fills in the last known type of unmounted ones (an unplugged USB disk
// keeps its icon). The list is asked for all the time: it writes only what
// is new.
func (s *Server) rememberDisks(list []disks.Disk) error {
	rows, err := s.DB.Query(`SELECT name, coalesce(type, '') FROM disks`)
	if err != nil {
		return err
	}
	defer rows.Close()
	known := map[string]string{}
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			return err
		}
		known[name] = typ
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range list {
		d := &list[i]
		typ, ok := known[d.Name]
		if !ok {
			if _, err := s.DB.Exec(`INSERT OR IGNORE INTO disks(name) VALUES (?)`, d.Name); err != nil {
				return err
			}
		}
		if d.Mounted && d.Type != "" {
			if d.Type != typ {
				s.DB.Exec(`UPDATE disks SET type = ? WHERE name = ?`, d.Type, d.Name)
			}
			continue
		}
		if d.Type = typ; typ == "" {
			d.Type = disks.TypeUSB // never seen mounted: most likely an unplugged disk
		}
	}
	return nil
}

// accessTo is what the user may do at the top of the disk, capped at read
// while the disk is mounted read-only (writes would fail anyway). Folders
// inside may allow more or less: see accessAt.
func (s *Server) accessTo(u *auth.User, disk string) Access {
	return s.accessAt(u, disk, "")
}

// wholeDisk is the access to the entire disk, every folder included: what
// features over a whole disk (duplicates, similar images, usage) need.
func (s *Server) wholeDisk(u *auth.User, disk string) Access {
	return s.treeAccess(u, disk, "")
}

type roEntry struct {
	ro bool
	at time.Time
}

// diskReadOnly reports whether the disk is mounted read-only. It is asked
// on every request, so the answer is kept for a couple of seconds.
func (s *Server) diskReadOnly(disk string) bool {
	if v, ok := s.readOnly.Load(disk); ok && time.Since(v.(roEntry).at) < 2*time.Second {
		return v.(roEntry).ro
	}
	p := disks.Dir(s.Cfg.DisksRoot, disk)
	ro := fsx.ValidName(disk) == nil && disks.IsMountPoint(p) && disks.ReadOnly(p)
	s.readOnly.Store(disk, roEntry{ro, time.Now()})
	return ro
}

// grantedAccess is the access given to the user at a path, before the
// read-only mount cap (admins: everything).
func (s *Server) grantedAccess(u *auth.User, disk, rel string) Access {
	return s.permsFor(u).At(disk, rel)
}

type diskView struct {
	disks.Disk
	Access  string         `json:"access"`            // at the top of the disk: none if only some folders
	Partial bool           `json:"partial,omitempty"` // only some folders are open to the user
	Top     bool           `json:"top"`               // listed at the user's top level (toplevel.go)
	Health  *healthSummary `json:"health,omitempty"`
}

func (s *Server) listDisks(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err == nil {
		err = s.rememberDisks(list)
	}
	if err != nil {
		failErr(w, err)
		return
	}
	s.ensureHome(u)
	p := s.permsFor(u)
	out := []diskView{}
	reports := s.Health.Latest()
	for _, d := range list {
		if !p.Visible(d.Name) {
			continue
		}
		a := p.At(d.Name, "")
		if !u.IsAdmin() {
			d.Source = "" // paths on the server are for admins
		}
		if a == Write && d.ReadOnly {
			a = Read
		}
		v := diskView{Disk: d, Access: a.String(), Partial: p.At(d.Name, "") < Read, Top: s.topDisk(u, p, d.Name)}
		if rep, ok := reports[d.Name]; ok {
			v.Health = summarize(rep)
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

var errOffline = errors.New("disk is not mounted")

// diskRoot checks that the user may use the top of the disk with the needed
// access and that it is mounted, and returns its root folder.
func (s *Server) diskRoot(w http.ResponseWriter, r *http.Request, disk string, need Access) (string, bool) {
	root, ok := s.diskBase(w, r, disk)
	if !ok {
		return "", false
	}
	return root, s.checkAccess(w, r, disk, "", need)
}

// checkAccess answers 404/403 unless the user has the needed access at rel.
func (s *Server) checkAccess(w http.ResponseWriter, r *http.Request, disk, rel string, need Access) bool {
	u := userFrom(r)
	have := s.accessAt(u, disk, rel)
	if have >= need {
		return true
	}
	if have == NoAccess {
		if s.permsFor(u).Traversable(disk, rel) {
			fail(w, http.StatusForbidden, "you can only open some folders here")
		} else {
			fail(w, http.StatusNotFound, "not found")
		}
		return false
	}
	if s.grantedAccess(u, disk, rel) >= need {
		fail(w, http.StatusForbidden, "this disk is mounted read-only")
		return false
	}
	fail(w, http.StatusForbidden, "you have read-only access here")
	return false
}

// checkTree is checkAccess for a path and everything inside it.
func (s *Server) checkTree(w http.ResponseWriter, r *http.Request, disk, rel string, need Access) bool {
	if !s.checkAccess(w, r, disk, rel, need) {
		return false
	}
	if s.treeAccess(userFrom(r), disk, rel) < need {
		fail(w, http.StatusForbidden, "it holds folders you can't "+map[Access]string{Read: "open", Write: "change"}[need])
		return false
	}
	return true
}

// diskBase checks that the disk exists, is mounted and that the user sees
// it (somewhere), and returns its root folder. Callers check the access at
// the paths they touch.
func (s *Server) diskBase(w http.ResponseWriter, r *http.Request, disk string) (string, bool) {
	if fsx.ValidName(disk) != nil || disks.IsSpacesDir(s.Cfg.DisksRoot, disk) {
		fail(w, http.StatusBadRequest, "invalid disk")
		return "", false
	}
	if !s.permsFor(userFrom(r)).Visible(disk) {
		fail(w, http.StatusNotFound, "no such disk")
		return "", false
	}
	root := disks.Dir(s.Cfg.DisksRoot, disk)
	if _, err := os.Stat(root); err != nil {
		fail(w, http.StatusNotFound, "no such disk")
		return "", false
	}
	if s.Cfg.RequireMount && !disks.IsMountPoint(root) {
		fail(w, http.StatusServiceUnavailable, errOffline.Error())
		return "", false
	}
	s.checkInternal(root)
	return root, true
}

// checkInternal runs fsx.FixInternal on a disk at most once a minute.
func (s *Server) checkInternal(root string) {
	now := time.Now().Unix()
	if last, ok := s.internalChecked.Load(root); ok && now-last.(int64) < 60 {
		return
	}
	s.internalChecked.Store(root, now)
	fsx.FixInternal(root)
}

// resolve maps a disk-relative path to an absolute one after all checks:
// the user needs the access both at the path asked for and at the real path
// it leads to (a symlink can't lead into a folder they may not open).
func (s *Server) resolve(w http.ResponseWriter, r *http.Request, disk, rel string, need Access) (root, abs string, ok bool) {
	return s.resolveTo(w, r, disk, rel, need, false)
}

// resolveTo is resolve; with traverse, a folder the user may only pass
// through (to reach a folder inside) is accepted for listing.
func (s *Server) resolveTo(w http.ResponseWriter, r *http.Request, disk, rel string, need Access, traverse bool) (root, abs string, ok bool) {
	root, ok = s.diskBase(w, r, disk)
	if !ok {
		return "", "", false
	}
	check := func(p string) bool {
		if traverse && s.permsFor(userFrom(r)).Traversable(disk, p) {
			return true
		}
		return s.checkAccess(w, r, disk, p, need)
	}
	if !check(rel) {
		return "", "", false
	}
	if fsx.IsInternal(rel) {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	abs, err := fsx.Resolve(root, rel)
	if err != nil {
		if errors.Is(err, fsx.ErrOutsideRoot) {
			fail(w, http.StatusBadRequest, "invalid path")
		} else {
			failErr(w, err)
		}
		return "", "", false
	}
	// A symlink could still lead into an internal folder; check the real path too.
	real := relTo(root, abs)
	if fsx.IsInternal(real) {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	if real != cleanRel(rel) && !check(real) {
		return "", "", false
	}
	return root, abs, true
}

// relTo returns abs relative to root, with forward slashes and no leading slash.
func relTo(root, abs string) string { return relIn(realRoot(root), abs) }

// realRoot is root with symlinks resolved. For many paths (a walk), get it
// once and use relIn: resolving looks at every folder on the way.
func realRoot(root string) string {
	if real, err := filepath.EvalSymlinks(root); err == nil {
		return real
	}
	return root
}

// relIn is relTo for a root from realRoot.
func relIn(real, abs string) string {
	rel, err := filepath.Rel(real, abs)
	if err != nil || rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}
