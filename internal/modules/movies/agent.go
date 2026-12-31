package movies

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// What AI agents may do here (module.Tool): look, change the person's list of
// what to watch and their favourites, and suggest which film a file is and
// where it goes. The last two are an admin's, as in Tidy up.

const (
	suggestWhich = "which"
	suggestPlace = "place"

	mostTitles = 20
	mostMarked = 200
	mostWhich  = 50 // each is asked about at The Movie Database
)

func (l *library) tools() []module.Tool {
	id := module.Schema{"type": "string", "description": "The id of a film or a series."}
	lang := func(about string) module.Schema { return module.Text(about + " Two or three letters: pt, en…") }
	does := func(fn func(*call, json.RawMessage) (any, error)) func(*http.Request, json.RawMessage) (any, error) {
		return func(r *http.Request, args json.RawMessage) (any, error) { return fn(l.callOf(r), args) }
	}
	why := module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are.")}
	suggested := func(key string, of module.Schema, most int, must ...string) module.Schema {
		of["id"], of["why"] = module.Schema{"type": "string"}, module.Text("Only if this one has a reason of its own.")
		return module.Object(module.Schema{"title": why["title"], "why": why["why"], key: module.List(module.Object(of, append(must, "id")...), "At most "+strconv.Itoa(most)+".")}, "title", "why", key)
	}
	return []module.Tool{
		{Name: "overview", Title: "The film library at a glance", Args: module.Object(module.Schema{}), Do: does((*call).tellAll),
			About: "Tells how many films, series and episodes there are, their genres and decades, what is lacking, and what the person may change. Start here."},
		{Name: "find", Title: "Find films and series", Finds: true, Lately: map[string]module.Schema{"added": {"sort": "added"}}, Do: does((*call).tellFilms),
			About: "Lists films and series, and what the person did with each. Everything asked for must fit. Good for choosing something to watch.",
			Args: module.Object(module.Page(module.Schema{
				"text":      module.Text("Words in the title."),
				"kind":      module.OneOf("Only films, or only series.", "film", "series"),
				"genre":     module.Text("A genre, as overview writes it."),
				"person":    module.Text("Someone who is in it or made it: their name, or a part."),
				"from":      module.Number("From this year."),
				"to":        module.Number("Until this year."),
				"minutes":   module.Number("At most this long. For a series, each episode."),
				"sound":     lang("Spoken in this language."),
				"subtitles": lang("With subtitles in this language."),
				"state":     module.OneOf("What the person did with it.", module.Names(filmStates)...),
				"sort":      module.OneOf("In what order; by title unless you say.", module.Names(filmOrders)...),
			}))},
		{Name: "title", Title: "All about some films or series", Do: does((*call).tellTitles),
			About: "Tells everything known about up to 20 films or series: what it is about, who is in it, its collection, its file.",
			Args:  module.Object(module.Schema{"ids": module.List(id, "Which ones.")}, "ids")},
		{Name: "look", Title: "See some of a film", Looks: true, Do: does((*call).agentLooks),
			About: "Shows nine moments of a film or an episode, spread over it from left to right and top to bottom, in one picture for each. Good for telling what a file is when its name doesn't. The last often has the credits. At most 4 at a time.",
			Args:  module.Object(module.Schema{"ids": module.List(module.Schema{"type": "string"}, "Films or episodes; not a whole series.")}, "ids")},
		{Name: "episodes", Title: "Episodes of a series", About: "Lists the episodes of a series that are here, with their files and which the person saw.", Do: does((*call).tellEpisodes),
			Args: module.Object(module.Page(module.Schema{"series": id, "season": module.Number("Only this season; 0 for specials.")}), "series")},
		{Name: "people", Title: "Actors and directors", Finds: true, About: "Lists who is in the films and series here or made them, those in most of them first.", Do: does((*call).tellPeople),
			Args: module.Object(module.Page(module.Schema{"text": module.Text("Part of the name."), "job": module.OneOf("What they did.", "actor", "director", "writer", "creator")}))},
		{Name: "history", Title: "What the person watched", Lately: map[string]module.Schema{"watched": {}}, About: "Lists what the person saw and when, the latest first, with the stars they gave (up to 5).", Do: does((*call).tellHistory),
			Args: module.Object(module.Page(module.Schema{}))},
		{Name: "to_tidy", Title: "What is lacking", Do: does((*call).tellLacks),
			About: "Lists what has something wrong or lacking. found: not found at The Movie Database. sure: may be another film. number: an episode without a number. episodes: a series with some missing. one: here more than once, the best copy first. words: no subtitles or sound in the person's languages. read: the file can't be read.",
			Args:  module.Object(module.Page(module.Schema{"what": module.OneOf("Which of them.", lacks...), "languages": module.List(lang("A language."), "For words: the languages the person understands.")}), "what")},
		{Name: "mark", Title: "Change what to watch, what was seen, favourites and stars", Writes: true, Do: does((*call).agentMarks),
			About: "Puts films or series on the person's list of what to watch or among their favourites, or takes them off, says that they saw them, or gives them stars, at once. Only as the person says. A whole series can be seen, or episodes of it. With a day, seen is also written in their diary, and goes to Trakt if they use it, as stars do.",
			Args: module.Object(module.Schema{"ids": module.List(module.Schema{"type": "string"}, "Films, series or episodes. At most 200."), "toWatch": module.Schema{"type": "boolean"}, "favorite": module.Schema{"type": "boolean"}, "seen": module.Schema{"type": "boolean"},
				"day": module.Text("With seen, for films and episodes: the day they saw it, such as 2024-01-31."), "stars": module.Schema{"type": "number", "minimum": 0, "maximum": 5, "multipleOf": 0.5, "description": "Up to 5, also halves, or 0 to take them away."}}, "ids")},
		{Name: "players", Title: "TVs to play on", Args: module.Object(module.Schema{}), Do: does(func(c *call, _ json.RawMessage) (any, error) { return obj{"players": c.screens()}, nil }),
			About: "Lists the person's TVs with Jellyfin's app for Android TV open now, and what plays there. Films play only on those. Look here before you play something."},
		{Name: "play", Title: "Play a film on a TV", Writes: true, Do: does((*call).agentPlays),
			About: "Plays a film or an episode on one of the person's TVs, at once, from where they stopped. A series goes on with the next episode they didn't see, and the ones after it. Do it only when they ask. If they have several TVs and didn't say which, ask.",
			Args:  module.Object(module.Schema{"player": module.Text("The TV's id, from players."), "id": module.Schema{"type": "string", "description": "A film, a series or an episode."}, "fromStart": module.Schema{"type": "boolean", "description": "Not from where they stopped."}}, "player", "id")},
		{Name: "control_player", Title: "Control what plays on a TV", Writes: true, Do: does((*call).agentControls),
			About: "Pauses what plays on one of the person's TVs, goes on, goes to a minute of it, or sets the volume.",
			Args: module.Object(module.Schema{"player": module.Text("The TV's id, from players."), "do": module.OneOf("What to do.", "pause", "resume", "seek", "volume"), "minute": module.Schema{"type": "number", "minimum": 0, "description": "For seek."},
				"volume": module.Schema{"type": "integer", "minimum": 0, "maximum": 100, "description": "For volume."}}, "player", "do")},
		{Name: "look_up", Title: "Look at The Movie Database", Do: does((*call).lookUp),
			About: "Asks The Movie Database for a film or series, to learn its number there for suggest_match. For admins, if the library uses it.",
			Args:  module.Object(module.Schema{"kind": module.OneOf("What it is.", "film", "series"), "text": module.Text("Its title, without the year, or its address at IMDb or The Movie Database.")}, "kind", "text")},
		{Name: "suggest_match", Title: "Suggest which film it is", Do: does((*call).suggestWhich),
			About: "Suggests which film or series something is at The Movie Database, when Browsy doesn't know or has it wrong. Its title, picture, plot and the rest then come from there. Nothing changes until the person says yes. For admins.",
			Args:  suggested("titles", module.Schema{"tmdb": module.Number("Its number at The Movie Database (see look_up).")}, mostWhich, "tmdb")},
		{Name: "suggest_place", Title: "Suggest names and folders", Do: does((*call).suggestPlace),
			About: "Suggests another name or folder for the file of a film or an episode, inside the same library folder. Its subtitles and pictures go with it. Browsy reads names like Film (2001)/Film (2001).mkv and Series (2015)/Season 1/Series - S01E02 - Title.mkv. " +
				"For what a pattern can't solve: an episode without a number, a film taken for something else. For the rest, tell the person of Tidy up in Movies, which names all of them by one pattern. Nothing changes until the person says yes. For admins.",
			Args: suggested("files", module.Schema{"to": module.Text("The whole new path on its disk, folders and ending too, as file is written.")}, 500, "to")},
	}
}

func (l *library) suggests() map[string]module.Suggests {
	do := func(fn func(*call, module.Suggested) (string, error)) func(*http.Request, module.Suggested) (string, error) {
		return func(r *http.Request, s module.Suggested) (string, error) { return fn(l.callOf(r), s) }
	}
	undo := func(fn func(*call, module.Suggested, string) error) func(*http.Request, module.Suggested, string) error {
		return func(r *http.Request, s module.Suggested, was string) error { return fn(l.callOf(r), s, was) }
	}
	return map[string]module.Suggests{
		suggestWhich: {Do: do((*call).takeWhich), Undo: undo((*call).undoWhich)},
		suggestPlace: {Do: do((*call).takePlace), Undo: undo((*call).undoPlace)},
	}
}

func (l *library) callOf(r *http.Request) *call {
	return &call{library: l, r: r, q: url.Values{}, user: l.User(r)}
}

// ---- looking ----

// titles are the films and the series the person sees.
func (c *call) titles() ([]*film, error) {
	films, err := c.filmsOf(c.r, isMovie)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `1`)
	return append(films, shows...), err
}

func (c *call) titlesBy(ids []string) (map[string]*film, error) {
	all, err := c.titles()
	out := map[string]*film{}
	for _, f := range all {
		out[f.uid] = f
	}
	for _, id := range ids {
		if err == nil && out[plainID(id)] == nil {
			err = module.Refused("there is no film or series " + strconv.Quote(id))
		}
	}
	return out, err
}

// told is what an agent is told of a film, a series or an episode in a list.
func (f *film) told() obj {
	kind := map[string]string{"Movie": "film", "Series": "series", "Episode": "episode"}[f.kind]
	o := obj{"id": f.uid, "kind": kind, "title": f.title}
	put := func(k string, v any, ok bool) {
		if ok {
			o[k] = v
		}
	}
	put("year", f.year, f.year > 0)
	put("genres", f.genres, len(f.genres) > 0)
	put("minutes", minutes(f.seconds), f.seconds > 0)
	put("rating", math.Round(f.rating*10)/10, f.rating > 0)
	put("stars", float64(f.stars)/2, f.stars > 0)
	put("seen", true, f.seen)
	put("stoppedAtMinute", minutes(f.position), f.position > 0)
	put("toWatch", true, f.want)
	put("favorite", true, f.favorite)
	if f.kind == "Series" {
		o["seasons"], o["episodes"], o["unseen"] = f.seasons, f.episodes, f.unseen
	}
	if f.kind == "Episode" {
		o["season"], o["episode"] = f.season, f.episode
		put("until", f.last, f.last > f.episode)
		put("aired", f.aired, f.aired != "")
		put("title", "", f.unnamed)
	}
	return o
}

func minutes(seconds float64) int { return int(math.Round(seconds / 60)) }

func (c *call) tellAll(json.RawMessage) (any, error) {
	all, err := c.titles()
	if err != nil {
		return nil, err
	}
	films, series, episodes, wanted := 0, 0, 0, 0
	genres, decades := map[string]int{}, map[string]int{}
	for _, f := range all {
		if f.kind == "Movie" {
			films++
		} else {
			series, episodes = series+1, episodes+f.episodes
		}
		if f.want {
			wanted++
		}
		for _, g := range f.genres {
			genres[g]++
		}
		if f.year > 0 {
			decades[strconv.Itoa(f.year/10*10)]++
		}
	}
	bad, err := c.lacking(nil)
	if err != nil {
		return nil, err
	}
	without := map[string]int{}
	for _, l := range lacks {
		if l != lackWords { // depends on what they understand
			without[l] = len(bad[l])
		}
	}
	key, err := c.setting(c.r.Context(), "tmdb")
	return obj{"films": films, "series": series, "episodes": episodes, "toWatch": wanted, "genres": most(genres, 200), "decades": decades, "toTidy": without,
		"language": c.language(), "movieDatabase": key != "", "maySuggest": c.user.Admin}, err
}

// filmStates are what a person can have done with a film or a series.
var filmStates = map[string]func(*film) bool{
	"seen":      func(f *film) bool { return f.seen },
	"unseen":    func(f *film) bool { return !f.seen },
	"untouched": func(f *film) bool { return !f.seen && f.played == 0 && f.position == 0 },
	"started":   func(f *film) bool { return !f.seen && (f.position > 0 || f.kind == "Series" && f.unseen < f.episodes) },
	"toWatch":   func(f *film) bool { return f.want },
	"favorite":  func(f *film) bool { return f.favorite },
}

var filmOrders = map[string]func(a, b *film) int{
	"title":  func(a, b *film) int { return cmp.Compare(a.sort, b.sort) },
	"newest": func(a, b *film) int { return cmp.Compare(b.year, a.year) },
	"oldest": func(a, b *film) int { return cmp.Compare(a.year, b.year) },
	"added":  func(a, b *film) int { return cmp.Compare(b.added, a.added) },
	"rating": func(a, b *film) int { return cmp.Compare(b.rating, a.rating) },
	"stars":  func(a, b *film) int { return cmp.Compare(b.stars, a.stars) },
	"seen":   func(a, b *film) int { return cmp.Compare(b.played, a.played) },
}

func (c *call) tellFilms(args json.RawMessage) (any, error) {
	var a struct {
		Text, Kind, Genre, Person, Sound, Subtitles, State, Sort string
		From, To, Minutes, Limit, Offset                         int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	state, order := filmStates[a.State], filmOrders[cmp.Or(a.Sort, "title")]
	switch {
	case a.State != "" && state == nil:
		return nil, module.Refused("there is no state " + strconv.Quote(a.State))
	case order == nil:
		return nil, module.Refused("there is no sort " + strconv.Quote(a.Sort))
	case a.Kind != "" && a.Kind != "film" && a.Kind != "series":
		return nil, module.Refused("there is no kind " + strconv.Quote(a.Kind))
	}
	sound, words := langOf(a.Sound), langOf(a.Subtitles)
	if a.Sound != "" && sound == "" || a.Subtitles != "" && words == "" {
		return nil, module.Refused("write a language with two or three letters, such as pt or en")
	}
	all, err := c.titles()
	if err != nil {
		return nil, err
	}
	var in map[string]bool
	if a.Person != "" {
		if in, err = c.withPerson(a.Person); err != nil {
			return nil, err
		}
	}
	// What only their files say.
	var says map[string]*facet
	if sound != "" || words != "" || a.Minutes > 0 {
		if says, _, err = c.allFacets(); err != nil {
			return nil, err
		}
	}
	text := strings.Fields(fold(a.Text))
	all = slices.DeleteFunc(all, func(f *film) bool {
		title := fold(f.title)
		long, x := f.seconds, says[f.uid]
		if x == nil {
			x = &facet{}
		}
		if f.kind == "Series" {
			long = float64(x.Each)
		}
		return slices.ContainsFunc(text, func(w string) bool { return !strings.Contains(title, w) }) ||
			a.Kind != "" && (a.Kind == "film") != (f.kind == "Movie") ||
			a.Genre != "" && !has(f.genres, a.Genre) ||
			in != nil && !in[f.itemKey()] ||
			a.From > 0 && f.year < a.From || a.To > 0 && (f.year == 0 || f.year > a.To) ||
			a.Minutes > 0 && (long <= 0 || minutes(long) > a.Minutes) ||
			sound != "" && !slices.Contains(x.Sound, sound) || words != "" && !slices.Contains(x.Words, words) ||
			state != nil && !state(f)
	})
	slices.SortStableFunc(all, order)
	return toldPage(all, a.Limit, a.Offset, (*film).told), nil
}

func (f *film) itemKey() string {
	kind, item := f.online()
	return kind + strconv.FormatInt(item, 10)
}

func toldPage[T any](all []T, limit, offset int, tell func(T) obj) obj {
	out := []obj{}
	limit = module.HowMany(limit)
	rest := all[min(max(offset, 0), len(all)):]
	for _, x := range rest[:min(len(rest), limit)] {
		out = append(out, tell(x))
	}
	return obj{"list": out, "total": len(all), "more": len(rest) > limit}
}

// credits are who is in what, or made it: fn gets the key of the film or
// series, the name and what they did.
func (c *call) credits(fn func(item, name, job string)) error {
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT c.kind || c.item, p.name, c.job FROM movies_credits c JOIN movies_people p ON p.id = c.person ORDER BY c.kind, c.item, c.place`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item, name, job string
		if err := rows.Scan(&item, &name, &job); err != nil {
			return err
		}
		fn(item, name, job)
	}
	return rows.Err()
}

func namedLike(text string) func(name string) bool {
	words := strings.Fields(fold(text))
	return func(name string) bool {
		name = fold(name)
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) })
	}
}

func (c *call) withPerson(name string) (map[string]bool, error) {
	out, like := map[string]bool{}, namedLike(name)
	return out, c.credits(func(item, name, _ string) {
		if like(name) {
			out[item] = true
		}
	})
}

func (c *call) tellPeople(args json.RawMessage) (any, error) {
	var a struct {
		Text, Job     string
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	all, err := c.titles()
	if err != nil {
		return nil, err
	}
	here := map[string]bool{}
	for _, f := range all {
		here[f.itemKey()] = true
	}
	type someone struct {
		name string
		in   map[string]bool
		jobs map[string]int
	}
	by, like := map[string]*someone{}, namedLike(a.Text)
	err = c.credits(func(item, name, job string) {
		if job = strings.ToLower(job); !here[item] || a.Job != "" && job != a.Job || !like(name) {
			return
		}
		p := by[name]
		if p == nil {
			p = &someone{name, map[string]bool{}, map[string]int{}}
			by[name] = p
		}
		p.in[item] = true
		p.jobs[job]++
	})
	people := []*someone{}
	for _, p := range by {
		people = append(people, p)
	}
	slices.SortFunc(people, func(a, b *someone) int { return cmp.Or(len(b.in)-len(a.in), strings.Compare(a.name, b.name)) })
	return toldPage(people, a.Limit, a.Offset, func(p *someone) obj { return obj{"name": p.name, "titles": len(p.in), "as": p.jobs} }), err
}

func (c *call) tellTitles(args json.RawMessage) (any, error) {
	var a struct{ IDs []string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.IDs) == 0 || len(a.IDs) > mostTitles {
		return nil, module.Refused("ask for 1 to 20 films or series")
	}
	by, err := c.titlesBy(a.IDs)
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, id := range a.IDs {
		o, err := c.tellTitle(by[plainID(id)])
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return obj{"list": out}, nil
}

const mostLooked = 4 // each makes the server read the film in nine places

func (c *call) agentLooks(args json.RawMessage) (any, error) {
	var a struct{ IDs []string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.IDs) == 0 || len(a.IDs) > mostLooked {
		return nil, module.Refused("ask for 1 to 4 films or episodes")
	}
	told, seen := []obj{}, module.Seen{}
	for _, id := range a.IDs {
		f, err := c.filmBy(id)
		if err == error(notFound) {
			return nil, noFilm
		}
		if err != nil {
			return nil, err
		}
		o := obj{"id": id, "title": f.name(), "file": f.path}
		b, err := c.Picture(c.r, f.disk, f.path, 0)
		var no module.Refused
		switch {
		case errors.As(err, &no):
			o["picture"] = string(no)
		case err != nil:
			return nil, err
		default:
			seen.Pictures = append(seen.Pictures, b)
			o["picture"] = len(seen.Pictures)
		}
		told = append(told, o)
	}
	seen.Told = obj{"list": told}
	return seen, nil
}

func (c *call) tellTitle(f *film) (obj, error) {
	o := f.told()
	put := func(k, v string) {
		if v != "" {
			o[k] = v
		}
	}
	kind, item := f.online()
	s, tmdb, err := c.saidOf(c.r.Context(), kind, item)
	if err != nil {
		return nil, err
	}
	put("plot", f.plot)
	put("tagline", f.tagline)
	put("age", f.official)
	put("originalTitle", s.Original)
	put("released", s.Released)
	put("imdb", s.IMDB)
	put("collection", s.Set.Name)
	if tmdb > 0 {
		o["tmdb"] = tmdb
	}
	if len(s.Countries) > 0 {
		o["countries"] = s.Countries
	}
	people, err := c.peopleIn(c.r.Context(), f)
	if err != nil {
		return nil, err
	}
	cast := []string{}
	made := map[string][]string{}
	for _, p := range people {
		if p.job != "Actor" {
			made[strings.ToLower(p.job)] = append(made[strings.ToLower(p.job)], p.name)
		} else if p.role != "" {
			cast = append(cast, p.name+" ("+p.role+")")
		} else {
			cast = append(cast, p.name)
		}
	}
	if len(people) > 0 {
		o["cast"], o["madeBy"] = cast, made
	}
	if f.path != "" {
		return o, f.tellFile(o)
	}
	if tmdb > 0 {
		o["ended"] = s.Ended
		if s.Next.Aired != "" {
			o["next"] = s.Next
		}
		eps, err := c.filmsOf(c.r, `f.show_id = ?`, f.show.id)
		if err != nil {
			return nil, err
		}
		o["missing"] = append([]gap{}, knownOf{said: s, tmdb: tmdb}.missing(eps, time.Now())...)
	}
	return o, nil
}

// tellFile adds what its file is.
func (f *film) tellFile(o obj) error {
	in, subs, err := f.read()
	if err != nil {
		return err
	}
	var sound, words []string
	for _, s := range in.Streams {
		switch s.Type {
		case "audio":
			sound = append(sound, cmp.Or(s.Lang, "?"))
		case "subtitle":
			words = append(words, cmp.Or(s.Lang, "?"))
		}
	}
	for _, s := range subs {
		words = append(words, cmp.Or(s.Lang, "?"))
	}
	o["disk"], o["file"], o["bytes"] = f.disk, f.path, f.size
	if q := f.quality(); q != "" {
		o["quality"] = q
	}
	if len(in.Streams) > 0 {
		o["sound"] = append([]string{}, sound...)
	}
	if len(words) > 0 {
		o["subtitles"] = words
	}
	return nil
}

func (c *call) tellEpisodes(args json.RawMessage) (any, error) {
	var a struct {
		Series        string
		Season        *int
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	eps, err := c.filmsOf(c.r, `s.uid = ?`, plainID(a.Series))
	if err != nil {
		return nil, err
	}
	if len(eps) == 0 {
		return nil, module.Refused("there is no such series")
	}
	if a.Season != nil {
		eps = slices.DeleteFunc(eps, func(e *film) bool { return e.season != *a.Season })
	}
	out := toldPage(eps, a.Limit, a.Offset, func(e *film) obj {
		o := e.told()
		delete(o, "kind")
		delete(o, "genres")
		if err == nil {
			err = e.tellFile(o)
		}
		return o
	})
	return out, err
}

func (c *call) tellHistory(args json.RawMessage) (any, error) {
	var a struct{ Limit, Offset int }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	all, err := c.diary(c.r.Context(), c.user.ID, `1`)
	if err != nil {
		return nil, err
	}
	slices.Reverse(all)
	return toldPage(all, a.Limit, a.Offset, func(d diaryRow) obj {
		o := obj{"at": time.Unix(d.at, 0).UTC().Format(time.RFC3339), "title": d.title}
		if d.show != "" {
			o["series"], o["season"], o["episode"] = d.show, d.season, d.episode
		}
		if d.year > 0 {
			o["year"] = d.year
		}
		if d.stars > 0 {
			o["stars"] = float64(d.stars) / 2
		}
		return o
	}), nil
}

func (c *call) tellLacks(args json.RawMessage) (any, error) {
	var a struct {
		What          string
		Languages     []string
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if !slices.Contains(lacks, a.What) {
		return nil, module.Refused("there is no " + strconv.Quote(a.What) + " to tidy")
	}
	langs := []string{}
	for _, w := range a.Languages {
		if w = langOf(w); w != "" {
			langs = append(langs, w)
		}
	}
	if a.What == lackWords && len(langs) == 0 {
		return nil, module.Refused("say which languages the person understands")
	}
	all, err := c.lacking(langs)
	if err != nil {
		return nil, err
	}
	// They are as the page has them: what only it needs goes.
	plain := func(o obj) obj {
		for _, k := range []string{"what", "picture", "wide", "backdrop", "added", "seconds", "position"} {
			delete(o, k)
		}
		if k, ok := o["kind"].(string); ok {
			o["kind"] = map[string]string{"Movie": "film", "Series": "series", "Episode": "episode"}[k]
		}
		return o
	}
	return toldPage(all[a.What], a.Limit, a.Offset, func(o obj) obj {
		if copies, ok := o["copies"].([]obj); ok {
			for _, x := range copies {
				plain(x)
			}
		}
		return plain(o)
	}), nil
}

// ---- the person's own lists ----

func (c *call) agentMarks(args json.RawMessage) (any, error) {
	var a struct {
		IDs                     []string
		ToWatch, Favorite, Seen *bool
		Day                     string
		Stars                   *float64
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	switch {
	case len(a.IDs) == 0 || len(a.IDs) > mostMarked:
		return nil, module.Refused("say which: 1 to 200 at a time")
	case a.ToWatch == nil && a.Favorite == nil && a.Seen == nil && a.Stars == nil:
		return nil, module.Refused("say what to change: toWatch, favorite, seen or stars")
	case a.Stars != nil && (*a.Stars < 0 || *a.Stars > 5 || *a.Stars*2 != math.Trunc(*a.Stars*2)):
		return nil, module.Refused("stars are from 0 (none) to 5, also halves")
	case a.Day != "" && (a.Seen == nil || !*a.Seen):
		return nil, module.Refused("a day goes with seen")
	}
	var day time.Time
	if a.Day != "" {
		var err error
		if day, err = sawDay(a.Day, time.Local); err != nil {
			return nil, module.Refused("the day is one that was, such as 2024-01-31")
		}
	}
	by, err := c.titlesAnd(a.IDs)
	if err != nil {
		return nil, err
	}
	if a.Day != "" {
		for _, f := range by {
			if f.path == "" {
				return nil, module.Refused("a day is for films and episodes, not a whole series")
			}
		}
	}
	seen := []string{}
	for _, id := range a.IDs {
		f := by[plainID(id)]
		if a.Seen != nil {
			if err := c.agentSaw(f, *a.Seen, day); err != nil {
				return nil, err
			}
		}
		if a.Stars != nil {
			if err := c.setStars(f, int(*a.Stars*2)); err != nil {
				return nil, err
			}
		}
		if a.ToWatch != nil {
			if *a.ToWatch && f.seen {
				seen = append(seen, f.title)
			}
			if _, err := c.markOne(f, "want", *a.ToWatch); err != nil {
				return nil, err
			}
		}
		if a.Favorite != nil {
			if _, err := c.markOne(f, "favorite", *a.Favorite); err != nil {
				return nil, err
			}
		}
	}
	out := obj{"done": len(a.IDs)}
	if len(seen) > 0 {
		out["seenBefore"] = seen // a film that was seen isn't on the list
	}
	return out, nil
}

// titlesAnd are films and series, and episodes, by their ids.
func (c *call) titlesAnd(ids []string) (map[string]*film, error) {
	all, err := c.titles()
	if err != nil {
		return nil, err
	}
	out, here := map[string]*film{}, map[string]*film{}
	for _, f := range all {
		here[f.uid] = f
	}
	for _, id := range ids {
		f := here[plainID(id)]
		if f == nil {
			f, err = c.filmBy(id)
			if err == error(notFound) {
				err = module.Refused("there is no film, series or episode " + strconv.Quote(id))
			}
			if err != nil {
				return nil, err
			}
		}
		out[plainID(id)] = f
	}
	return out, nil
}

func (c *call) agentSaw(f *film, on bool, day time.Time) error {
	if !day.IsZero() {
		return c.sawOn(f, day)
	}
	_, err := c.markOne(f, "seen", on)
	return err
}

// ---- on a TV ----

const (
	noTV     = module.Refused("that TV isn't there: open Jellyfin's app on it")
	mostNext = 10 // episodes, one after the other
)

func onScreen(p module.Player) obj {
	o := obj{"id": p.ID, "name": p.Name, "playing": p.Playing, "volume": int(math.Round(p.Volume * 100))}
	if p.Title != "" {
		o["title"], o["atMinute"], o["minutes"] = p.Title, minutes(p.Seconds), minutes(p.Length)
		if p.Artist != "" { // or the series
			o["by"] = p.Artist
		}
	}
	return o
}

func (c *call) screens() []obj {
	out := []obj{}
	for _, p := range c.Players(c.r) {
		if strings.HasPrefix(p.ID, tvMark) {
			out = append(out, onScreen(p))
		}
	}
	return out
}

func (c *call) agentPlays(args json.RawMessage) (any, error) {
	var a struct {
		Player, ID string
		FromStart  bool
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(a.Player, tvMark) {
		return nil, noTV
	}
	f, err := c.filmBy(a.ID)
	if err == error(notFound) {
		next, e := c.next(c.r, plainID(a.ID), "", true)
		if e != nil {
			return nil, e
		}
		if len(next) == 0 {
			return nil, noFilm
		}
		f, err = next[0], nil
	}
	if err != nil {
		return nil, err
	}
	list := &module.ToPlay{Items: []string{f.uid}, Seconds: f.position}
	if a.FromStart {
		list.Seconds = 0
	}
	if f.kind == "Episode" {
		eps, err := c.filmsOf(c.r, `f.show_id = ?`, f.show.id)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(eps, func(e *film) bool { return e.id == f.id }) + 1
		for _, e := range eps[i:min(len(eps), i+mostNext)] {
			list.Items = append(list.Items, e.uid)
		}
	}
	now, err := c.TellPlayer(c.r, a.Player, module.Tell{Do: "play", List: list})
	if err != nil {
		return nil, err
	}
	return onScreen(now), nil
}

func (c *call) agentControls(args json.RawMessage) (any, error) {
	var a struct {
		Player, Do string
		Minute     float64
		Volume     *int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	what := module.Tell{Do: a.Do, To: a.Minute * 60}
	switch {
	case !strings.HasPrefix(a.Player, tvMark):
		return nil, noTV
	case !slices.Contains([]string{"pause", "resume", "seek", "volume"}, a.Do):
		return nil, module.Refused("there is no " + strconv.Quote(a.Do) + " to do")
	case a.Do == "volume" && a.Volume == nil:
		return nil, module.Refused("say how loud: 0 to 100")
	case a.Do == "volume":
		v := float64(min(max(*a.Volume, 0), 100)) / 100
		what.Volume = &v
	}
	now, err := c.TellPlayer(c.r, a.Player, what)
	if err != nil {
		return nil, err
	}
	return onScreen(now), nil
}

// ---- which film it is ----

const (
	adminsOnly = module.Refused("only an admin can change that")
	noMovieDB  = module.Refused("there is no key for The Movie Database yet")
	quietDB    = module.Refused("The Movie Database didn't answer, try again in a while")
	notSame    = module.Refused("it was changed meanwhile, and says something else now")
)

func (c *call) movieDB() (a asker, err error) {
	if !c.user.Admin {
		return a, adminsOnly
	}
	key, err := c.library.key(c.r.Context())
	if err == nil && key == "" {
		err = noMovieDB
	}
	return asker{c.r.Context(), key, c.language()}, err
}

// quiet is what an agent, or the person, is told of a failure there.
func (c *call) quiet(err error) error {
	if err == nil || c.r.Context().Err() != nil {
		return err
	}
	slog.Warn("movies: online", "err", err)
	return quietDB
}

func (h hit) told() string {
	name := clean(cmp.Or(h.Title, h.Name), 300)
	if y := h.year(); y > 0 {
		name += fmt.Sprintf(" (%d)", y)
	}
	return name
}

func (c *call) lookUp(args json.RawMessage) (any, error) {
	var a struct{ Kind, Text string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	kind := map[string]string{"film": "movie", "series": "tv"}[a.Kind]
	text := clean(a.Text, 200)
	if kind == "" || text == "" {
		return nil, module.Refused("say its title, and whether it is a film or a series")
	}
	db, err := c.movieDB()
	if err != nil {
		return nil, err
	}
	hits, err := db.which(kind, text)
	if err != nil {
		return nil, c.quiet(err)
	}
	out := []obj{}
	for _, h := range hits[:min(len(hits), 12)] {
		out = append(out, obj{"tmdb": h.ID, "title": clean(cmp.Or(h.Title, h.Name), 300), "originalTitle": clean(cmp.Or(h.Original, h.OriginalName), 300), "year": h.year(), "plot": clean(h.Plot, 400)})
	}
	return obj{"list": out}, nil
}

// A film at The Movie Database, as a suggestion writes it: "Title (1999) #5".
var atMovieDB = regexp.MustCompile(` #(\d{1,9})$`)

func numberAt(s string) int {
	if m := atMovieDB.FindStringSubmatch(s); m != nil {
		return atoi(m[1])
	}
	return 0
}

func (c *call) suggestWhich(args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Titles     []struct {
			ID, Why string
			TMDB    int
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Titles) == 0 || len(a.Titles) > mostWhich {
		return nil, module.Refused("say which: 1 to 50 at a time")
	}
	db, err := c.movieDB()
	if err != nil {
		return nil, err
	}
	all, err := c.titlesBy(nil)
	if err != nil {
		return nil, err
	}
	s := c.suggesting()
	for _, x := range a.Titles {
		f := all[plainID(x.ID)]
		if s.twice(x.ID, f != nil) {
			continue
		}
		kind, item := f.online()
		was, tmdb, err := c.saidOf(c.r.Context(), kind, item)
		if err != nil {
			return nil, err
		}
		if x.TMDB <= 0 || x.TMDB == tmdb {
			s.not(x.ID, "it is that one already")
			continue
		}
		hits, err := db.which(kind, "themoviedb.org/"+kind+"/"+strconv.Itoa(x.TMDB))
		if err != nil {
			return nil, c.quiet(err)
		}
		if len(hits) == 0 || hits[0].ID != x.TMDB {
			s.not(x.ID, "The Movie Database has nothing with that number")
			continue
		}
		it := module.Suggested{Key: f.uid, Name: f.title, Disk: f.disk, Path: f.path, Why: x.Why}
		if f.year > 0 {
			it.By = strconv.Itoa(f.year)
		}
		if f.path == "" { // a series: one of its files is what they can look at
			eps, err := c.filmsOf(c.r, `f.show_id = ?`, f.show.id)
			if err != nil {
				return nil, err
			}
			if len(eps) > 0 {
				it.Disk, it.Path = eps[0].disk, eps[0].path
			}
		}
		from := ""
		if tmdb > 0 {
			from = hit{Title: cmp.Or(was.Title, f.title), Released: cmp.Or(was.Released, dayIn(was.Year))}.told() + " #" + strconv.Itoa(tmdb)
		}
		it.Changes = []module.Change{{Field: kind, From: from, To: hits[0].told() + " #" + strconv.Itoa(x.TMDB)}}
		s.items = append(s.items, it)
	}
	return s.give(suggestWhich, a.Title, a.Why)
}

func dayIn(year int) string {
	if year == 0 {
		return ""
	}
	return strconv.Itoa(year) + "-01-01"
}

const wasPicked = "picked" // by an admin, before the suggestion was taken

func (c *call) takeWhich(s module.Suggested) (string, error) {
	var picked bool
	err := c.setWhich(s, s.Changes[0].From, s.Changes[0].To, func(is bool) { picked = is }, true)
	if picked {
		return wasPicked, err
	}
	return "", err
}

func (c *call) undoWhich(s module.Suggested, was string) error {
	return c.setWhich(s, s.Changes[0].To, s.Changes[0].From, func(bool) {}, was == wasPicked)
}

// setWhich has a film be another one at The Movie Database. pick: as if an
// admin said so; else Browsy may find another by itself.
func (c *call) setWhich(s module.Suggested, from, to string, was func(picked bool), pick bool) error {
	db, err := c.movieDB()
	if err != nil {
		return err
	}
	all, err := c.titlesBy(nil)
	if err != nil {
		return err
	}
	f := all[s.Key]
	if f == nil {
		return noFilm
	}
	kind, item := f.online()
	var tmdb int
	var picked bool
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT coalesce(max(tmdb), 0), coalesce(max(picked), 0) FROM movies_online WHERE kind = ? AND item = ?`, kind, item).Scan(&tmdb, &picked); err != nil {
		return err
	}
	if tmdb != numberAt(from) {
		return notSame
	}
	was(picked)
	x := lost{kind: kind, item: item, title: f.title, year: f.year, tmdb: numberAt(to), picked: 1, ids: map[string]string{}}
	if err := c.askAbout(c.r.Context(), db, x); err != nil {
		return c.quiet(err)
	}
	if !pick {
		if _, err := c.DB().ExecContext(context.WithoutCancel(c.r.Context()), `UPDATE movies_online SET picked = 0 WHERE kind = ? AND item = ?`, kind, item); err != nil {
			return err
		}
	}
	c.Audit(c.r, "movies_match", "", "", obj{"title": f.title, "tmdb": x.tmdb})
	c.changed()
	return nil
}

// ---- its name and folder ----

func (c *call) suggestPlace(args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Files      []struct{ ID, To, Why string }
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Files) == 0 {
		return nil, module.Refused("say which files")
	}
	if !c.user.Admin {
		return nil, adminsOnly
	}
	all, err := c.filmsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	by := map[string]*film{}
	for _, f := range all {
		by[f.uid] = f
	}
	in, err := c.folderOf(c.r.Context())
	if err != nil {
		return nil, err
	}
	s := c.suggesting()
	taken := map[place]bool{}
	for _, x := range a.Files {
		f := by[plainID(x.ID)]
		if s.twice(x.ID, f != nil) {
			continue
		}
		m, err := c.moveTo(f, in(f), x.To, false)
		if err == nil && taken[place{f.disk, strings.ToLower(m.To)}] {
			err = module.Refused("another one goes there")
		}
		var no module.Refused
		if errors.As(err, &no) {
			s.not(x.ID, string(no))
			continue
		}
		if err != nil {
			return nil, err
		}
		taken[place{f.disk, strings.ToLower(m.To)}] = true
		s.items = append(s.items, module.Suggested{Key: f.uid, Name: f.name(), Disk: f.disk, Path: f.path, Why: x.Why, Changes: m.changes()})
	}
	return s.give(suggestPlace, a.Title, a.Why)
}

// moveTo is how a film goes to a place someone wrote. Refused if it can't.
// back: it was there before, under that very name.
func (c *call) moveTo(f *film, in folder, to string, back bool) (*move, error) {
	rest, ok := strings.CutPrefix(to, in.Path+"/")
	if in.Path == "" {
		rest, ok = to, true
	}
	if !ok {
		return nil, module.Refused("it has to stay in the same library folder: " + in.Path)
	}
	parts := []string{in.Path}
	for _, p := range strings.Split(rest, "/") {
		if p = asName(p); p != "" {
			parts = append(parts, p)
		}
	}
	m := &move{ID: f.uid, Title: f.name(), Disk: f.disk, From: f.path, To: path.Join(parts...), film: f, in: in, State: stReady}
	if back {
		m.To = to
	}
	inside := strings.TrimPrefix(m.To, in.Path)
	switch {
	case len(parts) < 2:
		return nil, module.Refused("that isn't the path of a file")
	case m.To == m.From:
		return nil, module.Refused("it is there already")
	case !strings.EqualFold(path.Ext(m.To), path.Ext(m.From)):
		return nil, module.Refused("the ending of the name has to stay " + path.Ext(m.From))
	case isExtra(inside):
		return nil, module.Refused("Browsy would take it for a trailer or an extra there")
	}
	dir := path.Base(dirOf(m.To))
	m.own = dirOf(m.To) != in.Path && f.kind == "Movie" && strings.EqualFold(dir, stem(path.Base(m.To)))
	if f.kind == "Episode" {
		was, one := episodeIn(in.name(), strings.TrimPrefix(m.From, in.Path))
		if is, ok := episodeIn(in.name(), inside); one && ok {
			m.housesOf(was, is)
		}
	}
	if !c.CanWrite(c.r, m.Disk, dirOf(m.From)) || !c.CanWrite(c.r, m.Disk, dirOf(m.To)) {
		return nil, module.Refused("the person can't change that folder")
	}
	a, err := c.Audience(c.r.Context(), m.Disk, dirOf(m.From))
	if err != nil {
		return nil, err
	}
	b, err := c.Audience(c.r.Context(), m.Disk, dirOf(m.To))
	if err != nil {
		return nil, err
	}
	if a != b {
		return nil, module.Refused("other people would see it there")
	}
	videos, _, err := c.inFolder(c.r.Context(), m.Disk, dirOf(m.To))
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(m.From, m.To) && slices.ContainsFunc(videos, func(v module.File) bool { return strings.EqualFold(v.Path, m.To) }) {
		return nil, module.Refused("something has that name already")
	}
	return m, nil
}

// changes are what the person is asked about: where the file goes, and what
// it is taken for there if that is something else.
func (m *move) changes() []module.Change {
	out := []module.Change{{Field: "file", From: m.From, To: m.To}}
	reads := func(p string) (show, number string) {
		e, ok := episodeIn(m.in.name(), strings.TrimPrefix(p, m.in.Path))
		if !ok {
			return "", ""
		}
		number = fmt.Sprintf("S%02d", e.season)
		if e.first > 0 {
			number += fmt.Sprintf("E%02d", e.first)
		}
		if e.last > e.first {
			number += fmt.Sprintf("-E%02d", e.last)
		}
		return e.show, number
	}
	showWas, was := reads(m.From)
	show, is := reads(m.To)
	if showKey(showWas, 0) != showKey(show, 0) {
		out = append(out, module.Change{Field: "series", From: showWas, To: show})
	}
	if was != is {
		out = append(out, module.Change{Field: "episode", From: was, To: is})
	}
	return out
}

func (c *call) takePlace(s module.Suggested) (string, error) {
	return "", c.putAt(s, s.Changes[0].From, s.Changes[0].To, false)
}

func (c *call) undoPlace(s module.Suggested, _ string) error {
	return c.putAt(s, s.Changes[0].To, s.Changes[0].From, true)
}

func (c *call) putAt(s module.Suggested, from, to string, back bool) error {
	if !c.user.Admin {
		return adminsOnly
	}
	f, err := c.filmBy(s.Key)
	if err == error(notFound) {
		return noFilm
	}
	if err != nil {
		return err
	}
	if f.path != from {
		return notSame
	}
	in, err := c.folderOf(c.r.Context())
	if err != nil {
		return err
	}
	m, err := c.moveTo(f, in(f), to, back)
	if err != nil {
		return err
	}
	err = c.orderOne(m, f.kind == "Episode")
	c.changed()
	return err
}

// ---- making a suggestion ----

type suggesting struct {
	c     *call
	seen  map[string]bool
	out   []module.NotSuggested
	items []module.Suggested
}

func (c *call) suggesting() *suggesting {
	return &suggesting{c: c, seen: map[string]bool{}, out: []module.NotSuggested{}}
}

func (s *suggesting) not(id, why string) {
	s.out = append(s.out, module.NotSuggested{Key: id, Why: why})
}

// twice: there is nothing to say of this one, as it isn't here or was named
// before.
func (s *suggesting) twice(id string, here bool) bool {
	again := s.seen[plainID(id)]
	s.seen[plainID(id)] = true
	if !again && !here {
		s.not(id, "there is no such film")
	}
	return again || !here
}

func (s *suggesting) give(kind, title, why string) (any, error) {
	added := 0
	if len(s.items) > 0 {
		n, more, err := s.c.Suggest(s.c.r, kind, title, why, s.items)
		if err != nil {
			return nil, err
		}
		added, s.out = n, append(s.out, more...)
	}
	return obj{"suggested": added, "leftOut": s.out, "next": "The person answers in Browsy, under Suggestions."}, nil
}
