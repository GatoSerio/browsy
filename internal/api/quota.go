package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Space limits: an admin may limit how much a person's home folder (My
// files) holds. What counts is everything in it, whoever put it there (so
// what others add to a folder shared from it counts for its owner), plus
// what was deleted from it and is still in the trash, and the old versions
// of its files: emptying the trash frees space, as in Nextcloud. Disks and
// spaces outside the home folders have no limit; access settings cover
// those.
//
// The size of a home folder is measured on the disk and kept for a few
// seconds; what Browsy writes in the meantime is added to it. Writes that
// would go over the limit are refused with 507 Insufficient Storage, which
// the Nextcloud apps and WebDAV clients understand. Deleting always works.

type quotaError struct {
	Owner       string
	Used, Limit int64
	own         bool // the person writing is the owner
}

func (e *quotaError) Error() string {
	if e.own {
		return fmt.Sprintf("not enough space: your files use %s of your %s", humanBytes(e.Used), humanBytes(e.Limit))
	}
	return fmt.Sprintf("not enough space in %s's files (%s of %s used)", e.Owner, humanBytes(e.Used), humanBytes(e.Limit))
}

func humanBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 || f >= 100 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

func isQuota(err error) (*quotaError, bool) {
	var q *quotaError
	ok := errors.As(err, &q)
	return q, ok
}

type homeUse struct {
	walked time.Time
	bytes  int64 // the home folder, as last measured
	base   int64 // quotas.added when that measuring started
	dirty  bool  // changed since it was measured
}

type quotas struct {
	reserve sync.Mutex // one reservation checked and taken at a time
	mu      sync.Mutex
	use     map[string]*homeUse      // by lower-case username
	pending map[string]int64         // bytes being written now
	walking map[string]chan struct{} // a home folder being measured now, done when closed
	// added is all Browsy has written to (or, negative, taken from) each
	// home folder. What was added after a measuring started counts on top
	// of what it found; measurings can overlap and end in any order.
	added map[string]int64
}

func (q *quotas) init() {
	if q.use == nil {
		q.use = map[string]*homeUse{}
		q.pending = map[string]int64{}
		q.added = map[string]int64{}
		q.walking = map[string]chan struct{}{}
	}
}

// quotaOwner says whose limit applies at disk/rel: the owner of the home
// folder it is in, if they have a limit.
func (s *Server) quotaOwner(ctx context.Context, disk, rel string) (name string, uid, limit int64, ok bool) {
	if name, uid, ok = s.homeOwner(ctx, disk, rel); !ok {
		return "", 0, 0, false
	}
	if limit = s.limitsFor(ctx, uid).Quota; limit <= 0 {
		return "", 0, 0, false
	}
	return name, uid, limit, true
}

// homeOwner is the person whose home folder disk/rel is in, limit or not.
func (s *Server) homeOwner(ctx context.Context, disk, rel string) (name string, uid int64, ok bool) {
	if s.Cfg.HomesDisk == "" || disk != s.Cfg.HomesDisk {
		return "", 0, false
	}
	first, _, _ := strings.Cut(cleanRel(rel), "/")
	if first == "" || fsx.ValidName(first) != nil {
		return "", 0, false
	}
	// Usernames are unique ignoring case (the column is NOCASE), so this
	// finds the one account the folder could belong to; whether it does
	// depends on the disk (homeFolderIs).
	if err := s.DB.QueryRowContext(ctx, `SELECT id, username FROM users WHERE username = ?`, first).Scan(&uid, &name); err != nil {
		return "", 0, false
	}
	if !s.homeFolderIs(first, name) {
		return "", 0, false
	}
	return name, uid, true
}

// homeFolderIs reports whether the folder named first at the top of the
// homes disk is the home folder of the account named username. A home
// folder is made with the username's own spelling. On a case-sensitive
// disk "ana" is then another folder than Ana's "Ana" (an admin may have
// made it, and it must not count as Ana's: her limit, her shares, her
// trash); on a case-insensitive one (FAT, exFAT, HFS+) both names open the
// same folder, so it is hers whichever way it is spelled.
func (s *Server) homeFolderIs(first, username string) bool {
	if first == "" || username == "" {
		return false
	}
	if first == username {
		return true
	}
	return strings.EqualFold(first, username) && s.Cfg.HomesDisk != "" &&
		fsx.CaseInsensitive(disks.Dir(s.Cfg.DisksRoot, s.Cfg.HomesDisk))
}

// homeQuotaKey is the key of the quota counts for writes at disk/dir: the
// owner's name (lower case), if it is in a home folder.
func (s *Server) homeQuotaKey(disk, dir string) (string, bool) {
	if disk != s.Cfg.HomesDisk || disk == "" {
		return "", false
	}
	name, _, ok := s.homeOwner(context.Background(), disk, dir)
	if !ok {
		return "", false
	}
	return strings.ToLower(name), true
}

// homeUsed is what counts toward the person's limit, in bytes, uploads
// still arriving included (unfinished ones by their declared size). It
// measures the home folder again when the last measure is out of date, and
// waits for that: checking a limit needs the real figure.
func (s *Server) homeUsed(ctx context.Context, username string) int64 {
	if s.Cfg.HomesDisk == "" {
		return 0
	}
	key := strings.ToLower(username)
	files, fresh, _ := s.homeFiles(key)
	if !fresh {
		select {
		case <-s.walkHome(key, username):
		case <-ctx.Done():
		}
		files, _, _ = s.homeFiles(key)
	}
	return files + s.homeExtras(ctx, username)
}

// homeShown is homeUsed for showing (the Account and home pages, the
// Nextcloud apps' space, Admin): it never waits for the home folder to be
// measured, which reads every file in it and on a big or sleeping disk
// takes many seconds. It gives the last measure, measuring again in the
// background when that is out of date; the first time, the index's total
// for the folder. ok is false when there is nothing to go by yet.
func (s *Server) homeShown(ctx context.Context, username string) (used int64, ok bool) {
	if s.Cfg.HomesDisk == "" {
		return 0, true
	}
	key := strings.ToLower(username)
	files, fresh, known := s.homeFiles(key)
	if !fresh {
		done := s.walkHome(key, username)
		if !known {
			if files, known = s.homeIndexed(username, key); !known {
				// Nothing yet (just started, the disk not scanned): a short
				// wait covers a small home folder.
				select {
				case <-done:
					files, _, known = s.homeFiles(key)
				case <-time.After(300 * time.Millisecond):
				case <-ctx.Done():
				}
			}
		}
	}
	if !known {
		return 0, false
	}
	return files + s.homeExtras(ctx, username), true
}

// homeFiles is what the home folder's files take by the last measure, with
// what Browsy has written since and what is being written now. fresh: the
// measure is recent and nothing changed outside Browsy since.
func (s *Server) homeFiles(key string) (files int64, fresh, known bool) {
	s.quota.mu.Lock()
	defer s.quota.mu.Unlock()
	s.quota.init()
	e := s.quota.use[key]
	if e == nil {
		return 0, false, false
	}
	// Read with what is being written now, so an upload ending in between
	// is counted once: in one or in the other.
	files = e.bytes + s.quota.added[key] - e.base + s.quota.pending[key]
	fresh = !(e.dirty && time.Since(e.walked) > 5*time.Second) && time.Since(e.walked) < time.Minute
	return files, fresh, true
}

// homeIndexed is the home folder's total from the index, before it has
// been measured: what was last scanned, with what is being written now.
func (s *Server) homeIndexed(username, key string) (int64, bool) {
	if s.Index == nil {
		return 0, false
	}
	totals, ok := s.Index.FolderTotals(s.Cfg.HomesDisk, 0)
	if !ok {
		return 0, false
	}
	a, ok := totals[username]
	if !ok {
		return 0, false
	}
	s.quota.mu.Lock()
	defer s.quota.mu.Unlock()
	return a.Size + s.quota.pending[key], true
}

// walkHome measures a home folder in the background, one measure per
// folder at a time: requests that need it while it runs wait for the same
// one (the apps ask for the space many times at once). The channel is
// closed when it is done.
func (s *Server) walkHome(key, username string) <-chan struct{} {
	s.quota.mu.Lock()
	defer s.quota.mu.Unlock()
	s.quota.init()
	if ch := s.quota.walking[key]; ch != nil {
		return ch
	}
	ch := make(chan struct{})
	s.quota.walking[key] = ch
	base, started := s.quota.added[key], time.Now()
	dir := filepath.Join(disks.Dir(s.Cfg.DisksRoot, s.Cfg.HomesDisk), username)
	go func() {
		walked := measureHome(dir)
		if d := time.Since(started); d > 5*time.Second {
			slog.Info("measured a home folder slowly; the apps and pages showed the last figure meanwhile", "user", username, "took", d.Round(time.Second))
		}
		s.quota.mu.Lock()
		defer s.quota.mu.Unlock()
		// A measuring that started later has the newer answer.
		if e := s.quota.use[key]; e == nil || e.walked.Before(started) {
			s.quota.use[key] = &homeUse{walked: started, bytes: walked, base: base}
		}
		delete(s.quota.walking, key)
		close(ch)
	}()
	return ch
}

// homeExtras is what else counts toward a home's limit: its trash, its
// files' old versions and uploads still arriving.
func (s *Server) homeExtras(ctx context.Context, username string) int64 {
	disk := s.Cfg.HomesDisk
	lo, hi := username+"/", username+"0" // '0' follows '/': everything below the folder
	var trash, versions int64
	s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM trash WHERE disk = ? AND (original_path = ? OR (original_path >= ? AND original_path < ?))`,
		disk, username, lo, hi).Scan(&trash)
	s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM versions WHERE disk = ? AND path >= ? AND path < ?`, disk, lo, hi).Scan(&versions)
	return trash + versions + s.openUploadBytes(ctx, username)
}

// measureHome adds up a home folder's files (a variable for tests).
var measureHome = dirBytes

// dirBytes adds up the files below dir (links are not followed).
func dirBytes(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			n += fi.Size()
		}
		return nil
	})
	return n
}

// homeChanged marks a home folder's size as out of date (from changed).
func (s *Server) homeChanged(disk, dir string) {
	key, ok := s.homeQuotaKey(disk, dir)
	if !ok {
		return
	}
	s.quota.mu.Lock()
	if e := s.quota.use[key]; e != nil {
		e.dirty = true
	}
	s.quota.mu.Unlock()
}

// quotaRoom is how many more bytes may be written at disk/rel by u (-1: no limit).
func (s *Server) quotaRoom(ctx context.Context, u *auth.User, disk, rel string) (int64, *quotaError) {
	name, _, limit, ok := s.quotaOwner(ctx, disk, rel)
	if !ok {
		return -1, nil
	}
	used := s.homeUsed(ctx, name)
	qe := &quotaError{Owner: name, Used: used, Limit: limit, own: u != nil && strings.EqualFold(u.Username, name)}
	return max(0, limit-used), qe
}

// checkQuota refuses adding n bytes at disk/rel if that goes over the
// owner's limit.
func (s *Server) checkQuota(ctx context.Context, u *auth.User, disk, rel string, n int64) error {
	room, qe := s.quotaRoom(ctx, u, disk, rel)
	if room >= 0 && n > room {
		return qe
	}
	return nil
}

// reserveQuota is checkQuota for a write still to happen: the n bytes
// count as used until done is called with what was really written (0 if
// nothing was kept).
func (s *Server) reserveQuota(ctx context.Context, u *auth.User, disk, rel string, n int64) (done func(kept int64), err error) {
	name, _, _, ok := s.quotaOwner(ctx, disk, rel)
	if !ok {
		return func(int64) {}, nil
	}
	// Checked and taken together: uploads running side by side (the sync
	// apps send several at once) can't all fit in the same free space.
	s.quota.reserve.Lock()
	if err := s.checkQuota(ctx, u, disk, rel, n); err != nil {
		s.quota.reserve.Unlock()
		return nil, err
	}
	key := strings.ToLower(name)
	s.quota.mu.Lock()
	s.quota.init()
	s.quota.pending[key] += n
	s.quota.mu.Unlock()
	s.quota.reserve.Unlock()
	var once sync.Once
	return func(kept int64) {
		once.Do(func() {
			s.quota.mu.Lock()
			s.quota.pending[key] -= n
			if kept > 0 {
				s.quota.added[key] += kept
				if e := s.quota.use[key]; e != nil {
					e.dirty = true
				}
			}
			s.quota.mu.Unlock()
		})
	}, nil
}

// wroteQuota counts n bytes Browsy just put in (or, negative, took out of)
// a home folder, until it is measured again.
func (s *Server) wroteQuota(disk, rel string, n int64) {
	if n == 0 {
		return
	}
	key, ok := s.homeQuotaKey(disk, rel)
	if !ok {
		return
	}
	s.quota.mu.Lock()
	s.quota.init()
	s.quota.added[key] += n
	if e := s.quota.use[key]; e != nil {
		e.dirty = true
	}
	s.quota.mu.Unlock()
}

// treeBytes is the size of a file, or of everything in a folder.
func treeBytes(abs string) int64 {
	fi, err := os.Lstat(abs)
	if err != nil {
		return 0
	}
	if !fi.IsDir() {
		return fi.Size()
	}
	return dirBytes(abs)
}

// sameOwner reports whether moving from one place to another keeps the
// bytes in the same person's count (no new space is used).
func (s *Server) sameOwner(d1, r1, d2, r2 string) bool {
	if d1 != s.Cfg.HomesDisk || d2 != s.Cfg.HomesDisk {
		return false
	}
	a, _, okA := s.homeOwner(context.Background(), d1, r1)
	b, _, okB := s.homeOwner(context.Background(), d2, r2)
	return okA && okB && a == b
}

// checkCopyQuota refuses copying (or moving to someone else's count) the
// file or folder at srcAbs into disk/rel when it doesn't fit.
func (s *Server) checkCopyQuota(ctx context.Context, u *auth.User, srcAbs, disk, rel string) error {
	room, qe := s.quotaRoom(ctx, u, disk, rel)
	if room < 0 {
		return nil
	}
	if treeBytes(srcAbs) > room {
		return qe
	}
	return nil
}

// limitWriter stops a stream once it goes over the room it was given.
type limitWriter struct {
	w    io.Writer
	room int64 // -1: no limit
	n    int64
	qe   error
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.room >= 0 && l.n+int64(len(p)) > l.room {
		return 0, l.qe
	}
	k, err := l.w.Write(p)
	l.n += int64(k)
	return k, err
}

// failQuota answers a write refused for space with 507.
func failQuota(w http.ResponseWriter, q *quotaError) {
	fail(w, http.StatusInsufficientStorage, q.Error())
}

// ---- what people see ----

type quotaInfo struct {
	Used  int64 `json:"used"`
	Limit int64 `json:"limit"` // 0: no limit
}

// quotaOf is the person's use of their home folder (nil without one).
func (s *Server) quotaOf(ctx context.Context, u *auth.User) *quotaInfo {
	if _, _, ok := s.home(u); !ok || !s.homeReady(u) {
		return nil
	}
	used, ok := s.homeShown(ctx, u.Username)
	if !ok {
		return nil // not known yet: the pages leave it out
	}
	return &quotaInfo{Used: used, Limit: s.limitsFor(ctx, u.ID).Quota}
}
