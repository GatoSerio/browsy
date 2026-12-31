package api

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/chapters"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/photometa"
	"github.com/GatoSerio/browsy/internal/thumbs"
)

// ---- Media: photo timeline and map, video frames, chapters ----

func init() {
	// Audiobooks and Matroska audio play as audio.
	_ = mime.AddExtensionType(".m4b", "audio/mp4")
	_ = mime.AddExtensionType(".mka", "audio/x-matroska")
}

const (
	maxTimelinePhotos = 5000
	// A gap of more than a day and a half between two photos starts a new
	// event: a trip's days stay together, a day without photos splits.
	eventGap = 36 * time.Hour
	// How long one request spends reading photos not seen before; the rest
	// are read on the next request (the page asks again while some are left).
	photoReadBudget = 8 * time.Second
	photoReaders    = 4
)

// Photos the timeline shows: what cameras and phones make, not icons,
// drawings or animations.
var photoExts = map[string]bool{}

func init() {
	for _, e := range strings.Fields("jpg jpeg png webp avif heic heif tif tiff cr2 cr3 nef arw dng raf orf rw2") {
		photoExts[e] = true
	}
}

type timelinePhoto struct {
	Name  string   `json:"name"`  // relative to the folder asked for
	Taken string   `json:"taken"` // "2024-05-01T12:30:05", local time
	Exact bool     `json:"exact"` // from the photo itself, not the file's time
	Lat   *float64 `json:"lat,omitempty"`
	Lon   *float64 `json:"lon,omitempty"`
	Size  int64    `json:"size"`
	MTime string   `json:"mtime"`
}

type timelineDay struct {
	Date  string `json:"date"` // "2024-05-01"
	Start int    `json:"start"`
	Count int    `json:"count"`
}

type timelineEvent struct {
	From  string        `json:"from"`
	To    string        `json:"to"`
	Start int           `json:"start"`
	Count int           `json:"count"`
	Days  []timelineDay `json:"days"`
}

type timeline struct {
	Photos  []timelinePhoto `json:"photos"`
	Events  []timelineEvent `json:"events"`
	More    bool            `json:"more"`    // more photos than shown
	Pending int             `json:"pending"` // photos not read yet: ask again
}

type photoMeta struct {
	size, mtime int64
	taken       string
	lat, lon    sql.NullFloat64
}

var photoMetaPruned atomic.Int64

// fsPhotos lists the photos in a folder and the folders inside it, newest
// first, grouped by event and day, with where they were taken. Only folders
// the user may open are looked in; it is never offered on share links.
func (s *Server) fsPhotos(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk := q.Get("disk")
	root, abs, ok := s.resolve(w, r, disk, q.Get("path"), Read)
	if !ok {
		return
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		fail(w, http.StatusBadRequest, "not a folder")
		return
	}
	// Minutes east of UTC, for photos that don't say when they were taken.
	zone := time.Local
	if v := q.Get("tz"); v != "" {
		if m, err := strconv.Atoi(v); err == nil && m >= -14*60 && m <= 14*60 {
			zone = time.FixedZone("", m*60)
		}
	}
	out, err := s.photosIn(r.Context(), userFrom(r), disk, root, relTo(root, abs), zone, maxTimelinePhotos)
	if err != nil {
		failErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, out)
}

// photosIn are the photos in a folder u may open, out of the most that
// changed last.
func (s *Server) photosIn(ctx context.Context, u *auth.User, disk, root, rel string, zone *time.Location, most int) (*timeline, error) {
	p := s.permsFor(u)
	var scope *index.Scope
	if !p.admin {
		allow, deny := p.Scope(disk)
		scope = &index.Scope{Allow: allow, Deny: deny}
	}
	hits, more, err := s.Index.Media(ctx, disk, rel, []string{"image"}, scope, most)
	if err != nil {
		return nil, err
	}
	var list []index.Hit
	for _, h := range hits {
		ext := strings.TrimPrefix(strings.ToLower(path.Ext(h.Name)), ".")
		if !photoExts[ext] || hiddenPath(strings.TrimPrefix(h.Path, rel)) || fsx.IsInternal(h.Path) || p.At(disk, h.Path) < Read {
			continue
		}
		list = append(list, h)
	}

	cache := s.photoCache(ctx, disk, rel)
	metas := make([]*photoMeta, len(list))
	var todo []int
	for i, h := range list {
		if m, ok := cache[h.Path]; ok && m.size == h.Size && m.mtime == h.MTime.Unix() {
			metas[i] = m
		} else {
			todo = append(todo, i)
		}
	}
	pending := s.readPhotos(ctx, disk, root, list, todo, metas, p)

	out := &timeline{Photos: []timelinePhoto{}, Events: []timelineEvent{}, More: more, Pending: pending}
	for i, h := range list {
		ph := timelinePhoto{Name: strings.TrimPrefix(strings.TrimPrefix(h.Path, rel), "/"), Size: h.Size, MTime: h.MTime.Format(time.RFC3339)}
		if m := metas[i]; m != nil {
			if m.taken != "" {
				ph.Taken, ph.Exact = m.taken, true
			}
			if m.lat.Valid && m.lon.Valid {
				la, lo := m.lat.Float64, m.lon.Float64
				ph.Lat, ph.Lon = &la, &lo
			}
		}
		if ph.Taken == "" {
			ph.Taken = h.MTime.In(zone).Format("2006-01-02T15:04:05")
		}
		out.Photos = append(out.Photos, ph)
	}
	sort.SliceStable(out.Photos, func(i, j int) bool {
		a, b := out.Photos[i], out.Photos[j]
		if a.Taken != b.Taken {
			return a.Taken > b.Taken
		}
		return a.Name < b.Name
	})
	out.Events = groupEvents(out.Photos)
	return out, nil
}

// hiddenPath: a path with a part starting with a dot (.thumbnails, .trash…).
func hiddenPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// groupEvents groups photos (newest first) into events, split where two
// photos are more than eventGap apart, and each event into days.
func groupEvents(ps []timelinePhoto) []timelineEvent {
	parse := func(s string) time.Time {
		t, err := time.Parse("2006-01-02T15:04:05", s)
		if err != nil {
			return time.Time{}
		}
		return t
	}
	events := []timelineEvent{}
	var prev time.Time
	for i, ph := range ps {
		t := parse(ph.Taken)
		day := ph.Taken
		if len(day) >= 10 {
			day = day[:10]
		}
		if i == 0 || prev.Sub(t) > eventGap {
			events = append(events, timelineEvent{To: ph.Taken, Start: i})
		}
		ev := &events[len(events)-1]
		ev.Count++
		ev.From = ph.Taken
		if n := len(ev.Days); n == 0 || ev.Days[n-1].Date != day {
			ev.Days = append(ev.Days, timelineDay{Date: day, Start: i})
		}
		ev.Days[len(ev.Days)-1].Count++
		prev = t
	}
	return events
}

// photoCache reads what is known of the photos inside a folder.
func (s *Server) photoCache(ctx context.Context, disk, dir string) map[string]*photoMeta {
	out := map[string]*photoMeta{}
	query := `SELECT path, size, mtime, taken, lat, lon FROM photo_meta WHERE disk = ?`
	args := []any{disk}
	if dir != "" {
		query += ` AND path >= ? AND path < ?`
		args = append(args, dir+"/", dir+"0")
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		m := &photoMeta{}
		if rows.Scan(&p, &m.size, &m.mtime, &m.taken, &m.lat, &m.lon) == nil {
			out[p] = m
		}
	}
	return out
}

// readPhotos reads the EXIF of the photos in todo, a few at a time, until
// the time budget runs out, and keeps what it read. It returns how many it
// had no time for.
func (s *Server) readPhotos(ctx context.Context, disk, root string, list []index.Hit, todo []int, metas []*photoMeta, p *perms) int {
	if len(todo) == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, photoReadBudget)
	defer cancel()
	var next atomic.Int64
	var mu sync.Mutex
	var done []int
	var wg sync.WaitGroup
	for range photoReaders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				n := int(next.Add(1)) - 1
				if n >= len(todo) {
					return
				}
				i := todo[n]
				m := readPhotoMeta(root, disk, list[i], p)
				mu.Lock()
				metas[i] = m
				done = append(done, i)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	tx, err := s.DB.Begin()
	if err == nil {
		for _, i := range done {
			m := metas[i]
			tx.Exec(`INSERT INTO photo_meta (disk, path, size, mtime, taken, lat, lon) VALUES (?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (disk, path) DO UPDATE SET size = excluded.size, mtime = excluded.mtime, taken = excluded.taken, lat = excluded.lat, lon = excluded.lon`,
				disk, list[i].Path, m.size, m.mtime, m.taken, m.lat, m.lon)
		}
		if err := tx.Commit(); err != nil {
			slog.Warn("photo details: save", "err", err)
		}
	}
	s.prunePhotoMeta()
	return len(todo) - len(done)
}

// readPhotoMeta reads when and where one photo was taken. A file that
// can't be read counts as a photo that doesn't say.
func readPhotoMeta(root, disk string, h index.Hit, p *perms) (out *photoMeta) {
	m := &photoMeta{size: h.Size, mtime: h.MTime.Unix()}
	// A crafted file that crashes the reader is logged and skipped.
	defer func() {
		if r := recover(); r != nil {
			slog.Error("photo details: reader crashed", "disk", disk, "path", h.Path, "panic", r)
			out = &photoMeta{size: h.Size, mtime: h.MTime.Unix()}
		}
	}()
	abs, err := fsx.Resolve(root, h.Path)
	if err != nil {
		return m
	}
	// A symlink can't lead the reading into a folder the user may not open.
	if real := relTo(root, abs); fsx.IsInternal(real) || p.At(disk, real) < Read {
		return m
	}
	f, err := os.Open(abs)
	if err != nil {
		return m
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return m
	}
	info, err := readPhotoInfo(f, st.Size())
	if err != nil {
		return m
	}
	m.taken = info.Taken
	if info.Latitude != nil && info.Longitude != nil {
		la, lo := *info.Latitude, *info.Longitude
		if la >= -90 && la <= 90 && lo >= -180 && lo <= 180 && !(la == 0 && lo == 0) && !math.IsNaN(la) && !math.IsNaN(lo) {
			m.lat = sql.NullFloat64{Float64: la, Valid: true}
			m.lon = sql.NullFloat64{Float64: lo, Valid: true}
		}
	}
	return m
}

// readPhotoInfo is swapped in tests.
var readPhotoInfo = photometa.Read

// prunePhotoMeta forgets photos no longer on the disks, at most hourly.
func (s *Server) prunePhotoMeta() {
	now := time.Now().Unix()
	last := photoMetaPruned.Load()
	if now-last < 3600 || !photoMetaPruned.CompareAndSwap(last, now) {
		return
	}
	go func() {
		_, err := s.DB.Exec(`DELETE FROM photo_meta WHERE NOT EXISTS (SELECT 1 FROM files f WHERE f.disk = photo_meta.disk AND f.path = photo_meta.path)`)
		if err != nil {
			slog.Warn("photo details: prune", "err", err)
		}
	}()
}

// ---- Video frames: a strip of frames to scrub through on hover ----

func (s *Server) fsFrames(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	s.serveFrames(w, r, abs)
}

func (s *Server) serveFrames(w http.ResponseWriter, r *http.Request, abs string) {
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	p, etag, err := s.Thumbs.Frames(r.Context(), abs, info)
	if errors.Is(err, thumbs.ErrNoThumb) {
		w.Header().Set("Cache-Control", "private, max-age=3600")
		fail(w, http.StatusNotFound, "no frames")
		return
	}
	if err != nil {
		failErr(w, err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		failErr(w, err)
		return
	}
	defer f.Close()
	thumbs.Touch(p)
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", `"`+etag+`"`)
	w.Header().Set("X-Frames", strconv.Itoa(thumbs.FrameCount))
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// ---- Chapters of films and audiobooks ----

func (s *Server) fsChapters(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	serveChapters(w, abs)
}

func (s *Server) shareChapters(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	_, abs, ok := s.shareResolve(w, sh, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	serveChapters(w, abs)
}

func serveChapters(w http.ResponseWriter, abs string) {
	f, err := os.Open(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	info, err := chapters.Read(f, st.Size())
	if errors.Is(err, chapters.ErrNone) {
		info, err = &chapters.Info{Chapters: []chapters.Chapter{}}, nil
	}
	if err != nil {
		failErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, info)
}
