package movies

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// What each person thinks of what they saw, when they saw it, and their year.

func (l *library) diaryRoutes(r chi.Router) {
	r.Put("/item/{id}/stars", l.fromWeb((*call).webStars))
	r.Get("/item/{id}/diary", l.fromWeb((*call).diaryOf))
	r.Post("/item/{id}/diary", l.fromWeb((*call).diaryAdd))
	r.Put("/diary/{row}", l.fromWeb((*call).diaryChange))
	r.Delete("/diary/{row}", l.fromWeb((*call).diaryRemove))
	r.Get("/year", l.fromWeb((*call).year))
}

// sameTime: the end of a film heard of again within this is of the same time
// they saw it.
const sameTime = 3 * time.Hour

// saw writes that a person saw a film to its end.
func (l *library) saw(ctx context.Context, user, film int64, at time.Time) error {
	_, err := l.DB().ExecContext(ctx, `INSERT INTO movies_diary(user_id, film_id, at, title, show, season, episode, last, year, seconds, genres, ids, stars)
		SELECT ?1, f.id, ?3, f.title, coalesce(s.title, ''), f.season, f.episode, f.episode_to, coalesce(s.year, f.year), f.seconds, coalesce(s.genres, f.genres), coalesce(s.ids, f.ids),
			coalesce((SELECT stars FROM movies_marks WHERE user_id = ?1 AND film_id = ?2), 0)
		FROM movies_films f LEFT JOIN movies_shows s ON s.id = f.show_id
		WHERE f.id = ?2 AND NOT EXISTS (SELECT 1 FROM movies_diary WHERE user_id = ?1 AND film_id = ?2 AND abs(at - ?3) < max(?4, f.seconds))`,
		user, film, at.Unix(), int64(sameTime/time.Second))
	return err
}

func (c *call) sawIt(ctx context.Context, f *film, at time.Time) error {
	defer c.tellTrakt()
	return c.saw(ctx, c.user.ID, f.id, at)
}

func (c *call) webStars() (any, error) {
	var req struct {
		Stars int `json:"stars"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	f, err := c.any()
	if err != nil {
		return nil, err
	}
	if req.Stars < 0 || req.Stars > 10 || f.kind == "Season" {
		return nil, refused(http.StatusBadRequest)
	}
	return obj{"ok": true}, c.setStars(f, req.Stars)
}

// setStars gives up to 10, which are halves; 0 is none.
func (c *call) setStars(f *film, stars int) error {
	ctx := c.r.Context()
	table, col := "movies_marks", "film_id"
	if f.path == "" {
		table, col = "movies_show_marks", "show_id"
	}
	if _, err := c.DB().ExecContext(ctx, `INSERT INTO `+table+`(user_id, `+col+`, stars, stars_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, `+col+`) DO UPDATE SET stars = excluded.stars, stars_at = excluded.stars_at`, c.user.ID, f.id, stars, time.Now().UnixMilli()); err != nil {
		return err
	}
	if f.path != "" { // it stays there when the film goes
		if _, err := c.DB().ExecContext(ctx, `UPDATE movies_diary SET stars = ? WHERE user_id = ? AND film_id = ?`, stars, c.user.ID, f.id); err != nil {
			return err
		}
	}
	c.tellTrakt()
	return nil
}

// ---- when they saw it ----

func (c *call) diaryOf() (any, error) {
	f, err := c.film()
	if err != nil {
		return nil, err
	}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT id, at FROM movies_diary WHERE user_id = ? AND film_id = ? ORDER BY at DESC`, c.user.ID, f.id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out = append(out, obj{"id": id, "at": at})
	}
	return out, rows.Err()
}

func (c *call) zone() *time.Location {
	if z, err := time.LoadLocation(c.q.Get("zone")); err == nil {
		return z
	}
	return time.UTC
}

// readDay is the day in the request: now if it is today, else at noon.
func (c *call) readDay() (time.Time, error) {
	var req struct {
		Day string `json:"day"`
	}
	if err := readBody(c.r, &req); err != nil {
		return time.Time{}, err
	}
	return sawDay(req.Day, c.zone())
}

func sawDay(text string, zone *time.Location) (time.Time, error) {
	now := time.Now().In(zone)
	day, err := time.ParseInLocation(time.DateOnly, text, zone)
	if err != nil || day.Year() < 1900 || day.After(now) {
		return time.Time{}, refusal("choose the day you watched it")
	}
	if text == now.Format(time.DateOnly) {
		return now, nil
	}
	return day.Add(12 * time.Hour), nil
}

func (c *call) diaryAdd() (any, error) {
	f, err := c.film()
	if err != nil {
		return nil, err
	}
	at, err := c.readDay()
	if err != nil {
		return nil, err
	}
	return obj{"ok": true}, c.sawOn(f, at)
}

func (c *call) sawOn(f *film, at time.Time) error {
	if err := c.sawIt(c.r.Context(), f, at); err != nil {
		return err
	}
	if !f.seen {
		f.seen, f.position, f.plays = true, 0, max(f.plays, 1)
	}
	f.played = max(f.played, at.Unix())
	return c.keep(c.r.Context(), f)
}

func (c *call) diaryChange() (any, error) {
	at, err := c.readDay()
	if err != nil {
		return nil, err
	}
	return c.diaryDo(`UPDATE movies_diary SET at = ? WHERE id = ? AND user_id = ?`, at.Unix())
}

func (c *call) diaryRemove() (any, error) {
	return c.diaryDo(`DELETE FROM movies_diary WHERE id = ? AND user_id = ?`)
}

func (c *call) diaryDo(q string, args ...any) (any, error) {
	id, _ := strconv.ParseInt(chi.URLParam(c.r, "row"), 10, 64)
	res, err := c.DB().ExecContext(c.r.Context(), q, append(args, id, c.user.ID)...)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return nil, notFound
	}
	return obj{"ok": true}, nil
}

// ---- a year of it ----

type diaryRow struct {
	id, film, at  int64
	title, show   string
	season        int
	episode, last int
	year, stars   int
	seconds       float64
	genres        []string
	ids           map[string]string
}

func (l *library) diary(ctx context.Context, user int64, where string, args ...any) ([]diaryRow, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, coalesce(film_id, 0), at, title, show, season, episode, last, year, stars, seconds, genres, ids FROM movies_diary WHERE user_id = ? AND (`+where+`) ORDER BY at, id`, append([]any{user}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []diaryRow
	for rows.Next() {
		var d diaryRow
		var genres, ids string
		if err := rows.Scan(&d.id, &d.film, &d.at, &d.title, &d.show, &d.season, &d.episode, &d.last, &d.year, &d.stars, &d.seconds, &genres, &ids); err != nil {
			return nil, err
		}
		if err := cmp.Or(json.Unmarshal([]byte(genres), &d.genres), json.Unmarshal([]byte(ids), &d.ids)); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type counted struct {
	Name string `json:"name"`
	N    int    `json:"n"`
}

// most are those counted most, the names in order among equals.
func most(of map[string]int, n int) []counted {
	out := []counted{}
	for name, x := range of {
		if name != "" {
			out = append(out, counted{name, x})
		}
	}
	slices.SortFunc(out, func(a, b counted) int { return cmp.Or(cmp.Compare(b.N, a.N), strings.Compare(a.Name, b.Name)) })
	return out[:min(len(out), n)]
}

func (c *call) year() (any, error) {
	zone := c.zone()
	now := time.Now().In(zone)
	year := atoi(c.q.Get("year"))
	if year < 1900 || year > 9999 {
		year = now.Year()
	}
	all, err := c.diary(c.r.Context(), c.user.ID, `1`)
	if err != nil {
		return nil, err
	}
	years := map[int]bool{now.Year(): true, year: true}
	var filmsBy, episodesBy [12]int
	var seconds [12]float64
	films := []obj{}
	genres, shows, days := map[string]int{}, map[string]int{}, map[string]bool{}
	at := map[int64]obj{}        // a film here → its row
	inShow := map[string]int64{} // a series → an episode of it here
	seenBefore := map[string]bool{}
	for _, d := range all {
		t := time.Unix(d.at, 0).In(zone)
		years[t.Year()] = true
		again := seenBefore[d.key()]
		seenBefore[d.key()] = true
		if t.Year() != year {
			continue
		}
		m := t.Month() - 1
		seconds[m] += d.seconds
		days[t.Format(time.DateOnly)] = true
		for _, g := range d.genres {
			genres[g]++
		}
		if d.show != "" {
			episodesBy[m]++
			shows[d.show]++
			if d.film > 0 {
				inShow[d.show] = d.film
			}
			continue
		}
		filmsBy[m]++
		o := obj{"id": d.id, "title": d.title, "year": d.year, "day": t.Format(time.DateOnly), "stars": d.stars, "again": again}
		films = append(films, o)
		if d.film > 0 {
			at[d.film] = o
		}
	}
	// Those still here, to open them.
	here, err := c.filmsOf(c.r, `f.id IN (SELECT film_id FROM movies_diary WHERE user_id = ? AND film_id IS NOT NULL)`, c.user.ID)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*film{}
	for _, f := range here {
		byID[f.id] = f
		if o := at[f.id]; o != nil {
			o["film"] = f.card()
		}
	}
	slices.Reverse(films)
	series := []obj{}
	for _, s := range most(shows, 10) {
		o := obj{"title": s.Name, "episodes": s.N}
		if f := byID[inShow[s.Name]]; f != nil {
			o["id"], o["picture"] = f.show.uid, version(f.show.poster, f.show.posterTime)
		}
		series = append(series, o)
	}
	people, err := c.yearPeople(year, zone)
	if err != nil {
		return nil, err
	}
	inOrder := slices.Sorted(maps.Keys(years))
	slices.Reverse(inOrder)
	return obj{"year": year, "years": inOrder, "films": films, "filmsBy": filmsBy, "episodesBy": episodesBy, "seconds": seconds,
		"genres": most(genres, 8), "shows": series, "days": len(days), "people": people}, nil
}

// key is the same for each time one thing was seen.
func (d diaryRow) key() string {
	return strings.Join([]string{fold(d.show), fold(d.title), strconv.Itoa(d.year), strconv.Itoa(d.season), strconv.Itoa(d.episode)}, "/")
}

// yearPeople are who the person saw in most films and series that year, of
// those still known.
func (c *call) yearPeople(year int, zone *time.Location) (obj, error) {
	from, to := time.Date(year, 1, 1, 0, 0, 0, 0, zone).Unix(), time.Date(year+1, 1, 1, 0, 0, 0, 0, zone).Unix()
	out := obj{}
	for name, job := range map[string]string{"actors": "Actor", "directors": "Director"} {
		rows, err := c.DB().QueryContext(c.r.Context(), `SELECT p.id, p.name, p.picture != '', COUNT(*) FROM movies_credits x JOIN movies_people p ON p.id = x.person
			WHERE x.job = ? AND x.place < 24 AND (x.kind, x.item) IN (SELECT CASE WHEN f.show_id IS NULL THEN 'movie' ELSE 'tv' END, coalesce(f.show_id, f.id) FROM movies_diary d JOIN movies_films f ON f.id = d.film_id WHERE d.user_id = ? AND d.at >= ? AND d.at < ?)
			GROUP BY p.id HAVING COUNT(*) > 1 ORDER BY COUNT(*) DESC, p.name LIMIT 6`, job, c.user.ID, from, to)
		if err != nil {
			return nil, err
		}
		list := []obj{}
		for rows.Next() {
			var id int64
			var n int
			var who string
			var picture bool
			if err := rows.Scan(&id, &who, &picture, &n); err != nil {
				rows.Close()
				return nil, err
			}
			list = append(list, obj{"id": id, "name": who, "picture": picture, "n": n})
		}
		if err := cmp.Or(rows.Err(), rows.Close()); err != nil {
			return nil, err
		}
		out[name] = list
	}
	return out, nil
}
