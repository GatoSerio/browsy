package api

import (
	"context"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// The top level, as each person sees it in the web app and the Nextcloud
// apps, as in Nextcloud:
//
//   - their own files: the contents of their home folder (with home folders on);
//   - the disks and spaces they can open whole;
//   - each folder opened to them anywhere else, under its own name: a folder
//     someone shared from their home folder, or a folder of a disk they can't
//     open whole. These are "shared folders" (mounts here).
//
// The folder that holds everyone's home folders is never shown to people
// who aren't admins, and to admins only when they ask for it (Account).
// Paths through it, and through disks only partly open, keep working.
//
// A shared folder's name is chosen once per person and kept (shared_names):
// renaming the original doesn't rename it for them, so their sync apps don't
// fetch it again. A name taken by a disk, by one of their own files at the
// top or by another shared folder gets the owner's name added: "Photos (ana)".
// They can rename it, or take it off their top level, without touching it.

type mount struct {
	Name     string
	Disk     string
	Path     string
	Access   Access // what they may do there (read-only disks capped)
	IsDir    bool
	Owner    string // the home folder's owner, for a folder shared from one
	Group    string // the group it was given through, if any
	SharedBy string // the person who shared it, if a person (not an admin) did
	GrantID  int64  // the grant that opens it
	Hidden   bool   // taken off their top level
}

type topEntry struct {
	gen, sgen int64
	at        time.Time
	mounts    []mount
}

// topDisk: the disk is listed at the person's top level.
func (s *Server) topDisk(u *auth.User, p *perms, disk string) bool {
	if !p.Visible(disk) {
		return false
	}
	if hd, _, ok := s.home(u); ok && disk == hd {
		return p.admin && u.ShowHomes
	}
	return p.admin || p.At(disk, "") >= Read
}

// topChanged drops every cached top level (a shared folder renamed or hidden).
func (s *Server) topChanged() { atomic.AddInt64(&s.topGen, 1) }

// mounts lists the shared folders at the person's top level, hidden ones
// included (Hidden set). Kept for a few seconds, like grants.
func (s *Server) mounts(u *auth.User) []mount {
	gen, sgen := atomic.LoadInt64(&s.permsGen), atomic.LoadInt64(&s.topGen)
	if v, ok := s.topCache.Load(u.ID); ok {
		e := v.(*topEntry)
		if e.gen == gen && e.sgen == sgen && time.Since(e.at) < 5*time.Second {
			return e.mounts
		}
	}
	list := s.findMounts(u)
	s.topCache.Store(u.ID, &topEntry{gen: gen, sgen: sgen, at: time.Now(), mounts: list})
	return list
}

func (s *Server) findMounts(u *auth.User) []mount {
	p := s.permsFor(u)
	if p.admin {
		return nil
	}
	hd, hp, hasHome := s.home(u)
	seen := map[string]bool{}
	var cands []grant
	for _, g := range p.grants {
		k := g.disk + "/" + g.path
		if g.from == "home" || g.access < Read || g.path == "" || seen[k] {
			continue
		}
		if hasHome && g.disk == hd && covers(hp, g.path) {
			continue // inside their own home folder
		}
		if g.disk != hd && p.At(g.disk, "") >= Read {
			continue // the whole disk is at the top already
		}
		seen[k] = true
		cands = append(cands, g)
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].disk != cands[j].disk {
			return cands[i].disk < cands[j].disk
		}
		return cands[i].path < cands[j].path
	})
	var out []mount
	for _, g := range cands {
		a, by := p.decide(g.disk, g.path)
		if a < Read || by == nil {
			continue // closed by a closer grant
		}
		inside := false
		for _, m := range out {
			if m.Disk == g.disk && covers(m.Path, g.path) {
				inside = true
				break
			}
		}
		if inside {
			continue
		}
		fi, ok := s.placeInfo(u, g.disk, g.path)
		if !ok {
			continue
		}
		m := mount{Disk: g.disk, Path: g.path, Access: s.capRO(g.disk, a), IsDir: fi.IsDir(), SharedBy: by.sharedBy, GrantID: by.id}
		if g.disk == hd {
			m.Owner, _, _ = strings.Cut(g.path, "/")
		}
		if by.group {
			m.Group = by.from
		}
		out = append(out, m)
	}
	s.nameMounts(u, out)
	return out
}

// nameMounts gives each shared folder its saved name, or picks and saves one.
func (s *Server) nameMounts(u *auth.User, list []mount) {
	type saved struct {
		name   string
		hidden bool
	}
	rows := map[string]saved{}
	if q, err := s.DB.Query(`SELECT disk, path, name, hidden FROM shared_names WHERE user_id = ?`, u.ID); err == nil {
		for q.Next() {
			var d, p string
			var sv saved
			if q.Scan(&d, &p, &sv.name, &sv.hidden) == nil {
				rows[d+"/"+p] = sv
			}
		}
		q.Close()
	}
	used := map[string]bool{}
	for _, n := range s.homeNames(u) {
		used[strings.ToLower(n)] = true
	}
	free := func(n string) bool { return !used[strings.ToLower(n)] && !s.isDiskName(n) }
	// Saved names first, so a new folder never takes the name of one already there.
	order := make([]int, 0, len(list))
	for i := range list {
		if _, ok := rows[list[i].Disk+"/"+list[i].Path]; ok {
			order = append(order, i)
		}
	}
	for i := range list {
		if _, ok := rows[list[i].Disk+"/"+list[i].Path]; !ok {
			order = append(order, i)
		}
	}
	for _, i := range order {
		m := &list[i]
		sv, ok := rows[m.Disk+"/"+m.Path]
		m.Hidden = sv.hidden
		if ok && free(sv.name) {
			m.Name = sv.name
		} else {
			who := m.Owner
			if who == "" {
				who = m.Disk
			}
			m.Name = pickName(path.Base(m.Path), who, free)
			s.DB.Exec(`INSERT INTO shared_names(user_id, disk, path, name) VALUES (?,?,?,?)
				ON CONFLICT(user_id, disk, path) DO UPDATE SET name = excluded.name`, u.ID, m.Disk, m.Path, m.Name)
		}
		used[strings.ToLower(m.Name)] = true
	}
}

// pickName is base, or base with who added when that is taken.
func pickName(base, who string, free func(string) bool) string {
	if free(base) {
		return base
	}
	n := fmt.Sprintf("%s (%s)", base, who)
	for i := 2; !free(n); i++ {
		n = fmt.Sprintf("%s (%s %d)", base, who, i)
	}
	return n
}

// mountNamed is the shown shared folder with this top-level name, or nil.
func (s *Server) mountNamed(u *auth.User, name string) *mount {
	list := s.mounts(u)
	for i := range list {
		if !list[i].Hidden && list[i].Name == name {
			return &list[i]
		}
	}
	for i := range list {
		if !list[i].Hidden && strings.EqualFold(list[i].Name, name) {
			return &list[i]
		}
	}
	return nil
}

// mountAt is the person's shared folder at exactly disk/rel, or nil.
func (s *Server) mountAt(u *auth.User, disk, rel string) *mount {
	list := s.mounts(u)
	for i := range list {
		if list[i].Disk == disk && list[i].Path == cleanRel(rel) {
			return &list[i]
		}
	}
	return nil
}

// appPath is where disk/rel is seen from the person's top level ("" for
// the top itself): in their own files, in a shared folder, or else on its disk.
func (s *Server) appPath(u *auth.User, disk, rel string) string {
	rel = cleanRel(rel)
	if hd, hp, ok := s.home(u); ok && disk == hd && covers(hp, rel) && s.homeReady(u) {
		inner := strings.TrimPrefix(strings.TrimPrefix(rel, hp), "/")
		if first, _, _ := strings.Cut(inner, "/"); inner == "" || (!s.isDiskName(first) && s.mountNamed(u, first) == nil) {
			return inner
		}
	}
	for _, m := range s.mounts(u) {
		if !m.Hidden && m.Disk == disk && covers(m.Path, rel) {
			return path.Join(m.Name, strings.TrimPrefix(strings.TrimPrefix(rel, m.Path), "/"))
		}
	}
	return path.Join(disk, rel)
}

// homeNames lists the names at the top of the person's home folder, without
// Browsy's own folders and hidden files.
func (s *Server) homeNames(u *auth.User) []string {
	hd, hp, ok := s.home(u)
	if !ok || !s.homeReady(u) {
		return nil
	}
	_, _, abs, err := (&davFS{s: s, u: u}).resolve("/"+path.Join(hd, hp), Read, false)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if n := e.Name(); !strings.HasPrefix(n, fsx.InternalPrefix) && !strings.HasPrefix(n, ".") {
			out = append(out, n)
		}
	}
	return out
}

// renameMount renames or hides one of the person's shared folders, or shows
// it again. It changes nothing for anyone else.
func (s *Server) renameMount(ctx context.Context, u *auth.User, disk, rel string, name *string, hidden *bool) error {
	m := s.mountAt(u, disk, rel)
	if m == nil {
		return os.ErrNotExist
	}
	if name != nil && *name != m.Name {
		n := strings.TrimSpace(*name)
		if fsx.ValidName(n) != nil || strings.HasPrefix(n, ".") || strings.HasPrefix(n, fsx.InternalPrefix) {
			return errBadRequest("that name can't be used")
		}
		if s.isDiskName(n) {
			return errBadRequest("a disk has that name")
		}
		for _, h := range s.homeNames(u) {
			if strings.EqualFold(h, n) {
				return errBadRequest("one of your files has that name")
			}
		}
		for _, o := range s.mounts(u) {
			if (o.Disk != m.Disk || o.Path != m.Path) && strings.EqualFold(o.Name, n) {
				return errBadRequest("another shared folder has that name")
			}
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE shared_names SET name = ? WHERE user_id = ? AND disk = ? AND path = ?`, n, u.ID, m.Disk, m.Path); err != nil {
			return err
		}
	}
	if hidden != nil {
		if _, err := s.DB.ExecContext(ctx, `UPDATE shared_names SET hidden = ? WHERE user_id = ? AND disk = ? AND path = ?`, *hidden, u.ID, m.Disk, m.Path); err != nil {
			return err
		}
	}
	s.topChanged()
	return nil
}

// topDiskNames: the disks at the person's top level that are mounted.
func (s *Server) topDiskNames(u *auth.User) []string {
	p := s.permsFor(u)
	list, _ := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	var out []string
	for _, d := range list {
		if d.Mounted && s.topDisk(u, p, d.Name) {
			out = append(out, d.Name)
		}
	}
	return out
}
