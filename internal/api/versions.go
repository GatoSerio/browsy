package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// File versions: when a save replaces a file (the editor, the network
// drive, the Nextcloud and sync apps), the old file is kept in
// <disk>/.browsy-versions/<id>. It is a hard link to the old file, so
// keeping it copies nothing; on disks without hard links (exFAT, FAT)
// small files are copied and big ones aren't kept. Each file keeps its last
// versionsPerFile versions for versionMaxAge.
const (
	versionsPerFile = 20
	versionMaxAge   = 30 * 24 * time.Hour
	versionMaxSize  = 1 << 30  // bigger files aren't versioned
	versionCopyMax  = 64 << 20 // without hard links, only files this small are copied
)

type fileVersion struct {
	ID      string    `json:"id"`
	Size    int64     `json:"size"`
	MTime   time.Time `json:"mtime"`
	Created time.Time `json:"created"`
	By      string    `json:"by,omitempty"`
}

func (s *Server) versionsDir(disk string) string {
	return filepath.Join(disks.Dir(s.Cfg.DisksRoot, disk), fsx.VersionsDir)
}

// keepVersion keeps the file at abs (about to be replaced) as a version.
// The returned func drops that version again, for when the replacement fails.
func (s *Server) keepVersion(userID int64, disk, abs string) (undo func()) {
	undo = func() {}
	info, err := os.Lstat(abs)
	if err != nil || !info.Mode().IsRegular() || info.Size() > versionMaxSize {
		return
	}
	rel := relTo(disks.Dir(s.Cfg.DisksRoot, disk), abs)
	if rel == "" || fsx.IsInternal(rel) {
		return
	}
	dir := s.versionsDir(disk)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	id := randomID()
	dst := filepath.Join(dir, id)
	if err := os.Link(abs, dst); err != nil {
		if info.Size() > versionCopyMax || copyFile(abs, dst) != nil {
			os.Remove(dst)
			return
		}
	}
	var uid any
	if userID > 0 {
		uid = userID
	}
	if _, err := s.DB.Exec(`INSERT INTO versions(id, disk, path, size, mtime, created_at, user_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, disk, rel, info.Size(), info.ModTime().Unix(), time.Now().Unix(), uid); err != nil {
		os.Remove(dst)
		return
	}
	s.pruneVersions(`SELECT id, disk FROM versions WHERE disk = ? AND path = ? ORDER BY created_at DESC, rowid DESC LIMIT -1 OFFSET ?`, disk, rel, versionsPerFile)
	return func() { s.dropVersion(disk, id) }
}

// Versions belong to a file: they go to the trash with it (keyed by its
// place in the trash, which no one can open), come back when it is restored,
// and are deleted when it is deleted for good.

// trashVersionsPath is where the versions of a trashed item are kept.
func trashVersionsPath(id, name string) string {
	return path.Join(fsx.TrashDir, id, name)
}

// moveVersions re-keys the versions of disk/from (and of what is inside) to disk/to.
func (s *Server) moveVersions(disk, from, to string) {
	if from == "" || from == to {
		return
	}
	under, args := db.Under("path", from)
	s.DB.Exec(`UPDATE versions SET path = ? || substr(path, ?) WHERE disk = ? AND `+under,
		append([]any{to, utf8.RuneCountInString(from) + 1, disk}, args...)...)
}

// dropVersionsUnder deletes the versions of disk/rel and of what is inside it.
func (s *Server) dropVersionsUnder(disk, rel string) {
	if rel == "" {
		return
	}
	under, args := db.Under("path", rel)
	s.pruneVersions(`SELECT id, disk FROM versions WHERE disk = ? AND `+under, append([]any{disk}, args...)...)
}

// fileThere: disk/rel is a file now. Versions are shown only for a file
// that is there, so they never show for something else put there later.
func (s *Server) fileThere(disk, rel string) bool {
	fi, err := os.Lstat(filepath.Join(disks.Dir(s.Cfg.DisksRoot, disk), filepath.FromSlash(rel)))
	return err == nil && fi.Mode().IsRegular()
}

func (s *Server) dropVersion(disk, id string) {
	os.Remove(filepath.Join(s.versionsDir(disk), id))
	s.DB.Exec(`DELETE FROM versions WHERE id = ?`, id)
}

func (s *Server) pruneVersions(query string, args ...any) int {
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return 0
	}
	type v struct{ id, disk string }
	var drop []v
	for rows.Next() {
		var x v
		if rows.Scan(&x.id, &x.disk) == nil {
			drop = append(drop, x)
		}
	}
	rows.Close()
	for _, x := range drop {
		// A disk that is unplugged keeps its versions until it is back.
		if _, err := os.Stat(filepath.Join(disks.Dir(s.Cfg.DisksRoot, x.disk), fsx.VersionsDir)); err != nil {
			continue
		}
		s.dropVersion(x.disk, x.id)
	}
	return len(drop)
}

// runVersionCleanup drops versions older than versionMaxAge, hourly.
func (s *Server) runVersionCleanup(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if n := s.pruneVersions(`SELECT id, disk FROM versions WHERE created_at < ?`, time.Now().Add(-versionMaxAge).Unix()); n > 0 {
			slog.Info("versions: old versions dropped", "count", n)
		}
		if n := s.dropOrphanVersions(); n > 0 {
			slog.Info("versions: versions of deleted files dropped", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// dropOrphanVersions deletes the versions of files that are gone: deleted
// outside Browsy, or before versions went to the trash with their file.
// Left in place they would show again for a new file of the same name,
// perhaps made by someone the old file was never shared with. Versions in
// the trash wait for their item; unplugged disks keep theirs (pruneVersions).
func (s *Server) dropOrphanVersions() int {
	rows, err := s.DB.Query(`SELECT DISTINCT disk, path FROM versions`)
	if err != nil {
		return 0
	}
	type place struct{ disk, path string }
	var gone []place
	for rows.Next() {
		var p place
		if rows.Scan(&p.disk, &p.path) != nil {
			continue
		}
		if p.path == fsx.TrashDir || strings.HasPrefix(p.path, fsx.TrashDir+"/") {
			continue
		}
		if _, err := os.Stat(s.versionsDir(p.disk)); err != nil {
			continue // disk not there now: nothing can be told about its files
		}
		if !s.fileThere(p.disk, p.path) {
			gone = append(gone, p)
		}
	}
	rows.Close()
	n := 0
	for _, p := range gone {
		n += s.pruneVersions(`SELECT id, disk FROM versions WHERE disk = ? AND path = ?`, p.disk, p.path)
	}
	return n
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ---- API ----

func (s *Server) versionsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	root, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	disk, rel := q.Get("disk"), relTo(root, abs)
	if !s.fileThere(disk, rel) {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	out, err := s.fileVersions(r.Context(), disk, rel)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// version finds a version of the file at disk/rel (which must be there).
func (s *Server) version(disk, rel, id string) (string, bool) {
	if !s.fileThere(disk, rel) {
		return "", false
	}
	var got string
	err := s.DB.QueryRow(`SELECT id FROM versions WHERE id = ? AND disk = ? AND path = ?`, id, disk, rel).Scan(&got)
	if err != nil || got == "" || strings.ContainsAny(got, `/\`) {
		return "", false
	}
	return filepath.Join(s.versionsDir(disk), got), true
}

func (s *Server) versionRaw(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	root, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	rel := relTo(root, abs)
	file, ok := s.version(q.Get("disk"), rel, q.Get("id"))
	if !ok {
		fail(w, http.StatusNotFound, "no such version")
		return
	}
	serveFileAs(w, r, file, path.Base(rel), q.Get("download") == "1")
}

// versionRestore puts a version back. The current file becomes a version
// itself, so restoring can be undone.
func (s *Server) versionRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk string `json:"disk"`
		Path string `json:"path"`
		ID   string `json:"id"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	root, abs, ok := s.resolve(w, r, req.Disk, req.Path, Write)
	if !ok {
		return
	}
	if err := s.restoreVersion(r, userFrom(r), req.Disk, root, abs, req.ID); err != nil {
		switch {
		case errors.Is(err, errNoVersion):
			fail(w, http.StatusNotFound, "no such version")
		case errors.Is(err, errFolderThere):
			fail(w, http.StatusConflict, "a folder has that name now")
		default:
			failErr(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var (
	errNoVersion   = errors.New("no such version")
	errFolderThere = errors.New("a folder has that name now")
)

// restoreVersion puts version id back at abs (disk/rel). The current file
// becomes a version itself, so restoring can be undone. Access is checked
// by the caller.
func (s *Server) restoreVersion(r *http.Request, u *auth.User, disk, root, abs, id string) error {
	rel := relTo(root, abs)
	if info, err := os.Stat(abs); err == nil && info.IsDir() {
		return errFolderThere
	}
	file, ok := s.version(disk, rel, id)
	if !ok {
		return errNoVersion
	}
	if fi, err := os.Stat(file); err == nil {
		if err := s.checkQuota(r.Context(), u, disk, rel, fi.Size()); err != nil {
			return err
		}
	}
	var mtime int64
	s.DB.QueryRow(`SELECT mtime FROM versions WHERE id = ?`, id).Scan(&mtime)
	// A copy, not a link: the version must not change if the restored file
	// is later edited in place (by Samba, say).
	tmpDir := filepath.Join(root, fsx.TmpDir)
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(tmpDir, "restore-"+randomID())
	if err := copyFile(file, tmp); err != nil {
		os.Remove(tmp)
		return err
	}
	os.Chmod(tmp, 0o644)
	if mtime > 0 {
		os.Chtimes(tmp, time.Unix(mtime, 0), time.Unix(mtime, 0))
	}
	unlock := lockPath(abs)
	undo := s.keepVersion(u.ID, disk, abs)
	err := os.Rename(tmp, abs)
	unlock()
	if err != nil {
		undo()
		os.Remove(tmp)
		return err
	}
	s.audit(r, "version_restore", disk, rel, map[string]string{"version": id})
	s.addRecent(u, disk, rel, "edited")
	s.changed(disk, path.Dir("/" + rel)[1:])
	return nil
}

// fileVersions lists the kept versions of disk/rel, newest first.
func (s *Server) fileVersions(ctx context.Context, disk, rel string) ([]fileVersion, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT v.id, v.size, v.mtime, v.created_at, COALESCE(u.username, '')
		FROM versions v LEFT JOIN users u ON u.id = v.user_id
		WHERE v.disk = ? AND v.path = ? ORDER BY v.created_at DESC, v.rowid DESC`, disk, rel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []fileVersion{}
	for rows.Next() {
		var v fileVersion
		var mt, ct int64
		if rows.Scan(&v.ID, &v.Size, &mt, &ct, &v.By) != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(s.versionsDir(disk), v.ID)); err != nil {
			continue
		}
		v.MTime, v.Created = time.Unix(mt, 0).UTC(), time.Unix(ct, 0).UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}
