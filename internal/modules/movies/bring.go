package movies

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Bringing over what a person has seen, is in the middle of and marked as a
// favourite in a Jellyfin. It is read first and kept in memory; the person
// sees what would come, and only then is it written. Nothing here is taken
// back: what was seen here stays so.

const (
	bringPage    = 500
	mostThere    = 200_000 // films and episodes
	mostMissing  = 300     // shown
	bringFor     = 90 * time.Second
	bringKept    = 30 * time.Minute
	mostOfAnswer = 32 << 20
)

// refusal is a problem to tell the person in these words.
type refusal string

func (r refusal) Error() string { return string(r) }

type brings struct {
	mu    sync.Mutex
	by    map[int64]*brought
	wrong *auth.Throttle // so that nobody can guess passwords there from here
}

// brought is what would come for one person.
type brought struct {
	at    time.Time
	marks []mark
	shows []int64 // favourite series
	plan  obj
}

type mark struct {
	film     int64
	seen     bool
	position float64
	plays    int
	played   int64
	favorite bool
}

func (b *brings) put(user int64, x *brought) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.by == nil {
		b.by = map[int64]*brought{}
	}
	for id, old := range b.by {
		if time.Since(old.at) > bringKept {
			delete(b.by, id)
		}
	}
	b.by[user] = x
}

func (b *brings) take(user int64) *brought {
	b.mu.Lock()
	defer b.mu.Unlock()
	x := b.by[user]
	delete(b.by, user)
	if x == nil || time.Since(x.at) > bringKept {
		return nil
	}
	return x
}

// ---- asking the other server ----

func theirAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s) > 500 {
		return "", refusal("Give the server’s address, such as http://192.168.1.10:8096")
	}
	p, _, _ := strings.Cut(u.Path+"/", "/web/") // as copied from the address bar
	return u.Scheme + "://" + strings.ToLower(u.Host) + strings.TrimRight(p, "/"), nil
}

type jellyfin struct {
	server, token, user string
	client              *http.Client
}

func newJellyfin(server string) *jellyfin {
	home, _ := url.Parse(server)
	return &jellyfin{server: server, client: &http.Client{
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			// Only to itself, as from http to https: the login goes along.
			if len(via) >= 5 || r.URL.Hostname() != home.Hostname() || home.Scheme == "https" && r.URL.Scheme != "https" {
				return refusal("That address leads to another one. Give the address of Jellyfin itself.")
			}
			return nil
		},
	}}
}

func (j *jellyfin) ask(ctx context.Context, method, p string, body, into any) error {
	var in io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		in = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, j.server+p, in)
	if err != nil {
		return refusal("That address can’t be used.")
	}
	who := `MediaBrowser Client="Browsy", Device="Browsy", DeviceId="browsy", Version="1"`
	if j.token != "" {
		who += `, Token="` + j.token + `"`
	}
	r.Header.Set("Authorization", who)
	r.Header.Set("User-Agent", "Browsy")
	r.Header.Set("Accept", "application/json")
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := j.client.Do(r)
	if err != nil {
		var no refusal
		if errors.As(err, &no) {
			return no
		}
		return refusal("The server didn’t answer. Check the address, and that Browsy can reach it: inside Docker, “localhost” is Browsy itself.")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, mostOfAnswer+1))
	switch {
	case err != nil || len(b) > mostOfAnswer:
		return refusal("The server’s answer was cut short. Try again.")
	case res.StatusCode == http.StatusUnauthorized && j.token == "":
		return refusal("That server refused the username or password.")
	case res.StatusCode >= 300 || into != nil && json.Unmarshal(b, into) != nil:
		return refusal("There is no Jellyfin at that address.")
	}
	return nil
}

func (j *jellyfin) login(ctx context.Context, name, password string) error {
	var x struct {
		AccessToken string
		User        struct{ ID string }
	}
	if err := j.ask(ctx, "POST", "/Users/AuthenticateByName", obj{"Username": name, "Pw": password}, &x); err != nil {
		return err
	}
	word := func(s string) bool {
		return s != "" && len(s) < 200 && !strings.ContainsFunc(s, func(r rune) bool {
			return r != '-' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
		})
	}
	if !word(x.AccessToken) || !word(x.User.ID) {
		return refusal("There is no Jellyfin at that address.")
	}
	j.token, j.user = x.AccessToken, x.User.ID
	return nil
}

type itemThere struct {
	ID, Name, OriginalTitle, Type, Path, SeriesName, SeriesID string
	ProductionYear                                            int
	ParentIndexNumber, IndexNumber                            *int
	ProviderIDs                                               map[string]string
	UserData                                                  struct {
		Played, IsFavorite    bool
		PlaybackPositionTicks int64
		PlayCount             int
		LastPlayedDate        string
	}
}

func (i itemThere) marked() bool {
	return i.UserData.Played || i.UserData.IsFavorite || i.UserData.PlaybackPositionTicks > 0
}

// all lists what the person has there, marked or not: series tell whose
// episodes are whose.
func (j *jellyfin) all(ctx context.Context) ([]itemThere, error) {
	var out []itemThere
	for len(out) < mostThere {
		var x struct{ Items []itemThere }
		q := url.Values{"userId": {j.user}, "recursive": {"true"}, "includeItemTypes": {"Movie,Episode,Series"}, "fields": {"ProviderIds,Path,OriginalTitle"}, "sortBy": {"DateCreated,SortName"},
			"enableImages": {"false"}, "enableTotalRecordCount": {"false"}, "startIndex": {strconv.Itoa(len(out))}, "limit": {strconv.Itoa(bringPage)}}
		if err := j.ask(ctx, "GET", "/Items?"+q.Encode(), nil, &x); err != nil {
			return nil, err
		}
		out = append(out, x.Items...)
		if len(x.Items) < bringPage {
			break
		}
	}
	return out, nil
}

// ---- which one here is it ----

// filmKeys are what a film is known by, the surest first.
func filmKeys(p, title, other string, year int, ids map[string]string) []string {
	keys := append(pathKeys(p, 3, 2), idKeys(ids)...)
	for _, t := range []string{title, other} {
		if t = fold(t); t != "" && year > 0 {
			keys = append(keys, fmt.Sprint("name:", t, "/", year))
		}
	}
	if len(path.Base(p)) >= 12 { // not movie.mkv
		keys = append(keys, pathKeys(p, 1)...)
	}
	return keys
}

// pathKeys: the file's name with some of the folders it is in. The same files
// are often at another place for another program.
func pathKeys(p string, most ...int) (keys []string) {
	parts := strings.Split(strings.Trim(strings.ToLower(strings.ReplaceAll(p, `\`, "/")), "/"), "/")
	for _, n := range most {
		if len(parts) >= n && parts[0] != "" {
			keys = append(keys, fmt.Sprint("file", n, ":", strings.Join(parts[len(parts)-n:], "/")))
		}
	}
	return keys
}

func idKeys(ids map[string]string) (keys []string) {
	for _, k := range []string{"imdb", "tmdb", "tvdb"} {
		for name, v := range ids {
			if strings.EqualFold(name, k) && v != "" {
				keys = append(keys, k+":"+strings.ToLower(v))
			}
		}
	}
	return keys
}

// finder finds things by any of their keys. A key two of them have says
// nothing.
type finder[T comparable] map[string]T

func (f finder[T]) add(x T, keys []string) {
	var none T
	for _, k := range keys {
		if old, ok := f[k]; ok && old != x {
			f[k] = none
		} else {
			f[k] = x
		}
	}
}

func (f finder[T]) find(keys []string) (x T, ok bool) {
	var none T
	for _, k := range keys {
		if x = f[k]; x != none {
			return x, true
		}
	}
	return none, false
}

func (c *call) match(there []itemThere) (*brought, error) {
	here, err := c.filmsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	readIDs := func(s string) (ids map[string]string) {
		_ = json.Unmarshal([]byte(s), &ids)
		return ids
	}
	series, films := finder[int64]{}, finder[*film]{}
	for _, s := range shows {
		series.add(s.show.id, append(idKeys(readIDs(s.ids)), "name:"+fold(s.title)))
	}
	episode := func(show int64, season, n int) string { return fmt.Sprint("ep:", show, "/", season, "/", n) }
	for _, f := range here {
		if f.kind != "Episode" {
			films.add(f, filmKeys(f.path, f.title, "", f.year, readIDs(f.ids)))
			continue
		}
		keys := pathKeys(f.path, 3)
		for n := f.episode; n > 0 && n <= max(f.last, f.episode); n++ {
			keys = append(keys, episode(f.show.id, f.season, n))
		}
		films.add(f, keys)
	}
	theirSeries := map[string]int64{}
	b := &brought{at: time.Now()}
	missing := []obj{}
	lost, seen, episodes, going, favorites := 0, 0, 0, 0, 0
	for _, i := range there {
		if i.Type != "Series" {
			continue
		}
		id, ok := series.find(append(idKeys(i.ProviderIDs), "name:"+fold(i.Name)))
		if !ok {
			continue
		}
		theirSeries[i.ID] = id
		if s := slices.IndexFunc(shows, func(s *film) bool { return s.show.id == id }); i.UserData.IsFavorite && !shows[s].favorite {
			b.shows = append(b.shows, id)
			favorites++
		}
	}
	had := map[int64]bool{}
	for _, i := range there {
		if i.Type != "Movie" && i.Type != "Episode" || !i.marked() {
			continue
		}
		var keys []string
		if i.Type == "Movie" {
			keys = filmKeys(i.Path, i.Name, i.OriginalTitle, i.ProductionYear, i.ProviderIDs)
		} else {
			keys = pathKeys(i.Path, 3)
			id, ok := theirSeries[i.SeriesID]
			if !ok {
				id, ok = series.find([]string{"name:" + fold(i.SeriesName)})
			}
			if ok && i.ParentIndexNumber != nil && i.IndexNumber != nil {
				keys = append(keys, episode(id, *i.ParentIndexNumber, *i.IndexNumber))
			}
		}
		f, ok := films.find(keys)
		if !ok {
			if lost++; len(missing) < mostMissing {
				o := obj{"title": clean(i.Name, 300)}
				if i.Type == "Episode" {
					o["show"] = clean(i.SeriesName, 300)
				} else if i.ProductionYear > 0 {
					o["year"] = i.ProductionYear
				}
				missing = append(missing, o)
			}
			continue
		}
		if had[f.id] { // two copies there of one here
			continue
		}
		m, ok := i.over(f)
		if !ok {
			continue
		}
		had[f.id] = true
		b.marks = append(b.marks, m)
		switch {
		case m.seen && !f.seen && f.kind == "Episode":
			episodes++
		case m.seen && !f.seen:
			seen++
		}
		if m.position > 0 && m.position != f.position {
			going++
		}
		if m.favorite && !f.favorite {
			favorites++
		}
	}
	b.plan = obj{"seen": seen, "episodes": episodes, "going": going, "favorites": favorites, "missing": lost, "missingList": missing}
	return b, nil
}

// over is what f's mark becomes with theirs over it. Nothing for false.
func (i itemThere) over(f *film) (mark, bool) {
	u := i.UserData
	m := mark{f.id, f.seen, f.position, f.plays, f.played, f.favorite}
	played := int64(0)
	if t, err := time.Parse(time.RFC3339, u.LastPlayedDate); err == nil {
		played = min(max(t.Unix(), 0), time.Now().Unix())
	}
	if at := float64(u.PlaybackPositionTicks) / ticksPerSecond; !f.seen && (f.position == 0 || played > f.played) {
		m.seen = u.Played
		if m.position = 0; at > 0 && at < 1e6 {
			m.position = at
		}
	}
	m.plays = max(m.plays, min(u.PlayCount, 1e6))
	if m.seen {
		m.plays = max(m.plays, 1)
	}
	m.played = max(m.played, played)
	m.favorite = f.favorite || u.IsFavorite
	return m, m != mark{f.id, f.seen, f.position, f.plays, f.played, f.favorite}
}

// ---- from the web ----

func (l *library) bringState(w http.ResponseWriter, r *http.Request) {
	server, err := l.setting(r.Context(), "jellyfin")
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, obj{"server": server})
}

func (l *library) bringRead(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Server   string `json:"server"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	user := l.User(r)
	server, err := l.setting(r.Context(), "jellyfin")
	if err != nil {
		l.Error(w, err)
		return
	}
	if user.Admin {
		if server, err = theirAddress(req.Server); err != nil {
			l.Fail(w, http.StatusBadRequest, err.Error())
			return
		}
	} else if server == "" { // Browsy asks no address just anyone gives
		l.Fail(w, http.StatusForbidden, "An admin has to do this first, to say which server it is.")
		return
	}
	if req.Username == "" || len(req.Username)+len(req.Password) > 1000 {
		l.Fail(w, http.StatusBadRequest, "Give your username and password on that server.")
		return
	}
	tried, ok := l.brings.wrong.Begin(fmt.Sprint("by:", user.ID), "for:"+strings.ToLower(req.Username))
	if !ok {
		l.Fail(w, http.StatusTooManyRequests, "Too many tries that failed. Wait a few minutes.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), bringFor)
	defer cancel()
	j := newJellyfin(server)
	err = j.login(ctx, req.Username, req.Password)
	tried(err != nil)
	var there []itemThere
	if err == nil {
		there, err = j.all(ctx)
		out, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		_ = j.ask(out, "POST", "/Sessions/Logout", nil, nil)
		done()
	}
	if err != nil {
		l.Fail(w, http.StatusBadGateway, err.Error())
		return
	}
	if user.Admin {
		if err := l.set(r.Context(), "jellyfin", server); err != nil {
			l.Error(w, err)
			return
		}
	}
	b, err := (&call{library: l, w: w, r: r, user: user}).match(there)
	if err != nil {
		l.Error(w, err)
		return
	}
	l.brings.put(user.ID, b)
	l.JSON(w, http.StatusOK, b.plan)
}

func (l *library) bringSave(w http.ResponseWriter, r *http.Request) {
	user := l.User(r)
	b := l.brings.take(user.ID)
	if b == nil {
		l.Fail(w, http.StatusConflict, "That was too long ago. Look again what would come.")
		return
	}
	tx, err := l.DB().BeginTx(r.Context(), nil)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer tx.Rollback()
	for _, m := range b.marks {
		// One gone meanwhile is left out. What is newer here stays.
		_, err = tx.ExecContext(r.Context(), `INSERT INTO movies_marks(user_id, film_id, position, seen, plays, played, favorite)
			SELECT ?, id, ?, ?, ?, nullif(?, 0), ? FROM movies_films WHERE id = ?
			ON CONFLICT (user_id, film_id) DO UPDATE SET position = CASE WHEN movies_marks.seen THEN 0 ELSE excluded.position END, seen = max(seen, excluded.seen),
				plays = max(plays, excluded.plays), played = nullif(max(coalesce(played, 0), coalesce(excluded.played, 0)), 0), favorite = max(favorite, excluded.favorite)
			WHERE coalesce(movies_marks.played, 0) <= ?`,
			user.ID, m.position, m.seen, m.plays, m.played, m.favorite, m.film, cmp.Or(m.played, b.at.Unix()))
		if err != nil {
			l.Error(w, err)
			return
		}
	}
	for _, id := range b.shows {
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO movies_show_marks(user_id, show_id, favorite) SELECT ?, id, 1 FROM movies_shows WHERE id = ?
			ON CONFLICT (user_id, show_id) DO UPDATE SET favorite = 1`, user.ID, id); err != nil {
			l.Error(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		l.Error(w, err)
		return
	}
	defer l.brought(r.Context(), user.ID)
	for _, m := range b.marks {
		if m.seen && m.played > 0 {
			if err := l.saw(r.Context(), user.ID, m.film, time.Unix(m.played, 0)); err != nil {
				l.Error(w, err)
				return
			}
		}
	}
	l.JSON(w, http.StatusOK, b.plan)
}
