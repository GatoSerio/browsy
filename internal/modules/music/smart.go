package music

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// Smart playlists: their owner says what songs they have, and they keep
// themselves up to date. Music apps get them as any other playlist.

const (
	smartFresh = time.Minute    // looked at again after this
	dailyFresh = 24 * time.Hour // those in no order have other songs each day
	maxSmart   = 2000
)

var (
	errRules = sayNo{http.StatusBadRequest, "those rules don't make a playlist"}
	errSmart = apiError{50, "this playlist chooses its own songs"}
)

// ruleNames is what a rule can be about: what the song finder takes.
var ruleNames = []string{"genre", "from", "to", "bpmFrom", "bpmTo", "quality", "played", "lately", "notLately", "added", "starred", "rating", "sort", "size"}

func rulesOf(s string) (url.Values, error) {
	in, err := url.ParseQuery(s)
	if err != nil {
		return nil, errRules
	}
	out := url.Values{}
	for _, k := range ruleNames {
		for _, v := range in[k] {
			if v = clean(v, 200); v != "" && !slices.Contains(out[k], v) {
				out.Add(k, v)
			}
		}
		if k != "genre" && len(out[k]) > 1 || len(out[k]) > 30 {
			return nil, errRules
		}
	}
	return out, nil
}

// choose finds the songs the rules ask for, among those the person sees.
func (c *call) choose(rules url.Values) ([]int64, error) {
	d := *c
	d.q = rules
	more, order, args := d.wanted()
	w, all := d.where(more, args...)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id`+from+`WHERE `+w+` ORDER BY `+order+` LIMIT ?`,
		append(append([]any{c.user.ID}, all...), max(d.num("size", 100, maxSmart), 1))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// freshen brings the person's smart playlists up to date: one, or all with
// 0. Those of others are as their owner last had them.
func (c *call) freshen(only int64, now bool) error {
	if c.q.Get("musicFolderId") != "" {
		return nil // the songs seen are not all of the person's
	}
	if err := c.brainzLists(); err != nil {
		return err
	}
	type smart struct {
		id    int64
		rules url.Values
	}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT s.playlist_id, s.rules, s.made_at FROM music_smart s JOIN music_playlists p ON p.id = s.playlist_id
		WHERE p.user_id = ? AND ? IN (0, p.id)`, c.user.ID, only)
	if err != nil {
		return err
	}
	defer rows.Close()
	var old []smart
	for rows.Next() {
		var s smart
		var rules string
		var made int64
		if err := rows.Scan(&s.id, &rules, &made); err != nil {
			return err
		}
		if s.rules, err = rulesOf(rules); err != nil {
			return err
		}
		lasts := smartFresh
		if s.rules.Get("sort") == "random" {
			lasts = dailyFresh
		}
		if now || time.Since(time.Unix(made, 0)) >= lasts {
			old = append(old, s)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, s := range old {
		ids, err := c.choose(s.rules)
		if err != nil {
			return err
		}
		if err := c.change(func(tx *sql.Tx) error {
			// First a write, so that two at once wait for each other.
			if _, err := tx.Exec(`UPDATE music_smart SET made_at = ? WHERE playlist_id = ?`, time.Now().Unix(), s.id); err != nil {
				return err
			}
			had, err := idsOf(tx.Query(`SELECT song_id FROM music_playlist_songs WHERE playlist_id = ? ORDER BY pos`, s.id))
			if err != nil || slices.Equal(had, ids) {
				return err
			}
			return c.setSongs(tx, s.id, ids)
		}); err != nil {
			return err
		}
	}
	return nil
}

func idsOf(rows *sql.Rows, err error) (ids []int64, _ error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// byHand refuses to put songs in a playlist that chooses its own.
func (c *call) byHand(id int64) error {
	var smart bool
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT EXISTS (SELECT 1 FROM music_smart WHERE playlist_id = ?1) OR EXISTS (SELECT 1 FROM music_brainz_lists WHERE playlist_id = ?1)`, id).Scan(&smart)
	if err == nil && smart {
		err = errSmart
	}
	return err
}

type smartList struct {
	ID    string `json:"id"`
	Rules string `json:"rules"`
}

// smartLists are the person's own, with their rules.
func (c *call) smartLists() (any, error) {
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT s.playlist_id, s.rules FROM music_smart s JOIN music_playlists p ON p.id = s.playlist_id WHERE p.user_id = ? ORDER BY p.id`, c.user.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []smartList{}
	for rows.Next() {
		var id int64
		var s smartList
		if err := rows.Scan(&id, &s.Rules); err != nil {
			return nil, err
		}
		s.ID = "pl-" + strconv.FormatInt(id, 10)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (c *call) smartOf() (int64, error) {
	c.q.Set("id", chi.URLParam(c.r, "id"))
	id, err := c.mine("id")
	if err == nil && !errors.Is(c.byHand(id), errSmart) {
		err = errUnknown
	}
	return id, err
}

func (c *call) smartNew() (any, error) {
	var req struct{ Name, Rules string }
	if err := c.read(&req); err != nil {
		return nil, err
	}
	rules, err := rulesOf(req.Rules)
	if err != nil {
		return nil, err
	}
	// Made as any other, so with the same limits.
	c.q = url.Values{"name": {req.Name}}
	made, err := c.createPlaylist()
	if err != nil {
		return nil, err
	}
	id, err := playlistID(made["playlist"].(obj)["id"].(string))
	if err != nil {
		return nil, err
	}
	if _, err := c.DB().ExecContext(c.r.Context(), `INSERT INTO music_smart(playlist_id, rules, made_at) VALUES (?, ?, 0)`, id, rules.Encode()); err != nil {
		return nil, err
	}
	return smartList{made["playlist"].(obj)["id"].(string), rules.Encode()}, c.freshen(id, true)
}

func (c *call) smartChange() (any, error) {
	id, err := c.smartOf()
	if err != nil {
		return nil, err
	}
	var req struct{ Rules string }
	if err := c.read(&req); err != nil {
		return nil, err
	}
	rules, err := rulesOf(req.Rules)
	if err != nil {
		return nil, err
	}
	if _, err := c.DB().ExecContext(c.r.Context(), `UPDATE music_smart SET rules = ? WHERE playlist_id = ?`, rules.Encode(), id); err != nil {
		return nil, err
	}
	return obj{}, c.freshen(id, true)
}

// smartAgain chooses the songs again now.
func (c *call) smartAgain() (any, error) {
	id, err := c.smartOf()
	if err != nil {
		return nil, err
	}
	return obj{}, c.freshen(id, true)
}

// smartStop leaves it a playlist like the others, with the songs it has.
func (c *call) smartStop() (any, error) {
	id, err := c.smartOf()
	if err != nil {
		return nil, err
	}
	_, err = c.DB().ExecContext(c.r.Context(), `DELETE FROM music_smart WHERE playlist_id = ?`, id)
	if err == nil { // one of ListenBrainz's: no other is made of its kind
		_, err = c.DB().ExecContext(c.r.Context(), `UPDATE music_brainz_lists SET playlist_id = NULL WHERE playlist_id = ?`, id)
	}
	return obj{}, err
}

// ---- radio ----

// like finds songs that go with one: of its artists and genres, about as
// fast and as old, and a little by chance. Those the person likes come
// sooner, and those just heard later. With all, it doesn't end at the songs
// that have something in common.
func (c *call) like(one int64, count int, not []int64, all bool) ([]obj, error) {
	join := fmt.Sprintf(`JOIN music_songs o ON o.id = %[1]d
		LEFT JOIN (SELECT b.song_id AS id, count(*) AS n FROM music_genres a JOIN music_genres b ON b.key = a.key WHERE a.song_id = %[1]d GROUP BY b.song_id) g ON g.id = f.id
		LEFT JOIN (SELECT DISTINCT b.song_id AS id FROM music_artists a JOIN music_artists b ON b.key = a.key AND b.album = 0 WHERE a.song_id = %[1]d AND a.album = 0) s ON s.id = f.id `, one)
	more := `f.id != ? AND f.id NOT IN (SELECT value FROM json_each(?))`
	if !all {
		more += ` AND (g.id IS NOT NULL OR s.id IS NOT NULL)`
	}
	if not == nil {
		not = []int64{}
	}
	known, err := json.Marshal(not)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	list, err := c.songsJoin(join, more, `ORDER BY
		CASE WHEN s.id IS NULL THEN 0 ELSE 2.5 END + 2.0 * min(coalesce(g.n, 0), 2)
		+ CASE WHEN f.bpm = 0 OR o.bpm = 0 THEN 0 WHEN abs(f.bpm - o.bpm) <= o.bpm * 0.06 THEN 2 WHEN abs(f.bpm - o.bpm) <= o.bpm * 0.15 THEN 1 ELSE -0.5 END
		+ CASE WHEN f.year = 0 OR o.year = 0 THEN 0 WHEN abs(f.year - o.year) <= 3 THEN 1.5 WHEN abs(f.year - o.year) <= 10 THEN 0.75 ELSE 0 END
		+ CASE WHEN m.starred > 0 OR m.rating >= 4 THEN 0.75 WHEN m.rating IN (1, 2) THEN -3 ELSE 0 END
		- CASE WHEN m.played > ? THEN 4 WHEN m.played > ? THEN 1 ELSE 0 END
		+ abs(random() % 1000) / 400.0 DESC LIMIT ?`, one, string(known), now-6*3600, now-2*86400, count*3)
	if err != nil {
		return nil, err
	}
	return apart(list, count), nil
}

// apart takes the first songs, but for an artist that was in one of the
// three before, while there are others.
func apart(list []obj, count int) []obj {
	out := []obj{}
	for len(list) > 0 && len(out) < count {
		at := max(0, slices.IndexFunc(list, func(x obj) bool {
			return !slices.ContainsFunc(out[max(0, len(out)-3):], func(y obj) bool { return x["artistId"] == y["artistId"] })
		}))
		out = append(out, list[at])
		list = slices.Delete(list, at, at+1)
	}
	return out
}

// radio is some songs more, after those it had.
func (c *call) radio() (any, error) {
	var req struct {
		ID  string
		Not []string
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	one, err := c.seed(req.ID)
	if err != nil {
		return nil, err
	}
	if len(req.Not) > 5000 {
		req.Not = req.Not[len(req.Not)-5000:]
	}
	var not []int64
	for _, s := range req.Not {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			not = append(not, n)
		}
	}
	songs, err := c.like(one, 30, not, true)
	if err != nil || len(not) > 0 {
		return songs, err
	}
	first, err := c.songs(`f.id = ?`, ``, one)
	return append(first, songs...), err
}
