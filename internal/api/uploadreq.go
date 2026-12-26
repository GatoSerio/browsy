package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Upload requests: a link that lets someone without an account put files
// into one folder, without seeing what is in it. Files are written as the
// link's owner, with their access, space limit and largest-file limit, and
// never replace anything (a name in use gets a number). The link works
// while its owner may change the folder and may make share links; it may
// have a password, an end date and size limits of its own. Uploaders may
// give a name: their files go into a folder by that name, or get it in
// front of theirs.

type uploadRequest struct {
	ID           int64      `json:"id"`
	Token        string     `json:"token"`
	Disk         string     `json:"disk"`
	Path         string     `json:"path"`
	Name         string     `json:"name"`
	Label        string     `json:"label,omitempty"`
	HasPassword  bool       `json:"hasPassword"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	Expired      bool       `json:"expired"`
	Revoked      bool       `json:"revoked"`
	MaxBytes     int64      `json:"maxBytes"`
	MaxFile      int64      `json:"maxFile"`
	NameMode     string     `json:"nameMode"`
	CreatedAt    time.Time  `json:"createdAt"`
	Files        int64      `json:"files"`
	Bytes        int64      `json:"bytes"`
	LastUploadAt *time.Time `json:"lastUploadAt,omitempty"`
	Notify       bool       `json:"notify"`
	Open         int        `json:"open"` // unfinished uploads
	Owner        string     `json:"owner,omitempty"`
	URL          string     `json:"url,omitempty"`

	ownerID int64
	pwHash  string
}

const reqCols = `r.id, r.token, r.disk, r.path, r.label, COALESCE(r.pw_hash, ''), r.expires_at, r.max_bytes, r.max_file, r.name_mode,
	r.revoked, r.created_at, r.files, r.bytes, r.last_upload_at, r.notify, r.user_id, u.username`

const reqFrom = ` FROM upload_requests r JOIN users u ON u.id = r.user_id`

func scanRequest(sc interface{ Scan(...any) error }) (*uploadRequest, error) {
	var q uploadRequest
	var exp, last sql.NullInt64
	var created int64
	if err := sc.Scan(&q.ID, &q.Token, &q.Disk, &q.Path, &q.Label, &q.pwHash, &exp, &q.MaxBytes, &q.MaxFile, &q.NameMode,
		&q.Revoked, &created, &q.Files, &q.Bytes, &last, &q.Notify, &q.ownerID, &q.Owner); err != nil {
		return nil, err
	}
	q.Name = itemName(q.Disk, q.Path, "")
	q.HasPassword = q.pwHash != ""
	q.CreatedAt = time.Unix(created, 0).UTC()
	q.LastUploadAt = unixTime(last)
	if exp.Valid {
		t := time.Unix(exp.Int64, 0).UTC()
		q.ExpiresAt = &t
		q.Expired = time.Now().After(t)
	}
	return &q, nil
}

func (s *Server) requestLink(token string) string {
	if s.Cfg.ShareURL == "" {
		return ""
	}
	return s.Cfg.ShareURL + "/u/" + token
}

// ---- the owner's side ----

func (s *Server) uploadRequestsList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var where []string
	var args []any
	if !(u.IsAdmin() && r.URL.Query().Get("all") == "1") {
		// Theirs, and any upload link into their home folder.
		home, hargs := s.homeWhere(u, "r.")
		where = append(where, `(r.user_id = ? OR `+home+`)`)
		args = append(append(args, u.ID), hargs...)
	}
	if p := r.URL.Query().Get("path"); p != "" || r.URL.Query().Has("disk") {
		where = append(where, `r.disk = ? AND r.path = ?`)
		args = append(args, r.URL.Query().Get("disk"), cleanRel(p))
	}
	q := `SELECT ` + reqCols + reqFrom
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	rows, err := s.DB.QueryContext(r.Context(), q+` ORDER BY r.created_at DESC, r.id DESC`, args...)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	out := []*uploadRequest{}
	for rows.Next() {
		q, err := scanRequest(rows)
		if err != nil {
			failErr(w, err)
			return
		}
		q.URL = s.requestLink(q.Token)
		out = append(out, q)
	}
	rows.Close()
	for _, q := range out {
		q.Open = s.openRequestUploads(r.Context(), q.ID)
	}
	writeJSON(w, http.StatusOK, out)
}

// requestSettings are what the owner chooses for an upload request.
type requestSettings struct {
	Label    *string `json:"label"`
	MaxBytes *int64  `json:"maxBytes"` // 0 = any
	MaxFile  *int64  `json:"maxFile"`  // 0 = any
	NameMode *string `json:"nameMode"` // folder | prefix
	Notify   *bool   `json:"notify"`
}

func (q requestSettings) check() error {
	if q.Label != nil && utf8.RuneCountInString(*q.Label) > 100 {
		return errors.New("use a shorter title (up to 100 characters)")
	}
	if (q.MaxBytes != nil && *q.MaxBytes < 0) || (q.MaxFile != nil && *q.MaxFile < 0) {
		return errors.New("sizes can't be negative")
	}
	if q.NameMode != nil && *q.NameMode != "folder" && *q.NameMode != "prefix" {
		return errors.New("nameMode must be folder or prefix")
	}
	return nil
}

func (s *Server) uploadRequestCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		requestSettings
		Disk        string `json:"disk"`
		Path        string `json:"path"`
		Password    string `json:"password"`
		ExpiresDays int    `json:"expiresDays"` // 0 = never
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := req.check(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	root, abs, ok := s.resolve(w, r, req.Disk, req.Path, Write)
	if !ok {
		return
	}
	if why := s.canMakeLinks(userFrom(r), req.Disk, relTo(root, abs)); why != "" {
		fail(w, http.StatusForbidden, why)
		return
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		fail(w, http.StatusBadRequest, "files can only be asked for into a folder")
		return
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
	var e int64
	if req.ExpiresDays > 0 {
		e = time.Now().Add(time.Duration(req.ExpiresDays) * 24 * time.Hour).Unix()
	}
	if err := s.checkLinkRules(r.Context(), userFrom(r), pw != nil, &e); err != nil {
		failLinkRule(w, err)
		return
	}
	if req.Notify != nil && *req.Notify && !s.checkLinkEmail(w, r) {
		return
	}
	label, mode := "", "folder"
	if req.Label != nil {
		label = strings.TrimSpace(*req.Label)
	}
	if req.NameMode != nil {
		mode = *req.NameMode
	}
	var maxBytes, maxFile int64
	if req.MaxBytes != nil {
		maxBytes = *req.MaxBytes
	}
	if req.MaxFile != nil {
		maxFile = *req.MaxFile
	}
	rel := relTo(root, abs)
	res, err := s.DB.ExecContext(r.Context(), `INSERT INTO upload_requests(token, user_id, disk, path, label, pw_hash, expires_at, max_bytes, max_file, name_mode, created_at, notify)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, newToken(18), userFrom(r).ID, req.Disk, rel, label, pw, storedExpiry(e), maxBytes, maxFile, mode, time.Now().Unix(),
		req.Notify != nil && *req.Notify)
	if err != nil {
		failErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	s.audit(r, "upload_request_created", req.Disk, rel, map[string]any{"password": pw != nil, "expiresDays": req.ExpiresDays, "maxBytes": maxBytes, "maxFile": maxFile})
	q, err := scanRequest(s.DB.QueryRowContext(r.Context(), `SELECT `+reqCols+reqFrom+` WHERE r.id = ?`, id))
	if err != nil {
		failErr(w, err)
		return
	}
	q.URL = s.requestLink(q.Token)
	writeJSON(w, http.StatusCreated, q)
}

// ownRequest loads an upload request the user may manage: their own, any
// into their home folder, or any for admins.
func (s *Server) ownRequest(w http.ResponseWriter, r *http.Request) (*uploadRequest, bool) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	q, err := scanRequest(s.DB.QueryRowContext(r.Context(), `SELECT `+reqCols+reqFrom+` WHERE r.id = ?`, id))
	u := userFrom(r)
	if err != nil || (q.ownerID != u.ID && !u.IsAdmin() && !s.inHome(u, q.Disk, q.Path)) {
		fail(w, http.StatusNotFound, "no such upload request")
		return nil, false
	}
	return q, true
}

func (s *Server) uploadRequestUpdate(w http.ResponseWriter, r *http.Request) {
	q, ok := s.ownRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		requestSettings
		Revoked     *bool `json:"revoked"`
		ExpiresDays *int  `json:"expiresDays"` // from now; 0 = never
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := req.check(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Notify != nil && *req.Notify && !s.checkLinkEmail(w, r) {
		return
	}
	var exp any
	if req.ExpiresDays != nil {
		d := *req.ExpiresDays
		if d < 0 || d > 3650 {
			fail(w, http.StatusBadRequest, "expiry must be between 0 and 3650 days")
			return
		}
		var e int64
		if d > 0 {
			e = time.Now().Add(time.Duration(d) * 24 * time.Hour).Unix()
		}
		if err := s.checkLinkRules(r.Context(), userFrom(r), true, &e); err != nil {
			failLinkRule(w, err)
			return
		}
		exp = storedExpiry(e)
	}
	set := func(col string, v any) { s.DB.Exec(`UPDATE upload_requests SET `+col+` = ? WHERE id = ?`, v, q.ID) }
	if req.Label != nil {
		set("label", strings.TrimSpace(*req.Label))
	}
	if req.MaxBytes != nil {
		set("max_bytes", *req.MaxBytes)
	}
	if req.MaxFile != nil {
		set("max_file", *req.MaxFile)
	}
	if req.NameMode != nil {
		set("name_mode", *req.NameMode)
	}
	if req.Notify != nil {
		set("notify", *req.Notify)
		set("unnotified", 0)
	}
	if req.Revoked != nil {
		set("revoked", *req.Revoked)
	}
	if req.ExpiresDays != nil {
		set("expires_at", exp)
	}
	s.audit(r, "upload_request_updated", q.Disk, q.Path, req)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) uploadRequestDelete(w http.ResponseWriter, r *http.Request) {
	q, ok := s.ownRequest(w, r)
	if !ok {
		return
	}
	if _, err := s.DB.Exec(`DELETE FROM upload_requests WHERE id = ?`, q.ID); err != nil {
		failErr(w, err)
		return
	}
	// Its unfinished uploads go with it: a link made later may get its id.
	s.dropRequestUploads(q.ID)
	s.audit(r, "upload_request_deleted", q.Disk, q.Path, nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// dropRequestUploads removes the unfinished uploads through a link.
func (s *Server) dropRequestUploads(id int64) {
	rows, err := s.DB.Query(`SELECT id, disk FROM uploads WHERE request_id = ?`, id)
	if err != nil {
		return
	}
	type one struct{ id, disk string }
	var list []one
	for rows.Next() {
		var o one
		if rows.Scan(&o.id, &o.disk) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	for _, o := range list {
		s.dropUpload(o.id, o.disk)
	}
}

// dropUserUploads removes a person's unfinished uploads, those through
// their upload links included.
func (s *Server) dropUserUploads(uid int64) {
	rows, err := s.DB.Query(`SELECT id, disk FROM uploads WHERE user_id = ?
		OR request_id IN (SELECT id FROM upload_requests WHERE user_id = ?)`, uid, uid)
	if err != nil {
		return
	}
	type one struct{ id, disk string }
	var list []one
	for rows.Next() {
		var o one
		if rows.Scan(&o.id, &o.disk) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	for _, o := range list {
		s.dropUpload(o.id, o.disk)
	}
}

// ---- the public side ----

var errRequestGone = errors.New("this link does not exist or has expired")

// liveRequest loads an upload request by its token, checks that it may still
// be used, and returns it with its owner.
func (s *Server) liveRequest(r *http.Request) (*uploadRequest, *auth.User, error) {
	tok := chi.URLParam(r, "token")
	if len(tok) < 16 || len(tok) > 64 {
		return nil, nil, errRequestGone
	}
	q, err := scanRequest(s.DB.QueryRowContext(r.Context(), `SELECT `+reqCols+reqFrom+` WHERE r.token = ? AND `+auth.Active("u"), tok))
	if err != nil || q.Revoked || q.Expired {
		return nil, nil, errRequestGone
	}
	owner := &auth.User{}
	dest, done := auth.UserDest(owner)
	if s.DB.QueryRowContext(r.Context(), `SELECT `+auth.UserCols+` FROM users u WHERE u.id = ?`, q.ownerID).Scan(dest...) != nil {
		return nil, nil, errRequestGone
	}
	done()
	// The link works while its owner may change the folder and may make links, to it too.
	if s.accessAt(owner, q.Disk, q.Path) < Write || !s.limitsFor(r.Context(), owner.ID).ShareLinks || s.canMakeLinks(owner, q.Disk, q.Path) != "" {
		return nil, nil, errRequestGone
	}
	return q, owner, nil
}

func requestCookie(q *uploadRequest) string { return "browsy_upload_" + strconv.FormatInt(q.ID, 10) }

func (s *Server) requestMAC(q *uploadRequest, until int64) string {
	m := hmac.New(sha256.New, s.shareSecret())
	// The token too: ids of deleted links are used again.
	m.Write([]byte("upload|" + strconv.FormatInt(q.ID, 10) + "|" + q.Token + "|" + strconv.FormatInt(until, 10) + "|" + q.pwHash))
	return strconv.FormatInt(until, 10) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) requestUnlocked(r *http.Request, q *uploadRequest) bool {
	if q.pwHash == "" {
		return true
	}
	c, err := r.Cookie(requestCookie(q))
	if err != nil {
		return false
	}
	until, _, ok := strings.Cut(c.Value, ".")
	n, err := strconv.ParseInt(until, 10, 64)
	if !ok || err != nil || time.Now().Unix() > n {
		return false
	}
	return hmac.Equal([]byte(c.Value), []byte(s.requestMAC(q, n)))
}

// openRequest loads a usable, unlocked upload request, and the request as
// its owner makes it (for resolve, limits and the activity log).
func (s *Server) openRequest(w http.ResponseWriter, r *http.Request) (*uploadRequest, *http.Request, bool) {
	q, owner, err := s.liveRequest(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return nil, nil, false
	}
	if !s.requestUnlocked(r, q) {
		fail(w, http.StatusUnauthorized, "this link needs a password")
		return nil, nil, false
	}
	return q, r.WithContext(context.WithValue(r.Context(), userKey, owner)), true
}

// requestRoom is how many more bytes the link takes (-1: any), counting
// its unfinished uploads by what has arrived, as space limits do (a size
// announced but never sent holds back no other uploader). skip, if set, is
// an upload counted by its bytes alone, without the minimum charge: the one
// a chunk is being written to.
func (s *Server) requestRoom(ctx context.Context, q *uploadRequest, skip ...string) int64 {
	if q.MaxBytes <= 0 {
		return -1
	}
	self := ""
	if len(skip) > 0 {
		self = skip[0]
	}
	// The same uploads as those cleaning up keeps; every file costs at
	// least linkMinCharge.
	var pending int64
	s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN id = ? THEN received ELSE MAX(received, ?) END), 0)
		FROM uploads WHERE request_id = ? AND touched_at > ?`,
		self, linkMinCharge, q.ID, liveSince()).Scan(&pending)
	var done int64
	s.DB.QueryRowContext(ctx, `SELECT charged FROM upload_requests WHERE id = ?`, q.ID).Scan(&done)
	return max(0, q.MaxBytes-done-pending)
}

func (s *Server) requestInfo(w http.ResponseWriter, r *http.Request) {
	q, owner, err := s.liveRequest(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	out := map[string]any{"needsPassword": q.pwHash != "", "unlocked": s.requestUnlocked(r, q)}
	// Behind a password, the link says nothing until the password is given.
	if out["unlocked"] == true {
		as := r.WithContext(context.WithValue(r.Context(), userKey, owner))
		if _, _, ok := s.resolve(w, as, q.Disk, q.Path, Write); !ok {
			return
		}
		title := q.Label
		if title == "" {
			title = q.Name
		}
		out["title"], out["owner"], out["expiresAt"] = title, q.Owner, q.ExpiresAt
		out["maxBytes"], out["maxFile"], out["nameMode"] = q.MaxBytes, q.MaxFile, q.NameMode
		if room := s.requestRoom(r.Context(), q); room >= 0 {
			out["left"] = room
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) requestUnlock(w http.ResponseWriter, r *http.Request) {
	q, _, err := s.liveRequest(r)
	if err != nil {
		fail(w, http.StatusNotFound, err.Error())
		return
	}
	var req struct{ Password string }
	if !readJSON(w, r, &req) {
		return
	}
	done, ok := s.linkPasswordTry(w, r, "upload:"+q.Token)
	if !ok {
		return
	}
	wrong := false
	defer func() { done(wrong) }()
	if q.pwHash == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if ok, _ := auth.CheckPassword(q.pwHash, req.Password); !ok {
		wrong = true
		fail(w, http.StatusUnauthorized, "wrong password")
		return
	}
	until := time.Now().Add(12 * time.Hour).Unix()
	http.SetCookie(w, &http.Cookie{
		Name: requestCookie(q), Value: s.requestMAC(q, until), Path: "/api/u/" + q.Token, Expires: time.Unix(until, 0),
		HttpOnly: true, Secure: s.secureCookie(r), SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// uploaderName tidies the name an uploader gives ("" for none).
func uploaderName(n string) string {
	n = strings.Join(strings.FieldsFunc(n, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if rs := []rune(n); len(rs) > 40 {
		n = strings.TrimSpace(string(rs[:40]))
	}
	return n
}

// requestName is where a file goes inside the folder: its name, in a folder
// named after the uploader or with their name in front.
func requestName(mode, from, name string) (string, error) {
	if strings.ContainsFunc(name, unicode.IsControl) || strings.Contains(name, `\`) {
		return "", errors.New("invalid name")
	}
	if err := fsx.ValidName(name); err != nil {
		return "", err
	}
	from = uploaderName(from)
	if from == "" {
		return name, nil
	}
	if mode == "prefix" {
		name = from + " - " + name
		if err := fsx.ValidName(name); err != nil {
			return "", err
		}
		return name, nil
	}
	if err := fsx.ValidName(from); err != nil || strings.HasPrefix(from, ".") || strings.Contains(from, `\`) {
		return "", errors.New("use another name: it can't be a folder's name")
	}
	return from + "/" + name, nil
}

func (s *Server) requestUploadCreate(w http.ResponseWriter, r *http.Request) {
	q, as, ok := s.openRequest(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		From string `json:"from"` // the uploader's name, optional
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, err := requestName(q.NameMode, req.From, req.Name)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Size < 0 {
		fail(w, http.StatusBadRequest, "bad size")
		return
	}
	if q.MaxFile > 0 && req.Size > q.MaxFile {
		fail(w, http.StatusRequestEntityTooLarge, "files can be at most "+humanBytes(q.MaxFile)+" here")
		return
	}
	root, dirAbs, ok := s.resolve(w, as, q.Disk, q.Path, Write)
	if !ok {
		return
	}
	if info, err := os.Stat(dirAbs); err != nil || !info.IsDir() {
		fail(w, http.StatusNotFound, errRequestGone.Error())
		return
	}
	u := &upload{ID: randomID(), UserID: userFrom(as).ID, Disk: q.Disk, Dir: relTo(root, dirAbs), Name: name, Size: req.Size, Conflict: "rename"}
	// The uploader's folder: the one this browser made before, or a new
	// one. A folder already there by that name is never used, so the
	// answer is the same whether a name is taken or not.
	from, file, inFolder := strings.Cut(name, "/")
	mine := ""
	if inFolder {
		var ino uint64
		if mine, ino = s.madeFolder(r, q, dirAbs, from); mine != "" {
			u.Name = mine + "/" + file
			if ino != 0 {
				u.madeDir, u.madeIno = path.Join(u.Dir, mine), ino
			}
		}
	}
	if !inFolder || mine != "" {
		// The folder may have changed since, with access of its own, or a link.
		if _, _, ok := s.resolve(w, as, q.Disk, path.Join(u.Dir, u.Name), Write); !ok {
			return
		}
	}
	ctx := r.Context()
	ok = s.addUpload(w, r, u, root, q.ID, func() bool {
		open, fromAddr := s.requestOpen(ctx, q.ID, crowdIP(r))
		if open >= maxOpenUploads || fromAddr >= maxOpenPerAddr {
			fail(w, http.StatusTooManyRequests, "too many unfinished uploads: finish or cancel some first")
			return false
		}
		if !s.diskHasRoom(root, q.Disk, req.Size) {
			fail(w, http.StatusInsufficientStorage, "there isn't enough free space for this file")
			return false
		}
		if err := s.checkWrite(ctx, userFrom(as), q.Disk, path.Join(u.Dir, u.Name), req.Size); err != nil {
			var se *sizeError
			if errors.As(err, &se) {
				fail(w, http.StatusRequestEntityTooLarge, "files can be at most "+humanBytes(se.Max)+" here")
			} else {
				fail(w, limitStatus(err), "there isn't enough space left for this file")
			}
			return false
		}
		if room := s.requestRoom(ctx, q); room >= 0 && linkCharge(req.Size) > room {
			fail(w, http.StatusRequestEntityTooLarge, "this link takes only "+humanBytes(room)+" more")
			return false
		}
		if !s.linkFileLeft(ctx, q.ID) {
			fail(w, http.StatusTooManyRequests, "this link has taken many files lately: try again in an hour")
			return false
		}
		if !allowStart(s.linkStarts, strconv.FormatInt(q.ID, 10)+" "+crowdIP(r)) {
			fail(w, http.StatusTooManyRequests, "you have started many uploads here lately: try again in an hour")
			return false
		}
		if inFolder && mine == "" {
			made, ino, err := s.newUploaderFolder(as, q, dirAbs, u.Dir, from)
			if err != nil {
				failErr(w, err)
				return false
			}
			u.Name = made + "/" + file
			u.madeDir, u.madeIno = path.Join(u.Dir, made), ino
			s.rememberFolder(w, r, q, from, made, ino)
		}
		return true
	})
	if !ok {
		return
	}
	if u.Size == 0 {
		s.finishUploadWith(w, as, u, root, s.requestHooks(q))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "offset": 0})
}

// requestOpen counts the link's unfinished uploads: all, and from addr.
func (s *Server) requestOpen(ctx context.Context, id int64, addr string) (all, fromAddr int) {
	s.DB.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(ip = ?), 0) FROM uploads WHERE request_id = ? AND touched_at > ?`,
		addr, id, liveSince()).Scan(&all, &fromAddr)
	return all, fromAddr
}

// requestHooks count a finished upload on the request and tell its owner.
func (s *Server) requestHooks(q *uploadRequest) *uploadHooks {
	return &uploadHooks{
		quiet: true,
		// Chunks take the link's room as they arrive (requestRoom).
		room:    func(ctx context.Context, id string) int64 { return s.requestRoom(ctx, q, id) },
		roomKey: "linkroom:" + strconv.FormatInt(q.ID, 10),
		audit:   map[string]any{"uploadRequest": q.ID},
		done: func(rel string, n int64) {
			s.takeLinkFile(context.Background(), q.ID)
			s.DB.Exec(`UPDATE upload_requests SET files = files + 1, bytes = bytes + ?, charged = charged + ?, last_upload_at = ?, unnotified = unnotified + notify WHERE id = ?`,
				n, linkCharge(n), time.Now().Unix(), q.ID)
			if q.Notify {
				s.linkUsed("upload", q.ID)
			}
		},
	}
}

// requestUpload loads an upload made through this request.
func (s *Server) requestUpload(w http.ResponseWriter, r *http.Request, q *uploadRequest) (*upload, bool) {
	u, err := scanUpload(s.DB.QueryRow(`SELECT `+uploadCols+` FROM uploads WHERE id = ? AND request_id = ?`, chi.URLParam(r, "id"), q.ID))
	return s.liveUpload(w, u, err)
}

func (s *Server) requestUploadStatus(w http.ResponseWriter, r *http.Request) {
	q, _, ok := s.openRequest(w, r)
	if !ok {
		return
	}
	if u, ok := s.requestUpload(w, r, q); ok {
		writeJSON(w, http.StatusOK, map[string]any{"id": u.ID, "offset": u.Received})
	}
}

func (s *Server) requestUploadChunk(w http.ResponseWriter, r *http.Request) {
	q, as, ok := s.openRequest(w, r)
	if !ok {
		return
	}
	if _, ok := s.requestUpload(w, r, q); !ok {
		return
	}
	// The owner's upload speed limit applies.
	w, as = s.throttle(w, as, userFrom(as))
	id := chi.URLParam(r, "id")
	s.receiveChunk(w, as, id, func() (*upload, bool) { return s.requestUpload(w, r, q) }, s.requestHooks(q),
		slot{"link:" + strconv.FormatInt(q.ID, 10), maxChunksPerLink}, slot{"addr:" + crowdIP(r), maxChunksPerAddr})
}

func (s *Server) requestUploadCancel(w http.ResponseWriter, r *http.Request) {
	q, as, ok := s.openRequest(w, r)
	if !ok {
		return
	}
	u, ok := s.requestUpload(w, r, q)
	if !ok {
		return
	}
	if _, _, ok := s.resolve(w, as, q.Disk, q.Path, Write); !ok {
		return
	}
	s.dropUpload(u.ID, u.Disk)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- the uploader's folder ----

const maxMadeFolders = 20 // folders one browser's cookie remembers per link

func madeCookie(q *uploadRequest) string { return "browsy_upfolders_" + strconv.FormatInt(q.ID, 10) }

// madeAEAD seals the folders cookie, with a key for this link alone (its
// token included: ids of deleted links are used again). Sealed, not just
// signed: the folder names it holds tell which names are taken.
func (s *Server) madeAEAD(q *uploadRequest) cipher.AEAD {
	m := hmac.New(sha256.New, s.shareSecret())
	m.Write([]byte("upfolders-key|" + strconv.FormatInt(q.ID, 10) + "|" + q.Token))
	block, err := aes.NewCipher(m.Sum(nil))
	if err != nil {
		panic(err)
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return g
}

func madeAD(q *uploadRequest) []byte { return []byte("upfolders|" + strconv.FormatInt(q.ID, 10)) }

// madeFolders are the folders this browser made through the link, from its
// sealed cookie: the uploader's name, the folder's name and its inode
// ("" in cookies from before it was kept).
func (s *Server) madeFolders(r *http.Request, q *uploadRequest) [][3]string {
	c, err := r.Cookie(madeCookie(q))
	if err != nil {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	g := s.madeAEAD(q)
	if err != nil || len(b) < g.NonceSize() {
		return nil
	}
	plain, err := g.Open(nil, b[:g.NonceSize()], b[g.NonceSize():], madeAD(q))
	if err != nil {
		return nil
	}
	var list [][3]string
	if json.Unmarshal(plain, &list) != nil {
		return nil
	}
	return list
}

// madeFolder is the folder in dirAbs this browser made through the link
// for the uploader's name, if it is still that plain folder ("" if none),
// and its inode (0 if the cookie doesn't say). A folder by that name made
// since by someone else is not it.
func (s *Server) madeFolder(r *http.Request, q *uploadRequest, dirAbs, from string) (string, uint64) {
	for _, m := range s.madeFolders(r, q) {
		if m[0] == from && fsx.ValidName(m[1]) == nil {
			fi, err := os.Lstat(filepath.Join(dirAbs, m[1]))
			if err != nil || !fi.IsDir() {
				continue
			}
			ino, _ := strconv.ParseUint(m[2], 10, 64)
			if ino == 0 || ino != folderID(filepath.Join(dirAbs, m[1])) {
				continue
			}
			return m[1], ino
		}
	}
	return "", 0
}

// rememberFolder adds a folder this browser made to its cookie.
func (s *Server) rememberFolder(w http.ResponseWriter, r *http.Request, q *uploadRequest, from, folder string, ino uint64) {
	list := [][3]string{{from, folder, strconv.FormatUint(ino, 10)}}
	for _, m := range s.madeFolders(r, q) {
		if m[0] != from && len(list) < maxMadeFolders {
			list = append(list, m)
		}
	}
	b, _ := json.Marshal(list)
	g := s.madeAEAD(q)
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return
	}
	sealed := g.Seal(nonce, nonce, b, madeAD(q))
	http.SetCookie(w, &http.Cookie{
		Name: madeCookie(q), Value: base64.RawURLEncoding.EncodeToString(sealed), Path: "/api/u/" + q.Token, MaxAge: 30 * 24 * 3600,
		HttpOnly: true, Secure: s.secureCookie(r), SameSite: http.SameSiteLaxMode,
	})
}

// newUploaderFolder makes a new folder for an uploader in dirAbs: their
// name, or "name (1)" and so on when taken or closed to the link's owner.
// It returns the folder's name and inode.
func (s *Server) newUploaderFolder(as *http.Request, q *uploadRequest, dirAbs, dirRel, name string) (string, uint64, error) {
	owner := userFrom(as)
	for i := range 1000 {
		cand := numberedName(name, i)
		if !s.nameOpen(owner, q.Disk, path.Join(dirRel, cand)) {
			continue
		}
		err := os.Mkdir(filepath.Join(dirAbs, cand), 0o755)
		if err == nil {
			return cand, folderID(filepath.Join(dirAbs, cand)), nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", 0, err
		}
	}
	return "", 0, errors.New("no free name")
}

// ---- the owner's view of unfinished uploads ----

// openRequestUploads counts the link's unfinished uploads.
func (s *Server) openRequestUploads(ctx context.Context, id int64) int {
	all, _ := s.requestOpen(ctx, id, "")
	return all
}

// uploadRequestUploads lists the link's unfinished uploads, for its owner.
func (s *Server) uploadRequestUploads(w http.ResponseWriter, r *http.Request) {
	q, ok := s.ownRequest(w, r)
	if !ok {
		return
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT id, name, size, received, touched_at FROM uploads WHERE request_id = ? AND touched_at > ? ORDER BY touched_at DESC`,
		q.ID, liveSince())
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	type openUpload struct {
		ID       string    `json:"id"`
		Name     string    `json:"name"`
		Size     int64     `json:"size"`
		Received int64     `json:"received"`
		Active   time.Time `json:"activeAt"`
	}
	out := []openUpload{}
	for rows.Next() {
		var o openUpload
		var t int64
		if rows.Scan(&o.ID, &o.Name, &o.Size, &o.Received, &t) == nil {
			o.Active = time.Unix(t, 0).UTC()
			out = append(out, o)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// uploadRequestUploadCancel ends one of the link's unfinished uploads, or
// all of them (id "all"), for its owner.
func (s *Server) uploadRequestUploadCancel(w http.ResponseWriter, r *http.Request) {
	q, ok := s.ownRequest(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "upload")
	rows, err := s.DB.QueryContext(r.Context(), `SELECT id, disk FROM uploads WHERE request_id = ? AND (id = ? OR ? = 'all')`, q.ID, id, id)
	if err != nil {
		failErr(w, err)
		return
	}
	type one struct{ id, disk string }
	var list []one
	for rows.Next() {
		var o one
		if rows.Scan(&o.id, &o.disk) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	if len(list) == 0 && id != "all" {
		fail(w, http.StatusNotFound, "no such upload")
		return
	}
	for _, o := range list {
		s.dropUpload(o.id, o.disk)
	}
	s.audit(r, "upload_request_uploads_cancelled", q.Disk, q.Path, map[string]any{"count": len(list)})
	writeJSON(w, http.StatusOK, map[string]int{"cancelled": len(list)})
}
