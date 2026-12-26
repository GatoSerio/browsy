package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/notify"
)

// Backup checks: does a scheduled copy still match its original? Every file
// of the original is looked up on the copy (there, same size and date), and a
// sample of them (the newest plus some at random, within a byte budget) is
// read on both sides and compared by SHA-256, which catches a copy that went
// bad on the disk. A mirror is also checked for files the original no longer
// has. Nothing is ever written to either side, and a disk that is not
// connected is never read (its folder would be the server's own drive).

type checkReport struct {
	SourceFiles int      `json:"sourceFiles"` // files in the original
	Present     int      `json:"present"`     // on the copy, same size and date
	NewSince    int      `json:"newSince"`    // added or changed in the original since the last copy started
	Missing     int      `json:"missing"`
	MissingList []string `json:"missingList,omitempty"` // the first few
	Different   int      `json:"different"`
	DiffList    []string `json:"differentList,omitempty"` // "path: why"
	Extra       int      `json:"extra"`                   // mirror only: on the copy, gone from the original
	ExtraList   []string `json:"extraList,omitempty"`
	Sampled     int      `json:"sampled"` // files compared byte for byte
	SampleBytes int64    `json:"sampleBytes"`
	SampleList  []string `json:"sampleList,omitempty"`
	Errors      []string `json:"errors,omitempty"`
	ErrorCount  int      `json:"errorCount"`
	Note        string   `json:"note,omitempty"`
}

const checkListMax = 20

func addListed(n *int, list *[]string, s string) {
	*n++
	if len(*list) < checkListMax {
		*list = append(*list, s)
	}
}

func (r *checkReport) fail(rel string, err error) {
	r.ErrorCount++
	if len(r.Errors) < checkListMax {
		if rel == "" {
			r.Errors = append(r.Errors, err.Error())
		} else {
			r.Errors = append(r.Errors, rel+": "+err.Error())
		}
	}
}

type copyCheck struct {
	ID         int64        `json:"id"`
	StartedAt  time.Time    `json:"startedAt"`
	FinishedAt *time.Time   `json:"finishedAt,omitempty"`
	Status     string       `json:"status"` // running, ok, problems, unavailable, failed
	Scheduled  bool         `json:"scheduled"`
	Report     *checkReport `json:"report,omitempty"`
}

// How much a check compares byte for byte. Tests make it smaller.
type checkLimits struct {
	Newest   int   // the newest files of the original
	Random   int   // and this many more at random
	MaxBytes int64 // read at most this much from each side
}

var checkCopyLimits = checkLimits{Newest: 20, Random: 80, MaxBytes: 2 << 30}

type checkFile struct {
	rel   string
	size  int64
	mtime int64
}

// errUnavailable: a disk is not connected; the check did not run.
type errUnavailable struct{ msg string }

func (e errUnavailable) Error() string { return e.msg }

// checkCopy compares a scheduled copy with its original.
func (s *Server) checkCopy(ctx context.Context, cj *copyJob, lim checkLimits, j *jobs.Job) (*checkReport, error) {
	rep := &checkReport{}
	srcRoot, err := s.copyRoot(cj.SrcDisk)
	if err != nil {
		return rep, errUnavailable{"The original's disk is not connected: " + err.Error()}
	}
	dstRoot, err := s.copyRoot(cj.DstDisk)
	if err != nil {
		return rep, errUnavailable{"The backup disk is not connected: " + err.Error()}
	}
	src, err := fsx.Resolve(srcRoot, cj.SrcPath)
	if err != nil {
		return rep, err
	}
	dst, err := fsx.Resolve(dstRoot, cj.DstPath)
	if err != nil {
		return rep, err
	}
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return rep, fmt.Errorf("the folder that is copied (%s/%s) is gone", cj.SrcDisk, cj.SrcPath)
	}
	dstThere := true
	if fi, err := os.Stat(dst); err != nil || !fi.IsDir() {
		dstThere = false // every file is missing
		rep.Note = "The copy's folder is not there."
	}
	stillMounted := func() error {
		if !s.Cfg.RequireMount {
			return nil
		}
		for _, d := range [][2]string{{cj.SrcDisk, srcRoot}, {cj.DstDisk, dstRoot}} {
			if !disks.IsMountPoint(d[1]) {
				return errUnavailable{fmt.Sprintf("The disk %s was disconnected during the check.", d[0])}
			}
		}
		return nil
	}
	// Files changed in the original after the last copy started are the next
	// copy's job, not a problem with this one.
	var since int64
	if cj.LastStart != nil {
		since = cj.LastStart.Unix()
	}

	// 1. Every file of the original: on the copy, same size and date?
	var newest []checkFile // the newest present files, newest first
	var random []checkFile // a uniform sample of the others (reservoir)
	seen := 0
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
		if d.IsDir() {
			return stillMounted()
		}
		info, err := d.Info()
		if err != nil {
			rep.fail(rel, err)
			return nil
		}
		if !info.Mode().IsRegular() && info.Mode()&fs.ModeSymlink == 0 {
			return nil // devices, sockets: not copied
		}
		rep.SourceFiles++
		if since > 0 && (info.ModTime().Unix() >= since || changedAt(info) >= since) {
			rep.NewSince++
			return nil
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		ti, err := os.Lstat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			addListed(&rep.Missing, &rep.MissingList, rel)
			return nil
		case err != nil:
			rep.fail(rel, err)
			return nil
		case ti.IsDir():
			addListed(&rep.Different, &rep.DiffList, rel+": a folder is in its place on the copy")
			return nil
		case !sameFile(p, info, target, ti):
			addListed(&rep.Different, &rep.DiffList, rel+": "+sizeDateDiff(info, ti))
			return nil
		}
		rep.Present++
		if !info.Mode().IsRegular() {
			return nil // a link: compared by its target above
		}
		f := checkFile{rel: rel, size: info.Size(), mtime: info.ModTime().UnixNano()}
		// Keep the newest few; what drops out of them may go to the random sample.
		if lim.Newest > 0 {
			i := sort.Search(len(newest), func(i int) bool { return newest[i].mtime < f.mtime })
			newest = append(newest, checkFile{})
			copy(newest[i+1:], newest[i:])
			newest[i] = f
			if len(newest) <= lim.Newest {
				return nil
			}
			f = newest[len(newest)-1]
			newest = newest[:len(newest)-1]
		}
		seen++
		if len(random) < lim.Random {
			random = append(random, f)
		} else if k := rand.IntN(seen); k < lim.Random {
			random[k] = f
		}
		return nil
	})
	if err != nil {
		return rep, err
	}

	// 2. A mirror has nothing the original lacks.
	if cj.Mode == "mirror" && dstThere {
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
			if d.IsDir() {
				if err := stillMounted(); err != nil {
					return err
				}
			}
			_, err := os.Lstat(filepath.Join(src, filepath.FromSlash(rel)))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				name := rel
				if d.IsDir() {
					name += "/"
				}
				addListed(&rep.Extra, &rep.ExtraList, name)
				if d.IsDir() {
					return fs.SkipDir
				}
			case err != nil:
				rep.fail(rel, err)
			}
			return nil
		})
		if err != nil {
			return rep, err
		}
	}

	// 3. The sample, byte for byte: the newest files first, then the others.
	sort.Slice(random, func(a, b int) bool { return random[a].rel < random[b].rel })
	sample := append(newest, random...)
	budget := lim.MaxBytes
	if j != nil {
		var total int64
		for _, f := range sample {
			total += f.size
		}
		j.SetTotals(int64(len(sample)), min(total, budget))
	}
	for _, f := range sample {
		if f.size > budget {
			continue // too big for what is left: smaller files instead
		}
		if err := stillMounted(); err != nil {
			return rep, err
		}
		budget -= f.size
		a, err := hashFile(ctx, filepath.Join(src, filepath.FromSlash(f.rel)), j)
		if err == nil {
			var b string
			b, err = hashFile(ctx, filepath.Join(dst, filepath.FromSlash(f.rel)), nil)
			if err == nil && a != b {
				addListed(&rep.Different, &rep.DiffList, f.rel+": the contents differ")
			}
		}
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		if err != nil {
			rep.fail(f.rel, err)
			continue
		}
		rep.Sampled++
		rep.SampleBytes += f.size
		rep.SampleList = append(rep.SampleList, f.rel)
		if j != nil {
			j.Add(0, true)
		}
	}
	if rep.SourceFiles == 0 {
		rep.Note = "The folder that is copied is empty."
	}
	return rep, nil
}

func hashFile(ctx context.Context, p string, j *jobs.Job) (string, error) {
	f, err := os.Open(p) // read only
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 256<<10)
	for {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if j != nil && n > 0 {
			j.Add(int64(n), false)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// changedAt is when a file's inode last changed (a file moved in keeps its
// old date but gets a new change time), or 0 where it isn't known.
func changedAt(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Ctim.Sec
	}
	return 0
}

func sizeDateDiff(a, b fs.FileInfo) string {
	if a.Mode()&fs.ModeSymlink != 0 || b.Mode()&fs.ModeSymlink != 0 {
		return "the link differs on the copy"
	}
	if a.Size() != b.Size() {
		return fmt.Sprintf("the size differs on the copy (%d bytes, original %d)", b.Size(), a.Size())
	}
	return "the date differs on the copy"
}

func checkStatus(rep *checkReport, err error) string {
	var un errUnavailable
	switch {
	case errors.As(err, &un):
		rep.Note = un.msg
		return "unavailable"
	case err != nil:
		rep.fail("", err)
		return "failed"
	case rep.Missing+rep.Different+rep.Extra+rep.ErrorCount > 0:
		return "problems"
	}
	return "ok"
}

// runBackupCheck checks one copy and stores the result.
func (s *Server) runBackupCheck(ctx context.Context, cj *copyJob, scheduled bool, j *jobs.Job) (*copyCheck, error) {
	if !s.copyChecks.start(cj.ID) {
		return nil, errors.New("this copy is already being checked")
	}
	defer s.copyChecks.done(cj.ID)
	if s.copies.isRunning(cj.ID) {
		return nil, errors.New("the copy is running now: check it when it has finished")
	}
	start := time.Now()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO copy_checks(job_id, started_at, status, scheduled) VALUES (?,?,'running',?)`, cj.ID, start.Unix(), scheduled)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	rep, cerr := s.checkCopy(ctx, cj, checkCopyLimits, j)
	status := checkStatus(rep, cerr)
	end := time.Now()
	b, _ := json.Marshal(rep)
	s.DB.Exec(`UPDATE copy_checks SET finished_at = ?, status = ?, report = ? WHERE id = ?`, end.Unix(), status, string(b), id)
	// Keep the last ten checks of each copy.
	s.DB.Exec(`DELETE FROM copy_checks WHERE job_id = ? AND id NOT IN (SELECT id FROM copy_checks WHERE job_id = ? ORDER BY id DESC LIMIT 10)`, cj.ID, cj.ID)
	slog.Info("backup check", "job", cj.ID, "status", status, "missing", rep.Missing, "different", rep.Different, "extra", rep.Extra, "sampled", rep.Sampled)
	return &copyCheck{ID: id, StartedAt: start, FinishedAt: &end, Status: status, Scheduled: scheduled, Report: rep}, nil
}

// lastChecks returns the latest finished or running check of each copy.
func (s *Server) lastChecks(ctx context.Context) map[int64]*copyCheck {
	out := map[int64]*copyCheck{}
	rows, err := s.DB.QueryContext(ctx, `SELECT c.id, c.job_id, c.started_at, c.finished_at, c.status, c.scheduled, c.report FROM copy_checks c
		WHERE c.id = (SELECT MAX(id) FROM copy_checks WHERE job_id = c.job_id)`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c copyCheck
		var job, started int64
		var finished sql.NullInt64
		var report string
		if rows.Scan(&c.ID, &job, &started, &finished, &c.Status, &c.Scheduled, &report) != nil {
			continue
		}
		c.StartedAt = time.Unix(started, 0)
		if finished.Valid {
			t := time.Unix(finished.Int64, 0)
			c.FinishedAt = &t
		}
		if report != "" {
			c.Report = &checkReport{}
			json.Unmarshal([]byte(report), c.Report)
		}
		if c.Status == "running" && !s.copyChecks.isRunning(job) {
			c.Status = "failed" // Browsy stopped during the check
			c.Report = &checkReport{Note: "Browsy stopped during the check.", ErrorCount: 1}
		}
		out[job] = &c
	}
	return out
}

// copyJobCheck: "Check now" on a scheduled copy, in the background.
func (s *Server) copyJobCheck(w http.ResponseWriter, r *http.Request) {
	cj, ok := s.loadCopyJob(w, r)
	if !ok {
		return
	}
	if s.copyChecks.isRunning(cj.ID) {
		fail(w, http.StatusConflict, "this copy is already being checked")
		return
	}
	if s.copies.isRunning(cj.ID) {
		fail(w, http.StatusConflict, "the copy is running now: check it when it has finished")
		return
	}
	job := s.Jobs.Submit(userFrom(r).ID, "copycheck", fmt.Sprintf("Checking the copy “%s”", cj.Name), func(ctx context.Context, j *jobs.Job) error {
		_, err := s.runBackupCheck(ctx, cj, false, j)
		return err
	})
	s.audit(r, "copyjob_check", cj.SrcDisk, cj.SrcPath, map[string]any{"id": cj.ID, "name": cj.Name})
	writeJSON(w, http.StatusAccepted, job)
}

// ---- weekly ----

const backupRoundKey = "backup_checks"

// runBackupChecks checks every scheduled copy once a week, early in the
// morning (after the night's copies), and mails a report.
func (s *Server) runBackupChecks(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if time.Now().Hour() != 5 {
			continue
		}
		var raw string
		var last struct{ At int64 }
		if s.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, backupRoundKey).Scan(&raw) == nil {
			json.Unmarshal([]byte(raw), &last)
		}
		if time.Since(time.Unix(last.At, 0)) < 6*24*time.Hour+12*time.Hour {
			continue
		}
		b, _ := json.Marshal(map[string]int64{"at": time.Now().Unix()})
		s.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, backupRoundKey, string(b))
		s.backupCheckRound(ctx)
	}
}

type roundResult struct {
	Job   *copyJob
	Check *copyCheck
	Err   error
}

// backupCheckRound checks the copies that are on a schedule and have run,
// then reports: the full report by email, and a short alert on the other
// channels when something is wrong. Nothing is sent when no alert channel
// is set up.
func (s *Server) backupCheckRound(ctx context.Context) []roundResult {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+copyJobCols+` FROM copy_jobs WHERE enabled = 1 AND last_start IS NOT NULL ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil
	}
	var list []*copyJob
	for rows.Next() {
		if j, err := scanCopyJob(rows); err == nil {
			list = append(list, j)
		}
	}
	rows.Close()
	var results []roundResult
	for _, cj := range list {
		if ctx.Err() != nil {
			return results
		}
		c, err := s.runBackupCheck(ctx, cj, true, nil)
		results = append(results, roundResult{Job: cj, Check: c, Err: err})
	}
	if len(results) == 0 {
		return results
	}
	set := s.Notify.Load(ctx)
	title, body, bad := backupReport(results, s.Cfg.BaseURL)
	if set.SMTPHost != "" && set.MailTo != "" {
		mailOnly := notify.Settings{SMTPHost: set.SMTPHost, SMTPPort: set.SMTPPort, SMTPUser: set.SMTPUser, SMTPPass: set.SMTPPass, MailFrom: set.MailFrom, MailTo: set.MailTo}
		if err := s.Notify.SendWith(ctx, mailOnly, notify.Message{Title: title, Body: body, Level: min(bad, 1)}); err != nil {
			slog.Warn("backup check: sending the weekly report failed", "err", err)
		}
	}
	if bad > 0 {
		others := set
		others.SMTPHost = "" // the email went above
		if len(others.Channels()) > 0 {
			if err := s.Notify.SendWith(ctx, others, notify.Message{Title: title, Body: body, Level: 1}); err != nil {
				slog.Warn("backup check: alert failed", "err", err)
			}
		}
	}
	return results
}

// backupReport writes the weekly report. bad counts the copies with problems.
func backupReport(results []roundResult, baseURL string) (title, body string, bad int) {
	var b strings.Builder
	for _, r := range results {
		fmt.Fprintf(&b, "%s (%s → %s)\n", r.Job.Name, copyPlace(r.Job.SrcDisk, r.Job.SrcPath), copyPlace(r.Job.DstDisk, r.Job.DstPath))
		switch {
		case r.Err != nil:
			fmt.Fprintf(&b, "  Not checked: %s\n", r.Err)
		case r.Check.Status == "ok":
			rep := r.Check.Report
			fmt.Fprintf(&b, "  OK: all %d files are on the copy; %d compared byte for byte (%s).\n", rep.Present, rep.Sampled, humanSize(rep.SampleBytes))
		case r.Check.Status == "unavailable":
			bad++
			fmt.Fprintf(&b, "  Not checked: %s\n", r.Check.Report.Note)
		case r.Check.Status == "failed":
			bad++
			fmt.Fprintf(&b, "  The check failed: %s\n", strings.Join(r.Check.Report.Errors, "; "))
		default:
			bad++
			rep := r.Check.Report
			fmt.Fprintf(&b, "  PROBLEMS: %d missing on the copy, %d different, %d extra, %d unreadable.\n", rep.Missing, rep.Different, rep.Extra, rep.ErrorCount)
			for _, l := range [][]string{rep.MissingList, rep.DiffList} {
				for i, f := range l {
					if i == 5 {
						break
					}
					fmt.Fprintf(&b, "    %s\n", f)
				}
			}
			if rep.Note != "" {
				fmt.Fprintf(&b, "  %s\n", rep.Note)
			}
		}
		if r.Check != nil && r.Check.Report != nil && r.Check.Report.NewSince > 0 {
			fmt.Fprintf(&b, "  %d files changed since the last copy; the next copy takes them.\n", r.Check.Report.NewSince)
		}
		b.WriteString("\n")
	}
	if baseURL != "" {
		fmt.Fprintf(&b, "Details: %s/admin (Scheduled copies)\n", strings.TrimRight(baseURL, "/"))
	}
	title = "Weekly backup check: all copies match"
	if bad == 1 {
		title = "Weekly backup check: 1 copy needs a look"
	} else if bad > 1 {
		title = fmt.Sprintf("Weekly backup check: %d copies need a look", bad)
	}
	return title, b.String(), bad
}

func copyPlace(disk, p string) string {
	if p == "" {
		return disk
	}
	return disk + "/" + p
}

func humanSize(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 || f >= 100 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
