package movies

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
)

// Descriptions and pictures from The Movie Database (TMDB), for films and
// series with none beside them. Only if an admin gives a key of their own for
// it. Titles and years are all that is sent; what comes back is kept, and the
// apps get the pictures from Browsy.

// OnlineAt is where it asks. Tests have theirs.
type OnlineAt struct {
	API, Pictures string
	Gap           time.Duration // between two questions
}

var onlineAt atomic.Pointer[OnlineAt]

func init() {
	LookOnlineAt(OnlineAt{API: "https://api.themoviedb.org/3", Pictures: "https://image.tmdb.org/t/p", Gap: 60 * time.Millisecond})
}

// LookOnlineAt changes that, for tests, and gives what it was.
func LookOnlineAt(a OnlineAt) (old OnlineAt) {
	if o := onlineAt.Swap(&a); o != nil {
		old = *o
	}
	return old
}

const (
	onlineEvery = 6 * time.Hour
	askAgain    = 120 * 24 * time.Hour // of one that is known
	goingAgain  = 4 * 24 * time.Hour   // of a series with more to come
	tryAgain    = 30 * 24 * time.Hour  // of one that wasn't found
	keepPicture = 170 * 24 * time.Hour // they may be kept for half a year
	keyFor      = "movies: tmdb"
	form        = 1 // goes up when more is asked for: see 0005_manage.sql
)

// online is the state of it.
type online struct {
	wake     chan struct{}
	left     atomic.Int64 // still to ask about
	trouble  atomic.Value // string: why the last round stopped
	pictures chan struct{}
	lang     atomic.Value // string: "pt-PT"
}

var (
	errBadKey = errors.New("The Movie Database doesn't accept that key")
	errBusy   = errors.New("The Movie Database asked for a pause")
	aLanguage = regexp.MustCompile(`^[a-z]{2}(?:-[A-Z]{2})?$`)
)

// ---- settings ----

func (l *library) setting(ctx context.Context, name string) (v string, err error) {
	err = l.DB().QueryRowContext(ctx, `SELECT value FROM movies_settings WHERE name = ?`, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func (l *library) set(ctx context.Context, name, value string) error {
	q, args := `INSERT INTO movies_settings(name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value`, []any{name, value}
	if value == "" {
		q, args = `DELETE FROM movies_settings WHERE name = ?`, []any{name}
	}
	_, err := l.DB().ExecContext(ctx, q, args...)
	return err
}

func (l *library) key(ctx context.Context) (string, error) {
	sealed, err := l.setting(ctx, "tmdb")
	if err != nil || sealed == "" {
		return "", err
	}
	return l.Unseal(sealed, keyFor)
}

func (l *library) language() string {
	s, _ := l.online.lang.Load().(string)
	return cmp.Or(s, "en-US")
}

func (l *library) onlineGet(w http.ResponseWriter, r *http.Request) {
	key, err := l.setting(r.Context(), "tmdb")
	if err != nil {
		l.Error(w, err)
		return
	}
	var known, unknown int
	if err := l.DB().QueryRowContext(r.Context(), `SELECT COUNT(*) FILTER (WHERE tmdb > 0), COUNT(*) FILTER (WHERE tmdb = 0) FROM movies_online`).Scan(&known, &unknown); err != nil {
		l.Error(w, err)
		return
	}
	trouble, _ := l.online.trouble.Load().(string)
	l.JSON(w, http.StatusOK, obj{"on": key != "", "language": l.language(), "left": l.online.left.Load(), "known": known, "unknown": unknown, "trouble": trouble})
}

func (l *library) onlinePut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key      *string `json:"key"` // "" turns it off
		Language string  `json:"language"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	if req.Language != "" && !aLanguage.MatchString(req.Language) {
		l.Fail(w, http.StatusBadRequest, "no such language")
		return
	}
	if req.Key != nil {
		key := strings.TrimSpace(*req.Key)
		sealed := ""
		if key != "" {
			if err := ask(r.Context(), key, "/configuration", nil, nil); err != nil {
				if errors.Is(err, errBadKey) {
					l.Fail(w, http.StatusBadRequest, "The Movie Database doesn't accept that key")
					return
				}
				slog.Warn("movies: online", "err", err)
				l.Fail(w, http.StatusBadGateway, "The Movie Database didn't answer, try again in a while")
				return
			}
			var err error
			if sealed, err = l.Seal(key, keyFor); err != nil {
				l.Error(w, err)
				return
			}
		}
		if err := l.set(r.Context(), "tmdb", sealed); err != nil {
			l.Error(w, err)
			return
		}
		l.online.trouble.Store("")
		l.Audit(r, "movies_online", "", "", obj{"on": key != ""})
	}
	if req.Language != "" {
		if err := l.set(r.Context(), "language", req.Language); err != nil {
			l.Error(w, err)
			return
		}
		l.online.lang.Store(req.Language)
	}
	l.askSoon()
	l.onlineGet(w, r)
}

func (l *library) askSoon() {
	select {
	case l.online.wake <- struct{}{}:
	default:
	}
}

// ---- asking ----

var onlineClient = &http.Client{
	Timeout:       20 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // the key goes nowhere else
}

// ask asks one thing. into may be nil.
func ask(ctx context.Context, key, what string, q url.Values, into any) error {
	if q == nil {
		q = url.Values{}
	}
	token := strings.HasPrefix(key, "eyJ") // the newer kind
	if !token {
		q.Set("api_key", key)
	}
	r, err := http.NewRequestWithContext(ctx, "GET", onlineAt.Load().API+what+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	r.Header.Set("User-Agent", "Browsy (self-hosted file server)")
	r.Header.Set("Accept", "application/json")
	if token {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := onlineClient.Do(r)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) { // its address has the key in it
			err = u.Err
		}
		return fmt.Errorf("asking The Movie Database: %w", err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return errBadKey
	case http.StatusNotFound:
		return notFound
	case http.StatusTooManyRequests:
		return errBusy
	default:
		return fmt.Errorf("The Movie Database answered %d", res.StatusCode)
	}
	if into == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(into)
}

// asker asks for one round.
type asker struct {
	ctx       context.Context
	key, lang string
}

func (a asker) ask(what string, q url.Values, into any) error {
	select {
	case <-a.ctx.Done():
		return a.ctx.Err()
	case <-time.After(onlineAt.Load().Gap):
	}
	return ask(a.ctx, a.key, what, q, into)
}

// said is what is kept of an answer.
type said struct {
	Title    string         `json:"title,omitempty"`
	Year     int            `json:"year,omitempty"`
	Plot     string         `json:"plot,omitempty"`
	Tagline  string         `json:"tagline,omitempty"`
	Official string         `json:"official,omitempty"`
	Rating   float64        `json:"rating,omitempty"`
	Genres   []string       `json:"genres,omitempty"`
	IMDB     string         `json:"imdb,omitempty"`
	Poster   string         `json:"poster,omitempty"`
	Backdrop string         `json:"backdrop,omitempty"`
	Seasons  map[int]season `json:"seasons,omitempty"`

	Original  string      `json:"original,omitempty"` // its title where it was made
	Released  string      `json:"released,omitempty"` // 2001-02-03
	Countries []string    `json:"countries,omitempty"`
	Studios   []string    `json:"studios,omitempty"`
	Trailer   string      `json:"trailer,omitempty"` // on YouTube
	Set       set         `json:"set,omitzero"`      // the collection it is part of
	People    []credit    `json:"people,omitempty"`
	Ended     bool        `json:"ended,omitempty"` // a series with no more to come
	Next      coming      `json:"next,omitzero"`
	All       map[int]run `json:"all,omitempty"` // all its seasons, here or not
}

// set is a collection of films: all of a saga.
type set struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// credit is what someone did in a film or a series.
type credit struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Job     string `json:"job"`
	Role    string `json:"role,omitempty"`
	Picture string `json:"picture,omitempty"`
}

// coming is an episode still to be shown.
type coming struct {
	Season  int    `json:"season"`
	Episode int    `json:"episode"`
	Title   string `json:"title,omitempty"`
	Aired   string `json:"aired"`
}

// run is a season: how many episodes it has, and when it began.
type run struct {
	Episodes int    `json:"episodes"`
	Aired    string `json:"aired,omitempty"`
}

type season struct {
	Poster   string              `json:"poster,omitempty"`
	Episodes map[int]episodeSaid `json:"episodes,omitempty"`
}

type episodeSaid struct {
	Title  string  `json:"title,omitempty"`
	Plot   string  `json:"plot,omitempty"`
	Aired  string  `json:"aired,omitempty"`
	Still  string  `json:"still,omitempty"`
	Rating float64 `json:"rating,omitempty"`
}

// hit is a film or a series among those a search found.
type hit struct {
	ID           int    `json:"id"`
	Title        string `json:"title"`
	Name         string `json:"name"` // a series'
	Original     string `json:"original_title"`
	OriginalName string `json:"original_name"`
	Released     string `json:"release_date"`
	Aired        string `json:"first_air_date"`
	Plot         string `json:"overview"`
	Poster       string `json:"poster_path"`
}

func (h hit) year() int { return yearOf(cmp.Or(h.Released, h.Aired)) }

func yearOf(day string) int {
	if len(day) < 4 {
		return 0
	}
	return atoi(day[:4])
}

func (a asker) search(kind, title string, year int) ([]hit, error) {
	q := url.Values{"query": {title}, "language": {a.lang}}
	if year > 0 {
		q.Set(map[string]string{"movie": "year", "tv": "first_air_date_year"}[kind], strconv.Itoa(year))
	}
	var x struct {
		Results []hit `json:"results"`
	}
	err := a.ask("/search/"+kind, q, &x)
	return x.Results, err
}

// find looks for the number of a film or series by its title. 0 if none is
// surely it.
func (a asker) find(kind, title string, year int) (int, error) {
	hits, err := a.search(kind, title, year)
	if err != nil {
		return 0, err
	}
	want := showKey(title, 0)
	same := func(h hit) bool {
		return slices.ContainsFunc([]string{h.Title, h.Name, h.Original, h.OriginalName}, func(t string) bool { return t != "" && showKey(t, 0) == want })
	}
	near := func(h hit) bool { return year == 0 || h.year() >= year-1 && h.year() <= year+1 }
	for _, is := range []func(hit) bool{
		func(h hit) bool { return same(h) && near(h) },
		func(h hit) bool { return year > 0 && h.year() == year }, // another title in that year: the likeliest comes first
	} {
		if i := slices.IndexFunc(hits, is); i >= 0 {
			return hits[i].ID, nil
		}
	}
	return 0, nil
}

func (a asker) byIMDB(kind, id string) (int, error) {
	var x struct {
		Movies []hit `json:"movie_results"`
		Shows  []hit `json:"tv_results"`
	}
	if err := a.ask("/find/"+url.PathEscape(id), url.Values{"external_source": {"imdb_id"}}, &x); err != nil && err != error(notFound) {
		return 0, err
	}
	hits := x.Movies
	if kind == "tv" {
		hits = x.Shows
	}
	if len(hits) == 0 {
		return 0, nil
	}
	return hits[0].ID, nil
}

// about reads all that is kept of one, in the language asked for and, where
// that has nothing, in the others that may do.
func (a asker) about(kind string, id int, seasons []int) (said, error) {
	langs := []string{a.lang}
	for _, x := range []string{"pt-BR", "en-US"} {
		if !slices.Contains(langs, x) && (x == "en-US" || strings.HasPrefix(a.lang, "pt")) {
			langs = append(langs, x)
		}
	}
	var out said
	for i, lang := range langs {
		s, err := a.aboutIn(lang, kind, id, seasons)
		if err != nil {
			return out, err
		}
		if i == 0 {
			out = s
		} else {
			out.fill(s)
		}
		if out.whole(seasons) {
			break
		}
	}
	return out, nil
}

// noName is what an episode without a name in some language is called.
var noName = regexp.MustCompile(`(?i)^\S*epis\S* \d+$|^$`)

func (s said) whole(seasons []int) bool {
	if s.Plot == "" || s.Poster == "" {
		return false
	}
	for _, n := range seasons {
		for _, e := range s.Seasons[n].Episodes {
			if e.Plot == "" || noName.MatchString(e.Title) {
				return false
			}
		}
	}
	return true
}

func (s *said) fill(o said) {
	s.Plot, s.Tagline, s.Poster, s.Backdrop = cmp.Or(s.Plot, o.Plot), cmp.Or(s.Tagline, o.Tagline), cmp.Or(s.Poster, o.Poster), cmp.Or(s.Backdrop, o.Backdrop)
	s.Trailer = cmp.Or(s.Trailer, o.Trailer)
	for n, x := range s.Seasons {
		for i, e := range x.Episodes {
			other := o.Seasons[n].Episodes[i]
			e.Plot = cmp.Or(e.Plot, other.Plot)
			if noName.MatchString(e.Title) && !noName.MatchString(other.Title) {
				e.Title = other.Title
			}
			x.Episodes[i] = e
		}
	}
}

func (a asker) aboutIn(lang, kind string, id int, seasons []int) (said, error) {
	type named struct {
		Name string `json:"name"`
	}
	var x struct {
		hit
		Tagline  string  `json:"tagline"`
		Vote     float64 `json:"vote_average"`
		Votes    int     `json:"vote_count"`
		Backdrop string  `json:"backdrop_path"`
		Genres   []named `json:"genres"`
		IMDB     string  `json:"imdb_id"`
		External struct {
			IMDB string `json:"imdb_id"`
		} `json:"external_ids"`
		Releases struct {
			Results []struct {
				Country string `json:"iso_3166_1"`
				Dates   []struct {
					Age string `json:"certification"`
				} `json:"release_dates"`
			} `json:"results"`
		} `json:"release_dates"`
		Ratings struct {
			Results []struct {
				Country string `json:"iso_3166_1"`
				Age     string `json:"rating"`
			} `json:"results"`
		} `json:"content_ratings"`
		more
	}
	more := []string{"release_dates", "credits", "videos"}
	if kind == "tv" {
		more = []string{"content_ratings", "external_ids", "aggregate_credits", "videos"}
	}
	first := seasons[:min(len(seasons), 20-len(more))] // twenty things at once is the most
	for _, n := range first {
		more = append(more, "season/"+strconv.Itoa(n))
	}
	var raw json.RawMessage
	if err := a.ask("/"+kind+"/"+strconv.Itoa(id), url.Values{"language": {lang}, "include_video_language": {lang[:2] + ",en"}, "append_to_response": {strings.Join(more, ",")}}, &raw); err != nil {
		return said{}, err
	}
	if err := json.Unmarshal(raw, &x); err != nil {
		return said{}, err
	}
	out := said{Title: clean(cmp.Or(x.Title, x.Name), 300), Year: x.year(), Plot: clean(x.Plot, 5000), Tagline: clean(x.Tagline, 300),
		IMDB: clean(cmp.Or(x.IMDB, x.External.IMDB), 40), Poster: aPicture(x.Poster), Backdrop: aPicture(x.Backdrop)}
	if x.Votes > 0 && x.Vote <= 10 {
		out.Rating = x.Vote
	}
	for _, g := range x.Genres {
		if g := clean(g.Name, 60); g != "" && len(out.Genres) < 20 {
			out.Genres = append(out.Genres, g)
		}
	}
	// The age it is for, as said in the language's country, or in the US.
	ages := map[string]string{}
	for _, c := range x.Releases.Results {
		for _, d := range c.Dates {
			ages[c.Country] = cmp.Or(ages[c.Country], clean(d.Age, 40))
		}
	}
	for _, c := range x.Ratings.Results {
		ages[c.Country] = clean(c.Age, 40)
	}
	_, country, _ := strings.Cut(a.lang, "-")
	out.Official = cmp.Or(ages[country], ages["US"])
	x.more.into(&out, lang[:2])
	if out.Original = clean(cmp.Or(x.Original, x.OriginalName), 300); out.Original == out.Title {
		out.Original = ""
	}
	if day := cmp.Or(x.Released, x.Aired); isDay(day) {
		out.Released = day
	}
	if len(seasons) == 0 {
		return out, nil
	}
	out.Seasons = map[int]season{}
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return out, err
	}
	for _, n := range seasons {
		b := parts["season/"+strconv.Itoa(n)]
		if !slices.Contains(first, n) {
			if err := a.ask(fmt.Sprintf("/tv/%d/season/%d", id, n), url.Values{"language": {lang}}, &b); err != nil && err != error(notFound) {
				return out, err
			}
		}
		if len(b) == 0 { // it has no such season
			continue
		}
		var y struct {
			Poster   string `json:"poster_path"`
			Episodes []struct {
				Number int     `json:"episode_number"`
				Name   string  `json:"name"`
				Plot   string  `json:"overview"`
				Aired  string  `json:"air_date"`
				Still  string  `json:"still_path"`
				Vote   float64 `json:"vote_average"`
			} `json:"episodes"`
		}
		if err := json.Unmarshal(b, &y); err != nil {
			return out, err
		}
		s := season{Poster: aPicture(y.Poster), Episodes: map[int]episodeSaid{}}
		for _, e := range y.Episodes {
			o := episodeSaid{Title: clean(e.Name, 300), Plot: clean(e.Plot, 5000), Still: aPicture(e.Still)}
			if isDay(e.Aired) {
				o.Aired = e.Aired
			}
			if e.Vote > 0 && e.Vote <= 10 {
				o.Rating = e.Vote
			}
			s.Episodes[e.Number] = o
		}
		out.Seasons[n] = s
	}
	return out, nil
}

// ---- a round of it ----

// lost is a film or a series to ask about.
type lost struct {
	kind         string
	item         int64
	title        string
	year         int
	tmdb, picked int
	ids          map[string]string
}

// lookOnline asks about all that weren't asked about, or were long ago.
func (l *library) lookOnline(ctx context.Context) {
	key, err := l.key(ctx)
	if err == nil && key != "" {
		err = l.lookRound(ctx, asker{ctx, key, l.language()})
	}
	l.online.left.Store(0)
	if ctx.Err() != nil {
		return
	}
	trouble := ""
	if err != nil {
		slog.Warn("movies: online", "err", err)
		trouble = err.Error()
	}
	l.online.trouble.Store(trouble)
}

func (l *library) lookRound(ctx context.Context, a asker) error {
	todo, err := l.toAsk(ctx, a.lang)
	if err != nil {
		return err
	}
	fresh := 0
	defer func() {
		if fresh > 0 {
			l.changed()
		}
	}()
	for i, x := range todo {
		l.online.left.Store(int64(len(todo) - i))
		if err := l.askAbout(ctx, a, x); err != nil {
			return err
		}
		if fresh++; fresh == 25 { // shown as they come
			l.changed()
			fresh = 0
		}
	}
	return nil
}

func (l *library) toAsk(ctx context.Context, lang string) ([]lost, error) {
	now := time.Now().Unix()
	old, none, going := now-int64(askAgain/time.Second), now-int64(tryAgain/time.Second), now-int64(goingAgain/time.Second)
	// One that wasn't found is looked for again if its name changed: see below.
	const again = `(o.item IS NULL OR o.lang != ? OR o.form < ? OR o.at < ? OR o.tmdb = 0 AND o.picked = 0`
	rows, err := l.DB().QueryContext(ctx, `
		SELECT 'movie', f.id, f.title, f.year, f.ids, coalesce(o.tmdb, 0), coalesce(o.picked, 0), coalesce(o.asked, ''), coalesce(o.lang, ''), coalesce(o.at, 0), f.added_at AS new FROM movies_films f LEFT JOIN movies_online o ON o.kind = 'movie' AND o.item = f.id
			WHERE f.show_id IS NULL AND f.missing_since IS NULL AND `+again+`)
		UNION ALL
		SELECT 'tv', s.id, s.title, s.year, s.ids, coalesce(o.tmdb, 0), coalesce(o.picked, 0), coalesce(o.asked, ''), coalesce(o.lang, ''), coalesce(o.at, 0), MAX(f.added_at) FROM movies_shows s JOIN movies_films f ON f.show_id = s.id AND f.missing_since IS NULL
			LEFT JOIN movies_online o ON o.kind = 'tv' AND o.item = s.id
			GROUP BY s.id HAVING `+again+` OR MAX(f.added_at) > o.at OR o.tmdb > 0 AND o.at < ? AND NOT coalesce(json_extract(o.data, '$.ended'), 0))
		ORDER BY new DESC`, lang, form, old, lang, form, old, going)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []lost
	for rows.Next() {
		var x lost
		var ids, asked, askedIn string
		var at, added int64
		if err := rows.Scan(&x.kind, &x.item, &x.title, &x.year, &ids, &x.tmdb, &x.picked, &asked, &askedIn, &at, &added); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(ids), &x.ids); err != nil {
			return nil, err
		}
		if at > none && x.tmdb == 0 && askedIn == lang && asked == x.asked() {
			continue
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// asked is what it was looked for with.
func (x lost) asked() string { return showKey(x.title, x.year) + x.ids["Tmdb"] + x.ids["Imdb"] }

func (l *library) askAbout(ctx context.Context, a asker, x lost) error {
	id := x.tmdb
	if x.picked == 1 && id == 0 { // an admin said there is none
		return l.keepSaid(ctx, a, x, 0, said{})
	}
	var err error
	if x.picked == 0 {
		if id = atoi(x.ids["Tmdb"]); id == 0 && x.ids["Imdb"] != "" {
			id, err = a.byIMDB(x.kind, x.ids["Imdb"])
		}
		if id == 0 && err == nil && x.title != "" {
			id, err = a.find(x.kind, x.title, x.year)
		}
		if err != nil {
			return err
		}
	}
	var s said
	if id > 0 {
		var seasons []int
		if x.kind == "tv" {
			if seasons, err = l.seasonsHere(ctx, x.item); err != nil {
				return err
			}
		}
		if s, err = a.about(x.kind, id, seasons); err == error(notFound) {
			id, err = 0, nil
		}
		if err != nil {
			return err
		}
	}
	var was *said // as it was the last time, if it is the same series
	if x.kind == "tv" && id > 0 {
		if was, err = l.saidBefore(ctx, x.item, id); err != nil {
			return err
		}
	}
	if err := l.keepSaid(ctx, a, x, id, s); err != nil {
		return err
	}
	if was != nil {
		l.tellSeries(ctx, x.item, seriesNews(*was, s))
	}
	return nil
}

func (l *library) seasonsHere(ctx context.Context, show int64) (out []int, err error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT DISTINCT season FROM movies_films WHERE show_id = ? AND missing_since IS NULL ORDER BY season LIMIT 60`, show)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// keepSaid keeps an answer. The library takes the film again, to show it.
func (l *library) keepSaid(ctx context.Context, a asker, x lost, id int, s said) error {
	people := s.People
	s.People = nil // they have a table
	b, _ := json.Marshal(s)
	l.syncing.Lock()
	defer l.syncing.Unlock()
	if _, err := l.DB().ExecContext(ctx, `INSERT INTO movies_online(kind, item, tmdb, picked, asked, lang, at, form, part_of, data) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (kind, item) DO UPDATE SET tmdb = excluded.tmdb, picked = excluded.picked, asked = excluded.asked, lang = excluded.lang, at = excluded.at,
			form = excluded.form, part_of = excluded.part_of, data = excluded.data`,
		x.kind, x.item, id, x.picked, x.asked(), a.lang, time.Now().Unix(), form, s.Set.ID, b); err != nil {
		return err
	}
	if err := l.keepPeople(ctx, x.kind, x.item, people); err != nil {
		return err
	}
	if x.kind == "movie" {
		_, err := l.DB().ExecContext(ctx, `UPDATE movies_films SET beside = '' WHERE id = ?`, x.item)
		return err
	}
	if _, err := l.DB().ExecContext(ctx, `UPDATE movies_shows SET beside = '' WHERE id = ?`, x.item); err != nil {
		return err
	}
	_, err := l.DB().ExecContext(ctx, `UPDATE movies_films SET beside = '' WHERE show_id = ?`, x.item)
	return err
}

// saidOf is what was kept of a film or a series; nothing if none was.
func (l *library) saidOf(ctx context.Context, kind string, item int64) (s said, tmdb int, err error) {
	var b string
	err = l.DB().QueryRowContext(ctx, `SELECT tmdb, data FROM movies_online WHERE kind = ? AND item = ? AND tmdb > 0`, kind, item).Scan(&tmdb, &b)
	if errors.Is(err, sql.ErrNoRows) {
		return s, 0, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(b), &s)
	}
	return s, tmdb, err
}

// or takes from what was said online what isn't known here.
func (d *details) or(s said, tmdb int) {
	d.title, d.plot, d.tagline = cmp.Or(d.title, s.Title), cmp.Or(d.plot, s.Plot), cmp.Or(d.tagline, s.Tagline)
	d.official, d.rating, d.year = cmp.Or(d.official, s.Official), cmp.Or(d.rating, s.Rating), cmp.Or(d.year, s.Year)
	if len(d.genres) == 0 && len(s.Genres) > 0 {
		d.genres = s.Genres
	}
	if tmdb > 0 {
		d.ids["Tmdb"] = cmp.Or(d.ids["Tmdb"], strconv.Itoa(tmdb))
	}
	if s.IMDB != "" {
		d.ids["Imdb"] = cmp.Or(d.ids["Imdb"], s.IMDB)
	}
}

// ---- which one it is, chosen by an admin ----

func (l *library) matchItem(r *http.Request) (*film, lost, error) {
	c := &call{library: l, r: r}
	f, err := c.any()
	if err != nil {
		return nil, lost{}, err
	}
	x := lost{item: f.id, title: f.title, year: f.year, picked: 1, ids: map[string]string{}}
	switch f.kind {
	case "Movie":
		x.kind = "movie"
	case "Series":
		x.kind = "tv"
	default:
		return nil, x, notFound
	}
	return f, x, nil
}

func (l *library) matchList(w http.ResponseWriter, r *http.Request) {
	_, x, err := l.matchItem(r)
	if err != nil {
		l.answer(w, r, nil, err)
		return
	}
	key, err := l.key(r.Context())
	if err != nil || key == "" {
		l.Fail(w, http.StatusConflict, "there is no key for The Movie Database yet")
		return
	}
	hits, err := asker{r.Context(), key, l.language()}.which(x.kind, clean(cmp.Or(r.URL.Query().Get("q"), x.title), 200))
	if err != nil {
		slog.Warn("movies: online", "err", err)
		l.Fail(w, http.StatusBadGateway, "The Movie Database didn't answer, try again in a while")
		return
	}
	out := []obj{}
	for _, h := range hits[:min(len(hits), 12)] {
		out = append(out, obj{"id": h.ID, "title": clean(cmp.Or(h.Title, h.Name), 300), "year": h.year(), "plot": clean(h.Plot, 400), "poster": aPicture(h.Poster)})
	}
	l.JSON(w, http.StatusOK, out)
}

var (
	anIMDb = regexp.MustCompile(`\btt\d{5,10}\b`)
	aLink  = regexp.MustCompile(`themoviedb\.org/(movie|tv)/(\d{1,9})`)
)

// which looks for a title, or for the address or number of its page at IMDb,
// or its address at TMDB.
func (a asker) which(kind, text string) ([]hit, error) {
	id := 0
	if m := aLink.FindStringSubmatch(text); m != nil {
		if m[1] != kind {
			return nil, nil
		}
		id, _ = strconv.Atoi(m[2])
	} else if tt := anIMDb.FindString(text); tt != "" {
		var err error
		if id, err = a.byIMDB(kind, tt); err != nil || id == 0 {
			return nil, err
		}
	} else {
		return a.search(kind, text, 0)
	}
	var h hit
	if err := a.ask("/"+kind+"/"+strconv.Itoa(id), url.Values{"language": {a.lang}}, &h); err != nil {
		if err == error(notFound) {
			err = nil
		}
		return nil, err
	}
	return []hit{h}, nil
}

// matchSet says which one it is; 0 for none.
func (l *library) matchSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID int `json:"id"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	_, x, err := l.matchItem(r)
	if err != nil {
		l.answer(w, r, nil, err)
		return
	}
	key, err := l.key(r.Context())
	if err != nil || key == "" {
		l.Fail(w, http.StatusConflict, "there is no key for The Movie Database yet")
		return
	}
	x.tmdb = max(req.ID, 0)
	if err := l.askAbout(r.Context(), asker{r.Context(), key, l.language()}, x); err != nil {
		slog.Warn("movies: online", "err", err)
		l.Fail(w, http.StatusBadGateway, "The Movie Database didn't answer, try again in a while")
		return
	}
	l.Audit(r, "movies_match", "", "", obj{"title": x.title, "tmdb": x.tmdb})
	l.changed()
	l.JSON(w, http.StatusOK, obj{"ok": true})
}

// ---- pictures ----

// Its pictures are named "/abc.jpg": a slash first, as no path here has.
var pictureName = regexp.MustCompile(`^/[A-Za-z0-9_-]{1,80}\.(?:jpg|png|webp)$`)

func aPicture(p string) string {
	if pictureName.MatchString(p) {
		return p
	}
	return ""
}

func isOnline(p string) bool { return strings.HasPrefix(p, "/") }

const maxPicture = 10 << 20

// sendOnline sends one of its pictures, kept from the last time or asked for now.
func (l *library) sendOnline(w http.ResponseWriter, r *http.Request, p, size string) error {
	if aPicture(p) == "" {
		return notFound
	}
	dir, err := l.CacheDir()
	if err != nil {
		return err
	}
	at := filepath.Join(dir, size+"-"+p[1:])
	f, err := os.Open(at)
	if errors.Is(err, os.ErrNotExist) {
		if err = l.fetch(r.Context(), p, size, dir, at); err == nil {
			f, err = os.Open(at)
		}
	}
	if err != nil {
		if r.Context().Err() == nil {
			slog.Debug("movies: picture", "err", err)
		}
		return notFound
	}
	defer f.Close()
	w.Header().Set("Content-Type", map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"}[formatOf(p)])
	w.Header().Set("Cache-Control", "private, max-age=604800")
	http.ServeContent(w, r, "", time.Time{}, f)
	return nil
}

func (l *library) fetch(ctx context.Context, p, size, dir, at string) error {
	select { // a page of posters is many at once
	case l.online.pictures <- struct{}{}:
		defer func() { <-l.online.pictures }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if _, err := os.Stat(at); err == nil { // meanwhile
		return nil
	}
	r, err := http.NewRequestWithContext(ctx, "GET", onlineAt.Load().Pictures+"/"+size+p, nil)
	if err != nil {
		return err
	}
	r.Header.Set("User-Agent", "Browsy (self-hosted file server)")
	res, err := onlineClient.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "image/") {
		return fmt.Errorf("a picture: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	tmp, err := os.CreateTemp(dir, "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(res.Body, maxPicture+1))
	if err = cmp.Or(err, tmp.Close()); err != nil {
		return err
	}
	if n > maxPicture {
		return errors.New("a picture too large")
	}
	return os.Rename(tmp.Name(), at)
}

// tidyPictures removes those kept for as long as they may be.
func (l *library) tidyPictures() {
	dir, err := l.CacheDir()
	if err != nil {
		return
	}
	all, _ := os.ReadDir(dir)
	for _, e := range all {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > keepPicture {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func (l *library) onlineRoutes(r chi.Router) {
	r.Get("/online", l.onlineGet)
	r.Put("/online", l.onlinePut)
	r.Get("/match/{id}", l.matchList)
	r.Put("/match/{id}", l.matchSet)
}
