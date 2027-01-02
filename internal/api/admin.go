package api

import (
	"database/sql"
	"encoding/csv"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

type adminUser struct {
	ID          int64             `json:"id"`
	Username    string            `json:"username"`
	Role        string            `json:"role"`
	Disabled    bool              `json:"disabled"`
	TOTPEnabled bool              `json:"totpEnabled"`
	CreatedAt   time.Time         `json:"createdAt"`
	Permissions map[string]string `json:"permissions"` // disk name → read|write (whole-disk grants)
	Groups      []string          `json:"groups"`
	Folders     []grantView       `json:"folders"`        // grants on folders inside disks
	Home        string            `json:"home,omitempty"` // disk/path of their home folder
	Clients     string            `json:"clients"`        // all | web | apps
	Only        string            `json:"only"`           // the one module they may use; "" = all of Browsy
	Email       string            `json:"email"`
	Limits      Limits            `json:"limits"`         // set on them
	Effective   Effective         `json:"effective"`      // what applies, with their groups'
	ExpiresAt   int64             `json:"expiresAt"`      // unix seconds the account stops; 0 = never
	Used        *int64            `json:"used,omitempty"` // what counts toward the space limit (with home folders)
	Avatar      int64             `json:"avatar,omitempty"`
	Pending     bool              `json:"pending"`        // invited, no password chosen yet
	Link        *accountLink      `json:"link,omitempty"` // a live invite, reset or enroll link
	ActivatedAt int64             `json:"activatedAt"`    // unix seconds it was last made ready with a link; 0 = never
	ActivatedIP string            `json:"activatedIp,omitempty"`
}

func (s *Server) adminUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.Query(`SELECT id, username, role, disabled, totp_secret IS NOT NULL AND totp_secret != '', created_at, clients, only_module,
		email, limits, expires_at, avatar, pw_hash = '', activated_at, activated_ip FROM users ORDER BY username`)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	users := []*adminUser{}
	byID := map[int64]*adminUser{}
	for rows.Next() {
		u := &adminUser{Permissions: map[string]string{}, Groups: []string{}, Folders: []grantView{}}
		var lim string
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.Disabled, &u.TOTPEnabled, &u.CreatedAt, &u.Clients, &u.Only,
			&u.Email, &lim, &u.ExpiresAt, &u.Avatar, &u.Pending, &u.ActivatedAt, &u.ActivatedIP); err != nil {
			failErr(w, err)
			return
		}
		u.Limits = parseLimits(lim)
		users = append(users, u)
		byID[u.ID] = u
	}
	grants, err := s.listGrants(`g.user_id IS NOT NULL`)
	if err != nil {
		failErr(w, err)
		return
	}
	for _, g := range grants {
		u := byID[*g.UserID]
		switch {
		case u == nil:
		case g.Path == "" && g.Access != "none":
			u.Permissions[g.Disk] = g.Access
		case g.Path != "":
			u.Folders = append(u.Folders, g)
		}
	}
	grows, err := s.DB.Query(`SELECT m.user_id, g.name FROM group_members m JOIN groups g ON g.id = m.group_id ORDER BY g.name`)
	if err != nil {
		failErr(w, err)
		return
	}
	defer grows.Close()
	for grows.Next() {
		var uid int64
		var name string
		if grows.Scan(&uid, &name) == nil && byID[uid] != nil {
			byID[uid].Groups = append(byID[uid].Groups, name)
		}
	}
	links := s.userLinks(r.Context())
	for _, u := range users {
		if d, p, ok := s.home(&auth.User{Username: u.Username}); ok {
			u.Home = d + "/" + p
			if s.homeReady(&auth.User{ID: u.ID, Username: u.Username}) {
				if used, ok := s.homeShown(r.Context(), u.Username); ok {
					u.Used = &used
				}
			}
		}
		u.Link = links[u.ID]
		u.Effective = s.limitsFor(r.Context(), u.ID)
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username  string `json:"username"`
		Password  string `json:"password"` // empty: invite them (they choose it with a link)
		Role      string `json:"role"`
		Email     string `json:"email"`
		Limits    Limits `json:"limits"`
		ExpiresAt int64  `json:"expiresAt"` // unix seconds; 0 = never
		Clients   string `json:"clients"`
		Only      string `json:"only"`
		Invite    bool   `json:"invite"`    // make an invite link instead of setting a password
		SendMail  bool   `json:"sendEmail"` // and email it
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if msg := validUsername(req.Username); msg != "" {
		fail(w, http.StatusBadRequest, msg)
		return
	}
	if req.Role != "admin" && req.Role != "user" {
		req.Role = "user"
	}
	switch req.Clients {
	case "":
		req.Clients = "all"
	case "all", "web", "apps":
	default:
		fail(w, http.StatusBadRequest, "clients must be all, web or apps")
		return
	}
	if req.Only != "" && !s.standsAlone(req.Only) {
		fail(w, http.StatusBadRequest, "no such part of Browsy")
		return
	}
	if !validEmail(req.Email) {
		fail(w, http.StatusBadRequest, "that email address doesn't look right")
		return
	}
	if err := req.Limits.validate(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ExpiresAt < 0 {
		req.ExpiresAt = 0
	}
	if req.SendMail && !req.Invite {
		fail(w, http.StatusBadRequest, "only invites are emailed")
		return
	}
	if req.SendMail && req.Email == "" {
		fail(w, http.StatusBadRequest, "add their email address to email the invite")
		return
	}
	if req.SendMail && !s.Notify.Load(r.Context()).CanMail() {
		fail(w, http.StatusBadRequest, "email is not set up (Admin → Alerts)")
		return
	}
	hash := ""
	if !req.Invite {
		var err error
		if hash, err = auth.HashPassword(req.Password); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	res, err := s.DB.Exec(`INSERT INTO users(username, pw_hash, role, email, limits, expires_at, clients, only_module) VALUES (?,?,?,?,?,?,?,?)`,
		req.Username, hash, req.Role, req.Email, req.Limits.json(), req.ExpiresAt, req.Clients, req.Only)
	if err != nil {
		fail(w, http.StatusConflict, "username already taken")
		return
	}
	id, _ := res.LastInsertId()
	s.audit(r, "user_created", "", "", map[string]any{"id": id, "username": req.Username, "role": req.Role, "invite": req.Invite, "only": req.Only, "limits": req.Limits, "expiresAt": req.ExpiresAt})
	out := map[string]any{"id": id}
	if req.Invite {
		link, err := s.makeLink(r, id, req.Username, req.Email, "invite", req.SendMail)
		if link != nil {
			out["link"] = link
		}
		if err != nil {
			out["warning"] = err.Error() // the account and link exist; only the email failed
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// otherActiveAdmins counts enabled admins other than id.
func (s *Server) otherActiveAdmins(id int64) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0 AND id != ?`, id).Scan(&n)
	return n, err
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	return id, err == nil
}

func (s *Server) adminUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	var req struct {
		Role      *string       `json:"role"`
		Disabled  *bool         `json:"disabled"`
		Password  *string       `json:"password"`
		ResetTOTP bool          `json:"resetTotp"`
		Clients   *string       `json:"clients"` // all | web | apps
		Only      *string       `json:"only"`    // the one module they may use; "" = all of Browsy
		Email     *string       `json:"email"`
		Limits    *limitsUpdate `json:"limits"`
		ExpiresAt *int64        `json:"expiresAt"` // unix seconds; 0 = never
	}
	if !readJSON(w, r, &req) {
		return
	}
	var curRole string
	if err := s.DB.QueryRow(`SELECT role FROM users WHERE id = ?`, id).Scan(&curRole); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, http.StatusNotFound, "no such user")
			return
		}
		failErr(w, err)
		return
	}
	losingAdmin := curRole == "admin" && ((req.Role != nil && *req.Role != "admin") || (req.Disabled != nil && *req.Disabled))
	if losingAdmin {
		if n, err := s.otherActiveAdmins(id); err != nil || n == 0 {
			fail(w, http.StatusBadRequest, "there must be at least one active admin")
			return
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		failErr(w, err)
		return
	}
	defer tx.Rollback()
	if req.Role != nil {
		if *req.Role != "admin" && *req.Role != "user" {
			fail(w, http.StatusBadRequest, "role must be admin or user")
			return
		}
		if _, err := tx.Exec(`UPDATE users SET role = ? WHERE id = ?`, *req.Role, id); err != nil {
			failErr(w, err)
			return
		}
	}
	if req.Clients != nil {
		switch *req.Clients {
		case "all", "web", "apps":
		default:
			fail(w, http.StatusBadRequest, "clients must be all, web or apps")
			return
		}
		if _, err := tx.Exec(`UPDATE users SET clients = ? WHERE id = ?`, *req.Clients, id); err != nil {
			failErr(w, err)
			return
		}
	}
	if req.Only != nil {
		if *req.Only != "" && !s.standsAlone(*req.Only) {
			fail(w, http.StatusBadRequest, "no such part of Browsy")
			return
		}
		if _, err := tx.Exec(`UPDATE users SET only_module = ? WHERE id = ?`, *req.Only, id); err != nil {
			failErr(w, err)
			return
		}
	}
	if req.Email != nil {
		e := strings.TrimSpace(*req.Email)
		if !validEmail(e) {
			fail(w, http.StatusBadRequest, "that email address doesn't look right")
			return
		}
		if _, err := tx.Exec(`UPDATE users SET email = ? WHERE id = ?`, e, id); err != nil {
			failErr(w, err)
			return
		}
	}
	if req.Limits != nil {
		var cur string
		tx.QueryRow(`SELECT limits FROM users WHERE id = ?`, id).Scan(&cur)
		l := parseLimits(cur).merge(req.Limits.Set, req.Limits.Clear)
		if err := l.validate(); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := tx.Exec(`UPDATE users SET limits = ? WHERE id = ?`, l.json(), id); err != nil {
			failErr(w, err)
			return
		}
	}
	if req.ExpiresAt != nil {
		if _, err := tx.Exec(`UPDATE users SET expires_at = ? WHERE id = ?`, max(*req.ExpiresAt, 0), id); err != nil {
			failErr(w, err)
			return
		}
	}
	if req.Disabled != nil {
		if _, err := tx.Exec(`UPDATE users SET disabled = ? WHERE id = ?`, *req.Disabled, id); err != nil {
			failErr(w, err)
			return
		}
		if *req.Disabled {
			if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
				failErr(w, err)
				return
			}
		}
	}
	if req.Password != nil {
		hash, err := auth.HashPassword(*req.Password)
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := tx.Exec(`UPDATE users SET pw_hash = ? WHERE id = ?`, hash, id); err != nil {
			failErr(w, err)
			return
		}
		// A reset is for a lost or stolen account: every way in that the
		// old owner (or a thief) set up ends, not only the sessions.
		for _, q := range []string{`DELETE FROM sessions WHERE user_id = ?`, `DELETE FROM app_passwords WHERE user_id = ?`, `DELETE FROM agents WHERE user_id = ?`,
			`DELETE FROM account_links WHERE user_id = ?`, `DELETE FROM passkeys WHERE user_id = ?`, `DELETE FROM recovery_codes WHERE user_id = ?`} {
			if _, err := tx.Exec(q, id); err != nil {
				failErr(w, err)
				return
			}
		}
	}
	if req.ResetTOTP {
		for _, q := range []string{`UPDATE users SET totp_secret = NULL WHERE id = ?`, `DELETE FROM recovery_codes WHERE user_id = ?`} {
			if _, err := tx.Exec(q, id); err != nil {
				failErr(w, err)
				return
			}
		}
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	s.permsChanged()
	s.audit(r, "user_updated", "", "", map[string]any{"id": id, "role": req.Role, "disabled": req.Disabled,
		"passwordReset": req.Password != nil, "totpReset": req.ResetTOTP, "clients": req.Clients, "only": req.Only, "email": req.Email != nil, "limits": req.Limits, "expiresAt": req.ExpiresAt})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	if id == userFrom(r).ID {
		fail(w, http.StatusBadRequest, "you cannot delete your own account")
		return
	}
	var role, name string
	if err := s.DB.QueryRow(`SELECT role, username FROM users WHERE id = ?`, id).Scan(&role, &name); err != nil {
		fail(w, http.StatusNotFound, "no such user")
		return
	}
	if role == "admin" {
		if n, err := s.otherActiveAdmins(id); err != nil || n == 0 {
			fail(w, http.StatusBadRequest, "there must be at least one active admin")
			return
		}
	}
	if err := s.setAsideHome(r, name); errors.Is(err, errHomesOffline) {
		fail(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "could not set their home folder aside: "+err.Error())
		return
	}
	// Their unfinished uploads, and those through their upload links, with
	// their files: the database would remove only the rows.
	s.dropUserUploads(id)
	if _, err := s.DB.Exec(`DELETE FROM users WHERE id = ?`, id); err != nil {
		failErr(w, err)
		return
	}
	s.permsChanged()
	s.audit(r, "user_deleted", "", "", map[string]int64{"id": id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var errHomesOffline = errors.New("the disk with the home folders is not connected: connect it first, so their home folder can be set aside (otherwise a new account with the same name would get it)")

// setAsideHome renames a deleted account's home folder to a name no
// account can have ("ana (deleted 2026-12-12)"), with what points into it
// (grants, links, trash, versions). Otherwise a new account with the same
// name would get the old one's files. Admins can still open, move or
// delete it. (The other way, refusing to make an account whose home folder
// is already there, would also refuse the usual case of an admin making
// the folder first.) With the homes disk not there, the account is not
// deleted (errHomesOffline): its folder could not be set aside, and would
// go to the next account with the name.
func (s *Server) setAsideHome(r *http.Request, name string) error {
	disk := s.Cfg.HomesDisk
	if disk == "" || fsx.ValidName(name) != nil {
		return nil
	}
	if !s.diskOnline(disk) {
		return errHomesOffline
	}
	root := disks.Dir(s.Cfg.DisksRoot, disk)
	if _, err := os.Lstat(filepath.Join(root, name)); err != nil {
		return nil // never made
	}
	aside := fsx.UniqueName(root, name+" (deleted "+time.Now().Format("2006-01-02")+")")
	if err := os.Rename(filepath.Join(root, name), filepath.Join(root, aside)); err != nil {
		return err
	}
	s.moveGrants(disk, name, disk, aside, true) // shares with people end: it is no one's home now
	under, args := db.Under("original_path", name)
	s.DB.Exec(`UPDATE trash SET original_path = ? || substr(original_path, ?) WHERE disk = ? AND `+under,
		append([]any{aside, utf8.RuneCountInString(name) + 1, disk}, args...)...)
	s.Index.Moved(r.Context(), disk, name, disk, aside)
	s.audit(r, "home_set_aside", disk, aside, map[string]string{"from": name})
	s.changed(disk, "")
	return nil
}

func (s *Server) adminSetPermissions(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	var req map[string]string // disk name → none|read|write
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.syncDisks(); err != nil {
		failErr(w, err)
		return
	}
	// Whole-disk grants for the user; "none" removes theirs (group access
	// may still apply). Folder grants are set with PUT /api/admin/grants.
	tx, err := s.DB.Begin()
	if err != nil {
		failErr(w, err)
		return
	}
	defer tx.Rollback()
	for disk, access := range req {
		if access != "none" && access != "read" && access != "write" {
			fail(w, http.StatusBadRequest, "access must be none, read or write")
			return
		}
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM disks WHERE name = ?`, disk).Scan(&n)
		if n == 0 {
			fail(w, http.StatusBadRequest, "unknown disk "+disk)
			return
		}
		if access == "none" {
			_, err = tx.Exec(`DELETE FROM grants WHERE user_id = ? AND disk = ? AND path = ''`, id, disk)
		} else {
			_, err = tx.Exec(`INSERT INTO grants(user_id, disk, path, access) VALUES (?, ?, '', ?)
				ON CONFLICT(user_id, disk, path) WHERE user_id IS NOT NULL DO UPDATE SET access = excluded.access`, id, disk, access)
		}
		if err != nil {
			failErr(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	s.permsChanged()
	s.audit(r, "permissions_set", "", "", map[string]any{"user": id, "permissions": req})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type auditEntry struct {
	ID     int64     `json:"id"`
	TS     time.Time `json:"ts"`
	User   string    `json:"user"`
	Action string    `json:"action"`
	Disk   string    `json:"disk"`
	Path   string    `json:"path"`
	Detail string    `json:"detail"`
}

// auditQuery reads the activity log with optional filters: user, action
// (exact, or a prefix ending in "*"), disk, q (text in path or detail),
// from/to (unix seconds) and before (an entry id, for paging back).
func (s *Server) auditQuery(r *http.Request, limit int) ([]auditEntry, error) {
	qv := r.URL.Query()
	where := []string{"1=1"}
	var args []any
	if v := qv.Get("user"); v != "" {
		where = append(where, "u.username = ?")
		args = append(args, v)
	}
	if v := qv.Get("action"); v != "" {
		if strings.HasSuffix(v, "*") {
			where = append(where, "a.action LIKE ? ESCAPE '\\'")
			args = append(args, likeEscape(strings.TrimSuffix(v, "*"))+"%")
		} else {
			where = append(where, "a.action = ?")
			args = append(args, v)
		}
	}
	if v := qv.Get("disk"); v != "" {
		where = append(where, "d.name = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(qv.Get("q")); v != "" {
		where = append(where, "(a.path LIKE ? ESCAPE '\\' OR a.detail_json LIKE ? ESCAPE '\\')")
		like := "%" + likeEscape(v) + "%"
		args = append(args, like, like)
	}
	if v, _ := strconv.ParseInt(qv.Get("from"), 10, 64); v > 0 {
		where = append(where, "a.ts >= ?")
		args = append(args, time.Unix(v, 0).UTC())
	}
	if v, _ := strconv.ParseInt(qv.Get("to"), 10, 64); v > 0 {
		where = append(where, "a.ts < ?")
		args = append(args, time.Unix(v, 0).UTC())
	}
	if v, _ := strconv.ParseInt(qv.Get("before"), 10, 64); v > 0 {
		where = append(where, "a.id < ?")
		args = append(args, v)
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT a.id, a.ts, COALESCE(u.username, ''), a.action, COALESCE(d.name, ''), COALESCE(a.path, ''), COALESCE(a.detail_json, '')
		FROM audit_log a LEFT JOIN users u ON u.id = a.user_id LEFT JOIN disks d ON d.id = a.disk_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY a.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []auditEntry{}
	for rows.Next() {
		var e auditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.User, &e.Action, &e.Disk, &e.Path, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (s *Server) adminAudit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	entries, err := s.auditQuery(r, limit+1)
	if err != nil {
		failErr(w, err)
		return
	}
	more := len(entries) > limit
	if more {
		entries = entries[:limit]
	}
	var actions []string
	rows, err := s.DB.QueryContext(r.Context(), `SELECT DISTINCT action FROM audit_log ORDER BY action`)
	if err == nil {
		for rows.Next() {
			var a string
			if rows.Scan(&a) == nil {
				actions = append(actions, a)
			}
		}
		rows.Close()
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "more": more, "actions": actions})
}

func (s *Server) adminAuditCSV(w http.ResponseWriter, r *http.Request) {
	entries, err := s.auditQuery(r, 100000)
	if err != nil {
		failErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", "browsy-activity-"+time.Now().Format("2006-01-02")+".csv"))
	cw := csv.NewWriter(w)
	cw.Write([]string{"time", "user", "action", "disk", "path", "detail"})
	for _, e := range entries {
		cw.Write([]string{e.TS.UTC().Format(time.RFC3339), e.User, e.Action, e.Disk, csvSafe(e.Path), csvSafe(e.Detail)})
	}
	cw.Flush()
}

// csvSafe stops spreadsheet apps from running a cell as a formula.
func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
