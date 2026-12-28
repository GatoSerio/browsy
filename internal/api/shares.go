package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/extract"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Share links give anyone with the URL read-only access to one file or
// folder. A link works only while its owner could still read the item: if
// the owner is disabled or loses access to the disk, the link stops too.
// An edit link to a text file also lets them change it, live, while its
// owner may change it (liveguest.go).

type share struct {
	ID        int64      `json:"id"`
	Token     string     `json:"token"`
	Disk      string     `json:"disk"`
	Path      string     `json:"path"`
	Name      string     `json:"name"`
	IsDir     bool       `json:"isDir"`
	Password  bool       `json:"hasPassword"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Downloads int64      `json:"downloads"`
	CreatedAt time.Time  `json:"createdAt"`
	Revoked   bool       `json:"revoked"`
	Expired   bool       `json:"expired"`
	Owner     string     `json:"owner,omitempty"`
	URL       string     `json:"url,omitempty"` // the public link, when BROWSY_SHARE_URL (or BASE_URL) is set
	Label     string     `json:"label,omitempty"`
	CanEdit   bool       `json:"canEdit"`
	// How it has been used (sharestats.go): opened, and when; downloaded
	// when; and whether its owner is emailed when it is opened.
	Views          int64      `json:"views"`
	LastViewAt     *time.Time `json:"lastViewAt,omitempty"`
	LastDownloadAt *time.Time `json:"lastDownloadAt,omitempty"`
	Notify         bool       `json:"notify"`
	// Module is set for a link to what a module keeps (modules_links.go).
	// Disk is then "", and Path is the module's name for it.
	Module string `json:"module,omitempty"`

	ownerID int64
	pwHash  string
	owner   *auth.User // set by liveShare
}

const shareCols = `s.id, s.token, s.disk, s.path, s.is_dir, COALESCE(s.pw_hash, ''), s.expires_at, s.downloads, s.created_at, s.revoked, s.user_id, u.username, s.label, s.can_edit, s.views, s.last_view_at, s.last_download_at, s.notify, s.module`

func scanShare(sc interface{ Scan(...any) error }) (*share, error) {
	var sh share
	var exp sql.NullInt64
	var created int64
	var viewed, downloaded sql.NullInt64
	if err := sc.Scan(&sh.ID, &sh.Token, &sh.Disk, &sh.Path, &sh.IsDir, &sh.pwHash, &exp, &sh.Downloads, &created, &sh.Revoked, &sh.ownerID, &sh.Owner, &sh.Label, &sh.CanEdit,
		&sh.Views, &viewed, &downloaded, &sh.Notify, &sh.Module); err != nil {
		return nil, err
	}
	sh.LastViewAt, sh.LastDownloadAt = unixTime(viewed), unixTime(downloaded)
	sh.Name = path.Base(sh.Path)
	if sh.Path == "" {
		sh.Name = sh.Disk
	}
	if sh.Module != "" {
		sh.Name = sh.Label
	}
	sh.Password = sh.pwHash != ""
	sh.CreatedAt = time.Unix(created, 0).UTC()
	if exp.Valid {
		t := time.Unix(exp.Int64, 0).UTC()
		sh.ExpiresAt = &t
		sh.Expired = time.Now().After(t)
	}
	return &sh, nil
}

func (s *Server) sharesList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	q := `SELECT ` + shareCols + ` FROM shares s JOIN users u ON u.id = s.user_id`
	var args []any
	if !(u.IsAdmin() && r.URL.Query().Get("all") == "1") {
		// Theirs, and any link to what is in their home folder.
		home, hargs := s.homeWhere(u, "s.")
		q += ` WHERE (s.user_id = ? OR ` + home + `)`
		args = append(append(args, u.ID), hargs...)
	}
	if p := r.URL.Query().Get("path"); p != "" { // shares of one item
		if len(args) == 0 {
			q += ` WHERE`
		} else {
			q += ` AND`
		}
		q += ` s.disk = ? AND s.path = ? AND s.module = ?`
		args = append(args, r.URL.Query().Get("disk"), strings.Trim(p, "/"), r.URL.Query().Get("module"))
	}
	rows, err := s.DB.QueryContext(r.Context(), q+` ORDER BY s.created_at DESC, s.id DESC`, args...)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	out := []*share{}
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			failErr(w, err)
			return
		}
		sh.URL = s.shareLink(sh.Token)
		out = append(out, sh)
	}
	writeJSON(w, http.StatusOK, out)
}

func newToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) shareCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk        string `json:"disk"`
		Path        string `json:"path"`
		Password    string `json:"password"`
		ExpiresDays int    `json:"expiresDays"` // 0 = never
		CanEdit     bool   `json:"canEdit"`     // a text file anyone with the link may edit
		Notify      bool   `json:"notify"`      // email me when someone opens it
		Module      string `json:"module"`      // path is this module's, and there is no disk
	}
	if !readJSON(w, r, &req) {
		return
	}
	var abs, rel, label string
	var isDir bool
	if req.Module != "" {
		name, err := s.linkedName(r, req.Module, req.Path)
		if err != nil {
			failLinked(w, err)
			return
		}
		if req.CanEdit {
			fail(w, http.StatusBadRequest, "only a file can be edited by link")
			return
		}
		req.Disk, rel, label = "", req.Path, name
	} else {
		root, a, ok := s.resolve(w, r, req.Disk, req.Path, Read)
		if !ok || !s.checkTree(w, r, req.Disk, relTo(root, a), Read) {
			return
		}
		abs, rel = a, relTo(root, a)
		if why := s.canMakeLinks(userFrom(r), req.Disk, rel); why != "" {
			fail(w, http.StatusForbidden, why)
			return
		}
		info, err := os.Stat(abs)
		if err != nil {
			failErr(w, err)
			return
		}
		isDir = info.IsDir()
	}
	if req.ExpiresDays < 0 || req.ExpiresDays > 3650 {
		fail(w, http.StatusBadRequest, "expiry must be between 0 and 3650 days")
		return
	}
	var pw any
	if req.Password != "" {
		if len(req.Password) < 8 {
			fail(w, http.StatusBadRequest, "use a password of at least 8 characters")
			return
		}
		h, err := auth.HashPassword(req.Password)
		if err != nil {
			failErr(w, err)
			return
		}
		pw = h
	}
	var exp any
	if req.ExpiresDays > 0 {
		exp = time.Now().Add(time.Duration(req.ExpiresDays) * 24 * time.Hour).Unix()
	}
	e := linkExpiry(exp)
	if err := s.checkLinkRules(r.Context(), userFrom(r), pw != nil, &e); err != nil {
		failLinkRule(w, err)
		return
	}
	exp = storedExpiry(e)
	if req.CanEdit && !s.canEditLink(w, r, req.Disk, rel, abs) {
		return
	}
	if req.Notify && !s.checkLinkEmail(w, r) {
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `INSERT INTO shares(token, user_id, disk, path, is_dir, pw_hash, expires_at, created_at, can_edit, notify, label, module) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		newToken(18), userFrom(r).ID, req.Disk, rel, isDir, pw, exp, time.Now().Unix(), req.CanEdit, req.Notify, label, req.Module)
	if err != nil {
		failErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	s.audit(r, "share_created", req.Disk, rel, map[string]any{"password": pw != nil, "expiresDays": req.ExpiresDays, "canEdit": req.CanEdit})
	sh, err := scanShare(s.DB.QueryRowContext(r.Context(), `SELECT `+shareCols+` FROM shares s JOIN users u ON u.id = s.user_id WHERE s.id = ?`, id))
	if err != nil {
		failErr(w, err)
		return
	}
	sh.URL = s.shareLink(sh.Token)
	writeJSON(w, http.StatusCreated, sh)
}

// canMakeLinks says why the person can't make a share link or an upload
// link to disk/rel ("" if they can). As with sharing with people, what is
// in a home folder is for its owner to publish; elsewhere, links are for
// what an admin opened to them, not what someone shared with them. Links
// already made are checked again on every use (liveShare, liveRequest).
func (s *Server) canMakeLinks(u *auth.User, disk, rel string) string {
	rel = cleanRel(rel)
	if u.IsAdmin() {
		return ""
	}
	// The homes disk itself holds everyone's home folder: a link to it
	// would publish all of them, whatever access an admin gave there.
	if s.containsHomes(disk, rel) {
		return "it holds everyone's home folders: only an admin can make links to it"
	}
	if s.inHome(u, disk, rel) {
		return ""
	}
	if _, ok := s.homeOwnerID(disk, rel); ok {
		return "only its owner can make links to what is in their home folder"
	}
	if _, g := s.permsFor(u).decide(disk, rel); g != nil && g.sharedBy != "" {
		return "it was shared with you: only its owner can make links to it"
	}
	return ""
}

// shareLink is the address to hand out for a share. Without a configured
// public address the web app builds it from the address it is open on.
func (s *Server) shareLink(token string) string {
	if s.Cfg.ShareURL == "" {
		return ""
	}
	return s.Cfg.ShareURL + "/s/" + token
}

// ownShare loads a share the user may manage: their own, any to what is
// in their home folder, or any for admins.
func (s *Server) ownShare(w http.ResponseWriter, r *http.Request) (*share, bool) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	sh, err := scanShare(s.DB.QueryRowContext(r.Context(), `SELECT `+shareCols+` FROM shares s JOIN users u ON u.id = s.user_id WHERE s.id = ?`, id))
	u := userFrom(r)
	if err != nil || (sh.ownerID != u.ID && !u.IsAdmin() && !s.inHome(u, sh.Disk, sh.Path)) {
		fail(w, http.StatusNotFound, "no such share")
		return nil, false
	}
	return sh, true
}

func (s *Server) shareUpdate(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	var req struct {
		Revoked     *bool `json:"revoked"`
		ExpiresDays *int  `json:"expiresDays"` // from now; 0 = never
		CanEdit     *bool `json:"canEdit"`
		Notify      *bool `json:"notify"` // email the owner when someone opens it
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Notify != nil {
		if *req.Notify && !s.checkLinkEmail(w, r) {
			return
		}
		s.DB.Exec(`UPDATE shares SET notify = ? WHERE id = ?`, *req.Notify, sh.ID)
	}
	if req.CanEdit != nil && *req.CanEdit && !sh.CanEdit {
		if sh.Module != "" {
			fail(w, http.StatusBadRequest, "only a file can be edited by link")
			return
		}
		root, abs, ok := s.resolve(w, r, sh.Disk, sh.Path, Write)
		if !ok || !s.canEditLink(w, r, sh.Disk, relTo(root, abs), abs) {
			return
		}
	}
	if req.CanEdit != nil {
		s.DB.Exec(`UPDATE shares SET can_edit = ? WHERE id = ?`, *req.CanEdit, sh.ID)
	}
	if req.Revoked != nil {
		s.DB.Exec(`UPDATE shares SET revoked = ? WHERE id = ?`, *req.Revoked, sh.ID)
	}
	if req.ExpiresDays != nil {
		d := *req.ExpiresDays
		if d < 0 || d > 3650 {
			fail(w, http.StatusBadRequest, "expiry must be between 0 and 3650 days")
			return
		}
		var exp any
		if d > 0 {
			exp = time.Now().Add(time.Duration(d) * 24 * time.Hour).Unix()
		}
		e := linkExpiry(exp)
		if err := s.checkLinkRules(r.Context(), userFrom(r), true, &e); err != nil {
			failLinkRule(w, err)
			return
		}
		exp = storedExpiry(e)
		s.DB.Exec(`UPDATE shares SET expires_at = ? WHERE id = ?`, exp, sh.ID)
	}
	s.audit(r, "share_updated", sh.Disk, sh.Path, req)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) shareDelete(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.ownShare(w, r)
	if !ok {
		return
	}
	if _, err := s.DB.Exec(`DELETE FROM shares WHERE id = ?`, sh.ID); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "share_deleted", sh.Disk, sh.Path, nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- public side ----

var errShareGone = errors.New("this link does not exist or has expired")

// liveShare loads a share by its token and checks it may still be used.
func (s *Server) liveShare(r *http.Request) (*share, error) {
	tok := chi.URLParam(r, "token")
	if len(tok) < 16 || len(tok) > 64 {
		return nil, errShareGone
	}
	sh, err := scanShare(s.DB.QueryRowContext(r.Context(), `SELECT `+shareCols+` FROM shares s JOIN users u ON u.id = s.user_id
		WHERE s.token = ? AND `+auth.Active("u"), tok))
	if err != nil || sh.Revoked || sh.Expired {
		return nil, errShareGone
	}
	owner, may := s.linkOwner(r.Context(), sh)
	sh.owner = owner
	if sh.Module != "" { // the module looks at each thing it shows
		if _, on := s.linkModule(sh.Module); !on || !may {
			return nil, errShareGone
		}
		return sh, nil
	}
	// The link works while its owner may still read all of what it shares,
	// and may still make links, to it too (not to what was only shared with them).
	if s.treeAccess(owner, sh.Disk, sh.Path) < Read || !may || s.canMakeLinks(owner, sh.Disk, sh.Path) != "" {
		return nil, errShareGone
	}
	return sh, nil
}

// shareSecret signs unlock cookies. It is made on first use and kept in the
// settings table, so unlocked links survive restarts.
func (s *Server) shareSecret() []byte {
	s.shareKeyOnce.Do(func() {
		var v string
		if s.DB.QueryRow(`SELECT value FROM settings WHERE key = 'share_secret'`).Scan(&v) == nil {
			if b, err := hex.DecodeString(strings.Trim(v, `"`)); err == nil && len(b) == 32 {
				s.shareKey = b
				return
			}
		}
		b := make([]byte, 32)
		rand.Read(b)
		s.DB.Exec(`INSERT INTO settings(key, value) VALUES ('share_secret', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, `"`+hex.EncodeToString(b)+`"`)
		s.shareKey = b
	})
	return s.shareKey
}

func shareCookie(sh *share) string { return "browsy_share_" + strconv.FormatInt(sh.ID, 10) }

// unlockMAC binds the cookie to the share, its expiry time and its current
// password, so changing or removing the share invalidates it.
func (s *Server) unlockMAC(sh *share, until int64) string {
	m := hmac.New(sha256.New, s.shareSecret())
	m.Write([]byte(strconv.FormatInt(sh.ID, 10) + "|" + strconv.FormatInt(until, 10) + "|" + sh.pwHash))
	return strconv.FormatInt(until, 10) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) unlocked(r *http.Request, sh *share) bool {
	if sh.pwHash == "" {
		return true
	}
	c, err := r.Cookie(shareCookie(sh))
	if err != nil {
		return false
	}
	until, _, ok := strings.Cut(c.Value, ".")
	n, err := strconv.ParseInt(until, 10, 64)
	if !ok || err != nil || time.Now().Unix() > n {
		return false
	}
	return hmac.Equal([]byte(c.Value), []byte(s.unlockMAC(sh, n)))
}

// openShare loads a usable, unlocked share of a file or folder, or answers
// the request.
func (s *Server) openShare(w http.ResponseWriter, r *http.Request) (*share, bool) {
	sh, ok := s.openLink(w, r)
	if ok && sh.Module != "" {
		fail(w, http.StatusNotFound, "not found")
		return nil, false
	}
	return sh, ok
}

// openLink is openShare for a module's links too.
func (s *Server) openLink(w http.ResponseWriter, r *http.Request) (*share, bool) {
	sh, err := s.liveShare(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return nil, false
	}
	if !s.unlocked(r, sh) {
		fail(w, http.StatusUnauthorized, "this link needs a password")
		return nil, false
	}
	return sh, true
}

// shareResolve maps a path inside the shared item to an absolute path.
// rel is relative to the shared folder ("" for the item itself).
func (s *Server) shareResolve(w http.ResponseWriter, sh *share, rel string) (root, abs string, ok bool) {
	if sh.Disk == "" {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	root = disks.Dir(s.Cfg.DisksRoot, sh.Disk)
	if _, err := os.Stat(root); err != nil || (s.Cfg.RequireMount && !disks.IsMountPoint(root)) {
		fail(w, http.StatusServiceUnavailable, "the disk holding this item is offline")
		return "", "", false
	}
	rel = strings.Trim(path.Clean("/"+rel), "/")
	if rel != "" && !sh.IsDir {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	full := strings.Trim(path.Join(sh.Path, rel), "/")
	if fsx.IsInternal(full) {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	abs, err := fsx.Resolve(root, full)
	if err != nil {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	// Symlinks must not lead out of the shared folder.
	real := relTo(root, abs)
	if fsx.IsInternal(real) || !(sh.Path == "" || real == sh.Path || strings.HasPrefix(real, sh.Path+"/")) {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	if _, err := os.Stat(abs); err != nil {
		fail(w, http.StatusNotFound, "not found")
		return "", "", false
	}
	return root, abs, true
}

func (s *Server) shareInfo(w http.ResponseWriter, r *http.Request) {
	sh, err := s.liveShare(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	out := map[string]any{
		"needsPassword": sh.pwHash != "",
		"unlocked":      s.unlocked(r, sh),
	}
	// Behind a password, the link says nothing about what it holds or who
	// shared it until the password is given.
	if out["unlocked"] == true {
		out["name"], out["isDir"], out["owner"], out["expiresAt"] = sh.Name, sh.IsDir, sh.Owner, sh.ExpiresAt
		if sh.Module != "" {
			name, err := s.linkedName(asOwner(r, sh), sh.Module, sh.Path)
			if err != nil { // nothing is left of it, or nothing its owner may share
				fail(w, http.StatusNotFound, errShareGone.Error())
				return
			}
			out["name"], out["module"] = name, sh.Module
			s.countView(w, r, sh)
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusOK, out)
			return
		}
		out["canEdit"] = s.linkEditable(sh)
		s.countView(w, r, sh)
		if _, abs, ok := s.shareResolve(w, sh, ""); ok {
			if info, err := os.Stat(abs); err == nil {
				out["size"], out["mtime"] = info.Size(), info.ModTime().UTC()
			}
		} else {
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) shareUnlock(w http.ResponseWriter, r *http.Request) {
	sh, err := s.liveShare(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	var req struct{ Password string }
	if !readJSON(w, r, &req) {
		return
	}
	done, ok := s.linkPasswordTry(w, r, "share:"+sh.Token)
	if !ok {
		return
	}
	wrong := false
	defer func() { done(wrong) }()
	if sh.pwHash == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if ok, _ := auth.CheckPassword(sh.pwHash, req.Password); !ok {
		wrong = true
		fail(w, http.StatusUnauthorized, "wrong password")
		return
	}
	until := time.Now().Add(12 * time.Hour).Unix()
	http.SetCookie(w, &http.Cookie{
		Name:     shareCookie(sh),
		Value:    s.unlockMAC(sh, until),
		Path:     "/api/s/" + sh.Token,
		Expires:  time.Unix(until, 0),
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) shareList(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	if !sh.IsDir {
		fail(w, http.StatusBadRequest, "not a folder")
		return
	}
	root, abs, ok := s.shareResolve(w, sh, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	des, err := os.ReadDir(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	atDiskRoot := relTo(root, abs) == ""
	out := make([]entry, 0, len(des))
	for _, de := range des {
		if atDiskRoot && strings.HasPrefix(de.Name(), fsx.InternalPrefix) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			// Only links that stay inside the share are listed.
			t, err := os.Stat(filepath.Join(abs, de.Name()))
			real, err2 := filepath.EvalSymlinks(filepath.Join(abs, de.Name()))
			if err != nil || err2 != nil {
				continue
			}
			rr := relTo(root, real)
			if !(sh.Path == "" || rr == sh.Path || strings.HasPrefix(rr, sh.Path+"/")) || fsx.IsInternal(rr) {
				continue
			}
			info = t
		}
		e := entry{Name: de.Name(), IsDir: info.IsDir(), Size: info.Size(), MTime: info.ModTime().UTC()}
		if e.IsDir {
			e.Size = 0
		}
		out = append(out, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": strings.Trim(path.Clean("/"+r.URL.Query().Get("path")), "/"), "entries": out})
}

func (s *Server) countDownload(sh *share) {
	s.DB.Exec(`UPDATE shares SET downloads = downloads + 1, last_download_at = ? WHERE id = ?`, time.Now().Unix(), sh.ID)
}

func (s *Server) shareRaw(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	_, abs, ok := s.shareResolve(w, sh, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	dl := r.URL.Query().Get("download") == "1"
	if dl && r.Header.Get("Range") == "" {
		s.countDownload(sh)
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	serveFile(w, r, abs, dl)
}

func (s *Server) shareZip(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	root, dirAbs, ok := s.shareResolve(w, sh, q.Get("path"))
	if !ok {
		return
	}
	names := uniq(q["name"])
	var items []string
	if len(names) == 0 { // the whole folder (or file)
		items, names = []string{dirAbs}, []string{filepath.Base(dirAbs)}
	} else {
		for _, n := range names {
			if fsx.ValidName(n) != nil {
				fail(w, http.StatusBadRequest, "invalid name")
				return
			}
			_, abs, ok := s.shareResolve(w, sh, path.Join(q.Get("path"), n))
			if !ok {
				return
			}
			items = append(items, abs)
		}
	}
	s.countDownload(sh)
	streamZip(w, r, root, items, names)
}

func (s *Server) shareThumb(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	_, abs, ok := s.shareResolve(w, sh, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	s.serveThumb(w, r, abs)
}

func (s *Server) shareOffice(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	_, abs, ok := s.shareResolve(w, sh, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	serveOffice(w, r, abs, true)
}

// ---- Office previews ----

func (s *Server) fsOffice(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	serveOffice(w, r, abs, false)
}

// Office previews run a few at a time, each within officeTimeout (waiting
// for a turn included), so crafted files can't keep the server busy.
// Anonymous share visitors get one preview at a time per address and at
// most officeAnonSlots of the slots, so one is always left for people who
// are logged in. Results are kept a few minutes per version of the file
// (officePreviews), so asking again doesn't parse it again.
var (
	officeSlots     = make(chan struct{}, 3)
	officeAnonSlots = make(chan struct{}, 2)
	officeTimeout   = 20 * time.Second
	officeKeep      = 5 * time.Minute
)

func serveOffice(w http.ResponseWriter, r *http.Request, abs string, anon bool) {
	ctx, cancel := context.WithTimeout(r.Context(), officeTimeout)
	defer cancel()
	f, err := os.Open(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	if info.Size() > extract.MaxDocFile {
		fail(w, http.StatusRequestEntityTooLarge, "this document is too large to preview")
		return
	}
	busy := officeFail(http.StatusServiceUnavailable, "the server is busy, try again in a moment", 0)
	res, ok := officePreviews.do(ctx, officeKey(abs, info), func() officeResult {
		if anon {
			ip := crowdIP(r)
			if !officeVisitors.take(ip) {
				return officeFail(http.StatusTooManyRequests, "another preview is still being prepared for you, try again in a moment", 0)
			}
			defer officeVisitors.done(ip)
			select {
			case officeAnonSlots <- struct{}{}:
				defer func() { <-officeAnonSlots }()
			case <-ctx.Done():
				return busy
			}
		}
		select {
		case officeSlots <- struct{}{}:
			defer func() { <-officeSlots }()
		case <-ctx.Done():
			return busy
		}
		doc, err := parseOffice(ctx, f, info.Size(), info.Name())
		switch {
		case err != nil && r.Context().Err() != nil:
			return busy // the client left: nothing to keep
		case err != nil && ctx.Err() != nil:
			return officeFail(http.StatusServiceUnavailable, "this document takes too long to preview", officeKeep/5)
		case err != nil:
			return officeFail(http.StatusUnprocessableEntity, err.Error(), officeKeep)
		}
		return officeJSON(http.StatusOK, doc, officeKeep)
	})
	if !ok {
		res = busy
	}
	res.write(w)
}
