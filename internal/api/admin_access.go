package api

import (
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Admin endpoints for groups and folder grants.

type grantView struct {
	ID       int64  `json:"id"`
	UserID   *int64 `json:"userId,omitempty"`
	Username string `json:"username,omitempty"`
	GroupID  *int64 `json:"groupId,omitempty"`
	Group    string `json:"group,omitempty"`
	Disk     string `json:"disk"`
	Path     string `json:"path"`
	Access   string `json:"access"`
	SharedBy string `json:"sharedBy,omitempty"` // the person who shared it from their home folder
}

// listGrants returns grants matching where (an SQL condition over g, args after).
func (s *Server) listGrants(where string, args ...any) ([]grantView, error) {
	rows, err := s.DB.Query(`SELECT g.id, g.user_id, COALESCE(u.username, ''), g.group_id, COALESCE(gr.name, ''), g.disk, g.path, g.access, COALESCE(sb.username, '')
		FROM grants g LEFT JOIN users u ON u.id = g.user_id LEFT JOIN groups gr ON gr.id = g.group_id LEFT JOIN users sb ON sb.id = g.shared_by
		WHERE `+where+` ORDER BY g.disk, g.path, gr.name, u.username`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []grantView{}
	for rows.Next() {
		var g grantView
		var uid, gid sql.NullInt64
		if err := rows.Scan(&g.ID, &uid, &g.Username, &gid, &g.Group, &g.Disk, &g.Path, &g.Access, &g.SharedBy); err != nil {
			return nil, err
		}
		if uid.Valid {
			g.UserID = &uid.Int64
		}
		if gid.Valid {
			g.GroupID = &gid.Int64
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

type groupView struct {
	ID      int64       `json:"id"`
	Name    string      `json:"name"`
	Members []int64     `json:"members"`
	Grants  []grantView `json:"grants"`
	Limits  Limits      `json:"limits"` // defaults for members
}

func validGroupName(n string) error {
	if n == "" || utf8.RuneCountInString(n) > 64 || strings.ContainsAny(n, "/\\\x00") || strings.TrimSpace(n) != n {
		return errors.New("group name must be 1-64 characters, without slashes or surrounding spaces")
	}
	return nil
}

func (s *Server) adminGroups(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.Query(`SELECT id, name, limits FROM groups ORDER BY name`)
	if err != nil {
		failErr(w, err)
		return
	}
	groups := []*groupView{}
	byID := map[int64]*groupView{}
	for rows.Next() {
		g := &groupView{Members: []int64{}, Grants: []grantView{}}
		var lim string
		if err := rows.Scan(&g.ID, &g.Name, &lim); err != nil {
			rows.Close()
			failErr(w, err)
			return
		}
		g.Limits = parseLimits(lim)
		groups = append(groups, g)
		byID[g.ID] = g
	}
	rows.Close()
	mrows, err := s.DB.Query(`SELECT group_id, user_id FROM group_members ORDER BY user_id`)
	if err != nil {
		failErr(w, err)
		return
	}
	for mrows.Next() {
		var gid, uid int64
		if mrows.Scan(&gid, &uid) == nil && byID[gid] != nil {
			byID[gid].Members = append(byID[gid].Members, uid)
		}
	}
	mrows.Close()
	grants, err := s.listGrants(`g.group_id IS NOT NULL`)
	if err != nil {
		failErr(w, err)
		return
	}
	for _, g := range grants {
		if gv := byID[*g.GroupID]; gv != nil {
			gv.Grants = append(gv.Grants, g)
		}
	}
	writeJSON(w, http.StatusOK, groups)
}

type groupReq struct {
	Name    *string       `json:"name"`
	Members *[]int64      `json:"members"`
	Limits  *limitsUpdate `json:"limits"` // defaults for members (limits.go)
}

// setGroupLimits applies a limits update to a group.
func setGroupLimits(tx *sql.Tx, gid int64, up *limitsUpdate) error {
	var cur string
	tx.QueryRow(`SELECT limits FROM groups WHERE id = ?`, gid).Scan(&cur)
	l := parseLimits(cur).merge(up.Set, up.Clear)
	if err := l.validate(); err != nil {
		return errBadRequest(err.Error())
	}
	_, err := tx.Exec(`UPDATE groups SET limits = ? WHERE id = ?`, l.json(), gid)
	return err
}

// setMembers replaces a group's members.
func setMembers(tx *sql.Tx, gid int64, members []int64) error {
	if _, err := tx.Exec(`DELETE FROM group_members WHERE group_id = ?`, gid); err != nil {
		return err
	}
	for _, uid := range members {
		res, err := tx.Exec(`INSERT OR IGNORE INTO group_members(group_id, user_id) SELECT ?, id FROM users WHERE id = ?`, gid, uid)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var dup int
			tx.QueryRow(`SELECT COUNT(*) FROM users WHERE id = ?`, uid).Scan(&dup)
			if dup == 0 {
				return errBadRequest("unknown user")
			}
		}
	}
	return nil
}

type errBadRequest string

func (e errBadRequest) Error() string { return string(e) }

func failTx(w http.ResponseWriter, err error) {
	var bad errBadRequest
	switch {
	case errors.As(err, &bad):
		fail(w, http.StatusBadRequest, bad.Error())
	case err != nil && strings.Contains(err.Error(), "UNIQUE"):
		fail(w, http.StatusConflict, "a group with that name already exists")
	default:
		failErr(w, err)
	}
}

func (s *Server) adminCreateGroup(w http.ResponseWriter, r *http.Request) {
	var req groupReq
	if !readJSON(w, r, &req) {
		return
	}
	if req.Name == nil || validGroupName(*req.Name) != nil {
		fail(w, http.StatusBadRequest, validGroupName("").Error())
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		failErr(w, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO groups(name) VALUES (?)`, *req.Name)
	if err != nil {
		failTx(w, err)
		return
	}
	id, _ := res.LastInsertId()
	if req.Members != nil {
		if err := setMembers(tx, id, *req.Members); err != nil {
			failTx(w, err)
			return
		}
	}
	if req.Limits != nil {
		if err := setGroupLimits(tx, id, req.Limits); err != nil {
			failTx(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	s.permsChanged()
	s.audit(r, "group_created", "", "", map[string]any{"id": id, "name": *req.Name, "members": req.Members, "limits": req.Limits})
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) adminUpdateGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req groupReq
	if !readJSON(w, r, &req) {
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		failErr(w, err)
		return
	}
	defer tx.Rollback()
	var n int
	tx.QueryRow(`SELECT COUNT(*) FROM groups WHERE id = ?`, id).Scan(&n)
	if n == 0 {
		fail(w, http.StatusNotFound, "no such group")
		return
	}
	if req.Name != nil {
		if err := validGroupName(*req.Name); err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, err := tx.Exec(`UPDATE groups SET name = ? WHERE id = ?`, *req.Name, id); err != nil {
			failTx(w, err)
			return
		}
	}
	if req.Members != nil {
		if err := setMembers(tx, id, *req.Members); err != nil {
			failTx(w, err)
			return
		}
	}
	if req.Limits != nil {
		if err := setGroupLimits(tx, id, req.Limits); err != nil {
			failTx(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		failErr(w, err)
		return
	}
	s.permsChanged()
	s.audit(r, "group_updated", "", "", map[string]any{"id": id, "name": req.Name, "members": req.Members, "limits": req.Limits})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminDeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "invalid id")
		return
	}
	res, err := s.DB.Exec(`DELETE FROM groups WHERE id = ?`, id)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusNotFound, "no such group")
		return
	}
	// Grants cascade only with foreign keys on; remove them explicitly too.
	s.DB.Exec(`DELETE FROM grants WHERE group_id = ?`, id)
	s.DB.Exec(`DELETE FROM group_members WHERE group_id = ?`, id)
	s.permsChanged()
	s.audit(r, "group_deleted", "", "", map[string]int64{"id": id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// adminGrants lists grants on a disk (and, with path, on that folder and the
// folders above and below it).
func (s *Server) adminGrants(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk := q.Get("disk")
	if disk == "" {
		grants, err := s.listGrants(`1`)
		if err != nil {
			failErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, grants)
		return
	}
	grants, err := s.listGrants(`g.disk = ?`, disk)
	if err != nil {
		failErr(w, err)
		return
	}
	if q.Has("path") {
		rel := cleanRel(q.Get("path"))
		out := []grantView{}
		for _, g := range grants {
			if covers(g.Path, rel) || under(g.Path, rel) {
				out = append(out, g)
			}
		}
		grants = out
	}
	writeJSON(w, http.StatusOK, grants)
}

type grantReq struct {
	UserID  *int64 `json:"userId"`
	GroupID *int64 `json:"groupId"`
	Disk    string `json:"disk"`
	Path    string `json:"path"`
	Access  string `json:"access"` // none | read | write | inherit (removes the grant)
}

// adminSetGrant sets one user's or group's access to a folder.
func (s *Server) adminSetGrant(w http.ResponseWriter, r *http.Request) {
	var req grantReq
	if !readJSON(w, r, &req) {
		return
	}
	if (req.UserID == nil) == (req.GroupID == nil) {
		fail(w, http.StatusBadRequest, "give either userId or groupId")
		return
	}
	switch req.Access {
	case "none", "read", "write", "inherit":
	default:
		fail(w, http.StatusBadRequest, "access must be none, read, write or inherit")
		return
	}
	if err := s.syncDisks(); err != nil {
		failErr(w, err)
		return
	}
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM disks WHERE name = ?`, req.Disk).Scan(&n)
	if n == 0 {
		fail(w, http.StatusBadRequest, "unknown disk")
		return
	}
	rel := cleanRel(req.Path)
	col, subject := "user_id", req.UserID
	table := "users"
	if req.GroupID != nil {
		col, subject, table = "group_id", req.GroupID, "groups"
	}
	s.DB.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE id = ?`, *subject).Scan(&n)
	if n == 0 {
		fail(w, http.StatusBadRequest, "unknown "+strings.TrimSuffix(table, "s"))
		return
	}
	// A person's home folder is always theirs (perms.go): a grant for them
	// inside it would be shown but do nothing.
	if req.UserID != nil && req.Access != "inherit" {
		var name string
		s.DB.QueryRow(`SELECT username FROM users WHERE id = ?`, *req.UserID).Scan(&name)
		if s.inHome(&auth.User{Username: name}, req.Disk, rel) {
			fail(w, http.StatusBadRequest, "this is in their own home folder, where they can always do everything: a setting here would have no effect")
			return
		}
	}
	var err error
	if req.Access == "inherit" {
		_, err = s.DB.Exec(`DELETE FROM grants WHERE `+col+` = ? AND disk = ? AND path = ?`, *subject, req.Disk, rel)
	} else {
		_, err = s.DB.Exec(`INSERT INTO grants(`+col+`, disk, path, access) VALUES (?, ?, ?, ?)
			ON CONFLICT(`+col+`, disk, path) WHERE `+col+` IS NOT NULL DO UPDATE SET access = excluded.access, shared_by = NULL`,
			*subject, req.Disk, rel, req.Access)
	}
	if err != nil {
		failErr(w, err)
		return
	}
	s.permsChanged()
	s.audit(r, "grant_set", req.Disk, rel, map[string]any{"user": req.UserID, "group": req.GroupID, "access": req.Access})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) adminDeleteGrant(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "invalid id")
		return
	}
	var disk, p string
	if err := s.DB.QueryRow(`SELECT disk, path FROM grants WHERE id = ?`, id).Scan(&disk, &p); err != nil {
		fail(w, http.StatusNotFound, "no such grant")
		return
	}
	if _, err := s.DB.Exec(`DELETE FROM grants WHERE id = ?`, id); err != nil {
		failErr(w, err)
		return
	}
	s.permsChanged()
	s.audit(r, "grant_deleted", disk, p, map[string]int64{"id": id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type accessView struct {
	UserID   int64  `json:"userId"`
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
	Access   string `json:"access"`          // at the folder itself
	Tree     string `json:"tree"`            // for the folder and all inside it
	Through  bool   `json:"through"`         // can pass through it to a folder inside
	Source   string `json:"source"`          // "admin", "home", "user", "group", or "" (no grant)
	Group    string `json:"group,omitempty"` // the deciding group
	From     string `json:"from"`            // the folder of the deciding grant
}

// adminAccess shows what every user can do in one folder, and why.
func (s *Server) adminAccess(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk, rel := q.Get("disk"), cleanRel(q.Get("path"))
	rows, err := s.DB.Query(`SELECT id, username, role, disabled FROM users ORDER BY username COLLATE NOCASE`)
	if err != nil {
		failErr(w, err)
		return
	}
	var users []auth.User
	for rows.Next() {
		var u auth.User
		var disabled bool
		if rows.Scan(&u.ID, &u.Username, &u.Role, &disabled) == nil && !disabled {
			users = append(users, u)
		}
	}
	rows.Close()
	out := []accessView{}
	for i := range users {
		u := &users[i]
		p := s.permsFor(u)
		a, by := p.decide(disk, rel)
		v := accessView{UserID: u.ID, Username: u.Username, Admin: p.admin,
			Tree: s.treeAccess(u, disk, rel).String(), Through: p.Traversable(disk, rel)}
		a = s.capRO(disk, a)
		v.Access = a.String()
		switch {
		case p.admin:
			v.Source = "admin"
		case by == nil:
		case by.from == "home":
			v.Source, v.From = "home", by.path
		case by.group:
			v.Source, v.Group, v.From = "group", by.from, by.path
		default:
			v.Source, v.From = "user", by.path
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Admin && !out[j].Admin })
	writeJSON(w, http.StatusOK, out)
}
