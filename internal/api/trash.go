package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/jobs"
)

func randomID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// moveToTrash moves dirRel/name into <disk>/.browsy-trash/<id>/name. It is a
// rename, so it is instant even for large folders. It returns the trash ID.
func (s *Server) moveToTrash(ctx context.Context, userID int64, disk, root, dirRel, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Once begun it is finished, also if the browser closes or the job is
	// stopped: what is moved but isn't in the table would be in no list.
	ctx = context.WithoutCancel(ctx)
	dirAbs, err := fsx.Resolve(root, dirRel)
	if err != nil {
		return "", err
	}
	src := filepath.Join(dirAbs, name)
	info, err := os.Lstat(src)
	if err != nil {
		return "", err
	}
	id := randomID()
	holder := filepath.Join(root, fsx.TrashDir, id)
	if err := os.MkdirAll(holder, 0o700); err != nil {
		return "", err
	}
	if err := os.Rename(src, filepath.Join(holder, name)); err != nil {
		os.Remove(holder)
		return "", err
	}
	size := int64(0)
	if !info.IsDir() {
		size = info.Size()
	} else if _, _, _, limited := s.quotaOwner(ctx, disk, dirRel+"/"+name); limited {
		size = dirBytes(filepath.Join(holder, name)) // it still counts toward its owner's space limit
	}
	s.wroteQuota(disk, dirRel+"/"+name, -size) // out of the folder, into the trash (counted from the table)
	_, err = s.DB.ExecContext(ctx, `INSERT INTO trash(id, disk, original_path, name, is_dir, size, deleted_by) VALUES (?,?,?,?,?,?,?)`,
		id, disk, path.Join(dirRel, name), name, info.IsDir(), size, userID)
	if err != nil {
		if os.Rename(filepath.Join(holder, name), src) == nil {
			os.Remove(holder)
			s.wroteQuota(disk, dirRel+"/"+name, size)
		}
		return "", err
	}
	s.moveVersions(disk, path.Join(dirRel, name), trashVersionsPath(id, name)) // its old versions go with it
	return id, nil
}

// deleteToTrash is moveToTrash for a delete: share links and upload requests to the item, or to
// anything inside it, end with it. Otherwise a link would show whatever is
// later put at the same path. (Replacing a file keeps its links.)
func (s *Server) deleteToTrash(ctx context.Context, userID int64, disk, root, dirRel, name string) (string, error) {
	id, err := s.moveToTrash(ctx, userID, disk, root, dirRel, name)
	if err != nil {
		return "", err
	}
	ctx = context.WithoutCancel(ctx)
	under, args := db.Under("path", path.Join(dirRel, name))
	s.DB.ExecContext(ctx, `UPDATE shares SET revoked = 1 WHERE revoked = 0 AND disk = ? AND `+under, append([]any{disk}, args...)...)
	s.DB.ExecContext(ctx, `UPDATE upload_requests SET revoked = 1 WHERE revoked = 0 AND disk = ? AND `+under, append([]any{disk}, args...)...)
	return id, nil
}

type trashItem struct {
	ID           string    `json:"id"`
	Disk         string    `json:"disk"`
	OriginalPath string    `json:"originalPath"`
	Name         string    `json:"name"`
	IsDir        bool      `json:"isDir"`
	Size         int64     `json:"size"`
	DeletedBy    string    `json:"deletedBy"`
	DeletedAt    time.Time `json:"deletedAt"`

	deletedByID int64
}

// trashItems returns the trash entries on disks the user can write to.
// Entries on a disk that is not there now (unmounted) are left out: they
// can be neither restored nor deleted, and would stop emptying the trash.
// They come back when the disk does. What was deleted in a home folder is
// only for its owner and whoever deleted it, not for people the folder is
// shared with later.
func (s *Server) trashItems(r *http.Request, ids []string) ([]trashItem, error) {
	u := userFrom(r)
	rows, err := s.DB.QueryContext(r.Context(), `SELECT t.id, t.disk, t.original_path, t.name, t.is_dir, t.size,
		COALESCE(u.username, ''), t.deleted_at, COALESCE(t.deleted_by, 0) FROM trash t LEFT JOIN users u ON u.id = t.deleted_by ORDER BY t.deleted_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	out := []trashItem{}
	online := map[string]bool{}
	owners := map[string]int64{} // home folder → its owner's ID; -1: not a home
	for rows.Next() {
		var t trashItem
		if err := rows.Scan(&t.ID, &t.Disk, &t.OriginalPath, &t.Name, &t.IsDir, &t.Size, &t.DeletedBy, &t.DeletedAt, &t.deletedByID); err != nil {
			return nil, err
		}
		if ids != nil && !want[t.ID] {
			continue
		}
		up, seen := online[t.Disk]
		if !seen {
			up = s.diskOnline(t.Disk)
			online[t.Disk] = up
		}
		if !up {
			continue
		}
		// Trashed items belong to where they were: those who may change that folder see them.
		if s.treeAccess(u, t.Disk, t.OriginalPath) < Write {
			continue
		}
		if !u.IsAdmin() && t.deletedByID != u.ID {
			home := t.Disk + "/" + strings.SplitN(t.OriginalPath, "/", 2)[0]
			o, seen := owners[home]
			if !seen {
				if id, ok := s.homeOwnerID(t.Disk, t.OriginalPath); ok {
					o = id
				} else {
					o = -1 // not in a home folder
				}
				owners[home] = o
			}
			if o != -1 && o != u.ID {
				continue
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// diskOnline says whether a disk's folder is there and, when Browsy
// requires it, mounted.
func (s *Server) diskOnline(disk string) bool {
	root := disks.Dir(s.Cfg.DisksRoot, disk)
	if _, err := os.Stat(root); err != nil {
		return false
	}
	return !s.Cfg.RequireMount || disks.IsMountPoint(root)
}

func (s *Server) trashList(w http.ResponseWriter, r *http.Request) {
	items, err := s.trashItems(r, nil)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) trashRestore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	items, err := s.trashItems(r, req.IDs)
	if err != nil {
		failErr(w, err)
		return
	}
	restored := []string{}
	for _, t := range items {
		root, ok := s.diskBase(w, r, t.Disk)
		if !ok || !s.checkTree(w, r, t.Disk, t.OriginalPath, Write) {
			return
		}
		back, err := s.restoreFromTrash(r, root, t)
		if err != nil {
			failErr(w, err)
			return
		}
		restored = append(restored, back)
	}
	writeJSON(w, http.StatusOK, map[string]any{"restored": restored})
}

// restoreFromTrash puts a trash item back where it was (under a new name if
// that is taken) and returns its path. Access is checked by the caller.
func (s *Server) restoreFromTrash(r *http.Request, root string, t trashItem) (string, error) {
	src := filepath.Join(root, fsx.TrashDir, t.ID, t.Name)
	dirRel := path.Dir(t.OriginalPath)
	if dirRel == "." {
		dirRel = ""
	}
	dirAbs, err := fsx.Resolve(root, dirRel)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dirAbs, 0o755); err != nil { // the folder may have been deleted too
		return "", err
	}
	// Names closed to the person count as taken (see uniqueOpenName).
	name, err := s.uniqueOpenName(userFrom(r), t.Disk, dirRel, dirAbs, t.Name)
	if err != nil {
		return "", err
	}
	// Nor may anything inside land on a name closed to them further down.
	if s.treeLandsClosed(userFrom(r), src, t.Disk, path.Join(dirRel, name)) {
		return "", errClosedName
	}
	if err := os.Rename(src, filepath.Join(dirAbs, name)); err != nil {
		return "", err
	}
	// Back under another name ("sub (1)"): the grants that applied to
	// it come along, or folders closed to someone would open up.
	if name != t.Name {
		s.copyGrants(t.Disk, t.OriginalPath, t.Disk, path.Join(dirRel, name), false, true) // back in the same place
	}
	s.moveVersions(t.Disk, trashVersionsPath(t.ID, t.Name), path.Join(dirRel, name))
	os.Remove(filepath.Join(root, fsx.TrashDir, t.ID))
	if _, err := s.DB.Exec(`DELETE FROM trash WHERE id = ?`, t.ID); err != nil {
		return "", err
	}
	s.wroteQuota(t.Disk, dirRel+"/"+name, t.Size) // back in the folder, out of the trash
	s.audit(r, "restore", t.Disk, path.Join(dirRel, name), nil)
	s.changed(t.Disk, dirRel)
	return path.Join(dirRel, name), nil
}

// purgeTrashItem deletes a trash item for good. Access is checked by the caller.
func (s *Server) purgeTrashItem(root string, t trashItem) error {
	if err := os.RemoveAll(filepath.Join(root, fsx.TrashDir, t.ID)); err != nil {
		return err
	}
	s.dropVersionsUnder(t.Disk, trashVersionsPath(t.ID, t.Name))
	_, err := s.DB.Exec(`DELETE FROM trash WHERE id = ?`, t.ID)
	return err
}

// trashPurge permanently deletes the given trash items, or all of them.
func (s *Server) trashPurge(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
		All bool     `json:"all"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !req.All && len(req.IDs) == 0 {
		fail(w, http.StatusBadRequest, "nothing selected")
		return
	}
	var ids []string
	if !req.All {
		ids = req.IDs
	}
	items, err := s.trashItems(r, ids)
	if err != nil {
		failErr(w, err)
		return
	}
	roots := map[string]string{}
	for _, t := range items {
		if _, ok := roots[t.Disk]; !ok {
			root, ok := s.diskBase(w, r, t.Disk)
			if !ok {
				return
			}
			roots[t.Disk] = root
		}
		if !s.checkTree(w, r, t.Disk, t.OriginalPath, Write) {
			return
		}
	}
	s.audit(r, "trash_purge", "", "", map[string]any{"count": len(items), "all": req.All})
	title := fmt.Sprintf("Permanently delete %d item(s)", len(items))
	job := s.Jobs.Submit(userFrom(r).ID, "purge", title, func(ctx context.Context, j *jobs.Job) error {
		j.SetTotals(int64(len(items)), 0)
		for _, t := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.purgeTrashItem(roots[t.Disk], t); err != nil {
				return err
			}
			j.Add(t.Size, true)
		}
		return nil
	})
	writeJSON(w, http.StatusAccepted, job)
}

// ---- deleting what has been in the trash long enough ----

const trashKeepKey = "trash_keep_days"

type trashSettings struct {
	KeepDays int `json:"keepDays"` // 0: until someone deletes them
}

// trashKeepDays is 0 (delete nothing) unless an admin chose otherwise, and
// also when the setting can't be read.
func (s *Server) trashKeepDays(ctx context.Context) (int, error) {
	var v string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, trashKeepKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	days, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("setting %s: %w", trashKeepKey, err)
	}
	return max(days, 0), nil
}

func (s *Server) trashSettingsGet(w http.ResponseWriter, r *http.Request) {
	days, err := s.trashKeepDays(r.Context())
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, trashSettings{KeepDays: days})
}

func (s *Server) trashSettingsPut(w http.ResponseWriter, r *http.Request) {
	// A pointer: a request without the number must not read as 0.
	var req struct {
		KeepDays *int `json:"keepDays"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.KeepDays == nil || *req.KeepDays < 0 || *req.KeepDays > 3650 {
		fail(w, http.StatusBadRequest, "choose between 0 (never) and 3650 days")
		return
	}
	if _, err := s.DB.ExecContext(r.Context(), `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, trashKeepKey, strconv.Itoa(*req.KeepDays)); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "trash_settings", "", "", map[string]any{"keepDays": *req.KeepDays})
	writeJSON(w, http.StatusOK, trashSettings{KeepDays: *req.KeepDays})
}

// ExpireTrash deletes for good what has been in the trash longer than an
// admin chose; by default nothing. Items on a disk that isn't there now wait
// for it: forgetting them would leave their files behind.
func (s *Server) ExpireTrash(ctx context.Context) {
	days, err := s.trashKeepDays(ctx)
	if err == nil && days > 0 {
		err = s.expireTrash(ctx, days)
	}
	if err != nil && ctx.Err() == nil {
		slog.Error("emptying old trash", "err", err)
	}
}

func (s *Server) expireTrash(ctx context.Context, days int) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, disk, name FROM trash WHERE deleted_at < datetime('now', ?)`, fmt.Sprintf("-%d days", days))
	if err != nil {
		return err
	}
	defer rows.Close()
	var old []trashItem
	for rows.Next() {
		var t trashItem
		if err := rows.Scan(&t.ID, &t.Disk, &t.Name); err != nil {
			return err
		}
		old = append(old, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	count := map[string]int{}
	for _, t := range old {
		if ctx.Err() != nil {
			break
		}
		if !s.diskOnline(t.Disk) { // asked each time: it can be unplugged on the way
			continue
		}
		// One that can't be deleted doesn't keep the others.
		if err := s.purgeTrashItem(disks.Dir(s.Cfg.DisksRoot, t.Disk), t); err != nil {
			slog.Error("emptying old trash", "disk", t.Disk, "item", t.ID, "err", err)
			continue
		}
		count[t.Disk]++
	}
	for disk, n := range count {
		s.auditAs(nil, "trash_expired", disk, "", map[string]any{"count": n, "days": days})
	}
	return nil
}
