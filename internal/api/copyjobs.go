package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/compare"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/notify"
)

// Scheduled copies keep a folder copied to another place, usually another
// disk, at set times: a simple backup. Like rsync, only new and changed
// files are copied. Nothing is ever lost on the destination: a file that is
// replaced by a newer version, or (in mirror mode) removed because it is gone
// from the source, goes to that disk's Browsy trash.
//
// Safety: both disks must be mounted (checked again in every folder, so a
// disk unplugged mid-run is never written to the NUC's own drive), and a
// mirror never removes anything when the source folder is empty.

type copyReport struct {
	Copied     int      `json:"copied"`  // new files
	Updated    int      `json:"updated"` // changed files (old version in the trash)
	Removed    int      `json:"removed"` // mirror: gone from the source (moved to the trash)
	Same       int      `json:"same"`    // already up to date
	Bytes      int64    `json:"bytes"`
	Errors     []string `json:"errors,omitempty"` // the first few
	ErrorCount int      `json:"errorCount"`
	Note       string   `json:"note,omitempty"`
}

func (r *copyReport) fail(rel string, err error) {
	r.ErrorCount++
	if len(r.Errors) < 20 {
		if rel == "" {
			r.Errors = append(r.Errors, err.Error())
		} else {
			r.Errors = append(r.Errors, rel+": "+err.Error())
		}
	}
}

type copyJob struct {
	ID         int64       `json:"id"`
	Name       string      `json:"name"`
	SrcDisk    string      `json:"srcDisk"`
	SrcPath    string      `json:"srcPath"`
	DstDisk    string      `json:"dstDisk"`
	DstPath    string      `json:"dstPath"`
	Mode       string      `json:"mode"`     // copy | mirror
	AtMinute   int         `json:"atMinute"` // minutes after midnight
	Days       int         `json:"days"`     // bit 0 = Sunday
	Verify     bool        `json:"verify"`
	Enabled    bool        `json:"enabled"`
	NextRun    *time.Time  `json:"nextRun,omitempty"`
	LastStart  *time.Time  `json:"lastStart,omitempty"`
	LastEnd    *time.Time  `json:"lastEnd,omitempty"`
	LastStatus string      `json:"lastStatus"`
	LastReport *copyReport `json:"lastReport,omitempty"`
	Running    bool        `json:"running"`
	LastCheck  *copyCheck  `json:"lastCheck,omitempty"` // backup check (copycheck.go)
	Checking   bool        `json:"checking"`
	createdBy  int64
}

const copyJobCols = `id, name, src_disk, src_path, dst_disk, dst_path, mode, at_minute, days, verify, enabled,
	next_run, last_start, last_end, last_status, last_report, COALESCE(created_by, 0)`

func scanCopyJob(sc interface{ Scan(...any) error }) (*copyJob, error) {
	var j copyJob
	var next, start, end sql.NullInt64
	var report string
	if err := sc.Scan(&j.ID, &j.Name, &j.SrcDisk, &j.SrcPath, &j.DstDisk, &j.DstPath, &j.Mode, &j.AtMinute, &j.Days,
		&j.Verify, &j.Enabled, &next, &start, &end, &j.LastStatus, &report, &j.createdBy); err != nil {
		return nil, err
	}
	at := func(n sql.NullInt64) *time.Time {
		if !n.Valid {
			return nil
		}
		t := time.Unix(n.Int64, 0)
		return &t
	}
	j.NextRun, j.LastStart, j.LastEnd = at(next), at(start), at(end)
	if report != "" {
		j.LastReport = &copyReport{}
		json.Unmarshal([]byte(report), j.LastReport)
	}
	return &j, nil
}

// nextCopyRun is the first scheduled time after t.
func nextCopyRun(atMinute, days int, t time.Time) time.Time {
	t = t.In(time.Local)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local)
	for i := 0; i < 8; i++ {
		d := day.AddDate(0, 0, i)
		c := time.Date(d.Year(), d.Month(), d.Day(), atMinute/60, atMinute%60, 0, 0, time.Local)
		if c.After(t) && days&(1<<int(c.Weekday())) != 0 {
			return c
		}
	}
	return t.Add(24 * time.Hour) // no day chosen: shouldn't happen (validated)
}

// copyRunner keeps one run per job at a time.
type copyRunner struct {
	mu      sync.Mutex
	running map[int64]bool
}

func (c *copyRunner) start(id int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running == nil {
		c.running = map[int64]bool{}
	}
	if c.running[id] {
		return false
	}
	c.running[id] = true
	return true
}

func (c *copyRunner) done(id int64) {
	c.mu.Lock()
	delete(c.running, id)
	c.mu.Unlock()
}

func (c *copyRunner) isRunning(id int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running[id]
}

// runCopySchedule starts the copies that are due, once a minute. A run
// missed while Browsy was stopped happens when it starts again.
func (s *Server) runCopySchedule(ctx context.Context) {
	s.DB.ExecContext(ctx, `UPDATE copy_jobs SET last_status = 'failed', last_report = '{"note":"Browsy stopped during the copy","errorCount":1}'
		WHERE last_status = 'running'`)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		rows, err := s.DB.QueryContext(ctx, `SELECT `+copyJobCols+` FROM copy_jobs WHERE enabled = 1 AND next_run IS NOT NULL AND next_run <= ?`, time.Now().Unix())
		if err != nil {
			continue
		}
		var due []*copyJob
		for rows.Next() {
			if j, err := scanCopyJob(rows); err == nil {
				due = append(due, j)
			}
		}
		rows.Close()
		for _, j := range due {
			s.startCopyJob(j, j.createdBy)
		}
	}
}

// startCopyJob runs a copy in the background (shown under Activity).
func (s *Server) startCopyJob(cj *copyJob, userID int64) (jobs.Job, bool) {
	if !s.copies.start(cj.ID) {
		return jobs.Job{}, false
	}
	now := time.Now()
	s.DB.Exec(`UPDATE copy_jobs SET last_start = ?, last_end = NULL, last_status = 'running', next_run = ? WHERE id = ?`,
		now.Unix(), nextCopyRun(cj.AtMinute, cj.Days, now).Unix(), cj.ID)
	title := fmt.Sprintf("Scheduled copy “%s”", cj.Name)
	job := s.Jobs.Submit(userID, "copyjob", title, func(ctx context.Context, j *jobs.Job) error {
		defer s.copies.done(cj.ID)
		rep, err := s.runCopy(ctx, cj, userID, j)
		status := "ok"
		switch {
		case err != nil:
			status = "failed"
			rep.fail("", err)
		case rep.ErrorCount > 0:
			status = "partial"
		}
		b, _ := json.Marshal(rep)
		s.DB.Exec(`UPDATE copy_jobs SET last_end = ?, last_status = ?, last_report = ? WHERE id = ?`, time.Now().Unix(), status, string(b), cj.ID)
		if status != "ok" && !errors.Is(err, context.Canceled) {
			msg := fmt.Sprintf("%d problems. %s", rep.ErrorCount, strings.Join(rep.Errors[:min(3, len(rep.Errors))], "; "))
			go s.Notify.Send(context.Background(), notify.Message{Title: title + " didn’t finish", Body: msg, Level: 1})
		}
		if rep.Copied+rep.Updated+rep.Removed > 0 {
			s.changed(cj.DstDisk, cj.DstPath)
		}
		slog.Info("copy job", "id", cj.ID, "status", status, "copied", rep.Copied, "updated", rep.Updated, "removed", rep.Removed, "errors", rep.ErrorCount)
		if status == "failed" {
			return err
		}
		return nil
	})
	return job, true
}

// copyRoot is a disk's root, if it is there and mounted.
func (s *Server) copyRoot(disk string) (string, error) {
	if fsx.ValidName(disk) != nil {
		return "", fmt.Errorf("invalid disk %q", disk)
	}
	root := disks.Dir(s.Cfg.DisksRoot, disk)
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("disk %s is not there", disk)
	}
	if s.Cfg.RequireMount && !disks.IsMountPoint(root) {
		return "", fmt.Errorf("disk %s is not connected", disk)
	}
	return root, nil
}

func (s *Server) runCopy(ctx context.Context, cj *copyJob, userID int64, j *jobs.Job) (*copyReport, error) {
	rep := &copyReport{}
	srcRoot, err := s.copyRoot(cj.SrcDisk)
	if err != nil {
		return rep, err
	}
	dstRoot, err := s.copyRoot(cj.DstDisk)
	if err != nil {
		return rep, err
	}
	if s.diskReadOnly(cj.DstDisk) {
		return rep, fmt.Errorf("disk %s is mounted read-only", cj.DstDisk)
	}
	src, err := fsx.Resolve(srcRoot, cj.SrcPath)
	if err != nil {
		return rep, err
	}
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return rep, fmt.Errorf("the folder to copy (%s/%s) is gone", cj.SrcDisk, cj.SrcPath)
	}
	dst, err := fsx.Resolve(dstRoot, cj.DstPath)
	if err != nil {
		return rep, err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return rep, err
	}
	dstBase := relTo(dstRoot, dst)
	stillMounted := func() error {
		if s.Cfg.RequireMount && !disks.IsMountPoint(dstRoot) {
			return fmt.Errorf("disk %s was disconnected during the copy", cj.DstDisk)
		}
		return nil
	}

	// 1. Copy what is new or changed.
	sourceEntries := 0
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(src, p)
		if rel == "." {
			return werr
		}
		rel = filepath.ToSlash(rel)
		if werr != nil {
			rep.fail(rel, werr)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), fsx.InternalPrefix) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		sourceEntries++
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if d.IsDir() {
			if err := stillMounted(); err != nil {
				return err
			}
			ti, err := os.Lstat(target)
			switch {
			case err == nil && ti.IsDir():
			case err == nil:
				rep.fail(rel, errors.New("a file with this name is in the way on the destination"))
				return fs.SkipDir
			case errors.Is(err, fs.ErrNotExist):
				if err := os.Mkdir(target, 0o755); err != nil {
					rep.fail(rel, err)
					return fs.SkipDir
				}
			default:
				rep.fail(rel, err)
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			rep.fail(rel, err)
			return nil
		}
		if !info.Mode().IsRegular() && info.Mode()&fs.ModeSymlink == 0 {
			return nil // devices, sockets
		}
		add := func(n int64, done bool) {
			rep.Bytes += n
			j.Add(n, done)
		}
		ti, err := os.Lstat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err := fsx.CopyEntry(ctx, p, target, info, cj.Verify, add); err != nil {
				rep.fail(rel, err)
			} else {
				rep.Copied++
			}
			return nil
		case err != nil:
			rep.fail(rel, err)
			return nil
		case ti.IsDir():
			rep.fail(rel, errors.New("a folder with this name is in the way on the destination"))
			return nil
		case sameFile(p, info, target, ti):
			rep.Same++
			return nil
		}
		// Changed: copy next to it, put the old version in the trash, swap.
		tmp := filepath.Join(filepath.Dir(target), fsx.InternalPrefix+"new-"+d.Name())
		os.Remove(tmp)
		if err := fsx.CopyEntry(ctx, p, tmp, info, cj.Verify, add); err != nil {
			os.Remove(tmp)
			rep.fail(rel, err)
			return nil
		}
		if _, err := s.moveToTrash(ctx, userID, cj.DstDisk, dstRoot, path.Join(dstBase, parentDir(rel)), d.Name()); err != nil {
			os.Remove(tmp)
			rep.fail(rel, fmt.Errorf("could not keep the old version: %w", err))
			return nil
		}
		if err := os.Rename(tmp, target); err != nil {
			rep.fail(rel, err)
			return nil
		}
		rep.Updated++
		return nil
	})
	if err != nil {
		return rep, err
	}
	if cj.Mode != "mirror" {
		return rep, nil
	}

	// 2. Mirror: what is gone from the source goes to the destination's trash.
	if sourceEntries == 0 {
		rep.Note = "The folder to copy is empty, so nothing was removed from the copy. Check that the right disk is connected."
		return rep, nil
	}
	if err := stillMounted(); err != nil {
		return rep, err
	}
	var gone []string
	err = filepath.WalkDir(dst, func(p string, d fs.DirEntry, werr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(dst, p)
		if rel == "." {
			return werr
		}
		rel = filepath.ToSlash(rel)
		if werr != nil {
			rep.fail(rel, werr)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), fsx.InternalPrefix) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		_, err := os.Lstat(filepath.Join(src, filepath.FromSlash(rel)))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			gone = append(gone, rel)
			if d.IsDir() {
				return fs.SkipDir
			}
		case err != nil:
			rep.fail(rel, err) // can't tell: keep it
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
	if err != nil {
		return rep, err
	}
	for _, rel := range gone {
		if err := stillMounted(); err != nil {
			return rep, err
		}
		if _, err := s.moveToTrash(ctx, userID, cj.DstDisk, dstRoot, path.Join(dstBase, parentDir(rel)), path.Base(rel)); err != nil {
			rep.fail(rel, err)
			continue
		}
		rep.Removed++
	}
	return rep, nil
}

// sameFile: the destination is already up to date (same size and date, or
// the same link).
func sameFile(src string, si fs.FileInfo, dst string, di fs.FileInfo) bool {
	if si.Mode()&fs.ModeSymlink != 0 || di.Mode()&fs.ModeSymlink != 0 {
		if si.Mode()&fs.ModeSymlink == 0 || di.Mode()&fs.ModeSymlink == 0 {
			return false
		}
		a, _ := os.Readlink(src)
		b, _ := os.Readlink(dst)
		return a == b
	}
	d := si.ModTime().Unix() - di.ModTime().Unix()
	return si.Size() == di.Size() && d <= compare.MtimeSlack && d >= -compare.MtimeSlack
}

// ---- admin API ----

func (s *Server) copyJobsList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.QueryContext(r.Context(), `SELECT `+copyJobCols+` FROM copy_jobs ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	out := []*copyJob{}
	checks := s.lastChecks(r.Context())
	for rows.Next() {
		j, err := scanCopyJob(rows)
		if err != nil {
			failErr(w, err)
			return
		}
		j.Running = s.copies.isRunning(j.ID)
		j.LastCheck, j.Checking = checks[j.ID], s.copyChecks.isRunning(j.ID)
		out = append(out, j)
	}
	writeJSON(w, http.StatusOK, out)
}

type copyJobReq struct {
	Name     *string `json:"name"`
	SrcDisk  *string `json:"srcDisk"`
	SrcPath  *string `json:"srcPath"`
	DstDisk  *string `json:"dstDisk"`
	DstPath  *string `json:"dstPath"`
	Mode     *string `json:"mode"`
	AtMinute *int    `json:"atMinute"`
	Days     *int    `json:"days"`
	Verify   *bool   `json:"verify"`
	Enabled  *bool   `json:"enabled"`
}

// apply merges the request into j and checks the result.
func (s *Server) applyCopyJob(j *copyJob, req copyJobReq) error {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&j.Name, req.Name)
	set(&j.SrcDisk, req.SrcDisk)
	set(&j.DstDisk, req.DstDisk)
	set(&j.Mode, req.Mode)
	if req.SrcPath != nil {
		j.SrcPath = cleanRel(*req.SrcPath)
	}
	if req.DstPath != nil {
		j.DstPath = cleanRel(*req.DstPath)
	}
	if req.AtMinute != nil {
		j.AtMinute = *req.AtMinute
	}
	if req.Days != nil {
		j.Days = *req.Days
	}
	if req.Verify != nil {
		j.Verify = *req.Verify
	}
	if req.Enabled != nil {
		j.Enabled = *req.Enabled
	}
	switch {
	case j.Name == "" || len([]rune(j.Name)) > 100:
		return errors.New("give it a name (up to 100 characters)")
	case j.Mode != "copy" && j.Mode != "mirror":
		return errors.New("mode must be copy or mirror")
	case j.AtMinute < 0 || j.AtMinute >= 24*60:
		return errors.New("invalid time")
	case j.Days <= 0 || j.Days > 127:
		return errors.New("choose at least one day")
	case fsx.IsInternal(j.SrcPath) || fsx.IsInternal(j.DstPath):
		return errors.New("invalid folder")
	}
	for _, d := range []string{j.SrcDisk, j.DstDisk} {
		if fsx.ValidName(d) != nil {
			return errors.New("invalid disk")
		}
		if fi, err := os.Stat(disks.Dir(s.Cfg.DisksRoot, d)); err != nil || !fi.IsDir() {
			return fmt.Errorf("no disk %s", d)
		}
	}
	if j.SrcDisk == j.DstDisk && (covers(j.SrcPath, j.DstPath) || covers(j.DstPath, j.SrcPath)) {
		return errors.New("the copy can't be inside the folder it copies, or the other way round")
	}
	return nil
}

func (s *Server) copyJobCreate(w http.ResponseWriter, r *http.Request) {
	var req copyJobReq
	if !readJSON(w, r, &req) {
		return
	}
	j := &copyJob{Mode: "copy", AtMinute: 180, Days: 127, Enabled: true}
	if err := s.applyCopyJob(j, req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	next := nextCopyRun(j.AtMinute, j.Days, time.Now()).Unix()
	res, err := s.DB.ExecContext(r.Context(), `INSERT INTO copy_jobs(name, src_disk, src_path, dst_disk, dst_path, mode, at_minute, days, verify, enabled, created_by, created_at, next_run)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, j.Name, j.SrcDisk, j.SrcPath, j.DstDisk, j.DstPath, j.Mode, j.AtMinute, j.Days, j.Verify, j.Enabled,
		userFrom(r).ID, time.Now().Unix(), next)
	if err != nil {
		failErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	s.audit(r, "copyjob_created", j.SrcDisk, j.SrcPath, map[string]any{"id": id, "name": j.Name, "to": j.DstDisk + "/" + j.DstPath, "mode": j.Mode})
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) loadCopyJob(w http.ResponseWriter, r *http.Request) (*copyJob, bool) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "invalid id")
		return nil, false
	}
	j, err := scanCopyJob(s.DB.QueryRowContext(r.Context(), `SELECT `+copyJobCols+` FROM copy_jobs WHERE id = ?`, id))
	if err != nil {
		fail(w, http.StatusNotFound, "no such scheduled copy")
		return nil, false
	}
	return j, true
}

func (s *Server) copyJobUpdate(w http.ResponseWriter, r *http.Request) {
	j, ok := s.loadCopyJob(w, r)
	if !ok {
		return
	}
	var req copyJobReq
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.applyCopyJob(j, req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	next := nextCopyRun(j.AtMinute, j.Days, time.Now()).Unix()
	if _, err := s.DB.ExecContext(r.Context(), `UPDATE copy_jobs SET name=?, src_disk=?, src_path=?, dst_disk=?, dst_path=?, mode=?, at_minute=?, days=?, verify=?, enabled=?, next_run=? WHERE id=?`,
		j.Name, j.SrcDisk, j.SrcPath, j.DstDisk, j.DstPath, j.Mode, j.AtMinute, j.Days, j.Verify, j.Enabled, next, j.ID); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "copyjob_updated", j.SrcDisk, j.SrcPath, map[string]any{"id": j.ID, "name": j.Name, "to": j.DstDisk + "/" + j.DstPath, "mode": j.Mode, "enabled": j.Enabled})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) copyJobDelete(w http.ResponseWriter, r *http.Request) {
	j, ok := s.loadCopyJob(w, r)
	if !ok {
		return
	}
	s.DB.Exec(`DELETE FROM copy_jobs WHERE id = ?`, j.ID)
	s.audit(r, "copyjob_deleted", j.SrcDisk, j.SrcPath, map[string]any{"id": j.ID, "name": j.Name})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) copyJobRun(w http.ResponseWriter, r *http.Request) {
	j, ok := s.loadCopyJob(w, r)
	if !ok {
		return
	}
	job, ok := s.startCopyJob(j, userFrom(r).ID)
	if !ok {
		fail(w, http.StatusConflict, "this copy is already running")
		return
	}
	s.audit(r, "copyjob_run", j.SrcDisk, j.SrcPath, map[string]any{"id": j.ID, "name": j.Name})
	writeJSON(w, http.StatusAccepted, job)
}
