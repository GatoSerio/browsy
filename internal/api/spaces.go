package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Spaces are folders an admin makes at the top level, beside the disks,
// for a family or a project. They live in one folder the compose file
// mounts (BROWSY_SPACES); each is its own entry with its own access.

// deletedDir holds deleted spaces, inside the spaces folder, for spaceKeep.
const deletedDir = fsx.InternalPrefix + "deleted"

// spaceKeep is how long a deleted space can be brought back by hand.
const spaceKeep = 30 * 24 * time.Hour

type spaceInfo struct {
	Name     string `json:"name"`
	Modified string `json:"modified"`
}

// spacesReady reports whether spaces are on and their folder is there (and
// mounted, unless mounts are not required).
func (s *Server) spacesReady() (string, error) {
	dir := disks.SpacesDir()
	if dir == "" {
		return "", errors.New("spaces are off: set BROWSY_SPACES to a folder under the disks root")
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("the spaces folder %s is missing: mount it in the compose file", s.Cfg.SpacesDisk)
	}
	if s.Cfg.RequireMount && !disks.IsMountPoint(dir) {
		return "", fmt.Errorf("the spaces folder %s is not mounted", s.Cfg.SpacesDisk)
	}
	return dir, nil
}

func (s *Server) spacesList(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"enabled": s.Cfg.SpacesDisk != "", "folder": s.Cfg.SpacesDisk, "spaces": []spaceInfo{}}
	dir, err := s.spacesReady()
	if err != nil {
		out["problem"] = err.Error()
		writeJSON(w, http.StatusOK, out)
		return
	}
	s.purgeDeletedSpaces(dir)
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		failErr(w, err)
		return
	}
	spaces := []spaceInfo{}
	for _, d := range list {
		if d.Type != disks.TypeSpace {
			continue
		}
		si := spaceInfo{Name: d.Name}
		if fi, err := os.Stat(d.Path); err == nil {
			si.Modified = fi.ModTime().UTC().Format(time.RFC3339)
		}
		spaces = append(spaces, si)
	}
	out["spaces"] = spaces
	writeJSON(w, http.StatusOK, out)
}

// checkSpaceName refuses a name that can't be a space, or that a disk,
// another space or a folder of Browsy's already uses (in any letter case,
// so two entries never look alike).
func (s *Server) checkSpaceName(name string) error {
	if err := spaceNameOnly(name); err != nil {
		return err
	}
	taken := []string{s.Cfg.SpacesDisk, s.Cfg.HomesDisk}
	if entries, err := os.ReadDir(s.Cfg.DisksRoot); err == nil {
		for _, e := range entries {
			taken = append(taken, e.Name())
		}
	}
	if entries, err := os.ReadDir(disks.SpacesDir()); err == nil {
		for _, e := range entries {
			taken = append(taken, e.Name())
		}
	}
	for _, t := range taken {
		if t != "" && strings.EqualFold(t, name) {
			return fmt.Errorf("%q is already taken by a disk or a space", t)
		}
	}
	return nil
}

// spaceNameOnly checks the name itself, whatever else is there.
func spaceNameOnly(name string) error {
	if err := fsx.ValidName(name); err != nil {
		return err
	}
	if strings.HasPrefix(name, ".") || strings.TrimSpace(name) != name {
		return errors.New("a space's name can't start with a dot or a space")
	}
	if len(name) > 64 {
		return errors.New("name too long (64 characters at most)")
	}
	return nil
}

func (s *Server) spaceCreate(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if !readJSON(w, r, &req) {
		return
	}
	dir, err := s.spacesReady()
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	if err := s.checkSpaceName(req.Name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.Mkdir(filepath.Join(dir, req.Name), 0o755); err != nil {
		failErr(w, err)
		return
	}
	s.syncDisks()
	s.audit(r, "space_created", req.Name, "", nil)
	writeJSON(w, http.StatusCreated, spaceInfo{Name: req.Name, Modified: time.Now().UTC().Format(time.RFC3339)})
}

// space returns the folder of an existing space.
func (s *Server) space(w http.ResponseWriter, name string) (string, bool) {
	dir, err := s.spacesReady()
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return "", false
	}
	p := filepath.Join(dir, name)
	fi, err := os.Lstat(p)
	if fsx.ValidName(name) != nil || strings.HasPrefix(name, ".") || err != nil || !fi.IsDir() || disks.Dir(s.Cfg.DisksRoot, name) != p {
		fail(w, http.StatusNotFound, "no such space")
		return "", false
	}
	return p, true
}

func (s *Server) spaceRename(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	var req struct{ Name string }
	if !readJSON(w, r, &req) {
		return
	}
	from, ok := s.space(w, name)
	if !ok {
		return
	}
	if req.Name == name {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	// Changing only the letter case clashes with the space itself: allowed.
	check := s.checkSpaceName
	if strings.EqualFold(req.Name, name) {
		check = spaceNameOnly
	}
	if err := check(req.Name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	// Let go of it first: stop its scan and its file watches.
	s.Index.Release(name)
	if err := os.Rename(from, filepath.Join(filepath.Dir(from), req.Name)); err != nil {
		failErr(w, err)
		return
	}
	if err := s.renameDiskRows(name, req.Name); err != nil {
		failErr(w, err)
		return
	}
	s.readOnly.Delete(name)
	s.permsChanged()
	s.syncDisks()
	s.Index.Rescan(s.bg, req.Name)
	s.audit(r, "space_renamed", req.Name, "", map[string]string{"from": name})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) spaceDelete(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	p, ok := s.space(w, name)
	if !ok {
		return
	}
	dir := filepath.Dir(p)
	trash := filepath.Join(dir, deletedDir)
	if err := os.MkdirAll(trash, 0o755); err != nil {
		failErr(w, err)
		return
	}
	if fi, err := os.Lstat(trash); err != nil || !fi.IsDir() {
		fail(w, http.StatusConflict, "the deleted spaces folder is not a folder")
		return
	}
	s.Index.Release(name)
	dest := filepath.Join(trash, name+"~"+strconv.FormatInt(time.Now().Unix(), 10))
	if err := os.Rename(p, dest); err != nil {
		failErr(w, err)
		return
	}
	if err := s.dropDiskRows(name); err != nil {
		failErr(w, err)
		return
	}
	s.readOnly.Delete(name)
	s.permsChanged()
	s.audit(r, "space_deleted", name, "", map[string]string{"keptAs": filepath.Join(s.Cfg.SpacesDisk, deletedDir, filepath.Base(dest))})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// purgeDeletedSpaces removes deleted spaces older than spaceKeep.
func (s *Server) purgeDeletedSpaces(dir string) {
	trash := filepath.Join(dir, deletedDir)
	if fi, err := os.Lstat(trash); err != nil || !fi.IsDir() {
		return
	}
	entries, _ := os.ReadDir(trash)
	for _, e := range entries {
		i := strings.LastIndexByte(e.Name(), '~')
		if i < 0 {
			continue
		}
		at, err := strconv.ParseInt(e.Name()[i+1:], 10, 64)
		if err == nil && time.Since(time.Unix(at, 0)) > spaceKeep {
			os.RemoveAll(filepath.Join(trash, e.Name()))
		}
	}
}

// diskColumns lists the columns that hold a disk or space name, per table.
func (s *Server) diskColumns() (map[string][]string, error) {
	rows, err := s.DB.Query(`SELECT m.name, p.name FROM sqlite_master m, pragma_table_info(m.name) p
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' AND (p.name = 'disk' OR p.name LIKE '%\_disk' ESCAPE '\')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			return nil, err
		}
		out[t] = append(out[t], c)
	}
	return out, rows.Err()
}

// renameDiskRows moves everything Browsy keeps about a space to its new
// name: access, share links, favorites, versions, the index...
func (s *Server) renameDiskRows(from, to string) error {
	cols, err := s.diskColumns()
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for t, cs := range cols {
		for _, c := range cs {
			// Rows of an older entry with the new name would clash: the new one wins.
			if _, err := tx.Exec(fmt.Sprintf(`UPDATE OR REPLACE %q SET %q = ? WHERE %q = ?`, t, c, c), to, from); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`DELETE FROM disks WHERE name = ?`, to); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE disks SET name = ?, hidden = 0 WHERE name = ?`, to, from); err != nil {
		return err
	}
	return tx.Commit()
}

// dropDiskRows forgets a deleted space: its access, share links, scheduled
// copies, favorites and index.
func (s *Server) dropDiskRows(name string) error {
	cols, err := s.diskColumns()
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for t, cs := range cols {
		for _, c := range cs {
			if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM %q WHERE %q = ?`, t, c), name); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`DELETE FROM disks WHERE name = ?`, name); err != nil {
		return err
	}
	return tx.Commit()
}

func hiddenDisks(db *sql.DB) map[string]bool {
	rows, err := db.Query(`SELECT name FROM disks WHERE hidden = 1`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out[n] = true
		}
	}
	return out
}

// diskForget removes an empty top-level folder that nothing is mounted at,
// such as one an old mount in the compose file left behind. Browsy deletes
// it when it may; otherwise (Docker made it, owned by root) it is hidden
// until something is mounted there again.
func (s *Server) diskForget(w http.ResponseWriter, r *http.Request) {
	disk := chi.URLParam(r, "disk")
	if fsx.ValidName(disk) != nil || disks.IsSpacesDir(s.Cfg.DisksRoot, disk) || disk == s.Cfg.HomesDisk {
		fail(w, http.StatusBadRequest, "invalid disk")
		return
	}
	p := filepath.Join(s.Cfg.DisksRoot, disk)
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		fail(w, http.StatusNotFound, "no such disk")
		return
	}
	if disks.IsMountPoint(p) {
		fail(w, http.StatusConflict, "something is mounted there: unmount it, or remove its mount from the compose file first")
		return
	}
	if c := s.mounterClient(); c != nil && c.Available() {
		if st, err := c.Status(r.Context()); err == nil {
			for _, d := range st.Disks {
				if d.Name == disk {
					fail(w, http.StatusConflict, "this is a disk the mount helper knows: remove it from its config file first")
					return
				}
			}
		}
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		failErr(w, err)
		return
	}
	if len(entries) > 0 {
		fail(w, http.StatusConflict, "the folder isn't empty")
		return
	}
	removed := os.Remove(p) == nil
	if !removed {
		if err := s.syncDisks(); err != nil {
			failErr(w, err)
			return
		}
		if _, err := s.DB.Exec(`UPDATE disks SET hidden = 1 WHERE name = ?`, disk); err != nil {
			failErr(w, err)
			return
		}
	}
	s.audit(r, "disk_forgotten", disk, "", map[string]bool{"deleted": removed})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "deleted": removed})
}
