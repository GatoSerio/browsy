package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Share links from the Nextcloud apps: their "Share → link" dialog uses the
// files_sharing OCS API. Public links (share type 3) are Browsy share links,
// with the same checks and the same list under Share links in the web app.
// Sharing with users, groups or by e-mail is not offered: in Browsy, who can
// use a folder is set by an admin.

const ncShareLink = 3

func (s *Server) ncShareRoutes(r chi.Router, base string) {
	p := base + "/apps/files_sharing/api/v1"
	r.Get(p+"/shares", s.ncShares)
	r.Post(p+"/shares", s.ncShareCreate)
	r.Get(p+"/shares/{id}", s.ncShareGet)
	r.Put(p+"/shares/{id}", s.ncShareUpdate)
	r.Delete(p+"/shares/{id}", s.ncShareDelete)
	r.Get(p+"/sharees", s.ncSharees)
	r.Get(p+"/sharees_recommended", s.ncSharees)
}

func ocsFail(w http.ResponseWriter, r *http.Request, status int, msg string) {
	code := 997
	switch status {
	case http.StatusNotFound:
		code = 998
	case http.StatusBadRequest:
		code = 400
	case http.StatusForbidden:
		code = 403
	}
	writeJSON(w, status, map[string]any{"ocs": map[string]any{
		"meta": map[string]any{"status": "failure", "statuscode": code, "message": msg, "totalitems": "", "itemsperpage": ""},
		"data": []any{},
	}})
}

// ncShareUser authenticates the app and puts the user in the request, so the
// usual helpers (audit, access checks) work.
func (s *Server) ncShareUser(w http.ResponseWriter, r *http.Request) (*auth.User, *http.Request, bool) {
	u, ok := s.ncAuth(w, r)
	if !ok {
		return nil, nil, false
	}
	return u, r.WithContext(context.WithValue(r.Context(), userKey, u)), true
}

// ncForm reads the share fields, sent as a form by the desktop app and as
// JSON by some phone apps.
func ncForm(r *http.Request) map[string]string {
	out := map[string]string{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var m map[string]any
		if json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&m) == nil {
			for k, v := range m {
				switch x := v.(type) {
				case string:
					out[k] = x
				case float64:
					out[k] = strconv.FormatFloat(x, 'f', -1, 64)
				case bool:
					out[k] = strconv.FormatBool(x)
				}
			}
		}
	} else {
		r.Body = http.MaxBytesReader(nil, r.Body, 1<<16)
		r.ParseForm()
		for k, v := range r.Form {
			if len(v) > 0 {
				out[k] = v[0]
			}
		}
	}
	return out
}

// ncSharePath maps the app's path ("/media/Trip/a.jpg") to a disk and path
// the user may share: they must be able to read all of it.
func (s *Server) ncSharePath(u *auth.User, p string) (disk, rel string, isDir bool, status int, msg string) {
	f := &davFS{s: s, u: u, nc: true}
	disk, rel = s.ncSplit(u, "/"+strings.Trim(p, "/"))
	if disk == "" {
		return "", "", false, http.StatusNotFound, "wrong path, file/folder doesn't exist"
	}
	_, root, abs, err := f.resolve("/"+disk+"/"+rel, Read, false)
	if err != nil {
		return "", "", false, http.StatusNotFound, "wrong path, file/folder doesn't exist"
	}
	rel = relTo(root, abs)
	if s.treeAccess(u, disk, rel) < Read {
		return "", "", false, http.StatusForbidden, "it holds folders you can't open"
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", "", false, http.StatusNotFound, "wrong path, file/folder doesn't exist"
	}
	return disk, rel, fi.IsDir(), 0, ""
}

type ncShareRow = *share

func (s *Server) ncShareRows(ctx context.Context, where string, args ...any) ([]ncShareRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+shareCols+` FROM shares s JOIN users u ON u.id = s.user_id
		WHERE s.revoked = 0 AND s.module = '' AND `+where+` ORDER BY s.created_at DESC, s.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ncShareRow
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// ncShareJSON is a share as the Nextcloud apps expect it.
func (s *Server) ncShareJSON(r *http.Request, f *davFS, sh ncShareRow) map[string]any {
	itemType, mime := "file", contentType(sh.Name, false)
	if sh.IsDir {
		itemType, mime = "folder", "httpd/unix-directory"
	}
	id := f.ncFileID(r.Context(), sh.Disk, sh.Path)
	parent := f.ncFileID(r.Context(), sh.Disk, parentDir(sh.Path))
	link := s.shareLink(sh.Token)
	if link == "" {
		link = s.ncOrigin(r) + "/s/" + sh.Token
	}
	var exp, pw any
	if sh.ExpiresAt != nil {
		exp = sh.ExpiresAt.In(time.Local).Format("2006-01-02 15:04:05")
	}
	if sh.Password {
		pw = "***redacted***"
	}
	p := "/" + s.appPath(f.u, sh.Disk, sh.Path)
	return map[string]any{
		"id": strconv.FormatInt(sh.ID, 10), "share_type": ncShareLink, "permissions": 1,
		"uid_owner": sh.Owner, "displayname_owner": sh.Owner, "uid_file_owner": sh.Owner, "displayname_file_owner": sh.Owner,
		"stime": sh.CreatedAt.Unix(), "parent": nil, "expiration": exp, "token": sh.Token,
		"path": p, "item_type": itemType, "mimetype": mime, "has_preview": false,
		"storage_id": "home::" + sh.Owner, "storage": 1, "item_source": id, "file_source": id, "file_parent": parent,
		"file_target": "/" + path.Base(p), "share_with": pw, "share_with_displayname": pw, "password": nil,
		"send_password_by_talk": false, "url": link, "mail_send": 0, "hide_download": 0,
		"label": sh.Label, "note": "", "can_edit": true, "can_delete": true, "attributes": nil,
	}
}

func (s *Server) ncShares(w http.ResponseWriter, r *http.Request) {
	u, r, ok := s.ncShareUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	if q.Get("shared_with_me") == "true" {
		f := &davFS{s: s, u: u, nc: true}
		out := []any{}
		for _, m := range s.mounts(u) {
			if !m.Hidden {
				out = append(out, s.ncReceivedJSON(r, f, m))
			}
		}
		ocs(w, r, http.StatusOK, out)
		return
	}
	// As on the Shares page: theirs, and any link to what is in their
	// home folder (they can change and end those too).
	home, hargs := s.homeWhere(u, "s.")
	where, args := `(s.user_id = ? OR `+home+`)`, append([]any{u.ID}, hargs...)
	subfiles, dir, dirDisk := false, "", ""
	if p := q.Get("path"); p != "" {
		disk, rel, _, status, msg := s.ncSharePath(u, p)
		if status != 0 {
			ocsFail(w, r, status, msg)
			return
		}
		where += ` AND s.disk = ?`
		args = append(args, disk)
		subfiles = q.Get("subfiles") == "true"
		dir, dirDisk = rel, disk
	}
	all, err := s.ncShareRows(r.Context(), where, args...)
	if err != nil {
		ocsFail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	var list []ncShareRow
	for _, sh := range all {
		// subfiles: the shares of the items in a folder; else of the item itself.
		if q.Get("path") == "" || (subfiles && sh.Path != "" && parentDir(sh.Path) == dir) || (!subfiles && sh.Path == dir) {
			list = append(list, sh)
		}
	}
	f := &davFS{s: s, u: u, nc: true}
	out := []any{}
	for _, sh := range list {
		out = append(out, s.ncShareJSON(r, f, sh))
	}
	// Shares with people, filtered the same way: the same list as on the
	// Shares page (what an admin set there is shown, not changed).
	people, err := s.homeShares(r.Context(), u)
	if err != nil {
		ocsFail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	for _, p := range people {
		if q.Get("path") != "" {
			if p.Disk != dirDisk || !((subfiles && p.Path != "" && parentDir(p.Path) == dir) || (!subfiles && p.Path == dir)) {
				continue
			}
		}
		out = append(out, s.ncPeopleJSON(r, f, p))
	}
	ocs(w, r, http.StatusOK, out)
}

// Shares with people get IDs of their own, apart from share links'.
const ncPeopleBase = int64(1) << 40

func ncPeoplePerms(a string, isDir bool) int {
	switch {
	case a != "write":
		return 1
	case isDir:
		return 15 // read, change, create, delete
	default:
		return 3
	}
}

// ncPeopleJSON is a share with a person or group, as its owner sees it.
func (s *Server) ncPeopleJSON(r *http.Request, f *davFS, p peopleShare) map[string]any {
	fi, _ := s.placeInfo(f.u, p.Disk, p.Path)
	isDir := fi != nil && fi.IsDir()
	typ, with := 0, p.Username
	if p.GroupID != nil {
		typ, with = 1, p.Group
	}
	owner := p.SharedBy
	if p.ByAdmin {
		owner = f.u.Username // in their home; an admin set it
	}
	out := s.ncItemJSON(r, f, ncPeopleBase+p.ID, typ, p.Disk, p.Path, "/"+s.appPath(f.u, p.Disk, p.Path), "/"+path.Base("/"+p.Path),
		owner, with, ncPeoplePerms(p.Access, isDir), isDir)
	if p.ByAdmin {
		out["can_edit"], out["can_delete"] = false, false // only an admin changes it
		note := "set by an admin"
		if p.Via != nil {
			note += " on " + path.Join(p.Disk, *p.Via)
		}
		out["note"] = note
	}
	return out
}

// ncReceivedJSON is one of the person's shared folders, as a share with them.
func (s *Server) ncReceivedJSON(r *http.Request, f *davFS, m mount) map[string]any {
	owner := m.SharedBy
	if owner == "" {
		owner = m.Owner
	}
	if owner == "" {
		owner = "admin"
	}
	typ, with := 0, f.u.Username
	if m.Group != "" {
		typ, with = 1, m.Group
	}
	out := s.ncItemJSON(r, f, ncPeopleBase+m.GrantID, typ, m.Disk, m.Path, "/"+m.Name, "/"+m.Name, owner, with, ncPeoplePerms(m.Access.String(), m.IsDir), m.IsDir)
	out["can_edit"], out["can_delete"] = false, true // leaving is deleting
	return out
}

func (s *Server) ncItemJSON(r *http.Request, f *davFS, id int64, typ int, disk, rel, appPath, target, owner, with string, perms int, isDir bool) map[string]any {
	itemType, mime := "file", contentType(path.Base("/"+rel), false)
	if isDir {
		itemType, mime = "folder", "httpd/unix-directory"
	}
	fid := f.ncFileID(r.Context(), disk, rel)
	return map[string]any{
		"id": strconv.FormatInt(id, 10), "share_type": typ, "permissions": perms,
		"uid_owner": owner, "displayname_owner": owner, "uid_file_owner": owner, "displayname_file_owner": owner,
		"stime": 0, "parent": nil, "expiration": nil, "token": nil,
		"path": appPath, "item_type": itemType, "mimetype": mime, "has_preview": false,
		"storage_id": "home::" + owner, "storage": 1, "item_source": fid, "file_source": fid,
		"file_parent": f.ncFileID(r.Context(), disk, parentDir(rel)), "file_target": target,
		"share_with": with, "share_with_displayname": with, "mail_send": 0, "hide_download": 0,
		"label": "", "note": "", "can_edit": true, "can_delete": true, "attributes": nil,
	}
}

// ncExpiry parses the app's expiry date ("2026-12-31", or with a time): the
// link stops working when that day begins.
func ncExpiry(v string) (any, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, true
	}
	if len(v) >= 10 {
		v = v[:10]
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil || t.Before(time.Now()) || t.After(time.Now().AddDate(10, 0, 0)) {
		return nil, false
	}
	return t.Unix(), true
}

func ncSharePassword(pw string) (any, string) {
	if pw == "" {
		return nil, ""
	}
	if len(pw) < 8 {
		return nil, "use a password of at least 8 characters"
	}
	h, err := auth.HashPassword(pw)
	if err != nil {
		return nil, err.Error()
	}
	return h, ""
}

func (s *Server) ncShareCreate(w http.ResponseWriter, r *http.Request) {
	u, r, ok := s.ncShareUser(w, r)
	if !ok {
		return
	}
	form := ncForm(r)
	if t := form["shareType"]; t == "0" || t == "1" {
		s.ncPeopleCreate(w, r, u, form)
		return
	} else if t != strconv.Itoa(ncShareLink) {
		ocsFail(w, r, http.StatusForbidden, "Browsy shares with people, groups and by link")
		return
	}
	if form["publicUpload"] == "true" || (form["permissions"] != "" && form["permissions"] != "1" && form["permissions"] != "17") {
		ocsFail(w, r, http.StatusForbidden, "share links are read-only")
		return
	}
	disk, rel, isDir, status, msg := s.ncSharePath(u, form["path"])
	if status != 0 {
		ocsFail(w, r, status, msg)
		return
	}
	if why := s.canMakeLinks(u, disk, rel); why != "" {
		ocsFail(w, r, http.StatusForbidden, why)
		return
	}
	pw, perr := ncSharePassword(form["password"])
	if perr != "" {
		ocsFail(w, r, http.StatusBadRequest, perr)
		return
	}
	exp, ok := ncExpiry(form["expireDate"])
	if !ok {
		ocsFail(w, r, http.StatusBadRequest, "invalid expiry date")
		return
	}
	e := linkExpiry(exp)
	if err := s.checkLinkRules(r.Context(), u, pw != nil, &e); err != nil {
		ocsFail(w, r, http.StatusForbidden, err.Error())
		return
	}
	exp = storedExpiry(e)
	res, err := s.DB.ExecContext(r.Context(), `INSERT INTO shares(token, user_id, disk, path, is_dir, pw_hash, expires_at, created_at, label) VALUES (?,?,?,?,?,?,?,?,?)`,
		newToken(18), u.ID, disk, rel, isDir, pw, exp, time.Now().Unix(), limitLabel(form["label"]))
	if err != nil {
		ocsFail(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	id, _ := res.LastInsertId()
	s.audit(r, "share_created", disk, rel, map[string]any{"password": pw != nil, "expires": exp != nil, "by": "nextcloud app"})
	s.ncShareReply(w, r, u, id)
}

// ncPeopleCreate shares an item of the person's home folder with a person
// (shareType 0) or a group (1).
func (s *Server) ncPeopleCreate(w http.ResponseWriter, r *http.Request, u *auth.User, form map[string]string) {
	disk, rel, _, status, msg := s.ncSharePath(u, form["path"])
	if status != 0 {
		ocsFail(w, r, status, msg)
		return
	}
	if _, why := s.canShareWithPeople(u, disk, rel); why != "" {
		ocsFail(w, r, http.StatusForbidden, why)
		return
	}
	req := peopleShareReq{Disk: disk, Path: rel, Access: ncAccessOf(form["permissions"])}
	users, groups := s.people(r.Context(), u, form["shareWith"])
	list := users
	if form["shareType"] == "1" {
		list = groups
	}
	for _, p := range list {
		if strings.EqualFold(p.Name, form["shareWith"]) {
			id := p.ID
			if form["shareType"] == "1" {
				req.GroupID = &id
			} else {
				req.UserID = &id
			}
		}
	}
	if req.UserID == nil && req.GroupID == nil {
		ocsFail(w, r, http.StatusNotFound, "no person or group with that name")
		return
	}
	id, err := s.setPeopleShare(r.Context(), u, req)
	if err != nil {
		var bad errBadRequest
		if errors.As(err, &bad) || errors.Is(err, errPeopleOff) {
			ocsFail(w, r, http.StatusForbidden, err.Error())
		} else {
			ocsFail(w, r, http.StatusInternalServerError, err.Error())
		}
		return
	}
	s.audit(r, "people_share_set", disk, rel, map[string]any{"user": req.UserID, "group": req.GroupID, "access": req.Access, "by": "nextcloud app"})
	list2, _ := s.peopleShares(r.Context(), `g.id = ?`, id)
	if len(list2) == 0 {
		ocsFail(w, r, http.StatusInternalServerError, "share not saved")
		return
	}
	ocs(w, r, http.StatusOK, s.ncPeopleJSON(r, &davFS{s: s, u: u, nc: true}, list2[0]))
}

// ncAccessOf turns the apps' permission bits into read or write: any of
// change (2), create (4) or delete (8) means write. Default read.
func ncAccessOf(v string) string {
	n, err := strconv.Atoi(v)
	if err == nil && n&(2|4|8) != 0 {
		return "write"
	}
	return "read"
}

// ncPeopleShare handles a share ID of a share with people: true if it was one.
func (s *Server) ncPeopleShare(w http.ResponseWriter, r *http.Request, u *auth.User) bool {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if id <= ncPeopleBase {
		return false
	}
	id -= ncPeopleBase
	f := &davFS{s: s, u: u, nc: true}
	sh, own := s.ownPeopleShare(r.Context(), u, id)
	if !own {
		// One shared with this person: they may see it, and leave it.
		for _, m := range s.mounts(u) {
			if m.GrantID != id {
				continue
			}
			switch r.Method {
			case http.MethodGet:
				ocs(w, r, http.StatusOK, []any{s.ncReceivedJSON(r, f, m)})
			case http.MethodDelete:
				hide := true
				s.renameMount(r.Context(), u, m.Disk, m.Path, nil, &hide)
				s.audit(r, "shared_folder_hidden", m.Disk, m.Path, map[string]string{"by": "nextcloud app"})
				ocs(w, r, http.StatusOK, []any{})
			default:
				ocsFail(w, r, http.StatusForbidden, "only who shared it can change it")
			}
			return true
		}
		// One an admin set in (or above) their home: they see it, as listed.
		if list, err := s.homeShares(r.Context(), u); err == nil {
			for _, p := range list {
				if p.ByAdmin && p.ID == id {
					if r.Method == http.MethodGet {
						ocs(w, r, http.StatusOK, []any{s.ncPeopleJSON(r, f, p)})
					} else {
						ocsFail(w, r, http.StatusForbidden, "an admin set this; ask an admin to change it")
					}
					return true
				}
			}
		}
		ocsFail(w, r, http.StatusNotFound, "wrong share ID, share doesn't exist")
		return true
	}
	switch r.Method {
	case http.MethodGet:
		ocs(w, r, http.StatusOK, []any{s.ncPeopleJSON(r, f, *sh)})
	case http.MethodDelete:
		if err := s.endPeopleShare(r.Context(), id); err != nil {
			ocsFail(w, r, http.StatusInternalServerError, err.Error())
			return true
		}
		s.audit(r, "people_share_deleted", sh.Disk, sh.Path, map[string]any{"user": sh.Username, "group": sh.Group, "by": "nextcloud app"})
		ocs(w, r, http.StatusOK, []any{})
	case http.MethodPut:
		form := ncForm(r)
		if v, ok := form["permissions"]; ok {
			_, err := s.setPeopleShare(r.Context(), u, peopleShareReq{Disk: sh.Disk, Path: sh.Path, UserID: sh.UserID, GroupID: sh.GroupID, Access: ncAccessOf(v)})
			if err != nil {
				ocsFail(w, r, http.StatusForbidden, err.Error())
				return true
			}
			s.audit(r, "people_share_set", sh.Disk, sh.Path, map[string]any{"user": sh.UserID, "group": sh.GroupID, "access": ncAccessOf(v), "by": "nextcloud app"})
		}
		list, _ := s.peopleShares(r.Context(), `g.id = ?`, id)
		if len(list) == 0 {
			ocsFail(w, r, http.StatusNotFound, "wrong share ID, share doesn't exist")
			return true
		}
		ocs(w, r, http.StatusOK, s.ncPeopleJSON(r, f, list[0]))
	}
	return true
}

func limitLabel(l string) string {
	l = strings.TrimSpace(l)
	if len([]rune(l)) > 200 {
		l = string([]rune(l)[:200])
	}
	return l
}

func (s *Server) ncShareReply(w http.ResponseWriter, r *http.Request, u *auth.User, id int64) {
	list, err := s.ncShareRows(r.Context(), `s.id = ?`, id)
	if err != nil || len(list) == 0 {
		ocsFail(w, r, http.StatusNotFound, "wrong share ID, share doesn't exist")
		return
	}
	ocs(w, r, http.StatusOK, s.ncShareJSON(r, &davFS{s: s, u: u, nc: true}, list[0]))
}

// ncOwnShare: a live share the user may manage: theirs, or any to what is
// in their home folder (as on the Shares page, ownShare).
func (s *Server) ncOwnShare(w http.ResponseWriter, r *http.Request, u *auth.User) (ncShareRow, bool) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	home, hargs := s.homeWhere(u, "s.")
	list, err := s.ncShareRows(r.Context(), `s.id = ? AND (s.user_id = ? OR `+home+`)`, append([]any{id, u.ID}, hargs...)...)
	if err != nil || len(list) == 0 {
		ocsFail(w, r, http.StatusNotFound, "wrong share ID, share doesn't exist")
		return nil, false
	}
	return list[0], true
}

func (s *Server) ncShareGet(w http.ResponseWriter, r *http.Request) {
	u, r, ok := s.ncShareUser(w, r)
	if !ok {
		return
	}
	if s.ncPeopleShare(w, r, u) {
		return
	}
	sh, ok := s.ncOwnShare(w, r, u)
	if !ok {
		return
	}
	ocs(w, r, http.StatusOK, []any{s.ncShareJSON(r, &davFS{s: s, u: u, nc: true}, sh)})
}

func (s *Server) ncShareUpdate(w http.ResponseWriter, r *http.Request) {
	u, r, ok := s.ncShareUser(w, r)
	if !ok {
		return
	}
	if s.ncPeopleShare(w, r, u) {
		return
	}
	sh, ok := s.ncOwnShare(w, r, u)
	if !ok {
		return
	}
	form := ncForm(r)
	changed := map[string]any{}
	if v, set := form["password"]; set {
		pw, perr := ncSharePassword(v)
		if perr != "" {
			ocsFail(w, r, http.StatusBadRequest, perr)
			return
		}
		if pw == nil && s.limitsFor(r.Context(), u.ID).LinkPassword {
			ocsFail(w, r, http.StatusForbidden, "your share links need a password")
			return
		}
		s.DB.Exec(`UPDATE shares SET pw_hash = ? WHERE id = ?`, pw, sh.ID)
		changed["password"] = pw != nil
	}
	if v, set := form["expireDate"]; set {
		exp, ok := ncExpiry(v)
		if !ok {
			ocsFail(w, r, http.StatusBadRequest, "invalid expiry date")
			return
		}
		e := linkExpiry(exp)
		if err := s.checkLinkRules(r.Context(), u, true, &e); err != nil {
			ocsFail(w, r, http.StatusForbidden, err.Error())
			return
		}
		exp = storedExpiry(e)
		s.DB.Exec(`UPDATE shares SET expires_at = ? WHERE id = ?`, exp, sh.ID)
		changed["expires"] = exp != nil
	}
	if v, set := form["label"]; set {
		s.DB.Exec(`UPDATE shares SET label = ? WHERE id = ?`, limitLabel(v), sh.ID)
		changed["label"] = true
	}
	if form["publicUpload"] == "true" || (form["permissions"] != "" && form["permissions"] != "1" && form["permissions"] != "17") {
		ocsFail(w, r, http.StatusForbidden, "share links are read-only")
		return
	}
	s.audit(r, "share_updated", sh.Disk, sh.Path, changed)
	s.ncShareReply(w, r, u, sh.ID)
}

func (s *Server) ncShareDelete(w http.ResponseWriter, r *http.Request) {
	u, r, ok := s.ncShareUser(w, r)
	if !ok {
		return
	}
	if s.ncPeopleShare(w, r, u) {
		return
	}
	sh, ok := s.ncOwnShare(w, r, u)
	if !ok {
		return
	}
	s.DB.Exec(`DELETE FROM shares WHERE id = ?`, sh.ID)
	s.audit(r, "share_deleted", sh.Disk, sh.Path, map[string]string{"by": "nextcloud app"})
	ocs(w, r, http.StatusOK, []any{})
}

// ncSharees: the people search in the apps' share dialog finds the other
// people and the groups.
func (s *Server) ncSharees(w http.ResponseWriter, r *http.Request) {
	u, r, ok := s.ncShareUser(w, r)
	if !ok {
		return
	}
	search := strings.TrimSpace(r.URL.Query().Get("search"))
	var users, groups []person
	if s.limitsFor(r.Context(), u.ID).SharePeople {
		users, groups = s.people(r.Context(), u, search)
	}
	entry := func(name string, typ int) map[string]any {
		return map[string]any{"label": name, "shareWithDisplayNameUnique": name,
			"value": map[string]any{"shareType": typ, "shareWith": name}}
	}
	var us, gs, exu, exg []any
	for _, p := range users {
		if strings.EqualFold(p.Name, search) {
			exu = append(exu, entry(p.Name, 0))
		} else {
			us = append(us, entry(p.Name, 0))
		}
	}
	for _, p := range groups {
		if strings.EqualFold(p.Name, search) {
			exg = append(exg, entry(p.Name, 1))
		} else {
			gs = append(gs, entry(p.Name, 1))
		}
	}
	none := func(l []any) []any {
		if l == nil {
			return []any{}
		}
		return l
	}
	empty := []any{}
	exact := map[string]any{"users": none(exu), "groups": none(exg), "remotes": empty, "remote_groups": empty, "emails": empty, "circles": empty, "rooms": empty, "lookup": empty}
	ocs(w, r, http.StatusOK, map[string]any{"exact": exact, "users": none(us), "groups": none(gs), "remotes": empty, "remote_groups": empty,
		"emails": empty, "circles": empty, "rooms": empty, "lookup": empty, "lookupEnabled": false})
}
