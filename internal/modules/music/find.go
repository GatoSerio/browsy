package music

import (
	"net/http"
	"strings"
	"time"
)

// What the web app's pages show: songs and albums by decade, genre, BPM and
// quality, and all a file says about itself.

// asJSON serves what f gives to the web app.
func (l *library) asJSON(f func(*call) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := l.webCall(w, r)
		if !ok {
			return
		}
		v, err := f(c)
		if err != nil {
			l.refused(w, err)
			return
		}
		l.JSON(w, http.StatusOK, v)
	}
}

// quality is a condition for songs. Only what loses nothing says its bits.
var quality = map[string]string{
	"lossless": `f.bits > 0`,
	"hires":    `(f.bits > 16 OR f.bits > 0 AND f.rate > 48000)`,
	"lossy":    `(f.bits = 0 AND f.bitrate > 0)`,
	"low":      `(f.bits = 0 AND f.bitrate BETWEEN 1 AND 191)`,
}

// asked is what the person filters by, as a condition for songs.
func (c *call) asked() (string, []any) {
	cond, args := []string{}, []any{}
	and := func(s string, a ...any) { cond, args = append(cond, s), append(args, a...) }
	if of := c.q["genre"]; len(of) > 0 && of[0] != "" { // one of them
		keys := make([]any, len(of))
		for i, g := range of {
			keys[i] = fold(g)
		}
		and(`f.id IN (SELECT song_id FROM music_genres WHERE key IN (?`+strings.Repeat(`, ?`, len(of)-1)+`))`, keys...)
	}
	if at, names := nameTables[c.q.Get("named")], c.q["name"]; at != "" && len(names) > 0 { // written just so
		and(`f.id IN (SELECT song_id FROM `+at+` WHERE name IN (?`+strings.Repeat(`, ?`, len(names)-1)+`))`, anys(names)...)
	}
	between := func(col string, from, to int) {
		if from > 0 || to > 0 {
			if to == 0 {
				to = 9999
			}
			and(col+` BETWEEN ? AND ?`, max(from, 1), to)
		}
	}
	between("f.year", c.num("from", 0, 9999), c.num("to", 0, 9999))
	between("round(f.bpm)", c.num("bpmFrom", 0, 999), c.num("bpmTo", 0, 999))
	if q := quality[c.q.Get("quality")]; q != "" {
		and(q)
	}
	if c.q.Get("starred") != "" {
		and(`m.starred > 0`)
	}
	if n := c.num("rating", 0, 5); n > 0 {
		and(`m.rating >= ?`, n)
	}
	ago := func(name string) (int64, bool) {
		n := c.num(name, 0, 36500)
		return time.Now().AddDate(0, 0, -n).Unix(), n > 0
	}
	if t, ok := ago("added"); ok {
		and(`f.added_at >= ?`, t)
	}
	if t, ok := ago("lately"); ok {
		and(`m.played >= ?`, t)
	}
	if t, ok := ago("notLately"); ok {
		and(`coalesce(m.played, 0) < ?`, t)
	}
	if l := lacks[c.q.Get("lacks")]; l != "" {
		and(l)
	}
	if k, ok := strings.CutPrefix(c.q.Get("artist"), "ar-"); ok {
		and(`f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`, k)
	}
	return strings.Join(cond, " AND "), args
}

var songOrders = map[string]string{
	"title":    `f.sort_title, f.id`,
	"artist":   `f.sort_artist, f.year, f.sort_album, ` + inAlbum,
	"year":     `f.year = 0, f.year DESC, f.sort_artist, f.sort_album, ` + inAlbum,
	"oldest":   `f.year = 0, f.year, f.sort_artist, f.sort_album, ` + inAlbum,
	"newest":   `f.added_at DESC, f.sort_artist, f.sort_album, ` + inAlbum,
	"frequent": `coalesce(m.plays, 0) DESC, f.sort_title, f.id`,
	"recent":   `coalesce(m.played, 0) DESC, f.sort_title, f.id`,
	"slowest":  `f.bpm = 0, f.bpm, f.sort_title, f.id`,
	"fastest":  `f.bpm DESC, f.sort_title, f.id`,
	"longest":  `f.duration DESC, f.id`,
	"shortest": `f.duration, f.id`,
	"random":   `random()`,
}

const neverPlayed = `coalesce(m.plays, 0) = 0`

// wanted is what songs the person asks for, and in what order.
func (c *call) wanted() (more, order string, args []any) {
	more, args = c.asked()
	switch c.q.Get("played") {
	case "never":
		more = and(more, neverPlayed)
	case "yes":
		more = and(more, `m.plays > 0`)
	}
	if order = songOrders[c.q.Get("sort")]; order == "" {
		order = songOrders["title"]
	}
	return more, order, args
}

func (c *call) findSongs() (any, error) {
	more, order, args := c.wanted()
	return c.songs(more, `ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, c.num("size", 100, 2000), c.num("offset", 0, 1e9))...)
}

func and(a, b string) string {
	if a == "" {
		return b
	}
	return a + " AND " + b
}

var albumOrders = map[string]string{
	"newest":               `its_added DESC, sort_name`,
	"alphabeticalByName":   `sort_name, its_sort_artist`,
	"alphabeticalByArtist": `its_sort_artist, its_year, sort_name`,
	"year":                 `its_year = 0, its_year DESC, its_sort_artist, sort_name`,
	"oldest":               `its_year = 0, its_year, its_sort_artist, sort_name`,
	"recent":               `its_played DESC, sort_name`,
	"frequent":             `its_plays DESC, sort_name`,
	"random":               `random()`,
}

// findAlbums: an album counts if a song of it does. Its songs are all
// counted, so the condition isn't one for them.
func (c *call) findAlbums() (any, error) {
	cond, args := c.asked()
	having := ""
	if cond != "" {
		having = `max(` + cond + `) = 1`
	}
	order := albumOrders[c.q.Get("sort")]
	switch c.q.Get("sort") {
	case "":
		order = albumOrders["newest"]
	case "recent", "frequent":
		having = and(having, `its_plays > 0`)
	}
	if order == "" {
		order = albumOrders["newest"]
	}
	switch c.q.Get("played") {
	case "never":
		having = and(having, `its_plays = 0`)
	case "yes":
		having = and(having, `its_plays > 0`)
	}
	return c.albums(``, having, `ORDER BY `+order+`, f.album_key LIMIT ? OFFSET ?`, append(args, c.num("size", 60, 500), c.num("offset", 0, 1e9))...)
}

// findBy tells what there is to filter by.
func (c *call) findBy() (any, error) {
	w, args := c.where("")
	var out struct {
		Decades  []int `json:"decades"`
		BPM      bool  `json:"bpm"`
		Lossless bool  `json:"lossless"`
		Lossy    bool  `json:"lossy"`
	}
	out.Decades = []int{}
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT coalesce(max(f.bpm > 0), 0), coalesce(max(f.bits > 0), 0), coalesce(max(f.bits = 0), 0) FROM music_songs f WHERE `+w, args...).Scan(&out.BPM, &out.Lossless, &out.Lossy); err != nil {
		return nil, err
	}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT DISTINCT f.year / 10 * 10 AS d FROM music_songs f WHERE `+w+` AND f.year BETWEEN 1000 AND 9999 ORDER BY d DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d int
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out.Decades = append(out.Decades, d)
	}
	return out, rows.Err()
}
