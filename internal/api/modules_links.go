package api

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// Share links to what a module keeps, such as an album. They are share links
// like the others (shares.go), with the same rules, password, end and
// counts; only what they show comes from the module. See module.Running,
// Linked and LinkRoutes.

type linkKey struct{} // a request's *share, for the module

// linkModule is the running module a link belongs to.
func (s *Server) linkModule(id string) (runningModule, bool) {
	for _, m := range s.modules {
		if m.id == id && m.Linked != nil && m.LinkRoutes != nil {
			return m, true
		}
	}
	return runningModule{}, false
}

// asOwner is a stranger's request to a module's link, as its owner's.
func asOwner(r *http.Request, sh *share) *http.Request {
	ctx := context.WithValue(r.Context(), userKey, sh.owner)
	return r.WithContext(context.WithValue(ctx, linkKey{}, sh))
}

// linkedName asks a module what the person can share with a link, by name.
func (s *Server) linkedName(r *http.Request, id, item string) (string, error) {
	m, ok := s.linkModule(id)
	if !ok || item == "" || len(item) > 8000 {
		return "", fs.ErrNotExist
	}
	name, err := m.Linked(r, item)
	return limitLabel(name), err
}

func failLinked(w http.ResponseWriter, err error) {
	if errors.Is(err, module.ErrNoLink) {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	failErr(w, err)
}

// shareModule passes a request for a link on to its module.
func (s *Server) shareModule(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openLink(w, r)
	if !ok {
		return
	}
	m, ok := s.linkModule(sh.Module)
	if !ok || r.Method != http.MethodGet && r.Method != http.MethodHead {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	at := chi.NewRouteContext()
	at.RoutePath = "/" + chi.URLParam(r, "*")
	r = asOwner(r, sh)
	m.links.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, at)))
}

func (h moduleHost) Link(r *http.Request) string {
	if sh, ok := r.Context().Value(linkKey{}).(*share); ok {
		return sh.Path
	}
	return ""
}

func (h moduleHost) LinkDownloaded(r *http.Request) {
	if sh, ok := r.Context().Value(linkKey{}).(*share); ok {
		h.s.countDownload(sh)
	}
}

func (h moduleHost) Linkable(r *http.Request) (func(disk, path string) bool, bool) {
	u := userFrom(r)
	return func(disk, path string) bool {
		return h.s.accessAt(u, disk, path) >= Read && h.s.canMakeLinks(u, disk, path) == ""
	}, h.s.limitsFor(r.Context(), u.ID).ShareLinks
}

func unixOf(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (h moduleHost) MakeLink(r *http.Request, item, label string, ends time.Time) (module.Link, error) {
	name, err := h.s.linkedName(r, h.id, item)
	if err != nil {
		return module.Link{}, err
	}
	u, e := userFrom(r), unixOf(ends)
	if err := h.s.checkLinkRules(r.Context(), u, false, &e); err != nil {
		return module.Link{}, module.Refused(err.Error())
	}
	if label = limitLabel(label); label == "" {
		label = name
	}
	res, err := h.s.DB.ExecContext(r.Context(), `INSERT INTO shares(token, user_id, disk, path, is_dir, expires_at, created_at, label, module) VALUES (?, ?, '', ?, 0, ?, ?, ?, ?)`,
		newToken(18), u.ID, item, storedExpiry(e), time.Now().Unix(), label, h.id)
	if err != nil {
		return module.Link{}, err
	}
	id, _ := res.LastInsertId()
	h.s.audit(r, "share_created", "", label, map[string]any{"module": h.id, "expires": e != 0})
	l, err := h.links(r, `AND s.id = ?`, id)
	if err != nil || len(l) == 0 {
		return module.Link{}, errors.Join(err, fs.ErrNotExist)
	}
	return l[0], nil
}

func (h moduleHost) Links(r *http.Request) ([]module.Link, error) { return h.links(r, ``) }

func (h moduleHost) links(r *http.Request, more string, args ...any) ([]module.Link, error) {
	rows, err := h.s.DB.QueryContext(r.Context(), `SELECT `+shareCols+` FROM shares s JOIN users u ON u.id = s.user_id
		WHERE s.module = ? AND s.user_id = ? AND s.revoked = 0 `+more+` ORDER BY s.id DESC`, append([]any{h.id, userFrom(r).ID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []module.Link
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		if sh.Expired {
			continue
		}
		l := module.Link{ID: sh.ID, Item: sh.Path, Label: sh.Label, URL: h.s.shareLink(sh.Token), Made: sh.CreatedAt, Views: sh.Views}
		if l.URL == "" {
			l.URL = h.s.ncOrigin(r) + "/s/" + sh.Token
		}
		if sh.ExpiresAt != nil {
			l.Ends = *sh.ExpiresAt
		}
		if sh.LastViewAt != nil {
			l.Viewed = *sh.LastViewAt
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (h moduleHost) ChangeLink(r *http.Request, id int64, label *string, ends *time.Time) error {
	l, err := h.links(r, `AND s.id = ?`, id)
	if err != nil {
		return err
	}
	if len(l) == 0 {
		return fs.ErrNotExist
	}
	if ends != nil {
		e := unixOf(*ends)
		if err := h.s.checkLinkRules(r.Context(), userFrom(r), true, &e); err != nil {
			return module.Refused(err.Error())
		}
		if _, err := h.s.DB.ExecContext(r.Context(), `UPDATE shares SET expires_at = ? WHERE id = ?`, storedExpiry(e), id); err != nil {
			return err
		}
	}
	if label != nil && limitLabel(*label) != "" {
		if _, err := h.s.DB.ExecContext(r.Context(), `UPDATE shares SET label = ? WHERE id = ?`, limitLabel(*label), id); err != nil {
			return err
		}
	}
	h.s.audit(r, "share_updated", "", l[0].Label, map[string]any{"module": h.id})
	return nil
}

func (h moduleHost) DropLink(r *http.Request, id int64) error {
	var label string
	err := h.s.DB.QueryRowContext(r.Context(), `DELETE FROM shares WHERE id = ? AND module = ? AND user_id = ? RETURNING label`, id, h.id, userFrom(r).ID).Scan(&label)
	if errors.Is(err, sql.ErrNoRows) {
		return fs.ErrNotExist
	}
	if err == nil {
		h.s.audit(r, "share_deleted", "", label, map[string]any{"module": h.id})
	}
	return err
}

func (h moduleHost) LinksFollow(ctx context.Context, from, to string) error {
	_, err := h.s.DB.ExecContext(ctx, `UPDATE shares SET path = ? WHERE module = ? AND path = ?`, to, h.id, from)
	return err
}

// linkOwner is the person who made a link, if they may still make links.
func (s *Server) linkOwner(ctx context.Context, sh *share) (*auth.User, bool) {
	owner := &auth.User{ID: sh.ownerID}
	s.DB.QueryRowContext(ctx, `SELECT role, username FROM users WHERE id = ?`, sh.ownerID).Scan(&owner.Role, &owner.Username)
	return owner, s.limitsFor(ctx, owner.ID).ShareLinks
}
