package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Sharing with people: anyone with a home folder can open a file or folder
// inside it to other people or groups, to look at or to change. A share is
// a grant (perms.go) marked with who made it, so it works everywhere grants
// do; the person it is shared with finds it at their top level
// (toplevel.go). The owner can change or end it; an admin can too, and an
// admin who sets the same access in Admin takes it over.

type peopleShare struct {
	ID       int64  `json:"id"`
	Disk     string `json:"disk"`
	Path     string `json:"path"`
	UserID   *int64 `json:"userId,omitempty"`
	Username string `json:"username,omitempty"`
	GroupID  *int64 `json:"groupId,omitempty"`
	Group    string `json:"group,omitempty"`
	Access   string `json:"access"`
	SharedBy string `json:"sharedBy"`
	ByAdmin  bool   `json:"byAdmin,omitempty"` // set by an admin: shown to the home's owner, only an admin changes it
	// Via: set by an admin on this folder above the home (Path is then
	// the home itself), which opens the home along with it.
	Via *string `json:"via,omitempty"`
}

func (s *Server) peopleShares(ctx context.Context, where string, args ...any) ([]peopleShare, error) {
	return s.grantShares(ctx, false, where, args...)
}

// grantShares lists grants as shares: those people made, or (byAdmin)
// those an admin set.
func (s *Server) grantShares(ctx context.Context, byAdmin bool, where string, args ...any) ([]peopleShare, error) {
	join := `JOIN users sb ON sb.id = g.shared_by`
	if byAdmin {
		join = `LEFT JOIN users sb ON 0`
		where = `g.shared_by IS NULL AND (` + where + `)`
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT g.id, g.disk, g.path, g.user_id, COALESCE(u.username, ''), g.group_id, COALESCE(gr.name, ''), g.access, COALESCE(sb.username, '')
		FROM grants g `+join+` LEFT JOIN users u ON u.id = g.user_id LEFT JOIN groups gr ON gr.id = g.group_id
		WHERE `+where+` ORDER BY g.disk, g.path, gr.name, u.username`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []peopleShare{}
	for rows.Next() {
		var p peopleShare
		var uid, gid sql.NullInt64
		if err := rows.Scan(&p.ID, &p.Disk, &p.Path, &uid, &p.Username, &gid, &p.Group, &p.Access, &p.SharedBy); err != nil {
			return nil, err
		}
		if uid.Valid {
			p.UserID = &uid.Int64
		}
		if gid.Valid {
			p.GroupID = &gid.Int64
		}
		p.ByAdmin = byAdmin
		out = append(out, p)
	}
	return out, rows.Err()
}

// homeShares is the person's list of shares with people (the Shares page,
// and the Nextcloud apps' list): theirs, any other in their home folder
// (they can end those too), and what an admin opened to others in it or
// above it, so nothing there is open to someone without them knowing.
// Only an admin changes those. (Their own grants there do nothing: their
// home is always theirs.)
func (s *Server) homeShares(ctx context.Context, u *auth.User) ([]peopleShare, error) {
	home, args := s.homeWhere(u, "g.")
	list, err := s.peopleShares(ctx, `(g.shared_by = ? OR `+home+`)`, append([]any{u.ID}, args...)...)
	if err != nil {
		return nil, err
	}
	admin, err := s.grantShares(ctx, true, home+` AND g.access != 'none' AND (g.user_id IS NULL OR g.user_id != ?)`, append(args, u.ID)...)
	if err != nil {
		return nil, err
	}
	above, err := s.adminGrantsAbove(ctx, u)
	if err != nil {
		return nil, err
	}
	return append(append(list, admin...), above...), nil
}

// adminGrantsAbove lists what an admin opened to others on a folder above
// the person's home (say, the whole homes disk), which opens their home
// too, as shares of the home itself. One the same person or group has a
// closer grant for, on the way down or on the home, does not reach it
// (one on the home that opens it is listed as it is). Only folders above
// their own home are looked at: nothing about other homes.
func (s *Server) adminGrantsAbove(ctx context.Context, u *auth.User) ([]peopleShare, error) {
	hd, hp, ok := s.home(u)
	if !ok {
		return []peopleShare{}, nil
	}
	// The folders above the home, and the home: grants there decide.
	way := []string{""}
	for p := hp; p != ""; p = parentDir(p) {
		way = append(way, p)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(way)), ",")
	args := []any{hd}
	for _, p := range way {
		args = append(args, p)
	}
	all, err := s.grantShares(ctx, true, `g.disk = ? AND g.path IN (`+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	subject := func(p peopleShare) string {
		if p.GroupID != nil {
			return "g" + strconv.FormatInt(*p.GroupID, 10)
		}
		if p.UserID != nil {
			return "u" + strconv.FormatInt(*p.UserID, 10)
		}
		return ""
	}
	closest := map[string]int{} // subject → length of its closest grant's path
	for _, p := range all {
		if l, seen := closest[subject(p)]; !seen || len(p.Path) > l {
			closest[subject(p)] = len(p.Path)
		}
	}
	out := []peopleShare{}
	for _, p := range all {
		if p.Path == hp || !covers(p.Path, hp) || p.Access == NoAccess.String() || closest[subject(p)] != len(p.Path) {
			continue
		}
		if p.UserID != nil && *p.UserID == u.ID {
			continue // their home is theirs whatever is set above it
		}
		via := p.Path
		p.Via, p.Path = &via, hp
		out = append(out, p)
	}
	return out, nil
}

// canShareWithPeople says why the person can't share disk/rel with people
// ("" if they can, at most with the access returned).
func (s *Server) canShareWithPeople(u *auth.User, disk, rel string) (Access, string) {
	rel = cleanRel(rel)
	hd, hp, ok := s.home(u)
	if !ok {
		return NoAccess, "sharing with people needs home folders, which are off"
	}
	if disk != hd || !under(rel, hp) {
		return NoAccess, "you can share what is in My files"
	}
	if !s.limitsFor(context.Background(), u.ID).SharePeople {
		return NoAccess, errPeopleOff.Error()
	}
	if fsx.IsInternal(rel) {
		return NoAccess, "not found"
	}
	if _, ok := s.placeInfo(u, disk, rel); !ok {
		return NoAccess, "not found"
	}
	a := s.treeAccess(u, disk, rel)
	if a < Read {
		return NoAccess, "it holds folders you can't open"
	}
	return a, ""
}

type peopleShareReq struct {
	Disk    string `json:"disk"`
	Path    string `json:"path"`
	UserID  *int64 `json:"userId"`
	GroupID *int64 `json:"groupId"`
	Access  string `json:"access"` // read | write
}

// setPeopleShare shares disk/path with one person or group, or changes the
// access of that share. It returns the grant's ID.
func (s *Server) setPeopleShare(ctx context.Context, u *auth.User, req peopleShareReq) (int64, error) {
	if !s.limitsFor(ctx, u.ID).SharePeople {
		return 0, errPeopleOff
	}
	rel := cleanRel(req.Path)
	if (req.UserID == nil) == (req.GroupID == nil) {
		return 0, errBadRequest("choose one person or one group")
	}
	want := parseAccess(req.Access)
	if want < Read {
		return 0, errBadRequest("access must be read or write")
	}
	max, why := s.canShareWithPeople(u, req.Disk, rel)
	if why != "" {
		return 0, errBadRequest(why)
	}
	if want > max {
		return 0, errBadRequest("you can't change everything in it yourself")
	}
	col, subject := "user_id", req.UserID
	if req.GroupID != nil {
		col, subject = "group_id", req.GroupID
		var n int
		s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM groups WHERE id = ?`, *subject).Scan(&n)
		if n == 0 {
			return 0, errBadRequest("unknown group")
		}
	} else {
		if *subject == u.ID {
			return 0, errBadRequest("it is yours already")
		}
		var n int
		s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = ? AND `+auth.Active("users"), *subject).Scan(&n)
		if n == 0 {
			return 0, errBadRequest("unknown person")
		}
	}
	var id int64
	var by sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT id, shared_by FROM grants WHERE `+col+` = ? AND disk = ? AND path = ?`, *subject, req.Disk, rel).Scan(&id, &by)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		res, err := s.DB.ExecContext(ctx, `INSERT INTO grants(`+col+`, disk, path, access, shared_by) VALUES (?,?,?,?,?)`, *subject, req.Disk, rel, want.String(), u.ID)
		if err != nil {
			return 0, err
		}
		id, _ = res.LastInsertId()
	case err != nil:
		return 0, err
	case !by.Valid:
		return 0, errBadRequest("an admin set their access here; ask an admin to change it")
	default:
		if _, err := s.DB.ExecContext(ctx, `UPDATE grants SET access = ?, shared_by = ? WHERE id = ?`, want.String(), u.ID, id); err != nil {
			return 0, err
		}
	}
	s.permsChanged()
	return id, nil
}

// ownPeopleShare: a share the person may change or end (theirs, any in
// their home folder, or any for an admin).
func (s *Server) ownPeopleShare(ctx context.Context, u *auth.User, id int64) (*peopleShare, bool) {
	list, err := s.peopleShares(ctx, `g.id = ?`, id)
	if err != nil || len(list) == 0 {
		return nil, false
	}
	if !u.IsAdmin() && list[0].SharedBy != u.Username && !s.inHome(u, list[0].Disk, list[0].Path) {
		return nil, false
	}
	return &list[0], true
}

func (s *Server) endPeopleShare(ctx context.Context, id int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM grants WHERE id = ? AND shared_by IS NOT NULL`, id)
	s.permsChanged()
	return err
}

func failShare(w http.ResponseWriter, err error) {
	var bad errBadRequest
	if errors.As(err, &bad) {
		fail(w, http.StatusBadRequest, bad.Error())
		return
	}
	if errors.Is(err, errPeopleOff) {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	failErr(w, err)
}

// GET /api/people-shares?disk=&path= : who an item is shared with, and
// whether the person may share it. Without disk: everything they shared.
func (s *Server) peopleSharesList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	q := r.URL.Query()
	if !q.Has("disk") {
		list, err := s.homeShares(r.Context(), u)
		if err != nil {
			failErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"shares": list})
		return
	}
	disk, rel := q.Get("disk"), cleanRel(q.Get("path"))
	max, why := s.canShareWithPeople(u, disk, rel)
	list, err := s.peopleShares(r.Context(), `g.disk = ? AND g.path = ?`, disk, rel)
	if err != nil {
		failErr(w, err)
		return
	}
	if why != "" && !u.IsAdmin() && why != errPeopleOff.Error() {
		list = []peopleShare{} // with sharing turned off, they still see (and can stop) theirs
	}
	out := map[string]any{"shares": list, "canShare": why == ""}
	if why != "" {
		out["reason"] = why
	} else {
		out["maxAccess"] = max.String()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) peopleShareSet(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req peopleShareReq
	if !readJSON(w, r, &req) {
		return
	}
	id, err := s.setPeopleShare(r.Context(), u, req)
	if err != nil {
		failShare(w, err)
		return
	}
	s.audit(r, "people_share_set", req.Disk, cleanRel(req.Path), map[string]any{"user": req.UserID, "group": req.GroupID, "access": req.Access})
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) peopleShareDelete(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	sh, ok := s.ownPeopleShare(r.Context(), u, id)
	if !ok {
		fail(w, http.StatusNotFound, "no such share")
		return
	}
	if err := s.endPeopleShare(r.Context(), id); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "people_share_deleted", sh.Disk, sh.Path, map[string]any{"user": sh.Username, "group": sh.Group})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type person struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Avatar int64  `json:"avatar,omitempty"` // a person's picture version (avatars.go)
}

// people lists who can be shared with: the other people and the groups.
func (s *Server) people(ctx context.Context, u *auth.User, search string) (users, groups []person) {
	users, groups = []person{}, []person{}
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(search)) + "%"
	if rows, err := s.DB.QueryContext(ctx, `SELECT id, username, avatar FROM users WHERE `+auth.Active("users")+` AND id != ? AND username LIKE ? ESCAPE '\' ORDER BY username COLLATE NOCASE LIMIT 200`, u.ID, like); err == nil {
		for rows.Next() {
			var p person
			if rows.Scan(&p.ID, &p.Name, &p.Avatar) == nil {
				users = append(users, p)
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.QueryContext(ctx, `SELECT id, name FROM groups WHERE name LIKE ? ESCAPE '\' ORDER BY name COLLATE NOCASE LIMIT 200`, like); err == nil {
		for rows.Next() {
			var p person
			if rows.Scan(&p.ID, &p.Name) == nil {
				groups = append(groups, p)
			}
		}
		rows.Close()
	}
	return users, groups
}

func (s *Server) peopleList(w http.ResponseWriter, r *http.Request) {
	users, groups := s.people(r.Context(), userFrom(r), r.URL.Query().Get("q"))
	writeJSON(w, http.StatusOK, map[string]any{"users": users, "groups": groups})
}
