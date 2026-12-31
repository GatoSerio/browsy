package music

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/GatoSerio/browsy/internal/module"
)

// Details, covers and lyrics from places on the internet that know music.
// Only when someone presses a button, and only the words they search for are
// sent. None of them needs a key. The web app never contacts them itself:
// covers come through here.

// LookAt is where it asks. Gap is the rest between two questions to
// MusicBrainz, which wants no more than one a second.
type LookAt struct {
	Brainz, Covers, Deezer, DeezerImages, Lyrics string
	Gap                                          time.Duration
}

var lookAt atomic.Pointer[LookAt]

func init() {
	LookupAt(LookAt{Brainz: "https://musicbrainz.org", Covers: "https://coverartarchive.org", Deezer: "https://api.deezer.com",
		DeezerImages: "https://cdn-images.dzcdn.net", Lyrics: "https://lrclib.net", Gap: 1100 * time.Millisecond})
}

// LookupAt changes that, for tests, and gives what it was.
func LookupAt(a LookAt) (old LookAt) {
	if o := lookAt.Swap(&a); o != nil {
		old = *o
	}
	return old
}

type lookupPlace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	For  string `json:"for"`
	On   bool   `json:"on"`
}

var lookupPlaces = []lookupPlace{
	{ID: "musicbrainz", Name: "MusicBrainz", For: "details and covers"},
	{ID: "deezer", Name: "Deezer", For: "details and covers"},
	{ID: "lrclib", Name: "LRCLIB", For: "lyrics"},
	{ID: "listenbrainz", Name: "ListenBrainz", For: "playlists"}, // off until an admin turns it on
}

func (l *library) placesNow(ctx context.Context) ([]lookupPlace, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id FROM music_places_off`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	off := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		off[id] = true
	}
	out := slices.Clone(lookupPlaces)
	for i := range out {
		out[i].On = !off[out[i].ID]
	}
	return out, rows.Err()
}

func (l *library) placesGet(w http.ResponseWriter, r *http.Request) {
	p, err := l.placesNow(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, p)
}

func (l *library) placesPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	if !slices.ContainsFunc(lookupPlaces, func(p lookupPlace) bool { return p.ID == req.ID }) {
		l.Fail(w, http.StatusBadRequest, "no such place")
		return
	}
	q := `INSERT OR IGNORE INTO music_places_off(id) VALUES (?)`
	if req.On {
		q = `DELETE FROM music_places_off WHERE id = ?`
	}
	if _, err := l.DB().ExecContext(r.Context(), q, req.ID); err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "music_lookup_place", "", "", map[string]any{"place": req.ID, "on": req.On})
	l.placesGet(w, r)
}

// lookupPlaces tells the web app who is asked, and whether the person has
// anything to put right.
func (c *call) lookupPlaces() (any, error) {
	p, err := c.placesNow(c.r.Context())
	if err != nil {
		return nil, err
	}
	edits, err := c.editsAny()
	return obj{"places": p, "edits": edits, "admin": c.admin}, err
}

// ---- asking ----

var (
	errAsked  = errors.New("too many questions for now")
	errAway   = errors.New("refused a redirect")
	errNoSuch = errors.New("not there")
)

const (
	maxAnswer = 4 << 20
	maxImage  = 20 << 20
)

// lookupHost: covers are handed on to the Internet Archive's own servers,
// and nothing goes anywhere else.
func lookupHost(u *url.URL) bool {
	for _, d := range []string{"musicbrainz.org", "coverartarchive.org", "archive.org", "deezer.com", "dzcdn.net", "lrclib.net"} {
		if u.Scheme == "https" && (u.Host == d || strings.HasSuffix(u.Host, "."+d)) {
			return true
		}
	}
	at := lookAt.Load() // where tests have theirs
	return u.Scheme+"://"+u.Host == at.Covers
}

var lookupClient = &http.Client{
	Timeout: 25 * time.Second,
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !lookupHost(r.URL) {
			return errAway
		}
		return nil
	},
}

func (l *library) fetch(ctx context.Context, address string, limit int64) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "Browsy (self-hosted file server)")
	if _, contact, _, err := l.aboutSet(ctx); err == nil && contact != "" {
		r.Header.Set("User-Agent", "Browsy (self-hosted file server; "+contact+")")
	}
	res, err := lookupClient.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return nil, errAsked
	case http.StatusNotFound:
		return nil, errNoSuch
	default:
		return nil, fmt.Errorf("%s answered %d", res.Request.URL.Host, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("the answer is too big")
	}
	return b, err
}

func (l *library) askJSON(ctx context.Context, address string, v any) error {
	b, err := l.fetch(ctx, address, maxAnswer)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// brainzTurn keeps the questions to MusicBrainz apart, for everyone here.
var brainzTurn = struct {
	sync.Mutex
	next time.Time
}{}

// brainz asks MusicBrainz. It is often too busy for a moment, and says so:
// then it is asked again.
func (l *library) brainzAsk(ctx context.Context, p string, q url.Values, v any) error {
	q.Set("fmt", "json")
	for try := 1; ; try++ {
		gap := lookAt.Load().Gap
		brainzTurn.Lock()
		wait := time.Until(brainzTurn.next)
		brainzTurn.next = time.Now().Add(max(wait, 0) + gap)
		brainzTurn.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		err := l.askJSON(ctx, lookAt.Load().Brainz+"/ws/2/"+p+"?"+q.Encode(), v)
		if !errors.Is(err, errAsked) || try == 9 {
			return err
		}
	}
}

type offerTrack struct {
	Disc    int               `json:"disc"`
	Track   int               `json:"track"`
	Title   string            `json:"title"`
	Artist  string            `json:"artist"`
	Seconds float64           `json:"seconds,omitempty"`
	Brainz  *mediatags.Brainz `json:"brainz,omitempty"`
}

// offer is an album, or a song, as a place describes it.
type offer struct {
	ID          string            `json:"id"` // for lookupMore
	Source      string            `json:"source"`
	Title       string            `json:"title,omitempty"` // of a song
	Artist      string            `json:"artist,omitempty"`
	Album       string            `json:"album"`
	AlbumArtist string            `json:"albumArtist"`
	Year        string            `json:"year,omitempty"`
	Genre       string            `json:"genre,omitempty"`
	Kind        string            `json:"kind,omitempty"`
	Track       string            `json:"track,omitempty"`
	Disc        string            `json:"disc,omitempty"`
	Cover       string            `json:"cover,omitempty"`   // for coverFrom
	Edition     string            `json:"edition,omitempty"` // "CD, PT, 1987, Polydor"
	Songs       int               `json:"songs,omitempty"`
	Seconds     float64           `json:"seconds,omitempty"`
	Tracks      []offerTrack      `json:"tracks,omitempty"`
	Brainz      *mediatags.Brainz `json:"brainz,omitempty"` // of the song, or of the album alone
}

type unanswered struct {
	Source string `json:"source"`
	Busy   bool   `json:"busy"`
}

type askPlace func(ctx context.Context, q lookupQuery) ([]offer, error)

type lookupQuery struct {
	Song    string  `json:"song"` // one of those being edited
	Title   string  `json:"title"`
	Artist  string  `json:"artist"`
	Album   string  `json:"album"`
	Songs   int     `json:"songs"`
	Seconds float64 `json:"seconds"`
}

func (q *lookupQuery) tidy() {
	q.Title, q.Artist, q.Album = clean(q.Title, 200), clean(q.Artist, 200), clean(q.Album, 200)
	if n := split(q.Artist); len(n) > 0 {
		q.Artist = n[0]
	}
}

func (c *call) lookupAsks(title bool) (q lookupQuery, done func(), err error) {
	if err = c.read(&q); err != nil {
		return q, nil, err
	}
	if err = c.mayEdit(q.Song); err != nil {
		return q, nil, err
	}
	q.tidy()
	if title && fold(q.Title) == "" {
		return q, nil, sayNo{http.StatusBadRequest, "type the song's title"}
	}
	if !title && fold(q.Album+q.Artist) == "" {
		return q, nil, sayNo{http.StatusBadRequest, "type an album or an artist"}
	}
	done, err = c.asking()
	return q, done, err
}

// asking keeps a few questions going at a time.
func (c *call) asking() (done func(), err error) {
	ctx, stop := context.WithTimeout(c.r.Context(), 20*time.Second)
	defer stop()
	if done, err = c.asks.Take(ctx, c.user.ID); err != nil && c.r.Context().Err() == nil {
		err = sayNo{http.StatusServiceUnavailable, "too many people are searching, try again in a moment"}
	}
	return done, err
}

// placeOn tells whether an admin lets this place be asked.
func (l *library) placeOn(ctx context.Context, id string) (bool, error) {
	places, err := l.placesNow(ctx)
	return slices.ContainsFunc(places, func(p lookupPlace) bool { return p.ID == id && p.On }), err
}

var errOff = sayNo{http.StatusForbidden, "an admin has turned this place off"}

// askAll asks the places that are on, at the same time.
func (c *call) askAll(q lookupQuery, by map[string]askPlace) (all []offer, failed []unanswered, err error) {
	places, err := c.placesNow(c.r.Context())
	if err != nil {
		return nil, nil, err
	}
	ctx, stop := context.WithTimeout(c.r.Context(), 40*time.Second)
	defer stop()
	got := make([][]offer, len(places))
	errs := make([]error, len(places))
	var wg sync.WaitGroup
	for i, p := range places {
		if ask := by[p.ID]; ask != nil && p.On {
			wg.Go(func() { got[i], errs[i] = ask(ctx, q) })
		}
	}
	wg.Wait()
	all, failed = []offer{}, []unanswered{}
	for i, p := range places {
		if errs[i] != nil {
			if c.r.Context().Err() == nil {
				lookupProblem(p.Name, errs[i])
			}
			failed = append(failed, unanswered{p.Name, errors.Is(errs[i], errAsked)})
		}
		for _, o := range got[i] {
			o.Source = p.Name
			o.tidy()
			all = append(all, o)
		}
	}
	return all, failed, nil
}

func lookupProblem(name string, err error) {
	var at *url.Error // which has what was searched for in it
	if errors.As(err, &at) {
		err = at.Err
	}
	slog.Warn("music: look up", "place", name, "err", err)
}

func (o *offer) tidy() {
	o.Title, o.Artist, o.Album, o.AlbumArtist = clean(o.Title, 500), clean(o.Artist, 500), clean(o.Album, 500), clean(o.AlbumArtist, 500)
	o.Genre, o.Kind, o.Edition = clean(o.Genre, 300), clean(o.Kind, 100), clean(o.Edition, 200)
	if len(o.Year) >= 4 && regexp.MustCompile(`^[12]\d{3}`).MatchString(o.Year) {
		o.Year = o.Year[:4]
	} else {
		o.Year = ""
	}
	if len(o.Tracks) > 2000 {
		o.Tracks = o.Tracks[:2000]
	}
	for i := range o.Tracks {
		o.Tracks[i].Title, o.Tracks[i].Artist = clean(o.Tracks[i].Title, 500), clean(o.Tracks[i].Artist, 500)
	}
}

// likely puts first those most like what is looked for.
func likely(all []offer, score func(offer) int) []offer {
	slices.SortStableFunc(all, func(a, b offer) int { return score(b) - score(a) })
	return all[:min(len(all), 30)]
}

func alike(a, b string, points int) int {
	switch x, y := common(a), common(b); {
	case x == "" || y == "":
		return 0
	case x == y:
		return points
	case strings.Contains(x, y) || strings.Contains(y, x):
		return points / 2
	}
	return 0
}

func (c *call) lookupAlbums() (any, error) {
	q, done, err := c.lookupAsks(false)
	if err != nil {
		return nil, err
	}
	defer done()
	all, failed, err := c.albumOffers(q)
	return obj{"results": all, "failed": failed}, err
}

func (c *call) albumOffers(q lookupQuery) ([]offer, []unanswered, error) {
	all, failed, err := c.askAll(q, map[string]askPlace{"musicbrainz": c.brainzAlbums, "deezer": c.deezerAlbums})
	return likely(all, func(o offer) int {
		n := alike(o.Album, q.Album, 6) + alike(o.AlbumArtist, q.Artist, 6)
		if q.Songs > 0 && o.Songs == q.Songs {
			n += 3
		}
		return n
	}), failed, err
}

func (c *call) lookupSongs() (any, error) {
	q, done, err := c.lookupAsks(true)
	if err != nil {
		return nil, err
	}
	defer done()
	all, failed, err := c.askAll(q, map[string]askPlace{"musicbrainz": c.brainzSongs, "deezer": c.deezerSongs})
	if err != nil {
		return nil, err
	}
	return obj{"results": likely(all, func(o offer) int {
		n := alike(o.Title, q.Title, 6) + alike(o.Artist, q.Artist, 6) + alike(o.Album, q.Album, 4)
		if o.Kind == "album" {
			n++
		}
		if q.Seconds > 0 && o.Seconds > 0 && math.Abs(q.Seconds-o.Seconds) < 5 {
			n += 3
		}
		return n
	}), "failed": failed}, nil
}

// lookupMore is the rest of an offer: an album's songs, genre and year.
func (c *call) lookupMore() (any, error) {
	if err := c.mayEdit(c.q.Get("song")); err != nil {
		return nil, err
	}
	return c.moreOf(c.q.Get("id"))
}

func (c *call) moreOf(offered string) (any, error) {
	src, id, _ := strings.Cut(offered, ":")
	place := "deezer"
	if src == "mb" {
		place = "musicbrainz"
	}
	if on, err := c.placeOn(c.r.Context(), place); err != nil || !on {
		return nil, cmp.Or(err, error(errOff))
	}
	done, err := c.asking()
	if err != nil {
		return nil, err
	}
	defer done()
	ctx, stop := context.WithTimeout(c.r.Context(), 40*time.Second)
	defer stop()
	var o offer
	name := "MusicBrainz"
	switch {
	case src == "mb" && mbidRe.MatchString(id):
		o, err = c.brainzAlbum(ctx, id)
	case src == "dz" && digitsRe.MatchString(id):
		name = "Deezer"
		o, err = c.deezerAlbum(ctx, id)
	case src == "dt" && digitsRe.MatchString(id):
		name = "Deezer"
		o, err = c.deezerSong(ctx, id)
	default:
		return nil, errUnknown
	}
	if err != nil {
		if c.r.Context().Err() == nil {
			lookupProblem(name, err)
		}
		return nil, sayNo{http.StatusBadGateway, name + " didn't give the rest, try again in a moment"}
	}
	o.Source = name
	o.tidy()
	return o, nil
}

// ---- MusicBrainz ----

var (
	mbidRe   = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	digitsRe = regexp.MustCompile(`^\d{1,15}$`)
	md5Re    = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type mbCredit []struct {
	Name   string
	Artist struct{ ID string }
}

func (c mbCredit) numbers() (out []string) {
	for _, a := range c {
		out = append(out, a.Artist.ID)
	}
	return out
}

func (c mbCredit) String() string {
	names := []string{}
	for _, a := range c {
		names = append(names, strings.ReplaceAll(a.Name, ";", ","))
	}
	return strings.Join(names, "; ")
}

type mbGenres []struct {
	Name  string
	Count int
}

// String is the ones most people chose, as titles.
func (g mbGenres) String() string {
	g = slices.Clone(g)
	slices.SortStableFunc(g, func(a, b struct {
		Name  string
		Count int
	}) int {
		return b.Count - a.Count
	})
	out := []string{}
	for _, x := range g[:min(len(g), 3)] {
		words := strings.Fields(x.Name)
		for i, w := range words {
			r := []rune(w)
			words[i] = strings.ToUpper(string(r[:1])) + string(r[1:])
		}
		out = append(out, strings.Join(words, " "))
	}
	return strings.Join(out, "; ")
}

type mbRelease struct {
	ID, Title, Date, Country string
	Credit                   mbCredit `json:"artist-credit"`
	Group                    struct {
		ID     string
		First  string   `json:"first-release-date"`
		Type   string   `json:"primary-type"`
		Others []string `json:"secondary-types"`
		Genres mbGenres
	} `json:"release-group"`
	Genres mbGenres
	Labels []struct {
		Label struct{ Name string }
	} `json:"label-info"`
	Media []struct {
		Position int
		Format   string
		Count    int `json:"track-count"`
		Tracks   []mbTrack
		Track    []struct { // in a search: the one found
			ID, Number, Title string
		}
	}
}

type mbTrack struct {
	ID        string
	Recording struct{ ID string }
	Position  int
	Title     string
	Length    float64
	Credit    mbCredit `json:"artist-credit"`
}

func (r mbRelease) offer() offer {
	o := offer{ID: "mb:" + r.ID, Album: r.Title, AlbumArtist: r.Credit.String(), Year: cmp.Or(r.Group.First, r.Date), Genre: cmp.Or(r.Genres.String(), r.Group.Genres.String()),
		Kind: strings.ToLower(strings.Join(append([]string{r.Group.Type}, r.Group.Others...), "; "))}
	o.Kind = strings.Trim(o.Kind, "; ")
	b := mediatags.Brainz{Release: r.ID, ReleaseGroup: r.Group.ID}.Tidy()
	o.Brainz = &b
	if mbidRe.MatchString(r.ID) && mbidRe.MatchString(r.Group.ID) {
		o.Cover = "mb:" + r.ID + "/" + r.Group.ID
	}
	var about []string
	for _, m := range r.Media {
		o.Songs += m.Count
		if m.Format != "" && !slices.Contains(about, m.Format) {
			about = append(about, m.Format)
		}
	}
	about = append(about, r.Country, r.Date)
	if len(r.Labels) > 0 {
		about = append(about, r.Labels[0].Label.Name)
	}
	o.Edition = strings.Join(slices.DeleteFunc(about, func(s string) bool { return s == "" }), ", ")
	return o
}

// quoted is words for a search as they are, not as its language.
func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, ` `, `"`, ` `).Replace(s) + `"`
}

// mbSearch asks for the exact words, and if nothing has them, for some.
func (l *library) mbSearch(ctx context.Context, what string, terms [][2]string, v any, some func() bool) error {
	for _, exact := range []bool{true, false} {
		var q []string
		for _, t := range terms {
			switch {
			case t[1] == "":
			case exact:
				q = append(q, t[0]+":"+quoted(t[1]))
			default:
				q = append(q, t[0]+":("+fold(t[1])+")")
			}
		}
		if err := l.brainzAsk(ctx, what, url.Values{"query": {strings.Join(q, " AND ")}, "limit": {"15"}}, v); err != nil || some() {
			return err
		}
	}
	return nil
}

func (c *call) brainzAlbums(ctx context.Context, q lookupQuery) ([]offer, error) {
	var a struct{ Releases []mbRelease }
	err := c.mbSearch(ctx, "release", [][2]string{{"release", q.Album}, {"artist", q.Artist}}, &a, func() bool { return len(a.Releases) > 0 })
	out := []offer{}
	for _, r := range a.Releases {
		out = append(out, r.offer())
	}
	return out, err
}

func (c *call) brainzAlbum(ctx context.Context, id string) (offer, error) {
	var r mbRelease
	if err := c.brainzAsk(ctx, "release/"+id, url.Values{"inc": {"recordings artist-credits release-groups genres labels"}}, &r); err != nil {
		return offer{}, err
	}
	o := r.offer()
	for _, m := range r.Media {
		for _, t := range m.Tracks {
			by := t.Credit
			if len(by) == 0 {
				by = r.Credit
			}
			b := mediatags.Brainz{Recording: t.Recording.ID, Track: t.ID, Release: r.ID, ReleaseGroup: r.Group.ID, Artists: by.numbers()}.Tidy()
			o.Tracks = append(o.Tracks, offerTrack{m.Position, t.Position, t.Title, t.Credit.String(), t.Length / 1000, &b})
		}
	}
	return o, nil
}

func (c *call) brainzSongs(ctx context.Context, q lookupQuery) ([]offer, error) {
	var a struct {
		Recordings []struct {
			ID, Title string
			Length    float64
			First     string   `json:"first-release-date"`
			Credit    mbCredit `json:"artist-credit"`
			Releases  []mbRelease
		}
	}
	err := c.mbSearch(ctx, "recording", [][2]string{{"recording", q.Title}, {"artist", q.Artist}}, &a, func() bool { return len(a.Recordings) > 0 })
	out := []offer{}
	for _, r := range a.Recordings {
		// Each is on several albums: the one that is named, else the first
		// album of their own.
		best, points := mbRelease{}, -1
		for _, x := range r.Releases {
			n := alike(x.Title, q.Album, 8)
			if x.Group.Type == "Album" && len(x.Group.Others) == 0 {
				n += 2
			}
			if len(x.Credit) == 0 || x.Credit.String() == r.Credit.String() {
				n++
			}
			if n > points || n == points && x.Date != "" && (best.Date == "" || x.Date < best.Date) {
				best, points = x, n
			}
		}
		o := best.offer()
		o.Title, o.Artist, o.Seconds, o.Songs = r.Title, r.Credit.String(), r.Length/1000, 0
		o.AlbumArtist = cmp.Or(o.AlbumArtist, o.Artist)
		if best.ID == "" {
			o.ID, o.Edition = "", ""
		}
		if o.Year == "" || r.First != "" && r.First[:min(4, len(r.First))] < o.Year[:min(4, len(o.Year))] && best.Group.Type != "Album" {
			o.Year = cmp.Or(o.Year, r.First)
		}
		o.Brainz.Recording, o.Brainz.Artists = r.ID, r.Credit.numbers()
		if len(best.Media) > 0 && len(best.Media[0].Track) > 0 {
			o.Brainz.Track = best.Media[0].Track[0].ID
			o.Disc = noZero(best.Media[0].Position)
			if n, err := strconv.Atoi(best.Media[0].Track[0].Number); err == nil {
				o.Track = noZero(n)
			}
		}
		*o.Brainz = o.Brainz.Tidy()
		out = append(out, o)
	}
	return out, err
}

// ---- Deezer ----

type dzAlbum struct {
	ID       int64
	Title    string
	Released string `json:"release_date"`
	Songs    int    `json:"nb_tracks"`
	Kind     string `json:"record_type"`
	Image    string `json:"md5_image"`
	Label    string
	Artist   struct{ Name string }
	Genres   struct{ Data []struct{ Name string } }
}

type dzTrack struct {
	ID           int64
	Title        string
	Duration     float64
	Position     int    `json:"track_position"`
	Disc         int    `json:"disk_number"`
	Released     string `json:"release_date"`
	Artist       struct{ Name string }
	Album        dzAlbum
	Contributors []struct{ Name string }
}

// deezer asks Deezer, which says no with an answer like the others.
func (l *library) deezer(ctx context.Context, p string, q url.Values, v any) error {
	b, err := l.fetch(ctx, lookAt.Load().Deezer+"/"+p+"?"+q.Encode(), maxAnswer)
	if err != nil {
		return err
	}
	var no struct {
		Error struct {
			Code int
			Type string
		}
	}
	if json.Unmarshal(b, &no) == nil && no.Error.Type != "" {
		if no.Error.Code == 4 {
			return errAsked
		}
		return errors.New("api.deezer.com said " + clean(no.Error.Type, 50))
	}
	return json.Unmarshal(b, v)
}

func (a dzAlbum) offer() offer {
	o := offer{ID: "dz:" + strconv.FormatInt(a.ID, 10), Album: a.Title, AlbumArtist: a.Artist.Name, Year: a.Released, Songs: a.Songs, Kind: map[string]string{"compile": "album; compilation"}[a.Kind], Edition: a.Label}
	o.Kind = cmp.Or(o.Kind, a.Kind)
	if md5Re.MatchString(a.Image) {
		o.Cover = "dz:" + a.Image
	}
	var g []string
	for _, x := range a.Genres.Data {
		g = append(g, x.Name)
	}
	o.Genre = strings.Join(g, "; ")
	return o
}

func (l *library) dzSearch(ctx context.Context, what string, terms [][2]string, v any, some func() bool) error {
	for _, exact := range []bool{true, false} {
		var q []string
		for _, t := range terms {
			switch {
			case t[1] == "":
			case exact:
				q = append(q, t[0]+":"+quoted(t[1]))
			default:
				q = append(q, fold(t[1]))
			}
		}
		if err := l.deezer(ctx, "search/"+what, url.Values{"q": {strings.Join(q, " ")}, "limit": {"15"}}, v); err != nil || some() {
			return err
		}
	}
	return nil
}

func (c *call) deezerAlbums(ctx context.Context, q lookupQuery) ([]offer, error) {
	var a struct{ Data []dzAlbum }
	err := c.dzSearch(ctx, "album", [][2]string{{"artist", q.Artist}, {"album", q.Album}}, &a, func() bool { return len(a.Data) > 0 })
	out := []offer{}
	for _, x := range a.Data {
		out = append(out, x.offer())
	}
	return out, err
}

func (c *call) deezerAlbum(ctx context.Context, id string) (offer, error) {
	var a dzAlbum
	if err := c.deezer(ctx, "album/"+id, url.Values{}, &a); err != nil {
		return offer{}, err
	}
	var t struct{ Data []dzTrack }
	if err := c.deezer(ctx, "album/"+id+"/tracks", url.Values{"limit": {"500"}}, &t); err != nil {
		return offer{}, err
	}
	o := a.offer()
	for _, x := range t.Data {
		o.Tracks = append(o.Tracks, offerTrack{x.Disc, x.Position, x.Title, x.Artist.Name, x.Duration, nil})
	}
	return o, nil
}

func (t dzTrack) offer() offer {
	o := t.Album.offer()
	names := []string{}
	for _, x := range t.Contributors {
		names = append(names, x.Name)
	}
	o.ID, o.Title, o.Artist, o.Seconds = "dt:"+strconv.FormatInt(t.ID, 10), t.Title, cmp.Or(strings.Join(names, "; "), t.Artist.Name), t.Duration
	o.AlbumArtist, o.Year, o.Track, o.Disc = cmp.Or(o.AlbumArtist, t.Artist.Name), cmp.Or(o.Year, t.Released), noZero(t.Position), noZero(t.Disc)
	return o
}

func (c *call) deezerSongs(ctx context.Context, q lookupQuery) ([]offer, error) {
	var a struct{ Data []dzTrack }
	err := c.dzSearch(ctx, "track", [][2]string{{"artist", q.Artist}, {"track", q.Title}}, &a, func() bool { return len(a.Data) > 0 })
	out := []offer{}
	for _, x := range a.Data {
		out = append(out, x.offer())
	}
	return out, err
}

// deezerSong has the song's number in its album, and the album its genre.
func (c *call) deezerSong(ctx context.Context, id string) (offer, error) {
	var t dzTrack
	if err := c.deezer(ctx, "track/"+id, url.Values{}, &t); err != nil {
		return offer{}, err
	}
	var a dzAlbum
	if t.Album.ID > 0 && c.deezer(ctx, "album/"+strconv.FormatInt(t.Album.ID, 10), url.Values{}, &a) == nil {
		t.Album = a
	}
	o := t.offer()
	o.Songs = 0
	return o, nil
}

// ---- covers ----

// coverFrom fetches a cover one of the places offered.
func (l *library) coverFrom(ctx context.Context, id string, large bool) ([]byte, error) {
	src, n, _ := strings.Cut(id, ":")
	place := map[string]string{"mb": "musicbrainz", "dz": "deezer"}[src]
	if on, err := l.placeOn(ctx, place); err != nil || !on {
		return nil, cmp.Or(err, errNoSuch)
	}
	at := lookAt.Load()
	switch src {
	case "mb":
		size := "250"
		if large {
			size = "1200"
		}
		release, group, _ := strings.Cut(n, "/")
		if !mbidRe.MatchString(release) || !mbidRe.MatchString(group) {
			return nil, errNoSuch
		}
		// This edition's, or else that of any other.
		b, err := l.fetch(ctx, at.Covers+"/release/"+release+"/front-"+size, maxImage)
		if errors.Is(err, errNoSuch) {
			b, err = l.fetch(ctx, at.Covers+"/release-group/"+group+"/front-"+size, maxImage)
		}
		return b, err
	case "dz":
		size := "250x250"
		if large {
			size = "1000x1000"
		}
		if md5Re.MatchString(n) {
			return l.fetch(ctx, at.DeezerImages+"/images/cover/"+n+"/"+size+"-000000-80-0-0.jpg", maxImage)
		}
	}
	return nil, errNoSuch
}

// lookupCover shows a cover on offer.
func (c *call) lookupCover() (any, error) {
	if ok, err := c.editsAny(); err != nil || !ok {
		return nil, cmp.Or(err, error(sayNo{http.StatusForbidden, "only people who can change the files can look for covers"}))
	}
	done, err := c.asking()
	if err != nil {
		return nil, err
	}
	defer done()
	b, err := c.coverFrom(c.r.Context(), c.q.Get("id"), c.q.Get("large") != "")
	if err == nil {
		b, err = module.AsCover(b, 600, 600)
	}
	if err != nil {
		if !errors.Is(err, errNoSuch) && c.r.Context().Err() == nil {
			lookupProblem("covers", err)
		}
		return nil, sayNo{http.StatusNotFound, "no cover"}
	}
	h := c.w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Cache-Control", "private, max-age=86400")
	c.w.Write(b)
	return sent, nil
}

// ---- lyrics ----

type offerWords struct {
	Title   string  `json:"title"`
	Artist  string  `json:"artist"`
	Album   string  `json:"album"`
	Seconds float64 `json:"seconds"`
	Timed   bool    `json:"timed"` // follows the singing
	Text    string  `json:"text"`
}

func (c *call) lookupLyrics() (any, error) {
	q, done, err := c.lookupAsks(true)
	if err != nil {
		return nil, err
	}
	defer done()
	out, err := c.lyricsOffers(q)
	return obj{"results": out}, err
}

func (c *call) lyricsOffers(q lookupQuery) ([]offerWords, error) {
	if on, err := c.placeOn(c.r.Context(), "lrclib"); err != nil || !on {
		return nil, cmp.Or(err, error(sayNo{http.StatusForbidden, "an admin has turned off looking for lyrics"}))
	}
	var found []struct {
		Title    string `json:"trackName"`
		Artist   string `json:"artistName"`
		Album    string `json:"albumName"`
		Duration float64
		Plain    string `json:"plainLyrics"`
		Synced   string `json:"syncedLyrics"`
	}
	for _, v := range []url.Values{{"track_name": {q.Title}, "artist_name": {q.Artist}}, {"q": {strings.TrimSpace(q.Artist + " " + q.Title)}}} {
		if q.Artist == "" {
			v.Del("artist_name")
		}
		if err := c.askJSON(c.r.Context(), lookAt.Load().Lyrics+"/api/search?"+v.Encode(), &found); err != nil {
			if c.r.Context().Err() == nil {
				lookupProblem("LRCLIB", err)
			}
			if errors.Is(err, errAsked) {
				return nil, sayNo{http.StatusBadGateway, "LRCLIB takes no more questions for now, try again in a moment"}
			}
			return nil, sayNo{http.StatusBadGateway, "LRCLIB didn't answer, try again in a moment"}
		}
		if len(found) > 0 {
			break
		}
	}
	out := []offerWords{}
	for _, f := range found {
		w := offerWords{clean(f.Title, 300), clean(f.Artist, 300), clean(f.Album, 300), f.Duration, f.Synced != "", strings.TrimSpace(cmp.Or(f.Synced, f.Plain))}
		if w.Text == "" || len(w.Text) > maxLyrics || slices.ContainsFunc(out, func(o offerWords) bool { return o.Text == w.Text }) {
			continue
		}
		out = append(out, w)
	}
	// The times are of one recording: as long as this one, they fit.
	away := func(w offerWords) float64 {
		n := math.Abs(w.Seconds - q.Seconds)
		if !w.Timed {
			n += 15
		}
		return n - float64(alike(w.Title, q.Title, 20)+alike(w.Artist, q.Artist, 20))
	}
	slices.SortStableFunc(out, func(a, b offerWords) int { return cmp.Compare(away(a), away(b)) })
	return out[:min(len(out), 20)], nil
}
