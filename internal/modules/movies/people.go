package movies

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// Who is in a film, what else of theirs is here, and the rest of what The
// Movie Database says of it.

// more is what is read of an answer besides the first things: see aboutIn.
type more struct {
	Countries []struct {
		Code string `json:"iso_3166_1"`
	} `json:"production_countries"`
	Studios []struct {
		Name string `json:"name"`
	} `json:"production_companies"`
	Networks []struct {
		Name string `json:"name"`
	} `json:"networks"`
	Set     *set `json:"belongs_to_collection"`
	Credits struct {
		Cast []tmdbCredit `json:"cast"`
		Crew []tmdbCredit `json:"crew"`
	} `json:"credits"`
	AllCredits struct {
		Cast []tmdbCredit `json:"cast"`
		Crew []tmdbCredit `json:"crew"`
	} `json:"aggregate_credits"`
	Creators []tmdbCredit `json:"created_by"`
	Videos   struct {
		Results []struct {
			Key      string `json:"key"`
			Site     string `json:"site"`
			Type     string `json:"type"`
			Lang     string `json:"iso_639_1"`
			Official bool   `json:"official"`
		} `json:"results"`
	} `json:"videos"`
	Status  string `json:"status"`
	NextOne *struct {
		Season int    `json:"season_number"`
		Number int    `json:"episode_number"`
		Name   string `json:"name"`
		Aired  string `json:"air_date"`
	} `json:"next_episode_to_air"`
	Seasons []struct {
		Number   int    `json:"season_number"`
		Episodes int    `json:"episode_count"`
		Aired    string `json:"air_date"`
	} `json:"seasons"`
}

type tmdbCredit struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Character string `json:"character"`
	Job       string `json:"job"`
	Picture   string `json:"profile_path"`
	Roles     []struct {
		Character string `json:"character"`
	} `json:"roles"`
	Jobs []struct {
		Job string `json:"job"`
	} `json:"jobs"`
}

// What people do that is shown, and how it is called here.
var jobs = map[string]string{"Director": "Director", "Writer": "Writer", "Screenplay": "Writer", "Novel": "Writer", "Creator": "Creator"}

const mostCast = 30

var youTube = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

func (x more) into(out *said, lang string) {
	for _, c := range x.Countries {
		if len(c.Code) == 2 && len(out.Countries) < 10 {
			out.Countries = append(out.Countries, clean(c.Code, 2))
		}
	}
	for _, s := range append(x.Networks, x.Studios...) {
		if n := clean(s.Name, 100); n != "" && len(out.Studios) < 6 && !slices.Contains(out.Studios, n) {
			out.Studios = append(out.Studios, n)
		}
	}
	if x.Set != nil && x.Set.ID > 0 {
		out.Set = set{x.Set.ID, clean(x.Set.Name, 200)}
	}
	// The trailer in the language comes before the official one in English.
	best := 0
	for _, v := range x.Videos.Results {
		n := 1
		if v.Lang == lang {
			n += 4
		}
		if v.Type == "Trailer" {
			n += 2
		}
		if v.Official {
			n++
		}
		if v.Site == "YouTube" && (v.Type == "Trailer" || v.Type == "Teaser") && youTube.MatchString(v.Key) && n > best {
			best, out.Trailer = n, v.Key
		}
	}
	out.People = x.people()
	out.Ended = x.Status == "Ended" || x.Status == "Canceled"
	if n := x.NextOne; n != nil && isDay(n.Aired) {
		out.Next = coming{n.Season, n.Number, clean(n.Name, 300), n.Aired}
	}
	for _, s := range x.Seasons {
		if out.All == nil {
			out.All = map[int]run{}
		}
		r := run{Episodes: s.Episodes}
		if isDay(s.Aired) {
			r.Aired = s.Aired
		}
		out.All[s.Number] = r
	}
}

func (x more) people() (out []credit) {
	add := func(c tmdbCredit, job, role string) {
		name := clean(c.Name, 200)
		if c.ID <= 0 || name == "" || slices.ContainsFunc(out, func(o credit) bool { return o.ID == c.ID && o.Job == job }) {
			return
		}
		out = append(out, credit{c.ID, name, job, clean(role, 200), aPicture(c.Picture)})
	}
	for _, c := range x.Creators {
		add(c, "Creator", "")
	}
	crew := append(x.Credits.Crew, x.AllCredits.Crew...)
	for _, want := range []string{"Director", "Writer"} {
		if want == "Director" && len(x.AllCredits.Crew) > 0 { // a series has one for each episode
			continue
		}
		for _, c := range crew {
			does := jobs[c.Job]
			for _, j := range c.Jobs {
				does = cmp.Or(does, jobs[j.Job])
			}
			if does == want && len(out) < 12 {
				add(c, want, "")
			}
		}
	}
	made := len(out)
	for _, c := range append(x.Credits.Cast, x.AllCredits.Cast...) {
		if len(out)-made >= mostCast {
			break
		}
		role := c.Character
		if len(c.Roles) > 0 {
			role = c.Roles[0].Character
		}
		add(c, "Actor", role)
	}
	return out
}

func (l *library) keepPeople(ctx context.Context, kind string, item int64, people []credit) error {
	tx, err := l.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM movies_credits WHERE kind = ? AND item = ?`, kind, item); err != nil {
		return err
	}
	for i, p := range people {
		if _, err := tx.ExecContext(ctx, `INSERT INTO movies_people(id, name, picture) VALUES (?, ?, ?) ON CONFLICT (id) DO UPDATE SET name = excluded.name, picture = excluded.picture`, p.ID, p.Name, p.Picture); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO movies_credits(kind, item, person, job, role, place) VALUES (?, ?, ?, ?, ?, ?)`, kind, item, p.ID, p.Job, p.Role, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// person is someone, with what they did in one film or series.
type person struct {
	id                 int64
	uid, name, picture string
	job, role          string
}

// peopleIn are those of a film or a series; an episode's are its series'.
func (l *library) peopleIn(ctx context.Context, f *film) ([]person, error) {
	kind, item := f.online()
	return l.peopleOf(ctx, `SELECT p.id, p.uid, p.name, p.picture, c.job, c.role FROM movies_credits c JOIN movies_people p ON p.id = c.person
		WHERE c.kind = ? AND c.item = ? ORDER BY c.place`, kind, item)
}

func (l *library) peopleOf(ctx context.Context, q string, args ...any) ([]person, error) {
	rows, err := l.DB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []person
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.id, &p.uid, &p.name, &p.picture, &p.job, &p.role); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// online is what movies_online calls it.
func (f *film) online() (kind string, item int64) {
	if f.kind == "Movie" {
		return "movie", f.id
	}
	return "tv", f.show.id
}

// ---- someone, as a person sees them ----

// personHere is who has that uid (or number), if they are in something the
// one asking can see, and what that is.
func (c *call) personHere(id string) (p person, fs []*film, err error) {
	n, _ := strconv.ParseInt(id, 10, 64)
	ps, err := c.peopleOf(c.r.Context(), `SELECT id, uid, name, picture, '', '' FROM movies_people WHERE uid = ? OR id = ?`, plainID(id), n)
	if err != nil {
		return p, nil, err
	}
	if len(ps) == 0 {
		return p, nil, notFound
	}
	p = ps[0]
	fs, err = c.filmsOf(c.r, isMovie+` AND f.id IN (SELECT item FROM movies_credits WHERE kind = 'movie' AND person = ?)`, p.id)
	if err != nil {
		return p, nil, err
	}
	shows, err := c.showsOf(c.r, `s.id IN (SELECT item FROM movies_credits WHERE kind = 'tv' AND person = ?)`, p.id)
	if err != nil {
		return p, nil, err
	}
	fs = append(fs, shows...)
	if len(fs) == 0 {
		return p, nil, notFound
	}
	slices.SortStableFunc(fs, func(a, b *film) int { return cmp.Compare(b.year, a.year) })
	return p, fs, nil
}

func (c *call) webPerson() (any, error) {
	p, fs, err := c.personHere(chi.URLParam(c.r, "id"))
	if err != nil {
		return nil, err
	}
	did, err := c.peopleOf(c.r.Context(), `SELECT item, kind, '', '', job, role FROM movies_credits WHERE person = ? ORDER BY place`, p.id)
	if err != nil {
		return nil, err
	}
	here := cards(fs)
	for i, f := range fs {
		kind, item := f.online()
		var as []obj
		for _, d := range did {
			if d.id == item && d.uid == kind {
				as = append(as, obj{"job": d.job, "role": d.role})
			}
		}
		here[i]["as"] = as
	}
	key, err := c.setting(c.r.Context(), "tmdb")
	return obj{"id": p.id, "name": p.name, "picture": p.picture != "", "here": here, "online": key != ""}, err
}

func (c *call) webPersonPicture() error {
	p, _, err := c.personHere(chi.URLParam(c.r, "id"))
	if err != nil {
		return err
	}
	return c.sendPerson(p)
}

func (c *call) sendPerson(p person) error {
	c.w.Header().Del("Cache-Control")
	return c.sendOnline(c.w, c.r, p.picture, "w185")
}

// ---- what isn't here ----

// away is a film or a series that isn't here.
type away struct {
	ID     int    `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Year   int    `json:"year,omitempty"`
	Role   string `json:"role,omitempty"`
	Poster string `json:"poster,omitempty"`
}

const answersFor = 30 * 24 * time.Hour

// answer is what The Movie Database says of something, kept for a while.
func (l *library) answerOf(ctx context.Context, what string, into any, read func(a asker) (any, error)) error {
	lang := l.language()
	var b string
	err := l.DB().QueryRowContext(ctx, `SELECT data FROM movies_answers WHERE what = ? AND lang = ? AND at > ?`, what, lang, time.Now().Add(-answersFor).Unix()).Scan(&b)
	if err == nil {
		return json.Unmarshal([]byte(b), into)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	key, err := l.key(ctx)
	if err != nil {
		return err
	}
	if key == "" {
		return notFound
	}
	v, err := read(asker{ctx, key, lang})
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(v)
	if _, err := l.DB().ExecContext(ctx, `INSERT INTO movies_answers(what, lang, at, data) VALUES (?, ?, ?, ?)
		ON CONFLICT (what) DO UPDATE SET lang = excluded.lang, at = excluded.at, data = excluded.data`, what, lang, time.Now().Unix(), raw); err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

type personSaid struct {
	Bio   string `json:"bio"`
	Born  string `json:"born"`
	Died  string `json:"died"`
	Place string `json:"place"`
	Films []away `json:"films"`
}

const mostAway = 60

// webPersonMore is who they are, and what they are known for that isn't here.
// Asked for only when someone wants to see it.
func (c *call) webPersonMore() (any, error) {
	p, _, err := c.personHere(chi.URLParam(c.r, "id"))
	if err != nil {
		return nil, err
	}
	var x personSaid
	err = c.answerOf(c.r.Context(), "person "+strconv.FormatInt(p.id, 10), &x, func(a asker) (any, error) { return a.person(p.id) })
	if err != nil {
		return nil, c.asked(err)
	}
	x.Films, err = c.notHere(x.Films)
	return x, err
}

// asked logs why nothing came; the page only says that.
func (c *call) asked(err error) error {
	if err != error(notFound) && c.r.Context().Err() == nil {
		slog.Warn("movies: online", "err", err)
		return refused(http.StatusBadGateway)
	}
	return err
}

func (a asker) person(id int64) (out personSaid, err error) {
	var x struct {
		Bio     string `json:"biography"`
		Born    string `json:"birthday"`
		Died    string `json:"deathday"`
		Place   string `json:"place_of_birth"`
		Credits struct {
			Cast []known `json:"cast"`
			Crew []known `json:"crew"`
		} `json:"combined_credits"`
	}
	at := "/person/" + strconv.FormatInt(id, 10)
	if err := a.ask(at, url.Values{"language": {a.lang}, "append_to_response": {"combined_credits"}}, &x); err != nil {
		return out, err
	}
	if x.Bio == "" && a.lang != "en-US" {
		var y struct {
			Bio string `json:"biography"`
		}
		if err := a.ask(at, url.Values{"language": {"en-US"}}, &y); err != nil {
			return out, err
		}
		x.Bio = y.Bio
	}
	out = personSaid{Bio: clean(x.Bio, 3000), Place: clean(x.Place, 200), Films: []away{}}
	if isDay(x.Born) {
		out.Born = x.Born
	}
	if isDay(x.Died) {
		out.Died = x.Died
	}
	all := x.Credits.Cast
	for _, k := range x.Credits.Crew {
		if jobs[k.Job] != "" {
			all = append(all, k)
		}
	}
	// The best known first: those most people gave a vote to.
	slices.SortStableFunc(all, func(a, b known) int { return cmp.Compare(b.Votes, a.Votes) })
	for _, k := range all {
		if k.Kind != "movie" && k.Kind != "tv" || k.self() || k.Adult || slices.ContainsFunc(out.Films, func(o away) bool { return o.ID == k.ID && o.Kind == k.Kind }) {
			continue
		}
		o := k.away(k.Kind)
		o.Role = clean(k.Character, 200)
		if out.Films = append(out.Films, o); len(out.Films) == mostAway {
			break
		}
	}
	return out, nil
}

type known struct {
	hit
	Kind      string `json:"media_type"`
	Character string `json:"character"`
	Job       string `json:"job"`
	Votes     int    `json:"vote_count"`
	Genres    []int  `json:"genre_ids"`
	Adult     bool   `json:"adult"`
}

// self: they were a guest in a talk show, or the news.
func (k known) self() bool {
	return k.Kind == "tv" && (slices.Contains(k.Genres, 10767) || slices.Contains(k.Genres, 10763))
}

func (h hit) away(kind string) away {
	return away{ID: h.ID, Kind: kind, Title: clean(cmp.Or(h.Title, h.Name), 300), Year: h.year(), Poster: aPicture(h.Poster)}
}

// notHere leaves out what is here and the one asking can see.
func (c *call) notHere(all []away) ([]away, error) {
	films, err := c.filmsOf(c.r, isMovie)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for kind, fs := range map[string][]*film{"movie": films, "tv": shows} {
		for _, f := range fs {
			have[kind+f.tmdb()] = true
		}
	}
	out := []away{}
	for _, a := range all {
		if !have[a.Kind+strconv.Itoa(a.ID)] {
			out = append(out, a)
		}
	}
	return out, nil
}

// tmdb is its number there; "" if it isn't known.
func (f *film) tmdb() string {
	ids := map[string]string{}
	_ = json.Unmarshal([]byte(f.ids), &ids)
	return ids["Tmdb"]
}

// awayPicture sends a poster of something that isn't here. Only of those
// Browsy itself told of, so nobody makes it fetch what they like.
func (c *call) awayPicture() error {
	p := "/" + chi.URLParam(c.r, "name")
	if aPicture(p) == "" {
		return notFound
	}
	var n int
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT COUNT(*) FROM movies_answers WHERE instr(data, ?)`, `"`+p+`"`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return notFound
	}
	c.w.Header().Del("Cache-Control")
	return c.sendOnline(c.w, c.r, p, "w342")
}

// ---- collections ----

const inSet = `f.id IN (SELECT item FROM movies_online WHERE kind = 'movie' AND part_of = ?)`

// webSets are the collections with more than one film here.
func (c *call) webSets() (any, error) {
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT part_of, json_extract(data, '$.set.name'), item, tmdb FROM movies_online WHERE kind = 'movie' AND part_of != 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	in, which, names := map[int64]int{}, map[int64]int64{}, map[int]string{}
	for rows.Next() {
		var id int
		var name string
		var item, number int64
		if err := rows.Scan(&id, &name, &item, &number); err != nil {
			return nil, err
		}
		in[item], which[item], names[id] = id, number, name
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	fs, err := c.filmsOf(c.r, `f.id IN (SELECT item FROM movies_online WHERE kind = 'movie' AND part_of != 0)`)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(fs, byYear)
	films := map[int][]*film{}
	for _, f := range fs {
		// The same film twice is one of them.
		if set := films[in[f.id]]; !slices.ContainsFunc(set, func(o *film) bool { return which[o.id] == which[f.id] }) {
			films[in[f.id]] = append(set, f)
		}
	}
	out := []obj{}
	for id, fs := range films {
		if len(fs) > 1 {
			out = append(out, obj{"id": id, "name": names[id], "films": cards(fs)})
		}
	}
	slices.SortFunc(out, func(a, b obj) int { return cmp.Compare(sortTitle(a["name"].(string)), sortTitle(b["name"].(string))) })
	return out, nil
}

func byYear(a, b *film) int { return cmp.Compare(a.year, b.year) }

// webSetMore are the films of a collection that aren't here.
func (c *call) webSetMore() (any, error) {
	id := atoi(chi.URLParam(c.r, "id"))
	fs, err := c.filmsOf(c.r, inSet, id)
	if err != nil {
		return nil, err
	}
	if id == 0 || len(fs) == 0 {
		return nil, notFound
	}
	var all []away
	err = c.answerOf(c.r.Context(), "set "+strconv.Itoa(id), &all, func(a asker) (any, error) {
		var x struct {
			Parts []hit `json:"parts"`
		}
		if err := a.ask("/collection/"+strconv.Itoa(id), url.Values{"language": {a.lang}}, &x); err != nil {
			return nil, err
		}
		out := []away{}
		for _, h := range x.Parts[:min(len(x.Parts), 100)] {
			out = append(out, h.away("movie"))
		}
		slices.SortStableFunc(out, func(a, b away) int { return cmp.Compare(a.Year, b.Year) })
		return out, nil
	})
	if err != nil {
		return nil, c.asked(err)
	}
	return c.notHere(all)
}

// ---- the page of a film or a series ----

// webAbout adds to the page what The Movie Database says of it.
func (c *call) webAbout(f *film, o obj) error {
	kind, item := f.online()
	s, tmdb, err := c.saidOf(c.r.Context(), kind, item)
	if err != nil {
		return err
	}
	ids := map[string]string{}
	if err := json.Unmarshal([]byte(f.ids), &ids); err != nil {
		return err
	}
	if f.kind != "Episode" && f.kind != "Season" {
		links := obj{}
		if id := ids["Imdb"]; strings.HasPrefix(id, "tt") {
			links["imdb"] = id
		}
		if id := cmp.Or(atoi(ids["Tmdb"]), tmdb); id > 0 {
			links["tmdb"] = kind + "/" + strconv.Itoa(id)
		}
		for k, v := range map[string]string{"original": s.Original, "released": s.Released, "trailer": s.Trailer} {
			if v != "" {
				o[k] = v
			}
		}
		if len(s.Countries) > 0 {
			o["countries"] = s.Countries
		}
		if len(s.Studios) > 0 {
			o["studios"] = s.Studios
		}
		o["links"] = links
	}
	if kind == "tv" && f.kind != "Episode" && tmdb > 0 {
		o["ended"] = s.Ended
		if s.Next.Aired != "" {
			o["coming"] = s.Next
		}
	}
	people, err := c.peopleIn(c.r.Context(), f)
	if err != nil {
		return err
	}
	who := []obj{}
	for _, p := range people {
		who = append(who, obj{"id": p.id, "name": p.name, "job": p.job, "role": p.role, "picture": version(p.picture, 0)})
		if p.picture == "" {
			delete(who[len(who)-1], "picture")
		}
	}
	o["people"] = who
	if s.Set.ID > 0 && f.kind == "Movie" {
		fs, err := c.filmsOf(c.r, inSet, s.Set.ID)
		if err != nil {
			return err
		}
		slices.SortStableFunc(fs, byYear)
		o["set"] = obj{"id": s.Set.ID, "name": s.Set.Name, "films": cards(fs)}
	}
	return nil
}

// ---- for the apps ----

// withPeople adds who is in it, and where to find its trailer.
func (c *call) withPeople(f *film, out obj) error {
	people, err := c.peopleIn(c.r.Context(), f)
	if err != nil {
		return err
	}
	all := []obj{}
	for _, p := range people {
		o := obj{"Name": p.name, "Id": p.uid, "Role": p.role, "Type": p.job, "ImageBlurHashes": obj{}}
		if p.picture != "" {
			o["PrimaryImageTag"] = c.tagOf(p.picture, 0)
		}
		all = append(all, o)
	}
	out["People"] = all
	if f.kind == "Episode" {
		return nil
	}
	kind, item := f.online()
	s, _, err := c.saidOf(c.r.Context(), kind, item)
	if err != nil {
		return err
	}
	studios := []obj{}
	for _, n := range s.Studios {
		studios = append(studios, obj{"Name": n, "Id": hashID("studio " + fold(n))})
	}
	out["Studios"] = studios
	if s.Original != "" {
		out["OriginalTitle"] = s.Original
	}
	if s.Trailer != "" {
		out["RemoteTrailers"] = []obj{{"Name": f.title, "Url": "https://www.youtube.com/watch?v=" + s.Trailer}}
	}
	return nil
}

func (c *call) personEntry(p person) obj {
	o := c.base(p.uid, "Person", p.name)
	o["SortName"], o["UserData"], o["PrimaryImageAspectRatio"] = fold(p.name), obj{"PlaybackPositionTicks": 0, "PlayCount": 0, "IsFavorite": false, "Played": false, "Key": p.uid, "ItemId": p.uid}, 2.0/3
	if p.picture != "" {
		o["ImageTags"] = obj{"Primary": c.tagOf(p.picture, 0)}
	}
	return o
}

// inCredits is SQL for the films, or series, with one of n people in them.
func inCredits(kind string, n int) string {
	id, in := "f.id", "movie"
	if kind == "Series" {
		id, in = "s.id", "tv"
	}
	return id + ` IN (SELECT x.item FROM movies_credits x JOIN movies_people p ON p.id = x.person WHERE x.kind = '` + in + `' AND p.uid IN (` + strings.TrimSuffix(strings.Repeat("?,", n), ",") + `))`
}

// persons are those in what the one asking can see, by name.
func (c *call) persons() (any, error) {
	cond, may, err := c.Readable(c.r)
	if err != nil {
		return nil, err
	}
	all, err := c.peopleOf(c.r.Context(), `SELECT p.id, p.uid, p.name, p.picture, '', '' FROM movies_people p WHERE p.id IN (
		SELECT x.person FROM movies_credits x JOIN movies_films f ON x.kind = 'movie' AND f.id = x.item OR x.kind = 'tv' AND f.show_id = x.item WHERE f.missing_since IS NULL AND (`+cond+`))`, may...)
	if err != nil {
		return nil, err
	}
	words := strings.Fields(fold(c.q.Get("searchterm")))
	all = slices.DeleteFunc(all, func(p person) bool {
		name := fold(p.name)
		return slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) })
	})
	slices.SortFunc(all, func(a, b person) int { return cmp.Compare(fold(a.name), fold(b.name)) })
	to, from := c.page(len(all))
	out := []obj{}
	for _, p := range all[from:to] {
		out = append(out, c.personEntry(p))
	}
	return list(out, len(all), from), nil
}
