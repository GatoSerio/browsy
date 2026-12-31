package api

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/jobs"
)

// Operations on directory entries (rename, delete, move...) resolve the parent
// folder and then join a validated single name onto it. This acts on a
// symlink itself rather than on whatever it points to.

type entry struct {
	Name   string    `json:"name"`
	IsDir  bool      `json:"isDir"`
	Size   int64     `json:"size"`
	MTime  time.Time `json:"mtime"`
	IsLink bool      `json:"isLink,omitempty"`
	// For a folder, from the index: Size and Files are everything below it,
	// when Sized. Not for folders with something inside the user may not open.
	Files int64 `json:"files,omitempty"`
	Sized bool  `json:"sized,omitempty"`
}

// folderSizeWait is how long a listing waits for folder totals that aren't
// computed yet; after that it goes without, and says so (sizesPending).
const folderSizeWait = 300 * time.Millisecond

func (s *Server) fsList(w http.ResponseWriter, r *http.Request) {
	disk, rel := r.URL.Query().Get("disk"), r.URL.Query().Get("path")
	root, abs, ok := s.resolveTo(w, r, disk, rel, Read, true)
	if !ok {
		return
	}
	relPath := relTo(root, abs)
	u := userFrom(r)
	p := s.permsFor(u)
	out, err := entriesIn(p, disk, relPath, abs)
	if err != nil {
		failErr(w, err)
		return
	}
	pending := s.addFolderSizes(p, disk, relPath, out)
	writeJSON(w, http.StatusOK, map[string]any{
		"disk":         disk,
		"path":         relPath,
		"sizesPending": pending,
		"canWrite":     s.accessAt(u, disk, relPath) == Write,
		"readOnly":     s.diskReadOnly(disk),
		"passThrough":  p.At(disk, relPath) < Read, // only the way to folders inside is shown
		"entries":      out,
	})
}

// entriesIn lists what a person sees in a folder.
func entriesIn(p *perms, disk, relPath, abs string) ([]entry, error) {
	des, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	out := make([]entry, 0, len(des))
	for _, de := range des {
		if relPath == "" && strings.HasPrefix(de.Name(), fsx.InternalPrefix) {
			continue
		}
		if !p.Shows(disk, path.Join(relPath, de.Name())) {
			continue // a folder this user may not open
		}
		info, err := de.Info()
		if err != nil {
			continue // vanished meanwhile
		}
		e := entry{Name: de.Name(), IsDir: info.IsDir(), Size: info.Size(), MTime: info.ModTime().UTC()}
		if info.Mode()&fs.ModeSymlink != 0 {
			e.IsLink = true
			if t, err := os.Stat(filepath.Join(abs, de.Name())); err == nil {
				e.IsDir, e.Size, e.MTime = t.IsDir(), t.Size(), t.ModTime().UTC()
			}
		}
		if e.IsDir {
			e.Size = 0
		}
		out = append(out, e)
	}
	return out, nil
}

// addFolderSizes fills in the folders' totals from the index. It says
// whether they're still being worked out (the list should ask again soon).
func (s *Server) addFolderSizes(p *perms, disk, rel string, out []entry) (pending bool) {
	hasDir := false
	for _, e := range out {
		hasDir = hasDir || (e.IsDir && !e.IsLink)
	}
	if !hasDir || s.Index == nil {
		return false
	}
	totals, ok := s.Index.FolderTotals(disk, folderSizeWait)
	if !ok {
		return totals == nil && s.Index.Scanned(disk)
	}
	for i := range out {
		e := &out[i]
		if !e.IsDir || e.IsLink {
			continue // a link to a folder is counted where the folder is, if at all
		}
		child := path.Join(rel, e.Name)
		if p.Tree(disk, child) < Read {
			continue // the total would tell about what they can't open
		}
		if a, ok := totals[child]; ok {
			e.Size, e.Files, e.Sized = a.Size, a.Files, true
		}
	}
	return false
}

// fsRaw streams a file with Range support (video seeking, resumable downloads).
func (s *Server) fsRaw(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	serveFile(w, r, abs, q.Get("download") == "1")
}

// serveFile streams a file with Range support, safe to show inline.
func serveFile(w http.ResponseWriter, r *http.Request, abs string, download bool) {
	serveFileAs(w, r, abs, filepath.Base(abs), download)
}

// fileCSP goes on every response that carries a user's file: it is
// sandboxed, so an HTML or SVG file can't run script in Browsy's origin,
// and only Browsy's own pages may frame it.
const fileCSP = "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'"

// codeDests are the Sec-Fetch-Dest values of a browser loading something
// to run or apply as code (scripts, workers, style sheets, ...).
var codeDests = map[string]bool{
	"script": true, "worker": true, "sharedworker": true, "serviceworker": true,
	"style": true, "audioworklet": true, "paintworklet": true, "manifest": true, "xslt": true,
}

// refuseAsCode answers 403 when the browser asks for a user's file to run
// it as code: after any script injection, a user's .js file must not
// become a service worker or script in Browsy's origin. It reports
// whether it answered.
func refuseAsCode(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Service-Worker") != "" || codeDests[strings.ToLower(r.Header.Get("Sec-Fetch-Dest"))] {
		fail(w, http.StatusForbidden, "files are not served as code")
		return true
	}
	return false
}

// fileType is the Content-Type a user's file is served with: from its
// name, but scripts and style sheets as plain text.
func fileType(name string) string {
	ct := mime.TypeByExtension(filepath.Ext(name))
	switch {
	case ct == "":
		return "application/octet-stream"
	case codeType(ct):
		return "text/plain; charset=utf-8"
	}
	return ct
}

// codeType reports Content-Types browsers run or apply as code.
func codeType(ct string) bool {
	t := strings.ToLower(ct)
	return strings.Contains(t, "javascript") || strings.Contains(t, "ecmascript") ||
		strings.Contains(t, "jscript") || strings.HasPrefix(t, "text/css")
}

// activeType reports names browsers may run as a page (HTML, SVG, XML,
// scripts). The network drive serves these as downloads.
func activeType(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm", ".xhtml", ".xht", ".shtml", ".svg", ".svgz", ".xml", ".xsl", ".xslt", ".js", ".mjs", ".mht", ".mhtml":
		return true
	}
	return false
}

// serveFileAs is serveFile with the name (and so the type) given apart.
func serveFileAs(w http.ResponseWriter, r *http.Request, abs, name string, download bool) {
	if refuseAsCode(w, r) {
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
	h := w.Header()
	h.Set("Content-Type", fileType(name))
	// Files come from users: never let one run scripts in Browsy's origin.
	h.Set("Content-Security-Policy", fileCSP)
	disp := "inline"
	if download {
		disp = "attachment"
	}
	h.Set("Content-Disposition", contentDisposition(disp, name))
	h.Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func contentDisposition(kind, name string) string {
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, kind, ascii, url.PathEscape(name))
}

// fsZip streams the selected entries of one folder as a zip (stored, not
// compressed: most big files are already compressed media).
func (s *Server) fsZip(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk, dir, names := q.Get("disk"), q.Get("dir"), uniq(q["name"])
	if len(names) == 0 {
		fail(w, http.StatusBadRequest, "nothing selected")
		return
	}
	root, dirAbs, ok := s.resolveTo(w, r, disk, dir, Read, true) // items are checked below
	if !ok {
		return
	}
	var items []string
	for _, n := range names {
		if fsx.ValidName(n) != nil {
			fail(w, http.StatusBadRequest, "invalid name")
			return
		}
		abs, err := fsx.Resolve(root, path.Join(relTo(root, dirAbs), n))
		if err != nil || fsx.IsInternal(relTo(root, abs)) {
			fail(w, http.StatusBadRequest, "invalid path")
			return
		}
		if !s.checkTree(w, r, disk, relTo(root, abs), Read) {
			return
		}
		items = append(items, abs)
	}
	streamZip(w, r, root, items, names)
}

// uniq drops repeated names, keeping the order.
func uniq(names []string) []string {
	seen := make(map[string]bool, len(names))
	out := names[:0:0]
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// streamZip writes the given files and folders (absolute paths on the disk
// at root, saved under names) as one zip download. Browsy's own folders
// (trash, versions, unfinished uploads) are left out.
func streamZip(w http.ResponseWriter, r *http.Request, root string, items, names []string) {
	zipName := "browsy-download.zip"
	if len(names) == 1 {
		zipName = names[0] + ".zip"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", zipName))
	zw := zip.NewWriter(w)
	defer zw.Close()
	// Each name once: repeating one would add it again and again, and the
	// zip keeps an index entry for every copy.
	seen := map[string]bool{}
	base := realRoot(root)
	for i, item := range items {
		name := names[i]
		if seen[name] {
			continue
		}
		seen[name] = true
		err := filepath.WalkDir(item, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			// WalkDir does not follow symlinks; skip them so a link cannot
			// pull in files from outside the disk.
			if !d.Type().IsRegular() && !d.IsDir() {
				return nil
			}
			if fsx.IsInternal(relIn(base, p)) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(item, p)
			zpath := path.Join(name, filepath.ToSlash(rel))
			info, err := d.Info()
			if err != nil {
				return err
			}
			hdr, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			hdr.Name = zpath
			if d.IsDir() {
				hdr.Name += "/"
				_, err = zw.CreateHeader(hdr)
				return err
			}
			hdr.Method = zip.Store
			dst, err := zw.CreateHeader(hdr)
			if err != nil {
				return err
			}
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(dst, f)
			return err
		})
		if err != nil {
			slog.Warn("zip aborted", "err", err)
			return // headers are sent; the client sees a truncated download
		}
	}
}

type mkdirReq struct {
	Disk string `json:"disk"`
	Dir  string `json:"dir"`
	Name string `json:"name"`
}

func (s *Server) fsMkdir(w http.ResponseWriter, r *http.Request) {
	var req mkdirReq
	if !readJSON(w, r, &req) {
		return
	}
	if err := fsx.ValidName(req.Name); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	root, dirAbs, ok := s.resolve(w, r, req.Disk, req.Dir, Write)
	if !ok || !s.checkNewName(w, r, req.Disk, path.Join(relTo(root, dirAbs), req.Name)) {
		return
	}
	if err := os.Mkdir(filepath.Join(dirAbs, req.Name), 0o755); err != nil {
		failErr(w, err)
		return
	}
	rel := relTo(root, dirAbs)
	s.audit(r, "mkdir", req.Disk, path.Join(rel, req.Name), nil)
	s.changed(req.Disk, rel)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) fsRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk string `json:"disk"`
		Dir  string `json:"dir"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if fsx.ValidName(req.From) != nil {
		fail(w, http.StatusBadRequest, "invalid name")
		return
	}
	if err := fsx.ValidName(req.To); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	root, dirAbs, ok := s.resolve(w, r, req.Disk, req.Dir, Write)
	if !ok {
		return
	}
	req.From = fsx.EntryName(dirAbs, req.From) // as stored, for the access check
	from, to := filepath.Join(dirAbs, req.From), filepath.Join(dirAbs, req.To)
	if _, err := os.Lstat(from); err != nil {
		failErr(w, err)
		return
	}
	rel := relTo(root, dirAbs)
	if !s.checkTree(w, r, req.Disk, path.Join(rel, req.From), Write) || !s.checkNewName(w, r, req.Disk, path.Join(rel, req.To)) ||
		!s.checkTreeLands(w, r, from, req.Disk, path.Join(rel, req.To)) {
		return
	}
	// Allow case-only renames ("a.JPG" → "a.jpg") on case-insensitive disks.
	if !strings.EqualFold(req.From, req.To) {
		if _, err := os.Lstat(to); err == nil {
			fail(w, http.StatusConflict, "an item with that name already exists")
			return
		}
	}
	if err := s.renameChecked(userFrom(r), root, from, to, req.Disk, path.Join(rel, req.To)); err != nil {
		failErr(w, err)
		return
	}
	s.Index.Moved(r.Context(), req.Disk, path.Join(rel, req.From), req.Disk, path.Join(rel, req.To))
	s.moveGrants(req.Disk, path.Join(rel, req.From), req.Disk, path.Join(rel, req.To), userFrom(r).IsAdmin())
	s.audit(r, "rename", req.Disk, path.Join(rel, req.From), map[string]string{"to": req.To})
	s.changed(req.Disk, rel)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// checkNewName: the user may put something at disk/rel. A name closed to
// them is refused the same way whether something has it or not, so they
// can't find out what is hidden in a folder they may change. Grants named
// in another case count too, for case-insensitive disks.
func (s *Server) checkNewName(w http.ResponseWriter, r *http.Request, disk, rel string) bool {
	if s.nameClosed(userFrom(r), disk, rel) {
		fail(w, http.StatusForbidden, errClosedName.Error())
		return false
	}
	return true
}

var errClosedName = errors.New("you can't use that name here")

// nameClosed: the user may not put something at disk/rel (see checkNewName).
func (s *Server) nameClosed(u *auth.User, disk, rel string) bool {
	rel = cleanRel(rel)
	closed := s.accessAt(u, disk, rel) < Write
	for _, g := range s.permsFor(u).grants {
		if !closed && g.disk == disk && strings.EqualFold(g.path, rel) {
			closed = s.accessAt(u, disk, g.path) < Write
		}
	}
	return closed
}

// uniqueOpenName is the name to give something new in the folder dirRel
// (dirAbs on disk): name, or "name (1)"... the first that is free and open
// to the user. A name closed to them is passed over whether something has
// it or not, so the name chosen tells nothing of what is hidden.
func (s *Server) uniqueOpenName(u *auth.User, disk, dirRel, dirAbs, name string) (string, error) {
	return fsx.UniqueNameSkip(dirAbs, name, func(cand string) bool {
		return s.nameClosed(u, disk, path.Join(dirRel, cand))
	})
}

// canonNames replaces names with how dir stores them, so that on
// case-insensitive disks access is checked on the real item.
func canonNames(dir string, names []string) {
	for i, n := range names {
		names[i] = fsx.EntryName(dir, n)
	}
}

type namesReq struct {
	Disk  string   `json:"disk"`
	Dir   string   `json:"dir"`
	Names []string `json:"names"`
}

func validNames(w http.ResponseWriter, names []string) bool {
	if len(names) == 0 {
		fail(w, http.StatusBadRequest, "nothing selected")
		return false
	}
	for _, n := range names {
		if fsx.ValidName(n) != nil {
			fail(w, http.StatusBadRequest, "invalid name: "+n)
			return false
		}
	}
	return true
}

func (s *Server) fsDelete(w http.ResponseWriter, r *http.Request) {
	var req namesReq
	if !readJSON(w, r, &req) || !validNames(w, req.Names) {
		return
	}
	root, dirAbs, ok := s.resolve(w, r, req.Disk, req.Dir, Write)
	if !ok {
		return
	}
	rel := relTo(root, dirAbs)
	canonNames(dirAbs, req.Names)
	for _, n := range req.Names {
		if !s.checkTree(w, r, req.Disk, path.Join(rel, n), Write) {
			return
		}
	}
	var errs []string
	ids := []string{} // in the trash, for "Undo"
	for _, n := range req.Names {
		id, err := s.deleteToTrash(r.Context(), userFrom(r).ID, req.Disk, root, rel, n)
		if err != nil {
			slog.Warn("trash", "name", n, "err", err)
			errs = append(errs, n+": "+err.Error())
			continue
		}
		ids = append(ids, id)
		s.audit(r, "delete", req.Disk, path.Join(rel, n), nil)
	}
	s.changed(req.Disk, rel)
	if len(errs) > 0 {
		fail(w, http.StatusInternalServerError, "some items could not be moved to trash: "+strings.Join(errs, "; "))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "trashIds": ids})
}

type transferReq struct {
	Op       string   `json:"op"` // copy | move
	Disk     string   `json:"disk"`
	Dir      string   `json:"dir"`
	Names    []string `json:"names"`
	DestDisk string   `json:"destDisk"`
	DestDir  string   `json:"destDir"`
	Conflict string   `json:"conflict"` // rename | skip | overwrite
}

func (s *Server) fsTransfer(w http.ResponseWriter, r *http.Request) {
	var req transferReq
	if !readJSON(w, r, &req) || !validNames(w, req.Names) {
		return
	}
	if req.Op != "copy" && req.Op != "move" {
		fail(w, http.StatusBadRequest, "op must be copy or move")
		return
	}
	switch req.Conflict {
	case "rename", "skip", "overwrite":
	case "":
		req.Conflict = "rename"
	default:
		fail(w, http.StatusBadRequest, "conflict must be rename, skip or overwrite")
		return
	}
	need := Read
	if req.Op == "move" {
		need = Write
	}
	srcRoot, srcDir, ok := s.resolveTo(w, r, req.Disk, req.Dir, need, need == Read)
	if !ok {
		return
	}
	dstRoot, dstDir, ok := s.resolve(w, r, req.DestDisk, req.DestDir, Write)
	if !ok {
		return
	}
	if info, err := os.Stat(dstDir); err != nil || !info.IsDir() {
		fail(w, http.StatusBadRequest, "destination is not a folder")
		return
	}
	canonNames(srcDir, req.Names)
	for _, n := range req.Names {
		src := filepath.Join(srcDir, n)
		if _, err := os.Lstat(src); err != nil {
			fail(w, http.StatusNotFound, "not found: "+n)
			return
		}
		if within(src, dstDir) {
			fail(w, http.StatusBadRequest, "cannot put a folder inside itself")
			return
		}
		if !s.checkTree(w, r, req.Disk, path.Join(relTo(srcRoot, srcDir), n), need) {
			return
		}
		// Nothing inside may land on a name closed to them further down
		// (whatever the conflict choice: those are about the top name).
		if !s.checkTreeLands(w, r, src, req.DestDisk, path.Join(relTo(dstRoot, dstDir), n)) {
			return
		}
		// Replacing puts what is there in the trash: the user must be able
		// to change all of it. A name closed to them is refused whether
		// something has it or not (as for a new folder); with rename or
		// skip it is treated as taken, so nothing is written into it.
		if req.Conflict == "overwrite" {
			if !s.checkNewName(w, r, req.DestDisk, path.Join(relTo(dstRoot, dstDir), n)) {
				return
			}
			if _, err := os.Lstat(filepath.Join(dstDir, n)); err == nil && !s.checkTree(w, r, req.DestDisk, path.Join(relTo(dstRoot, dstDir), fsx.EntryName(dstDir, n)), Write) {
				return
			}
		}
	}

	u := userFrom(r)
	srcRel, dstRel := relTo(srcRoot, srcDir), relTo(dstRoot, dstDir)
	verb := map[string]string{"copy": "Copy", "move": "Move"}[req.Op]
	dest := path.Join(req.DestDisk, dstRel)
	title := fmt.Sprintf("%s %d items to %s", verb, len(req.Names), dest)
	if len(req.Names) == 1 {
		title = fmt.Sprintf("%s %s to %s", verb, req.Names[0], dest)
	}
	// Space limits: what is copied, or moved into someone else's files, must fit.
	if req.Op == "copy" || !s.sameOwner(req.Disk, srcRel, req.DestDisk, dstRel) {
		if room, qe := s.quotaRoom(r.Context(), u, req.DestDisk, dstRel); room >= 0 {
			var need int64
			for _, n := range req.Names {
				need += treeBytes(filepath.Join(srcDir, n))
			}
			if need > room {
				failQuota(w, qe)
				return
			}
		}
	}
	s.audit(r, req.Op, req.Disk, srcRel, map[string]any{"names": req.Names, "toDisk": req.DestDisk, "toDir": dstRel, "conflict": req.Conflict})

	job := s.Jobs.Submit(u.ID, req.Op, title, func(ctx context.Context, j *jobs.Job) error {
		defer func() {
			s.changed(req.DestDisk, dstRel)
			if req.Op == "move" {
				s.changed(req.Disk, srcRel)
			}
		}()
		sameDev := fsx.SameDevice(srcDir, dstDir)
		// A move on the same disk is a rename: no bytes to count.
		if req.Op == "copy" || !sameDev {
			var files, bytes int64
			for _, n := range req.Names {
				f, b, err := fsx.Totals(ctx, filepath.Join(srcDir, n))
				if err != nil {
					return err
				}
				files, bytes = files+f, bytes+b
			}
			j.SetTotals(files, bytes)
		} else {
			j.SetTotals(int64(len(req.Names)), 0)
		}
		for _, n := range req.Names {
			if err := ctx.Err(); err != nil {
				return err
			}
			src := filepath.Join(srcDir, n)
			dst := filepath.Join(dstDir, n)
			if src == dst && req.Op == "move" {
				continue
			}
			closed := s.nameClosed(u, req.DestDisk, path.Join(dstRel, n))
			if _, err := os.Lstat(dst); err == nil || closed {
				switch {
				case req.Conflict == "skip":
					continue
				case req.Conflict == "rename" || src == dst:
					free, err := s.uniqueOpenName(u, req.DestDisk, dstRel, dstDir, n)
					if err != nil {
						return fmt.Errorf("%s: %w", n, err)
					}
					dst = filepath.Join(dstDir, free)
				case closed:
					return fmt.Errorf("%s: %w", n, errClosedName)
				case req.Conflict == "overwrite":
					// Checked again here: it may have appeared since the request.
					if s.treeAccess(u, req.DestDisk, path.Join(dstRel, fsx.EntryName(dstDir, n))) < Write {
						return fmt.Errorf("%s: you can't replace what is there", n)
					}
					// Overwritten items go to the trash, so this can be undone.
					if _, err := s.moveToTrash(ctx, u.ID, req.DestDisk, dstRoot, dstRel, n); err != nil {
						return fmt.Errorf("could not move existing %s to trash: %w", n, err)
					}
				}
			}
			// Checked again with the name it gets, and grants as they are now.
			if s.treeLandsClosed(u, src, req.DestDisk, path.Join(dstRel, filepath.Base(dst))) {
				return fmt.Errorf("%s: %w", n, errClosedName)
			}
			// The partial-copy cleanup below deletes dst, so it must be new.
			if _, err := os.Lstat(dst); err == nil {
				return fmt.Errorf("%s: destination appeared while working, nothing changed", n)
			}
			var err error
			top := path.Join(dstRel, filepath.Base(dst))
			switch {
			case req.Op == "move" && sameDev:
				err = s.renameChecked(u, dstRoot, src, dst, req.DestDisk, top)
				j.Add(0, true)
			case req.Op == "move":
				err = fsx.CopyTreeChecked(ctx, src, dst, false, true, j.Add, s.landsRefuser(u, req.DestDisk, top))
				if err == nil {
					err = os.RemoveAll(src)
				}
			default:
				err = fsx.CopyTreeChecked(ctx, src, dst, false, false, j.Add, s.landsRefuser(u, req.DestDisk, top))
			}
			if err != nil {
				if req.Op == "copy" || !sameDev {
					_ = os.RemoveAll(dst) // drop the partial copy; the source is untouched
				}
				return fmt.Errorf("%s: %w", n, err)
			}
			if req.Op == "move" {
				s.Index.Moved(ctx, req.Disk, path.Join(srcRel, n), req.DestDisk, path.Join(dstRel, filepath.Base(dst)))
				s.moveGrants(req.Disk, path.Join(srcRel, n), req.DestDisk, path.Join(dstRel, filepath.Base(dst)), u.IsAdmin())
			} else {
				s.copyGrants(req.Disk, path.Join(srcRel, n), req.DestDisk, path.Join(dstRel, filepath.Base(dst)), true, u.IsAdmin())
			}
		}
		return nil
	})
	writeJSON(w, http.StatusAccepted, job)
}

// within reports whether p is parent itself or inside it.
func within(parent, p string) bool {
	rel, err := filepath.Rel(parent, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}
