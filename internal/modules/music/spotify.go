package music

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Playlists from Spotify come from files, once: what Exportify makes of them
// (a .csv for each, or all in a .zip), or the .zip that Spotify itself sends to
// who asks for their data. Nobody has to log in to Spotify here. After that it
// is as with another server: one sees what would come, and then says so.

const (
	mostSpotify     = 64 << 20 // sent, and each file inside
	mostSpotifyAll  = 256 << 20
	mostSpotifySong = 300_000
	fromSpotify     = "Spotify"
)

var errNotSpotify = sayNo{http.StatusBadRequest, "There are no playlists in that file. Choose the .zip or .csv files from Exportify, or the .zip that Spotify sent you."}

// spotify puts together what the files say.
type spotify struct {
	songs   map[string]int // id → place in got.songs
	got     theirs
	lists   map[string]*theirList // by name
	order   []string
	room    int64
	any     bool
	entries int
}

func (l *library) bringSpotify(w http.ResponseWriter, r *http.Request) {
	user := l.User(r)
	if l.todo.Load() > 0 {
		l.Fail(w, http.StatusConflict, "The songs here are still being read. Try again when that is done.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, mostSpotify)
	in, err := r.MultipartReader()
	if err != nil {
		l.refused(w, errNotSpotify)
		return
	}
	s := &spotify{songs: map[string]int{}, lists: map[string]*theirList{}, room: mostSpotifyAll}
	for {
		p, err := in.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		var b []byte
		if err == nil {
			b, err = io.ReadAll(p)
		}
		if err == nil {
			err = s.file(p.FileName(), b)
		}
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			err = sayNo{http.StatusRequestEntityTooLarge, "That is too large. Send only the playlists."}
		}
		if err != nil {
			var no sayNo
			if !errors.As(err, &no) {
				no = errNotSpotify
			}
			l.refused(w, no)
			return
		}
	}
	if !s.any {
		l.refused(w, errNotSpotify)
		return
	}
	for i, name := range s.order {
		x := s.lists[name]
		if x.id = name; i < maxPlaylists && len(x.songs) > 0 {
			s.got.playlists = append(s.got.playlists, *x)
		}
	}
	b := &bring{server: fromSpotify, cancel: func() {}, step: "ready", got: &s.got, ended: time.Now()}
	if err := l.brings.start(user.ID, b); err != nil {
		l.Fail(w, http.StatusTooManyRequests, err.Error())
		return
	}
	l.bringState(w, r)
}

func (s *spotify) file(name string, b []byte) error {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	low := strings.ToLower(name)
	switch {
	case bytes.HasPrefix(b, []byte("PK")):
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return errNotSpotify
		}
		for _, f := range z.File {
			// Spotify's has much more in it: what one listened to, paid, asked.
			low := strings.ToLower(path.Base(f.Name))
			if f.FileInfo().IsDir() || strings.HasPrefix(low, ".") || !strings.HasSuffix(low, ".csv") && !(strings.HasSuffix(low, ".json") && (strings.HasPrefix(low, "playlist") || low == "yourlibrary.json")) {
				continue
			}
			r, err := f.Open()
			if err != nil {
				return errNotSpotify
			}
			in, err := io.ReadAll(io.LimitReader(r, min(mostSpotify, s.room)+1))
			r.Close()
			if s.room -= int64(len(in)); s.room < 0 || len(in) > mostSpotify {
				return sayNo{http.StatusRequestEntityTooLarge, "That is too large. Send only the playlists."}
			}
			if err != nil {
				return errNotSpotify
			}
			if err := s.one(path.Base(f.Name), in); err != nil {
				return err
			}
		}
		return nil
	case strings.HasSuffix(low, ".json"), strings.HasSuffix(low, ".csv"):
		return s.one(name, b)
	}
	return errNotSpotify
}

func (s *spotify) one(name string, b []byte) error {
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	if strings.HasSuffix(strings.ToLower(name), ".json") {
		return s.json(b)
	}
	return s.csv(name[:len(name)-len(".csv")], b)
}

// add puts a song in a playlist, or among the favourites if that is "".
func (s *spotify) add(list string, t theirSong) {
	if t.title == "" || s.entries >= mostSpotifySong {
		return
	}
	s.entries++
	if t.id == "" {
		t.id = strings.Join(append([]string{t.title, t.album}, t.artists...), "\n")
	}
	t.loose = true
	i, ok := s.songs[t.id]
	if !ok {
		i = len(s.got.songs)
		s.songs[t.id] = i
		s.got.songs = append(s.got.songs, t)
	}
	if list == "" {
		if t.starred == 0 {
			t.starred = time.Now().Unix()
		}
		s.got.songs[i].starred = t.starred
		return
	}
	x := s.lists[list]
	if x == nil {
		x = &theirList{name: list}
		s.lists[list] = x
		s.order = append(s.order, list)
	}
	if len(x.songs) < maxPlaylistSongs {
		x.songs = append(x.songs, t)
	}
}

// another is a name no playlist has yet: two may have the same.
func (s *spotify) another(name string) string {
	if name == "" {
		name = "Playlist"
	}
	out := name
	for n := 2; s.lists[out] != nil; n++ {
		out = name + " " + strconv.Itoa(n)
	}
	return out
}

// ---- the files Spotify itself gives ----

func (s *spotify) json(b []byte) error {
	var x struct {
		Playlists []struct {
			Name  string
			Items []struct {
				Track      *struct{ TrackName, ArtistName, AlbumName, TrackURI string }
				LocalTrack *struct{ URI string }
			}
		}
		Tracks []struct{ Artist, Album, Track, URI string }
	}
	if json.Unmarshal(b, &x) != nil {
		return errNotSpotify
	}
	s.any = s.any || x.Playlists != nil || x.Tracks != nil
	for _, p := range x.Playlists {
		name := s.another(clean(p.Name, 200))
		for _, i := range p.Items {
			switch {
			case i.Track != nil:
				s.add(name, spotifySong(i.Track.TrackURI, i.Track.TrackName, i.Track.AlbumName, i.Track.ArtistName))
			case i.LocalTrack != nil:
				s.add(name, localSong(i.LocalTrack.URI))
			}
		}
	}
	for _, t := range x.Tracks {
		s.add("", spotifySong(t.URI, t.Track, t.Album, t.Artist))
	}
	return nil
}

func spotifySong(uri, title, album string, artists ...string) theirSong {
	t := theirSong{id: uri, title: clean(title, 500), album: clean(album, 500), artists: artists}
	if strings.HasPrefix(uri, "spotify:local:") && t.title == "" {
		return localSong(uri)
	}
	return t
}

// localSong is one from someone's own computer, that Spotify only knows the
// name of: spotify:local:artist:album:title:seconds.
func localSong(uri string) theirSong {
	p := strings.Split(uri, ":")
	if len(p) != 6 || p[1] != "local" {
		return theirSong{}
	}
	for i := range p {
		if x, err := url.QueryUnescape(p[i]); err == nil {
			p[i] = x
		}
	}
	return theirSong{id: uri, title: clean(p[4], 500), album: clean(p[3], 500), artists: []string{p[2]}, seconds: atoi(p[5])}
}

// ---- those of Exportify, and others like them ----

// What each column is called, by who made the file.
var spotifyColumns = map[string][]string{
	"title":   {"track name", "title", "name", "track", "song"},
	"artist":  {"artist name(s)", "artist name", "artists", "artist"},
	"album":   {"album name", "album"},
	"ms":      {"duration (ms)", "track duration (ms)"},
	"isrc":    {"isrc"},
	"uri":     {"track uri", "spotify uri", "uri"},
	"added":   {"added at"},
	"list":    {"playlist name", "playlist"},
	"albumID": {"album uri"},
}

func (s *spotify) csv(name string, b []byte) error {
	in := csv.NewReader(bytes.NewReader(b))
	in.FieldsPerRecord, in.LazyQuotes = -1, true
	head, err := in.Read()
	if err != nil {
		return nil // an empty playlist
	}
	for i := range head {
		head[i] = strings.ToLower(strings.TrimSpace(head[i]))
	}
	at := map[string]int{}
	for k, names := range spotifyColumns {
		at[k] = -1
		for _, n := range names {
			if i := slices.Index(head, n); i >= 0 && at[k] < 0 {
				at[k] = i
			}
		}
	}
	if at["title"] < 0 || at["artist"] < 0 {
		if at["albumID"] >= 0 {
			return nil // the albums one keeps, beside the playlists
		}
		return errNotSpotify
	}
	s.any = true
	// Exportify writes the name with _ for spaces.
	name = clean(strings.TrimSpace(strings.ReplaceAll(name, "_", " ")), 200)
	if low := strings.ToLower(name); low == "liked songs" || low == "liked" {
		name = ""
	} else {
		name = s.another(name)
	}
	for {
		row, err := in.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errNotSpotify
		}
		get := func(col string) string {
			if i := at[col]; i >= 0 && i < len(row) {
				return strings.TrimSpace(row[i])
			}
			return ""
		}
		t := spotifySong(get("uri"), get("title"), get("album"), get("artist"))
		if ms := atoi(get("ms")); ms > 0 {
			t.seconds = (ms + 500) / 1000
		}
		t.isrc = strings.ToUpper(get("isrc"))
		if added, err := time.Parse(time.RFC3339, get("added")); err == nil {
			t.starred = added.Unix()
		}
		list := name
		if x := clean(get("list"), 200); x != "" {
			list = x
		}
		if list != "" {
			t.starred = 0
		}
		s.add(list, t)
	}
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// notes are what Spotify adds to a title that is the same song all the same:
// who else sings, and that it was remastered.
var notes = regexp.MustCompile(`(?i)\s*(?:[-–]\s+|[(\[])(?:(?:feat|ft|featuring|with)\b\.?\s|[^-–()\[\]]*\bremaster(?:ed)?\b).*$`)

func bare(title string) string {
	if x := strings.TrimSpace(notes.ReplaceAllString(title, "")); x != "" {
		return x
	}
	return title
}
