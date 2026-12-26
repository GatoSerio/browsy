package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// The Nextcloud apps see the person's top level (toplevel.go): their own
// files, the disks they can open whole and their shared folders. So a
// top-level name that is not a disk or a space is a shared folder, or else
// the same name in their home folder ("My files"): /Photos/a.jpg is My
// files/Photos/a.jpg, where auto upload puts it. A disk wins a clash of
// names. Without home folders, only the disks and shared folders are there.

// ncAlias maps an app path ("/Photos/a.jpg") to Browsy's ("/homes/paulo/Photos/a.jpg").
func (s *Server) ncAlias(u *auth.User, name string) string {
	first, rest := splitDav(name)
	if first == "" || s.isDiskName(first) {
		return name
	}
	if m := s.mountNamed(u, first); m != nil {
		return "/" + path.Join(m.Disk, m.Path, rest)
	}
	hd, hp, ok := s.home(u)
	if !ok || !s.homeReady(u) {
		return name
	}
	return "/" + path.Join(hd, hp, first, rest)
}

// ncSplit is splitDav for an app path.
func (s *Server) ncSplit(u *auth.User, name string) (disk, rel string) {
	return splitDav(s.ncAlias(u, name))
}

// ncTopMount is the shared folder an app path names exactly ("/Photos"), or nil.
func (s *Server) ncTopMount(u *auth.User, name string) *mount {
	first, rest := splitDav(name)
	if first == "" || rest != "" || s.isDiskName(first) {
		return nil
	}
	return s.mountNamed(u, first)
}

// isDiskName reports whether a top-level name is a disk or a space,
// connected or not, visible to this user or not.
func (s *Server) isDiskName(name string) bool {
	if fsx.ValidName(name) != nil || disks.IsSpacesDir(s.Cfg.DisksRoot, name) {
		return fsx.ValidName(name) == nil // the spaces folder itself counts as taken
	}
	_, err := os.Lstat(disks.Dir(s.Cfg.DisksRoot, name))
	return err == nil
}

// homeReady reports whether the user's home folder exists and can be used.
func (s *Server) homeReady(u *auth.User) bool {
	hd, hp, ok := s.home(u)
	if !ok {
		return false
	}
	f := &davFS{s: s, u: u}
	_, _, abs, err := f.resolve("/"+path.Join(hd, hp), Read, false)
	if err != nil {
		return false
	}
	fi, err := os.Stat(abs)
	return err == nil && fi.IsDir()
}

// homeEntries lists the home folder for the apps' top level, without names
// that a disk or space already takes and without Browsy's own folders.
func (f *davFS) homeEntries() []os.FileInfo {
	var out []os.FileInfo
	for _, n := range f.s.homeNames(f.u) {
		if f.s.isDiskName(n) || f.s.mountNamed(f.u, n) != nil {
			continue
		}
		fi, err := f.Stat(context.Background(), "/"+n) // through the alias: follows links the way the folder itself would
		if err != nil {
			continue
		}
		out = append(out, renamed{fi, n})
	}
	return out
}

// mountEntries lists the shared folders for the apps' top level.
func (f *davFS) mountEntries() []os.FileInfo {
	var out []os.FileInfo
	for _, m := range f.s.mounts(f.u) {
		if m.Hidden {
			continue
		}
		if fi, err := f.Stat(context.Background(), "/"+m.Name); err == nil {
			out = append(out, renamed{fi, m.Name})
		}
	}
	return out
}

// ncMountRequest answers what the apps do to a shared folder itself, at the
// top level, and to nothing else (false: go on as usual). Deleting it takes
// it off the person's top level and moving it there renames it, for them
// only: the folder and everyone else's view of it stay as they are. It
// can't be moved into a folder, and nothing can be moved or copied over it.
func (s *Server) ncMountRequest(w http.ResponseWriter, r *http.Request, u *auth.User, prefix, src string) bool {
	dst := ""
	if r.Method == "MOVE" || r.Method == "COPY" {
		if d, err := url.Parse(r.Header.Get("Destination")); err == nil {
			dst = davTarget(prefix, d.Path)
		}
	}
	m := s.ncTopMount(u, src)
	if dm := s.ncTopMount(u, dst); dm != nil && (m == nil || dm.Disk != m.Disk || dm.Path != m.Path) {
		http.Error(w, "a shared folder has that name", http.StatusForbidden)
		return true
	}
	if m == nil {
		return false
	}
	switch r.Method {
	case "DELETE":
		hide := true
		if err := s.renameMount(r.Context(), u, m.Disk, m.Path, nil, &hide); err != nil {
			failErr(w, err)
			return true
		}
		s.audit(r, "shared_folder_hidden", m.Disk, m.Path, map[string]string{"by": "nextcloud app"})
		w.WriteHeader(http.StatusNoContent)
		return true
	case "MOVE":
		first, rest := splitDav(dst)
		if first == "" || rest != "" {
			http.Error(w, "a shared folder stays at the top level: rename it there", http.StatusForbidden)
			return true
		}
		if err := s.renameMount(r.Context(), u, m.Disk, m.Path, &first, nil); err != nil {
			var bad errBadRequest
			if errors.As(err, &bad) {
				http.Error(w, bad.Error(), http.StatusForbidden)
			} else {
				failErr(w, err)
			}
			return true
		}
		s.audit(r, "shared_folder_renamed", m.Disk, m.Path, map[string]string{"name": first, "by": "nextcloud app"})
		w.WriteHeader(http.StatusCreated)
		return true
	}
	return false
}
