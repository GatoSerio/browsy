package music

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// Links for people without an account, to a song, an album, an artist or a
// playlist: they listen, and download. An album, artist or playlist is shown
// as it is when the link is opened, and only with the songs the one who made
// the link may still share.

const (
	mostLinked = 5000 // songs in one link
	mostPicked = 500  // songs named one by one
	// linkLasts is how long a link from an app works, if it doesn't say.
	linkLasts = 30 * 24 * time.Hour
)

type linkedSong struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Album    string `json:"album"`
	Track    int    `json:"track,omitempty"`
	Disc     int    `json:"disc,omitempty"`
	Year     int    `json:"year,omitempty"`
	Duration int    `json:"duration"`
	Size     int64  `json:"size"`
	Suffix   string `json:"suffix"`
	Cover    string `json:"cover,omitempty"` // changes when the picture does

	id          int64
	at          place
	albumArtist string
}

type linked struct {
	Kind  string       `json:"kind"` // song, songs, album, artist, playlist
	Name  string       `json:"name"`
	By    string       `json:"by,omitempty"`
	Songs []linkedSong `json:"songs"`

	key string // of the artist
}

// linked finds what an item is: a song's ID, several with commas, or an
// album's, artist's or playlist's. only is one song of it, or 0 for all.
func (c *call) linked(item string, only int64) (*linked, error) {
	l := &linked{}
	join, more, order := "", "", ""
	var args []any
	var picked []int64
	kind, key, _ := strings.Cut(item, "-")
	switch kind {
	case "al":
		l.Kind, more, args, order = "album", `f.album_key = ?`, []any{key}, inAlbum
	case "ar":
		l.Kind, l.key, more, args, order = "artist", key, `f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`, []any{key}, `f.year, f.sort_album, f.album_key, `+inAlbum
	case "pl":
		id, err := playlistID(item)
		if err != nil {
			return nil, err
		}
		if err := c.freshen(id, false); err != nil {
			return nil, err
		}
		p, err := c.playlists(`AND p.id = ?`, id)
		if err != nil {
			return nil, err
		}
		if len(p) == 0 {
			return nil, errUnknown
		}
		l.Kind, l.Name = "playlist", p[0]["name"].(string)
		join, more, args, order = `JOIN music_playlist_songs s ON s.song_id = f.id `, `s.playlist_id = ?`, []any{id}, `s.pos`
	default:
		for _, x := range strings.Split(item, ",") {
			n, err := c.songID(x)
			if err != nil {
				return nil, err
			}
			picked = append(picked, n)
			args = append(args, n)
		}
		if len(picked) > mostPicked {
			return nil, errUnknown
		}
		l.Kind = "songs"
		if len(picked) == 1 {
			l.Kind = "song"
		}
		more, order = `f.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(picked)), ",")+`)`, `f.id`
	}
	if only != 0 {
		more, args = `(`+more+`) AND f.id = ?`, append(args, only)
	}
	w, all := c.where(more, args...)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id, f.disk, f.path, f.size, f.title, f.artist, f.album, f.album_artist, f.track, f.disc, f.year, f.duration, f.art, f.picture
		FROM music_songs f `+join+`WHERE `+w+` ORDER BY `+order+` LIMIT ?`, append(all, mostLinked)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	may, _ := c.Linkable(c.r)
	there := false
	for rows.Next() {
		var s linkedSong
		var artist string
		var duration float64
		var art, picture int64
		if err := rows.Scan(&s.id, &s.at.disk, &s.at.path, &s.Size, &s.Title, &artist, &s.Album, &s.albumArtist, &s.Track, &s.Disc, &s.Year, &duration, &art, &picture); err != nil {
			return nil, err
		}
		there = true
		if !may(s.at.disk, s.at.path) {
			continue
		}
		s.ID, s.Artist, s.Suffix, s.Duration = strconv.FormatInt(s.id, 10), shown(artist), formatOf(s.at.path), int(duration+.5)
		if art > 0 {
			s.Cover = artID(art, picture)
		}
		l.Songs = append(l.Songs, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(l.Songs) == 0 {
		if there {
			return nil, module.ErrNoLink
		}
		return nil, errUnknown
	}
	if len(picked) > 1 {
		slices.SortStableFunc(l.Songs, func(a, b linkedSong) int { return slices.Index(picked, a.id) - slices.Index(picked, b.id) })
	}
	first := l.Songs[0]
	switch l.Kind {
	case "song":
		l.Name, l.By = first.Title, first.Artist
	case "songs":
		var names []string
		for _, s := range l.Songs[:min(3, len(l.Songs))] {
			names = append(names, s.Title)
		}
		l.Name = strings.Join(names, ", ")
		if len(l.Songs) > 3 {
			l.Name += "…"
		}
	case "album":
		l.Name, l.By = first.Album, shown(first.albumArtist)
	case "artist":
		if err := c.DB().QueryRowContext(c.r.Context(), `SELECT min(name) FROM music_artists WHERE key = ?`, l.key).Scan(&l.Name); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *linked) title() string {
	if l.By != "" && l.By != unknownArtist {
		return l.Name + " – " + l.By
	}
	return l.Name
}

// linkedCall is a request as the one who made the link, taking nothing else
// from who sent it.
func (l *library) linkedCall(w http.ResponseWriter, r *http.Request) (*call, error) {
	c := &call{library: l, w: w, r: r, q: url.Values{}}
	return c, c.scope()
}

// linkedName is module.Running.Linked.
func (l *library) linkedName(r *http.Request, item string) (string, error) {
	c, err := l.linkedCall(nil, r)
	if err != nil {
		return "", err
	}
	x, err := c.linked(item, 0)
	var no apiError
	if errors.As(err, &no) {
		return "", fs.ErrNotExist
	}
	if err != nil {
		return "", err
	}
	return x.title(), nil
}

func (l *library) linkRoutes(r chi.Router) {
	serve := func(f func(*call) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			c, err := l.linkedCall(w, r)
			if err == nil {
				err = f(c)
			}
			if errors.Is(err, module.ErrNoLink) || errors.Is(err, fs.ErrNotExist) {
				err = errUnknown
			}
			if err != nil {
				l.refused(w, err)
			}
		}
	}
	r.Get("/", serve((*call).linkShow))
	for path, f := range map[string]func(*call) error{"/song/{id}": (*call).linkSong, "/cover/{id}": (*call).linkCover} {
		r.Get(path, serve(f))
		r.Head(path, serve(f))
	}
	r.Get("/zip", serve((*call).linkZip))
}

func (c *call) linkShow() error {
	x, err := c.linked(c.Link(c.r), 0)
	if err == nil {
		c.w.Header().Set("Cache-Control", "no-store")
		c.JSON(c.w, http.StatusOK, x)
	}
	return err
}

// linkOne is the song a request asks for, if the link has it.
func (c *call) linkOne() (linkedSong, error) {
	id, err := c.songID(chi.URLParam(c.r, "id"))
	if err != nil {
		return linkedSong{}, err
	}
	x, err := c.linked(c.Link(c.r), id)
	if err != nil {
		return linkedSong{}, err
	}
	return x.Songs[0], nil
}

func (c *call) linkSong() error {
	s, err := c.linkOne()
	if err != nil {
		return err
	}
	if c.r.URL.Query().Get("download") == "1" {
		c.w.Header().Set("Content-Disposition", attachment(savedAs(s.Artist, s.Album, s.Title)+ext(s.at.path)))
		if c.r.Header.Get("Range") == "" && c.r.Method == http.MethodGet {
			c.LinkDownloaded(c.r)
		}
	}
	if _, err = c.whole(source{id: s.id, at: s.at}); err != nil {
		c.w.Header().Del("Content-Disposition")
	}
	return err
}

// linkCover sends the picture of one of the link's songs, or the artist's.
func (c *call) linkCover() error {
	if chi.URLParam(c.r, "id") == "artist" {
		kind, key, _ := strings.Cut(c.Link(c.r), "-")
		if kind != "ar" {
			return errUnknown
		}
		if _, err := c.linked(c.Link(c.r), 0); err != nil {
			return err
		}
		ok, err := c.photo(key)
		if err == nil && !ok {
			err = errUnknown
		}
		return err
	}
	s, err := c.linkOne()
	if err != nil {
		return err
	}
	if s.Cover == "" {
		return errUnknown
	}
	c.q = url.Values{"id": {s.Cover}, "size": {c.r.URL.Query().Get("size")}}
	_, err = c.coverArt()
	return err
}

func attachment(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

func ext(p string) string { return strings.ToLower(path.Ext(p)) }

// zipNames are the songs' names in the zip, each once: an album's by track,
// an artist's in a folder for each album, a playlist's in its order.
func (l *linked) zipNames() []string {
	discs := 0
	for _, s := range l.Songs {
		discs = max(discs, s.Disc)
	}
	seen := map[string]bool{}
	var out []string
	for i, s := range l.Songs {
		track := ""
		if s.Track > 0 {
			track = fmt.Sprintf("%02d ", s.Track)
			if discs > 1 && l.Kind == "album" {
				track = fmt.Sprintf("%d-", max(s.Disc, 1)) + track
			}
		}
		var name string
		switch l.Kind {
		case "album":
			name = track + savedAs(s.Title)
		case "artist":
			if name = track + savedAs(s.Title); savedAs(s.Album) != "" {
				name = savedAs(s.Album) + "/" + name
			}
		default:
			name = fmt.Sprintf("%0*d ", len(strconv.Itoa(len(l.Songs))), i+1) + savedAs(s.Artist, s.Title)
		}
		one := name + ext(s.at.path)
		for n := 2; seen[strings.ToLower(one)]; n++ {
			one = fmt.Sprintf("%s (%d)%s", name, n, ext(s.at.path))
		}
		seen[strings.ToLower(one)] = true
		out = append(out, one)
	}
	return out
}

func (c *call) linkZip() error {
	x, err := c.linked(c.Link(c.r), 0)
	if err != nil {
		return err
	}
	c.LinkDownloaded(c.r)
	name := savedAs(x.By, x.Name)
	if name == "" {
		name = "music"
	}
	h := c.w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", attachment(name+".zip"))
	h.Set("Cache-Control", "no-store")
	z := zip.NewWriter(c.w)
	for i, as := range x.zipNames() {
		if err := c.pack(z, name+"/"+as, x.Songs[i].at); err != nil {
			if c.r.Context().Err() == nil {
				slog.Warn("music: zip", "path", x.Songs[i].at.path, "err", err)
			}
			panic(http.ErrAbortHandler) // half a zip mustn't look like a whole one
		}
	}
	z.Close()
	return nil
}

// pack puts one song in a zip. One that went meanwhile is left out.
func (c *call) pack(z *zip.Writer, as string, at place) error {
	f, err := c.Open(at.disk, at.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	w, err := z.CreateHeader(&zip.FileHeader{Name: as, Method: zip.Store, Modified: st.ModTime()})
	if err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

// ---- for apps ----

// shareOf is a link as apps have them. Without its songs, if it leads to
// nothing now.
func (c *call) shareOf(l module.Link) (obj, error) {
	o := obj{"id": strconv.FormatInt(l.ID, 10), "url": l.URL, "description": l.Label, "username": c.user.Name, "created": l.Made.Format(time.RFC3339), "visitCount": l.Views, "entry": []obj{}}
	if !l.Ends.IsZero() {
		o["expires"] = l.Ends.Format(time.RFC3339)
	}
	if !l.Viewed.IsZero() {
		o["lastVisited"] = l.Viewed.Format(time.RFC3339)
	}
	x, err := c.linked(l.Item, 0)
	if errors.Is(err, errUnknown) || errors.Is(err, module.ErrNoLink) {
		return o, nil
	}
	if err != nil {
		return nil, err
	}
	x.Songs = x.Songs[:min(len(x.Songs), mostPicked)]
	var ids []int64
	for _, s := range x.Songs {
		ids = append(ids, s.id)
	}
	songs, err := c.songsByID(ids)
	if err != nil {
		return nil, err
	}
	entry := []obj{}
	for _, id := range ids {
		if s := songs[id]; s != nil {
			entry = append(entry, s)
		}
	}
	o["entry"] = entry
	return o, nil
}

func (c *call) shares(list []module.Link) (obj, error) {
	out := []obj{}
	for _, l := range list {
		o, err := c.shareOf(l)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return obj{"shares": obj{"share": out}}, nil
}

func (c *call) getShares() (obj, error) {
	list, err := c.Links(c.r)
	if err != nil {
		return nil, err
	}
	return c.shares(list)
}

// ends is when the app wants the link to end: ms, or 0 for never.
func (c *call) ends() (*time.Time, error) {
	s := c.q.Get("expires")
	if s == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > 0 && n <= time.Now().UnixMilli() {
		return nil, apiError{0, "that end has passed, or isn't a time"}
	}
	t := time.Time{}
	if n > 0 {
		t = time.UnixMilli(n)
	}
	return &t, nil
}

func (c *call) createShare() (obj, error) {
	ids := c.q["id"]
	if len(ids) == 0 {
		return nil, errMissing
	}
	item := ids[0]
	if len(ids) > 1 { // a link to just these songs
		var songs []string
		for _, id := range ids {
			x, err := c.linked(id, 0)
			if err != nil {
				return nil, linkRefused(err)
			}
			for _, s := range x.Songs {
				if !slices.Contains(songs, s.ID) {
					songs = append(songs, s.ID)
				}
			}
			if len(songs) > mostPicked {
				return nil, apiError{0, fmt.Sprintf("a link takes at most %d songs one by one: share the album, artist or playlist", mostPicked)}
			}
		}
		item = strings.Join(songs, ",")
	}
	ends, err := c.ends()
	if err != nil {
		return nil, err
	}
	if ends == nil {
		t := time.Now().Add(linkLasts)
		ends = &t
	}
	l, err := c.MakeLink(c.r, item, c.q.Get("description"), *ends)
	if err != nil {
		return nil, linkRefused(err)
	}
	return c.shares([]module.Link{l})
}

func (c *call) updateShare() (obj, error) {
	id, err := c.songID(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	ends, err := c.ends()
	if err != nil {
		return nil, err
	}
	var label *string
	if c.q.Has("description") {
		d := c.q.Get("description")
		label = &d
	}
	return nil, linkRefused(c.ChangeLink(c.r, id, label, ends))
}

func (c *call) deleteShare() (obj, error) {
	id, err := c.songID(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	return nil, linkRefused(c.DropLink(c.r, id))
}

// linkRefused is why a link can't be made or changed, as apps are told.
func linkRefused(err error) error {
	var no module.Refused
	switch {
	case errors.As(err, &no) || errors.Is(err, module.ErrNoLink):
		return apiError{errNotYours.code, err.Error()}
	case errors.Is(err, fs.ErrNotExist):
		return errUnknown
	}
	return err
}
