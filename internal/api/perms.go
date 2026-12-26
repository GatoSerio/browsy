package api

import (
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Access is granted per folder, to users and to groups. A grant covers its
// folder and everything below it, until a closer grant says otherwise:
//
//	family/            write   (group "family")
//	family/finance/    none    (user "kid")   → kid can't see finance
//
// At the same folder a user's own grant beats a group's; between groups the
// higher access wins. Admins can do everything. With home folders turned on
// (BROWSY_HOMES), each user also has write access to <homes>/<username>,
// and no grant on a folder inside it can lower that.

type grant struct {
	id         int64
	disk, path string
	access     Access
	group      bool
	from       string // the group's name, or "home"; "" for the user's own grant
	sharedBy   string // the person who shared it from their home folder; "" if an admin set it
}

type perms struct {
	admin  bool
	grants []grant
	gen    int64
	at     time.Time
}

// WritesSomewhere: the user may change files on at least one folder.
func (p *perms) WritesSomewhere() bool {
	if p.admin {
		return true
	}
	for _, g := range p.grants {
		if g.access >= Write {
			return true
		}
	}
	return false
}

// covers: the grant on folder gp applies to rel.
func covers(gp, rel string) bool {
	return gp == "" || rel == gp || strings.HasPrefix(rel, gp+"/")
}

// under: p is strictly inside folder rel.
func under(p, rel string) bool {
	return p != rel && covers(rel, p)
}

func cleanRel(rel string) string {
	return strings.Trim(path.Clean("/"+filepath.ToSlash(rel)), "/")
}

// At is the access to one path (before any read-only mount cap).
func (p *perms) At(disk, rel string) Access {
	a, _ := p.decide(disk, rel)
	return a
}

// decide is At, with the grant that decided it (nil: none applies, or admin).
func (p *perms) decide(disk, rel string) (Access, *grant) {
	if p.admin {
		return Write, nil
	}
	rel = cleanRel(rel)
	best, acc, userHit := -1, NoAccess, false
	var by *grant
	for i := range p.grants {
		g := &p.grants[i]
		if g.disk != disk || !covers(g.path, rel) {
			continue
		}
		if g.from == "home" && !g.group {
			// Their own home: a share planted inside it (say, read-only
			// for them) must not lock its owner out.
			return Write, g
		}
		l := len(g.path) // all covering grants are prefixes of rel: longer = closer
		switch {
		case l > best:
			best, acc, userHit, by = l, g.access, !g.group, g
		case l < best:
		case !g.group && !userHit:
			acc, userHit, by = g.access, true, g
		case g.group && !userHit && g.access > acc:
			acc, by = g.access, g
		}
	}
	return acc, by
}

// Tree is the access to a path and everything below it: lower if a folder
// inside has a more restrictive grant. Operations on a whole folder (zip,
// copy, move, delete, share) need it, so they can't reach around a "none".
func (p *perms) Tree(disk, rel string) Access {
	rel = cleanRel(rel)
	a := p.At(disk, rel)
	if p.admin {
		return a
	}
	for _, g := range p.grants {
		if g.disk == disk && under(g.path, rel) {
			if b := p.At(disk, g.path); b < a {
				a = b
			}
		}
	}
	return a
}

// Traversable: rel itself is not readable, but a folder below it is, so the
// user may open rel to get there (and sees only the way there).
func (p *perms) Traversable(disk, rel string) bool {
	if p.admin || p.At(disk, rel) >= Read {
		return false
	}
	rel = cleanRel(rel)
	for _, g := range p.grants {
		if g.disk == disk && under(g.path, rel) && p.At(disk, g.path) >= Read {
			return true
		}
	}
	return false
}

// Shows: the user sees rel in a listing (readable, or on the way to something readable).
func (p *perms) Shows(disk, rel string) bool {
	return p.At(disk, rel) >= Read || p.Traversable(disk, rel)
}

// Fingerprint changes whenever a grant that decides what the user sees at or
// below rel changes. Folder ETags for sync apps include it, so taking a folder
// away (or giving one) makes the apps list the folder again.
func (p *perms) Fingerprint(disk, rel string) uint64 {
	if p.admin {
		return 0
	}
	rel = cleanRel(rel)
	h := fnv.New64a()
	for _, g := range p.grants {
		if g.disk == disk && (covers(g.path, rel) || under(g.path, rel)) {
			fmt.Fprintf(h, "%s|%d|%t|%s\n", g.path, g.access, g.group, g.from)
		}
	}
	return h.Sum64()
}

// Visible: the disk appears for the user at all.
func (p *perms) Visible(disk string) bool {
	return p.Shows(disk, "")
}

// Scope lists the folders of a disk the user may read (allow; "" = the
// whole disk) and the folders inside them they may not (deny), for queries
// over the index (search).
func (p *perms) Scope(disk string) (allow, deny []string) {
	if p.At(disk, "") >= Read {
		allow = []string{""}
	} else {
		var cands []string
		for _, g := range p.grants {
			if g.disk == disk && p.At(disk, g.path) >= Read {
				cands = append(cands, g.path)
			}
		}
		sort.Strings(cands)
		for _, c := range cands {
			if len(allow) == 0 || !covers(allow[len(allow)-1], c) {
				allow = append(allow, c)
			}
		}
	}
	for _, g := range p.grants {
		if g.disk != disk || p.At(disk, g.path) >= Read {
			continue
		}
		for _, a := range allow {
			if under(g.path, a) {
				deny = append(deny, g.path)
				break
			}
		}
	}
	return allow, deny
}

// permsFor loads the user's grants (theirs, their groups', their home).
// Kept for a few seconds; any change to grants or groups drops it.
func (s *Server) permsFor(u *auth.User) *perms {
	gen := atomic.LoadInt64(&s.permsGen)
	if v, ok := s.permsCache.Load(u.ID); ok {
		p := v.(*perms)
		if p.gen == gen && time.Since(p.at) < 5*time.Second {
			return p
		}
	}
	p := &perms{admin: u.IsAdmin(), gen: gen, at: time.Now()}
	if !p.admin {
		rows, err := s.DB.Query(`SELECT g.id, g.disk, g.path, g.access, g.group_id IS NOT NULL, COALESCE(gr.name, ''), COALESCE(sb.username, '')
			FROM grants g LEFT JOIN groups gr ON gr.id = g.group_id LEFT JOIN users sb ON sb.id = g.shared_by
			WHERE g.user_id = ? OR g.group_id IN (SELECT group_id FROM group_members WHERE user_id = ?)`, u.ID, u.ID)
		if err == nil {
			for rows.Next() {
				var g grant
				var a string
				if rows.Scan(&g.id, &g.disk, &g.path, &a, &g.group, &g.from, &g.sharedBy) == nil {
					g.access = parseAccess(a)
					p.grants = append(p.grants, g)
				}
			}
			rows.Close()
		}
		if h, hp, ok := s.home(u); ok {
			p.grants = append(p.grants, grant{disk: h, path: hp, access: Write, from: "home"})
		}
	}
	s.permsCache.Store(u.ID, p)
	return p
}

// permsChanged drops every cached set of grants.
func (s *Server) permsChanged() {
	atomic.AddInt64(&s.permsGen, 1)
}

// capRO lowers write to read on a disk mounted read-only.
func (s *Server) capRO(disk string, a Access) Access {
	if a == Write && s.diskReadOnly(disk) {
		return Read
	}
	return a
}

// accessAt is what the user may do at a path, capped on read-only disks.
func (s *Server) accessAt(u *auth.User, disk, rel string) Access {
	return s.capRO(disk, s.permsFor(u).At(disk, rel))
}

// treeAccess is accessAt for a path and everything below it.
func (s *Server) treeAccess(u *auth.User, disk, rel string) Access {
	return s.capRO(disk, s.permsFor(u).Tree(disk, rel))
}

// home is the user's home folder (disk, path), if home folders are on.
func (s *Server) home(u *auth.User) (string, string, bool) {
	h := s.Cfg.HomesDisk
	if h == "" || fsx.ValidName(h) != nil || fsx.ValidName(u.Username) != nil {
		return "", "", false
	}
	return h, u.Username, true
}

// ensureHome creates the user's home folder when the homes disk is there.
func (s *Server) ensureHome(u *auth.User) {
	disk, p, ok := s.home(u)
	if !ok {
		return
	}
	root := disks.Dir(s.Cfg.DisksRoot, disk)
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return
	}
	if s.Cfg.RequireMount && !disks.IsMountPoint(root) {
		return
	}
	dir := filepath.Join(root, p)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		os.Mkdir(dir, 0o755)
	}
}

// copyGrants gives a copy of a folder (or file) the grants on the original
// and below it. With denials, only 'none' grants are copied: a copy stays
// closed to whoever the original was closed to, and opens to no one new.
// byAdmin: an admin makes the copy (see moveGrants).
func (s *Server) copyGrants(fromDisk, from, toDisk, to string, denials, byAdmin bool) {
	from, to = cleanRel(from), cleanRel(to)
	if from == "" || (fromDisk == toDisk && from == to) {
		return
	}
	cut := utf8.RuneCountInString(from) + 1
	under, uargs := db.Under("path", from)
	// Shares with people come along only inside their sharer's own home (see moveGrants).
	owner, _ := s.homeOwnerID(toDisk, to)
	q := `INSERT OR IGNORE INTO grants(user_id, group_id, disk, path, access, shared_by)
		SELECT user_id, group_id, ?, ? || substr(path, ?), access, shared_by FROM grants
		WHERE (shared_by IS NULL OR shared_by = ?) AND disk = ? AND ` + under
	// Copied into someone else's home, no admin grant comes along, as
	// for a move (see moveGrants).
	if fromOwner, _ := s.homeOwnerID(fromDisk, from); owner != 0 && owner != fromOwner && !byAdmin {
		q += ` AND shared_by IS NOT NULL`
	}
	if denials {
		q += ` AND access = 'none'`
	}
	res, err := s.DB.Exec(q, append([]any{toDisk, to, cut, owner, fromDisk}, uargs...)...)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			s.permsChanged()
		}
	}
}

// moveGrants keeps grants on a folder (and below) when it is renamed or
// moved, and everyone's favorites, recent files, tags and links there.
// byAdmin: an admin moves it (see below).
func (s *Server) moveGrants(fromDisk, from, toDisk, to string, byAdmin bool) {
	from, to = cleanRel(from), cleanRel(to)
	if from == "" {
		return
	}
	s.modulesMoved(fromDisk, from, toDisk, to)
	// substr counts characters, not bytes. The match is exact (db.Under):
	// LIKE would also move the grants of a folder named in another case.
	cut := utf8.RuneCountInString(from) + 1
	under, uargs := db.Under("path", from)
	// A share with people is made by someone in their own home folder, and
	// only stays there. Moved anywhere else, it ends: otherwise someone it
	// was shared with could move a folder they shared into the owner's
	// home, and keep access there after the owner stops sharing (or lock
	// the owner out).
	//
	// Grants an admin set move as they are, unless someone else moves them
	// from one person's home to another's (or between a home and the rest
	// of the disks): an admin may have opened a folder in kid's home to
	// carl, but kid moving it into ana's home must not open ana's files to
	// carl. Moved into a home, closing grants ("none") end too: they would
	// close parts of it to the people its owner shares it with, without
	// the owner seeing why (the owner's Shares page lists what is open,
	// not what is closed). Moved elsewhere, they come along: they only
	// take away.
	owner, _ := s.homeOwnerID(toDisk, to)
	fromOwner, _ := s.homeOwnerID(fromDisk, from)
	crossAdmin := "0"
	switch {
	case fromOwner == owner || byAdmin:
	case owner != 0:
		crossAdmin = "(shared_by IS NULL)"
	default:
		crossAdmin = "(shared_by IS NULL AND access != 'none')"
	}
	dropped, _ := s.DB.Exec(`DELETE FROM grants WHERE ((shared_by IS NOT NULL AND shared_by != ?) OR `+crossAdmin+`) AND disk = ? AND `+under,
		append([]any{owner, fromDisk}, uargs...)...)
	if dropped != nil {
		if n, _ := dropped.RowsAffected(); n > 0 {
			s.permsChanged()
		}
	}
	args := append([]any{toDisk, to, cut, fromDisk}, uargs...)
	res, err := s.DB.Exec(`UPDATE OR IGNORE grants SET disk = ?, path = ? || substr(path, ?)
		WHERE disk = ? AND `+under, args...)
	// Share links follow too: left at the old path, they would show
	// whatever is put there next.
	tables := []string{"favorites", "recent", "shares", "shared_names", "upload_requests", "file_tags", "file_labels"}
	if fromDisk == toDisk {
		tables = append(tables, "versions") // their files stay on the disk they were made on
	} else {
		s.dropVersionsUnder(fromDisk, from) // left behind, they would show for whatever is put there next
	}
	for _, t := range tables {
		s.DB.Exec(`UPDATE OR IGNORE `+t+` SET disk = ?, path = ? || substr(path, ?)
			WHERE disk = ? AND `+under, args...)
	}
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			s.permsChanged()
		}
	}
}

// containsHomes: disk/rel holds the home folders (home folders live at the
// top of the homes disk, so only its top contains them).
func (s *Server) containsHomes(disk, rel string) bool {
	return s.Cfg.HomesDisk != "" && disk == s.Cfg.HomesDisk && cleanRel(rel) == ""
}

// homeOwnerID is the ID of the person whose home folder disk/rel is in (or is), if any.
func (s *Server) homeOwnerID(disk, rel string) (int64, bool) {
	_, id, ok := s.homeOwner(context.Background(), disk, rel)
	return id, ok
}

// inHome: disk/rel is in the user's own home folder (or is it).
func (s *Server) inHome(u *auth.User, disk, rel string) bool {
	hd, hp, ok := s.home(u)
	first, _, _ := strings.Cut(cleanRel(rel), "/")
	return ok && disk == hd && s.homeFolderIs(first, hp)
}

// homeWhere is an SQL condition for rows (columns disk and path, with the
// given table prefix) in the user's home folder; "0" without one.
func (s *Server) homeWhere(u *auth.User, prefix string) (string, []any) {
	hd, hp, ok := s.home(u)
	if !ok {
		return "0", nil
	}
	under, args := db.Under(prefix+"path", hp)
	return "(" + prefix + "disk = ? AND " + under + ")", append([]any{hd}, args...)
}

// dropStrayShares ends shares with people that are not in their sharer's
// own home folder. Moves no longer leave such shares behind (moveGrants),
// but older versions did. With home folders off, nothing is touched.
func (s *Server) dropStrayShares() {
	h := s.Cfg.HomesDisk
	if h == "" {
		return
	}
	res, err := s.DB.Exec(`DELETE FROM grants WHERE shared_by IS NOT NULL AND NOT EXISTS (
		SELECT 1 FROM users u WHERE u.id = grants.shared_by AND grants.disk = ?
		AND substr(grants.path, 1, length(u.username) + 1) = u.username || '/')`, h)
	if err == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			slog.Info("shares with people outside their sharer's home folder ended", "count", n)
			s.permsChanged()
		}
	}
}
