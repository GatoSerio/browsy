package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Limits on unfinished uploads. A person's own upload into their own home
// folder counts by its declared size from the moment it starts, so many
// uploads left open can't store more than their space limit; it only ever
// holds back their own space. Every other unfinished upload (through an
// upload link, or into someone else's home folder) counts only by what has
// arrived: each chunk takes room as its bytes arrive (chunkroom.go), so a size declared
// but never sent holds back no one. The disk's free space is shared, so it
// is checked against what has arrived (already on the disk) and the chunks
// being written. Uploads with no real progress for uploadIdle are removed,
// and count as gone from then on.

const (
	uploadIdle      = 6 * time.Hour
	maxOpenUploads  = 50 // unfinished uploads per person, and per upload link
	maxOpenPerAddr  = 10 // unfinished uploads per address on one upload link
	linkMinCharge   = 4 << 10
	linkFilesHourly = 500 // files one upload link takes per hour
	// linkStartsHourly is how many uploads one address may start through
	// one link in an hour (finished or not).
	linkStartsHourly = 1000
	sweepEvery       = 10 * time.Minute
	// A chunk smaller than this keeps an upload alive only if it ends it,
	// so a byte now and then can't hold an upload open for good.
	uploadKeepalive = 64 << 10
)

// liveSince is the oldest last-chunk time of an upload still kept.
func liveSince() int64 { return time.Now().Add(-uploadIdle).Unix() }

// linkCharge is what one file counts against an upload link's size limit:
// even an empty file costs something, so a small link can't take files
// (and folders) without end.
func linkCharge(n int64) int64 { return max(n, linkMinCharge) }

type skipUploadKey struct{}

// withoutUpload leaves one unfinished upload out of the space counted as
// used under ctx: the upload being finished, whose size is reserved anew.
func withoutUpload(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, skipUploadKey{}, id)
}

func skippedUpload(ctx context.Context) string {
	id, _ := ctx.Value(skipUploadKey{}).(string)
	return id
}

// openUploadBytes is what unfinished uploads into a person's home folder
// count as used: their own uploads by the declared size (or what has
// arrived, if more), any other by what has arrived.
func (s *Server) openUploadBytes(ctx context.Context, username string) int64 {
	disk := s.Cfg.HomesDisk
	lo, hi := username+"/", username+"0"
	var n int64
	s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN request_id IS NULL AND user_id = (SELECT id FROM users WHERE username = ?)
			THEN MAX(size, received) ELSE received END), 0) FROM uploads
		WHERE disk = ? AND (dir = ? OR (dir >= ? AND dir < ?)) AND touched_at > ? AND id != ?`,
		username, disk, username, lo, hi, liveSince(), skippedUpload(ctx)).Scan(&n)
	return n + s.ncStagedIn(ctx, username)
}

// inflight counts bytes being written right now, by key: a disk
// ("disk:"+name), the data folder ("data") or a Nextcloud staging folder
// ("stage:"+path). Room is checked and taken under s.quota.reserve, so
// writes side by side can't all count on the same free space.
type inflight struct {
	mu sync.Mutex
	n  map[string]int64
}

func (f *inflight) get(key string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n[key]
}

// add counts n more bytes under each key until done is called.
func (f *inflight) add(n int64, keys ...string) (done func()) {
	f.mu.Lock()
	if f.n == nil {
		f.n = map[string]int64{}
	}
	for _, k := range keys {
		f.n[k] += n
	}
	f.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			f.mu.Lock()
			for _, k := range keys {
				if f.n[k] -= n; f.n[k] <= 0 {
					delete(f.n, k)
				}
			}
			f.mu.Unlock()
		})
	}
}

// adjust changes the count under each key by delta, up or down: for room
// taken a step at a time and given back as it is used (chunkroom.go).
func (f *inflight) adjust(delta int64, keys ...string) {
	if delta == 0 {
		return
	}
	f.mu.Lock()
	if f.n == nil {
		f.n = map[string]int64{}
	}
	for _, k := range keys {
		if f.n[k] += delta; f.n[k] <= 0 {
			delete(f.n, k)
		}
	}
	f.mu.Unlock()
}

// openUploads counts a person's own unfinished uploads (not those through
// their upload links).
func (s *Server) openUploads(ctx context.Context, uid int64) int {
	var n int
	s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM uploads WHERE user_id = ? AND request_id IS NULL AND touched_at > ?`,
		uid, liveSince()).Scan(&n)
	return n
}

// runUploadSweep removes idle uploads regularly.
func (s *Server) runUploadSweep(ctx context.Context) {
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		s.CleanupUploads()
		s.ncSweep()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---- Nextcloud chunked uploads ----

// ncDest is where a chunked upload goes, kept in its staging folder.
type ncDest struct {
	Disk  string `json:"disk"`
	Rel   string `json:"rel"`
	Total int64  `json:"total"` // OC-Total-Length, 0 if not given
}

const ncDestFile = ".dest" // chunk listings skip dot names

func writeNCDest(stage string, d ncDest) error {
	b, _ := json.Marshal(d)
	return os.WriteFile(filepath.Join(stage, ncDestFile), b, 0o600)
}

func readNCDest(stage string) *ncDest {
	b, err := os.ReadFile(filepath.Join(stage, ncDestFile))
	if err != nil {
		return nil
	}
	var d ncDest
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	return &d
}

func stagedBytes(stage string) int64 {
	list, _ := ncChunks(stage)
	var n int64
	for _, c := range list {
		n += c.size
	}
	return n
}

// ncStaged is what a staging folder holds: its chunks, and those being
// written to it now.
func (s *Server) ncStaged(stage string) int64 {
	return stagedBytes(stage) + s.writing.get("stage:"+stage)
}

// ncStagedIn is what Nextcloud chunked uploads into a person's home folder
// count as used: their own by the declared total (or what has arrived, if
// more), others' by what has arrived. Their uploads staged in the data
// folder (no destination given yet) count too.
func (s *Server) ncStagedIn(ctx context.Context, username string) int64 {
	if s.Cfg.DataDir == "" {
		return 0
	}
	var uid int64 = -1
	s.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ?`, username).Scan(&uid)
	own := fmt.Sprintf("%d-", uid)
	skip := skippedUpload(ctx)
	des, _ := os.ReadDir(s.ncStageBase())
	var n int64
	for _, de := range des {
		if de.IsDir() {
			// Staged in the data folder: theirs count toward their space.
			if strings.HasPrefix(de.Name(), own) && "nc-"+de.Name() != skip {
				n += s.ncStaged(filepath.Join(s.ncStageBase(), de.Name()))
			}
			continue
		}
		key, ok := strings.CutSuffix(de.Name(), ".where")
		if !ok || "nc-"+key == skip {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.ncStageBase(), de.Name()))
		if err != nil {
			continue
		}
		stage := strings.TrimSpace(string(b))
		d := readNCDest(stage)
		if d == nil || d.Disk != s.Cfg.HomesDisk {
			continue
		}
		if first, _, _ := strings.Cut(cleanRel(d.Rel), "/"); !strings.EqualFold(first, username) {
			continue
		}
		if strings.HasPrefix(key, own) {
			n += max(d.Total, s.ncStaged(stage))
		} else {
			n += s.ncStaged(stage)
		}
	}
	return n
}

// ncOpenUploads counts a person's unfinished Nextcloud chunked uploads.
func (s *Server) ncOpenUploads(u *auth.User) int {
	des, _ := os.ReadDir(s.ncStageBase())
	pre := fmt.Sprintf("%d-", u.ID)
	keys := map[string]bool{}
	for _, de := range des {
		if name := de.Name(); strings.HasPrefix(name, pre) {
			keys[strings.TrimSuffix(name, ".where")] = true
		}
	}
	return len(keys)
}

// ---- upload links ----

// linkFileLeft reports whether the upload link has taken fewer than
// linkFilesHourly files in its current hour. Files count when they arrive
// whole (takeLinkFile), so starting and cancelling uploads can't use up
// a link's hour; starts are limited per address (linkStartsHourly).
func (s *Server) linkFileLeft(ctx context.Context, id int64) bool {
	old := time.Now().Unix() - int64(time.Hour/time.Second)
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM upload_requests
		WHERE id = ? AND (hour_start <= ? OR hour_files < ?)`, id, old, linkFilesHourly).Scan(&n)
	return err == nil && n == 1
}

// takeLinkFile counts one more file for the upload link in its current
// hour, or reports that it had enough for this hour. The count is kept in
// the database, so a restart doesn't reset it.
func (s *Server) takeLinkFile(ctx context.Context, id int64) bool {
	now := time.Now().Unix()
	old := now - int64(time.Hour/time.Second)
	res, err := s.DB.ExecContext(ctx, `UPDATE upload_requests SET
			hour_files = CASE WHEN hour_start <= ? THEN 1 ELSE hour_files + 1 END,
			hour_start = CASE WHEN hour_start <= ? THEN ? ELSE hour_start END
		WHERE id = ? AND (hour_start <= ? OR hour_files < ?)`, old, old, now, id, old, linkFilesHourly)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}
