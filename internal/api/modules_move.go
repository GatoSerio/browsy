package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/module"
)

func (h moduleHost) Look(ctx context.Context, disk, dir string) error {
	return h.s.Index.RefreshDir(ctx, disk, dir)
}

// root is a disk's folder, if it is there.
func (h moduleHost) root(disk string) (string, error) {
	if fsx.ValidName(disk) != nil || disks.IsSpacesDir(h.s.Cfg.DisksRoot, disk) {
		return "", os.ErrNotExist
	}
	root := disks.Dir(h.s.Cfg.DisksRoot, disk)
	if h.s.Cfg.RequireMount && !disks.IsMountPoint(root) {
		return "", errOffline
	}
	return root, nil
}

func (h moduleHost) Move(r *http.Request, disk, from, toDisk, to string) error {
	s, u := h.s, userFrom(r)
	from, to = cleanRel(from), cleanRel(to)
	if from == "" || to == "" || fsx.IsInternal(from) {
		return os.ErrNotExist
	}
	for _, name := range strings.Split(to, "/") {
		if err := fsx.ValidName(name); err != nil {
			return err
		}
	}
	srcRoot, err := h.root(disk)
	if err != nil {
		return err
	}
	dstRoot, err := h.root(toDisk)
	if err != nil {
		return err
	}

	// The file itself, not through a link.
	src, err := fsx.Resolve(srcRoot, from)
	if err != nil {
		return err
	}
	if relTo(srcRoot, src) != from {
		return errNotPlain
	}
	if s.accessAt(u, disk, from) < Write || s.accessAt(u, disk, parentDir(from)) < Write {
		return fs.ErrPermission
	}
	unlock := lockPath(src)
	defer unlock()
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errNotPlain
	}

	dir, to, had, err := s.placeFor(u, dstRoot, toDisk, to)
	if err != nil {
		return err
	}
	if disk == toDisk && from == to {
		return nil
	}
	if !s.sameOwner(disk, from, toDisk, to) {
		if err := s.checkCopyQuota(r.Context(), u, src, toDisk, to); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := h.moveFile(r.Context(), u, disk, from, srcRoot, src, dstRoot, filepath.Join(dir, path.Base(to)), info); err != nil {
		removeEmpty(dstRoot, parentDir(to), had, nil)
		return err
	}
	s.moveGrants(disk, from, toDisk, to, u.IsAdmin())
	err = s.Index.Moved(r.Context(), disk, from, toDisk, to)
	s.changed(disk, parentDir(from))
	s.changed(toDisk, parentDir(to))
	return err
}

// placeFor is where something can go: to as the disk has it (a folder on the
// way may be a link, or stored in another case), its folder, and the lowest
// one that is there now. Every part must be open to the person.
func (s *Server) placeFor(u *auth.User, root, disk, to string) (dir, at, had string, err error) {
	if dir, err = fsx.Resolve(root, parentDir(to)); err != nil {
		return "", "", "", err
	}
	at = path.Join(relTo(root, dir), path.Base(to))
	if fsx.IsInternal(at) || s.accessAt(u, disk, parentDir(at)) < Write {
		return "", "", "", fs.ErrPermission
	}
	there := func(p string) bool {
		_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
		return !errors.Is(err, fs.ErrNotExist)
	}
	for p := at; p != ""; p = parentDir(p) {
		if !there(p) && s.nameClosed(u, disk, p) {
			return "", "", "", errClosedName
		}
	}
	for had = parentDir(at); had != "" && !there(had); {
		had = parentDir(had)
	}
	return dir, at, had, nil
}

func (h moduleHost) moveFile(ctx context.Context, u *auth.User, disk, from, srcRoot, src, dstRoot, dst string, info fs.FileInfo) error {
	// On a disk that ignores case, "a.EPUB" is there when renaming to "a.epub".
	if di, err := os.Lstat(dst); err == nil && strings.EqualFold(src, dst) && os.SameFile(info, di) {
		return os.Rename(src, dst)
	}
	err := renameNoReplace(src, dst)
	if !errors.Is(err, unix.EXDEV) {
		return err
	}
	// Another disk. Copied where nobody sees it half done.
	tmp := filepath.Join(dstRoot, fsx.TmpDir)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return err
	}
	tmp = filepath.Join(tmp, "move-"+randomID())
	defer os.Remove(tmp)
	if err := fsx.CopyEntry(ctx, src, tmp, info, true, func(int64, bool) {}); err != nil {
		return err
	}
	if err := renameNoReplace(tmp, dst); err != nil {
		return err
	}
	if _, err := h.s.moveToTrash(ctx, u.ID, disk, srcRoot, parentDir(from), path.Base(from)); err != nil {
		os.Remove(dst) // the copy just made: the original is still there
		return err
	}
	return nil
}

func (h moduleHost) Save(r *http.Request, disk, p string, was *module.File, src io.Reader, size int64) error {
	s, u := h.s, userFrom(r)
	p = cleanRel(p)
	if p == "" || fsx.IsInternal(p) {
		return os.ErrNotExist
	}
	if err := fsx.ValidName(path.Base(p)); err != nil {
		return err
	}
	root, err := h.root(disk)
	if err != nil {
		return err
	}
	dir, err := fsx.Resolve(root, parentDir(p))
	if err != nil {
		return err
	}
	if relTo(root, dir) != parentDir(p) {
		return errNotPlain
	}
	abs := filepath.Join(dir, path.Base(p))
	if s.accessAt(u, disk, p) < Write || s.accessAt(u, disk, parentDir(p)) < Write {
		return fs.ErrPermission
	}
	if was == nil && s.nameClosed(u, disk, p) {
		return errClosedName
	}
	// was still there, and a plain file: the same as was.
	check := func() (fs.FileMode, error) {
		info, err := os.Lstat(abs)
		switch {
		case was == nil && err == nil:
			return 0, fs.ErrExist
		case was == nil && errors.Is(err, fs.ErrNotExist):
			return 0o644, nil
		case err != nil:
			return 0, err
		case !info.Mode().IsRegular():
			return 0, errNotPlain
		case info.Size() != was.Size || info.ModTime().Unix() != was.MTime:
			return 0, module.ErrChanged
		}
		return info.Mode().Perm(), nil
	}
	unlock := lockPath(abs)
	defer unlock()
	mode, err := check()
	if err != nil {
		return err
	}
	if err := s.checkFileSize(r.Context(), u, size); err != nil {
		return err
	}
	reserved, err := s.reserveQuota(r.Context(), u, disk, p, size)
	if err != nil {
		return err
	}
	kept := int64(0)
	defer func() { reserved(kept) }()

	tmpDir := filepath.Join(root, fsx.TmpDir)
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(tmpDir, "save-"+randomID())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) // renamed by then, unless something failed
	n, err := io.Copy(f, src)
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	os.Chmod(tmp, mode) // best effort: some disks ignore modes
	if was == nil {
		err = renameNoReplace(tmp, abs)
	} else {
		if _, err := check(); err != nil {
			return err
		}
		undo := s.keepVersion(u.ID, disk, abs)
		var there int
		if err := s.DB.QueryRowContext(r.Context(), `SELECT count(*) FROM versions WHERE disk = ? AND path = ? AND size = ? AND mtime = ?`, disk, p, was.Size, was.MTime).Scan(&there); err != nil || there == 0 {
			undo()
			return module.ErrNoVersion
		}
		if err = os.Rename(tmp, abs); err != nil {
			undo()
		}
	}
	if err != nil {
		return err
	}
	kept = size
	if err := s.Index.RefreshDir(r.Context(), disk, parentDir(p)); err != nil {
		slog.Warn("index: refresh", "disk", disk, "path", parentDir(p), "err", err)
	}
	s.changed(disk, parentDir(p))
	return nil
}

func (h moduleHost) Trash(r *http.Request, disk, p string) error {
	s, u := h.s, userFrom(r)
	p = cleanRel(p)
	if p == "" || fsx.IsInternal(p) {
		return os.ErrNotExist
	}
	root, err := h.root(disk)
	if err != nil {
		return err
	}
	abs, err := fsx.Resolve(root, p)
	if err != nil {
		return err
	}
	if relTo(root, abs) != p {
		return errNotPlain
	}
	if s.accessAt(u, disk, p) < Write || s.accessAt(u, disk, parentDir(p)) < Write {
		return fs.ErrPermission
	}
	unlock := lockPath(abs)
	defer unlock()
	if info, err := os.Lstat(abs); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errNotPlain
	}
	if _, err := s.deleteToTrash(r.Context(), u.ID, disk, root, parentDir(p), path.Base(p)); err != nil {
		return err
	}
	// Known at once, so that nobody still finds it in the index.
	if err := s.Index.RefreshDir(r.Context(), disk, parentDir(p)); err != nil {
		slog.Warn("index: refresh", "disk", disk, "path", parentDir(p), "err", err)
	}
	s.changed(disk, parentDir(p))
	return nil
}

// removeEmpty removes dir and the folders above it that are empty, up to
// but not including stop, and none that keep wants.
func removeEmpty(root, dir, stop string, keep func(string) bool) (removed string) {
	for dir != "" && dir != stop && (stop == "" || strings.HasPrefix(dir, stop+"/")) {
		if keep != nil && keep(dir) {
			break
		}
		// Rmdir and not Remove: only ever a folder, and only an empty one.
		if unix.Rmdir(filepath.Join(root, filepath.FromSlash(dir))) != nil {
			break
		}
		removed, dir = dir, parentDir(dir)
	}
	return removed
}

func (h moduleHost) RemoveEmpty(r *http.Request, disk, dir, stop string) {
	s, u := h.s, userFrom(r)
	root, err := h.root(disk)
	if err != nil {
		return
	}
	dir, stop = cleanRel(dir), cleanRel(stop)
	abs, err := fsx.Resolve(root, dir)
	if err != nil || relTo(root, abs) != dir || fsx.IsInternal(dir) {
		return
	}
	removed := removeEmpty(root, dir, stop, func(p string) bool {
		if s.accessAt(u, disk, p) < Write || s.accessAt(u, disk, parentDir(p)) < Write || s.containsHomes(disk, parentDir(p)) {
			return true
		}
		for _, t := range []string{"grants", "shares", "upload_requests", "favorites", "shared_names"} {
			var n int
			if err := s.DB.QueryRowContext(r.Context(), `SELECT count(*) FROM `+t+` WHERE disk = ? AND path = ?`, disk, p).Scan(&n); err != nil || n > 0 {
				return true
			}
		}
		return false
	})
	if removed != "" {
		s.changed(disk, parentDir(removed))
	}
}

// others are the people who can log in and aren't admins.
func (s *Server) others(ctx context.Context) ([]*auth.User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+auth.UserCols+` FROM users u WHERE u.role != 'admin' AND u.disabled = 0 ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var us []*auth.User
	for rows.Next() {
		u := &auth.User{}
		dest, done := auth.UserDest(u)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		done()
		us = append(us, u)
	}
	return us, rows.Err()
}

func (h moduleHost) Readers(ctx context.Context, disk, path string) ([]int64, error) {
	us, err := h.s.others(ctx)
	if err != nil {
		return nil, err
	}
	path = cleanRel(path)
	ids := []int64{}
	for _, u := range us {
		if h.s.accessAt(u, disk, path) > NoAccess {
			ids = append(ids, u.ID)
		}
	}
	return ids, nil
}

func (h moduleHost) Audience(ctx context.Context, disk, dir string) (string, error) {
	dir = cleanRel(dir)
	us, err := h.s.others(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, u := range us {
		if a := h.s.accessAt(u, disk, dir); a > NoAccess {
			fmt.Fprintf(&b, "%d=%d ", u.ID, a)
		}
	}
	// Links to a folder show all that is in it.
	links, err := h.s.DB.QueryContext(ctx, `SELECT id FROM shares WHERE revoked = 0 AND disk = ?
		AND (path IN ('', ?) OR substr(?, 1, length(path) + 1) = path || '/') ORDER BY id`, disk, dir, dir)
	if err != nil {
		return "", err
	}
	defer links.Close()
	for links.Next() {
		var id int64
		if err := links.Scan(&id); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "link%d ", id)
	}
	return b.String(), links.Err()
}
