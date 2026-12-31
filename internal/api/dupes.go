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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/compare"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/dupes"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/module/works"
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

// dupesTrash moves chosen copies to the trash, in the background. Each one
// must still be the file that was hashed, and at least one other copy of its
// group must still exist on disk. That is verified now, and again just before
// each goes, so the last copy can never go.
func (s *Server) dupesTrash(w http.ResponseWriter, r *http.Request) {
	items, ok := s.toTrash(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	hashes := map[string]string{} // → one that has it
	steps := []works.Step{}
	deleting := map[fileRef]bool{}
	for _, it := range items {
		hash, err := s.Dupes.ValidHash(ctx, dupes.Ref{Disk: it.Disk, Path: it.Path})
		if err != nil {
			failErr(w, err)
			return
		}
		if hash == "" || !s.isAsIndexed(ctx, it) {
			fail(w, http.StatusConflict, it.Path+" changed since the scan; scan again")
			return
		}
		hashes[hash], deleting[it] = it.Path, true
		steps = append(steps, works.Step{Key: it.key(), Do: func(r *http.Request) error { return s.trashDupe(r, it, hash) }})
	}
	// Every group must keep a verified copy.
	for hash, p := range hashes {
		if kept, err := s.staysOne(ctx, hash, deleting); err != nil {
			failErr(w, err)
			return
		} else if !kept {
			fail(w, http.StatusConflict, "that would remove every copy of "+path.Base(p)+"; keep at least one")
			return
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"n": s.works.Add(r, userFrom(r).ID, workDupes, steps, s.tellTrashed)})
}

// similarTrash moves chosen images to the trash, in the background.
func (s *Server) similarTrash(w http.ResponseWriter, r *http.Request) {
	items, ok := s.toTrash(w, r)
	if !ok {
		return
	}
	steps := []works.Step{}
	for _, it := range items {
		steps = append(steps, works.Step{Key: it.key(), Do: func(r *http.Request) error {
			if !s.isAsIndexed(r.Context(), it) {
				return works.Say(it.Path + " changed since the scan; scan again")
			}
			_, err := s.trashFile(r, it, "delete")
			return err
		}})
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"n": s.works.Add(r, userFrom(r).ID, workSimilar, steps, s.tellTrashed)})
}

const (
	workDupes   = "dupes"
	workSimilar = "similar"
)

var workKinds = map[string]works.Kind{
	workDupes:   {Title: "Duplicates, to the trash", Lane: "trash"},
	workSimilar: {Title: "Similar images, to the trash", Lane: "trash"},
	workSuggest: {Title: "Suggestions you accepted", Lane: "suggestions"},
	workUndo:    {Title: "Undo suggestions", Lane: "suggestions"},
}

func (s *Server) workNow(w http.ResponseWriter, r *http.Request) {
	now, ok := s.works.Now(userFrom(r).ID, r.URL.Query().Get("kind"))
	if !ok {
		fail(w, http.StatusBadRequest, "not understood")
		return
	}
	writeJSON(w, http.StatusOK, now)
}

func (f fileRef) key() string { return f.Disk + "\x00" + f.Path }

// toTrash reads the files in a request, all of which the person may change.
func (s *Server) toTrash(w http.ResponseWriter, r *http.Request) ([]fileRef, bool) {
	var req struct {
		Items []fileRef `json:"items"`
	}
	if !readJSON(w, r, &req) {
		return nil, false
	}
	if len(req.Items) == 0 {
		fail(w, http.StatusBadRequest, "nothing selected")
		return nil, false
	}
	roots := map[string]bool{}
	for i := range req.Items {
		it := &req.Items[i]
		it.Path = strings.Trim(it.Path, "/")
		if fsx.ValidName(it.Disk) != nil || it.Path == "" || fsx.IsInternal(it.Path) {
			fail(w, http.StatusBadRequest, "invalid item")
			return nil, false
		}
		if !roots[it.Disk] {
			if _, ok := s.diskBase(w, r, it.Disk); !ok {
				return nil, false
			}
			roots[it.Disk] = true
		}
		if !s.checkAccess(w, r, it.Disk, it.Path, Write) {
			return nil, false
		}
	}
	return req.Items, true
}

// isAsIndexed: the file is there, as the index knows it.
func (s *Server) isAsIndexed(ctx context.Context, it fileRef) bool {
	var size, mtime int64
	err := s.DB.QueryRowContext(ctx, `SELECT size, mtime FROM files WHERE disk = ? AND path = ? AND is_dir = 0`, it.Disk, it.Path).Scan(&size, &mtime)
	return err == nil && s.unchanged(disks.Dir(s.Cfg.DisksRoot, it.Disk), it.Path, size, mtime)
}

// staysOne: a copy that isn't among those going is there.
func (s *Server) staysOne(ctx context.Context, hash string, going map[fileRef]bool) (bool, error) {
	copies, err := s.Dupes.CopiesOf(ctx, hash)
	for _, c := range copies {
		if !going[fileRef{c.Disk, c.Path}] && s.unchanged(disks.Dir(s.Cfg.DisksRoot, c.Disk), c.Path, c.Size, c.Mtime) {
			return true, err
		}
	}
	return false, err
}

func (s *Server) trashDupe(r *http.Request, it fileRef, hash string) error {
	ctx := r.Context()
	now, err := s.Dupes.ValidHash(ctx, dupes.Ref{Disk: it.Disk, Path: it.Path})
	if err != nil {
		return err
	}
	if now != hash || !s.isAsIndexed(ctx, it) {
		return works.Say(it.Path + " changed since the scan; scan again")
	}
	if kept, err := s.staysOne(ctx, hash, map[fileRef]bool{it: true}); err != nil {
		return err
	} else if !kept {
		return works.Say("that would remove every copy of " + path.Base(it.Path) + "; keep at least one")
	}
	gone, err := s.trashFile(r, it, "dupes.trash")
	if gone {
		s.Dupes.Forget(context.WithoutCancel(ctx), it.Disk, it.Path)
	}
	return err
}

func (s *Server) trashFile(r *http.Request, it fileRef, action string) (gone bool, err error) {
	u := userFrom(r)
	if s.accessAt(u, it.Disk, it.Path) < Write { // any more
		return false, works.Say("you have read-only access here")
	}
	dir, name := path.Dir(it.Path), path.Base(it.Path)
	if dir == "." {
		dir = ""
	}
	if _, err := s.deleteToTrash(r.Context(), u.ID, it.Disk, disks.Dir(s.Cfg.DisksRoot, it.Disk), dir, name); err != nil {
		if r.Context().Err() != nil {
			return false, err
		}
		return false, works.Say(err.Error())
	}
	s.audit(r, action, it.Disk, it.Path, nil)
	s.trashed.Lock()
	if s.trashed.dirs == nil {
		s.trashed.dirs = map[fileRef]bool{}
	}
	s.trashed.dirs[fileRef{it.Disk, dir}] = true
	due := time.Since(s.trashed.told) > 2*time.Second
	s.trashed.Unlock()
	if due {
		s.tellTrashed(r.Context())
	}
	return true, nil
}

// trashedFrom are the folders files went out of. They are read again now and
// then, not after each file: they can hold thousands.
type trashedFrom struct {
	sync.Mutex
	dirs map[fileRef]bool
	told time.Time
}

func (s *Server) tellTrashed(context.Context) error {
	s.trashed.Lock()
	dirs := s.trashed.dirs
	s.trashed.dirs, s.trashed.told = nil, time.Now()
	s.trashed.Unlock()
	for d := range dirs {
		s.changed(d.Disk, d.Path)
	}
	return nil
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
