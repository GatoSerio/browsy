package api

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/sys/unix"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Resumable uploads: the client creates an upload, then sends the file in
// chunks with PATCH and an Upload-Offset header. If the connection drops, it
// asks for the current offset and continues from there. Chunks are written
// to <disk>/.browsy-tmp/<id> and the file is renamed into place at the end,
// so a half-uploaded file is never visible.

const maxChunk = 32 << 20

type upload struct {
	ID       string `json:"id"`
	UserID   int64  `json:"-"`
	Disk     string `json:"disk"`
	Dir      string `json:"dir"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Received int64  `json:"offset"`
	Conflict string `json:"-"`
	Touched  int64  `json:"-"` // last real progress, unix time
	link     bool   // made through an upload link
	// The uploader's folder (from the disk's root) and its inode, when an
	// upload link made it: see dropMadeFolder.
	madeDir string
	madeIno uint64
}

func (s *Server) uploadCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk     string `json:"disk"`
		Dir      string `json:"dir"`
		Name     string `json:"name"` // may include sub-folders for folder uploads: "Trip/day1/a.jpg"
		Size     int64  `json:"size"`
		Conflict string `json:"conflict"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	parts := strings.Split(req.Name, "/")
	if len(parts) > 32 {
		fail(w, http.StatusBadRequest, "path too deep")
		return
	}
	for _, p := range parts {
		if err := fsx.ValidName(p); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.Size < 0 {
		fail(w, http.StatusBadRequest, "bad size")
		return
	}
	if req.Conflict != "overwrite" && req.Conflict != "skip" {
		req.Conflict = "rename"
	}
	root, dirAbs, ok := s.resolve(w, r, req.Disk, req.Dir, Write)
	if !ok {
		return
	}
	if info, err := os.Stat(dirAbs); err != nil || !info.IsDir() {
		fail(w, http.StatusBadRequest, "destination is not a folder")
		return
	}
	u := &upload{ID: randomID(), UserID: userFrom(r).ID, Disk: req.Disk, Dir: relTo(root, dirAbs),
		Name: req.Name, Size: req.Size, Conflict: req.Conflict}
	// The file may land in a sub-folder with its own access, and the
	// sub-folders in its name may be symlinks: check where it really goes.
	if _, _, ok := s.resolve(w, r, req.Disk, path.Join(u.Dir, u.Name), Write); !ok {
		return
	}
	if !s.checkNewName(w, r, req.Disk, path.Join(u.Dir, u.Name)) {
		return
	}
	// A name with folders ("INNER/x.txt") may name a closed folder in
	// another case, which a case-insensitive disk would make or use.
	if closedHit(s.closedBelow(userFrom(r), req.Disk, u.Dir), u.Name) {
		fail(w, http.StatusForbidden, errClosedName.Error())
		return
	}

	if req.Conflict == "skip" {
		if _, err := os.Lstat(filepath.Join(dirAbs, filepath.FromSlash(req.Name))); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"skipped": true})
			return
		}
	}
	if s.openUploads(r.Context(), u.UserID) >= maxOpenUploads {
		fail(w, http.StatusTooManyRequests, "too many unfinished uploads: finish or cancel some first")
		return
	}
	ok = s.addUpload(w, r, u, root, nil, func() bool {
		if !s.diskHasRoom(root, req.Disk, req.Size) {
			fail(w, http.StatusInsufficientStorage, "not enough free space on "+req.Disk)
			return false
		}
		if err := s.checkWrite(r.Context(), userFrom(r), req.Disk, path.Join(u.Dir, u.Name), req.Size); err != nil {
			failErr(w, err)
			return false
		}
		return true
	})
	if !ok {
		return
	}
	if u.Size == 0 {
		s.finishUpload(w, r, u, root)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

// addUpload records a new upload and creates its empty file. check runs
// first, under the lock space reservations take, so uploads started side
// by side can't all count on the same space; it answers the request itself
// when it refuses.
func (s *Server) addUpload(w http.ResponseWriter, r *http.Request, u *upload, root string, requestID any, check func() bool) bool {
	s.quota.reserve.Lock()
	defer s.quota.reserve.Unlock()
	if !check() {
		return false
	}
	tmpDir := filepath.Join(root, fsx.TmpDir)
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		failErr(w, err)
		return false
	}
	f, err := os.OpenFile(filepath.Join(tmpDir, u.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		failErr(w, err)
		return false
	}
	f.Close()
	// Uploads through a link are capped per address, counted by crowdIP.
	ip := throttleIP(r)
	if requestID != nil {
		ip = crowdIP(r)
	}
	if _, err := s.DB.Exec(`INSERT INTO uploads(id, user_id, disk, dir, name, size, conflict, request_id, touched_at, ip, made_dir, made_ino) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.ID, u.UserID, u.Disk, u.Dir, u.Name, u.Size, u.Conflict, requestID, time.Now().Unix(), ip, u.madeDir, int64(u.madeIno)); err != nil {
		os.Remove(filepath.Join(tmpDir, u.ID))
		failErr(w, err)
		return false
	}
	return true
}

const uploadCols = `id, user_id, disk, dir, name, size, received, conflict, touched_at, request_id IS NOT NULL`

func scanUpload(row *sql.Row) (*upload, error) {
	u := &upload{}
	err := row.Scan(&u.ID, &u.UserID, &u.Disk, &u.Dir, &u.Name, &u.Size, &u.Received, &u.Conflict, &u.Touched, &u.link)
	return u, err
}

// liveUpload answers 404 for an upload that is missing or idle past
// uploadIdle: one that no longer counts can't be resumed either. An idle
// one is removed now rather than at the next sweep.
func (s *Server) liveUpload(w http.ResponseWriter, u *upload, err error) (*upload, bool) {
	if err == nil && u.Touched <= liveSince() {
		s.dropUpload(u.ID, u.Disk)
		err = sql.ErrNoRows
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, http.StatusNotFound, "no such upload")
		return nil, false
	}
	if err != nil {
		failErr(w, err)
		return nil, false
	}
	return u, true
}

// loadUpload loads one of the user's own uploads (not one through their
// upload links).
func (s *Server) loadUpload(w http.ResponseWriter, r *http.Request) (*upload, bool) {
	u, err := scanUpload(s.DB.QueryRow(`SELECT `+uploadCols+` FROM uploads WHERE id = ? AND user_id = ? AND request_id IS NULL`,
		chi.URLParam(r, "id"), userFrom(r).ID))
	return s.liveUpload(w, u, err)
}

// dropUpload removes an unfinished upload and what it received, and ends
// any chunk being written to it now, which gives back the room it holds.
// The row goes first: a chunk that starts after this finds no upload.
func (s *Server) dropUpload(id, disk string) {
	s.removeUpload(id, disk)
	s.stopChunk(id)
	s.uploadLocks.Delete(id)
}

// removeUpload deletes an unfinished upload's row and file, and the
// uploader's folder an upload link made for it if that is now left empty.
func (s *Server) removeUpload(id, disk string) {
	var madeDir string
	var madeIno int64
	s.DB.QueryRow(`SELECT made_dir, made_ino FROM uploads WHERE id = ?`, id).Scan(&madeDir, &madeIno)
	s.DB.Exec(`DELETE FROM uploads WHERE id = ?`, id)
	root, err := fsx.Resolve(disks.Dir(s.Cfg.DisksRoot, disk), ".")
	if err != nil {
		return
	}
	os.Remove(filepath.Join(root, fsx.TmpDir, id))
	s.dropMadeFolder(root, disk, madeDir, uint64(madeIno))
}

// dropMadeFolder removes the folder an upload link made for an uploader
// (rel from the disk's root) once no unfinished upload goes into it: only
// that very folder (same inode, so not one made again by that name since),
// and only while it is empty (rmdir refuses otherwise). Under
// s.quota.reserve, as new uploads are recorded (addUpload).
func (s *Server) dropMadeFolder(root, disk, rel string, ino uint64) {
	if rel == "" || ino == 0 {
		return
	}
	s.quota.reserve.Lock()
	defer s.quota.reserve.Unlock()
	var n int
	if s.DB.QueryRow(`SELECT COUNT(*) FROM uploads WHERE disk = ? AND made_dir = ?`, disk, rel).Scan(&n) != nil || n > 0 {
		return
	}
	abs, err := fsx.Resolve(root, rel)
	if err != nil {
		return
	}
	if fi, err := os.Lstat(abs); err != nil || !fi.IsDir() || folderID(abs) != ino {
		return
	}
	if os.Remove(abs) == nil {
		s.changed(disk, path.Dir(rel))
	}
}

// folderID tells one folder from another made later at the same path: its
// inode number mixed with its creation time. An inode alone is reused as
// soon as it is freed (a folder deleted and another made gets the same
// one). Without a creation time from the filesystem, the inode alone.
// 0 if unknown.
func folderID(p string) uint64 {
	var st unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, p, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_INO|unix.STATX_BTIME, &st) != nil {
		return 0
	}
	id := st.Ino
	if st.Mask&unix.STATX_BTIME != 0 {
		id ^= (uint64(st.Btime.Sec)*1e9 + uint64(st.Btime.Nsec)) * 0x9E3779B97F4A7C15
	}
	if id == 0 {
		id = 1
	}
	return id
}

func (s *Server) uploadStatus(w http.ResponseWriter, r *http.Request) {
	if u, ok := s.loadUpload(w, r); ok {
		writeJSON(w, http.StatusOK, u)
	}
}

func (s *Server) uploadChunk(w http.ResponseWriter, r *http.Request) {
	// Only uploads that exist get a lock, so made-up ids can't fill the map.
	if _, ok := s.loadUpload(w, r); !ok {
		return
	}
	s.receiveChunk(w, r, chi.URLParam(r, "id"), func() (*upload, bool) { return s.loadUpload(w, r) }, nil,
		slot{"user:" + strconv.FormatInt(userFrom(r).ID, 10), maxChunksPerUser})
}

// uploadHooks change how an upload ends, for uploads through an upload
// request (uploadreq.go). nil: a person's own upload.
type uploadHooks struct {
	audit map[string]any            // added to the activity log entry
	done  func(rel string, n int64) // after the file is in place
	quiet bool                      // don't say where the file went (nor add it to Recent)
	// room, if set, is how many more bytes the upload may take (-1: any),
	// besides the chunks being written now, counted under roomKey. Called
	// under s.quota.reserve.
	room    func(ctx context.Context, uploadID string) int64
	roomKey string
}

// receiveChunk writes one chunk of the upload with this id. load reloads it
// once the upload is locked; the request's user is who it is written for.
// slots cap how many chunk requests run at once (see chunkroom.go).
func (s *Server) receiveChunk(w http.ResponseWriter, r *http.Request, id string, load func() (*upload, bool), hooks *uploadHooks, slots ...slot) {
	group := ""
	if len(slots) > 0 && strings.HasPrefix(slots[0].key, "link:") {
		group = slots[0].key
	}
	doneSlot, full := s.chunkSlots.takeOr(slots...)
	ok := full == ""
	// Only when it is the link's slots that are all taken (not the
	// requester's own address's) does stopping a slow chunk there help.
	if !ok && group != "" && full == group && s.stopSlowChunk(group, time.Now()) {
		// The stopped request lets go of its slot as it ends.
		for i := 0; i < 20 && !ok; i++ {
			time.Sleep(100 * time.Millisecond)
			doneSlot, ok = s.chunkSlots.take(slots...)
		}
	}
	if !ok {
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "too many uploads at once: try again shortly")
		return
	}
	defer doneSlot()
	lock, _ := s.uploadLocks.LoadOrStore(id, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	// Known before the upload is loaded: dropUpload removes the row, then
	// stops what is here, so a drop either finds this or comes first.
	act := &activeChunk{rc: http.NewResponseController(w), group: group, started: time.Now()}
	s.uploadActive.Store(id, act)
	defer func() {
		act.end()
		s.uploadActive.CompareAndDelete(id, act)
	}()
	u, ok := load()
	if !ok {
		s.uploadLocks.Delete(id)
		return
	}
	off, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil || off != u.Received {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "offset mismatch", "offset": u.Received})
		return
	}
	root, _, ok := s.resolve(w, r, u.Disk, path.Join(u.Dir, u.Name), Write)
	if !ok {
		return
	}
	f, err := os.OpenFile(filepath.Join(root, fsx.TmpDir, u.ID), os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		failErr(w, err)
		return
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		failErr(w, err)
		return
	}
	limit := min(u.Size-off, maxChunk)
	if r.ContentLength >= 0 {
		limit = min(limit, r.ContentLength)
	}
	hold, err := s.chunkHold(r, u, hooks)
	if err != nil {
		failErr(w, err)
		return
	}
	defer hold.release()
	n, copyErr := copyRoom(f, countReader{r.Body, &act.got}, limit, hold, act.stopped.Load)
	if act.stopped.Load() && !act.slow.Load() {
		// Dropped meanwhile: what arrived went with it.
		hold.release()
		fail(w, http.StatusNotFound, "no such upload")
		return
	}
	if afterChunkCopy != nil {
		afterChunkCopy(act)
	}
	// Keep whatever arrived, even if the connection broke mid-chunk.
	if n > 0 {
		if err := f.Sync(); err != nil {
			failErr(w, err)
			return
		}
		u.Received += n
		// Only real progress keeps the upload alive.
		q, args := `UPDATE uploads SET received = ? WHERE id = ?`, []any{u.Received, u.ID}
		if n >= uploadKeepalive || u.Received >= u.Size {
			q, args = `UPDATE uploads SET received = ?, touched_at = ? WHERE id = ?`, []any{u.Received, time.Now().Unix(), u.ID}
		}
		if _, err := s.DB.Exec(q, args...); err != nil {
			failErr(w, err)
			return
		}
	}
	// What arrived is recorded (and counted) now: give back the chunk's room.
	hold.release()
	if act.slow.Load() && errors.Is(copyErr, errUploadDropped) && u.Received < u.Size {
		// Stopped to make room for others: what arrived is kept.
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "too slow: other uploads needed the room, resume shortly", "offset": u.Received})
		return
	}
	var re *roomError
	if errors.As(copyErr, &re) {
		switch {
		case errors.Is(re.err, errNoDiskRoom):
			writeJSON(w, http.StatusInsufficientStorage, map[string]any{"error": "not enough free space on the disk", "offset": u.Received})
		case hooks != nil && hooks.quiet:
			writeJSON(w, http.StatusInsufficientStorage, map[string]any{"error": "there isn't enough space left for this file", "offset": u.Received})
		default:
			failErr(w, re.err)
		}
		return
	}
	if copyErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "chunk interrupted", "offset": u.Received})
		return
	}
	if u.Received < u.Size {
		if hooks != nil && hooks.quiet {
			writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "offset": u.Received})
			return
		}
		writeJSON(w, http.StatusOK, u)
		return
	}
	f.Close()
	s.finishUploadWith(w, r, u, root, hooks)
	s.uploadLocks.Delete(u.ID)
}

// chunkHold is the room a chunk takes as it arrives (see chunkroom.go):
// on the disk, and in the home folder's space limit for uploads that count
// by what has arrived (see uploadlimits.go).
func (s *Server) chunkHold(r *http.Request, u *upload, hooks *uploadHooks) (*roomHold, error) {
	root, err := fsx.Resolve(disks.Dir(s.Cfg.DisksRoot, u.Disk), ".")
	if err != nil {
		return nil, err
	}
	h := &roomHold{s: s, diskKeys: []string{"disk:" + u.Disk}, check: func(n int64) error {
		if !s.diskHasRoom(root, u.Disk, n) {
			return errNoDiskRoom
		}
		if hooks != nil && hooks.room != nil {
			// Held first: a chunk records what arrived before letting go of
			// its room, so read in this order its bytes are never in neither.
			held := s.writing.get(hooks.roomKey)
			if room := hooks.room(r.Context(), u.ID); room >= 0 && n+held > room {
				return errLinkFull
			}
		}
		return nil
	}}
	if hooks != nil && hooks.room != nil {
		h.holdKeys = []string{hooks.roomKey}
	}
	if !s.countsDeclared(r.Context(), u) {
		ctx, who, rel := r.Context(), userFrom(r), path.Join(u.Dir, u.Name)
		h.quota = func(n int64) (func(int64), error) { return s.reserveQuota(ctx, who, u.Disk, rel, n) }
	}
	return h, nil
}

// countsDeclared reports whether an unfinished upload counts by its
// declared size: a person's own upload into their own home folder.
func (s *Server) countsDeclared(ctx context.Context, u *upload) bool {
	if u.link {
		return false
	}
	_, uid, ok := s.homeOwner(ctx, u.Disk, u.Dir)
	return ok && uid == u.UserID
}

func (s *Server) finishUpload(w http.ResponseWriter, r *http.Request, u *upload, root string) {
	s.finishUploadWith(w, r, u, root, nil)
}

func (s *Server) finishUploadWith(w http.ResponseWriter, r *http.Request, u *upload, root string, hooks *uploadHooks) {
	tmp := filepath.Join(root, fsx.TmpDir, u.ID)
	// Checked again at the real path, right before writing: a symlink may
	// have appeared in the name's folders since the upload began.
	_, target, ok := s.resolve(w, r, u.Disk, path.Join(u.Dir, u.Name), Write)
	if !ok {
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		failErr(w, err)
		return
	}
	// Checked again: other uploads may have used the space meanwhile. The
	// upload's own declared size is reserved now instead of counted.
	doneQuota, err := s.reserveQuota(withoutUpload(r.Context(), u.ID), userFrom(r), u.Disk, relTo(root, target), u.Size)
	if err != nil {
		s.removeUpload(u.ID, u.Disk)
		if hooks != nil && hooks.quiet {
			fail(w, http.StatusInsufficientStorage, "there isn't enough space left for this file")
			return
		}
		failErr(w, err)
		return
	}
	defer func() { doneQuota(0) }()
	if err := os.Chmod(tmp, 0o644); err != nil {
		failErr(w, err)
		return
	}
	placed := false
	if _, err := os.Lstat(target); err == nil {
		switch u.Conflict {
		case "skip":
			os.Remove(tmp)
			s.DB.Exec(`DELETE FROM uploads WHERE id = ?`, u.ID)
			writeJSON(w, http.StatusOK, map[string]any{"skipped": true, "done": true})
			return
		case "overwrite":
			// What is replaced goes to the trash; all of it must be the user's to change.
			if !s.checkTree(w, r, u.Disk, relTo(root, target), Write) {
				return
			}
			dirRel := relTo(root, filepath.Dir(target))
			if _, err := s.moveToTrash(r.Context(), u.UserID, u.Disk, root, dirRel, filepath.Base(target)); err != nil {
				failErr(w, err)
				return
			}
		default:
			if target, err = s.renameUnique(r, u.Disk, tmp, filepath.Dir(target), filepath.Base(target)); err != nil {
				failErr(w, err)
				return
			}
			placed = true
		}
	}
	if !placed {
		if hooks != nil {
			// Never over a file that appeared meanwhile.
			if target, err = s.renameUnique(r, u.Disk, tmp, filepath.Dir(target), filepath.Base(target)); err != nil {
				failErr(w, err)
				return
			}
		} else if err := os.Rename(tmp, target); err != nil {
			failErr(w, err)
			return
		}
	}
	doneQuota(u.Size)
	rel := relTo(root, target)
	// The row goes and the link counts the file in one step under the
	// reservation lock: between them a link's room would miss this file.
	s.quota.reserve.Lock()
	s.DB.Exec(`DELETE FROM uploads WHERE id = ?`, u.ID)
	detail := map[string]any{"size": u.Size}
	if hooks != nil {
		for k, v := range hooks.audit {
			detail[k] = v
		}
		if hooks.done != nil {
			hooks.done(rel, u.Size)
		}
	}
	s.quota.reserve.Unlock()
	s.uploadLocks.Delete(u.ID)
	s.audit(r, "upload", u.Disk, rel, detail)
	if hooks == nil || !hooks.quiet {
		s.addRecent(userFrom(r), u.Disk, rel, "uploaded")
	}
	// Tell clients about the top-level folder of the upload that changed.
	s.changed(u.Disk, u.Dir)
	if hooks != nil && hooks.quiet {
		writeJSON(w, http.StatusOK, map[string]any{"done": true, "offset": u.Size})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": true, "path": rel, "offset": u.Size})
}

// renameUnique moves tmp into dir as name, or "name (1).ext" and so on,
// never replacing a file that is there, even one that appears meanwhile.
// Names closed to the user are skipped whether something has them or not,
// so the name chosen doesn't tell what is hidden. It returns where the
// file went.
func (s *Server) renameUnique(r *http.Request, disk, tmp, dir, name string) (string, error) {
	root, err := fsx.Resolve(disks.Dir(s.Cfg.DisksRoot, disk), ".")
	if err != nil {
		return "", err
	}
	dirRel := relTo(root, dir)
	u := userFrom(r)
	for i := range 1000 {
		cand := numberedName(name, i)
		if !s.nameOpen(u, disk, path.Join(dirRel, cand)) {
			continue
		}
		dst := filepath.Join(dir, cand)
		err := unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
		switch {
		case err == nil:
			return dst, nil
		case errors.Is(err, unix.EEXIST):
			continue // taken: try the next name
		case errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP):
			// The file system can't promise it: check, then rename.
			if _, err := os.Lstat(dst); err == nil {
				continue
			}
			return dst, os.Rename(tmp, dst)
		default:
			return "", err
		}
	}
	return "", errors.New("no free name")
}

// numberedName is name, then "name (1).ext", "name (2).ext" and so on.
func numberedName(name string, i int) string {
	if i == 0 {
		return name
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if ext == name { // ".bashrc"
		base, ext = name, ""
	}
	return base + " (" + strconv.Itoa(i) + ")" + ext
}

// nameOpen: u may put something at disk/rel (see checkNewName).
func (s *Server) nameOpen(u *auth.User, disk, rel string) bool {
	if s.accessAt(u, disk, rel) < Write {
		return false
	}
	for _, g := range s.permsFor(u).grants {
		if g.disk == disk && strings.EqualFold(g.path, rel) && s.accessAt(u, disk, g.path) < Write {
			return false
		}
	}
	return true
}

func (s *Server) uploadCancel(w http.ResponseWriter, r *http.Request) {
	u, ok := s.loadUpload(w, r)
	if !ok {
		return
	}
	s.dropUpload(u.ID, u.Disk)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// diskHasRoom reports whether n more bytes fit on the disk at root, with
// the chunks being written to it now. Call it under s.quota.reserve.
// Unfinished uploads hold nothing back: what they received is already on
// the disk, and what they declared may never come.
func (s *Server) diskHasRoom(root, disk string, n int64) bool {
	// Held first, then free space: bytes move from held to on-disk, so
	// read in this order they are never in neither.
	held := s.writing.get("disk:" + disk)
	var st unix.Statfs_t
	if unix.Statfs(root, &st) != nil {
		return true
	}
	free := int64(min(st.Bavail*uint64(st.Bsize), 1<<62))
	return n+held <= free
}

// CleanupUploads removes uploads with no new chunk for uploadIdle, and
// those through an upload link that is gone.
func (s *Server) CleanupUploads() {
	rows, err := s.DB.Query(`SELECT id, disk FROM uploads WHERE touched_at <= ?
		OR (request_id IS NOT NULL AND request_id NOT IN (SELECT id FROM upload_requests))`, liveSince())
	if err != nil {
		return
	}
	type old struct{ id, disk string }
	var list []old
	for rows.Next() {
		var o old
		if rows.Scan(&o.id, &o.disk) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	for _, o := range list {
		s.dropUpload(o.id, o.disk)
	}
	s.removeStrayUploadFiles()
}

// strayGrace is how old an upload's file with no row must be before it is
// removed: addUpload makes the file just before the row.
const strayGrace = time.Hour

// removeStrayUploadFiles removes upload files with no upload row left, on
// every mounted disk: rows removed with their account (or link) by the
// database. Only names upload ids have are looked at; other work in the
// same folder names its files differently.
func (s *Server) removeStrayUploadFiles() {
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		return
	}
	for _, d := range list {
		if !d.Mounted {
			continue
		}
		root, err := fsx.Resolve(disks.Dir(s.Cfg.DisksRoot, d.Name), ".")
		if err != nil {
			continue
		}
		tmpDir := filepath.Join(root, fsx.TmpDir)
		des, err := os.ReadDir(tmpDir)
		if err != nil {
			continue
		}
		for _, de := range des {
			if !de.Type().IsRegular() || !uploadIDRe.MatchString(de.Name()) {
				continue
			}
			fi, err := de.Info()
			if err != nil || time.Since(fi.ModTime()) < strayGrace {
				continue
			}
			var n int
			if s.DB.QueryRow(`SELECT COUNT(*) FROM uploads WHERE id = ?`, de.Name()).Scan(&n) == nil && n == 0 {
				os.Remove(filepath.Join(tmpDir, de.Name()))
			}
		}
	}
}

// uploadIDRe matches the names randomID gives uploads.
var uploadIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// afterChunkCopy, when set (by tests), runs after a chunk's bytes are read.
var afterChunkCopy func(*activeChunk)
