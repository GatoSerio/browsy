package movies

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// What the library lacks, for an admin to put right.

const (
	lackFound    = "found"    // The Movie Database doesn't know it by its name
	lackSure     = "sure"     // it may be another one: it has another title there
	lackPoster   = "poster"   //
	lackPlot     = "plot"     //
	lackYear     = "year"     //
	lackWords    = "words"    // no subtitles in the person's language
	lackRead     = "read"     // the file can't be read
	lackNumber   = "number"   // an episode whose name doesn't say which it is
	lackEpisodes = "episodes" // a series with some missing
	lackOne      = "one"      // it is here more than once
)

var lacks = []string{lackFound, lackSure, lackPoster, lackPlot, lackYear, lackWords, lackRead, lackNumber, lackEpisodes, lackOne}

// lacking is all of it, by what is lacking. langs are the languages of
// subtitles the person reads, three letters each.
func (c *call) lacking(langs []string) (map[string][]obj, error) {
	ctx := c.r.Context()
	films, err := c.filmsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	known, err := c.allSaid(ctx)
	if err != nil {
		return nil, err
	}
	fine, err := c.fine(ctx)
	if err != nil {
		return nil, err
	}
	unread, err := c.unread(ctx)
	if err != nil {
		return nil, err
	}
	key, err := c.setting(ctx, "tmdb")
	if err != nil {
		return nil, err
	}
	out := map[string][]obj{}
	add := func(lack string, f *film, more obj) {
		what := lack + " " + f.uid
		if fine[what] {
			return
		}
		o := f.card()
		o["what"] = what
		if f.path != "" {
			o["path"] = f.disk + "/" + f.path
		}
		for k, v := range more {
			o[k] = v
		}
		out[lack] = append(out[lack], o)
	}
	episodes := map[int64][]*film{}
	about := func(f *film, names ...string) {
		kind, item := f.online()
		x, asked := known[kind+strconv.FormatInt(item, 10)]
		if asked && key != "" && !x.picked {
			if x.tmdb == 0 {
				add(lackFound, f, nil)
			} else if !x.sure(names) {
				add(lackSure, f, obj{"there": x.Title, "thereYear": x.Year, "tmdb": x.tmdb})
			}
		}
		if f.poster == "" {
			add(lackPoster, f, nil)
		}
		if f.plot == "" {
			add(lackPlot, f, nil)
		}
		if f.year == 0 {
			add(lackYear, f, nil)
		}
	}
	for _, f := range films {
		if f.kind == "Movie" {
			name, _ := titleOf(stem(path.Base(f.path)))
			dir, _ := titleOf(path.Base(dirOf(f.path)))
			about(f, name, dir)
			if ok, err := f.hasWords(langs); err != nil {
				return nil, err
			} else if !ok {
				add(lackWords, f, nil)
			}
		} else {
			episodes[f.show.id] = append(episodes[f.show.id], f)
			if f.episode == 0 {
				add(lackNumber, f, nil)
			}
		}
		if unread[f.id] {
			add(lackRead, f, nil)
		}
	}
	keys, err := c.showKeys(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range shows {
		about(s, keys[s.id])
		without := 0
		for _, e := range episodes[s.id] {
			if ok, err := e.hasWords(langs); err != nil {
				return nil, err
			} else if !ok {
				without++
			}
		}
		if without > 0 {
			add(lackWords, s, obj{"without": without, "of": len(episodes[s.id])})
		}
		if x := known["tv"+strconv.FormatInt(s.id, 10)]; x.tmdb > 0 {
			if missing := x.missing(episodes[s.id], time.Now()); len(missing) > 0 {
				add(lackEpisodes, s, obj{"missing": missing, "ended": x.Ended})
			}
		}
	}
	for _, g := range copiesIn(films) {
		if what := lackOne + " " + g.key(); !fine[what] {
			out[lackOne] = append(out[lackOne], obj{"what": what, "copies": g.shown()})
		}
	}
	return out, nil
}

type knownOf struct {
	said
	tmdb   int
	picked bool
	named  bool // a file beside it says which it is
}

// allSaid is what The Movie Database said of all, by kind and number.
func (l *library) allSaid(ctx context.Context) (map[string]knownOf, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT o.kind, o.item, o.tmdb, o.picked, o.data, coalesce(f.beside LIKE '%.nfo"%', s.beside LIKE '%.nfo"%', 0) FROM movies_online o
		LEFT JOIN movies_films f ON o.kind = 'movie' AND f.id = o.item LEFT JOIN movies_shows s ON o.kind = 'tv' AND s.id = o.item`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]knownOf{}
	for rows.Next() {
		var kind, data string
		var item int64
		var k knownOf
		if err := rows.Scan(&kind, &item, &k.tmdb, &k.picked, &data, &k.named); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(data), &k.said); err != nil {
			return nil, err
		}
		out[kind+strconv.FormatInt(item, 10)] = k
	}
	return out, rows.Err()
}

// sure: one of its names here is its title there.
func (k knownOf) sure(names []string) bool {
	if k.named {
		return true
	}
	for _, n := range names {
		if kind, _ := idIn(n); kind != "" {
			return true
		}
		n = showKey(n, 0)
		for _, t := range []string{k.Title, k.Original} {
			if t = showKey(t, 0); t != "" && (t == n || strings.HasPrefix(n, t+"19") || strings.HasPrefix(n, t+"20")) {
				return true
			}
		}
	}
	return false
}

func (l *library) showKeys(ctx context.Context) (map[int64]string, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, key FROM movies_shows`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var key string
		if err := rows.Scan(&id, &key); err != nil {
			return nil, err
		}
		out[id] = key
	}
	return out, rows.Err()
}

func (l *library) set1(ctx context.Context, q string) (map[string]bool, error) {
	rows, err := l.DB().QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out[s] = true
	}
	return out, rows.Err()
}

func (l *library) fine(ctx context.Context) (map[string]bool, error) {
	return l.set1(ctx, `SELECT what FROM movies_fine`)
}

// unread are the films ffprobe made nothing of.
func (l *library) unread(ctx context.Context) (map[int64]bool, error) {
	ids, err := l.set1(ctx, `SELECT CAST(id AS TEXT) FROM movies_films WHERE probed = 1 AND seconds = 0 AND inside NOT LIKE '%"type":"video"%'`)
	out := map[int64]bool{}
	for s := range ids {
		n, _ := strconv.ParseInt(s, 10, 64)
		out[n] = l.ffprobe != ""
	}
	return out, err
}

// hasWords: there are subtitles in one of the languages, or it is spoken in
// one. If Browsy can't tell a language, it gives it the benefit of the doubt.
func (f *film) hasWords(langs []string) (bool, error) {
	in, subs, err := f.read()
	if err != nil || len(in.Streams) == 0 || len(langs) == 0 {
		return true, err
	}
	ok := func(lang string) bool { return lang == "" || slices.Contains(langs, lang) }
	for _, s := range in.Streams {
		if (s.Type == "audio" || s.Type == "subtitle" && !s.Forced) && ok(s.Lang) {
			return true, nil
		}
	}
	return slices.ContainsFunc(subs, func(s subtitle) bool { return !s.Forced && ok(s.Lang) }), nil
}

// gap is what a season lacks: those episodes or, if none is said, all of it.
type gap struct {
	Season   int   `json:"season"`
	Episodes []int `json:"episodes,omitempty"`
	All      int   `json:"all,omitempty"`
}

// missing are the episodes shown before today that aren't here. Specials
// aren't missed.
func (k knownOf) missing(here []*film, now time.Time) (out []gap) {
	today := now.Format(time.DateOnly)
	have := map[[2]int]bool{}
	in := map[int]bool{}
	for _, e := range here {
		in[e.season] = true
		if e.episode == 0 { // which one it is isn't known
			return nil
		}
		for n := e.episode; n <= max(e.episode, e.last); n++ {
			have[[2]int{e.season, n}] = true
		}
	}
	var seasons []int
	for n := range k.All {
		seasons = append(seasons, n)
	}
	slices.Sort(seasons)
	for _, n := range seasons {
		r := k.All[n]
		if n == 0 || r.Aired == "" || r.Aired >= today || r.Episodes == 0 {
			continue
		}
		if !in[n] {
			out = append(out, gap{Season: n, All: r.Episodes})
			continue
		}
		g := gap{Season: n}
		for i, e := range k.Seasons[n].Episodes {
			if e.Aired != "" && e.Aired < today && !have[[2]int{n, i}] {
				g.Episodes = append(g.Episodes, i)
			}
		}
		if slices.Sort(g.Episodes); len(g.Episodes) > 0 {
			out = append(out, g)
		}
	}
	return out
}

func (c *call) langs() []string {
	var out []string
	for _, l := range c.many("lang") {
		if l = langOf(l); l != "" && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

func (c *call) tidyAll() (any, error) {
	all, err := c.lacking(c.langs())
	if err != nil {
		return nil, err
	}
	out := obj{}
	for _, l := range lacks {
		out[l] = len(all[l])
	}
	return out, nil
}

const mostLacking = 500

func (c *call) tidyList() (any, error) {
	lack := chi.URLParam(c.r, "lack")
	if !slices.Contains(lacks, lack) {
		return nil, notFound
	}
	all, err := c.lacking(c.langs())
	if err != nil {
		return nil, err
	}
	list := all[lack]
	if list == nil {
		list = []obj{}
	}
	return obj{"all": list[:min(len(list), mostLacking)], "of": len(list)}, nil
}

// tidyFine says that something is fine as it is.
func (c *call) tidyFine() (any, error) {
	var req struct {
		What string `json:"what"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	lack, id, _ := strings.Cut(req.What, " ")
	if !slices.Contains(lacks, lack) || id == "" || len(id) > 2000 {
		return nil, refused(http.StatusBadRequest)
	}
	_, err := c.DB().ExecContext(c.r.Context(), `INSERT OR IGNORE INTO movies_fine(what) VALUES (?)`, req.What)
	return obj{"ok": true}, err
}

// ---- the same film more than once ----

type copies []*film // the best first

func (g copies) key() string {
	ids := []string{}
	for _, f := range g {
		ids = append(ids, f.uid)
	}
	slices.Sort(ids)
	return strings.Join(ids, " ")
}

// copiesIn finds the films, and the episodes, that are there more than once.
func copiesIn(films []*film) []copies {
	by := map[string]copies{}
	var order []string
	for _, f := range films {
		key := ""
		switch id := f.tmdb(); {
		case f.kind == "Episode" && f.episode > 0:
			key = "e " + strconv.FormatInt(f.show.id, 10) + " " + strconv.Itoa(f.season) + " " + strconv.Itoa(f.episode) + " " + strconv.Itoa(max(f.last, f.episode))
		case f.kind == "Episode":
			continue
		case id != "":
			key = "t " + id
		case f.year > 0:
			key = "n " + showKey(f.title, f.year)
		default:
			continue
		}
		if by[key] == nil {
			order = append(order, key)
		}
		by[key] = append(by[key], f)
	}
	var out []copies
	for _, k := range order {
		if g := by[k]; len(g) > 1 {
			slices.SortStableFunc(g, func(a, b *film) int { return better(b, a) })
			out = append(out, g)
		}
	}
	return out
}

func (f *film) picture() (s stream, in inside) {
	in, _, _ = f.read()
	for _, s := range in.Streams {
		if s.Type == "video" {
			return s, in
		}
	}
	return s, in
}

// better compares two copies: more lines, then more of each second (newer
// codecs need about half).
func better(a, b *film) int {
	worth := func(f *film) (int, float64) {
		s, _ := f.picture()
		rate := float64(f.size) / max(f.seconds, 1)
		if s.Codec == "hevc" || s.Codec == "av1" {
			rate *= 2
		}
		return (max(s.Height, s.Width*9/16) + 60) / 180, rate
	}
	ah, ar := worth(a)
	bh, br := worth(b)
	return cmp.Or(cmp.Compare(ah, bh), cmp.Compare(ar, br))
}

func (g copies) shown() []obj {
	out := []obj{}
	for _, f := range g {
		s, in := f.picture()
		o := f.card()
		o["path"], o["size"] = f.disk+"/"+f.path, f.size
		o["height"], o["codec"], o["range"] = max(s.Height, s.Width*9/16), s.Codec, s.Range
		sound, words := []string{}, []string{}
		for _, s := range in.Streams {
			if s.Type == "audio" && s.Lang != "" && !slices.Contains(sound, s.Lang) {
				sound = append(sound, s.Lang)
			}
			if s.Type == "subtitle" && s.Lang != "" && !slices.Contains(words, s.Lang) {
				words = append(words, s.Lang)
			}
		}
		_, subs, _ := f.read()
		for _, s := range subs {
			if s.Lang != "" && !slices.Contains(words, s.Lang) {
				words = append(words, s.Lang)
			}
		}
		o["sound"], o["words"] = sound, words
		out = append(out, o)
	}
	return out
}

// copiesKeep keeps one of the copies; the others go to the trash.
func (c *call) copiesKeep() (any, error) {
	var req struct {
		Keep string `json:"keep"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	films, err := c.filmsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	in, err := c.folderOf(c.r.Context())
	if err != nil {
		return nil, err
	}
	for _, g := range copiesIn(films) {
		at := slices.IndexFunc(g, func(f *film) bool { return f.uid == plainID(req.Keep) })
		if at < 0 {
			continue
		}
		keep := g[at]
		done := done{Failed: []failed{}}
		for i, f := range g {
			if i == at {
				continue
			}
			if err := c.passMarks(c.r.Context(), f.id, keep.id); err != nil {
				return nil, err
			}
			done.throw(c, f, in(f))
		}
		c.Audit(c.r, "movies_copies", keep.disk, keep.path, obj{"gone": done.Gone})
		c.changed()
		return done, nil
	}
	return nil, notFound
}

// done is how it went with several that were to go to the trash.
type done struct {
	Gone   int      `json:"gone"`
	Freed  int64    `json:"freed"` // once the trash is emptied
	Failed []failed `json:"failed"`
}

type failed struct {
	Title string `json:"title"`
	Why   string `json:"why"`
}

func (d *done) throw(c *call, f *film, in folder) bool {
	err := c.throwAway(c.r, f, in)
	if err == nil {
		d.Gone, d.Freed = d.Gone+1, d.Freed+f.size
		return true
	}
	why := "it couldn't be moved to the trash"
	if errors.Is(err, fs.ErrPermission) {
		why = "you can't change that folder"
	}
	d.Failed = append(d.Failed, failed{f.name(), why})
	return false
}
