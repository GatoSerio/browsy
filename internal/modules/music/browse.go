package music

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/GatoSerio/browsy/internal/db"
)

// ---- songs ----

const songCols = `f.id, f.folder_id, f.disk, f.path, f.size, f.added_at, f.title, f.artist, f.album, f.album_artist, f.genre, f.year,
	f.track, f.disc, f.duration, f.bitrate, f.rate, f.channels, f.bits, f.bpm, f.isrc, f.gain, f.art, f.picture, f.album_key,
	coalesce(m.starred, 0), coalesce(m.rating, 0), coalesce(m.plays, 0), coalesce(m.played, 0)`

// from is the songs with the person's marks. It takes one argument, the person.
const from = ` FROM music_songs f LEFT JOIN music_marks m ON m.song_id = f.id AND m.user_id = ? `

// inAlbum is the order of an album's songs.
const inAlbum = `f.disc, f.track, f.sort_title, f.id`

// songs lists the person's songs that meet a condition; rest is what comes
// after WHERE (order, limit).
func (c *call) songs(more, rest string, args ...any) ([]obj, error) {
	return c.songsJoin("", more, rest, args...)
}

func (c *call) songsJoin(join, more, rest string, args ...any) ([]obj, error) {
	w, all := c.where(more, args...)
	folders := map[int64]folder{}
	if known := c.known.Load(); known != nil {
		for _, f := range *known {
			folders[f.ID] = f
		}
	}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT `+songCols+from+join+` WHERE `+w+` `+rest, append([]any{c.user.ID}, all...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, folderID, size, added, art, picture, starred, played int64
		var year, track, disc, bitrate, rate, channels, bits, rating, plays int
		var disk, p, title, artist, album, albumArtist, genre, isrc, gain, albumKey string
		var duration, bpm float64
		if err := rows.Scan(&id, &folderID, &disk, &p, &size, &added, &title, &artist, &album, &albumArtist, &genre, &year,
			&track, &disc, &duration, &bitrate, &rate, &channels, &bits, &bpm, &isrc, &gain, &art, &picture, &albumKey,
			&starred, &rating, &plays, &played); err != nil {
			return nil, err
		}
		format := formatOf(p)
		artists := namesOf(artist)
		o := obj{
			"id": strconv.FormatInt(id, 10), "parent": dirID(folderID, path.Dir(p)), "isDir": false, "isVideo": false, "type": "music", "mediaType": "song",
			"title": title, "album": album, "artist": shown(artist), "displayArtist": shown(artist), "displayAlbumArtist": shown(albumArtist),
			"albumId": "al-" + albumKey, "artistId": artists[0]["id"], "artists": artists, "albumArtists": namesOf(albumArtist),
			"size": size, "suffix": format, "contentType": audio[format], "duration": int(math.Round(duration)), "bitRate": bitrate,
			"path": folders[folderID].within(p), "created": when(added), "playCount": plays,
		}
		if art > 0 {
			o["coverArt"] = artID(art, picture)
		}
		set(o, "year", year)
		set(o, "track", track)
		set(o, "discNumber", disc)
		set(o, "samplingRate", rate)
		set(o, "channelCount", channels)
		set(o, "bitDepth", bits)
		set(o, "userRating", rating)
		set(o, "bpm", int(math.Round(bpm)))
		if isrc != "" {
			o["isrc"] = []string{isrc}
		}
		if g := split(genre); len(g) > 0 {
			o["genre"] = g[0]
			o["genres"] = genresOf(g)
		}
		if gain != "" {
			o["replayGain"] = json.RawMessage(gain)
		}
		if starred > 0 {
			o["starred"] = when(starred)
		}
		if played > 0 {
			o["played"] = when(played)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func set(o obj, key string, n int) {
	if n > 0 {
		o[key] = n
	}
}

// shown is a tag with several names as people read it.
func shown(s string) string { return strings.Join(split(s), ", ") }

func namesOf(s string) (out []obj) {
	for _, n := range split(s) {
		out = append(out, obj{"id": "ar-" + keyOf(n), "name": n})
	}
	if out == nil {
		out = []obj{{"id": "ar-" + keyOf(s), "name": s}}
	}
	return out
}

func genresOf(names []string) (out []obj) {
	for _, n := range names {
		out = append(out, obj{"name": n})
	}
	return out
}

// artID names a picture: apps keep it for good, so another picture has
// another name.
func artID(song, picture int64) string {
	return strconv.FormatInt(song, 10) + "_" + strconv.FormatInt(picture, 36)
}

func (c *call) getSong() (obj, error) {
	id, err := c.songID(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	s, err := c.songs(`f.id = ?`, ``, id)
	if err != nil {
		return nil, err
	}
	if len(s) == 0 {
		return nil, errUnknown
	}
	return obj{"song": s[0]}, nil
}

func (c *call) randomSongs() (obj, error) {
	more, args := `1`, []any{}
	if g := c.q.Get("genre"); g != "" {
		more += ` AND ` + hasGenre
		args = append(args, fold(g))
	}
	if y := c.num("fromYear", 0, 9999); y > 0 {
		more += ` AND f.year >= ?`
		args = append(args, y)
	}
	if y := c.num("toYear", 0, 9999); y > 0 {
		more += ` AND f.year BETWEEN 1 AND ?`
		args = append(args, y)
	}
	s, err := c.songs(more, `ORDER BY random() LIMIT ?`, append(args, c.num("size", 10, 500))...)
	return obj{"randomSongs": obj{"song": s}}, err
}

const hasGenre = `f.id IN (SELECT song_id FROM music_genres WHERE key = ?)`

func (c *call) songsByGenre() (obj, error) {
	s, err := c.songs(hasGenre, `ORDER BY f.sort_artist, f.sort_album, `+inAlbum+` LIMIT ? OFFSET ?`, fold(c.q.Get("genre")), c.num("count", 10, 500), c.num("offset", 0, 1e9))
	return obj{"songsByGenre": obj{"song": s}}, err
}

func (c *call) topSongs() (obj, error) {
	s, err := c.songs(`m.plays > 0 AND f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`, `ORDER BY m.plays DESC, f.sort_title LIMIT ?`,
		keyOf(c.q.Get("artist")), c.num("count", 50, 500))
	return obj{"topSongs": obj{"song": s}}, err
}

// similar: songs of the same artists and genres, by chance.
func (c *call) similar(as string) (obj, error) {
	id, count := c.q.Get("id"), c.num("count", 50, 500)
	of, arg := `f.id = ?`, any(nil)
	if k, ok := strings.CutPrefix(id, "ar-"); ok {
		of, arg = `f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`, k
	} else if k, ok := strings.CutPrefix(id, "al-"); ok {
		of, arg = `f.album_key = ?`, k
	} else if n, err := c.songID(id); err != nil {
		return nil, err
	} else {
		arg = n
	}
	w, args := c.where(of, arg)
	var one int64
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT f.id FROM music_songs f WHERE `+w+` ORDER BY random() LIMIT 1`, args...).Scan(&one); err == sql.ErrNoRows {
		return nil, errUnknown
	} else if err != nil {
		return nil, err
	}
	s, err := c.songs(`f.id != ? AND (f.id IN (SELECT b.song_id FROM music_artists a JOIN music_artists b ON b.key = a.key AND b.album = 0 WHERE a.song_id = ? AND a.album = 0)
		OR f.id IN (SELECT b.song_id FROM music_genres a JOIN music_genres b ON b.key = a.key WHERE a.song_id = ?))`, `ORDER BY random() LIMIT ?`, one, one, one, count)
	return obj{as: obj{"song": s}}, err
}

// ---- albums ----

// albums lists albums: more is a condition for their songs, having for the
// albums, rest what comes after (order, limit). Names there: its_year,
// its_added, its_plays, its_played, its_starred, its_rating, sort_name,
// its_sort_artist.
func (c *call) albums(more, having, rest string, args ...any) ([]obj, error) {
	w, all := c.where(more)
	if having != "" {
		having = ` HAVING ` + having
	}
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.album_key, min(f.album) AS its_name, min(f.album_artist) AS its_artist, count(*) AS its_count, sum(f.duration),
		max(f.year) AS its_year, max(f.added_at) AS its_added, max(f.genre),
		coalesce(min(CASE WHEN f.art = f.id THEN printf('%020d', f.id) || f.picture END), ''),
		coalesce(sum(m.plays), 0) AS its_plays, coalesce(max(m.played), 0) AS its_played, coalesce(max(n.starred), 0) AS its_starred, coalesce(max(n.rating), 0) AS its_rating,
		min(f.sort_album) AS sort_name, min(f.sort_artist) AS its_sort_artist, max(f.compilation), max(f.kind)
		`+from+`LEFT JOIN music_name_marks n ON n.user_id = ? AND n.kind = 'al' AND n.key = f.album_key
		WHERE `+w+` GROUP BY f.album_key`+having+` `+rest, append(append([]any{c.user.ID, c.user.ID}, all...), args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var key, name, artist, genre, art, sortName, sortArtist, kind string
		var count, year, plays, rating int
		var added, played, starred int64
		var compilation bool
		var duration float64
		if err := rows.Scan(&key, &name, &artist, &count, &duration, &year, &added, &genre, &art, &plays, &played, &starred, &rating, &sortName, &sortArtist, &compilation, &kind); err != nil {
			return nil, err
		}
		artists := namesOf(artist)
		o := obj{"id": "al-" + key, "parent": artists[0]["id"], "isDir": true, "mediaType": "album", "name": name, "title": name, "album": name,
			"artist": shown(artist), "displayArtist": shown(artist), "artistId": artists[0]["id"], "artists": artists,
			"songCount": count, "duration": int(math.Round(duration)), "created": when(added), "playCount": plays, "isCompilation": compilation}
		if len(art) > 20 {
			id, _ := strconv.ParseInt(art[:20], 10, 64)
			picture, _ := strconv.ParseInt(art[20:], 10, 64)
			o["coverArt"] = artID(id, picture)
		}
		set(o, "year", year)
		set(o, "userRating", rating)
		if k := split(kind); len(k) > 0 {
			o["releaseTypes"] = k
		}
		if g := split(genre); len(g) > 0 {
			o["genre"] = g[0]
			o["genres"] = genresOf(g)
		}
		if starred > 0 {
			o["starred"] = when(starred)
		}
		if played > 0 {
			o["played"] = when(played)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (c *call) albumList(as string) (obj, error) {
	more, having, order := "", "", ""
	var args []any
	switch c.q.Get("type") {
	case "random":
		order = `random()`
	case "newest":
		order = `its_added DESC, sort_name`
	case "recent":
		having, order = `its_played > 0`, `its_played DESC`
	case "frequent":
		having, order = `its_plays > 0`, `its_plays DESC, sort_name`
	case "highest":
		having, order = `its_rating > 0`, `its_rating DESC, sort_name`
	case "starred":
		having, order = `its_starred > 0`, `its_starred DESC, sort_name`
	case "alphabeticalByArtist":
		order = `its_sort_artist, its_year, sort_name`
	case "byYear":
		a, b := c.num("fromYear", 0, 9999), c.num("toYear", 9999, 9999)
		order = `its_year, sort_name`
		if a > b {
			a, b, order = b, a, `its_year DESC, sort_name`
		}
		having, args = `its_year BETWEEN max(?, 1) AND ?`, []any{a, b}
	case "byGenre":
		more, args, order = hasGenre, []any{fold(c.q.Get("genre"))}, `sort_name`
	case "alphabeticalByName", "":
		order = `sort_name, its_sort_artist`
	default:
		return nil, apiError{0, "no such list"}
	}
	a, err := c.albums(more, having, `ORDER BY `+order+`, f.album_key LIMIT ? OFFSET ?`, append(args, c.num("size", 10, 500), c.num("offset", 0, 1e9))...)
	return obj{as: obj{"album": a}}, err
}

func (c *call) getAlbum() (obj, error) {
	key, ok := strings.CutPrefix(c.q.Get("id"), "al-")
	if !ok {
		return nil, errUnknown
	}
	a, err := c.albums(`f.album_key = ?`, ``, ``, key)
	if err != nil {
		return nil, err
	}
	if len(a) == 0 {
		return nil, errUnknown
	}
	if a[0]["song"], err = c.songs(`f.album_key = ?`, `ORDER BY `+inAlbum, key); err != nil {
		return nil, err
	}
	return obj{"album": a[0]}, nil
}

// ---- artists ----

const ignoredArticles = "The El La Los Las Le Les Os As"

// withoutArticle is a simplified name as lists sort it: "the beatles" is under B.
func withoutArticle(s string) string {
	for _, a := range strings.Fields(strings.ToLower(ignoredArticles)) {
		if rest, ok := strings.CutPrefix(s, a+" "); ok {
			return rest
		}
	}
	return s
}

// artists lists artists: more is a condition for their songs (f) and names (a).
func (c *call) artists(more, rest string, args ...any) ([]obj, error) {
	w, all := c.where(more, args...)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT a.key, min(a.name), min(a.sort) AS its_sort, count(DISTINCT f.album_key), coalesce(min(CASE WHEN f.art = f.id THEN printf('%020d', f.id) || f.picture END), ''),
		coalesce(max(n.starred), 0) AS its_starred, coalesce(max(n.rating), 0), coalesce(max(i.asked_at), 0)
		FROM music_artists a CROSS JOIN music_songs f ON f.id = a.song_id
		LEFT JOIN music_artist_info i ON i.key = a.key AND i.photo != ''
		LEFT JOIN music_name_marks n ON n.user_id = ? AND n.kind = 'ar' AND n.key = a.key
		WHERE `+w+` GROUP BY a.key `+rest, append([]any{c.user.ID}, all...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var key, name, sortName, art string
		var albums, rating int
		var starred, photo int64
		if err := rows.Scan(&key, &name, &sortName, &albums, &art, &starred, &rating, &photo); err != nil {
			return nil, err
		}
		o := obj{"id": "ar-" + key, "name": name, "albumCount": albums, "sortName": sortName, "mediaType": "artist"}
		if len(art) > 20 {
			id, _ := strconv.ParseInt(art[:20], 10, 64)
			picture, _ := strconv.ParseInt(art[20:], 10, 64)
			o["coverArt"] = artID(id, picture)
		}
		if photo > 0 {
			o["coverArt"] = "ar-" + key + "_" + strconv.FormatInt(photo, 36)
		}
		set(o, "userRating", rating)
		if starred > 0 {
			o["starred"] = when(starred)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// letters puts artists (or folders) under their first letter.
func letters(all []obj, name func(obj) string) []obj {
	by := map[string][]obj{}
	for _, a := range all {
		l := "#"
		if r := []rune(withoutArticle(name(a))); len(r) > 0 && unicode.IsLetter(r[0]) {
			l = string(unicode.ToUpper(r[0]))
		}
		by[l] = append(by[l], a)
	}
	out := []obj{}
	for l, as := range by {
		sort.SliceStable(as, func(i, j int) bool { return withoutArticle(name(as[i])) < withoutArticle(name(as[j])) })
		out = append(out, obj{"name": l, "artist": as})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
	return out
}

func (c *call) getArtists() (obj, error) {
	all, err := c.artists(`a.album = 1`, ``)
	if err != nil {
		return nil, err
	}
	return obj{"artists": obj{"ignoredArticles": ignoredArticles, "index": letters(all, func(o obj) string { return o["sortName"].(string) })}}, nil
}

func (c *call) getArtist() (obj, error) {
	key, ok := strings.CutPrefix(c.q.Get("id"), "ar-")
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
	// Their own albums first, then those they are on.
	a[0]["album"], err = c.albums(`f.album_key IN (SELECT s.album_key FROM music_songs s JOIN music_artists x ON x.song_id = s.id WHERE x.key = ? AND s.album != '`+unknownAlbum+`')
		OR f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`, ``,
		`ORDER BY max(EXISTS (SELECT 1 FROM music_artists x WHERE x.song_id = f.id AND x.album = 1 AND x.key = ?)) DESC, its_year, sort_name, f.album_key`, key, key, key)
	return obj{"artist": a[0]}, err
}

func (c *call) getGenres() (obj, error) {
	w, args := c.where("")
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT min(g.name), count(*), count(DISTINCT f.album_key) FROM music_genres g JOIN music_songs f ON f.id = g.song_id WHERE `+w+` GROUP BY g.key ORDER BY g.key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var name string
		var songs, albums int
		if err := rows.Scan(&name, &songs, &albums); err != nil {
			return nil, err
		}
		out = append(out, obj{"value": name, "songCount": songs, "albumCount": albums})
	}
	return obj{"genres": obj{"genre": out}}, rows.Err()
}

// ---- searching ----

// words is a condition for col having every word of q; "" for none.
func words(col, q string) (string, []any) {
	var cond []string
	var args []any
	// Some apps send "" (two quotation marks) for everything.
	for _, w := range strings.Fields(fold(strings.ReplaceAll(q, `"`, " "))) {
		if len(cond) == 10 {
			break
		}
		cond = append(cond, `instr(`+col+`, ?) > 0`)
		args = append(args, w)
	}
	if len(cond) == 0 {
		return "1", nil
	}
	return strings.Join(cond, " AND "), args
}

func (c *call) search(as string) (obj, error) {
	q := strings.TrimSuffix(strings.TrimSpace(c.q.Get("query")), "*")
	page := func(kind string) []any {
		return []any{c.num(kind+"Count", 20, 5000), c.num(kind+"Offset", 0, 1e9)}
	}
	res := obj{}
	var err error
	if p := page("artist"); p[0] != 0 {
		cond, args := words("a.sort", q)
		if res["artist"], err = c.artists(`a.album = 1 AND `+cond, `ORDER BY its_sort, a.key LIMIT ? OFFSET ?`, append(args, p...)...); err != nil {
			return nil, err
		}
	}
	if p := page("album"); p[0] != 0 {
		cond, args := words("f.sort_album || ' ' || f.sort_artist", q)
		if res["album"], err = c.albums(cond, ``, `ORDER BY sort_name, f.album_key LIMIT ? OFFSET ?`, append(args, p...)...); err != nil {
			return nil, err
		}
	}
	if p := page("song"); p[0] != 0 {
		cond, args := words("f.find", q)
		order := `f.id`
		if len(args) > 0 { // those whose title it is come first
			order = `instr(f.sort_title, ?) = 0, f.sort_title, f.id`
			args = append(args, fold(q))
		}
		if res["song"], err = c.songs(cond, `ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, p...)...); err != nil {
			return nil, err
		}
	}
	return obj{as: res}, nil
}

func (c *call) starred(as string) (obj, error) {
	ar, err := c.artists(`n.starred > 0`, `ORDER BY its_starred DESC, a.key`)
	if err != nil {
		return nil, err
	}
	al, err := c.albums(``, `its_starred > 0`, `ORDER BY its_starred DESC, f.album_key`)
	if err != nil {
		return nil, err
	}
	s, err := c.songs(`m.starred > 0`, `ORDER BY m.starred DESC, f.id`)
	return obj{as: obj{"artist": ar, "album": al, "song": s}}, err
}

// ---- by folder, for apps that browse that way ----

// dirID names a folder: a library folder's number, or with the path inside it.
func dirID(folderID int64, p string) string {
	if p == "." {
		p = ""
	}
	return fmt.Sprintf("d-%d-%s", folderID, base64.RawURLEncoding.EncodeToString([]byte(p)))
}

func (c *call) dirOf(id string) (f folder, p string, err error) {
	all, err := c.allFolders(c.r.Context())
	if err != nil {
		return f, "", err
	}
	num, whole := id, true
	if rest, ok := strings.CutPrefix(id, "d-"); ok {
		var enc string
		num, enc, _ = strings.Cut(rest, "-")
		b, err := base64.RawURLEncoding.DecodeString(enc)
		if err != nil {
			return f, "", errUnknown
		}
		p, whole = string(b), false
	}
	n, err := strconv.ParseInt(num, 10, 64)
	i := slices.IndexFunc(all, func(x folder) bool { return x.ID == n })
	if err != nil || i < 0 {
		return f, "", errUnknown
	}
	f = all[i]
	if whole {
		p = f.Path
	}
	if !f.holds(f.Disk, p) {
		return f, "", errUnknown
	}
	return f, p, nil
}

// below lists the folders right inside a folder that have songs in them,
// and when one was last added.
func (c *call) below(ctx context.Context, f folder, p string) (out []obj, last int64, err error) {
	more, args := `f.folder_id = ?`, []any{f.ID}
	prefix := ""
	if p != "" {
		in, x := db.Inside("f.path", p)
		more += ` AND ` + in
		args = append(args, x...)
		prefix = p + "/"
	}
	w, all := c.where(more, args...)
	rows, err := c.DB().QueryContext(ctx, `SELECT f.path, f.added_at, f.art, f.picture FROM music_songs f WHERE `+w+` ORDER BY f.path`, all...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out = []obj{}
	at := map[string]obj{}
	for rows.Next() {
		var x string
		var added, art, picture int64
		if err := rows.Scan(&x, &added, &art, &picture); err != nil {
			return nil, 0, err
		}
		last = max(last, added)
		name, _, ok := strings.Cut(strings.TrimPrefix(x, prefix), "/")
		if !ok {
			continue
		}
		o := at[name]
		if o == nil {
			o = obj{"id": dirID(f.ID, prefix+name), "parent": dirID(f.ID, p), "isDir": true, "title": name, "name": name}
			at[name] = o
			out = append(out, o)
		}
		if o["coverArt"] == nil && art > 0 {
			o["coverArt"] = artID(art, picture)
		}
	}
	return out, last, rows.Err()
}

func (c *call) getIndexes() (obj, error) {
	folders, err := c.shownFolders()
	if err != nil {
		return nil, err
	}
	dirs, children := []obj{}, []obj{}
	var last int64
	for _, f := range folders {
		d, at, err := c.below(c.r.Context(), f, f.Path)
		if err != nil {
			return nil, err
		}
		last = max(last, at)
		dirs = append(dirs, d...)
		s, err := c.songsIn(f, f.Path)
		if err != nil {
			return nil, err
		}
		children = append(children, s...)
	}
	last = max(last*1000, c.scanned.Load())
	res := obj{"lastModified": last, "ignoredArticles": ignoredArticles}
	if since, _ := strconv.ParseInt(c.q.Get("ifModifiedSince"), 10, 64); since == 0 || since < last {
		res["index"] = letters(dirs, func(o obj) string { return fold(o["name"].(string)) })
		res["child"] = children
	}
	return obj{"indexes": res}, nil
}

func (c *call) songsIn(f folder, p string) ([]obj, error) {
	more, args := `f.folder_id = ?`, []any{f.ID}
	prefix := ""
	if p != "" {
		prefix = p + "/"
		in, x := db.Inside("f.path", p)
		more += ` AND ` + in
		args = append(args, x...)
	}
	return c.songs(more+` AND instr(substr(f.path, ?), '/') = 0`, `ORDER BY `+inAlbum, append(args, len([]rune(prefix))+1)...)
}

func (c *call) directory() (obj, error) {
	id := c.q.Get("id")
	switch {
	case id == "":
		return nil, errMissing
	case strings.HasPrefix(id, "al-"):
		o, err := c.getAlbum()
		if err != nil {
			return nil, err
		}
		a := o["album"].(obj)
		return obj{"directory": obj{"id": id, "name": a["name"], "parent": a["parent"], "child": a["song"]}}, nil
	case strings.HasPrefix(id, "ar-"):
		o, err := c.getArtist()
		if err != nil {
			return nil, err
		}
		a := o["artist"].(obj)
		return obj{"directory": obj{"id": id, "name": a["name"], "child": a["album"]}}, nil
	}
	f, p, err := c.dirOf(id)
	if err != nil {
		return nil, err
	}
	dirs, _, err := c.below(c.r.Context(), f, p)
	if err != nil {
		return nil, err
	}
	s, err := c.songsIn(f, p)
	if err != nil {
		return nil, err
	}
	if len(dirs)+len(s) == 0 {
		return nil, errUnknown
	}
	o := obj{"id": id, "name": f.name(), "child": append(dirs, s...)}
	if p != f.Path {
		o["name"], o["parent"] = path.Base(p), dirID(f.ID, path.Dir(p))
	}
	return obj{"directory": o}, nil
}
