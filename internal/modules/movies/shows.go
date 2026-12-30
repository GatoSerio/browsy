package movies

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// foundShow is a series, from the places of its episodes.
type foundShow struct {
	id               int64
	folder           folder
	key, title       string
	year             int
	dirs             []string       // its folders, and
	seasonDirs       map[string]int // those of its seasons
	nfo              module.File
	poster, backdrop module.File
	seasons          map[int]module.File // the pictures of its seasons
	said             said                // of it, online
}

func (s *foundShow) beside() string {
	b, _ := json.Marshal([]any{s.title, s.year, s.nfo, s.poster, s.backdrop, s.seasons})
	return string(b)
}

// pairEpisode takes what is the episode's from the files around it.
func (f *found) pairEpisode(named map[string][]module.File) {
	dir, own := dirOf(f.Path), stem(path.Base(f.Path))
	for _, x := range named[dir] {
		name := stem(path.Base(x.Path))
		switch e := formatOf(x.Path); {
		case e == "nfo" && strings.EqualFold(name, own):
			f.nfo = x
		case slices.Contains(pictures, e) && (strings.EqualFold(name, own+"-thumb") || strings.EqualFold(name, own) && f.poster.Path == ""):
			f.poster = x
		}
	}
	f.pairSubs(named[dir])
	for _, sub := range []string{"Subs", "subs", "Subtitles", "subtitles"} {
		f.pairSubs(named[path.Join(dir, sub)])
		for _, x := range named[path.Join(dir, sub, own)] { // a folder for each episode
			if subtitles[formatOf(x.Path)].codec != "" && len(f.subs) < 50 {
				f.subs = append(f.subs, subtitleOf(x.Path, stem(path.Base(x.Path))))
			}
		}
	}
	f.sortSubs()
}

// showsIn puts the episodes together in their series.
func showsIn(here map[place]*found) []*foundShow {
	type name struct {
		folder int64
		key    string
	}
	years := map[name][]int{}
	each := func(fn func(f *found, n name)) {
		for _, f := range here {
			if f.episode != nil {
				fn(f, name{f.folder.ID, showKey(f.episode.show, 0)})
			}
		}
	}
	each(func(f *found, n name) {
		if y := f.episode.year; y > 0 && !slices.Contains(years[n], y) {
			years[n] = append(years[n], y)
		}
	})
	shows := map[name]*foundShow{}
	var out []*foundShow
	each(func(f *found, n name) {
		e := f.episode
		year := e.year
		if year == 0 && len(years[n]) == 1 { // some of its names have the year and some don't
			year = years[n][0]
		}
		n.key = showKey(e.show, year)
		s := shows[n]
		if s == nil {
			s = &foundShow{folder: f.folder, key: n.key, title: e.show, year: year, seasonDirs: map[string]int{}, seasons: map[int]module.File{}}
			shows[n] = s
			out = append(out, s)
		}
		s.title = min(s.title, e.show) // names differ in capitals: always the same one
		if dir := path.Join(f.folder.Path, e.dir); e.dir != "" && !slices.Contains(s.dirs, dir) {
			s.dirs = append(s.dirs, dir)
		}
		if e.seasonIn != "" {
			s.seasonDirs[path.Join(f.folder.Path, e.seasonIn)] = e.season
		}
		f.show = s
	})
	return out
}

var seasonPicture = regexp.MustCompile(`(?i)^season[\s_-]?(\d{1,4}|-?specials)(?:-poster)?$`)

func (s *foundShow) pair(beside map[place][]module.File) {
	slices.Sort(s.dirs)
	take := func(into *module.File, best *int, x module.File, names []string) {
		if i := slices.Index(names, strings.ToLower(stem(path.Base(x.Path)))); i >= 0 && i < *best {
			*into, *best = x, i
		}
	}
	poster, backdrop := 100, 100
	for _, dir := range s.dirs {
		for _, x := range beside[place{s.folder.Disk, dir}] {
			name := stem(path.Base(x.Path))
			if formatOf(x.Path) == "nfo" {
				if strings.EqualFold(name, "tvshow") && s.nfo.Path == "" {
					s.nfo = x
				}
				continue
			}
			if !slices.Contains(pictures, formatOf(x.Path)) {
				continue
			}
			take(&s.poster, &poster, x, posterNames)
			take(&s.backdrop, &backdrop, x, backdropNames)
			if m := seasonPicture.FindStringSubmatch(name); m != nil {
				s.seasons[atoi(m[1])] = x // "specials" is 0
			}
		}
	}
	for dir, n := range s.seasonDirs {
		if slices.Contains(s.dirs, dir) {
			continue
		}
		best := 100
		for _, x := range beside[place{s.folder.Disk, dir}] {
			if slices.Contains(pictures, formatOf(x.Path)) {
				p := s.seasons[n]
				take(&p, &best, x, posterNames)
				if p.Path != "" {
					s.seasons[n] = p
				}
			}
		}
	}
}

// syncShows brings the series up to date, before their episodes.
func (l *library) syncShows(ctx context.Context, here map[place]*found, beside map[place][]module.File) error {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, folder_id, key, beside FROM movies_shows`)
	if err != nil {
		return err
	}
	type name struct {
		folder int64
		key    string
	}
	type kept struct {
		id     int64
		beside string
	}
	known := map[name]kept{}
	for rows.Next() {
		var n name
		var k kept
		if err := rows.Scan(&k.id, &n.folder, &n.key, &k.beside); err != nil {
			rows.Close()
			return err
		}
		known[n] = k
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	shows := showsIn(here)
	still := map[int64]bool{}
	for _, s := range shows {
		still[known[name{s.folder.ID, s.key}].id] = true
	}
	var were map[place]int64 // which series each episode was in
	for _, s := range shows {
		s.pair(beside)
		k, ok := known[name{s.folder.ID, s.key}]
		was := int64(0)
		if !ok {
			if were == nil {
				if were, err = l.seriesOf(ctx); err != nil {
					return err
				}
			}
			// Its folder has another name now: it is the same one still.
			if was = s.was(here, were); was != 0 && !still[was] {
				if _, err := l.DB().ExecContext(ctx, `UPDATE movies_shows SET folder_id = ?, key = ? WHERE id = ?`, s.folder.ID, s.key, was); err != nil {
					return err
				}
				still[was], ok, k.id, was = true, true, was, 0
			}
		}
		var tmdb int
		if ok {
			if s.said, tmdb, err = l.saidOf(ctx, "tv", k.id); err != nil {
				return err
			}
		}
		if s.id = k.id; ok && k.beside == s.beside() {
			continue
		}
		if err := l.takeShow(ctx, s, tmdb); err != nil {
			return err
		}
		if was != 0 { // only some of its episodes went to another folder yet
			if err := l.copyShow(ctx, was, s.id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *library) seriesOf(ctx context.Context) (map[place]int64, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT f.disk, f.path, f.show_id FROM movies_films f JOIN movies_shows s ON s.id = f.show_id WHERE f.missing_since IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[place]int64{}
	for rows.Next() {
		var at place
		var id int64
		if err := rows.Scan(&at.disk, &at.path, &id); err != nil {
			return nil, err
		}
		out[at] = id
	}
	return out, rows.Err()
}

// was is the series all its episodes that were known before were in; 0 if
// there is none, or several.
func (s *foundShow) was(here map[place]*found, were map[place]int64) (was int64) {
	for at, f := range here {
		if id := were[at]; f.show == s && id != 0 {
			if was != 0 && was != id {
				return 0
			}
			was = id
		}
	}
	return was
}

// copyShow gives a series what is known of another, and what people marked.
func (l *library) copyShow(ctx context.Context, from, to int64) error {
	for _, q := range []string{
		`INSERT OR IGNORE INTO movies_show_marks(user_id, show_id, favorite, want, follow, stars, stars_at) SELECT user_id, ?2, favorite, want, follow, stars, stars_at FROM movies_show_marks WHERE show_id = ?1`,
		`INSERT OR IGNORE INTO movies_online(kind, item, tmdb, picked, asked, lang, at, data, form, part_of) SELECT kind, ?2, tmdb, picked, asked, lang, at, data, form, part_of FROM movies_online WHERE kind = 'tv' AND item = ?1`,
		`INSERT OR IGNORE INTO movies_credits(kind, item, person, job, role, place) SELECT kind, ?2, person, job, role, place FROM movies_credits WHERE kind = 'tv' AND item = ?1`,
		`UPDATE movies_shows SET beside = '', locked = (SELECT locked FROM movies_shows WHERE id = ?1) WHERE id = ?2`,
	} {
		if _, err := l.DB().ExecContext(ctx, q, from, to); err != nil {
			return err
		}
	}
	return nil
}

func (l *library) takeShow(ctx context.Context, s *foundShow, tmdb int) error {
	d := details{genres: []string{}, ids: map[string]string{}}
	if s.nfo.Path != "" {
		if err := l.readNFO(s.nfo, "tvshow", &d); err != nil {
			slog.Debug("movies: nfo not read", "path", s.nfo.Path, "err", err)
		}
	}
	d.or(s.said, tmdb)
	d.pictures(s.poster, s.backdrop, s.said.Poster, s.said.Backdrop)
	for _, dir := range s.dirs {
		if kind, id := idIn(path.Base(dir)); kind != "" {
			d.ids[kind] = cmp.Or(d.ids[kind], id)
		}
	}
	if d.title == "" {
		d.title = s.title
	}
	if d.year == 0 {
		d.year = s.year
	}
	genres, _ := json.Marshal(d.genres)
	ids, _ := json.Marshal(d.ids)
	seasons := map[string]picture{}
	for n, x := range s.said.Seasons {
		if x.Poster != "" {
			seasons[strconv.Itoa(n)] = picture{Path: x.Poster}
		}
	}
	for n, x := range s.seasons {
		seasons[strconv.Itoa(n)] = picture{x.Path, x.MTime}
	}
	pics, _ := json.Marshal(seasons)
	return l.DB().QueryRowContext(ctx, `INSERT INTO movies_shows(folder_id, key, beside, title, sort_title, year, plot, genres, official, rating, ids,
			disk, poster, poster_time, backdrop, backdrop_time, seasons)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (folder_id, key) DO UPDATE SET beside = excluded.beside, title = excluded.title, sort_title = excluded.sort_title, year = excluded.year,
			plot = excluded.plot, genres = excluded.genres, official = excluded.official, rating = excluded.rating, ids = excluded.ids, disk = excluded.disk,
			poster = excluded.poster, poster_time = excluded.poster_time, backdrop = excluded.backdrop, backdrop_time = excluded.backdrop_time, seasons = excluded.seasons
		RETURNING id`,
		s.folder.ID, s.key, s.beside(), d.title, sortTitle(d.title), d.year, d.plot, genres, d.official, d.rating, ids,
		s.folder.Disk, d.poster.Path, d.poster.Time, d.backdrop.Path, d.backdrop.Time, pics).Scan(&s.id)
}

// picture is one beside a series, and its date.
type picture struct {
	Path string `json:"path"`
	Time int64  `json:"time"`
}

// ---- as a person sees them ----

func (s *film) name() string {
	if s.kind == "Episode" {
		return s.show.title + " " + s.title
	}
	return s.title
}

// asEpisode gives an episode the names and the pictures it is shown with.
func (l *library) asEpisode(f *film) {
	f.kind = "Episode"
	if f.title == "" {
		f.unnamed = true
		f.title = l.word(2) + " " + strconv.Itoa(f.episode)
		if f.episode == 0 {
			f.title, f.unnamed = stem(path.Base(f.path)), false
		}
	}
	f.sort = fmt.Sprintf("%s %04d %04d %s", f.show.title, f.season, f.episode, f.title)
}

// words are the few that apps show as they come, in the language an admin chose.
var words = map[string][4]string{
	"en": {"Season", "Specials", "Episode", "Films"},
	"pt": {"Temporada", "Especiais", "Episódio", "Filmes"},
	"es": {"Temporada", "Especiales", "Episodio", "Películas"},
	"fr": {"Saison", "Épisodes spéciaux", "Épisode", "Films"},
	"de": {"Staffel", "Extras", "Folge", "Filme"},
	"it": {"Stagione", "Speciali", "Episodio", "Film"},
}

func (l *library) word(i int) string {
	w, ok := words[l.language()[:2]]
	if !ok {
		w = words["en"]
	}
	return w[i]
}

func (l *library) seasonName(n int) string {
	if n == 0 {
		return l.word(1)
	}
	return l.word(0) + " " + strconv.Itoa(n)
}

func seasonID(show string, n int) string { return hashID("season " + show + " " + strconv.Itoa(n)) }

// tagOf is what an app shows for a picture: it changes when the picture does.
func (c *call) tagOf(p string, time int64) string {
	if isOnline(p) {
		return c.ticket(c.key) + "." + hashID(p)[:12]
	}
	return c.ticket(c.key) + "." + strconv.FormatInt(time, 36)
}

const showCols = `s.id, s.uid, d.uid, s.title, s.sort_title, s.year, s.plot, s.official, s.rating, s.genres, s.ids, s.disk, s.poster, s.poster_time, s.backdrop, s.backdrop_time, s.seasons,
	COUNT(*), SUM(NOT coalesce(m.seen, 0)), MAX(f.added_at), MAX(coalesce(m.played, 0)), `

// showsOf are the series with an episode the person asking may read, that
// also match where.
func (l *library) showsOf(r *http.Request, where string, args ...any) ([]*film, error) {
	return l.grouped(r, showCols+`0, coalesce((SELECT favorite FROM movies_show_marks x WHERE x.show_id = s.id AND x.user_id = m0.id), 0), coalesce((SELECT want FROM movies_show_marks x WHERE x.show_id = s.id AND x.user_id = m0.id), 0),
		coalesce((SELECT stars FROM movies_show_marks x WHERE x.show_id = s.id AND x.user_id = m0.id), 0)`,
		`s.id ORDER BY s.sort_title, s.year, s.id`, "Series", where, args)
}

// seasonsOf are their seasons.
func (l *library) seasonsOf(r *http.Request, where string, args ...any) ([]*film, error) {
	return l.grouped(r, showCols+`f.season, 0, 0, 0`, `s.id, f.season ORDER BY s.sort_title, s.id, f.season = 0, f.season`, "Season", where, args)
}

func (l *library) grouped(r *http.Request, cols, by, kind, where string, args []any) ([]*film, error) {
	cond, may, err := l.Readable(r)
	if err != nil {
		return nil, err
	}
	all := append(append([]any{l.User(r).ID}, may...), args...)
	rows, err := l.DB().QueryContext(r.Context(), `SELECT `+cols+`, COUNT(DISTINCT f.season) FROM movies_films f JOIN movies_shows s ON s.id = f.show_id JOIN movies_folders d ON d.id = f.folder_id
		JOIN (SELECT ? AS id) m0 LEFT JOIN movies_marks m ON m.film_id = f.id AND m.user_id = m0.id
		WHERE f.missing_since IS NULL AND (`+cond+`) AND (`+where+`) GROUP BY `+by, all...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*film{}
	for rows.Next() {
		f := &film{kind: kind}
		var genres, seasons string
		if err := rows.Scan(&f.id, &f.uid, &f.folder, &f.title, &f.sort, &f.year, &f.plot, &f.official, &f.rating, &genres, &f.ids, &f.disk,
			&f.poster, &f.posterTime, &f.backdrop, &f.backdropTime, &seasons, &f.episodes, &f.unseen, &f.added, &f.played, &f.season, &f.favorite, &f.want, &f.stars, &f.seasons); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(genres), &f.genres); err != nil {
			return nil, err
		}
		f.seen = f.unseen == 0
		f.show = show{id: f.id, uid: f.uid, title: f.title, disk: f.disk, poster: f.poster, posterTime: f.posterTime, backdrop: f.backdrop, backdropTime: f.backdropTime}
		if err := f.show.readSeasons(seasons); err != nil {
			return nil, err
		}
		if kind == "Season" {
			l.asSeason(f)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// asSeason keeps of the series only what is the season's.
func (l *library) asSeason(f *film) {
	f.uid, f.title, f.sort = seasonID(f.show.uid, f.season), l.seasonName(f.season), fmt.Sprintf("%04d", f.season)
	f.plot, f.ids, f.genres, f.rating, f.year, f.seasons = "", "{}", []string{}, 0, 0, 0
	p := f.show.seasons[f.season]
	f.poster, f.posterTime, f.backdrop = p.Path, p.Time, ""
}

func (c *call) seasonBy(uid string) (*film, error) {
	all, err := c.seasonsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		if s.uid == uid {
			return s, nil
		}
	}
	return nil, notFound
}

// counts are how many films and series each folder has for the person.
func (c *call) counts() (films, shows map[string]int, err error) {
	cond, may, err := c.Readable(c.r)
	if err != nil {
		return nil, nil, err
	}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT d.uid, SUM(f.show_id IS NULL), COUNT(DISTINCT f.show_id) FROM movies_films f
		JOIN movies_folders d ON d.id = f.folder_id WHERE f.missing_since IS NULL AND (`+cond+`) GROUP BY d.uid`, may...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	films, shows = map[string]int{}, map[string]int{}
	for rows.Next() {
		var uid string
		var n, s int
		if err := rows.Scan(&uid, &n, &s); err != nil {
			return nil, nil, err
		}
		films[uid], shows[uid] = n, s
	}
	return films, shows, rows.Err()
}

// ofShow adds to an entry what only a series, a season or an episode has.
func (c *call) ofShow(f *film, out obj) {
	if f.kind == "Series" {
		out["IsFolder"], out["ChildCount"], out["RecursiveItemCount"] = true, f.seasons, f.episodes
		out["ParentId"], out["AirDays"] = showsView(f.folder), []string{}
		return
	}
	out["SeriesId"], out["SeriesName"] = f.show.uid, f.show.title
	if f.show.poster != "" {
		out["SeriesPrimaryImageTag"] = c.tagOf(f.show.poster, f.show.posterTime)
	}
	if f.show.backdrop != "" {
		out["ParentBackdropItemId"], out["ParentBackdropImageTags"] = f.show.uid, []string{c.tagOf(f.show.backdrop, f.show.backdropTime)}
	}
	if f.kind == "Season" {
		out["IsFolder"], out["ChildCount"], out["RecursiveItemCount"] = true, f.episodes, f.episodes
		out["IndexNumber"], out["ParentId"] = f.season, f.show.uid
		return
	}
	season := seasonID(f.show.uid, f.season)
	out["SeasonId"], out["ParentId"], out["SeasonName"], out["ParentIndexNumber"] = season, season, c.seasonName(f.season), f.season
	if f.episode > 0 {
		out["IndexNumber"] = f.episode
		if f.last > f.episode {
			out["IndexNumberEnd"] = f.last
		}
	}
	if p := f.show.seasons[f.season]; p.Path != "" {
		out["ParentPrimaryImageItemId"], out["ParentPrimaryImageTag"] = season, c.tagOf(p.Path, p.Time)
	}
}

// ---- what apps ask of a series ----

func (c *call) theShow() (*film, error) {
	fs, err := c.showsOf(c.r, `s.uid = ?`, plainID(chi.URLParam(c.r, "id")))
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		return nil, notFound
	}
	return fs[0], nil
}

func (c *call) showSeasons() (any, error) {
	s, err := c.theShow()
	if err != nil {
		return nil, err
	}
	fs, err := c.seasonsOf(c.r, `s.id = ?`, s.id)
	if err != nil {
		return nil, err
	}
	if c.q.Get("isspecialseason") == "false" {
		fs = slices.DeleteFunc(fs, func(f *film) bool { return f.season == 0 })
	}
	out, err := c.entries(fs, false)
	return list(out, len(out), 0), err
}

func (c *call) showEpisodes() (any, error) {
	s, err := c.theShow()
	if err != nil {
		return nil, err
	}
	where, args := `f.show_id = ?`, []any{s.id}
	if n, err := strconv.Atoi(c.q.Get("season")); err == nil {
		where, args = where+` AND f.season = ?`, append(args, n)
	} else if id := plainID(c.q.Get("seasonid")); id != "" {
		in, err := c.seasonBy(id)
		if err != nil {
			return nil, err
		}
		where, args = where+` AND f.season = ?`, append(args, in.season)
	}
	fs, err := c.filmsOf(c.r, where, args...)
	if err != nil {
		return nil, err
	}
	at := func(param string) int {
		id := plainID(c.q.Get(param))
		return slices.IndexFunc(fs, func(f *film) bool { return f.uid == id })
	}
	if i := at("startitemid"); i >= 0 {
		fs = fs[i:]
	}
	if i := at("adjacentto"); i >= 0 {
		fs = fs[max(0, i-1):min(len(fs), i+2)]
	}
	c.sort(fs)
	to, from := c.page(len(fs))
	out, err := c.entries(fs[from:to], has(c.many("fields"), "MediaSources"))
	return list(out, len(fs), from), err
}

// nextUp is, of each series someone is in the middle of, the episode after the
// last they saw.
func (c *call) nextUp() (any, error) {
	show := plainID(c.q.Get("seriesid"))
	fs, err := c.next(c.r, show, plainID(c.q.Get("parentid")), c.q.Get("enableresumable") != "false")
	if err != nil {
		return nil, err
	}
	to, from := c.page(len(fs))
	out, err := c.entries(fs[from:to], has(c.many("fields"), "MediaSources"))
	return list(out, len(fs), from), err
}

// next finds those: of one series (its first, if none was seen), of the series
// in a folder's view, or of all. resumable: also those already begun.
func (l *library) next(r *http.Request, show, view string, resumable bool) ([]*film, error) {
	cond, may, err := l.Readable(r)
	if err != nil {
		return nil, err
	}
	me := l.User(r).ID
	where, args := `f.show_id IN (SELECT x.show_id FROM movies_films x JOIN movies_marks y ON y.film_id = x.id WHERE y.user_id = ? AND y.seen AND x.show_id IS NOT NULL)`, []any{me}
	if show != "" {
		where, args = `f.show_id = (SELECT id FROM movies_shows WHERE uid = ?)`, []any{show}
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT f.id, f.show_id, d.uid, coalesce(m.seen, 0), coalesce(m.position, 0), coalesce(m.played, 0) FROM movies_films f
		JOIN movies_folders d ON d.id = f.folder_id LEFT JOIN movies_marks m ON m.film_id = f.id AND m.user_id = ?
		WHERE f.missing_since IS NULL AND f.season > 0 AND (`+cond+`) AND `+where+` ORDER BY f.show_id, f.season, f.episode = 0, f.episode, f.sort_title, f.id`,
		append(append([]any{me}, may...), args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type candidate struct {
		id, played int64
		position   float64
	}
	nexts := map[int64]*candidate{} // of each series; id is 0 while there is none
	for rows.Next() {
		var id, in, played int64
		var folder string
		var seen bool
		var position float64
		if err := rows.Scan(&id, &in, &folder, &seen, &position, &played); err != nil {
			return nil, err
		}
		if view != "" && view != folder && view != showsView(folder) {
			continue
		}
		n := nexts[in]
		if n == nil {
			n = &candidate{}
			nexts[in] = n
		}
		n.played = max(n.played, played)
		if seen {
			n.id = 0
		} else if n.id == 0 {
			n.id, n.position = id, position
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var ids []any
	when := map[int64]int64{}
	for _, n := range nexts {
		if n.id != 0 && (resumable || n.position == 0) {
			ids, when[n.id] = append(ids, n.id), n.played
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	fs, err := l.filmsOf(r, `f.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, ids...)
	slices.SortStableFunc(fs, func(a, b *film) int { return cmp.Compare(when[b.id], when[a.id]) })
	return fs, err
}

// markShow marks all of a series, or of a season. Only a series can be a
// favourite, or one to watch.
func (c *call) markShow(ctx context.Context, f *film, what string, on bool) (any, error) {
	if what == "favorite" || what == "want" {
		if f.kind == "Series" {
			if what == "favorite" {
				f.favorite = on
			} else {
				f.want = on
			}
			if _, err := c.DB().ExecContext(ctx, `INSERT INTO movies_show_marks(user_id, show_id, favorite, want) VALUES (?, ?, ?, ?)
				ON CONFLICT (user_id, show_id) DO UPDATE SET favorite = excluded.favorite, want = excluded.want`, c.user.ID, f.id, f.favorite, f.want); err != nil {
				return nil, err
			}
		}
		return f.mark(), nil
	}
	if err := c.setSeen(ctx, c.r, f, on); err != nil {
		return nil, err
	}
	f.seen, f.unseen = on, f.episodes
	if on {
		f.unseen = 0
	}
	return f.mark(), nil
}

func (l *library) setSeen(ctx context.Context, r *http.Request, f *film, on bool) error {
	cond, may, err := l.Readable(r)
	if err != nil {
		return err
	}
	where, args := `f.show_id = ?`, append([]any{l.User(r).ID, on, on}, append(may, f.show.id)...)
	if f.kind == "Season" {
		where, args = where+` AND f.season = ?`, append(args, f.season)
	}
	_, err = l.DB().ExecContext(ctx, `INSERT INTO movies_marks(user_id, film_id, position, seen, plays)
		SELECT ?, f.id, 0, ?, ? FROM movies_films f WHERE f.missing_since IS NULL AND (`+cond+`) AND `+where+`
		ON CONFLICT (user_id, film_id) DO UPDATE SET position = 0, seen = excluded.seen, plays = CASE WHEN excluded.seen THEN max(plays, 1) ELSE 0 END`, args...)
	return err
}
