package music

import (
	"errors"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/go-chi/chi/v5"
)

// everything is all that is known about a song: what its file says, word for
// word, and where it is.
func (c *call) everything() (any, error) {
	s, err := c.source(chi.URLParam(c.r, "id"))
	if err != nil {
		return nil, err
	}
	songs, err := c.songs(`f.id = ?`, ``, s.id)
	if err != nil {
		return nil, err
	}
	f, err := c.Open(s.at.disk, s.at.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	info, tags, pictures, err := mediatags.All(f, st.Size())
	if errors.Is(err, mediatags.ErrNone) {
		info, tags, pictures, err = &mediatags.Info{}, []mediatags.Tag{}, []mediatags.Picture{}, nil
	}
	if err != nil || len(songs) == 0 {
		return nil, err
	}
	return obj{"song": songs[0], "disk": s.at.disk, "path": s.at.path, "size": st.Size(), "modified": st.ModTime().Unix(), "info": info, "tags": tags, "pictures": pictures, "lyricsFile": s.lrc}, nil
}

// ---- the page of an artist ----

func (c *call) artistPage() (any, error) {
	key, ok := strings.CutPrefix(chi.URLParam(c.r, "id"), "ar-")
	if !ok {
		return nil, errUnknown
	}
	a, err := c.artists(`a.key = ?`, ``, key)
	if err != nil {
		return nil, err
	}
	if len(a) == 0 {
		return nil, errUnknown
	}
	kinds, order, err := c.kinds(key)
	if err != nil {
		return nil, err
	}
	albums, err := c.albumsByKey(order)
	if err != nil {
		return nil, err
	}
	out := obj{"artist": a[0], "albums": []obj{}, "singles": []obj{}, "compilations": []obj{}, "appears": []obj{}}
	for _, x := range albums {
		k := kinds[strings.TrimPrefix(x["id"].(string), "al-")]
		out[k] = append(out[k].([]obj), x)
	}
	const theirs = `f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`
	w, args := c.where(theirs, key)
	var songs int
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT count(*) FROM music_songs f WHERE `+w, args...).Scan(&songs); err != nil {
		return nil, err
	}
	out["songs"] = songs
	if out["top"], err = c.songs(`m.plays > 0 AND `+theirs, `ORDER BY m.plays DESC, m.played DESC, f.id LIMIT 10`, key); err != nil {
		return nil, err
	}
	if out["similar"], err = c.similarArtists(key, 12); err != nil {
		return nil, err
	}
	_, _, on, err := c.aboutSet(c.r.Context())
	out["wikipedia"] = on
	return out, err
}

// kinds sorts an artist's albums: albums, singles, compilations, and those
// of others they are on. Few files say what they are; the rest go by length.
func (c *call) kinds(key string) (map[string]string, []string, error) {
	w, args := c.where(`f.album_key IN (SELECT s.album_key FROM music_songs s JOIN music_artists x ON x.song_id = s.id WHERE x.key = ? AND s.album != '`+unknownAlbum+`')
		OR f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`, key, key)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.album_key, max(f.kind), max(f.compilation), count(*), max(f.track), max(f.total), max(f.disc), sum(f.duration),
		max(EXISTS (SELECT 1 FROM music_artists x WHERE x.song_id = f.id AND x.album = 1 AND x.key = ?)), max(f.year) AS its_year
		FROM music_songs f WHERE `+w+` GROUP BY f.album_key ORDER BY its_year DESC, min(f.sort_album), f.album_key`, append([]any{key}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out, order := map[string]string{}, []string{}
	for rows.Next() {
		var album, kind string
		var compilation, own bool
		var songs, track, total, disc, year int
		var seconds float64
		if err := rows.Scan(&album, &kind, &compilation, &songs, &track, &total, &disc, &seconds, &own, &year); err != nil {
			return nil, nil, err
		}
		order = append(order, album)
		k := split(strings.ReplaceAll(kind, "/", ";"))
		switch {
		case !own:
			out[album] = "appears"
		case compilation || slices.Contains(k, "compilation"):
			out[album] = "compilations"
		case slices.Contains(k, "single") || slices.Contains(k, "ep"):
			out[album] = "singles"
		// One song of a long album, as downloaders leave them, says how many
		// there are, or has a high number.
		case len(k) == 0 && max(songs, track, total) <= 6 && disc < 2 && seconds < 30*60:
			out[album] = "singles"
		default:
			out[album] = "albums"
		}
	}
	return out, order, rows.Err()
}

func (c *call) albumsByKey(keys []string) ([]obj, error) {
	by := map[string]obj{}
	for part := range slices.Chunk(keys, 500) {
		quoted := make([]string, len(part))
		for i, k := range part {
			quoted[i] = `'` + strings.ReplaceAll(k, `'`, `''`) + `'`
		}
		a, err := c.albums(`f.album_key IN (`+strings.Join(quoted, ",")+`)`, ``, ``)
		if err != nil {
			return nil, err
		}
		for _, x := range a {
			by[strings.TrimPrefix(x["id"].(string), "al-")] = x
		}
	}
	out := []obj{}
	for _, k := range keys {
		if by[k] != nil {
			out = append(out, by[k])
		}
	}
	return out, nil
}

// similarArtists are those in the library with the same genres, rare ones
// counting more, and those they made songs with.
func (c *call) similarArtists(key string, most int) ([]obj, error) {
	w, args := c.where(`a.album = 1`)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT a.key, g.key, count(*) FROM music_artists a CROSS JOIN music_songs f ON f.id = a.song_id
		JOIN music_genres g ON g.song_id = f.id WHERE `+w+` GROUP BY a.key, g.key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	of, in := map[string]map[string]float64{}, map[string]float64{}
	for rows.Next() {
		var a, g string
		var n float64
		if err := rows.Scan(&a, &g, &n); err != nil {
			return nil, err
		}
		if nobody(a) {
			continue
		}
		if of[a] == nil {
			of[a] = map[string]float64{}
		}
		of[a][g] = n
		in[g]++
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	all := float64(len(of))
	for _, gs := range of {
		sum := 0.0
		for g, n := range gs {
			gs[g] = math.Sqrt(n) * math.Log(1+all/in[g])
			sum += gs[g] * gs[g]
		}
		for g := range gs {
			gs[g] /= math.Sqrt(sum)
		}
	}
	score := map[string]float64{}
	for a, gs := range of {
		for g, x := range of[key] {
			score[a] += x * gs[g]
		}
	}
	w, args = c.where(`a.key != ? AND f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`, key, key)
	with, err := c.DB().QueryContext(c.r.Context(), `SELECT DISTINCT a.key FROM music_artists a CROSS JOIN music_songs f ON f.id = a.song_id WHERE `+w, args...)
	if err != nil {
		return nil, err
	}
	defer with.Close()
	for with.Next() {
		var a string
		if err := with.Scan(&a); err != nil {
			return nil, err
		}
		score[a] += 0.5
	}
	if err := with.Err(); err != nil {
		return nil, err
	}
	with.Close()
	delete(score, key)
	var keys []string
	for a, n := range score {
		if n >= 0.3 && !nobody(a) {
			keys = append(keys, a)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if x, y := score[keys[i]], score[keys[j]]; math.Abs(x-y) > 1e-9 {
			return x > y
		}
		return keys[i] < keys[j]
	})
	keys = keys[:min(len(keys), most)]
	if len(keys) == 0 {
		return []obj{}, nil
	}
	args = make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	found, err := c.artists(`a.key IN (`+strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")+`)`, ``, args...)
	if err != nil {
		return nil, err
	}
	at := func(o obj) int { return slices.Index(keys, strings.TrimPrefix(o["id"].(string), "ar-")) }
	sort.Slice(found, func(i, j int) bool { return at(found[i]) < at(found[j]) })
	return found, nil
}

// nobody: the names that stand for no artist.
func nobody(key string) bool { return key == variousKey || key == unknownKey }

var variousKey, unknownKey = keyOf(manyArtists), keyOf(unknownArtist)

// artistOf finds the artist an app means: by their own ID, or an album's or
// a song's of theirs. The name is as the library writes it.
func (c *call) artistOf(id string) (key, name string, err error) {
	more, arg := `a.key = ?`, any(strings.TrimPrefix(id, "ar-"))
	if k, ok := strings.CutPrefix(id, "al-"); ok {
		more, arg = `f.album_key = ? AND a.album = 1 AND a.pos = 0`, k
	} else if !strings.HasPrefix(id, "ar-") {
		n, err := c.songID(id)
		if err != nil {
			return "", "", err
		}
		more, arg = `f.id = ? AND a.album = 0 AND a.pos = 0`, n
	}
	w, args := c.where(more, arg)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT a.key, min(a.name) FROM music_artists a CROSS JOIN music_songs f ON f.id = a.song_id WHERE `+w+` GROUP BY a.key LIMIT 1`, args...)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	if !rows.Next() {
		return "", "", errors.Join(errUnknown, rows.Err())
	}
	err = rows.Scan(&key, &name)
	return key, name, err
}

// artistInfo is what music apps show on an artist's page.
func (c *call) artistInfo(as string) (obj, error) {
	id := c.q.Get("id")
	if id == "" {
		return nil, errMissing
	}
	if strings.HasPrefix(id, "d-") { // a folder
		return obj{as: obj{}}, nil
	}
	key, name, err := c.artistOf(id)
	if err != nil {
		return nil, err
	}
	o := obj{}
	if a, _, err := c.aboutArtist(key, name); err != nil {
		return nil, err
	} else if a != nil && a.Text != "" {
		o["biography"] = element(a.Text)
	}
	similar, err := c.similarArtists(key, c.num("count", 20, 100))
	if err != nil {
		return nil, err
	}
	if len(similar) > 0 {
		o["similarArtist"] = similar
	}
	return obj{as: o}, nil
}
