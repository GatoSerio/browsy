package music

import (
	"cmp"
	"net/http"
	"slices"
	"sort"
	"strings"
)

// What the library lacks, and what looks written in two ways.

// lacks are conditions for songs.
var lacks = map[string]string{
	"cover":  `f.picture = 0`,
	"year":   `f.year = 0`,
	"genre":  `f.genre = ''`,
	"lyrics": `(f.lrc = '' AND f.words = 0)`,
	"names":  `(f.artist = '` + unknownArtist + `' OR f.album = '` + unknownAlbum + `')`,
	// Songs of one folder and one title of album, that show as several.
	"whole": `(f.disk, rtrim(f.path, replace(f.path, '/', '')), f.sort_album) IN (SELECT disk, rtrim(path, replace(path, '/', '')), sort_album FROM music_songs
		WHERE missing_since IS NULL AND album != '` + unknownAlbum + `' GROUP BY 1, 2, 3 HAVING count(DISTINCT album_key) > 1)`,
}

type spelling struct {
	Name  string `json:"name"`
	Songs int    `json:"songs"`
}
type twoWays struct {
	Kind  string     `json:"kind"`
	Names string     `json:"names"` // what they have in common
	Ways  []spelling `json:"ways"`
}

// small words that come and go in names, in the languages music is mostly in.
var smallWords = strings.Fields("the and e y et und os as o a los las el la le les l")

// common is what two ways of writing a name share: "The Cats" and "Cats",
// "Ana & Rui" and "Ana e Rui".
func common(name string) string {
	all := strings.Fields(fold(name))
	some := slices.DeleteFunc(slices.Clone(all), func(w string) bool { return slices.Contains(smallWords, w) })
	if len(some) == 0 {
		some = all
	}
	return strings.Join(some, "")
}

func (c *call) health() (any, error) {
	ctx := c.r.Context()
	w, args := c.where("")
	counts := map[string]int{}
	var songs int
	if err := c.DB().QueryRowContext(ctx, `SELECT count(*) FROM music_songs f WHERE `+w, args...).Scan(&songs); err != nil {
		return nil, err
	}
	for name, cond := range lacks {
		w, args := c.where(cond)
		var n int
		if err := c.DB().QueryRowContext(ctx, `SELECT count(*) FROM music_songs f WHERE `+w, args...).Scan(&n); err != nil {
			return nil, err
		}
		counts[name] = n
	}
	ways := []twoWays{}
	for _, k := range []struct{ kind, table string }{{"artist", "music_artists"}, {"genre", "music_genres"}} {
		list, err := c.waysOf(k.kind, k.table)
		if err != nil {
			return nil, err
		}
		ways = append(ways, list...)
	}
	// What only Browsy says, that an admin can write in the files.
	inside := 0
	if c.admin {
		w, args := c.where(notInside)
		if err := c.DB().QueryRowContext(ctx, `SELECT count(*) FROM music_fixes x CROSS JOIN music_songs f ON f.id = x.song_id WHERE `+w, args...).Scan(&inside); err != nil {
			return nil, err
		}
	}
	return obj{"songs": songs, "lacks": counts, "ways": ways, "inside": inside}, nil
}

func (c *call) waysOf(kind, table string) ([]twoWays, error) {
	w, args := c.where("")
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT x.name, count(DISTINCT x.song_id) FROM `+table+` x CROSS JOIN music_songs f ON f.id = x.song_id WHERE `+w+` GROUP BY x.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	by := map[string][]spelling{}
	for rows.Next() {
		var s spelling
		if err := rows.Scan(&s.Name, &s.Songs); err != nil {
			return nil, err
		}
		if k := common(s.Name); k != "" && s.Name != unknownArtist {
			by[k] = append(by[k], s)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	apart := map[string]bool{}
	rows, err = c.DB().QueryContext(c.r.Context(), `SELECT names FROM music_apart WHERE kind = ?`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		apart[n] = true
	}
	out := []twoWays{}
	for k, ways := range by {
		if len(ways) < 2 || apart[k] {
			continue
		}
		sort.Slice(ways, func(a, b int) bool {
			return ways[a].Songs > ways[b].Songs || ways[a].Songs == ways[b].Songs && ways[a].Name < ways[b].Name
		})
		out = append(out, twoWays{kind, k, ways})
	}
	sort.Slice(out, func(a, b int) bool { return fold(out[a].Ways[0].Name) < fold(out[b].Ways[0].Name) })
	return out, rows.Err()
}

type oneWay struct {
	Kind  string   `json:"kind"`
	Names string   `json:"names"` // what they have in common, for the page
	From  []string `json:"from"`
	To    string   `json:"to"`
}

// oneName writes an artist or genre in one way, in every song that has
// another, in the background.
func (c *call) oneName() (any, error) {
	var req oneWay
	if err := c.read(&req); err != nil {
		return nil, err
	}
	req.To = clean(req.To, 300)
	if req.Kind != "artist" && req.Kind != "genre" || req.To == "" || strings.Contains(req.To, ";") || len(req.From) == 0 || len(req.From) > 20 {
		return nil, sayNo{http.StatusBadRequest, "choose how to write the name"}
	}
	if ok, err := c.editsAny(); err != nil || !ok {
		return nil, cmp.Or(err, error(sayNo{http.StatusForbidden, "only people who can change the files can change their details"}))
	}
	return obj{"n": c.queue(workNames, []step{{req.Kind + req.Names, func(c *call) error { return c.writeOneWay(req) }}}, nil)}, nil
}

func (c *call) writeOneWay(req oneWay) error {
	_, err := c.rename(req)
	return err
}

var nameFields = map[string][]string{"artist": {"artist", "albumArtist"}, "genre": {"genre"}}

// in is a field's names, each written in the one way.
func (o oneWay) in(field string) string {
	names := []string{}
	for _, n := range split(field) {
		if slices.Contains(o.From, n) {
			n = o.To
		}
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return strings.Join(names, "; ")
}

// withName is a condition for the songs that have one of the names to change.
func (c *call) withName(o oneWay) (string, []any) {
	return c.where(`f.id IN (SELECT song_id FROM `+nameTables[o.Kind]+` WHERE name IN (`+strings.TrimSuffix(strings.Repeat("?,", len(o.From)), ",")+`))`, anys(o.From)...)
}

var nameTables = map[string]string{"artist": "music_artists", "genre": "music_genres"}

func anys(of []string) []any {
	out := make([]any, len(of))
	for i, s := range of {
		out[i] = s
	}
	return out
}

// before is what fields of songs said, by song and field.
type before map[int64]map[string]string

// rename leaves out the songs the person may not change. It returns what the
// others said, also when it couldn't go on to the end.
func (c *call) rename(req oneWay) (before, error) {
	in := nameFields[req.Kind]
	w, args := c.withName(req)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id FROM music_songs f WHERE `+w+` ORDER BY f.id`, args...)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	changed, locked, was := 0, 0, before{}
	for part := range slices.Chunk(ids, mostEdited) {
		songs, err := c.editable(part, "")
		if err != nil {
			return was, err
		}
		songs = slices.DeleteFunc(songs, func(s editSong) bool { return s.Locked })
		locked += len(part) - len(songs)
		if len(songs) == 0 {
			continue
		}
		if _, err := c.apply(songs, func(id int64, now func(string) string) map[string]*string {
			out := map[string]*string{}
			for _, f := range in {
				old := now(f)
				if v := req.in(old); v != strings.Join(split(old), "; ") {
					out[f] = &v
					if was[id] == nil {
						was[id] = map[string]string{}
					}
					was[id][f] = old
				}
			}
			return out
		}, nil, nil); err != nil {
			return was, err
		}
		changed += len(songs)
	}
	if changed == 0 && locked > 0 {
		return was, sayNo{http.StatusForbidden, "only people who can change the files can change their details"}
	}
	return was, nil
}

// apart: these names are of different artists, and aren't shown again.
func (c *call) apart() (any, error) {
	var req struct {
		Kind  string `json:"kind"`
		Names string `json:"names"`
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	if req.Kind != "artist" && req.Kind != "genre" && req.Kind != copyApart || req.Names == "" || len(req.Names) > 1000 {
		return nil, sayNo{http.StatusBadRequest, "not understood"}
	}
	if req.Kind == copyApart && !c.admin { // their list
		return nil, sayNo{http.StatusForbidden, "only an admin can do this"}
	}
	if ok, err := c.editsAny(); err != nil || !ok {
		return nil, cmp.Or(err, error(sayNo{http.StatusForbidden, "only people who can change the files can change their details"}))
	}
	_, err := c.DB().ExecContext(c.r.Context(), `INSERT OR IGNORE INTO music_apart(kind, names) VALUES (?, ?)`, req.Kind, req.Names)
	return obj{}, err
}

// editsAny tells whether the person can change some of the songs: a few of
// them, from all over, are tried.
func (c *call) editsAny() (bool, error) {
	w, args := c.where("")
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.disk, min(f.path) FROM music_songs f WHERE `+w+` GROUP BY f.disk, f.album_key LIMIT 2000`, args...)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var at place
		if err := rows.Scan(&at.disk, &at.path); err != nil {
			return false, err
		}
		if c.CanWrite(c.r, at.disk, at.path) {
			return true, nil
		}
	}
	return false, rows.Err()
}
