package movies

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"log/slog"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/module"
	"golang.org/x/text/language"
)

// video is what can be a film: how ffprobe is to read it, and what apps are
// told it is.
var video = map[string]struct{ demuxer, kind string }{
	"mkv": {"matroska", "video/x-matroska"}, "webm": {"matroska", "video/webm"},
	"mp4": {"mov", "video/mp4"}, "m4v": {"mov", "video/mp4"}, "mov": {"mov", "video/quicktime"},
	"avi": {"avi", "video/x-msvideo"}, "wmv": {"asf", "video/x-ms-wmv"},
	"mpg": {"mpeg", "video/mpeg"}, "mpeg": {"mpeg", "video/mpeg"},
	"ts": {"mpegts", "video/mp2t"}, "m2ts": {"mpegts", "video/mp2t"},
}

// subtitles beside a film: what ffmpeg, and so the apps, call them.
var subtitles = map[string]struct{ codec, kind string }{
	"srt": {"subrip", "application/x-subrip"}, "vtt": {"webvtt", "text/vtt"},
	"ass": {"ass", "text/x-ssa"}, "ssa": {"ssa", "text/x-ssa"},
}

var pictures = []string{"jpg", "jpeg", "png", "webp"}

// The pictures of a film alone in its folder, best name first.
var (
	posterNames   = []string{"poster", "folder", "cover", "movie"}
	backdropNames = []string{"fanart", "backdrop", "background"}
)

// A film whose file is gone keeps where people were in it this long, in
// case it comes back.
const keepMissing = 90 * 24 * time.Hour

func formatOf(p string) string { return strings.TrimPrefix(strings.ToLower(path.Ext(p)), ".") }

type folder struct {
	ID     int64  `json:"id"`
	Disk   string `json:"disk"`
	Path   string `json:"path"`
	uid    string
	looked bool
}

// name is what people see: the last part of its path.
func (f folder) name() string {
	if f.Path == "" {
		return f.Disk
	}
	return path.Base(f.Path)
}

func (l *library) folders(ctx context.Context) ([]folder, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, disk, path, uid, looked FROM movies_folders ORDER BY disk, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []folder{}
	for rows.Next() {
		var f folder
		if err := rows.Scan(&f.ID, &f.Disk, &f.Path, &f.uid, &f.looked); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

type place struct{ disk, path string }

// subtitle is one beside a film.
type subtitle struct {
	Path    string `json:"path"`
	Lang    string `json:"lang,omitempty"` // three letters, as ffprobe says it
	Title   string `json:"title,omitempty"`
	Forced  bool   `json:"forced,omitempty"`
	Deaf    bool   `json:"deaf,omitempty"`
	Default bool   `json:"default,omitempty"`
}

// found is a film's file, with what is beside it.
type found struct {
	module.File
	folder           folder
	alone            bool // in its folder
	poster, backdrop module.File
	nfo              module.File
	subs             []subtitle

	episode *episode // nil for a film
	show    *foundShow
}

// beside tells whether anything beside the film changed.
func (f *found) beside() string {
	all := []any{f.alone, f.poster, f.backdrop, f.nfo, f.subs}
	if e := f.episode; e != nil {
		all = append(all, f.show.id, e.season, e.first, e.last, e.title)
	}
	b, _ := json.Marshal(all)
	return string(b)
}

// films lists the films and episodes in a folder and those inside it, and what
// else there is in each folder.
func (l *library) films(ctx context.Context, in folder) ([]*found, map[string][]module.File, error) {
	exts := []string{".nfo"}
	for e := range video {
		exts = append(exts, "."+e)
	}
	for e := range subtitles {
		exts = append(exts, "."+e)
	}
	for _, e := range pictures {
		exts = append(exts, "."+e)
	}
	files, err := l.Files(ctx, in.Disk, in.Path, exts)
	if err != nil {
		return nil, nil, err
	}
	var out []*found
	in1 := map[string]int{}             // folder → films right in it
	named := map[string][]module.File{} // folder → the rest
	for _, f := range files {
		dir := dirOf(f.Path)
		if video[formatOf(f.Path)].kind == "" {
			named[dir] = append(named[dir], f)
			continue
		}
		if inside := strings.TrimPrefix(f.Path, in.Path); !isExtra(inside) {
			in1[dir]++
			x := &found{File: f, folder: in}
			if e, ok := episodeIn(in.name(), inside); ok {
				x.episode = &e
			}
			out = append(out, x)
		}
	}
	for _, f := range out {
		dir := dirOf(f.Path)
		if f.episode != nil {
			f.pairEpisode(named)
			continue
		}
		f.alone = in1[dir] == 1 && dir != in.Path
		f.pair(named[dir])
		if f.alone {
			for _, sub := range []string{"Subs", "subs", "Subtitles", "subtitles"} {
				f.pairSubs(named[path.Join(dir, sub)])
			}
		}
		f.sortSubs()
	}
	return out, named, nil
}

func (f *found) sortSubs() {
	sort.Slice(f.subs, func(a, b int) bool { return f.subs[a].Path < f.subs[b].Path })
}

// isExtra tells what only comes with a film or a series.
func isExtra(p string) bool {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for _, d := range parts[:len(parts)-1] {
		if extraDirs[strings.ToLower(d)] {
			return true
		}
	}
	return extra.MatchString(stem(parts[len(parts)-1]))
}

// pair takes what is the film's from the other files in its folder: those
// that begin with its name and, if it is alone there, those with the usual names.
func (f *found) pair(files []module.File) {
	own := strings.ToLower(stem(path.Base(f.Path)))
	poster, backdrop := 100, 100
	better := func(best *int, into *module.File, x module.File, rank int) {
		if rank >= 0 && rank < *best {
			*best, *into = rank, x
		}
	}
	for _, x := range files {
		name := strings.ToLower(stem(path.Base(x.Path)))
		switch e := formatOf(x.Path); {
		case e == "nfo":
			if name == own || f.alone && name == "movie" && f.nfo.Path == "" {
				f.nfo = x
			}
		case slices.Contains(pictures, e):
			rank := func(names []string) int {
				if i := slices.Index(names, strings.TrimPrefix(name, own+"-")); strings.HasPrefix(name, own+"-") && i >= 0 {
					return i
				}
				if i := slices.Index(names, name); f.alone && i >= 0 {
					return 10 + i
				}
				return -1
			}
			better(&poster, &f.poster, x, rank(posterNames))
			better(&backdrop, &f.backdrop, x, rank(backdropNames))
			if name == own {
				better(&poster, &f.poster, x, 9)
			}
		}
	}
	f.pairSubs(files)
}

// pairSubs finds subtitles: "Film.pt.srt", "Film.eng.forced.srt" and, for a
// film alone in its folder, any other.
func (f *found) pairSubs(files []module.File) {
	own := stem(path.Base(f.Path))
	for _, x := range files {
		if subtitles[formatOf(x.Path)].codec == "" || len(f.subs) >= 50 {
			continue
		}
		name := stem(path.Base(x.Path))
		rest, ok := cutPrefixFold(name, own)
		if ok = ok && (rest == "" || strings.ContainsRune(".-_ [(", rune(rest[0]))); !ok {
			if !f.alone {
				continue
			}
			rest = name
		}
		f.subs = append(f.subs, subtitleOf(x.Path, rest))
	}
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// subtitleOf reads what a subtitle's name says after the film's.
func subtitleOf(p, rest string) subtitle {
	s := subtitle{Path: p}
	var other []string
	for _, w := range strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune("._ []()", r) }) {
		switch strings.ToLower(w) {
		case "forced":
			s.Forced = true
		case "sdh", "cc", "hi":
			s.Deaf = true
		case "default":
			s.Default = true
		default:
			if lang := langOf(w); lang != "" && s.Lang == "" {
				s.Lang = lang
				if strings.Contains(w, "-") { // pt-BR
					other = append(other, w)
				}
				continue
			}
			other = append(other, w)
		}
	}
	s.Title = clean(strings.Trim(strings.Join(other, " "), "- "), 100)
	return s
}

// The languages people write out in a subtitle's name.
var langNames = map[string]string{
	"portuguese": "por", "português": "por", "portugues": "por", "english": "eng", "spanish": "spa", "español": "spa",
	"french": "fra", "français": "fra", "german": "deu", "deutsch": "deu", "italian": "ita", "italiano": "ita",
}

// langOf is the three-letter code of a language: "pt", "pt-BR", "por" or
// "Portuguese". "" if w is none.
func langOf(w string) string {
	w = strings.ToLower(w)
	if l := langNames[w]; l != "" {
		return l
	}
	base, region, long := strings.Cut(w, "-")
	if len(base) != 2 && len(base) != 3 || long && len(region) != 2 && len(region) != 3 {
		return ""
	}
	t, err := language.ParseBase(base)
	if err != nil || t.ISO3() == "" {
		return ""
	}
	return t.ISO3()
}

type have struct {
	id, folder, size, mtime int64
	beside                  string
	missing                 bool
}

func (l *library) sync(ctx context.Context, folders []folder) error {
	if err := l.listAll(ctx, folders); err != nil {
		return err
	}
	return l.probeAll(ctx)
}

func (l *library) listAll(ctx context.Context, folders []folder) error {
	l.syncing.Lock()
	for time.Now().Before(l.halfway) { // seen now, the series would be two
		l.syncing.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		l.syncing.Lock()
	}
	defer l.syncing.Unlock()
	here := map[place]*found{}
	beside := map[place][]module.File{} // a folder → what is in it besides films
	sort.Slice(folders, func(a, b int) bool { return len(folders[a].Path) < len(folders[b].Path) })
	for _, f := range folders { // a folder inside another comes after it, and wins
		films, named, err := l.films(ctx, f)
		if err != nil {
			return err
		}
		for _, x := range films {
			here[place{x.Disk, x.Path}] = x
		}
		for dir, files := range named {
			beside[place{f.Disk, dir}] = files
		}
	}
	if err := l.syncShows(ctx, here, beside); err != nil {
		return err
	}
	known, err := l.known(ctx)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	for at, k := range known {
		if here[at] == nil && !k.missing {
			if _, err := l.DB().ExecContext(ctx, `UPDATE movies_films SET missing_since = ? WHERE id = ?`, now, k.id); err != nil {
				return err
			}
			k.missing = true
		}
	}
	for at, f := range here {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k := known[at]
		if k != nil && !k.missing && k.size == f.Size && k.mtime == f.MTime && k.folder == f.folder.ID && k.beside == f.beside() {
			continue
		}
		if err := l.take(ctx, f, k, renamed(known, here, f)); err != nil {
			return err
		}
	}
	for _, f := range folders {
		if !f.looked {
			if _, err := l.DB().ExecContext(ctx, `UPDATE movies_folders SET looked = 1 WHERE id = ?`, f.ID); err != nil {
				return err
			}
		}
	}
	if _, err := l.DB().ExecContext(ctx, `DELETE FROM movies_films WHERE missing_since < ?`, now-int64(keepMissing/time.Second)); err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM movies_shows WHERE id NOT IN (SELECT show_id FROM movies_films WHERE show_id IS NOT NULL)`,
		`DELETE FROM movies_online WHERE kind = 'movie' AND item NOT IN (SELECT id FROM movies_films WHERE show_id IS NULL) OR kind = 'tv' AND item NOT IN (SELECT id FROM movies_shows)`,
		`DELETE FROM movies_credits WHERE NOT EXISTS (SELECT 1 FROM movies_online o WHERE o.kind = movies_credits.kind AND o.item = movies_credits.item)`,
		`DELETE FROM movies_people WHERE id NOT IN (SELECT person FROM movies_credits)`} {
		if _, err := l.DB().ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func (l *library) known(ctx context.Context) (map[place]*have, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, folder_id, disk, path, size, mtime, beside, missing_since IS NOT NULL FROM movies_films`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[place]*have{}
	for rows.Next() {
		var at place
		k := &have{}
		if err := rows.Scan(&k.id, &k.folder, &at.disk, &at.path, &k.size, &k.mtime, &k.beside, &k.missing); err != nil {
			return nil, err
		}
		out[at] = k
	}
	return out, rows.Err()
}

// renamed finds the film a new file was before another program moved it: the
// only one that is gone with its size and date.
func renamed(known map[place]*have, here map[place]*found, f *found) *have {
	if known[place{f.Disk, f.Path}] != nil {
		return nil
	}
	var was *have
	for at, k := range known {
		if k.missing && here[at] == nil && k.size == f.Size && k.mtime == f.MTime {
			if was != nil {
				return nil
			}
			was = k
		}
	}
	if was != nil {
		was.missing = false // taken
	}
	return was
}

// take puts a film in the library, or up to date. was is the same film at
// another place, if it was moved.
func (l *library) take(ctx context.Context, f *found, k, was *have) error {
	subs, _ := json.Marshal(f.subs)
	if k == nil {
		k = was
	}
	if k == nil {
		added := time.Now().Unix()
		if !f.folder.looked {
			added = min(added, f.MTime) // all were here before: the newest file is the newest film
		}
		k = &have{size: -1}
		// Gone until all is known of it, or an episode would show as a film.
		if err := l.DB().QueryRowContext(ctx, `INSERT INTO movies_films(folder_id, disk, path, size, mtime, missing_since, added_at, beside, title, sort_title, year, plot, tagline,
			genres, official, rating, ids, poster, poster_time, backdrop, backdrop_time, subs)
			VALUES (?, ?, ?, -1, 0, ?, ?, '', '', '', 0, '', '', '[]', '', 0, '{}', '', 0, '', 0, '[]') RETURNING id`, f.folder.ID, f.Disk, f.Path, time.Now().Unix(), added).Scan(&k.id); err != nil {
			return err
		}
	}
	d, err := l.details(ctx, f, k.id)
	if err != nil {
		return err
	}
	genres, _ := json.Marshal(d.genres)
	ids, _ := json.Marshal(d.ids)
	var show any // none
	var e episode
	if f.episode != nil {
		show, e = f.show.id, *f.episode
	}
	_, err = l.DB().ExecContext(ctx, `UPDATE movies_films SET folder_id = ?, disk = ?, path = ?, size = ?, mtime = ?, missing_since = NULL, beside = ?,
		title = ?, sort_title = ?, year = ?, plot = ?, tagline = ?, genres = ?, official = ?, rating = ?, ids = ?,
		poster = ?, poster_time = ?, backdrop = ?, backdrop_time = ?, subs = ?, probed = probed AND ?,
		show_id = ?, season = ?, episode = ?, episode_to = ?, aired = ? WHERE id = ?`,
		f.folder.ID, f.Disk, f.Path, f.Size, f.MTime, f.beside(), d.title, sortTitle(d.title), d.year, d.plot, d.tagline, genres, d.official, d.rating, ids,
		d.poster.Path, d.poster.Time, d.backdrop.Path, d.backdrop.Time, subs, k.size == f.Size && k.mtime == f.MTime,
		show, e.season, e.first, e.last, d.aired, k.id)
	return err
}

// moved follows a file or folder moved in Browsy.
func (l *library) moved(fromDisk, from, toDisk, to string) {
	under, args := db.Under("path", from)
	if _, err := l.DB().Exec(`UPDATE OR IGNORE movies_films SET disk = ?, path = ? || substr(path, ?) WHERE disk = ? AND missing_since IS NULL AND `+under,
		append([]any{toDisk, to, len([]rune(from)) + 1, fromDisk}, args...)...); err != nil {
		slog.Warn("movies: move", "err", err)
	}
	l.changed()
}

// ---- what is known of a film ----

type details struct {
	title, plot, tagline, official string
	aired                          string // the day an episode was first shown
	year                           int
	rating                         float64
	genres                         []string
	ids                            map[string]string
	poster, backdrop               picture
}

func (d *details) pictures(poster, backdrop module.File, onlinePoster, onlineBackdrop string) {
	d.poster, d.backdrop = picture{poster.Path, poster.MTime}, picture{backdrop.Path, backdrop.MTime}
	if d.poster.Path == "" {
		d.poster = picture{Path: onlinePoster}
	}
	if d.backdrop.Path == "" {
		d.backdrop = picture{Path: onlineBackdrop}
	}
}

// details come from the film's .nfo file and, for what that doesn't say, from
// The Movie Database, then from the name of its folder or its own.
func (l *library) details(ctx context.Context, f *found, id int64) (details, error) {
	d := details{genres: []string{}, ids: map[string]string{}}
	if f.nfo.Path != "" {
		kind := "movie"
		if f.episode != nil {
			kind = "episodedetails"
		}
		if err := l.readNFO(f.nfo, kind, &d); err != nil {
			slog.Debug("movies: nfo not read", "path", f.nfo.Path, "err", err)
		}
	}
	if e := f.episode; e != nil {
		s := f.show.said.Seasons[e.season].Episodes[e.first]
		if d.title == "" && !noName.MatchString(s.Title) {
			d.title = s.Title
		}
		if d.title == "" {
			d.title = e.title
		}
		d.plot, d.aired, d.rating = cmp.Or(d.plot, s.Plot), cmp.Or(d.aired, s.Aired), cmp.Or(d.rating, s.Rating)
		d.pictures(f.poster, f.backdrop, s.Still, "")
		return d, nil
	}
	s, tmdb, err := l.saidOf(ctx, "movie", id)
	if err != nil {
		return d, err
	}
	d.or(s, tmdb)
	d.pictures(f.poster, f.backdrop, s.Poster, s.Backdrop)
	for _, name := range []string{path.Base(f.Path), path.Base(dirOf(f.Path))} {
		if kind, id := idIn(name); kind != "" && (f.alone || name == path.Base(f.Path)) {
			d.ids[kind] = cmp.Or(d.ids[kind], id)
		}
	}
	title, year := titleOf(stem(path.Base(f.Path)))
	if f.alone {
		if t, y := titleOf(path.Base(dirOf(f.Path))); y != 0 || year == 0 && len(title) < 3 {
			title, year = t, y
		}
	}
	if d.title == "" {
		d.title = title
	}
	if d.year == 0 {
		d.year = year
	}
	return d, nil
}

// nfo is Kodi's file about a film, which other programs write too.
type nfo struct {
	XMLName   xml.Name
	Title     string   `xml:"title"`
	Year      string   `xml:"year"`
	Premiered string   `xml:"premiered"`
	Aired     string   `xml:"aired"`
	Plot      string   `xml:"plot"`
	Tagline   string   `xml:"tagline"`
	MPAA      string   `xml:"mpaa"`
	Rating    string   `xml:"rating"`
	Genres    []string `xml:"genre"`
	TMDB      string   `xml:"tmdbid"`
	IMDB      string   `xml:"imdbid"`
	IDs       []struct {
		Type  string `xml:"type,attr"`
		Value string `xml:",chardata"`
	} `xml:"uniqueid"`
	Ratings []struct {
		Default string `xml:"default,attr"`
		Max     string `xml:"max,attr"`
		Value   string `xml:"value"`
	} `xml:"ratings>rating"`
}

// readNFO reads one about a movie, a tvshow or an episode (episodedetails).
func (l *library) readNFO(at module.File, kind string, d *details) error {
	r, err := l.Open(at.Disk, at.Path)
	if err != nil {
		return err
	}
	defer r.Close()
	dec := xml.NewDecoder(io.LimitReader(r, 1<<20))
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil } // clean drops what isn't UTF-8
	var x nfo
	if err := dec.Decode(&x); err != nil { // the first element: a link may follow it
		return err
	}
	if x.XMLName.Local != kind {
		return nil
	}
	d.title, d.plot, d.tagline, d.official = clean(x.Title, 300), clean(x.Plot, 5000), clean(x.Tagline, 300), clean(x.MPAA, 40)
	if day := strings.TrimSpace(x.Aired); isDay(day) {
		d.aired = day
	}
	y := strings.TrimSpace(x.Year)
	if y == "" && len(x.Premiered) >= 4 {
		y = x.Premiered[:4]
	}
	if n, err := strconv.Atoi(y); err == nil && n > 1870 && n < 2200 {
		d.year = n
	}
	for _, g := range x.Genres {
		for _, g := range strings.Split(g, "/") {
			if g = clean(g, 60); g != "" && len(d.genres) < 20 && !slices.Contains(d.genres, g) {
				d.genres = append(d.genres, g)
			}
		}
	}
	d.rating = tenths(x.Rating, 10)
	for _, r := range x.Ratings {
		if n := tenths(r.Value, number(r.Max, 10)); n > 0 && (d.rating == 0 || r.Default == "true") {
			d.rating = n
		}
	}
	id := func(name, v string) {
		if v = clean(v, 40); v != "" {
			d.ids[name] = v
		}
	}
	id("Tmdb", x.TMDB)
	id("Imdb", x.IMDB)
	for _, u := range x.IDs {
		if name := map[string]string{"tmdb": "Tmdb", "imdb": "Imdb"}[strings.ToLower(u.Type)]; name != "" {
			id(name, u.Value)
		}
	}
	return nil
}

func isDay(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

func number(s string, or float64) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n != n || n <= 0 || n > 1e12 {
		return or
	}
	return n
}

// tenths is a rating out of ten. 0 if it is none.
func tenths(s string, most float64) float64 {
	n := number(s, 0) / most * 10
	if n > 10 {
		return 0
	}
	return n
}
