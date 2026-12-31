package music

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Bringing a person's favourites, stars, plays and playlists from another
// music server that speaks Subsonic (Navidrome). It is read first, in the
// background, and kept in memory; then the person sees what would come, and
// only then is anything written.

const (
	mostTheirs   = 1_000_000 // songs
	mostListed   = 1000      // songs without a match shown
	mostAnswer   = 64 << 20
	bringFor     = 2 * time.Hour    // to read it all
	bringKept    = 30 * time.Minute // and then to decide
	theirPage    = 500
	bringsAtOnce = 3
)

// theirs is what another server says of a person's music.
type theirs struct {
	songs     []theirSong
	albums    []theirName
	artists   []theirName
	playlists []theirList
}

type theirSong struct {
	id, title, album, albumID, suffix string
	artists                           []string
	seconds, track                    int
	plays, rating                     int
	played, starred                   int64
	isrc                              string
	loose                             bool // from a list that says less of it: there may be no length to go by
}

type theirName struct {
	id, name, artist string
	starred          int64
}

type theirList struct {
	id, name, comment string
	songs             []theirSong // as the server gives them, for ones not in its library list
}

// bring is one person's import, from the first question to the last.
type bring struct {
	server, user string
	cancel       context.CancelFunc

	mu      sync.Mutex
	step    string // reading, ready, failed
	read    int    // songs so far
	problem string
	got     *theirs
	ended   time.Time
}

type brings struct {
	mu sync.Mutex
	by map[int64]*bring
	// Wrong names and passwords, so that nobody can guess them from here.
	wrong *auth.Throttle
}

// of is a person's import, if there is one still worth something.
func (b *brings) of(user int64) *bring {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, x := range b.by {
		x.mu.Lock()
		old := !x.ended.IsZero() && time.Since(x.ended) > bringKept
		x.mu.Unlock()
		if old {
			delete(b.by, id)
		}
	}
	return b.by[user]
}

func (b *brings) drop(user int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if x := b.by[user]; x != nil {
		x.cancel()
		delete(b.by, user)
	}
}

var errTooMany = errors.New("other people are doing this now: try again in a while")

func (b *brings) start(user int64, x *bring) error {
	b.drop(user)
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, y := range b.by {
		y.mu.Lock()
		if y.step == "reading" {
			n++
		}
		y.mu.Unlock()
	}
	if n >= bringsAtOnce {
		return errTooMany
	}
	if b.by == nil {
		b.by = map[int64]*bring{}
	}
	b.by[user] = x
	return nil
}

// ---- asking the other server ----

// refusal is a problem to tell the person in these words.
type refusal string

func (r refusal) Error() string { return string(r) }

// serverAddress is what someone typed, as the address its methods are under.
func serverAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s) > 500 {
		return "", refusal("Give the server’s address, such as http://192.168.1.10:4533")
	}
	// As copied from the address bar of Navidrome (/app/#/album).
	p, _, _ := strings.Cut(u.Path+"/", "/app/")
	return u.Scheme + "://" + strings.ToLower(u.Host) + strings.TrimRight(p, "/"), nil
}

type asker struct {
	server, user, password string
	plain                  bool // it can't do tokens
	client                 *http.Client
}

func newAsker(server, user, password string) *asker {
	home, _ := url.Parse(server)
	return &asker{server: server, user: user, password: password, client: &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			// Only to itself, as from http to https: the login goes along.
			if len(via) >= 5 || r.URL.Hostname() != home.Hostname() || home.Scheme == "https" && r.URL.Scheme != "https" {
				return refusal("That address leads to another one. Give the address of the music server itself.")
			}
			return nil
		},
	}}
}

// list is some things, or only one of them without a list, as older servers
// answer.
type list[T any] []T

func (l *list[T]) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] != '[' {
		var one T
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		*l = list[T]{one}
		return nil
	}
	return json.Unmarshal(b, (*[]T)(l))
}

// word is a text or a number.
type word string

func (w *word) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil {
		s = strings.Trim(string(b), `"`)
	}
	if s == "null" {
		s = ""
	}
	*w = word(s)
	return nil
}
func (w word) num() int { f, _ := strconv.ParseFloat(string(w), 64); return int(min(max(f, 0), 1e9)) }

// day reads a date; one that can't be read is 0.
func (w word) day() int64 {
	t, err := time.Parse(time.RFC3339, string(w))
	if err != nil {
		if t, err = time.Parse("2006-01-02T15:04:05", strings.TrimSuffix(string(w), "Z")); err != nil {
			return 0
		}
	}
	return min(max(t.Unix(), 0), time.Now().Unix())
}

type songThere struct {
	ID, Title, Name, Album, Artist, DisplayArtist word
	AlbumID                                       word `json:"albumId"`
	Suffix                                        word
	Duration, Track, PlayCount, UserRating        word
	Played, Starred                               word
	Artists                                       list[struct{ Name word }]
}

type listThere struct {
	ID, Name, Comment, Owner word
	Entry                    list[songThere]
}

type answerThere struct {
	Status string
	Error  struct {
		Code    word
		Message word
	}
	SearchResult3 struct{ Song list[songThere] }
	AlbumList2    struct{ Album list[songThere] }
	Album         struct{ Song list[songThere] }
	Starred2      struct{ Song, Album, Artist list[songThere] }
	Playlists     struct{ Playlist list[listThere] }
	Playlist      listThere
}

func (a *asker) ask(ctx context.Context, method string, kv ...string) (*answerThere, error) {
	q := url.Values{"u": {a.user}, "v": {"1.16.1"}, "c": {"Browsy"}, "f": {"json"}}
	if a.plain {
		q.Set("p", "enc:"+hex.EncodeToString([]byte(a.password)))
	} else {
		var b [8]byte
		rand.Read(b[:])
		salt := hex.EncodeToString(b[:])
		sum := md5.Sum([]byte(a.password + salt))
		q.Set("s", salt)
		q.Set("t", hex.EncodeToString(sum[:]))
	}
	for i := 0; i < len(kv); i += 2 {
		q.Set(kv[i], kv[i+1])
	}
	r, err := http.NewRequestWithContext(ctx, "GET", a.server+"/rest/"+method+".view?"+q.Encode(), nil)
	if err != nil {
		return nil, refusal("That address can’t be used.")
	}
	r.Header.Set("User-Agent", "Browsy")
	res, err := a.client.Do(r)
	if err != nil {
		var no refusal
		if errors.As(err, &no) {
			return nil, no
		}
		// Not the error itself: the address in it holds the login.
		return nil, refusal("The server didn’t answer. Check the address, and that Browsy can reach it: inside Docker, “localhost” is Browsy itself.")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, mostAnswer+1))
	if err != nil || len(b) > mostAnswer {
		return nil, refusal("The server’s answer was cut short. Try again.")
	}
	var x struct {
		R *answerThere `json:"subsonic-response"`
	}
	if json.Unmarshal(b, &x) != nil || x.R == nil {
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
			return nil, refusal("Something in front of that server asks for a login of its own. Use its address on your home network.")
		}
		return nil, refusal("There is no Subsonic server at that address.")
	}
	if x.R.Status != "ok" {
		switch code := x.R.Error.Code.num(); {
		case code == 41 && !a.plain:
			a.plain = true
			return a.ask(ctx, method, kv...)
		case code == 40 || code == 41:
			return nil, refusal("That server refused the username or password.")
		}
		return nil, fmt.Errorf("%s: %s", method, clean(string(x.R.Error.Message), 200))
	}
	return x.R, nil
}

func (s songThere) song() theirSong {
	x := theirSong{id: string(s.ID), title: clean(string(s.Title), 500), album: clean(string(s.Album), 500), albumID: string(s.AlbumID), suffix: strings.ToLower(string(s.Suffix)),
		seconds: s.Duration.num(), track: s.Track.num(), plays: min(s.PlayCount.num(), 1e6), rating: min(s.UserRating.num(), 5), played: s.Played.day(), starred: s.Starred.day()}
	for _, a := range s.Artists {
		x.artists = append(x.artists, string(a.Name))
	}
	x.artists = append(x.artists, string(s.Artist), string(s.DisplayArtist))
	return x
}

func (s songThere) named() theirName {
	x := theirName{id: string(s.ID), name: string(s.Name), artist: string(s.Artist), starred: s.Starred.day()}
	if x.name == "" {
		x.name = string(s.Album) + string(s.Title)
	}
	return x
}

// all reads everything the person has there.
func (a *asker) all(ctx context.Context, soFar func(int)) (*theirs, error) {
	if _, err := a.ask(ctx, "ping"); err != nil {
		return nil, err
	}
	t := &theirs{}
	have := map[string]bool{}
	take := func(songs []songThere) (fresh int) {
		for _, s := range songs {
			if s.ID != "" && !have[string(s.ID)] && len(t.songs) < mostTheirs {
				have[string(s.ID)] = true
				t.songs = append(t.songs, s.song())
				fresh++
			}
		}
		soFar(len(t.songs))
		return fresh
	}
	// OpenSubsonic servers give all songs for an empty search. Elsewhere it
	// finds none, and they come album by album.
	for at := 0; ; at += theirPage {
		r, err := a.ask(ctx, "search3", "query", "", "songCount", strconv.Itoa(theirPage), "songOffset", strconv.Itoa(at), "albumCount", "0", "artistCount", "0")
		if err != nil {
			var no refusal
			if at > 0 || errors.As(err, &no) {
				return nil, err
			}
			break // it wants something to look for
		}
		if take(r.SearchResult3.Song) == 0 {
			break
		}
	}
	if len(t.songs) == 0 {
		seen := map[word]bool{}
		for at := 0; ; at += theirPage {
			r, err := a.ask(ctx, "getAlbumList2", "type", "alphabeticalByName", "size", strconv.Itoa(theirPage), "offset", strconv.Itoa(at))
			if err != nil {
				return nil, err
			}
			fresh := false
			for _, al := range r.AlbumList2.Album {
				if seen[al.ID] {
					continue
				}
				seen[al.ID], fresh = true, true
				one, err := a.ask(ctx, "getAlbum", "id", string(al.ID))
				if err != nil {
					return nil, err
				}
				take(one.Album.Song)
			}
			if !fresh {
				break
			}
		}
	}
	r, err := a.ask(ctx, "getStarred2")
	if err != nil {
		return nil, err
	}
	stars := map[string]int64{}
	for _, s := range r.Starred2.Song {
		stars[string(s.ID)] = max(s.Starred.day(), 1)
	}
	take(r.Starred2.Song)
	for i := range t.songs {
		if at := stars[t.songs[i].id]; t.songs[i].starred == 0 {
			t.songs[i].starred = at
		}
	}
	for _, x := range r.Starred2.Album {
		t.albums = append(t.albums, x.named())
	}
	for _, x := range r.Starred2.Artist {
		t.artists = append(t.artists, x.named())
	}
	if r, err = a.ask(ctx, "getPlaylists"); err != nil {
		return nil, err
	}
	for _, p := range r.Playlists.Playlist {
		if p.Owner != "" && !strings.EqualFold(string(p.Owner), a.user) {
			continue // someone else's, that everyone sees
		}
		if len(t.playlists) >= maxPlaylists {
			break
		}
		one, err := a.ask(ctx, "getPlaylist", "id", string(p.ID))
		if err != nil {
			return nil, err
		}
		x := theirList{id: string(p.ID), name: clean(string(p.Name), 200), comment: clean(string(p.Comment), 1000)}
		if x.name == "" {
			x.name = "Playlist"
		}
		for _, s := range one.Playlist.Entry {
			if len(x.songs) < maxPlaylistSongs {
				x.songs = append(x.songs, s.song())
			}
		}
		t.playlists = append(t.playlists, x)
	}
	return t, nil
}

// ---- finding the same songs here ----

type mySong struct {
	id       int64
	artists  map[string]bool
	album    string
	albumKey string
	suffix   string
	bare     string // its title without notes, as bare
	seconds  float64
	track    int
}

type finder struct {
	by     map[string][]mySong // title → songs
	isrc   map[string]int64
	albums map[string]bool  // keys
	found  map[string]int64 // what a song there was found to be; 0 if nothing
}

// withoutNote is a title without a last part in brackets: Navidrome puts
// there what the tags have as a subtitle.
func withoutNote(s string) string {
	s = strings.TrimSpace(s)
	for _, p := range [][2]string{{"(", ")"}, {"[", "]"}} {
		if i := strings.LastIndex(s, p[0]); i > 0 && strings.HasSuffix(s, p[1]) {
			return strings.TrimSpace(s[:i])
		}
	}
	return s
}

// people are the names in an artist's tag, however they were put together.
func people(names ...string) map[string]bool {
	out := map[string]bool{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n == "" {
			continue
		}
		out[fold(n)] = true
		for _, p := range strings.FieldsFunc(guests.ReplaceAllString(n, ""), func(r rune) bool { return strings.ContainsRune(";•/,&", r) }) {
			if p = fold(p); p != "" {
				out[p] = true
			}
		}
	}
	return out
}

func (c *call) finder() (*finder, error) {
	w, args := c.where("")
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id, f.title, f.artist, f.album_artist, f.album, f.album_key, f.path, f.duration, f.track, f.isrc FROM music_songs f WHERE `+w+` ORDER BY f.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	f := &finder{by: map[string][]mySong{}, isrc: map[string]int64{}, albums: map[string]bool{}, found: map[string]int64{}}
	for rows.Next() {
		var s mySong
		var title, artist, of, album, p, isrc string
		if err := rows.Scan(&s.id, &title, &artist, &of, &album, &s.albumKey, &p, &s.seconds, &s.track, &isrc); err != nil {
			return nil, err
		}
		s.artists, s.album, s.suffix = people(artist, of), fold(album), formatOf(p)
		if album == unknownAlbum {
			s.album = ""
		}
		f.albums[s.albumKey] = true
		if isrc = strings.ToUpper(isrc); isrc != "" && f.isrc[isrc] == 0 {
			f.isrc[isrc] = s.id
		}
		s.bare = fold(bare(title))
		keys := []string{fold(title)}
		for _, k := range []string{fold(withoutNote(title)), s.bare} {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
		for _, k := range keys {
			f.by[k] = append(f.by[k], s)
		}
	}
	return f, rows.Err()
}

// find is the song here that is this one there. Its title and an artist must
// be the same, and either the album or the length: a live version isn't the
// one from the studio.
func (f *finder) find(t theirSong) int64 {
	if id, ok := f.found[t.id]; ok {
		return id
	}
	who, album := people(t.artists...), fold(t.album)
	best, most := int64(0), 0
	look := func(title string, who map[string]bool, sure bool) {
		for _, s := range f.by[fold(title)] {
			same := false
			for n := range who {
				same = same || s.artists[n]
			}
			apart := math.Abs(s.seconds - float64(t.seconds))
			near := apart <= 3 && t.seconds > 0 && s.seconds > 0
			here := s.album == album && album != ""
			if !same || !near && (!here || !sure || apart > 20 && t.seconds > 0 && s.seconds > 0) {
				continue
			}
			score := 1
			for _, x := range []struct {
				yes bool
				n   int
			}{{here, 8}, {near, 4}, {t.track > 0 && s.track == t.track, 2}, {s.suffix == t.suffix, 1}} {
				if x.yes {
					score += x.n
				}
			}
			if score > most {
				best, most = s.id, score
			}
		}
	}
	if t.title != "" {
		if look(t.title, who, true); best == 0 {
			look(withoutNote(t.title), who, false)
		}
		// Without tags, a file's name is all of its title there.
		if a, title, ok := strings.Cut(t.title, " - "); ok && best == 0 {
			look(title, people(a), false)
		}
	}
	if t.loose && best == 0 {
		if best = f.isrc[t.isrc]; best == 0 {
			best = f.findBare(t, who, album)
		}
	}
	f.found[t.id] = best
	return best
}

// findBare looks past what is only a note in the title. With no length to go
// by, the title and the artist must do.
func (f *finder) findBare(t theirSong, who map[string]bool, album string) (best int64) {
	title, most := fold(bare(t.title)), 0
	for _, s := range f.by[title] {
		if s.bare != title || !slices.ContainsFunc(slices.Collect(maps.Keys(who)), func(n string) bool { return s.artists[n] }) {
			continue
		}
		apart, here := math.Abs(s.seconds-float64(t.seconds)), s.album == album && album != ""
		if t.seconds > 0 && s.seconds > 0 && apart > 3 && (!here || apart > 20) {
			continue
		}
		score := 1
		if here {
			score = 2
		}
		if score > most {
			best, most = s.id, score
		}
	}
	return best
}

// ---- what would change ----

type mark struct {
	plays, rating   int
	played, starred int64
}

type bringPlan struct {
	marks   map[int64]mark
	names   []theirName // kind in artist, key in name
	Songs   int         `json:"songs"`   // there
	Found   int         `json:"found"`   // of them, here
	Played  int         `json:"played"`  // songs with plays that come
	Plays   int         `json:"plays"`   // in all
	Starred int         `json:"starred"` // songs
	Rated   int         `json:"rated"`
	Albums  int         `json:"albums"`
	Artists int         `json:"artists"`

	Playlists []planList `json:"playlists"`
	// Songs with something to bring that aren't here.
	Missing     int           `json:"missing"`
	MissingList []missingSong `json:"missingList"`
}

type planList struct {
	Name  string `json:"name"`
	Songs int    `json:"songs"`
	Found int    `json:"found"`
	// new, update (it came from there before), same, or changed (here, since
	// it came: it is left alone).
	State  string `json:"state"`
	id     int64
	origin string
	note   string
	songs  []int64
}

type missingSong struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Plays  int    `json:"plays"`
}

func (c *call) plan(b *bring) (*bringPlan, error) {
	f, err := c.finder()
	if err != nil {
		return nil, err
	}
	t := b.got
	p := &bringPlan{marks: map[int64]mark{}, Songs: len(t.songs), Playlists: []planList{}, MissingList: []missingSong{}}
	lost := map[string]bool{}
	miss := func(s theirSong) {
		if lost[s.id] {
			return
		}
		lost[s.id] = true
		p.Missing++
		if len(p.MissingList) < mostListed {
			who := ""
			for _, a := range slices.Backward(s.artists) {
				if a != "" {
					who = a
					break
				}
			}
			p.MissingList = append(p.MissingList, missingSong{s.title, clean(who, 500), s.album, s.plays})
		}
	}
	albumHere := map[string]int64{} // their album → a song of it, here
	for _, s := range t.songs {
		id := f.find(s)
		if id != 0 {
			p.Found++
			if _, ok := albumHere[s.albumID]; !ok {
				albumHere[s.albumID] = id
			}
		}
		if s.plays == 0 && s.rating == 0 && s.starred == 0 {
			continue
		}
		if id == 0 {
			miss(s)
			continue
		}
		// Two of theirs may be one here: their plays are added up.
		m := p.marks[id]
		m.plays += s.plays
		m.rating, m.played = max(m.rating, s.rating), max(m.played, s.played)
		if s.starred > 0 && (m.starred == 0 || s.starred < m.starred) {
			m.starred = s.starred
		}
		p.marks[id] = m
	}
	for _, m := range p.marks {
		if m.plays > 0 {
			p.Played++
			p.Plays += m.plays
		}
		if m.starred > 0 {
			p.Starred++
		}
		if m.rating > 0 {
			p.Rated++
		}
	}
	for _, a := range t.albums {
		key := keyOf(a.artist + "\n" + a.name)
		if !f.albums[key] {
			key = ""
			if id := albumHere[a.id]; id != 0 {
				if err := c.DB().QueryRowContext(c.r.Context(), `SELECT album_key FROM music_songs WHERE id = ?`, id).Scan(&key); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return nil, err
				}
			}
		}
		if key != "" {
			p.names = append(p.names, theirName{artist: "al", name: key, starred: max(a.starred, 1)})
			p.Albums++
		}
	}
	for _, a := range t.artists {
		if _, _, err := c.named("ar-" + keyOf(a.name)); err == nil {
			p.names = append(p.names, theirName{artist: "ar", name: keyOf(a.name), starred: max(a.starred, 1)})
			p.Artists++
		} else if !errors.Is(err, errUnknown) {
			return nil, err
		}
	}
	for _, x := range t.playlists {
		l := planList{Name: x.name, Songs: len(x.songs), State: "new", origin: b.server + "\n" + strings.ToLower(b.user) + "\n" + x.id, note: x.comment}
		for _, s := range x.songs {
			if id := f.find(s); id != 0 {
				l.songs = append(l.songs, id)
			} else {
				miss(s)
			}
		}
		l.Found = len(l.songs)
		if err := c.cameBefore(&l); err != nil {
			return nil, err
		}
		if l.Found > 0 {
			p.Playlists = append(p.Playlists, l)
		}
	}
	slices.SortStableFunc(p.MissingList, func(a, b missingSong) int { return b.Plays - a.Plays })
	return p, nil
}

// cameBefore tells whether a playlist came from there before, or is here anyway.
func (c *call) cameBefore(l *planList) error {
	var came string
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT p.id, o.songs FROM music_playlist_origins o JOIN music_playlists p ON p.id = o.playlist_id WHERE o.origin = ? AND p.user_id = ?`, l.origin, c.user.ID).Scan(&l.id, &came)
	if err == nil {
		have, err := c.songsOf(l.id)
		switch {
		case err != nil:
			return err
		case slices.Equal(have, l.songs):
			l.State = "same"
		case came == sumOf(have):
			l.State = "update"
		default:
			l.State = "changed"
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// One made here, or by another program, with the same name and songs.
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT id FROM music_playlists WHERE user_id = ? AND name = ?`, c.user.ID, l.Name)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		have, err := c.songsOf(id)
		if err != nil {
			return err
		}
		if slices.Equal(have, l.songs) {
			l.State = "same"
			return nil
		}
	}
	return nil
}

func sumOf(songs []int64) string { return keyOf(fmt.Sprint(songs)) }

func (c *call) songsOf(playlist int64) (out []int64, err error) {
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT song_id FROM music_playlist_songs WHERE playlist_id = ? ORDER BY pos`, playlist)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// save writes the plan. Doing it again changes nothing: of two numbers of
// plays the larger stays, and a rating given here wins.
func (c *call) save(p *bringPlan) error {
	return c.change(func(tx *sql.Tx) error {
		for id, m := range p.marks {
			if _, err := tx.Exec(`INSERT INTO music_marks(user_id, song_id, starred, rating, plays, played) SELECT ?1, id, ?3, ?4, ?5, ?6 FROM music_songs WHERE id = ?2
				ON CONFLICT(user_id, song_id) DO UPDATE SET
					starred = coalesce(min(starred, excluded.starred), starred, excluded.starred),
					rating = CASE WHEN rating > 0 THEN rating ELSE excluded.rating END,
					plays = max(plays, excluded.plays),
					played = coalesce(max(played, excluded.played), played, excluded.played)`,
				c.user.ID, id, orNull(m.starred), m.rating, m.plays, orNull(m.played)); err != nil {
				return err
			}
		}
		for _, n := range p.names {
			if _, err := tx.Exec(`INSERT INTO music_name_marks(user_id, kind, key, starred) VALUES (?, ?, ?, ?)
				ON CONFLICT(user_id, kind, key) DO UPDATE SET starred = coalesce(starred, excluded.starred)`, c.user.ID, n.artist, n.name, n.starred); err != nil {
				return err
			}
		}
		var have int
		if err := tx.QueryRow(`SELECT count(*) FROM music_playlists WHERE user_id = ?`, c.user.ID).Scan(&have); err != nil {
			return err
		}
		for _, l := range p.Playlists {
			if l.State != "new" && l.State != "update" {
				continue
			}
			if l.State == "new" {
				if have++; have > maxPlaylists {
					return apiError{0, "That would be too many playlists."}
				}
				if err := tx.QueryRow(`INSERT INTO music_playlists(user_id, name, comment) VALUES (?, ?, ?) RETURNING id`, c.user.ID, l.Name, l.note).Scan(&l.id); err != nil {
					return err
				}
			}
			if err := c.setSongs(tx, l.id, l.songs); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO music_playlist_origins(playlist_id, origin, songs) VALUES (?, ?, ?)
				ON CONFLICT(playlist_id) DO UPDATE SET songs = excluded.songs`, l.id, l.origin, sumOf(l.songs)); err != nil {
				return err
			}
		}
		return nil
	})
}

func orNull(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

// ---- routes ----

func (l *library) bringServer(ctx context.Context) (address string, err error) {
	err = l.DB().QueryRowContext(ctx, `SELECT address FROM music_import`).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return address, err
}

// bringState tells how it goes, and once all is read, what would come.
func (l *library) bringState(w http.ResponseWriter, r *http.Request) {
	server, err := l.bringServer(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	o := map[string]any{"server": server, "step": ""}
	b := l.brings.of(l.User(r).ID)
	if b == nil {
		l.JSON(w, http.StatusOK, o)
		return
	}
	b.mu.Lock()
	o["step"], o["read"], o["problem"], o["from"], o["username"] = b.step, b.read, b.problem, b.server, b.user
	ready := b.step == "ready"
	b.mu.Unlock()
	if ready {
		c := &call{library: l, w: w, r: r, q: map[string][]string{}}
		if err := c.scope(); err != nil {
			l.Error(w, err)
			return
		}
		p, err := c.plan(b)
		if err != nil {
			l.Error(w, err)
			return
		}
		o["plan"] = p
	}
	l.JSON(w, http.StatusOK, o)
}

func (l *library) bringStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Server   string `json:"server"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	user := l.User(r)
	server, err := l.bringServer(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	if user.Admin {
		if server, err = serverAddress(req.Server); err != nil {
			l.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if server == "" {
		l.Fail(w, http.StatusForbidden, "An admin has to do this first, to say which server it is.")
		return
	}
	if req.Username == "" || req.Password == "" || len(req.Username)+len(req.Password) > 1000 {
		l.Fail(w, http.StatusBadRequest, "Give your username and password on that server.")
		return
	}
	if l.todo.Load() > 0 {
		l.Fail(w, http.StatusConflict, "The songs here are still being read. Try again when that is done.")
		return
	}
	tried, ok := l.brings.wrong.Begin(fmt.Sprint("by:", user.ID), "for:"+strings.ToLower(req.Username))
	if !ok {
		l.Fail(w, http.StatusTooManyRequests, "Too many tries that failed. Wait a few minutes.")
		return
	}
	a := newAsker(server, req.Username, req.Password)
	// The first question right away: most problems show there.
	soon, done := context.WithTimeout(r.Context(), 20*time.Second)
	_, err = a.ask(soon, "ping")
	done()
	tried(err != nil)
	if err != nil {
		l.Fail(w, http.StatusBadGateway, tell(err))
		return
	}
	if user.Admin {
		if _, err := l.DB().ExecContext(r.Context(), `INSERT OR REPLACE INTO music_import(one, address) VALUES (1, ?)`, server); err != nil {
			l.Error(w, err)
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), bringFor)
	b := &bring{server: server, user: req.Username, cancel: cancel, step: "reading"}
	if err := l.brings.start(user.ID, b); err != nil {
		cancel()
		l.Fail(w, http.StatusTooManyRequests, err.Error())
		return
	}
	go b.run(ctx, a)
	l.bringState(w, r)
}

func tell(err error) string {
	var no refusal
	if errors.As(err, &no) {
		return no.Error()
	}
	return "That server gave an error: " + err.Error()
}

func (b *bring) run(ctx context.Context, a *asker) {
	defer b.cancel()
	end := func(got *theirs, problem string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.got, b.problem, b.ended, b.step = got, problem, time.Now(), "ready"
		if got == nil {
			b.step = "failed"
		}
	}
	defer func() {
		if e := recover(); e != nil {
			slog.Error("music: crash bringing from another server", "err", e, "stack", string(debug.Stack()))
			end(nil, "Something went wrong here. The log says what.")
		}
	}()
	got, err := a.all(ctx, func(n int) {
		b.mu.Lock()
		b.read = n
		b.mu.Unlock()
	})
	if err != nil {
		end(nil, tell(err))
		return
	}
	end(got, "")
}

func (l *library) bringStop(w http.ResponseWriter, r *http.Request) {
	l.brings.drop(l.User(r).ID)
	l.bringState(w, r)
}

func (l *library) bringSave(w http.ResponseWriter, r *http.Request) {
	user := l.User(r)
	b := l.brings.of(user.ID)
	ready := false
	if b != nil {
		b.mu.Lock()
		ready = b.step == "ready"
		b.mu.Unlock()
	}
	if !ready {
		l.Fail(w, http.StatusConflict, "That was too long ago. Start again.")
		return
	}
	c := &call{library: l, w: w, r: r, q: map[string][]string{}}
	if err := c.scope(); err != nil {
		l.Error(w, err)
		return
	}
	p, err := c.plan(b)
	if err == nil {
		err = c.save(p)
	}
	var no apiError
	if errors.As(err, &no) {
		l.Fail(w, http.StatusBadRequest, no.Error())
		return
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "music_imported", "", "", map[string]any{"from": b.server, "plays": p.Plays, "starred": p.Starred, "playlists": len(p.Playlists)})
	l.brings.drop(user.ID)
	l.JSON(w, http.StatusOK, p)
}
