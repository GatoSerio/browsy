package music

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// Putting right what songs say about themselves. The files aren't changed:
// Browsy keeps what someone wrote, beside what the file said then. When the
// file says something else for that field later (a tagger went over it), the
// file is right again.

type fix struct {
	To  string `json:"to"`
	Was string `json:"was"`
}

// field is one that can be put right.
type field struct {
	get  func(*mediatags.Info) string
	set  func(*mediatags.Info, string)
	tidy func(string) (string, bool)
}

func text(at func(*mediatags.Info) *string, tidy func(string) (string, bool)) field {
	return field{func(i *mediatags.Info) string { return *at(i) }, func(i *mediatags.Info, v string) { *at(i) = v }, tidy}
}

func number(at func(*mediatags.Info) *int, most int) field {
	return field{func(i *mediatags.Info) string { return noZero(*at(i)) }, func(i *mediatags.Info, v string) { *at(i), _ = strconv.Atoi(v) }, whole(0, most)}
}

func noZero(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func whole(least, most int) func(string) (string, bool) {
	return func(s string) (string, bool) {
		s = strings.TrimSpace(s)
		if s == "" {
			return "", true
		}
		n, err := strconv.Atoi(s)
		if n == 0 && err == nil {
			return "", true
		}
		return strconv.Itoa(n), err == nil && n >= least && n <= most
	}
}

func line(s string) (string, bool) { return clean(s, 500), true }

// several names in one field: "A; B".
func several(s string) (string, bool) { return strings.Join(split(clean(s, 500)), "; "), true }

var fields = map[string]field{
	"title":       text(func(i *mediatags.Info) *string { return &i.Title }, line),
	"artist":      text(func(i *mediatags.Info) *string { return &i.Artist }, several),
	"album":       text(func(i *mediatags.Info) *string { return &i.Album }, line),
	"albumArtist": text(func(i *mediatags.Info) *string { return &i.AlbumArtist }, several),
	"genre":       text(func(i *mediatags.Info) *string { return &i.Genre }, several),
	"year":        text(func(i *mediatags.Info) *string { return &i.Year }, whole(1000, 9999)),
	"kind":        text(func(i *mediatags.Info) *string { return &i.ReleaseType }, func(s string) (string, bool) { return strings.ToLower(clean(s, 100)), true }),
	"track":       number(func(i *mediatags.Info) *int { return &i.Track }, 9999),
	"disc":        number(func(i *mediatags.Info) *int { return &i.Disc }, 999),
	"bpm": {func(i *mediatags.Info) string {
		if i.BPM == 0 {
			return ""
		}
		return strconv.FormatFloat(i.BPM, 'f', -1, 64)
	}, func(i *mediatags.Info, v string) { i.BPM, _ = strconv.ParseFloat(v, 64) }, func(s string) (string, bool) {
		s = strings.Replace(strings.TrimSpace(s), ",", ".", 1)
		if s == "" {
			return "", true
		}
		n, err := strconv.ParseFloat(s, 64)
		if n == 0 && err == nil {
			return "", true
		}
		return strconv.FormatFloat(n, 'f', -1, 64), err == nil && n > 0 && n < 1000
	}},
}

// chosen tells a cover someone chose from a file beside the song: no path in
// a disk starts with a slash.
func chosen(cover string) bool { return strings.HasPrefix(cover, "/") }

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func fixesOf(ctx context.Context, q querier, id int64) (map[string]fix, string, error) {
	var b, cover string
	out := map[string]fix{}
	err := q.QueryRowContext(ctx, `SELECT fields, cover FROM music_fixes WHERE song_id = ?`, id).Scan(&b, &cover)
	if errors.Is(err, sql.ErrNoRows) {
		return out, "", nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(b), &out)
	}
	return out, cover, err
}

func keepFixes(ctx context.Context, q querier, id int64, f map[string]fix, cover string) error {
	if len(f) == 0 && cover == "" {
		_, err := q.ExecContext(ctx, `DELETE FROM music_fixes WHERE song_id = ?`, id)
		return err
	}
	b, _ := json.Marshal(f)
	_, err := q.ExecContext(ctx, `INSERT INTO music_fixes(song_id, fields, cover) VALUES (?, ?, ?) ON CONFLICT(song_id) DO UPDATE SET fields = excluded.fields, cover = excluded.cover`, id, string(b), cover)
	return err
}

// fixed is info with what was put right: info itself if nothing was. A field
// the file says something new for isn't right any more, and goes.
func (l *library) fixed(ctx context.Context, tx *sql.Tx, id int64, info *mediatags.Info) (*mediatags.Info, string, error) {
	if id == 0 {
		return info, "", nil
	}
	f, cover, err := fixesOf(ctx, tx, id)
	if err != nil || len(f) == 0 {
		return info, cover, err
	}
	out, gone := *info, false
	for name, x := range f {
		if fields[name].get == nil || fields[name].get(info) != x.Was {
			delete(f, name)
			gone = true
			continue
		}
		fields[name].set(&out, x.To)
		// If the file was wrong about what it is, its MusicBrainz numbers can
		// be of something else.
		switch name {
		case "title", "artist":
			out.Brainz.Recording, out.Brainz.Track, out.Brainz.Artists = "", "", nil
		case "album":
			out.Brainz.Release, out.Brainz.ReleaseGroup, out.Brainz.Track = "", "", ""
		}
	}
	if gone {
		err = keepFixes(ctx, tx, id, f, cover)
	}
	return &out, cover, err
}

// redo reads songs into the library again now, after a change to what is
// kept about them. Those that can't be read now are when they can.
func (l *library) redo(ctx context.Context, ids []int64) error {
	dirs := map[place]*finds{}
	for _, id := range ids {
		var at place
		k := &known{id: id}
		err := l.DB().QueryRowContext(ctx, `UPDATE music_songs SET mtime = 0 WHERE id = ? AND missing_since IS NULL RETURNING folder_id, disk, path, size`, id).Scan(&k.folder, &at.disk, &at.path, &k.size)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		d := at.dir()
		if dirs[d] == nil {
			files, err := l.Files(ctx, d.disk, d.path, (*finds)(nil).exts())
			if err != nil {
				return err
			}
			files = slices.DeleteFunc(files, func(f module.File) bool { return (place{f.Disk, f.Path}).dir() != d })
			dirs[d] = newFinds()
			dirs[d].add(files, k.folder)
			dirs[d].pair()
		}
		j := dirs[d].songs[at]
		if j == nil {
			continue
		}
		j.folder, j.old = k.folder, k
		if err := l.take(ctx, j); err != nil {
			return err
		}
	}
	return l.pictures(ctx)
}

// ---- what there is to put right ----

const mostEdited = 1000

// chosenSongs are those asked for: some, or an album.
type chosenSongs struct {
	Songs []string `json:"songs"`
	Album string   `json:"album"`
}

func (c *call) read(v any) error {
	c.r.Body = http.MaxBytesReader(c.w, c.r.Body, 2<<20)
	d := json.NewDecoder(c.r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return sayNo{http.StatusBadRequest, "not understood"}
	}
	return nil
}

type editSong struct {
	ID       string            `json:"id"`
	Now      map[string]string `json:"now"`
	Fixed    map[string]string `json:"fixed"` // field → what the file says
	Cover    string            `json:"cover,omitempty"`
	OwnCover bool              `json:"ownCover"` // chosen here
	Words    bool              `json:"words"`
	Seconds  float64           `json:"seconds"`
	File     string            `json:"file"`
	Locked   bool              `json:"locked"`
	Brainz   mediatags.Brainz  `json:"brainz"` // its numbers in MusicBrainz
	album    string
	at       place
}

// named leaves out the names Browsy gives what has none.
func named(s, none string) string {
	if s == none {
		return ""
	}
	return s
}

func (c *call) editable(ids []int64, album string) ([]editSong, error) {
	more, args := `f.album_key = ?`, []any{album}
	if album == "" {
		if len(ids) == 0 {
			return nil, errUnknown
		}
		if len(ids) > mostEdited {
			return nil, sayNo{http.StatusBadRequest, fmt.Sprintf("at most %d songs at a time", mostEdited)}
		}
		more, args = `f.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, nil
		for _, id := range ids {
			args = append(args, id)
		}
	}
	w, args := c.where(more, args...)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id, f.disk, f.path, f.title, f.artist, f.album, f.album_artist, f.genre, f.year, f.track, f.disc, f.bpm, f.kind, f.duration,
		f.art, f.picture, f.cover, f.lrc != '' OR f.words, f.album_key, coalesce(x.fields, '{}'), f.brainz FROM music_songs f LEFT JOIN music_fixes x ON x.song_id = f.id WHERE `+w+` ORDER BY f.sort_album, `+inAlbum+` LIMIT ?`, append(args, mostEdited+1)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []editSong{}
	for rows.Next() {
		var s editSong
		var id, art, picture int64
		var title, artist, albumName, albumArtist, genre, kind, cover, fixes, brainz string
		var year, track, disc int
		var bpm float64
		if err := rows.Scan(&id, &s.at.disk, &s.at.path, &title, &artist, &albumName, &albumArtist, &genre, &year, &track, &disc, &bpm, &kind, &s.Seconds, &art, &picture, &cover, &s.Words, &s.album, &fixes, &brainz); err != nil {
			return nil, err
		}
		s.ID, s.File, s.OwnCover, s.Locked = strconv.FormatInt(id, 10), path.Base(s.at.path), chosen(cover), !c.CanWrite(c.r, s.at.disk, s.at.path)
		if art > 0 {
			s.Cover = artID(art, picture)
		}
		s.Now = map[string]string{"title": title, "artist": named(artist, unknownArtist), "album": named(albumName, unknownAlbum), "albumArtist": named(albumArtist, unknownArtist), "genre": genre,
			"year": noZero(year), "track": noZero(track), "disc": noZero(disc), "kind": kind, "bpm": fields["bpm"].get(&mediatags.Info{BPM: bpm})}
		json.Unmarshal([]byte(brainz), &s.Brainz)
		f := map[string]fix{}
		json.Unmarshal([]byte(fixes), &f)
		s.Fixed = map[string]string{}
		for k, x := range f {
			s.Fixed[k] = x.Was
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errUnknown
	}
	if len(out) > mostEdited {
		return nil, sayNo{http.StatusBadRequest, fmt.Sprintf("at most %d songs at a time", mostEdited)}
	}
	return out, nil
}

func (c *call) editLook() (any, error) {
	var req chosenSongs
	if err := c.read(&req); err != nil {
		return nil, err
	}
	var ids []int64
	for _, s := range req.Songs {
		n, err := c.songID(s)
		if err != nil {
			return nil, err
		}
		ids = append(ids, n)
	}
	return c.editable(ids, strings.TrimPrefix(req.Album, "al-"))
}

// ---- putting it right ----

// tidied is what someone wrote for a field, as it is kept.
func tidied(name string, v *string) (string, error) {
	f, ok := fields[name]
	if !ok || v == nil {
		return "", sayNo{http.StatusBadRequest, "no such field"}
	}
	t, ok := f.tidy(*v)
	if !ok {
		return "", sayNo{http.StatusBadRequest, map[string]string{"year": "a year has four digits", "track": "the number isn't right", "disc": "the disc isn't right", "bpm": "the speed (BPM) isn't right"}[name]}
	}
	if name == "title" && t == "" {
		return "", sayNo{http.StatusBadRequest, "a song needs a title"}
	}
	return t, nil
}

func (c *call) editSave() (any, error) {
	var req struct {
		Songs []struct {
			ID  string             `json:"id"`
			Set map[string]*string `json:"set"` // null: as the file says
			// Its numbers in MusicBrainz, if the details are from there.
			Brainz *mediatags.Brainz `json:"brainz"`
		} `json:"songs"`
		Cover *string `json:"cover"` // for them all: an offer of lookup's, "own:…", or "file"
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	var ids []int64
	sets, numbers := map[int64]map[string]*string{}, map[int64]mediatags.Brainz{}
	for _, s := range req.Songs {
		n, err := c.songID(s.ID)
		if err != nil {
			return nil, err
		}
		for name, v := range s.Set {
			if v == nil && fields[name].get != nil {
				continue
			}
			t, err := tidied(name, v)
			if err != nil {
				return nil, err
			}
			s.Set[name] = &t
		}
		if sets[n] == nil {
			ids = append(ids, n)
		}
		sets[n] = s.Set
		if s.Brainz != nil {
			numbers[n] = s.Brainz.Tidy()
		} else {
			for _, f := range []string{"title", "artist", "album"} {
				if _, ok := s.Set[f]; ok {
					numbers[n] = mediatags.Brainz{} // those chosen before can be of something else
				}
			}
		}
	}
	songs, err := c.editable(ids, "")
	if err != nil {
		return nil, err
	}
	if len(songs) != len(ids) {
		return nil, errUnknown
	}
	for _, s := range songs {
		if s.Locked {
			return nil, sayNo{http.StatusForbidden, "only people who can change the files can change their details"}
		}
	}
	var cover *string
	if req.Cover != nil {
		sum := ""
		if *req.Cover != "file" {
			if sum, err = c.coverFor(*req.Cover); err != nil {
				return nil, err
			}
		}
		cover = &sum
	}
	return c.apply(songs, func(id int64, _ func(string) string) map[string]*string { return sets[id] }, cover, numbers)
}

// apply changes songs. change gives the new fields of each, from what they
// are now (its own tags, put right). numbers are those in MusicBrainz to keep
// for some, or to forget.
func (c *call) apply(songs []editSong, change func(id int64, now func(string) string) map[string]*string, cover *string, numbers map[int64]mediatags.Brainz) (any, error) {
	c.editing.Lock()
	defer c.editing.Unlock()
	ctx := c.r.Context()
	type kept struct {
		fixes map[string]fix
		cover string
		own   mediatags.Brainz
	}
	todo, ids := map[int64]kept{}, []int64{}
	for _, s := range songs {
		id, _ := strconv.ParseInt(s.ID, 10, 64)
		info, _, err := c.library.read(s.at)
		switch {
		case errors.Is(err, mediatags.ErrNone):
			info = &mediatags.Info{}
		case errors.Is(err, errWriting):
			return nil, sayNo{http.StatusConflict, "a file is being written to now, try again in a moment"}
		case err != nil:
			return nil, err
		}
		f, had, err := fixesOf(ctx, c.DB(), id)
		if err != nil {
			return nil, err
		}
		for name, x := range f {
			if fields[name].get == nil || fields[name].get(info) != x.Was {
				delete(f, name)
			}
		}
		now := func(name string) string {
			if x, ok := f[name]; ok {
				return x.To
			}
			return fields[name].get(info)
		}
		for name, v := range change(id, now) {
			own := fields[name].get(info)
			if v == nil || *v == own {
				delete(f, name)
			} else {
				f[name] = fix{*v, own}
			}
		}
		if cover != nil {
			had = *cover
		}
		todo[id] = kept{f, had, info.Brainz}
		ids = append(ids, id)
	}
	was, err := c.keys(ctx, ids)
	if err != nil {
		return nil, err
	}
	// From here on it is done, even if the person goes away.
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer stop()
	tx, err := c.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for id, k := range todo {
		if err := keepFixes(ctx, tx, id, k.fixes, k.cover); err != nil {
			return nil, err
		}
		if x, ok := numbers[id]; ok {
			if err := keepNumbers(ctx, tx, id, x, k.own); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := c.redo(ctx, ids); err != nil {
		return nil, err
	}
	now, err := c.keys(ctx, ids)
	if err != nil {
		return nil, err
	}
	if err := c.followMarks(ctx, ids, was, now); err != nil {
		return nil, err
	}
	c.Audit(c.r, "music_edited", songs[0].at.disk, songs[0].at.path, map[string]any{"songs": len(songs)})
	albums := []string{}
	for _, id := range ids {
		if k := "al-" + now[id].album; now[id].album != "" && !slices.Contains(albums, k) {
			albums = append(albums, k)
		}
	}
	return obj{"songs": len(ids), "albums": albums}, nil
}

type songKeys struct {
	album   string
	artists []string // in order, of the song and then of the album
}

func (l *library) keys(ctx context.Context, ids []int64) (map[int64]songKeys, error) {
	out := map[int64]songKeys{}
	for _, id := range ids {
		var k songKeys
		var artists sql.NullString
		err := l.DB().QueryRowContext(ctx, `SELECT album_key, (SELECT group_concat(key) FROM (SELECT key FROM music_artists WHERE song_id = f.id ORDER BY album, pos)) FROM music_songs f WHERE id = ?`, id).Scan(&k.album, &artists)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		k.artists = strings.Split(artists.String, ",")
		out[id] = k
	}
	return out, nil
}

// followMarks: albums and artists are known by their names. When nothing is
// left under the old one, people's hearts, ratings and links go to the new.
func (l *library) followMarks(ctx context.Context, ids []int64, was, now map[int64]songKeys) error {
	done := map[string]bool{}
	move := func(kind, left, from, to string) error {
		if from == to || from == "" || to == "" || done[kind+from] {
			return nil
		}
		done[kind+from] = true
		if _, err := l.DB().ExecContext(ctx, `UPDATE OR IGNORE music_name_marks SET key = ?1 WHERE kind = ?2 AND key = ?3 AND NOT EXISTS (`+left+`)`, to, kind, from); err != nil {
			return err
		}
		var some bool
		if err := l.DB().QueryRowContext(ctx, `SELECT EXISTS (`+strings.ReplaceAll(left, "?3", "?1")+`)`, from).Scan(&some); err != nil || some {
			return err
		}
		return l.LinksFollow(ctx, kind+"-"+from, kind+"-"+to)
	}
	for _, id := range ids {
		a, b := was[id], now[id]
		if err := move("al", `SELECT 1 FROM music_songs WHERE album_key = ?3 AND missing_since IS NULL`, a.album, b.album); err != nil {
			return err
		}
		if len(a.artists) != len(b.artists) {
			continue
		}
		for i := range a.artists {
			if err := move("ar", `SELECT 1 FROM music_artists a JOIN music_songs f ON f.id = a.song_id WHERE a.key = ?3 AND f.missing_since IS NULL`, a.artists[i], b.artists[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

// ---- covers ----

const (
	coverSide  = 1200
	maxPicture = 20 << 20
)

var sumRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// keepCover keeps a picture for songs, and gives its name.
func (l *library) keepCover(ctx context.Context, b []byte) (string, error) {
	jpg, err := module.AsCover(b, coverSide, coverSide)
	if err != nil {
		return "", sayNo{http.StatusBadRequest, "that picture can't be read"}
	}
	h := sha256.Sum256(jpg)
	sum := hex.EncodeToString(h[:20])
	_, err = l.DB().ExecContext(ctx, `INSERT INTO music_covers(sum, jpeg) VALUES (?, ?) ON CONFLICT(sum) DO UPDATE SET added_at = unixepoch()`, sum, jpg)
	return sum, err
}

// coverFor is the kept picture an offer or upload stands for.
func (c *call) coverFor(id string) (string, error) {
	if sum, ok := strings.CutPrefix(id, "own:"); ok && sumRe.MatchString(sum) {
		var one int
		err := c.DB().QueryRowContext(c.r.Context(), `UPDATE music_covers SET added_at = unixepoch() WHERE sum = ? RETURNING 1`, sum).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return "", sayNo{http.StatusBadRequest, "choose the picture again"}
		}
		return sum, err
	}
	b, err := c.coverFrom(c.r.Context(), id, true)
	if err != nil {
		return "", sayNo{http.StatusBadGateway, "the cover couldn't be fetched, try again in a moment"}
	}
	return c.keepCover(c.r.Context(), b)
}

// ownCover takes a picture from the person's device. It counts once it is
// saved with the songs.
func (c *call) ownCover() (any, error) {
	if err := c.mayEdit(c.q.Get("song")); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(c.r.Body, maxPicture+1))
	if err != nil {
		return nil, sayNo{http.StatusBadRequest, "the picture didn't arrive"}
	}
	if len(b) > maxPicture {
		return nil, sayNo{http.StatusRequestEntityTooLarge, "the picture is too big: at most 20 MB"}
	}
	sum, err := c.keepCover(c.r.Context(), b)
	return obj{"id": "own:" + sum}, err
}

func (c *call) chosenCover(sum string) (obj, error) {
	var b []byte
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT jpeg FROM music_covers WHERE sum = ?`, sum).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errUnknown
	}
	if err != nil {
		return nil, err
	}
	small := 0
	switch n := c.num("size", 0, 4000); {
	case n > 0 && n <= 256:
		small = 256
	case n > 0 && n <= 600:
		small = 600
	}
	if small > 0 {
		if s, err := module.AsCover(b, small, small); err == nil {
			b = s
		}
	}
	h := c.w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("ETag", `"`+sum+"-"+strconv.Itoa(small)+`"`)
	h.Set("Cache-Control", "private, max-age=604800")
	http.ServeContent(c.w, c.r, "", time.Time{}, bytes.NewReader(b))
	return sent, nil
}

// mayEdit: the person may change this song's file.
func (c *call) mayEdit(id string) error {
	s, err := c.source(id)
	if err != nil {
		return err
	}
	if !c.CanWrite(c.r, s.at.disk, s.at.path) {
		return sayNo{http.StatusForbidden, "only people who can change the files can change their details"}
	}
	return nil
}

// ---- lyrics ----

func (c *call) lyricsGet() (any, error) {
	s, err := c.source(chi.URLParam(c.r, "id"))
	if err != nil {
		return nil, err
	}
	t, err := c.words(s)
	return obj{"text": t, "file": path.Base(s.lrc), "beside": s.lrc != ""}, err
}

// lyricsPut writes a song's lyrics to a file beside it, with its name.
func (c *call) lyricsPut() (any, error) {
	s, err := c.source(chi.URLParam(c.r, "id"))
	if err != nil {
		return nil, err
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	return c.keepWords(s, req.Text)
}

func (c *call) keepWords(s source, text string) (any, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || len(text) > maxLyrics {
		return nil, sayNo{http.StatusBadRequest, "write or paste the words first"}
	}
	to, was := stemOf(s.at.path)+".lrc", (*module.File)(nil)
	if s.lrc != "" {
		f, err := c.Open(s.at.disk, s.lrc)
		if err == nil {
			st, serr := f.Stat()
			f.Close()
			if serr != nil {
				return nil, serr
			}
			to, was = s.lrc, &module.File{Disk: s.at.disk, Path: s.lrc, Size: st.Size(), MTime: st.ModTime().Unix()}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	b := []byte(text + "\n")
	switch err := c.Save(c.r, s.at.disk, to, was, bytes.NewReader(b), int64(len(b))); {
	case errors.Is(err, fs.ErrPermission):
		return nil, sayNo{http.StatusForbidden, "you may not write in this song's folder"}
	case errors.Is(err, fs.ErrExist), errors.Is(err, module.ErrChanged):
		return nil, sayNo{http.StatusConflict, "the file with the lyrics changed meanwhile, try again"}
	case errors.Is(err, module.ErrNoVersion):
		return nil, sayNo{http.StatusConflict, "the lyrics that are there couldn't be kept, so nothing was changed"}
	case err != nil:
		return nil, err
	}
	if _, err := c.DB().ExecContext(c.r.Context(), `UPDATE music_songs SET lrc = ? WHERE id = ?`, to, s.id); err != nil {
		return nil, err
	}
	c.Audit(c.r, "music_lyrics", s.at.disk, to, nil)
	return obj{"text": text, "file": path.Base(to), "beside": true}, nil
}
