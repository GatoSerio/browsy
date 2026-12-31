package movies

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

// film is one as a person sees it, or an episode. So that all can be listed
// together, a series is one too, and so is a season: they have no file.
type film struct {
	kind                     string // Movie, Episode, Series or Season
	id                       int64
	uid, disk, path          string
	folder                   string // uid of its folder
	size, added              int64
	title, sort              string
	year                     int
	plot, tagline, official  string
	rating, seconds          float64
	genres                   []string
	ids, subs, inside        string // JSON, read when asked for
	poster, backdrop         string
	posterTime, backdropTime int64

	position float64
	seen     bool
	plays    int
	played   int64
	favorite bool
	want     bool // they mean to watch it
	stars    int  // what they think of it, 1 to 10

	show              show // of an episode, a season or a series
	season            int
	episode, last     int    // 0 if its name doesn't say; last is for a file with several
	aired             string // 2001-02-03
	unnamed           bool   // an episode nothing says the title of
	episodes, seasons int    // of a series or season: how many the person may see
	unseen            int
}

// show is what an episode says of its series.
type show struct {
	id                       int64
	uid, title, disk         string
	poster, backdrop         string
	posterTime, backdropTime int64
	seasons                  map[int]picture
}

func (s *show) readSeasons(b string) error {
	return json.Unmarshal([]byte(b), &s.seasons)
}

const filmCols = `f.id, f.uid, f.disk, f.path, d.uid, f.size, f.mtime, f.added_at, f.title, f.sort_title, f.year, f.plot, f.tagline, f.official, f.rating, f.seconds,
	f.genres, f.ids, f.subs, f.inside, f.poster, f.poster_time, f.backdrop, f.backdrop_time,
	coalesce(m.position, 0), coalesce(m.seen, 0), coalesce(m.plays, 0), coalesce(m.played, 0), coalesce(m.favorite, 0), coalesce(m.want, 0), coalesce(m.stars, 0),
	f.season, f.episode, f.episode_to, f.aired, coalesce(s.id, 0), coalesce(s.uid, ''), coalesce(s.title, ''), coalesce(s.disk, ''), coalesce(s.poster, ''), coalesce(s.poster_time, 0),
	coalesce(s.backdrop, ''), coalesce(s.backdrop_time, 0), coalesce(s.seasons, '{}')`

// The kinds of file, for filmsOf.
const (
	isMovie   = `f.show_id IS NULL`
	isEpisode = `f.show_id IS NOT NULL`
)

// films are those the person asking may read, that also match where.
func (l *library) filmsOf(r *http.Request, where string, args ...any) ([]*film, error) {
	cond, may, err := l.Readable(r)
	if err != nil {
		return nil, err
	}
	all := append(append([]any{l.User(r).ID}, may...), args...)
	rows, err := l.DB().QueryContext(r.Context(), `SELECT `+filmCols+` FROM movies_films f JOIN movies_folders d ON d.id = f.folder_id
		LEFT JOIN movies_shows s ON s.id = f.show_id LEFT JOIN movies_marks m ON m.film_id = f.id AND m.user_id = ?
		WHERE f.missing_since IS NULL AND (`+cond+`) AND (`+where+`)
		ORDER BY f.show_id IS NOT NULL, s.sort_title, s.id, f.season = 0, f.season, f.episode = 0, f.episode, f.sort_title, f.year, f.id`, all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*film{}
	for rows.Next() {
		f := &film{kind: "Movie"}
		var genres, seasons string
		var mtime int64
		if err := rows.Scan(&f.id, &f.uid, &f.disk, &f.path, &f.folder, &f.size, &mtime, &f.added, &f.title, &f.sort, &f.year, &f.plot, &f.tagline, &f.official, &f.rating, &f.seconds,
			&genres, &f.ids, &f.subs, &f.inside, &f.poster, &f.posterTime, &f.backdrop, &f.backdropTime,
			&f.position, &f.seen, &f.plays, &f.played, &f.favorite, &f.want, &f.stars,
			&f.season, &f.episode, &f.last, &f.aired, &f.show.id, &f.show.uid, &f.show.title, &f.show.disk, &f.show.poster, &f.show.posterTime,
			&f.show.backdrop, &f.show.backdropTime, &seasons); err != nil {
			return nil, err
		}
		if f.show.id != 0 {
			l.asEpisode(f)
			if err := f.show.readSeasons(seasons); err != nil {
				return nil, err
			}
		}
		if err := json.Unmarshal([]byte(genres), &f.genres); err != nil {
			return nil, err
		}
		if f.poster == "" { // a picture out of the film itself
			f.posterTime = mtime
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func plainID(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "")) }

// film is the film or episode the address names.
func (c *call) film() (*film, error) { return c.filmBy(chi.URLParam(c.r, "id")) }

// any is what the address names, a series or a season too.
func (c *call) any() (*film, error) {
	id := plainID(chi.URLParam(c.r, "id"))
	fs, err := c.filmsOf(c.r, `f.uid = ?`, id)
	if err == nil && len(fs) == 0 {
		fs, err = c.showsOf(c.r, `s.uid = ?`, id)
	}
	if err != nil {
		return nil, err
	}
	if len(fs) > 0 {
		return fs[0], nil
	}
	return c.seasonBy(id)
}

func (c *call) filmBy(uid string) (*film, error) {
	fs, err := c.filmsOf(c.r, `f.uid = ?`, plainID(uid))
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		return nil, notFound
	}
	return fs[0], nil
}

const ticksPerSecond = 10_000_000

func ticks(seconds float64) int64 { return int64(seconds * ticksPerSecond) }

func (f *film) mark() obj {
	out := obj{"PlaybackPositionTicks": ticks(f.position), "PlayCount": f.plays, "IsFavorite": f.favorite, "Played": f.seen, "Key": f.uid, "ItemId": f.uid}
	if f.played > 0 {
		out["LastPlayedDate"] = stamp(f.played)
	}
	if f.position > 0 && f.seconds > 0 {
		out["PlayedPercentage"] = min(100, f.position/f.seconds*100)
	}
	if f.episodes > 0 {
		out["UnplayedItemCount"] = f.unseen
		if f.unseen < f.episodes {
			out["PlayedPercentage"] = float64(f.episodes-f.unseen) / float64(f.episodes) * 100
		}
	}
	return out
}

// base is what every item says.
func (c *call) base(id, kind, name string) obj {
	return obj{"Name": name, "ServerId": c.server, "Id": id, "Type": kind, "ImageTags": obj{}, "BackdropImageTags": []string{}, "ImageBlurHashes": obj{},
		"ProviderIds": obj{}, "Trickplay": obj{}, "LocationType": "FileSystem", "MediaType": "Unknown", "CanDelete": false, "CanDownload": false}
}

// entry is a film in a list; whole adds what is in its file.
func (c *call) entry(f *film, whole bool) (obj, error) {
	out := c.base(f.uid, f.kind, f.title)
	ids := map[string]string{}
	if err := json.Unmarshal([]byte(f.ids), &ids); err != nil {
		return nil, err
	}
	ticket := c.ticket(c.key)
	for k, v := range map[string]any{
		"IsFolder": false, "ParentId": f.folder, "SortName": f.sort, "DateCreated": stamp(f.added), "ProviderIds": ids, "Genres": f.genres,
		"GenreItems": genreItems(f.genres), "UserData": f.mark(), "PlayAccess": "Full", "SpecialFeatureCount": 0, "LocalTrailerCount": 0,
	} {
		out[k] = v
	}
	// Posters are tall, a picture out of a film or an episode is wide.
	out["PrimaryImageAspectRatio"] = 2.0 / 3
	if f.kind == "Episode" || f.poster == "" && f.path != "" {
		out["PrimaryImageAspectRatio"] = 16.0 / 9
	}
	switch {
	case f.poster != "":
		out["ImageTags"] = obj{"Primary": c.tagOf(f.poster, f.posterTime)}
	case f.path != "":
		out["ImageTags"] = obj{"Primary": ticket + ".frame2"} // changes when they are chosen another way
	case f.kind == "Series":
		out["ImageTags"], out["PrimaryImageAspectRatio"] = obj{"Primary": ticket + ".first2"}, 16.0/9 // its first episode's
	}
	if f.path != "" {
		out["MediaType"], out["VideoType"], out["Container"], out["MediaSourceCount"] = "Video", "VideoFile", formatOf(f.path), 1
	}
	if f.kind != "Movie" {
		c.ofShow(f, out)
	}
	if f.backdrop != "" {
		out["BackdropImageTags"] = []string{c.tagOf(f.backdrop, f.backdropTime)}
	}
	if len(f.aired) > 4 {
		out["PremiereDate"], out["ProductionYear"] = f.aired+"T00:00:00.0000000Z", atoi(f.aired[:4])
	} else if f.year > 0 {
		out["ProductionYear"] = f.year
		out["PremiereDate"] = strconv.Itoa(f.year) + "-01-01T00:00:00.0000000Z"
	}
	if f.seconds > 0 {
		out["RunTimeTicks"] = ticks(f.seconds)
	}
	if f.plot != "" {
		out["Overview"] = f.plot
	}
	if f.tagline != "" {
		out["Taglines"] = []string{f.tagline}
	}
	if f.official != "" {
		out["OfficialRating"] = f.official
	}
	if f.rating > 0 {
		out["CommunityRating"] = f.rating
	}
	if whole && f.kind != "Season" {
		if err := c.withPeople(f, out); err != nil {
			return nil, err
		}
	}
	if !whole || f.path == "" {
		return out, nil
	}
	source, in, err := c.source(f)
	if err != nil {
		return nil, err
	}
	out["MediaSources"], out["MediaStreams"], out["Path"] = []obj{source}, source["MediaStreams"], source["Path"]
	chapters := []obj{}
	for _, ch := range in.Chapters {
		chapters = append(chapters, obj{"StartPositionTicks": ticks(ch.Start), "Name": ch.Name, "ImageDateModified": "0001-01-01T00:00:00.0000000Z"})
	}
	out["Chapters"] = chapters
	for _, s := range in.Streams {
		if s.Type == "video" {
			out["Width"], out["Height"], out["IsHD"] = s.Width, s.Height, s.Width >= 1260
			break
		}
	}
	return out, nil
}

func (c *call) entries(fs []*film, whole bool) ([]obj, error) {
	out := []obj{}
	for _, f := range fs {
		o, err := c.entry(f, whole)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

// ---- folders and genres ----

// showsView is what apps call the series of a folder: to them its films and
// its series are two libraries.
func showsView(folder string) string { return hashID("series of " + folder) }

func hashID(what string) string {
	sum := sha256.Sum256([]byte(what))
	return hex.EncodeToString(sum[:16])
}

func (c *call) viewOf(uid, name, kind string, n int) obj {
	o := c.base(uid, "CollectionFolder", name)
	o["CollectionType"], o["IsFolder"], o["ChildCount"], o["SortName"] = kind, true, n, fold(name)
	o["DisplayPreferencesId"] = uid
	return o
}

// myFolders are those with a film or a series the person may read.
func (c *call) myFolders() ([]obj, error) {
	all, err := c.folders(c.r.Context())
	if err != nil {
		return nil, err
	}
	films, shows, err := c.counts()
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, f := range all {
		n, s := films[f.uid], shows[f.uid]
		filmsName, showsName := f.name(), f.name()
		if n > 0 && s > 0 { // the fewer say what they are
			if n < s {
				filmsName += " (" + c.word(3) + ")"
			} else {
				showsName += " (TV)"
			}
		}
		if n > 0 {
			out = append(out, c.viewOf(f.uid, filmsName, "movies", n))
		}
		if s > 0 {
			out = append(out, c.viewOf(showsView(f.uid), showsName, "tvshows", s))
		}
	}
	return out, nil
}

func (c *call) views() (any, error) {
	out, err := c.myFolders()
	return list(out, len(out), 0), err
}

func genreID(name string) string { return hashID("genre " + fold(name)) }

func genreItems(names []string) []obj {
	out := []obj{}
	for _, n := range names {
		out = append(out, obj{"Name": n, "Id": genreID(n)})
	}
	return out
}

func (c *call) genres() (any, error) {
	fs, err := c.listed()
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, f := range fs {
		for _, g := range f.genres {
			names[fold(g)] = g
		}
	}
	var out []obj
	for _, n := range names {
		out = append(out, c.base(genreID(n), "Genre", n))
	}
	slices.SortFunc(out, func(a, b obj) int { return cmp.Compare(fold(a["Name"].(string)), fold(b["Name"].(string))) })
	page, from := c.page(len(out))
	return list(out[from:page], len(out), from), nil
}

// ---- lists ----

// filters is what the films can be chosen by; newer apps ask filters2 for some.
func (c *call) filters() (any, error) {
	fs, err := c.listed()
	if err != nil {
		return nil, err
	}
	genres, ratings, years := []string{}, []string{}, []int{}
	for _, f := range fs {
		for _, g := range f.genres {
			if !has(genres, g) {
				genres = append(genres, g)
			}
		}
		if f.official != "" && !has(ratings, f.official) {
			ratings = append(ratings, f.official)
		}
		if f.year > 0 && !slices.Contains(years, f.year) {
			years = append(years, f.year)
		}
	}
	slices.SortFunc(genres, func(a, b string) int { return cmp.Compare(fold(a), fold(b)) })
	slices.Sort(ratings)
	slices.Sort(years)
	return obj{"Genres": genres, "Tags": []string{}, "OfficialRatings": ratings, "Years": years}, nil
}

func (c *call) filters2() (any, error) {
	all, err := c.filters()
	if err != nil {
		return nil, err
	}
	genres := []obj{}
	for _, g := range all.(obj)["Genres"].([]string) {
		genres = append(genres, obj{"Name": g, "Id": genreID(g)})
	}
	return obj{"Genres": genres, "Tags": []string{}, "AudioLanguages": []obj{}, "SubtitleLanguages": []obj{}}, nil
}

// many reads a list, sent as "a,b" or "a|b" or several times.
func (c *call) many(name string) (out []string) {
	for _, v := range c.q[name] {
		for _, x := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '|' }) {
			if x = strings.TrimSpace(x); x != "" && len(out) < 1000 {
				out = append(out, x)
			}
		}
	}
	return out
}

func has(names []string, name string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
}

// page is which part of a list of n the app wants: [from:to].
func (c *call) page(n int) (to, from int) {
	from, _ = strconv.Atoi(c.q.Get("startindex"))
	from = min(max(from, 0), n)
	limit, err := strconv.Atoi(c.q.Get("limit"))
	if err != nil || limit < 0 || limit > n-from {
		limit = n - from
	}
	return from + limit, from
}

// within is what a parentId names.
type within struct {
	kind   string // "" for everything, movies, tvshows, Series or Season
	folder int64
	show   int64
	season int
}

func (c *call) within(id string) (in within, err error) {
	if id == "" {
		return in, nil
	}
	folders, err := c.folders(c.r.Context())
	if err != nil {
		return in, err
	}
	for _, f := range folders {
		switch id {
		case f.uid:
			return within{kind: "movies", folder: f.ID}, nil
		case showsView(f.uid):
			return within{kind: "tvshows", folder: f.ID}, nil
		}
	}
	shows, err := c.showsOf(c.r, `s.uid = ?`, id)
	if err != nil {
		return in, err
	}
	if len(shows) > 0 {
		return within{kind: "Series", show: shows[0].id}, nil
	}
	s, err := c.seasonBy(id)
	if err != nil {
		return in, err
	}
	return within{kind: "Season", show: s.show.id, season: s.season}, nil
}

// kinds are what the app asks for: apps ask for songs and people the same way.
func (c *call) kinds(in within) []string {
	if len(c.many("studioids"))+len(c.many("artistids")) > 0 {
		return nil
	}
	out := c.many("includeitemtypes")
	switch {
	case len(out) > 0:
	case in.kind == "movies":
		out = []string{"Movie"}
	case in.kind == "tvshows":
		out = []string{"Series"}
	case in.kind == "Series" && c.q.Get("recursive") != "true":
		out = []string{"Season"}
	case in.kind == "Series" || in.kind == "Season":
		out = []string{"Episode"}
	default:
		out = []string{"Movie", "Series", "Episode"}
	}
	if has(out, "Video") {
		out = append(out, "Movie", "Episode")
	}
	no := c.many("excludeitemtypes")
	files := has(c.many("mediatypes"), "Video")
	return slices.DeleteFunc([]string{"Movie", "Series", "Season", "Episode"}, func(k string) bool {
		return !has(out, k) || has(no, k) || len(c.many("mediatypes")) > 0 && (!files || k == "Series" || k == "Season")
	})
}

// all are the films, series, seasons and episodes the app asks for, that also
// match where, before its other filters.
func (c *call) all(where string, args ...any) ([]*film, error) {
	in, err := c.within(plainID(c.q.Get("parentid")))
	if err != nil {
		if err == error(notFound) {
			return nil, nil
		}
		return nil, err
	}
	ids, not := c.many("ids"), c.many("excludeitemids")
	var out []*film
	for _, kind := range c.kinds(in) {
		q, a := []string{"(" + where + ")"}, slices.Clone(args)
		add := func(s string, v ...any) { q, a = append(q, s), append(a, v...) }
		uid, from := `f.uid`, c.filmsOf
		switch kind {
		case "Movie":
			add(isMovie)
		case "Episode":
			add(isEpisode)
		case "Series":
			uid, from = `s.uid`, c.showsOf
		case "Season":
			from = c.seasonsOf
		}
		switch in.kind {
		case "movies", "tvshows":
			if (kind == "Movie") != (in.kind == "movies") {
				continue
			}
			add(`f.folder_id = ?`, in.folder)
		case "Series", "Season":
			if kind == "Movie" || kind == "Series" || kind == in.kind {
				continue
			}
			add(`f.show_id = ?`, in.show)
			if in.kind == "Season" {
				add(`f.season = ?`, in.season)
			}
		}
		among := func(op string, on []string) {
			if len(on) == 0 || kind == "Season" {
				return
			}
			add(uid + op + "(" + strings.TrimSuffix(strings.Repeat("?,", len(on)), ",") + ")")
			for _, x := range on {
				a = append(a, plainID(x))
			}
		}
		if who := c.many("personids"); len(who) > 0 {
			if kind == "Season" || kind == "Episode" { // people are of the whole series
				continue
			}
			add(inCredits(kind, len(who)))
			for _, x := range who {
				a = append(a, plainID(x))
			}
		}
		among(" IN ", ids)
		among(" NOT IN ", not)
		fs, err := from(c.r, strings.Join(q, " AND "), a...)
		if err != nil {
			return nil, err
		}
		if kind == "Season" && len(ids) > 0 {
			fs = slices.DeleteFunc(fs, func(f *film) bool {
				return !slices.ContainsFunc(ids, func(x string) bool { return plainID(x) == f.uid })
			})
		}
		out = append(out, fs...)
	}
	return out, nil
}

// listed are those the app asks for, in order.
func (c *call) listed() ([]*film, error) { return c.listedOf(`1`) }

func (c *call) listedOf(where string, args ...any) ([]*film, error) {
	fs, err := c.all(where, args...)
	if err != nil {
		return nil, err
	}
	if ys := c.many("years"); len(ys) > 0 {
		fs = slices.DeleteFunc(fs, func(f *film) bool { return !slices.Contains(ys, strconv.Itoa(f.year)) })
	}
	filters := c.many("filters")
	is := func(filter, param string, on func(*film) bool) {
		if has(filters, filter) || c.q.Get(param) == "true" {
			fs = slices.DeleteFunc(fs, func(f *film) bool { return !on(f) })
		} else if c.q.Get(param) == "false" {
			fs = slices.DeleteFunc(fs, on)
		}
	}
	is("IsFavorite", "isfavorite", func(f *film) bool { return f.favorite })
	is("IsPlayed", "isplayed", func(f *film) bool { return f.seen })
	is("IsUnplayed", "isunplayed", func(f *film) bool { return !f.seen })
	is("IsResumable", "isresumable", func(f *film) bool { return f.position > 0 })
	is("IsFolder", "isfolder", func(f *film) bool { return f.path == "" })
	if s := strings.Fields(fold(c.q.Get("searchterm"))); len(s) > 0 {
		fs = slices.DeleteFunc(fs, func(f *film) bool {
			in := fold(f.name()) + " " + strconv.Itoa(f.year)
			return slices.ContainsFunc(s, func(w string) bool { return !strings.Contains(in, w) })
		})
	}
	if s := fold(c.q.Get("namestartswith")); s != "" {
		fs = slices.DeleteFunc(fs, func(f *film) bool { return !strings.HasPrefix(f.sort, s) })
	}
	if s := fold(c.q.Get("namelessthan")); s != "" {
		fs = slices.DeleteFunc(fs, func(f *film) bool { return f.sort >= s })
	}
	if s := fold(c.q.Get("namestartswithorgreater")); s != "" {
		fs = slices.DeleteFunc(fs, func(f *film) bool { return f.sort < s })
	}
	if gs := append(c.q["genres"], c.many("genreids")...); len(gs) > 0 {
		fs = slices.DeleteFunc(fs, func(f *film) bool {
			return !slices.ContainsFunc(f.genres, func(g string) bool {
				return has(gs, g) || slices.Contains(gs, genreID(g)) || slices.ContainsFunc(gs, func(x string) bool { return has(strings.Split(x, "|"), g) || plainID(x) == genreID(g) })
			})
		})
	}
	if rs := append(c.q["officialratings"], c.many("officialratings")...); len(rs) > 0 {
		fs = slices.DeleteFunc(fs, func(f *film) bool { return !has(rs, f.official) })
	}
	if len(c.many("sortby")) > 0 {
		c.sort(fs)
	}
	return fs, nil
}

var orders = map[string]func(a, b *film) int{
	"sortname":             func(a, b *film) int { return cmp.Compare(a.sort, b.sort) },
	"name":                 func(a, b *film) int { return cmp.Compare(a.sort, b.sort) },
	"datecreated":          func(a, b *film) int { return cmp.Compare(a.added, b.added) },
	"datelastcontentadded": func(a, b *film) int { return cmp.Compare(a.added, b.added) },
	"dateplayed":           func(a, b *film) int { return cmp.Compare(a.played, b.played) },
	"premieredate":         func(a, b *film) int { return cmp.Compare(a.year, b.year) },
	"productionyear":       func(a, b *film) int { return cmp.Compare(a.year, b.year) },
	"communityrating":      func(a, b *film) int { return cmp.Compare(a.rating, b.rating) },
	"officialrating":       func(a, b *film) int { return cmp.Compare(a.official, b.official) },
	"runtime":              func(a, b *film) int { return cmp.Compare(a.seconds, b.seconds) },
	"playcount":            func(a, b *film) int { return cmp.Compare(a.plays, b.plays) },
}

// sort puts the films in the order asked: each sortBy with its sortOrder, or
// the last one given.
func (c *call) sort(fs []*film) {
	by, order := c.many("sortby"), c.many("sortorder")
	if len(by) > 0 && strings.EqualFold(by[0], "Random") {
		rand.Shuffle(len(fs), func(a, b int) { fs[a], fs[b] = fs[b], fs[a] })
		return
	}
	slices.SortStableFunc(fs, func(a, b *film) int {
		for i, name := range by {
			o := orders[strings.ToLower(name)]
			if o == nil {
				continue
			}
			n := o(a, b)
			if len(order) > 0 && strings.EqualFold(order[min(i, len(order)-1)], "Descending") {
				n = -n
			}
			if n != 0 {
				return n
			}
		}
		return 0
	})
}

func (c *call) items() (any, error) {
	// Right in the top there are the folders.
	if c.q.Get("parentid") == "" && c.q.Get("recursive") != "true" && len(c.many("ids"))+len(c.many("includeitemtypes")) == 0 && c.q.Get("searchterm") == "" {
		return c.views()
	}
	if ids := c.songIDs(c.many("ids")); len(ids) > 0 {
		return c.songItems(ids)
	}
	fs, err := c.listed()
	if err != nil {
		return nil, err
	}
	to, from := c.page(len(fs))
	out, err := c.entries(fs[from:to], has(c.many("fields"), "MediaSources"))
	return list(out, len(fs), from), err
}

func (c *call) item() (any, error) {
	id := plainID(chi.URLParam(c.r, "id"))
	if song := c.songID(id); song != "" {
		s, err := c.song(song)
		if err != nil {
			return nil, err
		}
		return c.songItem(s), nil
	}
	folders, err := c.myFolders()
	if err != nil {
		return nil, err
	}
	for _, f := range folders {
		if f["Id"] == id {
			return f, nil
		}
	}
	f, err := c.any()
	if err == error(notFound) {
		p, _, err := c.personHere(id)
		if err != nil {
			return nil, err
		}
		return c.personEntry(p), nil
	}
	if err != nil {
		return nil, err
	}
	return c.entry(f, true)
}

// latest are the newest films and series the person didn't see.
func (c *call) latest() (any, error) {
	if len(c.many("includeitemtypes")) == 0 || has(c.many("includeitemtypes"), "Episode") && c.q.Get("groupitems") != "false" {
		c.q["includeitemtypes"] = []string{"Movie,Series"}
	}
	fs, err := c.listed()
	if err != nil {
		return nil, err
	}
	fs = slices.DeleteFunc(fs, func(f *film) bool { return f.seen })
	slices.SortStableFunc(fs, func(a, b *film) int { return cmp.Compare(b.added, a.added) })
	if c.q.Get("limit") == "" {
		c.q.Set("limit", "20")
	}
	to, from := c.page(len(fs))
	return c.entries(fs[from:to], false)
}

func (c *call) resume() (any, error) {
	fs, err := c.listedOf(`m.position > 0`)
	if err != nil {
		return nil, err
	}
	fs = slices.DeleteFunc(fs, func(f *film) bool { return f.position == 0 }) // a series has none
	slices.SortStableFunc(fs, func(a, b *film) int { return cmp.Compare(b.played, a.played) })
	to, from := c.page(len(fs))
	out, err := c.entries(fs[from:to], false)
	return list(out, len(fs), from), err
}

// similar are films, or series, with the most genres in common.
func (c *call) similar() (any, error) {
	f, err := c.any()
	if err != nil {
		return nil, err
	}
	var fs []*film
	switch f.kind {
	case "Movie":
		fs, err = c.filmsOf(c.r, isMovie+` AND f.id != ?`, f.id)
	case "Series":
		fs, err = c.showsOf(c.r, `s.id != ?`, f.id)
	}
	if err != nil {
		return nil, err
	}
	common := func(o *film) (n int) {
		for _, g := range o.genres {
			if has(f.genres, g) {
				n++
			}
		}
		return n
	}
	fs = slices.DeleteFunc(fs, func(o *film) bool { return common(o) == 0 })
	slices.SortStableFunc(fs, func(a, b *film) int { return cmp.Compare(common(b), common(a)) })
	fs = fs[:min(len(fs), 20)]
	to, from := c.page(len(fs))
	out, err := c.entries(fs[from:to], false)
	return list(out, len(fs), from), err
}

// ---- each person's own ----

func (c *call) mark(what string, on bool) (any, error) {
	f, err := c.any()
	if err != nil {
		return nil, err
	}
	return c.markOne(f, what, on)
}

func (c *call) markOne(f *film, what string, on bool) (any, error) {
	ctx, done := background(c.r)
	defer done()
	if f.path == "" {
		return c.markShow(ctx, f, what, on)
	}
	switch {
	case what == "favorite":
		f.favorite = on
	case what == "want":
		f.want = on
	default:
		f.seen, f.position = on, 0
		if on {
			f.plays = max(f.plays, 1)
		} else {
			f.plays = 0
		}
	}
	return f.mark(), c.keep(ctx, f)
}

func (c *call) keep(ctx context.Context, f *film) error {
	_, err := c.DB().ExecContext(ctx, `INSERT INTO movies_marks(user_id, film_id, position, seen, plays, played, favorite, want) VALUES (?, ?, ?, ?, ?, nullif(?, 0), ?, ?)
		ON CONFLICT (user_id, film_id) DO UPDATE SET position = excluded.position, seen = excluded.seen, plays = excluded.plays, played = excluded.played, favorite = excluded.favorite, want = excluded.want`,
		c.user.ID, f.id, f.position, f.seen, f.plays, f.played, f.favorite, f.want && !f.seen)
	return err
}

func nameOf(p string) string { return path.Base(p) }
