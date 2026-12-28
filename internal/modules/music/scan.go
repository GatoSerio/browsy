package music

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/GatoSerio/browsy/internal/module"
	"golang.org/x/text/unicode/norm"
)

// audio is what is a song, and how apps are told about it.
var audio = map[string]string{
	"mp3": "audio/mpeg", "flac": "audio/flac", "m4a": "audio/mp4", "aac": "audio/aac",
	"ogg": "audio/ogg", "oga": "audio/ogg", "opus": "audio/ogg", "wav": "audio/wav",
}

var pictures = []string{"jpg", "jpeg", "png", "webp"}

// The picture of an album, beside its songs: best name first.
var coverNames = []string{"cover", "folder", "front", "album", "albumart"}

// A song whose file is gone keeps its stars and its place in playlists this
// long, in case it comes back.
const keepMissing = 90 * 24 * time.Hour

func formatOf(p string) string { return strings.TrimPrefix(strings.ToLower(path.Ext(p)), ".") }

type folder struct {
	ID   int64  `json:"id"`
	Disk string `json:"disk"`
	Path string `json:"path"`
}

// name is what people see: the last part of its path.
func (f folder) name() string {
	if f.Path == "" {
		return f.Disk
	}
	return path.Base(f.Path)
}

func (f folder) holds(disk, p string) bool {
	return f.Disk == disk && (f.Path == "" || p == f.Path || strings.HasPrefix(p, f.Path+"/"))
}

// within is a path as seen from the folder. Other programs look after the
// same files from somewhere else, and know them by the end of their paths.
func (f folder) within(p string) string {
	if f.Path == "" {
		return p
	}
	return strings.TrimPrefix(p, f.Path+"/")
}

func inside(all []folder, disk, p string) bool {
	for _, f := range all {
		if f.holds(disk, p) {
			return true
		}
	}
	return false
}

// allFolders lists the library's folders, and remembers them.
func (l *library) allFolders(ctx context.Context) ([]folder, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, disk, path FROM music_folders ORDER BY disk, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []folder{}
	for rows.Next() {
		var f folder
		if err := rows.Scan(&f.ID, &f.Disk, &f.Path); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	l.known.Store(&out)
	return out, nil
}

type place struct{ disk, path string }

func (p place) dir() place {
	if d := path.Dir(p.path); d != "." {
		return place{p.disk, d}
	}
	return place{p.disk, ""}
}

// stamp is what tells whether a file was written to. Date and size aren't
// enough: a tagger can change a song and leave both as they were.
type stamp struct{ size, mtime, ctime, ino int64 }

func stampOf(st fs.FileInfo) stamp {
	s := stamp{size: st.Size(), mtime: st.ModTime().Unix()}
	if x, ok := st.Sys().(*syscall.Stat_t); ok {
		s.ctime, s.ino = x.Ctim.Nano(), int64(x.Ino)
	}
	return s
}

func (l *library) stamp(at place) (s stamp, err error) {
	f, err := l.Open(at.disk, at.path)
	if err != nil {
		return s, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return s, err
	}
	return stampOf(st), nil
}

// look brings the library up to date, if anything happened.
func (l *library) look(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ask.Lock()
	dirty, sweep, reread, touched := l.dirty, l.sweep, l.reread, l.folders
	l.dirty, l.sweep, l.reread, l.folders = false, false, false, map[place]bool{}
	l.busy.Store(dirty || sweep || reread) // no gap for apps that wait for it
	defer l.busy.Store(false)
	l.ask.Unlock()
	folders, err := l.allFolders(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("music: sync", "err", err)
		}
		return
	}
	now := map[string]int64{}
	for _, f := range folders {
		v := l.IndexVersion(f.Disk)
		now[f.Disk] = v
		if old, ok := l.seen[f.Disk]; !ok || old != v {
			dirty = true
		}
	}
	if len(folders) > 0 && time.Since(l.swept) > sweepEvery {
		sweep = true
	}
	if !dirty && !sweep && !reread && len(touched) == 0 {
		return
	}
	l.busy.Store(true)
	if err := l.sync(ctx, folders, touched, sweep, reread); err != nil {
		if ctx.Err() == nil {
			slog.Warn("music: sync", "err", err)
		}
		l.seen = nil // all of it again
		l.ask.Lock()
		l.sweep, l.reread = l.sweep || sweep, l.reread || reread
		for d := range touched {
			l.folders[d] = true
		}
		l.ask.Unlock()
		return
	}
	l.seen = now
	if sweep {
		l.swept = time.Now()
	}
	l.scanned.Store(time.Now().UnixMilli())
}

type known struct {
	id, folder int64
	stamp
	picture    int64
	cover, lrc string
	missing    bool
}

type job struct {
	module.File
	folder     int64
	cover, lrc string
	coverTime  int64
	old        *known
}

func (l *library) sync(ctx context.Context, folders []folder, touched map[place]bool, sweep, reread bool) error {
	found := newFinds()
	present := found.songs
	sort.Slice(folders, func(a, b int) bool { return len(folders[a].Path) < len(folders[b].Path) })
	for _, f := range folders { // a folder inside another comes after it, and wins
		files, err := l.Files(ctx, f.Disk, f.Path, found.exts())
		if err != nil {
			return err
		}
		found.add(files, f.ID)
	}
	found.pair()
	have, err := l.have(ctx)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for at, k := range have {
		if present[at] == nil && !k.missing {
			if _, err := l.DB().ExecContext(ctx, `UPDATE music_songs SET missing_since = ? WHERE id = ?`, now, k.id); err != nil {
				return err
			}
		}
	}
	var jobs []*job
	for at, j := range present {
		k, ok := have[at]
		if !ok {
			jobs = append(jobs, j)
			continue
		}
		j.old = k
		if reread || k.missing || k.size != j.Size || k.mtime != j.MTime {
			jobs = append(jobs, j)
			continue
		}
		if sweep || touched[at.dir()] {
			if s, err := l.stamp(at); err == nil && s != k.stamp {
				jobs = append(jobs, j)
				continue
			}
		}
		// What is beside it changed: no need to read the song again.
		if k.folder != j.folder || k.lrc != j.lrc || !chosen(k.cover) && (k.cover != "" || k.picture == 0) && (k.cover != j.cover || k.picture != j.coverTime) {
			if _, err := l.DB().ExecContext(ctx, `UPDATE music_songs SET folder_id = ?1, lrc = ?2,
				picture = CASE WHEN substr(cover, 1, 1) != '/' AND (cover != '' OR picture = 0) THEN ?4 ELSE picture END,
				cover = CASE WHEN substr(cover, 1, 1) != '/' AND (cover != '' OR picture = 0) THEN ?3 ELSE cover END WHERE id = ?5`, j.folder, j.lrc, j.cover, j.coverTime, k.id); err != nil {
				return err
			}
		}
	}
	// In order, so that who comes first doesn't change from run to run.
	sort.Slice(jobs, func(a, b int) bool {
		x, y := jobs[a], jobs[b]
		return x.Disk < y.Disk || (x.Disk == y.Disk && x.Path < y.Path)
	})
	l.done.Store(0)
	l.todo.Store(int64(len(jobs)))
	defer l.todo.Store(0)
	shown := time.Now()
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := l.take(ctx, j); err != nil {
			return err
		}
		l.done.Add(1)
		// A first reading can take long: covers show as it goes.
		if time.Since(shown) > picturesEvery {
			if err := l.pictures(ctx); err != nil {
				return err
			}
			shown = time.Now()
		}
	}
	return l.tidyUp(ctx)
}

// finds is what there is in some folders: the songs, and what is beside them.
type finds struct {
	songs  map[place]*job
	covers map[place]module.File
	best   map[place]int
	lyrics map[place]string
}

func newFinds() *finds {
	return &finds{map[place]*job{}, map[place]module.File{}, map[place]int{}, map[place]string{}}
}

func (*finds) exts() []string {
	exts := []string{".lrc"}
	for e := range audio {
		exts = append(exts, "."+e)
	}
	for _, e := range pictures {
		exts = append(exts, "."+e)
	}
	return exts
}

func (f *finds) add(files []module.File, folder int64) {
	for _, x := range files {
		at := place{x.Disk, x.Path}
		switch e := formatOf(x.Path); {
		case audio[e] != "":
			f.songs[at] = &job{File: x, folder: folder}
		case e == "lrc":
			f.lyrics[place{x.Disk, stemOf(x.Path)}] = x.Path
		default:
			name := strings.ToLower(stemOf(path.Base(x.Path)))
			for i, n := range coverNames {
				if d := at.dir(); name == n && (f.best[d] == 0 || i+1 < f.best[d]) {
					f.best[d], f.covers[d] = i+1, x
				}
			}
		}
	}
}

// pair gives each song what is beside it.
func (f *finds) pair() {
	for at, j := range f.songs {
		j.lrc = f.lyrics[place{at.disk, stemOf(at.path)}]
		if c, ok := f.covers[at.dir()]; ok {
			j.cover, j.coverTime = c.Path, c.MTime
		}
	}
}

func stemOf(p string) string { return strings.TrimSuffix(p, path.Ext(p)) }

func (l *library) have(ctx context.Context) (map[place]*known, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, folder_id, disk, path, size, mtime, ctime, ino, picture, cover, lrc, missing_since IS NOT NULL FROM music_songs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[place]*known{}
	for rows.Next() {
		var at place
		k := &known{}
		if err := rows.Scan(&k.id, &k.folder, &at.disk, &at.path, &k.size, &k.mtime, &k.ctime, &k.ino, &k.picture, &k.cover, &k.lrc, &k.missing); err != nil {
			return nil, err
		}
		out[at] = k
	}
	return out, rows.Err()
}

// take reads one song into the library.
func (l *library) take(ctx context.Context, j *job) error {
	at := place{j.Disk, j.Path}
	info, s, err := l.read(at)
	if errors.Is(err, errWriting) {
		// Someone is writing to it: later, when they are done.
		l.ask.Lock()
		l.folders[at.dir()] = true
		l.dirty = l.dirty || j.old == nil
		l.ask.Unlock()
		return nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil // the index will say so too
	}
	if err != nil && !errors.Is(err, mediatags.ErrNone) {
		// A disk that went away, a file nobody may read: not now.
		slog.Debug("music: not read", "disk", at.disk, "path", at.path, "err", err)
		return nil
	}
	if err != nil {
		if j.old != nil && !j.old.missing {
			// It was a song and isn't now: half written, or damaged. It keeps
			// what is known about it until someone writes to it again.
			_, err := l.DB().ExecContext(ctx, `UPDATE music_songs SET size = ?, mtime = ?, ctime = ?, ino = ? WHERE id = ?`, s.size, s.mtime, s.ctime, s.ino, j.old.id)
			return err
		}
		info = &mediatags.Info{} // named after its file
	}
	x := songOf(at.path, info)
	picture, cover := info.PictureSize, ""
	if picture == 0 {
		picture, cover = j.coverTime, j.cover
	}

	tx, err := l.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	if j.old != nil {
		id = j.old.id
	} else if id, err = l.gone(ctx, tx, at, s, x); err != nil {
		return err
	}
	fixed, chose, err := l.fixed(ctx, tx, id, info)
	if err != nil {
		return err
	}
	if fixed != info {
		own := x.match // other copies of the file, and other servers, know it by what it says
		x = songOf(at.path, fixed)
		x.match = own
	}
	if chose != "" {
		cover = "/" + chose
		picture, _ = strconv.ParseInt(chose[:12], 16, 64)
	}
	words := info.Lyrics != ""
	own, _ := json.Marshal(info.Brainz)
	info = fixed
	numbers, err := chosenNumbers(ctx, tx, id, string(own), info.Brainz)
	if err != nil {
		return err
	}
	brainz, _ := json.Marshal(numbers)
	vals := []any{j.folder, at.disk, at.path, s.size, s.mtime, s.ctime, s.ino, x.title, x.artist, x.album, x.albumArtist, x.genre, x.year,
		info.Track, info.Disc, info.Duration, info.Bitrate, info.SampleRate, info.Channels, info.Bits, info.BPM, info.ISRC, info.Compilation, x.gain,
		picture, cover, j.lrc, x.albumKey, x.match, x.find, fold(x.title), fold(x.album), fold(x.albumArtist), clean(info.ReleaseType, 100), info.TrackTotal, words, string(brainz)}
	const cols = `folder_id, disk, path, size, mtime, ctime, ino, title, artist, album, album_artist, genre, year,
		track, disc, duration, bitrate, rate, channels, bits, bpm, isrc, compilation, gain,
		picture, cover, lrc, album_key, match, find, sort_title, sort_album, sort_artist, kind, total, words, brainz`
	marks := strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",")
	if id == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO music_songs(`+cols+`) VALUES (`+marks+`) RETURNING id`, vals...).Scan(&id)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE music_songs SET missing_since = NULL, (`+cols+`) = (`+marks+`) WHERE id = ?`, append(vals, id)...)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM music_artists WHERE song_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM music_genres WHERE song_id = ?`, id); err != nil {
		return err
	}
	for ofAlbum, names := range [][]string{split(x.artist), split(x.albumArtist)} {
		for i, n := range names {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO music_artists(song_id, key, album, pos, name, sort) VALUES (?,?,?,?,?,?)`,
				id, keyOf(n), ofAlbum, i, n, fold(n)); err != nil {
				return err
			}
		}
	}
	for _, n := range split(x.genre) {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO music_genres(song_id, key, name) VALUES (?,?,?)`, id, fold(n), n); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var errWriting = errors.New("being written to")

// read reads a song's tags, and what it was like when they were read.
func (l *library) read(at place) (*mediatags.Info, stamp, error) {
	f, err := l.Open(at.disk, at.path)
	if err != nil {
		return nil, stamp{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, stamp{}, err
	}
	before := stampOf(st)
	info, rerr := mediatags.Read(f, st.Size())
	if st, err = f.Stat(); err != nil {
		return nil, stamp{}, err
	}
	if stampOf(st) != before {
		return nil, stamp{}, errWriting
	}
	return info, before, rerr
}

// gone finds a song whose file is gone and that this new file is: moved,
// renamed, or replaced with a better copy. It keeps its number, and with it
// its stars and its place in playlists.
func (l *library) gone(ctx context.Context, tx *sql.Tx, at place, s stamp, x song) (id int64, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, disk = ? AND ino = ? AND ino != 0, match, duration FROM music_songs INDEXED BY music_songs_missing
		WHERE missing_since IS NOT NULL AND ((disk = ? AND ino = ? AND ino != 0 AND size = ? AND mtime = ?) OR (match = ? AND match != ''))
		ORDER BY missing_since DESC, id LIMIT 20`, at.disk, s.ino, at.disk, s.ino, s.size, s.mtime, x.match)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var close []int64
	for rows.Next() {
		var n int64
		var same bool
		var match string
		var seconds float64
		if err := rows.Scan(&n, &same, &match, &seconds); err != nil {
			return 0, err
		}
		if same {
			return n, rows.Err()
		}
		if math.Abs(seconds-x.seconds) <= 3 {
			close = append(close, n)
		}
	}
	if len(close) > 0 {
		return close[0], rows.Err() // the one that went last
	}
	return 0, rows.Err()
}

const picturesEvery = 5 * time.Second

// tidyUp finishes a sync.
func (l *library) tidyUp(ctx context.Context) error {
	// The new place of a song can show in the index before the old one goes:
	// then it is there twice, once as new and once as gone.
	rows, err := l.DB().QueryContext(ctx, `SELECT o.id, (SELECT n.id FROM music_songs n WHERE n.missing_since IS NULL AND n.id > o.id
			AND n.added_at >= o.missing_since - 86400 AND n.added_at > o.added_at
			AND ((n.disk = o.disk AND n.ino = o.ino AND n.ino != 0 AND n.size = o.size) OR (n.match = o.match AND n.match != '' AND abs(n.duration - o.duration) <= 3))
			ORDER BY n.disk = o.disk AND n.ino = o.ino DESC, n.id LIMIT 1) AS now
		FROM music_songs o WHERE o.missing_since > unixepoch() - 86400 AND now IS NOT NULL ORDER BY o.id`)
	if err != nil {
		return err
	}
	type pair struct{ old, now int64 }
	var twice []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.old, &p.now); err != nil {
			rows.Close()
			return err
		}
		twice = append(twice, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	used := map[int64]bool{}
	for _, p := range twice {
		if used[p.now] {
			continue
		}
		used[p.now] = true
		if err := l.join(ctx, p.old, p.now); err != nil {
			return err
		}
	}
	if _, err := l.DB().ExecContext(ctx, `DELETE FROM music_songs WHERE missing_since < unixepoch() - `+strconv.Itoa(int(keepMissing/time.Second))); err != nil {
		return err
	}
	if _, err := l.DB().ExecContext(ctx, `DELETE FROM music_covers WHERE added_at < unixepoch() - 86400 AND sum NOT IN (SELECT cover FROM music_fixes)`); err != nil {
		return err
	}
	return l.pictures(ctx)
}

// pictures says which song's picture each one shows. An album's songs mostly
// have the same: apps fetch it once.
func (l *library) pictures(ctx context.Context) error {
	_, err := l.DB().ExecContext(ctx, `UPDATE music_songs AS s SET art = x.first FROM (SELECT id, CASE WHEN picture = 0 THEN 0 ELSE min(id) OVER (PARTITION BY album_key, folder_id, picture, cover) END AS first
			FROM music_songs WHERE missing_since IS NULL) AS x WHERE x.id = s.id AND s.art != x.first`)
	return err
}

// join gives the old song the new one's file, and what people did with the new one.
func (l *library) join(ctx context.Context, old, now int64) error {
	tx, err := l.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const keep = `folder_id, disk, path, size, mtime, ctime, ino, title, artist, album, album_artist, genre, year,
		track, disc, duration, bitrate, rate, channels, bits, bpm, isrc, compilation, gain,
		picture, cover, lrc, album_key, match, find, sort_title, sort_album, sort_artist, kind, total, words, brainz`
	for _, q := range []string{
		`UPDATE music_marks AS m SET plays = m.plays + n.plays, starred = coalesce(m.starred, n.starred), played = max(coalesce(m.played, 0), coalesce(n.played, 0)),
			rating = CASE WHEN n.rating > 0 THEN n.rating ELSE m.rating END
			FROM music_marks n WHERE n.song_id = ?2 AND n.user_id = m.user_id AND m.song_id = ?1`,
		`UPDATE OR IGNORE music_marks SET song_id = ?1 WHERE song_id = ?2`,
		`UPDATE music_playlist_songs SET song_id = ?1 WHERE song_id = ?2`,
		`UPDATE OR IGNORE music_bookmarks SET song_id = ?1 WHERE song_id = ?2`,
		`UPDATE OR IGNORE music_fixes SET song_id = ?1 WHERE song_id = ?2`,
		`UPDATE OR IGNORE music_brainz_ids SET song_id = ?1 WHERE song_id = ?2`,
		`DELETE FROM music_artists WHERE song_id = ?1 AND ?2`,
		`DELETE FROM music_genres WHERE song_id = ?1 AND ?2`,
		`UPDATE music_artists SET song_id = ?1 WHERE song_id = ?2`,
		`UPDATE music_genres SET song_id = ?1 WHERE song_id = ?2`,
		`CREATE TEMP TABLE IF NOT EXISTS music_joining AS SELECT * FROM music_songs WHERE 0 AND ?1 AND ?2`,
		`DELETE FROM temp.music_joining WHERE ?1 AND ?2`,
		`INSERT INTO temp.music_joining SELECT * FROM music_songs WHERE id = ?2 AND ?1`,
		`DELETE FROM music_songs WHERE id = ?2 AND ?1`,
		`UPDATE music_songs SET missing_since = NULL, (` + keep + `) = (SELECT ` + keep + ` FROM temp.music_joining) WHERE id = ?1 AND ?2`,
	} {
		if _, err := tx.ExecContext(ctx, q, old, now); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// What was put right about the old one counts for its new file.
	return l.redo(ctx, []int64{old})
}

// moved keeps up with a rename or move through Browsy, before the index does.
func (l *library) moved(fromDisk, from, toDisk, to string) {
	// Not waiting for a sync that is running: one that misses this puts it
	// right next time.
	under, args := db.Under("path", from)
	if _, err := l.DB().Exec(`UPDATE OR IGNORE music_songs SET disk = ?, path = ? || substr(path, ?) WHERE disk = ? AND missing_since IS NULL AND `+under,
		append([]any{toDisk, to, len([]rune(from)) + 1, fromDisk}, args...)...); err != nil {
		slog.Warn("music: move", "err", err)
	}
	l.changed(false, false)
}

// ---- what a song's tags say ----

type song struct {
	title, artist, album, albumArtist, genre, gain string
	year                                           int
	seconds                                        float64
	albumKey, match, find                          string
}

const (
	unknownArtist = "[Unknown artist]"
	unknownAlbum  = "[Unknown album]"
	manyArtists   = "Various Artists"
)

var (
	numbered = regexp.MustCompile(`^\d{1,3}(?:-\d{1,3})?\s*[-._ ]\s*(\D.*)$`)
	guests   = regexp.MustCompile(`(?i)\s*[(\[]?\b(?:feat|ft|featuring)\b\.?\s.*$`)
)

func clean(s string, most int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > most {
		s = string(r[:most])
	}
	return s
}

// split separates the names of a tag that holds several.
func split(s string) (out []string) {
	for _, n := range strings.Split(s, ";") {
		if n = strings.TrimSpace(n); n != "" && len(out) < 50 {
			out = append(out, n)
		}
	}
	return out
}

func songOf(p string, i *mediatags.Info) song {
	x := song{title: clean(i.Title, 500), artist: clean(i.Artist, 500), album: clean(i.Album, 500), albumArtist: clean(i.AlbumArtist, 500), genre: clean(i.Genre, 300), seconds: i.Duration}
	x.year, _ = strconv.Atoi(i.Year)
	if x.title == "" {
		x.title = clean(stemOf(path.Base(p)), 500)
		if m := numbered.FindStringSubmatch(x.title); m != nil {
			x.title = m[1]
		}
		if a, t, ok := strings.Cut(x.title, " - "); ok && x.artist == "" {
			x.artist, x.title = strings.TrimSpace(a), strings.TrimSpace(t)
		}
	}
	if x.albumArtist == "" {
		switch {
		case i.Compilation:
			x.albumArtist = manyArtists
		case x.artist != "":
			// "Ana feat. Rui" is still Ana's album, and so is "Ana; Rui".
			x.albumArtist = guests.ReplaceAllString(split(x.artist + ";")[0], "")
		}
		if x.albumArtist == "" {
			x.albumArtist = unknownArtist
		}
	}
	if x.artist == "" {
		x.artist = x.albumArtist
	}
	if t := fold(x.title); t != "" && x.artist != unknownArtist {
		x.match = fold(x.artist) + "|" + t + "|" + fold(x.album)
	}
	if x.album == "" {
		x.album = unknownAlbum
	}
	x.albumKey = keyOf(x.albumArtist + "\n" + x.album)
	x.find = fold(x.title + " " + x.artist + " " + x.album + " " + x.albumArtist)
	if i.TrackGain != nil || i.AlbumGain != nil {
		b, _ := json.Marshal(struct {
			TG *float64 `json:"trackGain,omitempty"`
			TP *float64 `json:"trackPeak,omitempty"`
			AG *float64 `json:"albumGain,omitempty"`
			AP *float64 `json:"albumPeak,omitempty"`
		}{i.TrackGain, i.TrackPeak, i.AlbumGain, i.AlbumPeak})
		x.gain = string(b)
	}
	return x
}

// fold simplifies a text, for sorting and comparing: no capitals, accents or
// signs ("Beyoncé!" is "beyonce"). A text of nothing but signs stays.
func fold(s string) string {
	var b strings.Builder
	space := false
	for _, r := range norm.NFKD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r) || r == '\'' || r == '’':
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(unicode.ToLower(r))
		default:
			space = true
		}
	}
	if b.Len() == 0 {
		return strings.ToLower(strings.TrimSpace(s))
	}
	return b.String()
}

// keyOf is a name's ID: the same for "ABBA" and "Abba", and for as long as
// the tags stay.
func keyOf(s string) string {
	parts := strings.Split(s, "\n")
	for i := range parts {
		parts[i] = fold(parts[i])
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:10])
}

func openPlain(l *library, disk, p string, most int64) ([]byte, error) {
	f, err := l.Open(disk, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, most))
}
