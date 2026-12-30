package movies

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"
)

// Episodes that aren't here: those still to come, and those that are missing.

// withAway puts in each season the episodes that aren't here, and after them
// the seasons with none.
func (c *call) withAway(f *film, seasons []obj, here []*film) ([]obj, error) {
	s, tmdb, err := c.saidOf(c.r.Context(), "tv", f.show.id)
	if err != nil || tmdb == 0 {
		return seasons, err
	}
	have := map[[2]int]bool{}
	for _, e := range here {
		for n := e.episode; n <= max(e.episode, e.last); n++ {
			have[[2]int{e.season, n}] = true
		}
	}
	in := map[int]bool{}
	for _, o := range seasons {
		n := o["season"].(int)
		in[n] = true
		if have[[2]int{n, 0}] { // one says no number: what is missing isn't known
			continue
		}
		away := []obj{}
		eps := s.Seasons[n].Episodes
		for _, i := range slices.Sorted(maps.Keys(eps)) {
			if n > 0 && !have[[2]int{n, i}] {
				away = append(away, obj{"episode": i, "title": eps[i].Title, "aired": eps[i].Aired})
			}
		}
		if x := s.Next; x.Season == n && x.Aired != "" && !have[[2]int{n, x.Episode}] && !hasKey(eps, x.Episode) {
			away = append(away, obj{"episode": x.Episode, "title": x.Title, "aired": x.Aired})
		}
		o["away"] = away
	}
	for _, n := range slices.Sorted(maps.Keys(s.All)) {
		if r := s.All[n]; n > 0 && !in[n] && (r.Episodes > 0 || r.Aired != "") {
			seasons = append(seasons, obj{"id": "", "season": n, "episodes": []obj{}, "count": r.Episodes, "aired": r.Aired})
		}
	}
	slices.SortStableFunc(seasons, func(a, b obj) int { return cmp.Compare(seasonOrder(a), seasonOrder(b)) })
	return seasons, nil
}

func hasKey(m map[int]episodeSaid, n int) bool { _, ok := m[n]; return ok }

// seasonOrder puts the specials last.
func seasonOrder(o obj) int {
	if n := o["season"].(int); n > 0 {
		return n
	}
	return 1 << 30
}

// soon are the next episodes of the series the person follows, by date.
func (c *call) soon(shows []*film) ([]obj, error) {
	known, err := c.nextOnes(c.r.Context(), time.Now().Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, s := range shows {
		n, ok := known[s.id]
		if !ok {
			continue
		}
		if on, err := c.isFollowed(c.r.Context(), c.user.ID, s.id); err != nil {
			return nil, err
		} else if on {
			o := s.card()
			o["coming"] = n
			out = append(out, o)
		}
	}
	slices.SortStableFunc(out, func(a, b obj) int { return cmp.Compare(a["coming"].(coming).Aired, b["coming"].(coming).Aired) })
	return out[:min(len(out), 12)], nil
}

// wanted are the films and series the person means to watch.
func (c *call) wanted() ([]obj, error) {
	films, err := c.filmsOf(c.r, `m.want`)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `s.id IN (SELECT show_id FROM movies_show_marks WHERE want AND user_id = ?)`, c.user.ID)
	if err != nil {
		return nil, err
	}
	shows = slices.DeleteFunc(shows, func(s *film) bool { return s.unseen < s.episodes }) // begun: it is among the next ones
	return cards(append(films, shows...)), nil
}

func (l *library) nextOnes(ctx context.Context, today string) (map[int64]coming, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT item, json_extract(data, '$.next') FROM movies_online WHERE kind = 'tv' AND json_extract(data, '$.next.aired') >= ?`, today)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]coming{}
	for rows.Next() {
		var id int64
		var b string
		var n coming
		if err := rows.Scan(&id, &b); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(b), &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
