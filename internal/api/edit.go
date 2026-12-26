package api

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"syscall"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/fsx"
)

// Text files can be created and edited in the browser. A save names the
// version it started from (etag); if the file changed on disk meanwhile the
// save is refused, so two editors never silently overwrite each other.

// maxEditSize is the largest file the editor opens.
const maxEditSize = 2 << 20

func fileETag(info os.FileInfo) string {
	return fmt.Sprintf("%x-%x", info.ModTime().UnixNano(), info.Size())
}

// looksText: valid UTF-8 without NUL bytes.
func looksText(b []byte) bool {
	return utf8.Valid(b) && !bytes.ContainsRune(b, 0)
}

func (s *Server) fsTextGet(w http.ResponseWriter, r *http.Request) {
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
	info, err := f.Stat()
	if err != nil {
		failErr(w, err)
		return
	}
	if info.IsDir() {
		fail(w, http.StatusBadRequest, "is a folder")
		return
	}
	if info.Size() > maxEditSize {
		fail(w, http.StatusRequestEntityTooLarge, "too big to edit here (over 2 MB)")
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, maxEditSize+1))
	if err != nil {
		failErr(w, err)
		return
	}
	if !looksText(b) {
		fail(w, http.StatusUnsupportedMediaType, "not a text file")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"content":  string(b),
		"etag":     fileETag(info),
		"mtime":    info.ModTime().UTC(),
		"canWrite": s.accessAt(userFrom(r), q.Get("disk"), q.Get("path")) == Write,
	})
}

type textSaveReq struct {
	Disk    string `json:"disk"`
	Path    string `json:"path"`
	Content string `json:"content"`
	ETag    string `json:"etag"`  // the version the edit started from
	Force   bool   `json:"force"` // save even if the file changed meanwhile
}

func (s *Server) fsTextSave(w http.ResponseWriter, r *http.Request) {
	var req textSaveReq
	r.Body = http.MaxBytesReader(w, r.Body, 4*maxEditSize) // JSON escaping can grow it
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Content) > maxEditSize {
		fail(w, http.StatusRequestEntityTooLarge, "too big to save here (over 2 MB)")
		return
	}
	if !utf8.ValidString(req.Content) {
		fail(w, http.StatusBadRequest, "content is not valid text")
		return
	}
	root, abs, ok := s.resolve(w, r, req.Disk, req.Path, Write)
	if !ok {
		return
	}
	if relTo(root, abs) == "" {
		fail(w, http.StatusBadRequest, "invalid path")
		return
	}
	info, err := os.Lstat(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	if !info.Mode().IsRegular() {
		fail(w, http.StatusBadRequest, "not a regular file")
		return
	}
	if !req.Force && req.ETag != fileETag(info) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":    "the file changed since you opened it",
			"conflict": true,
			"etag":     fileETag(info),
			"mtime":    info.ModTime().UTC(),
		})
		return
	}
	if err := s.checkWrite(r.Context(), userFrom(r), req.Disk, relTo(root, abs), int64(len(req.Content))); err != nil {
		failErr(w, err)
		return
	}
	undo := s.keepVersion(userFrom(r).ID, req.Disk, abs)
	if err := writeFileAtomic(root, abs, []byte(req.Content), info.Mode().Perm()); err != nil {
		undo()
		failErr(w, err)
		return
	}
	info, err = os.Stat(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	rel := relTo(root, abs)
	s.audit(r, "edit", req.Disk, rel, map[string]int64{"size": info.Size()})
	s.addRecent(userFrom(r), req.Disk, rel, "edited")
	s.changed(req.Disk, path.Dir("/" + rel)[1:])
	writeJSON(w, http.StatusOK, map[string]any{"etag": fileETag(info), "mtime": info.ModTime().UTC()})
}

// writeFileAtomic replaces abs with data: written to the disk's temp folder,
// then renamed over the file, so a crash never leaves it half-written. If the
// file is on another filesystem than the disk root (a mount inside the disk),
// it is rewritten in place instead.
func writeFileAtomic(root, abs string, data []byte, perm os.FileMode) error {
	tmpDir := filepath.Join(root, fsx.TmpDir)
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return err
	}
	var rnd [8]byte
	rand.Read(rnd[:])
	tmp := filepath.Join(tmpDir, "edit-"+hex.EncodeToString(rnd[:]))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		os.Chmod(tmp, perm) // best effort: some disks (NTFS, exFAT) ignore modes
		err = os.Rename(tmp, abs)
		if errors.Is(err, syscall.EXDEV) {
			os.Remove(tmp)
			return os.WriteFile(abs, data, perm)
		}
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func (s *Server) fsNewFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk    string `json:"disk"`
		Dir     string `json:"dir"`
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := fsx.ValidName(req.Name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Content) > maxEditSize || !utf8.ValidString(req.Content) {
		fail(w, http.StatusBadRequest, "invalid content")
		return
	}
	root, dirAbs, ok := s.resolve(w, r, req.Disk, req.Dir, Write)
	if !ok || !s.checkNewName(w, r, req.Disk, path.Join(relTo(root, dirAbs), req.Name)) {
		return
	}
	if err := s.checkWrite(r.Context(), userFrom(r), req.Disk, path.Join(relTo(root, dirAbs), req.Name), int64(len(req.Content))); err != nil {
		failErr(w, err)
		return
	}
	p := filepath.Join(dirAbs, req.Name)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		fail(w, http.StatusConflict, "an item with that name already exists")
		return
	}
	if err != nil {
		failErr(w, err)
		return
	}
	_, err = f.WriteString(req.Content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		failErr(w, err)
		return
	}
	info, err := os.Stat(p)
	if err != nil {
		failErr(w, err)
		return
	}
	rel := relTo(root, dirAbs)
	s.audit(r, "newfile", req.Disk, path.Join(rel, req.Name), nil)
	s.addRecent(userFrom(r), req.Disk, path.Join(rel, req.Name), "edited")
	s.changed(req.Disk, rel)
	writeJSON(w, http.StatusOK, map[string]any{"path": path.Join(rel, req.Name), "etag": fileETag(info)})
}
