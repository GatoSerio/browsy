package movies

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"golang.org/x/text/unicode/norm"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/module/works"
)

// Putting the files in order: each film and episode goes where a pattern
// says, inside its own library folder, with what belongs to it. Nothing moves
// that wasn't shown first, and nothing is ever replaced.

func (l *library) orderRoutes(r chi.Router) {
	r.Get("/order", l.fromWeb((*call).orderPlan))
	r.Post("/order", l.fromWeb((*call).orderGo))
	r.Get("/work", l.fromWeb((*call).workNow))
}

const (
	maxPattern   = 300
	filmPattern  = `{title}< ({year})>/{title}< ({year})>`
	orderShown   = 500
	stillComing  = 60 // seconds a file must have been left alone
	orderFilms   = "films"
	orderEpisode = "episodes"
)

// episodePattern has the word for a season in the library's language.
func (l *library) episodePattern() string {
	word := map[string]string{"pt": "Temporada", "es": "Temporada", "fr": "Saison", "de": "Staffel", "it": "Stagione"}[l.language()[:2]]
	return `{show}< ({year})>/` + cmp.Or(word, "Season") + ` {season}/{show} - S{season}E{episode}< - {title}>`
}

var orderFields = map[string][]string{
	orderFilms:   {"title", "year", "original", "collection", "quality", "tmdb", "imdb"},
	orderEpisode: {"show", "year", "season", "episode", "title", "quality", "tmdb", "imdb"},
}

// The fields a pattern can't do without.
var orderNeeds = map[string][]string{orderFilms: {"title"}, orderEpisode: {"show", "season", "episode"}}

// part is a part of a pattern: text, or a field. Parts with the same opt > 0
// are left out together when one of their fields is empty.
type part struct {
	text, field string
	opt         int
}

func parsePattern(kind, s string) ([]part, error) {
	if len(s) > maxPattern {
		return nil, refusal("that pattern is too long")
	}
	var out []part
	needs := slices.Clone(orderNeeds[kind])
	opt, in := 0, false
	for s != "" {
		i := strings.IndexAny(s, "{}<>")
		if i < 0 {
			i = len(s)
		}
		at := 0
		if in {
			at = opt
		}
		if i > 0 {
			out = append(out, part{text: s[:i], opt: at})
			s = s[i:]
			continue
		}
		switch s[0] {
		case '<':
			if in {
				return nil, refusal("a < inside another isn't allowed")
			}
			opt++
			in = true
		case '>':
			if !in {
				return nil, refusal("there is a > without its <")
			}
			in = false
		case '}':
			return nil, refusal("there is a } without its {")
		case '{':
			name, rest, ok := strings.Cut(s[1:], "}")
			if !ok {
				return nil, refusal("there is a { without its }")
			}
			if !slices.Contains(orderFields[kind], name) {
				return nil, refusal("the pattern has a field that doesn't exist")
			}
			if !in {
				needs = slices.DeleteFunc(needs, func(n string) bool { return n == name })
			}
			out = append(out, part{field: name, opt: at})
			s = "}" + rest
		}
		s = s[1:]
	}
	if in {
		return nil, refusal("there is a < without its >")
	}
	if len(needs) > 0 {
		if kind == orderFilms {
			return nil, refusal("the pattern needs {title}, outside of < >")
		}
		return nil, refusal("the pattern needs {show}, {season} and {episode}, outside of < >")
	}
	return out, nil
}

// fillPattern fills a pattern in: a path without extension. A detail that is
// missing where it can't be left out is "Unknown".
func fillPattern(ps []part, val func(field string) string) string {
	empty := map[int]bool{}
	for _, p := range ps {
		if p.field != "" && p.opt > 0 && asName(val(p.field)) == "" {
			empty[p.opt] = true
		}
	}
	var b strings.Builder
	for _, p := range ps {
		switch {
		case p.opt > 0 && empty[p.opt]:
		case p.field == "":
			b.WriteString(p.text)
		default:
			b.WriteString(cmp.Or(forName(val(p.field)), "Unknown"))
		}
	}
	var out []string
	for _, seg := range strings.Split(b.String(), "/") {
		if seg = asName(seg); seg != "" {
			out = append(out, seg)
		}
	}
	return strings.Join(out, "/")
}

// forName takes out of a detail what can't be in a file's name on some disk
// or computer.
func forName(s string) string {
	s = strings.ReplaceAll(clean(s, 300), ": ", " - ")
	return strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`/\:|`, r):
			return '-'
		case strings.ContainsRune(`*?"<>`, r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s), " ")
}

// asName makes one part of a path good for every kind of disk: no dot at its
// ends (hidden files, and Windows), not too long.
func asName(s string) string {
	s = norm.NFC.String(strings.Join(strings.Fields(forName(s)), " "))
	s = strings.Trim(s, ". ")
	for len(s) > 180 { // bytes: there must be room for what subtitles add
		r := []rune(s)
		s = strings.TrimRight(string(r[:len(r)-1]), ". ")
	}
	return s
}

const (
	stReady    = "ready"
	stAudience = "audience" // other people would see it
	stTaken    = "taken"    // something has that name
	stUnsure   = "unsure"   // The Movie Database doesn't know it: its name may be all there is
	stNumber   = "number"   // an episode whose number isn't known
	stOdd      = "odd"      // from there, Browsy wouldn't know it for what it is
	stArriving = "arriving" // still being copied, perhaps
	stDenied   = "denied"   // the person may not change it
)

var states = []string{stReady, stAudience, stTaken, stUnsure, stNumber, stOdd, stArriving, stDenied}

type move struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Disk  string `json:"disk"`
	From  string `json:"from"`
	To    string `json:"to"`
	State string `json:"state"`

	film   *film
	in     folder
	houses [][2]string // the folders of its series and season: from, to
	own    bool        // the folder it goes to is only for it
}

// Folders people keep only films in, inside a library folder.
var filmsDir = regexp.MustCompile(`(?i)^(?:movies?|films?|filmes|pel[ií]culas|cinema)$`)

// above is the part of a place in a library folder that stays: "Series" in
// Series/Show/…
func above(inside string, dir *regexp.Regexp) string {
	parts := strings.Split(strings.Trim(inside, "/"), "/")
	for i, d := range parts[:len(parts)-1] {
		if dir.MatchString(d) {
			return path.Join(parts[:i+1]...)
		}
	}
	return ""
}

// orderer fills a pattern in for the films of one kind.
type orderer struct {
	kind  string
	parts []part
	known map[string]knownOf
	key   bool // The Movie Database is asked
}

func (c *call) orderer(kind, pattern string) (*orderer, string, error) {
	ctx := c.r.Context()
	if orderFields[kind] == nil {
		return nil, "", refused(http.StatusBadRequest)
	}
	if pattern == "" {
		saved, err := c.setting(ctx, "order_"+kind)
		if err != nil {
			return nil, "", err
		}
		pattern = cmp.Or(saved, c.usualPattern(kind))
	}
	ps, err := parsePattern(kind, pattern)
	if err != nil {
		return nil, "", err
	}
	known, err := c.allSaid(ctx)
	if err != nil {
		return nil, "", err
	}
	key, err := c.setting(ctx, "tmdb")
	return &orderer{kind, ps, known, key != ""}, pattern, err
}

func (l *library) usualPattern(kind string) string {
	if kind == orderFilms {
		return filmPattern
	}
	return l.episodePattern()
}

func (o *orderer) said(f *film) knownOf {
	kind, item := f.online()
	return o.known[kind+strconv.FormatInt(item, 10)]
}

func (o *orderer) value(f *film) func(string) string {
	x := o.said(f)
	two := func(n int) string { return fmt.Sprintf("%02d", n) }
	return func(field string) string {
		switch field {
		case "title":
			if f.unnamed {
				return ""
			}
			return f.title
		case "show":
			return f.show.title
		case "year":
			if y := f.year; f.kind == "Movie" && y > 0 {
				return strconv.Itoa(y)
			}
			if f.kind == "Episode" && x.Year > 0 {
				return strconv.Itoa(x.Year)
			}
		case "original":
			return cmp.Or(x.Original, f.title)
		case "collection":
			return x.Set.Name
		case "season":
			return two(f.season)
		case "episode":
			if f.last > f.episode {
				return two(f.episode) + "-E" + two(f.last)
			}
			return two(f.episode)
		case "quality":
			return f.quality()
		case "tmdb":
			if x.tmdb > 0 {
				return strconv.Itoa(x.tmdb)
			}
		case "imdb":
			return x.IMDB
		}
		return ""
	}
}

// quality is how tall the picture is, as people say it: a wide film has fewer
// lines than its name says.
func (f *film) quality() string {
	in, _, err := f.read()
	if err != nil {
		return ""
	}
	for _, s := range in.Streams {
		if s.Type != "video" || s.Height <= 0 {
			continue
		}
		for _, q := range []struct {
			wide, tall int
			name       string
		}{{3200, 1800, "2160p"}, {2200, 1300, "1440p"}, {1700, 1000, "1080p"}, {1100, 650, "720p"}, {0, 540, "576p"}} {
			if q.wide > 0 && s.Width >= q.wide || s.Height >= q.tall {
				return q.name
			}
		}
		return "480p"
	}
	return ""
}

// place works out where a film goes. ok is false if it would be taken for
// something else there.
func (o *orderer) place(m *move) (ok bool) {
	f := m.film
	inside := strings.TrimPrefix(f.path, m.in.Path)
	stays := filmsDir
	if o.kind == orderEpisode {
		stays = showsDir
	}
	base := path.Join(m.in.Path, above(inside, stays))
	rel := fillPattern(o.parts, o.value(f))
	m.To = path.Join(base, rel) + strings.ToLower(path.Ext(f.path))
	after := strings.TrimPrefix(m.To, m.in.Path)
	e, isOne := episodeIn(m.in.name(), after)
	if isExtra(after) {
		return false
	}
	if o.kind == orderFilms {
		m.own = o.inDirs("title")
		return !isOne
	}
	if was, ok := episodeIn(m.in.name(), inside); ok {
		m.housesOf(was, e)
	}
	return isOne && e.season == f.season && e.first == f.episode && e.last == max(f.last, f.episode)
}

// housesOf notes that the folders of its series and season are others now.
func (m *move) housesOf(was, is episode) {
	pair := func(from, to string) {
		if from != "" && to != "" && from != to {
			m.houses = append(m.houses, [2]string{path.Join(m.in.Path, from), path.Join(m.in.Path, to)})
		}
	}
	if was.seasonIn != was.dir {
		pair(was.seasonIn, is.seasonIn)
	}
	pair(was.dir, is.dir)
}

// inDirs: a field is in the folders of the pattern, not only in the file's name.
func (o *orderer) inDirs(field string) bool {
	last := -1
	for i, p := range o.parts {
		if p.field == "" && strings.Contains(p.text, "/") {
			last = i
		}
	}
	return last >= 0 && slices.ContainsFunc(o.parts[:last], func(p part) bool { return p.field == field })
}

// moves works out what would move, and counts what is in place.
func (c *call) moves(o *orderer) (out []*move, inPlace int, err error) {
	ctx := c.r.Context()
	where := isMovie
	if o.kind == orderEpisode {
		where = isEpisode
	}
	films, err := c.filmsOf(c.r, where)
	if err != nil {
		return nil, 0, err
	}
	in, err := c.folderOf(ctx)
	if err != nil {
		return nil, 0, err
	}
	folders, err := c.folders(ctx)
	if err != nil {
		return nil, 0, err
	}
	// What is on the disks now, ignoring case as some disks do.
	has := map[place]bool{}
	fresh := map[place]bool{} // changed just now
	now := time.Now().Unix()
	for _, d := range folders {
		videos, rest, err := c.inFolder(ctx, d.Disk, d.Path)
		if err != nil {
			return nil, 0, err
		}
		for _, x := range append(videos, rest...) {
			has[place{x.Disk, strings.ToLower(x.Path)}] = true
			if x.MTime > now-stillComing && x.MTime <= now+stillComing {
				fresh[place{x.Disk, x.Path}] = true
			}
		}
	}
	audience := map[place]string{}
	seenBy := func(disk, dir string) (string, error) {
		at := place{disk, dir}
		if a, ok := audience[at]; ok {
			return a, nil
		}
		a, err := c.Audience(ctx, disk, dir)
		audience[at] = a
		return a, err
	}
	out = []*move{}
	for _, f := range films {
		m := &move{ID: f.uid, Title: f.name(), Disk: f.disk, From: f.path, State: stReady, film: f, in: in(f)}
		fits := o.place(m)
		if m.From == m.To {
			inPlace++
			continue
		}
		a, err := seenBy(m.Disk, dirOf(m.From))
		if err != nil {
			return nil, 0, err
		}
		b, err := seenBy(m.Disk, dirOf(m.To))
		if err != nil {
			return nil, 0, err
		}
		to := place{m.Disk, strings.ToLower(m.To)}
		x := o.said(f)
		switch {
		case !c.CanWrite(c.r, m.Disk, dirOf(m.From)) || !c.CanWrite(c.r, m.Disk, dirOf(m.To)):
			m.State = stDenied
		case f.kind == "Episode" && f.episode == 0:
			m.State = stNumber
		case o.key && x.tmdb == 0 && !x.named:
			m.State = stUnsure
		case !fits:
			m.State = stOdd
		case has[to] && !strings.EqualFold(m.From, m.To):
			m.State = stTaken
		case fresh[place{m.Disk, m.From}]:
			m.State = stArriving
		case a != b:
			m.State = stAudience
		}
		out = append(out, m)
		if m.State == stReady || m.State == stAudience {
			has[to] = true
		}
	}
	slices.SortStableFunc(out, func(a, b *move) int {
		return cmp.Or(slices.Index(states, a.State)-slices.Index(states, b.State), cmp.Compare(a.Disk, b.Disk), cmp.Compare(a.To, b.To))
	})
	return out, inPlace, nil
}

func (c *call) orderPlan() (any, error) {
	kind := cmp.Or(c.q.Get("kind"), orderFilms)
	o, pattern, err := c.orderer(kind, c.q.Get("pattern"))
	if err != nil {
		return nil, err
	}
	moves, inPlace, err := c.moves(o)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, m := range moves {
		counts[m.State]++
	}
	return obj{"pattern": pattern, "default": c.usualPattern(kind), "fields": orderFields[kind], "moves": moves[:min(len(moves), orderShown)],
		"total": len(moves), "counts": counts, "inPlace": inPlace}, nil
}

// orderGo moves films as orderPlan showed. Where each goes is worked out once,
// and looked at again just before it moves.
func (c *call) orderGo() (any, error) {
	var req struct {
		Kind    string `json:"kind"`
		Pattern string `json:"pattern"`
		picked
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	o, pattern, err := c.orderer(req.Kind, req.Pattern)
	if err != nil {
		return nil, err
	}
	all, _, err := c.moves(o)
	if err != nil {
		return nil, err
	}
	chosen, listed := []*move{}, map[string]bool{}
	for _, m := range all {
		listed[m.ID] = true
		if req.has(m.ID, m.State == stReady) {
			chosen = append(chosen, m)
		}
	}
	// One series after the other.
	slices.SortStableFunc(chosen, func(a, b *move) int { return cmp.Compare(a.series(), b.series()) })
	steps := []step{}
	for i, m := range chosen {
		more := i+1 < len(chosen) && m.series() != 0 && chosen[i+1].series() == m.series()
		steps = append(steps, step{m.ID, func(c *call) error { return c.orderOne(m, more) }})
	}
	for _, id := range slices.Concat(req.Only, req.Also) {
		if !listed[id] {
			steps = append(steps, step{id, func(*call) error { return saidChanged }})
		}
	}
	if len(steps) > 0 { // the pattern was right
		if err := c.set(c.r.Context(), "order_"+req.Kind, pattern); err != nil {
			slog.Warn("movies: settings", "err", err)
		}
	}
	return obj{"n": c.queue(workOrder, steps)}, nil
}

const saidChanged works.Say = "It changed since the list was made"

// series is that of an episode, 0 for a film.
func (m *move) series() int64 { return m.film.show.id }

// orderOne moves a film or an episode. more: the next one is of the same
// series, and the library isn't read until it went too, or it doesn't come.
func (c *call) orderOne(m *move, more bool) error {
	// Not while the library is being read: it would see things half way.
	c.syncing.Lock()
	defer c.syncing.Unlock()
	c.halfway = time.Time{}
	if more {
		defer func() { c.halfway = time.Now().Add(5 * time.Second) }()
	}
	if m.State != stReady && m.State != stAudience {
		return saidChanged
	}
	var there bool
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT EXISTS (SELECT 1 FROM movies_films WHERE id = ? AND disk = ? AND path = ? AND missing_since IS NULL)`, m.film.id, m.Disk, m.From).Scan(&there); err != nil {
		return err
	}
	if !there {
		return saidChanged
	}
	// Begun, it is done whole: a film without what goes with it is no use.
	c.r = c.r.WithContext(context.WithoutCancel(c.r.Context()))
	if err := c.moveFilm(m); err != nil {
		slog.Warn("movies: order", "disk", m.Disk, "path", m.From, "err", err)
		return works.Say(whyNot(err))
	}
	// Of a series or a season, once its last episode is out.
	for _, h := range m.houses {
		c.moveHouse(m, h[0], h[1])
	}
	return nil
}

func whyNot(err error) string {
	switch {
	case errors.Is(err, fs.ErrExist):
		return "Something has that name already"
	case errors.Is(err, fs.ErrNotExist):
		return "It isn't there any more"
	case errors.Is(err, fs.ErrPermission):
		return "Browsy may not change it on the disk"
	}
	return "It couldn't be moved"
}

// moveFilm moves a film, and then what goes with it.
func (c *call) moveFilm(m *move) error {
	along, err := c.along(c.r.Context(), m.film, m.in)
	if err != nil {
		return err
	}
	if err := c.Move(c.r, m.Disk, m.From, m.Disk, m.To); err != nil {
		return err
	}
	c.Audit(c.r, "movies_ordered", m.Disk, m.From, obj{"to": m.To})
	dirs := []string{dirOf(m.From)}
	for _, p := range along {
		to := m.companion(p)
		if to == "" || to == p {
			continue
		}
		// The film is what matters: what can't go with it stays.
		if err := c.Move(c.r, m.Disk, p, m.Disk, to); err != nil {
			slog.Warn("movies: order", "disk", m.Disk, "path", p, "err", err)
		}
		if d := dirOf(p); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	c.emptied(m, dirs)
	return nil
}

func (c *call) emptied(m *move, dirs []string) {
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) }) // the deepest first
	for _, d := range dirs {
		if d != m.in.Path {
			c.RemoveEmpty(c.r, m.Disk, d, m.in.Path)
		}
	}
}

// companion is where something that goes with a film is to be; "" to leave it.
func (m *move) companion(p string) string {
	own, now := stem(path.Base(m.From)), stem(path.Base(m.To))
	from, to := dirOf(m.From), dirOf(m.To)
	sub, name := strings.TrimPrefix(strings.TrimPrefix(dirOf(p), from), "/"), path.Base(p)
	if after, ok := cutPrefixFold(name, own); ok {
		return path.Join(to, subsDir(sub, own, now), now+after)
	}
	if strings.EqualFold(path.Base(sub), own) { // Subs/Film/2_English.srt
		return path.Join(to, subsDir(sub, own, now), name)
	}
	if m.own {
		return path.Join(to, sub, name)
	}
	// Among other films, a name like poster.jpg would be anybody's.
	switch ext := formatOf(p); {
	case sub != "":
		return ""
	case ext == "nfo":
		return path.Join(to, now+".nfo")
	case subtitles[ext].codec != "":
		return path.Join(to, now+"."+name)
	default:
		return path.Join(to, now+"-"+strings.ToLower(name))
	}
}

// subsDir is a folder of subtitles whose last part may be the film's name.
func subsDir(sub, own, now string) string {
	if strings.EqualFold(path.Base(sub), own) {
		return path.Join(dirOf(sub), now)
	}
	return sub
}

// moveHouse takes the pictures and details of a series, or a season, to its
// new folder once no episode is left in the old one.
func (c *call) moveHouse(m *move, from, to string) {
	videos, rest, err := c.inFolder(c.r.Context(), m.Disk, from)
	if err != nil || slices.ContainsFunc(videos, func(v module.File) bool { return !isExtra(strings.TrimPrefix(v.Path, from)) }) {
		return
	}
	dirs := []string{from}
	for _, x := range append(videos, rest...) {
		sub := strings.TrimPrefix(strings.TrimPrefix(dirOf(x.Path), from), "/")
		if sub != "" && !isExtra(sub+"/x") || sub == "" && !isUsual(stem(path.Base(x.Path))) && !isExtra(path.Base(x.Path)) {
			continue
		}
		if err := c.Move(c.r, m.Disk, x.Path, m.Disk, path.Join(to, sub, path.Base(x.Path))); err != nil {
			slog.Warn("movies: order", "disk", m.Disk, "path", x.Path, "err", err)
		}
		if d := dirOf(x.Path); !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	c.emptied(m, dirs)
}
