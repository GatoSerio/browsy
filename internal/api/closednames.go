package api

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/fsx"
	"golang.org/x/sys/unix"
)

// Names closed deeper down. An admin can close a path to someone (access
// "none", or read-only) before anything is there. checkNewName and
// uniqueOpenName keep them from putting something at such a name; a copy,
// move or extraction puts a whole tree in place, so every path in it is
// checked too. The check looks only at the person's grants and at what is
// being put in place, never at what is already at the destination, so the
// answer is the same whether something is hidden there or not.

// closedBelow lists the paths strictly inside disk/top that are closed to
// the user (they may not write there), relative to top. Grants named in
// another case count too, for case-insensitive disks. Empty for admins and
// in the user's own home (always theirs), and in the usual case of no
// grant below top. Only the user's grants are read, once.
func (s *Server) closedBelow(u *auth.User, disk, top string) []string {
	p := s.permsFor(u)
	if p.admin {
		return nil
	}
	top = cleanRel(top)
	var ts []string
	if top != "" {
		ts = strings.Split(top, "/")
	}
	var out []string
	for _, g := range p.grants {
		if g.disk != disk || g.path == "" {
			continue
		}
		gs := strings.Split(g.path, "/")
		if len(gs) <= len(ts) || !segsPrefix(ts, gs) {
			continue
		}
		if s.accessAt(u, disk, g.path) >= Write {
			continue
		}
		out = append(out, strings.Join(gs[len(ts):], "/"))
	}
	return out
}

// segsPrefix: the path segments pre start segs (in any case).
func segsPrefix(pre, segs []string) bool {
	if len(pre) > len(segs) {
		return false
	}
	for i := range pre {
		if !strings.EqualFold(pre[i], segs[i]) {
			return false
		}
	}
	return true
}

// closedHit: rel (relative to the top closedBelow was asked about) is at
// or inside one of the closed paths.
func closedHit(closed []string, rel string) bool {
	rel = cleanRel(rel)
	if rel == "" || len(closed) == 0 {
		return false
	}
	rs := strings.Split(rel, "/")
	for _, c := range closed {
		if segsPrefix(strings.Split(c, "/"), rs) {
			return true
		}
	}
	return false
}

// closedAhead: rel is a folder on the way to one of the closed paths (what
// is below it may still land on one).
func closedAhead(closed []string, rel string) bool {
	rel = cleanRel(rel)
	if rel == "" {
		return len(closed) > 0
	}
	rs := strings.Split(rel, "/")
	for _, c := range closed {
		if cs := strings.Split(c, "/"); len(cs) > len(rs) && segsPrefix(rs, cs) {
			return true
		}
	}
	return false
}

// treeLandsClosed: something inside the tree at src (a folder, or a
// file: nothing inside), put in place at disk/top, would land on a path
// closed to the user. The walk only goes down folders on the way to a
// closed path.
func (s *Server) treeLandsClosed(u *auth.User, src, disk, top string) bool {
	closed := s.closedBelow(u, disk, top)
	if len(closed) == 0 {
		return false
	}
	hit := false
	filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if p == src || err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if closedHit(closed, rel) {
			hit = true
			return filepath.SkipAll
		}
		if d.IsDir() && !closedAhead(closed, rel) {
			return filepath.SkipDir
		}
		return nil
	})
	return hit
}

// landsRefuser is the refuse func for fsx.CopyTreeChecked when copying a
// tree to disk/top: errClosedName for an entry landing on a closed path.
// nil when nothing below top is closed.
func (s *Server) landsRefuser(u *auth.User, disk, top string) func(string) error {
	closed := s.closedBelow(u, disk, top)
	if len(closed) == 0 {
		return nil
	}
	return func(rel string) error {
		if closedHit(closed, rel) {
			return errClosedName
		}
		return nil
	}
}

// renameChecked renames src to dst (disk/top, on the disk at root) so that
// nothing in the tree lands on a path closed to the user, even what was
// added to it after the check before. A folder goes first to a staging
// folder on the same disk that nobody can reach, is checked there, and
// only then moves to dst (never replacing what is there); refused, it goes
// back to src.
func (s *Server) renameChecked(u *auth.User, root, src, dst, disk, top string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() || len(s.closedBelow(u, disk, top)) == 0 {
		return os.Rename(src, dst)
	}
	tmp := filepath.Join(root, fsx.TmpDir)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	stage := filepath.Join(tmp, "rename-"+randomID())
	if err := os.Rename(src, stage); err != nil {
		return err
	}
	putBack := func() {
		if err := os.Rename(stage, src); err != nil {
			// Something took its old name meanwhile: it stays in the
			// staging folder, out of everyone's reach, rather than land
			// on the closed path.
			slog.Error("couldn't put a folder back after a refused rename; it is kept aside", "folder", src, "kept at", stage, "err", err)
		}
	}
	if s.treeLandsClosed(u, stage, disk, top) {
		putBack()
		return errClosedName
	}
	if err := renameNoReplace(stage, dst); err != nil {
		putBack()
		return err
	}
	return nil
}

// renameNoReplace renames src to dst unless something is at dst.
func renameNoReplace(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP) {
		// The filesystem can't (some FUSE ones): check, then rename.
		if _, lerr := os.Lstat(dst); lerr == nil {
			return fs.ErrExist
		}
		return os.Rename(src, dst)
	}
	if errors.Is(err, unix.EEXIST) {
		return fs.ErrExist
	}
	return err
}

// checkTreeLands answers the request with errClosedName (as checkNewName
// does) when the tree at src can't be put at disk/top.
func (s *Server) checkTreeLands(w http.ResponseWriter, r *http.Request, src, disk, top string) bool {
	if s.treeLandsClosed(userFrom(r), src, disk, top) {
		fail(w, http.StatusForbidden, errClosedName.Error())
		return false
	}
	return true
}
