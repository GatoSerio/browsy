package api

import (
	"context"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/index"
)

// Sync API (phase 7a) for desktop sync clients. See docs/sync-api.md.
//
// Clients authenticate with "Authorization: Bearer <app password>" (or a
// browser session). Files are named by disk and path; every indexed entry
// also has a numeric ID that survives renames and moves made through Browsy.
// Writes are conditional on ETags so two devices never silently overwrite
// each other.

const syncAPIVersion = 1

// requireSyncUser accepts a device token (an app password) or a session.
func (s *Server) requireSyncUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			u, ok := s.tokenUser(r, tok)
			if !ok {
				w.Header().Set("WWW-Authenticate", `Bearer realm="Browsy"`)
				fail(w, http.StatusUnauthorized, "invalid or revoked device token")
				return
			}
			w, r = s.throttle(w, r, u)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
			return
		}
		s.requireUser(next).ServeHTTP(w, r)
	})
}

// tokenUser looks up an app password used as a bearer token. Tokens are
// random (120 bits), so the hash is looked up directly.
func (s *Server) tokenUser(r *http.Request, tok string) (*auth.User, bool) {
	key := "ip:" + throttleIP(r)
	if s.Throttle.Blocked(key) {
		return nil, false
	}
	u := &auth.User{}
	var id int64
	dest, scanned := auth.UserDest(u)
	err := s.DB.QueryRowContext(r.Context(), `SELECT a.id, `+auth.UserCols+`
		FROM app_passwords a JOIN users u ON u.id = a.user_id WHERE a.hash = ? AND `+auth.Active("u"),
		hashAppPassword(strings.ToLower(strings.TrimSpace(tok)))).Scan(append([]any{&id}, dest...)...)
	if err != nil {
		s.Throttle.Fail(key)
		return nil, false
	}
	scanned()
	if !u.UsesApps() {
		return nil, false
	}
	s.markAppPasswordUsed(id)
	return u, true
}

// strongETag identifies one exact version of a file on disk.
func strongETag(info fs.FileInfo) string {
	return `"` + strconv.FormatInt(info.Size(), 16) + "-" + strconv.FormatInt(info.ModTime().UnixNano(), 16) + `"`
}

// etagMatches checks an If-Match / If-None-Match list against a file. "*"
// matches any existing file; weak tags (from the index or the change feed)
// match on size and whole seconds.
func etagMatches(header string, info fs.FileInfo) bool {
	if info == nil {
		return false
	}
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		switch {
		case t == "*":
			return true
		case strings.HasPrefix(t, "W/"):
			if !info.IsDir() && t == index.IndexETag(info.Size(), info.ModTime().Unix()) {
				return true
			}
		case !info.IsDir() && t == strongETag(info):
			return true
		}
	}
	return false
}

// checkPreconditions applies If-Match / If-None-Match for a write. info is
// nil if the target doesn't exist. requireOne makes a blind write an error.
func checkPreconditions(w http.ResponseWriter, r *http.Request, info fs.FileInfo, requireOne bool) bool {
	im, inm := r.Header.Get("If-Match"), r.Header.Get("If-None-Match")
	if im == "" && inm == "" && requireOne {
		fail(w, http.StatusPreconditionRequired, "send If-Match with the version you have, or If-None-Match: * to create")
		return false
	}
	if im != "" && !etagMatches(im, info) {
		preconditionFailed(w, info)
		return false
	}
	if inm != "" && (info != nil && (strings.TrimSpace(inm) == "*" || etagMatches(inm, info))) {
		preconditionFailed(w, info)
		return false
	}
	return true
}

func preconditionFailed(w http.ResponseWriter, info fs.FileInfo) {
	body := map[string]any{"error": "the file changed on the server", "conflict": true}
	if info != nil {
		body["exists"] = true
		if !info.IsDir() {
			body["etag"] = strongETag(info)
			w.Header().Set("ETag", strongETag(info))
		}
	} else {
		body["exists"] = false
	}
	writeJSON(w, http.StatusPreconditionFailed, body)
}

// syncLocks serializes writes to one path, so a check and the write that
// follows it can't interleave with another device's. Paths share a fixed set
// of locks.
var syncLocks [64]sync.Mutex

func lockPath(abs string) func() {
	h := fnv.New32a()
	h.Write([]byte(abs))
	mu := &syncLocks[h.Sum32()%uint32(len(syncLocks))]
	mu.Lock()
	return mu.Unlock
}

// syncEntry indexes a just-written item right away and returns it with its
// ID and a strong ETag.
func (s *Server) syncEntry(ctx context.Context, disk, rel, abs string) (*index.Entry, error) {
	if err := s.Index.RefreshDir(ctx, disk, parentDir(rel)); err != nil {
		return nil, err
	}
	s.Jobs.Changed(disk, parentDir(rel))
	e, err := s.Index.Lookup(ctx, 0, disk, rel)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(abs); err == nil && !info.IsDir() {
		e.ETag = strongETag(info)
	}
	return e, nil
}

// GET /api/sync/info
func (s *Server) syncInfo(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	names, err := s.readableDisks(r)
	if err != nil {
		failErr(w, err)
		return
	}
	ds := []map[string]any{}
	for _, n := range names {
		ds = append(ds, map[string]any{"name": n, "access": s.accessTo(u, n).String()})
	}
	latest, floor, err := s.Index.Cursor(r.Context())
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"apiVersion": syncAPIVersion, "serverVersion": s.Version,
		"user":   map[string]any{"id": u.ID, "username": u.Username},
		"disks":  ds,
		"cursor": latest, "oldestCursor": floor,
	})
}

// GET /api/sync/list?disk=&under=&after=&limit=
// The first page (after=0) also returns the cursor to follow the change feed
// from once the listing is complete.
func (s *Server) syncList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk := q.Get("disk")
	under := strings.Trim(q.Get("under"), "/")
	if _, ok := s.diskBase(w, r, disk); !ok || !s.checkAccess(w, r, disk, under, Read) {
		return
	}
	after, _ := strconv.ParseInt(q.Get("after"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	out := map[string]any{}
	if after == 0 {
		// Taken before listing: changes made while paging are replayed.
		latest, _, err := s.Index.Cursor(r.Context())
		if err != nil {
			failErr(w, err)
			return
		}
		out["cursor"] = latest
		var status string
		s.DB.QueryRowContext(r.Context(), `SELECT status FROM scans WHERE disk = ?`, disk).Scan(&status)
		out["complete"] = status == "done"
	}
	entries, more, err := s.Index.List(r.Context(), disk, under, after, limit)
	if err != nil {
		failErr(w, err)
		return
	}
	if len(entries) > 0 {
		out["next"] = entries[len(entries)-1].ID // before filtering: paging goes on from here
	}
	// Leave out closed folders and everything in them. A page may then be
	// short; "more" still says whether to ask for the next.
	p := s.permsFor(userFrom(r))
	kept := entries[:0]
	for _, e := range entries {
		if p.At(disk, e.Path) >= Read {
			kept = append(kept, e)
		}
	}
	out["entries"], out["more"] = kept, more
	writeJSON(w, http.StatusOK, out)
}

// GET /api/sync/changes?cursor=&limit=&wait=
// With wait (seconds, up to 60) the request is held until something changes.
func (s *Server) syncChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cursor, err := strconv.ParseInt(q.Get("cursor"), 10, 64)
	if err != nil || cursor < 0 {
		fail(w, http.StatusBadRequest, "cursor is required (from /api/sync/info or the first page of /api/sync/list)")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	wait, _ := strconv.Atoi(q.Get("wait"))
	wait = min(max(wait, 0), 60)
	disks, err := s.readableDisks(r)
	if err != nil {
		failErr(w, err)
		return
	}
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	for {
		changes, next, more, err := s.Index.Changes(r.Context(), cursor, disks, limit)
		if errors.Is(err, index.ErrCursorExpired) {
			writeJSON(w, http.StatusGone, map[string]any{"error": err.Error(), "reset": true})
			return
		}
		if err != nil {
			failErr(w, err)
			return
		}
		if len(changes) > 0 || !time.Now().Before(deadline) {
			writeJSON(w, http.StatusOK, map[string]any{"changes": changes, "cursor": next, "more": more})
			return
		}
		cursor = next // skip changes on other disks while waiting
		if more {
			continue // a page of other disks' changes: keep reading
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// syncTarget resolves ?id= or ?disk=&path= to a file system path.
func (s *Server) syncTarget(w http.ResponseWriter, r *http.Request, need Access) (disk, rel, root, abs string, ok bool) {
	q := r.URL.Query()
	disk, rel = q.Get("disk"), strings.Trim(q.Get("path"), "/")
	if idStr := q.Get("id"); idStr != "" {
		id, _ := strconv.ParseInt(idStr, 10, 64)
		e, err := s.Index.Lookup(r.Context(), id, "", "")
		if err != nil {
			fail(w, http.StatusNotFound, "no entry with that id")
			return
		}
		disk, rel = e.Disk, e.Path
	}
	if rel == "" {
		fail(w, http.StatusBadRequest, "path is required (disks themselves can't be changed)")
		return
	}
	root, abs, ok = s.resolve(w, r, disk, rel, need)
	return disk, relTo(root, abs), root, abs, ok
}

// GET /api/sync/file?id= or ?disk=&path= — download one file. Responds with a
// strong ETag; If-None-Match gives 304 and Range works.
func (s *Server) syncDownload(w http.ResponseWriter, r *http.Request) {
	_, _, _, abs, ok := s.syncTarget(w, r, Read)
	if !ok {
		return
	}
	info, err := os.Stat(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	if info.IsDir() {
		fail(w, http.StatusBadRequest, "is a folder")
		return
	}
	// Before the 304 too: a script or style sheet request gets no answer
	// it could reuse from the browser's cache.
	if refuseAsCode(w, r) {
		return
	}
	w.Header().Set("ETag", strongETag(info))
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, info) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	serveFile(w, r, abs, true)
}

// PUT /api/sync/file?disk=&path= — create or replace a file. Requires
// If-None-Match: * (create) or If-Match: <etag> (replace that version);
// 412 means someone else changed it first. The parent folder must exist.
// X-Browsy-Mtime (unix milliseconds) sets the file's modification time.
func (s *Server) syncUpload(w http.ResponseWriter, r *http.Request) {
	disk, rel, root, abs, ok := s.syncTarget(w, r, Write)
	if !ok {
		return
	}
	if fsx.ValidName(path.Base(rel)) != nil {
		fail(w, http.StatusBadRequest, "invalid name")
		return
	}
	if info, err := os.Stat(filepath.Dir(abs)); err != nil || !info.IsDir() {
		fail(w, http.StatusConflict, "the parent folder does not exist")
		return
	}
	var mtime time.Time
	if v := r.Header.Get("X-Browsy-Mtime"); v != "" {
		ms, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			fail(w, http.StatusBadRequest, "X-Browsy-Mtime must be unix milliseconds")
			return
		}
		mtime = time.UnixMilli(ms)
	}

	// Check once before reading the body (cheap rejection), and again under
	// the lock right before replacing the file.
	info, _ := os.Stat(abs)
	if info != nil && info.IsDir() {
		fail(w, http.StatusConflict, "a folder has that name")
		return
	}
	if !checkPreconditions(w, r, info, true) {
		return
	}

	tmpDir := filepath.Join(root, fsx.TmpDir)
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		failErr(w, err)
		return
	}
	room, qe := s.writeRoom(r.Context(), userFrom(r), disk, rel)
	if room >= 0 && r.ContentLength > room {
		drainRefused(r)
		failErr(w, qe)
		return
	}
	// Hold the space while the body arrives (parallel uploads, quota.go).
	release := func(int64) {}
	if room >= 0 && r.ContentLength > 0 {
		done, err := s.reserveQuota(r.Context(), userFrom(r), disk, rel, r.ContentLength)
		if err != nil {
			drainRefused(r)
			failErr(w, err)
			return
		}
		release = done
	}
	var kept int64
	defer func() { release(kept) }()
	tmp, err := os.CreateTemp(tmpDir, "sync-*")
	if err != nil {
		failErr(w, err)
		return
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	n, err := io.Copy(&limitWriter{w: tmp, room: room, qe: qe}, r.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if limitStatus(err) != 0 {
		drainRefused(r)
		failErr(w, err)
		return
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "upload interrupted: "+err.Error())
		return
	}
	if r.ContentLength >= 0 && n != r.ContentLength {
		fail(w, http.StatusBadRequest, "upload cut short")
		return
	}
	if !mtime.IsZero() {
		os.Chtimes(tmp.Name(), mtime, mtime)
	}

	unlock := lockPath(abs)
	info, _ = os.Stat(abs)
	if (info != nil && info.IsDir()) || !checkPreconditions(w, r, info, true) {
		unlock()
		if info != nil && info.IsDir() {
			fail(w, http.StatusConflict, "a folder has that name")
		}
		return
	}
	undo := s.keepVersion(userFrom(r).ID, disk, abs)
	err = os.Rename(tmp.Name(), abs)
	unlock()
	if err != nil {
		undo()
		failErr(w, err)
		return
	}
	if room >= 0 && r.ContentLength > 0 {
		kept = n
	} else {
		s.wroteQuota(disk, rel, n)
	}
	action := "sync.update"
	status := http.StatusOK
	if info == nil {
		action, status = "sync.create", http.StatusCreated
	}
	s.audit(r, action, disk, rel, map[string]any{"size": n})
	e, err := s.syncEntry(r.Context(), disk, rel, abs)
	if err != nil {
		failErr(w, err)
		return
	}
	w.Header().Set("ETag", e.ETag)
	writeJSON(w, status, e)
}

// DELETE /api/sync/file?id= or ?disk=&path= — move to the Browsy trash.
// If-Match (optional for files, ignored for folders) guards against deleting
// a version the client hasn't seen.
func (s *Server) syncDelete(w http.ResponseWriter, r *http.Request) {
	disk, rel, root, abs, ok := s.syncTarget(w, r, Write)
	// Everything inside goes to the trash too: a folder holding one the
	// user can't change stays. And the folder it is in changes, so a
	// folder shared with them can't be deleted itself (as over WebDAV).
	if !ok || !s.checkTree(w, r, disk, rel, Write) || !s.checkParentWrite(w, r, disk, rel) {
		return
	}
	unlock := lockPath(abs)
	defer unlock()
	info, err := os.Lstat(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	if !info.IsDir() && !checkPreconditions(w, r, info, false) {
		return
	}
	if _, err := s.deleteToTrash(r.Context(), userFrom(r).ID, disk, root, parentDir(rel), path.Base(rel)); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "sync.delete", disk, rel, nil)
	s.changed(disk, parentDir(rel))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// POST /api/sync/mkdir {disk, path} — create a folder (and missing parents).
// An existing folder is fine.
func (s *Server) syncMkdir(w http.ResponseWriter, r *http.Request) {
	var req struct{ Disk, Path string }
	if !readJSON(w, r, &req) {
		return
	}
	rel := strings.Trim(req.Path, "/")
	if rel == "" {
		fail(w, http.StatusBadRequest, "path is required")
		return
	}
	for _, part := range strings.Split(rel, "/") {
		if fsx.ValidName(part) != nil {
			fail(w, http.StatusBadRequest, "invalid name: "+part)
			return
		}
	}
	root, abs, ok := s.resolve(w, r, req.Disk, rel, Write)
	if !ok {
		return
	}
	if info, err := os.Stat(abs); err == nil && !info.IsDir() {
		fail(w, http.StatusConflict, "a file has that name")
		return
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		failErr(w, err)
		return
	}
	rel = relTo(root, abs)
	// Index each new level from the top, so the feed lists parents first.
	first := rel
	for p := rel; p != ""; p = parentDir(p) {
		if _, err := s.Index.Lookup(r.Context(), 0, req.Disk, p); err != nil {
			first = p
		}
	}
	s.Index.RefreshDir(r.Context(), req.Disk, parentDir(first))
	s.audit(r, "sync.mkdir", req.Disk, rel, nil)
	e, err := s.syncEntry(r.Context(), req.Disk, rel, abs)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// POST /api/sync/move {disk, path, toDisk, toPath, ifMatch} — rename or move,
// keeping the entry's ID. The destination must not exist (409) and its
// parent must. Between disks the data is copied, then the original is
// trashed.
func (s *Server) syncMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk, Path, ToDisk, ToPath, IfMatch string
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.ToDisk == "" {
		req.ToDisk = req.Disk
	}
	from, to := strings.Trim(req.Path, "/"), strings.Trim(req.ToPath, "/")
	if from == "" || to == "" {
		fail(w, http.StatusBadRequest, "path and toPath are required")
		return
	}
	if fsx.ValidName(path.Base(to)) != nil {
		fail(w, http.StatusBadRequest, "invalid name")
		return
	}
	srcRoot, src, ok := s.resolve(w, r, req.Disk, from, Write)
	if !ok {
		return
	}
	dstRoot, dst, ok := s.resolve(w, r, req.ToDisk, to, Write)
	if !ok {
		return
	}
	from, to = relTo(srcRoot, src), relTo(dstRoot, dst)
	if from == "" || to == "" {
		fail(w, http.StatusBadRequest, "disks themselves can't be moved")
		return
	}
	// The whole folder moves, so the user must be able to change all of it
	// (as for fs/rename and fs/transfer), and the folders it leaves and
	// goes to: a folder shared with them can't be taken away itself.
	if !s.checkTree(w, r, req.Disk, from, Write) || !s.checkParentWrite(w, r, req.Disk, from) || !s.checkParentWrite(w, r, req.ToDisk, to) {
		return
	}
	// Nor may it, or anything in it, land on a name closed to them.
	if !s.checkNewName(w, r, req.ToDisk, to) || !s.checkTreeLands(w, r, src, req.ToDisk, to) {
		return
	}
	if within(src, dst) {
		fail(w, http.StatusBadRequest, "cannot put a folder inside itself")
		return
	}
	if !s.sameOwner(req.Disk, from, req.ToDisk, to) {
		if err := s.checkCopyQuota(r.Context(), userFrom(r), src, req.ToDisk, to); err != nil {
			failErr(w, err)
			return
		}
	}
	unlock := lockPath(src)
	defer unlock()
	info, err := os.Lstat(src)
	if err != nil {
		failErr(w, err)
		return
	}
	if req.IfMatch != "" && !info.IsDir() && !etagMatches(req.IfMatch, info) {
		preconditionFailed(w, info)
		return
	}
	if pi, err := os.Stat(filepath.Dir(dst)); err != nil || !pi.IsDir() {
		fail(w, http.StatusConflict, "the destination folder does not exist")
		return
	}
	// A case-only rename on a case-insensitive disk finds "itself" here.
	if di, err := os.Lstat(dst); err == nil && !os.SameFile(info, di) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "something already has that name", "exists": true})
		return
	}
	if req.Disk == req.ToDisk || fsx.SameDevice(src, filepath.Dir(dst)) {
		err = s.renameChecked(userFrom(r), dstRoot, src, dst, req.ToDisk, to)
	} else {
		if err = fsx.CopyTreeChecked(r.Context(), src, dst, false, true, func(int64, bool) {}, s.landsRefuser(userFrom(r), req.ToDisk, to)); err != nil {
			os.RemoveAll(dst)
		} else {
			_, err = s.moveToTrash(r.Context(), userFrom(r).ID, req.Disk, srcRoot, parentDir(from), path.Base(from))
		}
	}
	if err != nil {
		failErr(w, err)
		return
	}
	// Grants, favorites and recent files follow the folder, so a closed
	// folder inside stays closed at its new place.
	s.moveGrants(req.Disk, from, req.ToDisk, to, userFrom(r).IsAdmin())
	if err := s.Index.Moved(r.Context(), req.Disk, from, req.ToDisk, to); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "sync.move", req.Disk, from, map[string]string{"toDisk": req.ToDisk, "to": to})
	if req.ToDisk != req.Disk || parentDir(from) != parentDir(to) {
		s.changed(req.Disk, parentDir(from))
	}
	e, err := s.syncEntry(r.Context(), req.ToDisk, to, dst)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// checkParentWrite: the user may change the folder disk/rel is in (as
// davFS.parentWritable), so they may add or remove rel itself.
func (s *Server) checkParentWrite(w http.ResponseWriter, r *http.Request, disk, rel string) bool {
	if rel == "" || s.accessAt(userFrom(r), disk, parentDir(rel)) >= Write {
		return true
	}
	fail(w, http.StatusForbidden, "you can't change the folder it is in")
	return false
}
