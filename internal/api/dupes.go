package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/compare"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/dupes"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/similar"
)

// ---- duplicates ----

type dupeScan struct {
	ID         int64      `json:"id"`
	JobID      string     `json:"jobId"`
	Disks      []string   `json:"disks"`
	MinSize    int64      `json:"minSize"`
	Status     string     `json:"status"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Hashed     int        `json:"hashed"`
	Errors     int        `json:"errors"`
	Error      string     `json:"error,omitempty"`
}

func (s *Server) lastDupeScan(ctx context.Context) *dupeScan {
	var d dupeScan
	var disksJSON string
	var fin sql.NullTime
	var jobID, errText sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id, job_id, disks, min_size, status, started_at, finished_at, hashed, errors, error
		FROM dupe_scans ORDER BY id DESC LIMIT 1`).Scan(&d.ID, &jobID, &disksJSON, &d.MinSize, &d.Status, &d.StartedAt, &fin, &d.Hashed, &d.Errors, &errText)
	if err != nil {
		return nil
	}
	json.Unmarshal([]byte(disksJSON), &d.Disks)
	d.JobID, d.Error = jobID.String, errText.String
	if fin.Valid {
		d.FinishedAt = &fin.Time
	}
	return &d
}

func (s *Server) dupesScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disks   []string `json:"disks"`
		MinSize int64    `json:"minSize"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	readable, err := s.readableDisks(r)
	if err != nil {
		failErr(w, err)
		return
	}
	ok := map[string]bool{}
	for _, d := range readable {
		ok[d] = true
	}
	if len(req.Disks) == 0 {
		req.Disks = readable
	}
	for _, d := range req.Disks {
		if !ok[d] {
			fail(w, http.StatusNotFound, "no such disk: "+d)
			return
		}
	}
	if len(req.Disks) == 0 {
		fail(w, http.StatusBadRequest, "no disks to scan")
		return
	}
	if last := s.lastDupeScan(r.Context()); last != nil && last.Status == "running" {
		fail(w, http.StatusConflict, "a duplicate scan is already running")
		return
	}
	disksJSON, _ := json.Marshal(req.Disks)
	res, err := s.DB.ExecContext(r.Context(), `INSERT INTO dupe_scans(user_id, disks, min_size, status, started_at) VALUES (?,?,?,'running',?)`,
		userFrom(r).ID, string(disksJSON), req.MinSize, time.Now().UTC())
	if err != nil {
		failErr(w, err)
		return
	}
	scanID, _ := res.LastInsertId()
	s.audit(r, "dupes.scan", "", "", map[string]any{"disks": req.Disks, "minSize": req.MinSize})
	job := s.Jobs.Submit(userFrom(r).ID, "dupes", "Find duplicates on "+strings.Join(req.Disks, ", "), func(ctx context.Context, j *jobs.Job) error {
		s.stopAuto(autoKindDupes)
		versions := s.versionSum(req.Disks)
		hashed, errs, err := s.Dupes.Scan(ctx, req.Disks, req.MinSize, j)
		if err == nil {
			s.autoScanned(autoKindDupes, req.Disks, req.MinSize, versions)
		}
		status, msg := "done", ""
		switch {
		case errors.Is(err, context.Canceled):
			status = "cancelled"
		case err != nil:
			status, msg = "failed", err.Error()
		}
		s.DB.Exec(`UPDATE dupe_scans SET status = ?, finished_at = ?, hashed = ?, errors = ?, error = NULLIF(?, '') WHERE id = ?`,
			status, time.Now().UTC(), hashed, errs, msg, scanID)
		return err
	})
	s.DB.ExecContext(r.Context(), `UPDATE dupe_scans SET job_id = ? WHERE id = ?`, job.ID, scanID)
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) dupesList(w http.ResponseWriter, r *http.Request) {
	readable, err := s.readableDisks(r)
	if err != nil {
		failErr(w, err)
		return
	}
	qv := r.URL.Query()
	limit, _ := strconv.Atoi(qv.Get("limit"))
	offset, _ := strconv.Atoi(qv.Get("offset"))
	res, err := s.Dupes.Groups(r.Context(), dupes.Query{Disks: readable, Filter: qv.Get("disk"), Sort: qv.Get("sort"), Limit: limit, Offset: offset})
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "scan": s.lastDupeScan(r.Context())})
}

type fileRef struct {
	Disk string `json:"disk"`
	Path string `json:"path"`
}

// dupesTrash moves chosen copies to the trash. Each one must still be the
// file that was hashed, and at least one other copy of its group must still
// exist on disk (verified now), so the last copy can never go.
func (s *Server) dupesTrash(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []fileRef `json:"items"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Items) == 0 {
		fail(w, http.StatusBadRequest, "nothing selected")
		return
	}
	ctx := r.Context()
	u := userFrom(r)
	type plan struct {
		ref  fileRef
		root string
		hash string
	}
	var plans []plan
	deleting := map[string]bool{}
	roots := map[string]string{}
	for _, it := range req.Items {
		it.Path = strings.Trim(it.Path, "/")
		if fsx.ValidName(it.Disk) != nil || it.Path == "" || fsx.IsInternal(it.Path) {
			fail(w, http.StatusBadRequest, "invalid item")
			return
		}
		root, ok := roots[it.Disk]
		if !ok {
			if root, ok = s.diskBase(w, r, it.Disk); !ok {
				return
			}
			roots[it.Disk] = root
		}
		if !s.checkAccess(w, r, it.Disk, it.Path, Write) {
			return
		}
		var size, mtime int64
		if err := s.DB.QueryRowContext(ctx, `SELECT size, mtime FROM files WHERE disk = ? AND path = ? AND is_dir = 0`, it.Disk, it.Path).Scan(&size, &mtime); err != nil {
			fail(w, http.StatusConflict, it.Path+" is no longer in the index; scan again")
			return
		}
		hash, err := s.Dupes.ValidHash(ctx, dupes.Ref{Disk: it.Disk, Path: it.Path})
		if err != nil {
			failErr(w, err)
			return
		}
		if hash == "" || !s.unchanged(root, it.Path, size, mtime) {
			fail(w, http.StatusConflict, it.Path+" changed since the scan; scan again")
			return
		}
		plans = append(plans, plan{it, root, hash})
		deleting[it.Disk+"\x00"+it.Path] = true
	}
	// Every group must keep a verified copy.
	checked := map[string]bool{}
	for _, p := range plans {
		if checked[p.hash] {
			continue
		}
		checked[p.hash] = true
		copies, err := s.Dupes.CopiesOf(ctx, p.hash)
		if err != nil {
			failErr(w, err)
			return
		}
		kept := false
		for _, c := range copies {
			if deleting[c.Disk+"\x00"+c.Path] {
				continue
			}
			if root := disks.Dir(s.Cfg.DisksRoot, c.Disk); s.unchanged(root, c.Path, c.Size, c.Mtime) {
				kept = true
				break
			}
		}
		if !kept {
			fail(w, http.StatusConflict, "that would remove every copy of "+path.Base(p.ref.Path)+"; keep at least one")
			return
		}
	}
	trashed := 0
	var freed int64
	var problems []string
	dirs := map[[2]string]bool{}
	for _, p := range plans {
		dir, name := path.Dir(p.ref.Path), path.Base(p.ref.Path)
		if dir == "." {
			dir = ""
		}
		info, _ := os.Lstat(filepath.Join(p.root, filepath.FromSlash(p.ref.Path)))
		if _, err := s.deleteToTrash(ctx, u.ID, p.ref.Disk, p.root, dir, name); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p.ref.Path, err))
			continue
		}
		trashed++
		if info != nil {
			freed += info.Size()
		}
		s.Dupes.Forget(ctx, p.ref.Disk, p.ref.Path)
		dirs[[2]string{p.ref.Disk, dir}] = true
	}
	for d := range dirs {
		s.changed(d[0], d[1])
	}
	s.audit(r, "dupes.trash", "", "", map[string]any{"count": trashed, "bytes": freed})
	writeJSON(w, http.StatusOK, map[string]any{"trashed": trashed, "bytes": freed, "problems": problems})
}

// unchanged reports whether a file still exists with the given size and mtime.
func (s *Server) unchanged(root, rel string, size, mtime int64) bool {
	if s.Cfg.RequireMount && !disks.IsMountPoint(root) {
		return false
	}
	abs, err := fsx.Resolve(root, rel)
	if err != nil {
		return false
	}
	info, err := os.Lstat(abs)
	return err == nil && info.Mode().IsRegular() && info.Size() == size && info.ModTime().Unix() == mtime
}

// ---- compare ----

func (s *Server) compareFile(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	_, absA, ok := s.resolve(w, r, qv.Get("adisk"), qv.Get("apath"), Read)
	if !ok {
		return
	}
	_, absB, ok := s.resolve(w, r, qv.Get("bdisk"), qv.Get("bpath"), Read)
	if !ok {
		return
	}
	fa, err := os.Open(absA)
	if err != nil {
		failErr(w, err)
		return
	}
	defer fa.Close()
	fb, err := os.Open(absB)
	if err != nil {
		failErr(w, err)
		return
	}
	defer fb.Close()
	for _, f := range []*os.File{fa, fb} {
		if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
			fail(w, http.StatusBadRequest, "both sides must be files")
			return
		}
	}
	ha, _ := s.Dupes.ValidHash(r.Context(), dupes.Ref{Disk: qv.Get("adisk"), Path: strings.Trim(qv.Get("apath"), "/")})
	hb, _ := s.Dupes.ValidHash(r.Context(), dupes.Ref{Disk: qv.Get("bdisk"), Path: strings.Trim(qv.Get("bpath"), "/")})
	res, err := compare.Files(r.Context(), fa, fb, ha, hb)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"a": res.A, "b": res.B, "same": res.Same, "firstDiff": res.FirstDiff})
}

// compareSides checks read access to both folders of a comparison.
func (s *Server) compareSides(w http.ResponseWriter, r *http.Request, a, b compare.Side) bool {
	for _, side := range []compare.Side{a, b} {
		root, abs, ok := s.resolve(w, r, side.Disk, side.Path, Read)
		if !ok {
			return false
		}
		// A comparison names and hashes everything inside: only for folders
		// the user can read whole.
		if !s.checkTree(w, r, side.Disk, relTo(root, abs), Read) {
			return false
		}
		if info, err := os.Stat(abs); err != nil || !info.IsDir() {
			fail(w, http.StatusBadRequest, "both sides must be folders")
			return false
		}
	}
	if a == b {
		fail(w, http.StatusBadRequest, "choose two different folders")
		return false
	}
	return true
}

func (s *Server) compareDir(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	a := compare.Side{Disk: qv.Get("adisk"), Path: strings.Trim(qv.Get("apath"), "/")}
	b := compare.Side{Disk: qv.Get("bdisk"), Path: strings.Trim(qv.Get("bpath"), "/")}
	if !s.compareSides(w, r, a, b) {
		return
	}
	ctx := r.Context()
	res, err := compare.Dirs(ctx, s.DB, a, b, func(disk, p string) string {
		h, _ := s.Dupes.ValidHash(ctx, dupes.Ref{Disk: disk, Path: p})
		return h
	})
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// compareVerify hashes the files present on both sides with the same size,
// so the comparison can tell identical files from different ones.
func (s *Server) compareVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		A compare.Side `json:"a"`
		B compare.Side `json:"b"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.A.Path, req.B.Path = strings.Trim(req.A.Path, "/"), strings.Trim(req.B.Path, "/")
	if !s.compareSides(w, r, req.A, req.B) {
		return
	}
	pairs, err := compare.SameSizePairs(r.Context(), s.DB, req.A, req.B)
	if err != nil {
		failErr(w, err)
		return
	}
	var refs []dupes.Ref
	for _, p := range pairs {
		for _, x := range p {
			refs = append(refs, dupes.Ref{Disk: x.Disk, Path: x.Path, Size: x.Size, Mtime: x.Mtime})
		}
	}
	title := fmt.Sprintf("Compare contents of %s and %s", path.Join(req.A.Disk, req.A.Path), path.Join(req.B.Disk, req.B.Path))
	job := s.Jobs.Submit(userFrom(r).ID, "verify", title, func(ctx context.Context, j *jobs.Job) error {
		_, err := s.Dupes.HashFiles(ctx, refs, j)
		return err
	})
	writeJSON(w, http.StatusAccepted, job)
}

// ---- similar images ----

func (s *Server) similarScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disks []string `json:"disks"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	readable, err := s.readableDisks(r)
	if err != nil {
		failErr(w, err)
		return
	}
	ok := map[string]bool{}
	for _, d := range readable {
		ok[d] = true
	}
	if len(req.Disks) == 0 {
		req.Disks = readable
	}
	for _, d := range req.Disks {
		if !ok[d] {
			fail(w, http.StatusNotFound, "no such disk: "+d)
			return
		}
	}
	if len(req.Disks) == 0 {
		fail(w, http.StatusBadRequest, "no disks to scan")
		return
	}
	for _, j := range s.Jobs.List(0, true) {
		if j.Type == "similar" && (j.Status == "queued" || j.Status == "running") {
			fail(w, http.StatusConflict, "an image scan is already running")
			return
		}
	}
	s.audit(r, "similar.scan", "", "", map[string]any{"disks": req.Disks})
	job := s.Jobs.Submit(userFrom(r).ID, "similar", "Find similar images on "+strings.Join(req.Disks, ", "), func(ctx context.Context, j *jobs.Job) error {
		s.stopAuto(autoKindSimilar)
		versions := s.versionSum(req.Disks)
		_, _, err := s.Similar.Scan(ctx, req.Disks, j)
		if err == nil {
			s.autoScanned(autoKindSimilar, req.Disks, 0, versions)
		}
		return err
	})
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) similarList(w http.ResponseWriter, r *http.Request) {
	readable, err := s.readableDisks(r)
	if err != nil {
		failErr(w, err)
		return
	}
	qv := r.URL.Query()
	if d := qv.Get("disk"); d != "" {
		var only []string
		for _, x := range readable {
			if x == d {
				only = []string{d}
			}
		}
		readable = only
	}
	threshold := 5
	if t, err := strconv.Atoi(qv.Get("threshold")); err == nil {
		threshold = t
	}
	limit, _ := strconv.Atoi(qv.Get("limit"))
	offset, _ := strconv.Atoi(qv.Get("offset"))
	res, err := s.Similar.Groups(r.Context(), similar.Query{Disks: readable, Threshold: threshold, Limit: limit, Offset: offset})
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
