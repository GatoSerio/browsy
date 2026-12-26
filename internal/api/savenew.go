package api

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"github.com/GatoSerio/browsy/internal/fsx"
)

// maxSaveNew is the largest file made in the browser (by the PDF tools) that
// can be saved in one request.
const maxSaveNew = 512 << 20

// fsSaveNew: POST /api/fs/save-new?disk=&dir=&name= with the file as the
// body saves it as a new file in dir. It never replaces anything: if the
// name is taken, it gets a number ("name (1).pdf"). Answers the name used.
func (s *Server) fsSaveNew(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk, name := q.Get("disk"), q.Get("name")
	if err := fsx.ValidName(name); err != nil || name[0] == '.' {
		fail(w, http.StatusBadRequest, "invalid name")
		return
	}
	n := r.ContentLength
	if n < 0 {
		fail(w, http.StatusLengthRequired, "the size of the file is needed")
		return
	}
	if n > maxSaveNew {
		fail(w, http.StatusRequestEntityTooLarge, "too big to save here (over 512 MB)")
		return
	}
	root, dirAbs, ok := s.resolve(w, r, disk, q.Get("dir"), Write)
	if !ok {
		return
	}
	if st, err := os.Stat(dirAbs); err != nil || !st.IsDir() {
		fail(w, http.StatusBadRequest, "not a folder")
		return
	}
	rel := relTo(root, dirAbs)
	u := userFrom(r)
	if !s.checkNewName(w, r, disk, path.Join(rel, name)) {
		return
	}
	if err := s.checkFileSize(r.Context(), u, n); err != nil {
		failErr(w, err)
		return
	}
	// Reserved while it arrives, as for other writes: saves side by side
	// can't all fit in the same free space.
	doneQuota, err := s.reserveQuota(r.Context(), u, disk, path.Join(rel, name), n)
	if err != nil {
		failErr(w, err)
		return
	}
	defer func() { doneQuota(0) }()
	r.Body = http.MaxBytesReader(w, r.Body, n)
	var f *os.File
	var final string
	for range 20 {
		var err error
		if final, err = s.uniqueOpenName(u, disk, rel, dirAbs, name); err != nil {
			failErr(w, err)
			return
		}
		f, err = os.OpenFile(filepath.Join(dirAbs, final), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			failErr(w, err)
			return
		}
	}
	if f == nil {
		fail(w, http.StatusConflict, "could not find a free name")
		return
	}
	p := filepath.Join(dirAbs, final)
	written, err := io.Copy(f, r.Body)
	if err == nil && written != n {
		err = io.ErrUnexpectedEOF
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) || errors.Is(err, io.ErrUnexpectedEOF) {
			fail(w, http.StatusBadRequest, "the file did not arrive whole")
			return
		}
		failErr(w, err)
		return
	}
	doneQuota(n)
	s.audit(r, "newfile", disk, path.Join(rel, final), map[string]int64{"size": n})
	s.addRecent(u, disk, path.Join(rel, final), "edited")
	s.changed(disk, rel)
	writeJSON(w, http.StatusOK, map[string]any{"name": final, "path": path.Join(rel, final)})
}
