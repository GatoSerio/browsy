package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/net/webdav"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// WebDAV network drive at /dav/<disk>/...
//
// Clients log in with HTTP Basic: the Browsy username and an app password
// made on the Account page (never the account password, and no session
// cookie, so the endpoint needs no CSRF protection). Every path goes through
// the same checks as the web API: disk access, mount check, fsx.Resolve and
// the hidden .browsy-* folders. Deletes go to the Browsy trash, uploads are
// written to a temporary file and renamed into place when complete.

const davPrefix = "/dav"

// ---- app passwords ----

type appPassword struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	CreatedAt time.Time  `json:"createdAt"`
	LastUsed  *time.Time `json:"lastUsed,omitempty"`
	Scope     string     `json:"scope,omitempty"` // the module it opens; "" = everything
}

func hashAppPassword(p string) string {
	sum := sha256.Sum256([]byte(p))
	return hex.EncodeToString(sum[:])
}

// hashScopedPassword is for one that opens a single module. It never equals
// hashAppPassword of what someone sends, so it opens nothing else.
func hashScopedPassword(scope, p string) string { return hashAppPassword(scope + ":" + p) }

func typedAppPassword(p string) string { return strings.ToLower(strings.TrimSpace(p)) }

// newAppPassword makes a random password in groups that are easy to type:
// xxxx-xxxx-xxxx-xxxx-xxxx-xxxx (120 bits).
func newAppPassword() string {
	b := make([]byte, 15)
	rand.Read(b)
	s := strings.ToLower(base32.StdEncoding.EncodeToString(b)) // 24 chars
	var parts []string
	for i := 0; i < len(s); i += 4 {
		parts = append(parts, s[i:i+4])
	}
	return strings.Join(parts, "-")
}

func (s *Server) appPasswordsList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.QueryContext(r.Context(), `SELECT id, name, created_at, last_used, scope FROM app_passwords WHERE user_id = ? ORDER BY id`, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	out := []appPassword{}
	for rows.Next() {
		var a appPassword
		var created int64
		var used sql.NullInt64
		if err := rows.Scan(&a.ID, &a.Name, &created, &used, &a.Scope); err != nil {
			failErr(w, err)
			return
		}
		a.CreatedAt = time.Unix(created, 0).UTC()
		if used.Valid {
			t := time.Unix(used.Int64, 0).UTC()
			a.LastUsed = &t
		}
		out = append(out, a)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) appPasswordCreate(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if !readJSON(w, r, &req) || !s.requireConfirmed(w, r) || !requireApps(w, r) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 60 {
		fail(w, http.StatusBadRequest, "give the device a name of 1 to 60 characters")
		return
	}
	pw := newAppPassword()
	res, err := s.DB.ExecContext(r.Context(), `INSERT INTO app_passwords(user_id, name, hash, created_at) VALUES (?,?,?,?)`,
		userFrom(r).ID, name, hashAppPassword(pw), time.Now().Unix())
	if err != nil {
		failErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	s.audit(r, "app_password_created", "", "", map[string]string{"name": name})
	// The password is shown once; only its hash is kept.
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "name": name, "password": pw})
}

func (s *Server) appPasswordDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	res, err := s.DB.ExecContext(r.Context(), `DELETE FROM app_passwords WHERE id = ? AND user_id = ?`, id, userFrom(r).ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusNotFound, "no such app password")
		return
	}
	s.audit(r, "app_password_revoked", "", "", nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// davUser checks HTTP Basic credentials against the user's app passwords.
func (s *Server) davUser(r *http.Request) (*auth.User, bool) { return s.basicUser(r, "") }

// basicUser is davUser that also takes, for a module, the app passwords that
// open only it.
func (s *Server) basicUser(r *http.Request, module string) (*auth.User, bool) {
	name, pw, ok := r.BasicAuth()
	if !ok || name == "" || pw == "" {
		return nil, false
	}
	// Per account+address and per address: a stranger can't lock a user's
	// devices out, and app passwords (120 random bits) can't be guessed.
	keys := []string{"dav:" + strings.ToLower(name) + "|" + throttleIP(r), "ip:" + throttleIP(r)}
	done, ok := s.Throttle.BeginWait(r.Context(), keys...)
	if !ok {
		return nil, false
	}
	wrong := true
	defer func() { done(wrong) }()
	u := &auth.User{}
	dest, scanned := auth.UserDest(u)
	err := s.DB.QueryRowContext(r.Context(), `SELECT `+auth.UserCols+` FROM users u WHERE u.username = ? AND `+auth.Active("u"), name).Scan(dest...)
	if err != nil {
		return nil, false
	}
	scanned()
	want, scoped := hashAppPassword(typedAppPassword(pw)), ""
	if module != "" {
		scoped = hashScopedPassword(module, typedAppPassword(pw))
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT id, hash FROM app_passwords WHERE user_id = ?`, u.ID)
	if err != nil {
		wrong = false // the database, not the password
		return nil, false
	}
	var match int64
	for rows.Next() {
		var id int64
		var h string
		if rows.Scan(&id, &h) == nil && (subtle.ConstantTimeCompare([]byte(h), []byte(want)) == 1 ||
			module != "" && subtle.ConstantTimeCompare([]byte(h), []byte(scoped)) == 1) {
			match = id
		}
	}
	rows.Close()
	if match == 0 {
		return nil, false
	}
	wrong = false
	if !u.UsesApps() && (module == "" || !u.OnlyHas(module)) {
		slog.Info("app password refused: this account may not use the apps", "user", u.Username, "ip", clientIP(r))
		return nil, false
	}
	s.Throttle.Reset(keys[0])
	s.markAppPasswordUsed(match)
	return u, true
}

// markAppPasswordUsed records use at most once a minute per password: a
// client sends credentials with every request.
func (s *Server) markAppPasswordUsed(id int64) {
	now := time.Now()
	if v, ok := s.davSeen.Load(id); ok && now.Sub(v.(time.Time)) < time.Minute {
		return
	}
	s.davSeen.Store(id, now)
	s.DB.Exec(`UPDATE app_passwords SET last_used = ? WHERE id = ?`, now.Unix(), id)
}

// ---- HTTP handler ----

var davWriteMethods = map[string]bool{
	"PUT": true, "DELETE": true, "MKCOL": true, "MOVE": true, "COPY": true, "PROPPATCH": true, "LOCK": true,
}

func (s *Server) davHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.davUser(r)
		if !ok {
			davUnauthorized(w)
			return
		}
		s.serveDAV(w, r, u, davPrefix, false)
	})
}

func davUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="Browsy", charset="UTF-8"`)
	http.Error(w, "Log in with your Browsy username and an app password from the Account page.", http.StatusUnauthorized)
}

// serveDAV serves the disks over WebDAV below prefix. nc turns on what the
// Nextcloud desktop client needs (file IDs, permissions, folder ETags that
// change with their contents, conditional uploads, X-OC-MTime).
func (s *Server) serveDAV(w http.ResponseWriter, r *http.Request, u *auth.User, prefix string, nc bool) {
	w, r = s.throttle(w, r, u)
	ctx := context.WithValue(r.Context(), userKey, u)
	r = r.WithContext(ctx)

	// Walking a whole 6 TB disk in one PROPFIND is never wanted. No Depth
	// header means infinity to WebDAV; answer it as one level.
	if r.Method == "PROPFIND" {
		switch d := strings.TrimSpace(r.Header.Get("Depth")); {
		case strings.EqualFold(d, "infinity"):
			http.Error(w, "Depth: infinity is not supported", http.StatusForbidden)
			return
		case d == "":
			r.Header.Set("Depth", "1")
		}
	}
	// Property and lock requests are small XML documents.
	switch r.Method {
	case "PROPFIND", "PROPPATCH", "LOCK", "UNLOCK", "REPORT", "SEARCH":
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	}
	fsys := &davFS{s: s, u: u, nc: nc}
	src := davTarget(prefix, r.URL.Path)
	if nc {
		if s.ncMountRequest(w, r, u, prefix, src) {
			return
		}
		src = s.ncAlias(u, src)
	}
	// GET or HEAD on a folder: the webdav package answers 405, but the
	// Nextcloud Android app checks the top folder with HEAD while logging in
	// and gives up (behind its "complete login in your browser" screen)
	// unless it gets 200, as Nextcloud answers.
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if fi, err := fsys.Stat(ctx, src); err == nil && fi.IsDir() {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				io.WriteString(w, "This is a folder of Browsy's WebDAV interface: open it with a WebDAV client.\n")
			}
			return
		}
	}
	dst := ""
	if r.Method == "MOVE" || r.Method == "COPY" {
		if d, err := url.Parse(r.Header.Get("Destination")); err == nil {
			dst = davTarget(prefix, d.Path)
			if nc {
				dst = s.ncAlias(u, dst)
			}
		}
		if msg := fsys.copyRefusal(src, dst, r.Method); msg != "" {
			http.Error(w, msg, http.StatusForbidden)
			return
		}
	}
	// The Nextcloud apps' star is the only property that can be changed.
	if nc && r.Method == "PROPPATCH" {
		s.ncProppatch(w, r, u, r.URL.Path, src)
		return
	}
	// Refuse writes on read-only disks up front with a clear 403
	// (webdav would answer 404 or 405).
	if davWriteMethods[r.Method] {
		targets := []string{src}
		if r.Method == "MOVE" || r.Method == "COPY" {
			targets = append(targets, dst)
		}
		for i, p := range targets {
			disk, rel := splitDav(p)
			if r.Method == "COPY" && i == 0 {
				continue // copying only needs read access to the source
			}
			if disk == "" || rel == "" {
				http.Error(w, "disks themselves cannot be created, moved or deleted", http.StatusForbidden)
				return
			}
			if s.accessAt(u, disk, rel) < Write {
				http.Error(w, "you have read-only access here", http.StatusForbidden)
				return
			}
		}
	}
	// Space limits (quota.go): refuse up front what won't fit, with 507.
	switch r.Method {
	case "PUT":
		if r.ContentLength > 0 {
			disk, rel := splitDav(src)
			if err := s.checkWrite(ctx, u, disk, rel, r.ContentLength); err != nil {
				drainRefused(r)
				http.Error(w, err.Error(), limitStatus(err))
				return
			}
		}
	case "COPY", "MOVE":
		sd, sr := splitDav(src)
		dd, dr := splitDav(dst)
		if r.Method == "COPY" || !s.sameOwner(sd, sr, dd, dr) {
			if _, _, abs, err := fsys.resolve(src, Read, false); err == nil {
				if err := s.checkCopyQuota(ctx, u, abs, dd, dr); err != nil {
					http.Error(w, err.Error(), http.StatusInsufficientStorage)
					return
				}
			}
		}
	}
	slot := &quotaSlot{}
	ctx = context.WithValue(ctx, davQuotaKey, slot)
	r = r.WithContext(ctx)
	if r.Method == "PUT" {
		ctx = context.WithValue(ctx, davLenKey, r.ContentLength)
		r = r.WithContext(ctx)
	}
	var out http.ResponseWriter = w
	if nc {
		var ok bool
		if r, out, ok = s.ncPrepare(w, r, fsys, prefix, src); !ok {
			return
		}
	}
	h := &webdav.Handler{
		Prefix:     prefix,
		FileSystem: fsys,
		LockSystem: s.davLocks(fsys),
		Logger: func(r *http.Request, err error) {
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				slog.Debug("dav", "method", r.Method, "path", r.URL.Path, "err", err)
			}
		},
	}
	// Files come from users. Opened in a browser through these addresses,
	// they must not run script in Browsy's origin (as for fs/raw): sandbox
	// every file, and serve page-like types as downloads.
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost:
		if refuseAsCode(out, r) {
			return
		}
		out.Header().Set("Content-Security-Policy", fileCSP)
		if activeType(src) {
			out.Header().Set("Content-Disposition", contentDisposition("attachment", path.Base(src)))
		}
		// Scripts and style sheets as plain text (webdav keeps a type set
		// here); other types as webdav finds them.
		if codeType(mime.TypeByExtension(path.Ext(src))) {
			out.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
	}
	if nc && r.Method == "PROPFIND" {
		pfx := newNCPrefixWriter(out)
		defer pfx.finish()
		out = pfx
	}
	if r.Method == "LOCK" {
		// Asked for longer (or "Infinite"), a lock lasts maxDavLockTime, and
		// the client is told so.
		if t := r.Header.Get("Timeout"); t == "" || davTimeout(t) == maxDavLockTime {
			r.Header.Set("Timeout", "Second-"+strconv.Itoa(int(maxDavLockTime/time.Second)))
		}
	}
	rec := &statusRecorder{ResponseWriter: &quotaWriter{ResponseWriter: out, slot: slot}, status: 200}
	h.ServeHTTP(rec, r)
	if r.Method == "PUT" && slot.q != nil {
		drainRefused(r) // before the answer goes out (it is still buffered)
	}
	if davWriteMethods[r.Method] && r.Method != "LOCK" && r.Method != "PROPPATCH" && rec.status < 300 {
		s.davChanged(src)
		if dst != "" {
			s.davChanged(dst)
		}
		if r.Method == "COPY" {
			sd, sr := splitDav(src)
			dd, dr := splitDav(dst)
			s.copyGrants(sd, sr, dd, dr, true, u.IsAdmin())
		}
		switch r.Method {
		case "DELETE":
			s.davAudit(r, "dav.delete", src, nil)
		case "MOVE":
			s.davAudit(r, "dav.move", src, map[string]string{"to": dst})
		case "COPY":
			s.davAudit(r, "dav.copy", src, map[string]string{"to": dst})
		case "MKCOL":
			s.davAudit(r, "dav.mkdir", src, nil)
		}
	}
}

// davLocks is the lock system for one request. Locks are kept in one table
// for every WebDAV mount, by the real disk and path they name, so a lock
// taken through one path (or by one person) is seen through the others on
// the same file, and never on someone else's file of the same name (the
// Nextcloud apps' paths are per person: "/Photos" is each one's own).
//
// Who a lock binds: a lock binds everyone but its holder, with one
// exception. In a home folder, a lock taken by anyone but the home's owner
// (someone it is shared with) never holds its owner back: the owner's
// writes there end it, and the owner (or an admin) may UNLOCK it. A lock
// also ends once its holder can no longer change what it covers (the share
// ended, the account was disabled). Only the home's owner may lock a whole
// folder in it (Depth: infinity); others lock files, one by one.
//
// Lock tokens are 128 random bits, and a token counts only for the person
// who took the lock: someone else naming it in an If header gets nothing.
func (s *Server) davLocks(fsys *davFS) webdav.LockSystem {
	s.davLSOnce.Do(func() { s.davLS = webdav.NewMemLS() })
	return &davLockSystem{ls: s.davLS, fsys: fsys, book: &s.davLockBook}
}

const maxDavLockTime = time.Hour // longest lock, also when "Infinite" is asked

var maxDavLocks = 200 // locks one person holds at once

// davLockBook knows whose each lock is, for how long, and the name it was
// taken under.
type davLockBook struct {
	mu   sync.Mutex
	held map[string]davLockEntry // by the token handed out
}

type davLockEntry struct {
	uid       int64
	until     time.Time
	root      string // as the person named it
	key       string // the real disk and path ("/disk/a/b")
	zeroDepth bool
	inner     string // the token of the lock in the memory lock system
}

// count is how many unexpired locks uid holds.
func (b *davLockBook) count(uid int64, now time.Time) int {
	n := 0
	for t, e := range b.held {
		switch {
		case now.After(e.until):
			delete(b.held, t)
		case e.uid == uid:
			n++
		}
	}
	return n
}

type davLockSystem struct {
	ls   webdav.LockSystem
	fsys *davFS
	book *davLockBook
}

// newDavLockToken is a lock token no one can guess: 128 random bits.
func newDavLockToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	h := hex.EncodeToString(b)
	return "urn:uuid:" + h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// key is the real disk and path a WebDAV name stands for.
func (l *davLockSystem) key(name string) string {
	if name == "" {
		return ""
	}
	name = l.fsys.alias(name)
	if disk, root, abs, err := l.fsys.resolve(name, Read, true); err == nil {
		return "/" + path.Join(disk, relTo(root, abs))
	}
	return path.Clean("/" + name)
}

// davTimeout reads the first value of a Timeout header, capped at
// maxDavLockTime ("Infinite" and bad values give the cap).
func davTimeout(h string) time.Duration {
	first, _, _ := strings.Cut(h, ",")
	n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(first), "Second-"), 10, 64)
	if err != nil || n < 0 || time.Duration(n) > maxDavLockTime/time.Second {
		return maxDavLockTime
	}
	return time.Duration(n) * time.Second
}

func capLockTime(d time.Duration) time.Duration {
	if d < 0 || d > maxDavLockTime {
		return maxDavLockTime
	}
	return d
}

// homeOf is the ID of the person whose home folder a lock key is in, or 0.
func (l *davLockSystem) homeOf(key string) int64 {
	disk, rel := splitDav(key)
	id, _ := l.fsys.s.homeOwnerID(disk, rel)
	return id
}

// mayBreak: the person may end someone else's lock e (the owner of the
// home it is in, or an admin).
func (l *davLockSystem) mayBreak(e davLockEntry) bool {
	u := l.fsys.u
	if e.uid == u.ID {
		return false
	}
	return u.IsAdmin() || l.homeOf(e.key) == u.ID
}

// stillMay: the holder of lock e can still change what it covers.
func (l *davLockSystem) stillMay(e davLockEntry, holders map[int64]*auth.User) bool {
	h, seen := holders[e.uid]
	if !seen {
		h = &auth.User{}
		dest, done := auth.UserDest(h)
		if l.fsys.s.DB.QueryRow(`SELECT `+auth.UserCols+` FROM users u WHERE u.id = ? AND `+auth.Active("u"), e.uid).Scan(dest...) == nil {
			done()
		} else {
			h = nil
		}
		holders[e.uid] = h
	}
	if h == nil {
		return false
	}
	disk, rel := splitDav(e.key)
	return l.fsys.s.accessAt(h, disk, rel) >= Write
}

// prune ends, before a request goes ahead, the locks on or around the
// given keys that no longer bind: their holder lost access, or they are
// someone else's in the requester's own home. Called with the book locked.
func (l *davLockSystem) prune(now time.Time, keys ...string) {
	holders := map[int64]*auth.User{}
	for tok, e := range l.book.held {
		if now.After(e.until) {
			continue
		}
		near := false
		for _, k := range keys {
			if k != "" && (e.key == k || within(e.key, k) || within(k, e.key)) {
				near = true
			}
		}
		if !near || e.uid == l.fsys.u.ID {
			continue
		}
		if l.stillMay(e, holders) && !(l.homeOf(e.key) == l.fsys.u.ID) {
			continue
		}
		if err := l.ls.Unlock(now, e.inner); err == nil || errors.Is(err, webdav.ErrNoSuchLock) {
			delete(l.book.held, tok)
		}
	}
}

func (l *davLockSystem) Confirm(now time.Time, name0, name1 string, conditions ...webdav.Condition) (func(), error) {
	k0, k1 := l.key(name0), l.key(name1)
	l.book.mu.Lock()
	l.prune(now, k0, k1)
	// A token counts only for the person whose lock it is.
	conds := make([]webdav.Condition, len(conditions))
	for i, c := range conditions {
		if c.Token != "" {
			if e, ok := l.own(c.Token); ok {
				c.Token = e.inner
			} else {
				c.Token = "-" // matches no lock
			}
		}
		conds[i] = c
	}
	l.book.mu.Unlock()
	return l.ls.Confirm(now, k0, k1, conds...)
}

func (l *davLockSystem) Create(now time.Time, details webdav.LockDetails) (string, error) {
	uid := l.fsys.u.ID
	root := details.Root
	details.Root = l.key(root)
	// A whole folder in someone else's home is not theirs to lock: it
	// would hold back everyone it is shared with, and its owner's apps.
	if !details.ZeroDepth {
		if owner := l.homeOf(details.Root); owner != 0 && owner != uid {
			if _, _, abs, err := l.fsys.resolve(l.fsys.alias(root), Read, false); err == nil {
				if fi, err := os.Stat(abs); err == nil && fi.IsDir() {
					return "", webdav.ErrLocked
				}
			}
		}
	}
	l.book.mu.Lock()
	defer l.book.mu.Unlock()
	if l.book.held == nil {
		l.book.held = map[string]davLockEntry{}
	}
	l.prune(now, details.Root)
	if l.book.count(uid, now) >= maxDavLocks {
		return "", webdav.ErrLocked
	}
	details.Duration = capLockTime(details.Duration)
	inner, err := l.ls.Create(now, details)
	if err != nil {
		return "", err
	}
	token := newDavLockToken()
	l.book.held[token] = davLockEntry{uid: uid, until: now.Add(details.Duration), root: root,
		key: details.Root, zeroDepth: details.ZeroDepth, inner: inner}
	return token, nil
}

// own reports whether the token is a lock of this person's.
func (l *davLockSystem) own(token string) (davLockEntry, bool) {
	e, ok := l.book.held[token]
	return e, ok && e.uid == l.fsys.u.ID
}

func (l *davLockSystem) Refresh(now time.Time, token string, duration time.Duration) (webdav.LockDetails, error) {
	l.book.mu.Lock()
	defer l.book.mu.Unlock()
	e, ok := l.own(token)
	if !ok {
		return webdav.LockDetails{}, webdav.ErrNoSuchLock
	}
	if !l.stillMay(e, map[int64]*auth.User{}) {
		l.ls.Unlock(now, e.inner)
		delete(l.book.held, token)
		return webdav.LockDetails{}, webdav.ErrNoSuchLock
	}
	duration = capLockTime(duration)
	ld, err := l.ls.Refresh(now, e.inner, duration)
	if err != nil {
		return ld, err
	}
	e.until = now.Add(duration)
	l.book.held[token] = e
	ld.Root = e.root
	return ld, nil
}

func (l *davLockSystem) Unlock(now time.Time, token string) error {
	l.book.mu.Lock()
	defer l.book.mu.Unlock()
	e, ok := l.book.held[token]
	if !ok || (e.uid != l.fsys.u.ID && !l.mayBreak(e)) {
		return webdav.ErrNoSuchLock
	}
	if err := l.ls.Unlock(now, e.inner); err != nil && !errors.Is(err, webdav.ErrNoSuchLock) {
		return err
	}
	delete(l.book.held, token)
	return nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.wrote {
		return
	}
	s.wrote = true
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.wrote = true
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

type davCtxKey int

const (
	davLenKey   davCtxKey = iota
	davMtimeKey           // time.Time from X-OC-MTime
	davQuotaKey           // *quotaSlot: a write went over a space limit
)

// davTarget turns a request path into the webdav name ("/disk/a/b").
func davTarget(prefix, p string) string {
	p = strings.TrimPrefix(p, prefix)
	return path.Clean("/" + p)
}

// copyRefusal explains why a MOVE or COPY can't be done, or is "". A folder
// can't go inside itself, and copying follows links to folders, so one that
// holds such links (which can loop) is not copied this way.
func (f *davFS) copyRefusal(src, dst, method string) string {
	if dst == "" {
		return ""
	}
	_, _, from, err := f.resolve(src, Read, method == "MOVE")
	if err != nil {
		return "" // webdav answers it
	}
	_, _, to, err := f.resolve(dst, Read, true)
	if err == nil && within(from, to) {
		return "a folder can't be put inside itself"
	}
	// Nothing copied or moved may land on a name closed to them, the top
	// or further down (see closednames.go).
	if dd, dr := splitDav(dst); dd != "" && dr != "" && (f.s.nameClosed(f.u, dd, dr) || f.s.treeLandsClosed(f.u, from, dd, dr)) {
		return errClosedName.Error()
	}
	if method != "COPY" {
		return ""
	}
	if info, err := os.Stat(from); err != nil || !info.IsDir() {
		return ""
	}
	linked := false
	filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(p); err == nil && info.IsDir() {
				linked = true
				return filepath.SkipAll
			}
		}
		return nil
	})
	if linked {
		return "this folder holds links to other folders; copy it in Browsy instead"
	}
	return ""
}

// splitDav splits "/disk/a/b" into "disk" and "a/b".
func splitDav(name string) (disk, rel string) {
	name = strings.TrimPrefix(path.Clean("/"+name), "/")
	disk, rel, _ = strings.Cut(name, "/")
	return disk, rel
}

func (s *Server) davChanged(name string) {
	disk, rel := splitDav(name)
	if disk == "" {
		return
	}
	s.changed(disk, parentDir(rel))
}

func parentDir(rel string) string {
	d := path.Dir(rel)
	if d == "." {
		return ""
	}
	return d
}

func (s *Server) davAudit(r *http.Request, action, name string, detail any) {
	disk, rel := splitDav(name)
	s.audit(r, action, disk, rel, detail)
}

// ---- file system ----

type davFS struct {
	s  *Server
	u  *auth.User
	nc bool // Nextcloud client: extra properties (see nextcloud.go)

	shared map[string][]int // "disk/path" → share types of the user's shares there (3 link, 0 person, 1 group), loaded once per request
	favs   map[string]bool  // "disk/path" of the user's favorites, loaded once per request
}

// root checks that the user sees the disk and that it is mounted, and
// returns the disk folder. resolve checks the access at each path.
func (f *davFS) root(disk string) (string, error) {
	if fsx.ValidName(disk) != nil || disks.IsSpacesDir(f.s.Cfg.DisksRoot, disk) || !f.s.permsFor(f.u).Visible(disk) {
		return "", os.ErrNotExist
	}
	root := disks.Dir(f.s.Cfg.DisksRoot, disk)
	if _, err := os.Stat(root); err != nil {
		return "", os.ErrNotExist
	}
	if f.s.Cfg.RequireMount && !disks.IsMountPoint(root) {
		return "", os.ErrNotExist // an unplugged disk looks empty, never writable
	}
	f.s.checkInternal(root)
	return root, nil
}

// resolve maps a webdav name to an absolute path. With entry set, the last
// component is joined onto its resolved parent without following it, so
// rename and delete act on a symlink itself.
func (f *davFS) resolve(name string, need Access, entry bool) (disk, root, abs string, err error) {
	disk, rel := splitDav(name)
	if disk == "" {
		return "", "", "", os.ErrInvalid
	}
	root, err = f.root(disk)
	if err != nil {
		return "", "", "", err
	}
	if fsx.IsInternal(rel) {
		return "", "", "", os.ErrNotExist
	}
	// Writes need the access to everything inside (a folder moved or deleted
	// takes its sub-folders along); reads may pass through a folder that
	// only leads to readable ones.
	check := func(p string) error {
		var a Access
		if need == Write {
			a = f.s.treeAccess(f.u, disk, p)
		} else {
			a = f.s.accessAt(f.u, disk, p)
		}
		switch {
		case a >= need:
			return nil
		case need == Read && f.s.permsFor(f.u).Traversable(disk, p):
			return nil
		case f.s.permsFor(f.u).Shows(disk, p):
			return os.ErrPermission
		}
		return os.ErrNotExist
	}
	if err := check(rel); err != nil {
		return "", "", "", err
	}
	if entry && rel != "" {
		if err := fsx.ValidName(path.Base(rel)); err != nil {
			return "", "", "", os.ErrPermission
		}
		dir, err := fsx.Resolve(root, parentDir(rel))
		if err != nil {
			return "", "", "", os.ErrNotExist
		}
		real := relTo(root, dir)
		if fsx.IsInternal(real) {
			return "", "", "", os.ErrNotExist
		}
		// Checked as stored, which on case-insensitive disks may differ in case.
		if p := path.Join(real, fsx.EntryName(dir, path.Base(rel))); p != cleanRel(rel) {
			if err := check(p); err != nil {
				return "", "", "", err
			}
		}
		return disk, root, filepath.Join(dir, path.Base(rel)), nil
	}
	abs, err = fsx.Resolve(root, rel)
	if err != nil {
		return "", "", "", os.ErrNotExist
	}
	real := relTo(root, abs)
	if fsx.IsInternal(real) {
		return "", "", "", os.ErrNotExist
	}
	if real != cleanRel(rel) {
		if err := check(real); err != nil {
			return "", "", "", err
		}
	}
	return disk, root, abs, nil
}

// alias maps a Nextcloud app's top-level name into the home folder (ncalias.go).
func (f *davFS) alias(name string) string {
	if f.nc {
		return f.s.ncAlias(f.u, name)
	}
	return name
}

func (f *davFS) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	name = f.alias(name)
	_, _, abs, err := f.resolve(name, Write, true)
	if err != nil {
		return err
	}
	return os.Mkdir(abs, 0o755)
}

// parentWritable: the folder holding name may be changed, as the web app
// requires to delete, move or rename something. Write access to a shared
// folder lets one change what is in it, not remove the folder itself.
func (f *davFS) parentWritable(name string) error {
	disk, rel := splitDav(name)
	if rel == "" || f.s.accessAt(f.u, disk, parentDir(rel)) >= Write {
		return nil
	}
	return os.ErrPermission
}

func (f *davFS) RemoveAll(ctx context.Context, name string) error {
	name = f.alias(name)
	disk, root, abs, err := f.resolve(name, Write, true)
	if err != nil {
		return err
	}
	if err := f.parentWritable(name); err != nil {
		return err
	}
	if abs == root {
		return os.ErrPermission
	}
	if _, err := os.Lstat(abs); err != nil {
		return err
	}
	rel := relTo(root, filepath.Dir(abs))
	_, err = f.s.deleteToTrash(ctx, f.u.ID, disk, root, rel, filepath.Base(abs))
	return err
}

func (f *davFS) Rename(ctx context.Context, oldName, newName string) error {
	oldName, newName = f.alias(oldName), f.alias(newName)
	d1, r1, src, err := f.resolve(oldName, Write, true)
	if err != nil {
		return err
	}
	if err := f.parentWritable(oldName); err != nil {
		return err
	}
	if err := f.parentWritable(newName); err != nil {
		return err
	}
	d2, r2, dst, err := f.resolve(newName, Write, true)
	if err != nil {
		return err
	}
	if src == r1 || dst == r2 {
		return os.ErrPermission
	}
	top := relTo(r2, dst)
	if d1 == d2 || fsx.SameDevice(r1, r2) {
		if err := f.s.renameChecked(f.u, r2, src, dst, d2, top); err != nil {
			return err
		}
	} else {
		// Between disks: copy, then move the original to the trash.
		if err := fsx.CopyTreeChecked(ctx, src, dst, false, false, func(int64, bool) {}, f.s.landsRefuser(f.u, d2, top)); err != nil {
			os.RemoveAll(dst)
			return err
		}
		if _, err := f.s.moveToTrash(ctx, f.u.ID, d1, r1, relTo(r1, filepath.Dir(src)), filepath.Base(src)); err != nil {
			return err
		}
	}
	f.s.Index.Moved(ctx, d1, relTo(r1, src), d2, relTo(r2, dst)) // keep IDs for sync clients
	f.s.moveGrants(d1, relTo(r1, src), d2, relTo(r2, dst), f.u.IsAdmin())
	return nil
}

func (f *davFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	top := f.topName(name)
	name = f.alias(name)
	if path.Clean("/"+name) == "/" {
		return rootInfo{}, nil
	}
	disk, rel := splitDav(name)
	_, _, abs, err := f.resolve(name, Read, false)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if rel == "" {
		return renamed{info, disk}, nil
	}
	if top != "" {
		return renamed{info, top}, nil // a shared folder, or one of the person's own files, at their top level
	}
	return info, nil
}

// topName is the name of an app path at the Nextcloud apps' top level
// ("/Photos" → "Photos"), else "".
func (f *davFS) topName(name string) string {
	if !f.nc {
		return ""
	}
	first, rest := splitDav(name)
	if rest != "" || f.s.isDiskName(first) {
		return ""
	}
	return first
}

func (f *davFS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	top := f.topName(name)
	var mnt *mount
	if top != "" {
		mnt = f.s.mountNamed(f.u, top)
	}
	name = f.alias(name)
	if path.Clean("/"+name) == "/" {
		if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC) != 0 {
			return nil, os.ErrPermission
		}
		d := f.diskList()
		d.fs = f
		return d, nil
	}
	disk, rel := splitDav(name)
	write := flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
	if !write {
		_, root, abs, err := f.resolve(name, Read, false)
		if err != nil {
			return nil, err
		}
		fh, err := os.Open(abs)
		if err != nil {
			return nil, err
		}
		shown := diskNameIf(rel, disk)
		if top != "" && shown == "" {
			shown = top
		}
		return &davFile{File: fh, hideInternal: abs == root || relTo(root, abs) == "", name: shown,
			fs: f, disk: disk, rel: rel, mount: mnt}, nil
	}
	_, root, abs, err := f.resolve(name, Write, true)
	if err != nil {
		return nil, err
	}
	if abs == root {
		return nil, os.ErrPermission
	}
	if info, err := os.Lstat(abs); err == nil && info.IsDir() {
		return nil, os.ErrExist
	}
	// Whole-file writes (PUT) go through a temporary file next to the
	// target and replace it only once complete.
	if flag&os.O_TRUNC != 0 {
		tmpDir := filepath.Join(root, fsx.TmpDir) // same disk: the rename is atomic
		if err := os.MkdirAll(tmpDir, 0o700); err != nil {
			return nil, err
		}
		tmp, err := os.CreateTemp(tmpDir, "dav-*")
		if err != nil {
			return nil, err
		}
		want := int64(-1)
		if n, ok := ctx.Value(davLenKey).(int64); ok {
			want = n
		}
		up := &davUpload{File: tmp, target: abs, want: want, room: -1, s: f.s, disk: disk, rel: rel}
		if room, qe := f.s.writeRoom(ctx, f.u, disk, rel); room >= 0 {
			up.room, up.qe = room, qe
			up.slot, _ = ctx.Value(davQuotaKey).(*quotaSlot)
			if want > 0 {
				// Hold the space while the body arrives, so parallel uploads
				// can't together go past the limit.
				done, err := f.s.reserveQuota(ctx, f.u, disk, rel, want)
				if err != nil {
					tmp.Close()
					os.Remove(tmp.Name())
					if up.slot != nil {
						up.slot.q = err
					}
					return nil, err
				}
				up.release = done
			}
		}
		up.keep = func() func() { return f.s.keepVersion(f.u.ID, disk, abs) }
		if t, ok := ctx.Value(davMtimeKey).(time.Time); ok {
			up.mtime = t
		}
		return up, nil
	}
	fh, err := os.OpenFile(abs, flag, 0o644)
	if err != nil {
		return nil, err
	}
	return &davFile{File: fh}, nil
}

func diskNameIf(rel, disk string) string {
	if rel == "" {
		return disk
	}
	return ""
}

// davFile hides Browsy's internal folders in the disk root listing.
type davFile struct {
	*os.File
	hideInternal bool
	name         string // the disk name, for a disk root

	fs        *davFS // for the Nextcloud properties
	disk, rel string
	mount     *mount // a shared folder at the person's top level
}

func (d *davFile) Readdir(count int) ([]fs.FileInfo, error) {
	list, err := d.File.Readdir(count)
	var p *perms
	if d.fs != nil {
		p = d.fs.s.permsFor(d.fs.u)
	}
	out := list[:0]
	for _, fi := range list {
		if d.hideInternal && strings.HasPrefix(fi.Name(), fsx.InternalPrefix) {
			continue
		}
		if p != nil && !p.Shows(d.disk, path.Join(d.rel, fi.Name())) {
			continue // a folder this user may not open
		}
		if fi.Mode()&fs.ModeSymlink != 0 && d.fs != nil {
			// A link that leads off the disk (or nowhere) can't be opened:
			// listing it would make clients fail on it.
			if _, err := fsx.Resolve(disks.Dir(d.fs.s.Cfg.DisksRoot, d.disk), path.Join(d.rel, fi.Name())); err != nil {
				continue
			}
		}
		out = append(out, fi)
	}
	return out, err
}

func (d *davFile) Stat() (fs.FileInfo, error) {
	fi, err := d.File.Stat()
	if err != nil {
		return nil, err
	}
	if d.name != "" {
		fi = renamed{fi, d.name}
	}
	if !fi.IsDir() {
		return etagInfo{fi}, nil
	}
	return fi, nil
}

// etagInfo gives files the same strong ETag as the sync API, so If-Match
// works the same everywhere.
type etagInfo struct{ fs.FileInfo }

func (e etagInfo) ETag(context.Context) (string, error) { return strongETag(e.FileInfo), nil }

// davUpload writes to a temporary file and renames it over the target on
// Close, unless the body was cut short.
type davUpload struct {
	*os.File
	target  string
	want    int64     // Content-Length, -1 if unknown
	mtime   time.Time // modification time asked for by the client (X-OC-MTime)
	written int64
	once    sync.Once
	keep    func() (undo func()) // keeps the file being replaced as a version

	room      int64            // bytes the owner's space limit allows (-1: no limit)
	release   func(kept int64) // ends the space reserved for a known length (nil: none)
	qe        error            // a *quotaError or *sizeError
	slot      *quotaSlot
	s         *Server
	disk, rel string
}

func (u *davUpload) Write(p []byte) (int, error) {
	if u.room >= 0 && u.written+int64(len(p)) > u.room {
		if u.slot != nil {
			u.slot.q = u.qe
		}
		return 0, u.qe
	}
	n, err := u.File.Write(p)
	u.written += int64(n)
	return n, err
}

func (u *davUpload) ReadFrom(r io.Reader) (int64, error) {
	// Keep the byte count: io.Copy would otherwise use os.File.ReadFrom.
	return io.Copy(struct{ io.Writer }{u}, r)
}

func (u *davUpload) Close() error {
	var err error
	u.once.Do(func() {
		var kept int64
		if u.release != nil {
			defer func() { u.release(kept) }()
		}
		tmp := u.File.Name()
		if err = u.File.Close(); err != nil {
			os.Remove(tmp)
			return
		}
		if u.want >= 0 && u.written != u.want {
			os.Remove(tmp)
			err = io.ErrUnexpectedEOF
			return
		}
		os.Chmod(tmp, 0o644) // CreateTemp makes it private
		undo := func() {}
		if u.keep != nil {
			undo = u.keep()
		}
		if err = os.Rename(tmp, u.target); err != nil {
			undo()
			os.Remove(tmp)
			return
		}
		if u.release != nil {
			kept = u.written
		} else if u.s != nil {
			u.s.wroteQuota(u.disk, u.rel, u.written)
		}
	})
	return err
}

// Stat reports the finished file's name (webdav uses it for the ETag). It
// is called once the body is written and before Close, so this is where the
// client's modification time is applied: the ETag then matches the file.
func (u *davUpload) Stat() (fs.FileInfo, error) {
	if !u.mtime.IsZero() {
		os.Chtimes(u.File.Name(), u.mtime, u.mtime)
	}
	fi, err := u.File.Stat()
	if err != nil {
		return nil, err
	}
	return etagInfo{renamed{fi, filepath.Base(u.target)}}, nil
}

// ---- the virtual root: one folder per readable disk ----

type rootInfo struct{}

func (rootInfo) Name() string       { return "/" }
func (rootInfo) Size() int64        { return 0 }
func (rootInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (rootInfo) ModTime() time.Time { return time.Time{} }
func (rootInfo) IsDir() bool        { return true }
func (rootInfo) Sys() any           { return nil }

type renamed struct {
	fs.FileInfo
	name string
}

func (r renamed) Name() string { return r.name }

func (f *davFS) diskList() *rootDir {
	var infos []fs.FileInfo
	if f.nc {
		// The person's top level (toplevel.go).
		for _, name := range f.s.topDiskNames(f.u) {
			if fi, err := os.Stat(disks.Dir(f.s.Cfg.DisksRoot, name)); err == nil {
				infos = append(infos, renamed{fi, name})
			}
		}
		infos = append(infos, f.homeEntries()...)
		infos = append(infos, f.mountEntries()...)
		return &rootDir{infos: infos}
	}
	list, _ := disks.List(f.s.Cfg.DisksRoot, f.s.Cfg.RequireMount)
	for _, d := range list {
		if !d.Mounted || !f.s.permsFor(f.u).Visible(d.Name) {
			continue
		}
		if fi, err := os.Stat(disks.Dir(f.s.Cfg.DisksRoot, d.Name)); err == nil {
			infos = append(infos, renamed{fi, d.Name})
		}
	}
	return &rootDir{infos: infos}
}

type rootDir struct {
	infos []fs.FileInfo
	read  bool
	fs    *davFS
}

func (d *rootDir) Close() error                   { return nil }
func (d *rootDir) Read([]byte) (int, error)       { return 0, io.EOF }
func (d *rootDir) Seek(int64, int) (int64, error) { return 0, nil }
func (d *rootDir) Write([]byte) (int, error)      { return 0, os.ErrPermission }
func (d *rootDir) Stat() (fs.FileInfo, error)     { return rootInfo{}, nil }
func (d *rootDir) Readdir(count int) ([]fs.FileInfo, error) {
	if d.read {
		if count > 0 {
			return nil, io.EOF
		}
		return nil, nil
	}
	d.read = true
	return d.infos, nil
}

// quotaSlot carries a space-limit refusal from deep in a WebDAV write to
// the response, which then says 507 and why (webdav itself would say 405
// or 500).
type quotaSlot struct{ q error } // a *quotaError (507) or *sizeError (413)

type quotaWriter struct {
	http.ResponseWriter
	slot     *quotaSlot
	replaced bool
}

func (q *quotaWriter) WriteHeader(code int) {
	if code >= 400 && q.slot.q != nil {
		q.replaced = true
		h := q.Header()
		h.Del("Content-Length")
		h.Set("Content-Type", "text/plain; charset=utf-8")
		q.ResponseWriter.WriteHeader(limitStatus(q.slot.q))
		io.WriteString(q.ResponseWriter, q.slot.q.Error()+"\n")
		return
	}
	q.ResponseWriter.WriteHeader(code)
}

func (q *quotaWriter) Write(b []byte) (int, error) {
	if q.replaced {
		return len(b), nil
	}
	return q.ResponseWriter.Write(b)
}

func (q *quotaWriter) Flush() {
	if f, ok := q.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
