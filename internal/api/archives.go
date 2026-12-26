package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/GatoSerio/browsy/internal/archive"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/jobs"
)

// Archives: look inside, open one entry, extract (to a new folder, as a
// job) and create (from a selection, as a job). Plus file properties.

const (
	maxArchiveList = 20000
	// Files and folders one extraction may make. The whole list is read
	// first, for the progress bar and the space check.
	maxExtractEntries = 100000
)

func (s *Server) archiveList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	f, ok := archive.Detect(abs)
	if !ok {
		fail(w, http.StatusUnsupportedMediaType, archive.ErrUnsupported.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	list, truncated, err := archive.List(ctx, abs, maxArchiveList)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	var total int64
	files := 0
	for _, e := range list {
		if !e.IsDir {
			files++
			if e.Size > 0 {
				total += e.Size
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"format": f, "entries": list, "truncated": truncated, "files": files, "totalSize": total,
	})
}

// archiveRaw streams one file from inside an archive (inline, sandboxed like
// any file Browsy serves, or as a download).
func (s *Server) archiveRaw(w http.ResponseWriter, r *http.Request) {
	if refuseAsCode(w, r) {
		return
	}
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	name := archive.CleanName(q.Get("entry"))
	if name == "" {
		fail(w, http.StatusBadRequest, "invalid entry")
		return
	}
	rc, e, err := archive.Open(r.Context(), abs, name)
	if errors.Is(err, archive.ErrNotFound) {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	defer rc.Close()
	base := path.Base(name)
	h := w.Header()
	h.Set("Content-Type", fileType(base))
	h.Set("Content-Security-Policy", fileCSP)
	disp := "inline"
	if q.Get("download") == "1" {
		disp = "attachment"
	}
	h.Set("Content-Disposition", contentDisposition(disp, base))
	h.Set("Cache-Control", "private, no-cache")
	if e.Size >= 0 {
		h.Set("Content-Length", fmt.Sprint(e.Size))
	}
	io.Copy(w, rc)
}

// freeSpace of the filesystem holding p.
func freeSpace(p string) int64 {
	var st unix.Statfs_t
	if unix.Statfs(p, &st) != nil {
		return 0
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

// archiveStem is the folder name an archive extracts to ("photos.tar.gz" → "photos").
func archiveStem(name string) string {
	if f, ok := archive.Detect(name); ok {
		if s := name[:len(name)-len(f.Name)-1]; s != "" {
			return s
		}
	}
	return name + " (extracted)"
}

func (s *Server) archiveExtract(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk    string   `json:"disk"`
		Path    string   `json:"path"`    // the archive
		Entries []string `json:"entries"` // empty: everything
	}
	if !readJSON(w, r, &req) {
		return
	}
	_, abs, ok := s.resolve(w, r, req.Disk, req.Path, Read)
	if !ok {
		return
	}
	if _, ok := archive.Detect(abs); !ok {
		fail(w, http.StatusUnsupportedMediaType, archive.ErrUnsupported.Error())
		return
	}
	var only []string
	for _, e := range req.Entries {
		n := archive.CleanName(e)
		if n == "" {
			fail(w, http.StatusBadRequest, "invalid entry: "+e)
			return
		}
		only = append(only, n)
	}
	// Extracted into a new folder next to the archive.
	dirRel := path.Dir("/" + req.Path)[1:]
	root, dirAbs, ok := s.resolve(w, r, req.Disk, dirRel, Write)
	if !ok {
		return
	}
	u := userFrom(r)
	room, qe := s.quotaRoom(r.Context(), u, req.Disk, relTo(root, dirAbs))
	if room == 0 {
		failQuota(w, qe)
		return
	}
	// Names closed to the person count as taken, so the folder's name
	// tells nothing of what is hidden here, and nothing lands in one.
	folder, err := s.uniqueOpenName(u, req.Disk, relTo(root, dirAbs), dirAbs, archiveStem(filepath.Base(abs)))
	if err != nil {
		failErr(w, err)
		return
	}
	dest := filepath.Join(dirAbs, folder)
	if err := os.Mkdir(dest, 0o755); err != nil {
		failErr(w, err)
		return
	}
	rel := relTo(root, dirAbs)
	s.audit(r, "extract", req.Disk, relTo(root, abs), map[string]any{"to": folder, "entries": len(only)})
	job := s.Jobs.Submit(u.ID, "extract", fmt.Sprintf("Extract %s to %s", filepath.Base(abs), folder), func(ctx context.Context, j *jobs.Job) error {
		defer s.changed(req.Disk, rel)
		// Declared sizes give the progress bar (and an early "won't fit").
		list, truncated, err := archive.List(ctx, abs, maxExtractEntries)
		if err != nil {
			os.Remove(dest)
			return err
		}
		if truncated {
			os.Remove(dest)
			return archive.ErrTooMany
		}
		// Nothing may land on a name closed to them further down: the
		// folder is new, but a path inside it can be closed already.
		closed := s.closedBelow(u, req.Disk, path.Join(rel, folder))
		var files, bytes int64
		sized := true // every file says how big it is
		for _, e := range list {
			if len(only) != 0 && !matches(e.Name, only) {
				continue
			}
			if closedHit(closed, e.Name) {
				os.Remove(dest)
				return errClosedName
			}
			if !e.IsDir {
				files++
				if e.Size > 0 {
					bytes += e.Size
				} else if e.Size < 0 {
					sized = false
				}
			}
		}
		// Also what is written counts: declared sizes can be missing (a
		// single .gz file). The room is measured again: the job may have
		// waited for others.
		room, qe := s.quotaRoom(ctx, u, req.Disk, rel)
		if room == 0 {
			os.Remove(dest)
			return qe
		}
		if room >= 0 && bytes > room {
			os.Remove(dest)
			return qe
		}
		// The room is taken, not only checked, as uploads take theirs
		// (upload.go): extractions and uploads side by side can't all
		// count on the same free space or space limit. With every size
		// known, that is what is taken (and all that may be written: zip
		// and tar check sizes as they read). Without (a single .gz), room
		// is taken a step at a time as the output grows, so one extraction
		// doesn't hold all the free space while it runs; it may still
		// write up to all the room there is.
		diskKey := "disk:" + req.Disk
		s.quota.reserve.Lock()
		free := max(0, freeSpace(dest)-64<<20-s.writing.get(diskKey)) // keep a little room
		limit := bytes
		if !sized {
			limit = free
			if room >= 0 {
				limit = min(limit, room)
			}
		}
		want := limit
		if !sized {
			want = min(limit, extractStep)
		}
		if want > free || free == 0 {
			s.quota.reserve.Unlock()
			os.Remove(dest)
			return fmt.Errorf("needs %s but only %s is free", fmtBytes(want), fmtBytes(free))
		}
		s.writing.adjust(want, diskKey)
		s.quota.reserve.Unlock()
		var onDisk int64 // written, so counted by the disk itself
		held := want     // disk room taken so far
		defer func() { s.writing.adjust(-(held - onDisk), diskKey) }()
		quotaDone, err := s.reserveQuota(ctx, u, req.Disk, rel, want)
		if err != nil {
			os.Remove(dest)
			return err
		}
		quotaDones := []func(int64){quotaDone}
		quotaHeld := []int64{want}
		var written int64
		defer func() {
			// What was written is counted once, against the first steps.
			left := written
			for i, done := range quotaDones {
				k := min(left, quotaHeld[i])
				left -= k
				done(k)
			}
		}()
		// grow takes another step of room, or stops the extraction.
		xctx, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		grow := func() {
			n := min(extractStep, limit-held)
			if n <= 0 {
				return
			}
			s.quota.reserve.Lock()
			free := max(0, freeSpace(dest)-64<<20-s.writing.get(diskKey))
			if n > free {
				s.quota.reserve.Unlock()
				stop(fmt.Errorf("the disk is full: only %s is free", fmtBytes(free)))
				return
			}
			s.writing.adjust(n, diskKey)
			held += n
			s.quota.reserve.Unlock()
			done, err := s.reserveQuota(ctx, u, req.Disk, rel, n)
			if err != nil {
				stop(err)
				return
			}
			quotaDones = append(quotaDones, done)
			quotaHeld = append(quotaHeld, n)
		}
		j.SetTotals(files, bytes)
		prog := func(n int64, done bool) {
			written += n
			if give := min(n, held-onDisk); give > 0 {
				onDisk += give
				s.writing.adjust(-give, diskKey)
			}
			if !sized && written > held-extractStep/2 && xctx.Err() == nil {
				grow()
			}
			j.Add(n, done)
		}
		refuse := func(name string) error {
			if closedHit(closed, name) {
				return errClosedName
			}
			return nil
		}
		_, err = archive.Extract(xctx, abs, dest, only, archive.Limits{MaxBytes: limit, MaxFiles: maxExtractEntries, Refuse: refuse}, prog)
		if err != nil {
			os.RemoveAll(dest) // nothing half-extracted left behind
			written = 0
			if cause := context.Cause(xctx); cause != nil && ctx.Err() == nil {
				err = cause // stopped by grow: say why
			}
		}
		if errors.Is(err, archive.ErrTooBig) && room >= 0 && limit >= room {
			return qe
		}
		return err
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job, "folder": folder})
}

// extractStep is how much room an extraction of unknown size takes at a
// time.
const extractStep = 64 << 20

func matches(name string, only []string) bool {
	for _, o := range only {
		if name == o || strings.HasPrefix(name, o+"/") {
			return true
		}
	}
	return false
}

func fmtBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func (s *Server) archiveCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk   string   `json:"disk"`
		Dir    string   `json:"dir"`
		Names  []string `json:"names"`
		Format string   `json:"format"` // zip | tar.gz
		Name   string   `json:"name"`   // archive name; default from the selection
	}
	if !readJSON(w, r, &req) || !validNames(w, req.Names) {
		return
	}
	ext, ok := archive.CreateFormats[req.Format]
	if !ok {
		fail(w, http.StatusBadRequest, "format must be zip or tar.gz")
		return
	}
	root, dirAbs, ok := s.resolve(w, r, req.Disk, req.Dir, Write)
	if !ok {
		return
	}
	name := req.Name
	if name == "" {
		name = req.Names[0]
		if len(req.Names) > 1 {
			name = filepath.Base(dirAbs)
			if relTo(root, dirAbs) == "" {
				name = req.Disk
			}
		}
	}
	if !strings.HasSuffix(strings.ToLower(name), ext) {
		name += ext
	}
	if err := fsx.ValidName(name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var items []string
	canonNames(dirAbs, req.Names)
	for _, n := range req.Names {
		p := filepath.Join(dirAbs, n)
		if _, err := os.Lstat(p); err != nil {
			fail(w, http.StatusNotFound, "not found: "+n)
			return
		}
		if !s.checkTree(w, r, req.Disk, path.Join(relTo(root, dirAbs), n), Read) {
			return
		}
		items = append(items, p)
	}
	u := userFrom(r)
	rel := relTo(root, dirAbs)
	s.audit(r, "compress", req.Disk, rel, map[string]any{"names": req.Names, "format": req.Format, "name": name})
	job := s.Jobs.Submit(u.ID, "compress", "Compress to "+name, func(ctx context.Context, j *jobs.Job) error {
		defer s.changed(req.Disk, rel)
		var files, bytes int64
		for _, it := range items {
			f, b, err := fsx.Totals(ctx, it)
			if err != nil {
				return err
			}
			files, bytes = files+f, bytes+b
		}
		j.SetTotals(files, bytes)
		// Written to the disk's temp folder and moved into place when done,
		// so a half-written archive never shows up.
		tmpDir := filepath.Join(root, fsx.TmpDir)
		if err := os.MkdirAll(tmpDir, 0o700); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(tmpDir, "archive-*")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		err = archive.Create(ctx, tmp, req.Format, items, req.Names, j.Add)
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		os.Chmod(tmp.Name(), 0o644)
		if fi, err := os.Stat(tmp.Name()); err == nil {
			if err := s.checkQuota(ctx, u, req.Disk, path.Join(rel, name), fi.Size()); err != nil {
				return err
			}
		}
		free, err := s.uniqueOpenName(u, req.Disk, rel, dirAbs, name)
		if err != nil {
			return err
		}
		final := filepath.Join(dirAbs, free)
		if err := os.Rename(tmp.Name(), final); err != nil {
			if !errors.Is(err, unix.EXDEV) {
				return err
			}
			return copyInto(tmp.Name(), final)
		}
		return nil
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job, "name": name})
}

func copyInto(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

// fsStat: details for the properties panel. Folder sizes come from the
// index when it is up to date, otherwise from a walk (cut short after a while).
func (s *Server) fsStat(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk := q.Get("disk")
	root, abs, ok := s.resolve(w, r, disk, q.Get("path"), Read)
	if !ok {
		return
	}
	info, err := os.Lstat(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	rel := relTo(root, abs)
	out := map[string]any{
		"name": filepath.Base(abs), "path": rel, "isDir": info.IsDir(), "size": info.Size(),
		"mtime": info.ModTime().UTC(), "isLink": info.Mode()&fs.ModeSymlink != 0,
	}
	if t, ok := statTimes(info); ok {
		out["atime"], out["ctime"] = t[0], t[1]
	}
	if f, ok := archive.Detect(abs); ok && !info.IsDir() {
		out["archive"] = f
	}
	// Totals count everything inside: only for folders the user can read
	// whole, so closed sub-folders give nothing away.
	if info.IsDir() && s.treeAccess(userFrom(r), disk, rel) >= Read {
		var size, files, dirs int64
		complete := true
		if u, err := s.Index.Usage(r.Context(), disk, rel, 0); err == nil && u.Indexed {
			size, files, dirs = u.Total.Size, u.Total.Files, u.Total.Dirs
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			defer cancel()
			base := realRoot(root)
			filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
				if ctx.Err() != nil {
					complete = false
					return filepath.SkipAll
				}
				if err != nil || p == abs {
					return nil
				}
				if fsx.IsInternal(relIn(base, p)) {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if d.IsDir() {
					dirs++
				} else if d.Type().IsRegular() {
					files++
					if i, err := d.Info(); err == nil {
						size += i.Size()
					}
				}
				return nil
			})
		}
		out["size"], out["files"], out["dirs"], out["complete"] = size, files, dirs, complete
	} else if info.IsDir() {
		out["counted"] = false
	}
	writeJSON(w, http.StatusOK, out)
}

// fsChecksum computes the SHA-256 of a file (cancelled if the client goes away).
func (s *Server) fsChecksum(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || info.IsDir() {
		fail(w, http.StatusBadRequest, "not a file")
		return
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if r.Context().Err() != nil {
			return
		}
		n, rerr := f.Read(buf)
		h.Write(buf[:n])
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			failErr(w, rerr)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"sha256": hex.EncodeToString(h.Sum(nil))})
}

// statTimes: last access and status-change times, where the system has them.
func statTimes(info os.FileInfo) ([2]time.Time, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return [2]time.Time{}, false
	}
	return [2]time.Time{time.Unix(st.Atim.Unix()).UTC(), time.Unix(st.Ctim.Unix()).UTC()}, true
}
