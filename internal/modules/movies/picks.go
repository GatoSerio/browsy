package movies

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// Finding something to watch, all from what is here: nobody is asked.

func (l *library) pickRoutes(r chi.Router) {
	r.Get("/because", l.fromWeb((*call).because))
	r.Get("/facets", l.fromWeb((*call).facets))
}

const (
	becauseRows = 3  // things seen that lead to others
	becauseOf   = 25 // the last ones looked at for them
	becauseEach = 12
)

// traits are what two films can have in common.
type traits struct {
	set              int
	directors, stars map[int64]bool
}

// allTraits are those of all films and series, by kind and number.
func (l *library) allTraits(ctx context.Context) (map[string]map[int64]*traits, error) {
	out := map[string]map[int64]*traits{"movie": {}, "tv": {}}
	rows, err := l.DB().QueryContext(ctx, `SELECT o.kind, o.item, o.part_of, coalesce(c.person, 0), coalesce(c.job, ''), coalesce(c.place, 0) FROM movies_online o
		LEFT JOIN movies_credits c ON c.kind = o.kind AND c.item = o.item AND (c.job IN ('Director', 'Creator') OR c.job = 'Actor' AND c.place < 16) WHERE o.tmdb > 0`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, job string
		var item, person int64
		var set, place int
		if err := rows.Scan(&kind, &item, &set, &person, &job, &place); err != nil {
			return nil, err
		}
		t := out[kind][item]
		if t == nil {
			t = &traits{set: set, directors: map[int64]bool{}, stars: map[int64]bool{}}
			out[kind][item] = t
		}
		switch {
		case person == 0:
		case job == "Actor":
			t.stars[person] = true
		default:
			t.directors[person] = true
		}
	}
	return out, rows.Err()
}

func common[K comparable](a, b map[K]bool) (n int) {
	for k := range a {
		if b[k] {
			n++
		}
	}
	return n
}

// alike is how much two films have in common; 0 for too little.
func alike(a, b *film, ta, tb *traits) float64 {
	genres := 0
	for _, g := range a.genres {
		if has(b.genres, g) {
			genres++
		}
	}
	n := 0.0
	if all := len(a.genres) + len(b.genres) - genres; all > 0 {
		n = 4 * float64(genres) / float64(all)
	}
	if ta != nil && tb != nil {
		if ta.set != 0 && ta.set == tb.set {
			n += 5
		}
		n += 3*float64(min(common(ta.directors, tb.directors), 1)) + 1.5*float64(min(common(ta.stars, tb.stars), 3))
	}
	if n < 1.5 {
		return 0
	}
	if a.kind == b.kind {
		n++
	}
	return n + b.rating/5
}

// because are, for some of the last things the person saw and didn't dislike,
// what else here is like them.
func (c *call) because() (any, error) {
	films, err := c.filmsOf(c.r, isMovie)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	known, err := c.allTraits(c.r.Context())
	if err != nil {
		return nil, err
	}
	of := func(f *film) *traits { kind, item := f.online(); return known[kind][item] }
	all := append(films, shows...)
	var seen, new []*film
	for _, f := range all {
		switch {
		case f.played > 0 && (f.seen || f.kind == "Series" && f.unseen < f.episodes):
			if f.stars == 0 || f.stars >= 6 {
				seen = append(seen, f)
			}
		case f.played == 0 && !f.seen && f.unseen == f.episodes && (f.stars == 0 || f.stars >= 6):
			new = append(new, f)
		}
	}
	slices.SortStableFunc(seen, func(a, b *film) int { return cmp.Compare(b.played, a.played) })
	seen = seen[:min(len(seen), becauseOf)]
	// The best liked of the last ones first, then the newest.
	liked := func(f *film) int {
		if f.favorite || f.stars >= 8 {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(seen, func(a, b *film) int { return liked(b) - liked(a) })
	out := []obj{}
	shown := map[string]bool{}
	for _, s := range seen {
		if len(out) == becauseRows {
			break
		}
		points := map[*film]float64{}
		for _, f := range new {
			if !shown[f.uid] {
				if n := alike(s, f, of(s), of(f)); n > 0 {
					points[f] = n
				}
			}
		}
		if len(points) < 3 {
			continue
		}
		best := slices.SortedStableFunc(maps.Keys(points), func(a, b *film) int { return cmp.Or(cmp.Compare(points[b], points[a]), cmp.Compare(a.sort, b.sort)) })
		best = best[:min(len(best), becauseEach)]
		for _, f := range best {
			shown[f.uid] = true
		}
		out = append(out, obj{"of": s.card(), "films": cards(best)})
	}
	return out, nil
}

// facet is what a film can be chosen by besides what its card says. A series
// has what its episodes do.
type facet struct {
	Sound []string `json:"sound,omitempty"`
	Words []string `json:"words,omitempty"`
	By    []int64  `json:"by,omitempty"` // who directed or created it
	Each  int      `json:"each,omitempty"`
}

// facets are those of all, for the page that filters them. It is asked for
// only when someone does.
func (c *call) facets() (any, error) {
	out, byItem, err := c.allFacets()
	if err != nil {
		return nil, err
	}
	names := map[int64]string{}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT c.kind, c.item, p.id, p.name FROM movies_credits c JOIN movies_people p ON p.id = c.person WHERE c.job IN ('Director', 'Creator') ORDER BY c.place`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name string
		var item, person int64
		if err := rows.Scan(&kind, &item, &person, &name); err != nil {
			return nil, err
		}
		if x := byItem[kind][item]; x != nil {
			x.By = append(x.By, person)
			names[person] = name
		}
	}
	return obj{"of": out, "people": names}, rows.Err()
}

// allFacets are the facets by uid, and by kind and number.
func (c *call) allFacets() (out map[string]*facet, byItem map[string]map[int64]*facet, err error) {
	fs, err := c.filmsOf(c.r, `1`)
	if err != nil {
		return nil, nil, err
	}
	out = map[string]*facet{}
	byItem = map[string]map[int64]*facet{"movie": {}, "tv": {}}
	add := func(to *[]string, lang string) {
		if lang != "" && lang != "und" && !slices.Contains(*to, lang) {
			*to = append(*to, lang)
		}
	}
	times := map[*facet][]float64{}
	for _, f := range fs {
		uid := f.uid
		if f.kind == "Episode" {
			uid = f.show.uid
		}
		x := out[uid]
		if x == nil {
			x = &facet{}
			out[uid] = x
			kind, item := f.online()
			byItem[kind][item] = x
		}
		in, subs, err := f.read()
		if err != nil {
			return nil, nil, err
		}
		for _, s := range in.Streams {
			switch s.Type {
			case "audio":
				add(&x.Sound, s.Lang)
			case "subtitle":
				add(&x.Words, s.Lang)
			}
		}
		for _, s := range subs {
			add(&x.Words, s.Lang)
		}
		if f.kind == "Episode" && f.seconds > 0 {
			times[x] = append(times[x], f.seconds)
		}
	}
	for x, all := range times { // the usual one: some are double
		slices.Sort(all)
		x.Each = int(all[len(all)/2])
	}
	return out, byItem, nil
}

// webCalendar are the episodes of the series the person follows that are
// first shown between two days, here or not.
func (c *call) webCalendar() (any, error) {
	from, to := c.q.Get("from"), c.q.Get("to")
	a, err1 := time.Parse(time.DateOnly, from)
	b, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil || b.Sub(a) > 400*24*time.Hour {
		return nil, refused(http.StatusBadRequest)
	}
	shows, err := c.showsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	known, err := c.allSaid(c.r.Context())
	if err != nil {
		return nil, err
	}
	eps, err := c.filmsOf(c.r, isEpisode)
	if err != nil {
		return nil, err
	}
	type number struct {
		show    int64
		season  int
		episode int
	}
	here := map[number]*film{}
	for _, e := range eps {
		for n := e.episode; n > 0 && n <= max(e.episode, e.last); n++ {
			here[number{e.show.id, e.season, n}] = e
		}
	}
	out := []obj{}
	for _, s := range shows {
		x, ok := known["tv"+strconv.FormatInt(s.id, 10)]
		if !ok || x.tmdb == 0 {
			continue
		}
		var mine []obj
		add := func(season, n int, title, aired string) {
			if aired < from || aired > to {
				return
			}
			o := obj{"show": s.title, "id": s.uid, "season": season, "episode": n, "title": title, "day": aired}
			if e := here[number{s.id, season, n}]; e != nil {
				o["id"], o["here"], o["seen"] = e.uid, true, e.seen
			}
			mine = append(mine, o)
		}
		for n, season := range x.Seasons {
			for i, e := range season.Episodes {
				add(n, i, e.Title, e.Aired)
			}
		}
		if n := x.Next; n.Aired != "" && !hasKey(x.Seasons[n.Season].Episodes, n.Episode) {
			add(n.Season, n.Episode, n.Title, n.Aired)
		}
		if len(mine) == 0 {
			continue
		}
		on, err := c.isFollowed(c.r.Context(), c.user.ID, s.id)
		if err != nil {
			return nil, err
		}
		if on {
			out = append(out, mine...)
		}
	}
	slices.SortFunc(out, func(a, b obj) int {
		return cmp.Or(cmp.Compare(a["day"].(string), b["day"].(string)), cmp.Compare(a["show"].(string), b["show"].(string)), a["season"].(int)-b["season"].(int), a["episode"].(int)-b["episode"].(int))
	})
	return out, nil
}
