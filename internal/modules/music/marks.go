package music

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---- stars, ratings and plays ----

// sees checks that the person sees every one of these songs.
func (c *call) sees(ids []int64) error {
	for part := range slices.Chunk(ids, 500) {
		part = slices.Compact(slices.Sorted(slices.Values(part)))
		args := make([]any, len(part))
		for i, n := range part {
			args[i] = n
		}
		w, all := c.where(`f.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(part)), ",")+`)`, args...)
		var n int
		if err := c.DB().QueryRowContext(c.r.Context(), `SELECT count(*) FROM music_songs f WHERE `+w, all...).Scan(&n); err != nil {
			return err
		}
		if n != len(part) {
			return errUnknown
		}
	}
	return nil
}

func (c *call) songIDs(name string) ([]int64, error) {
	if len(c.q[name]) > 10000 {
		return nil, apiError{0, "too many songs at once"}
	}
	out := make([]int64, 0, len(c.q[name]))
	for _, s := range c.q[name] {
		n, err := c.songID(s)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// named is an album's or artist's kind and key, if it exists for the person.
func (c *call) named(id string) (kind, key string, err error) {
	kind, key, _ = strings.Cut(id, "-")
	more := `f.album_key = ?`
	if kind == "ar" {
		more = `f.id IN (SELECT song_id FROM music_artists WHERE key = ?)`
	} else if kind != "al" {
		return "", "", errUnknown
	}
	w, args := c.where(more, key)
	var one int
	err = c.DB().QueryRowContext(c.r.Context(), `SELECT 1 FROM music_songs f WHERE `+w+` LIMIT 1`, args...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		err = errUnknown
	}
	return kind, key, err
}

func (c *call) star(on bool) (obj, error) {
	// Some apps send albums and artists as id too.
	var songs []int64
	names := slices.Concat(c.q["albumId"], c.q["artistId"])
	for _, id := range c.q["id"] {
		if strings.HasPrefix(id, "al-") || strings.HasPrefix(id, "ar-") {
			names = append(names, id)
			continue
		}
		n, err := c.songID(id)
		if err != nil {
			return nil, err
		}
		songs = append(songs, n)
	}
	if len(songs)+len(names) == 0 {
		return nil, errMissing
	}
	if len(songs)+len(names) > 5000 {
		return nil, apiError{0, "too many at once"}
	}
	if err := c.sees(songs); err != nil {
		return nil, err
	}
	type name struct{ kind, key string }
	var named []name
	for _, id := range names {
		kind, key, err := c.named(id)
		if err != nil {
			return nil, err
		}
		named = append(named, name{kind, key})
	}
	var at any
	if on {
		at = time.Now().Unix()
	}
	defer c.sendSoon()
	return nil, c.change(func(tx *sql.Tx) error {
		// What has a star keeps the day it got it.
		for _, n := range songs {
			if _, err := tx.Exec(`INSERT INTO music_marks(user_id, song_id, starred) VALUES (?1, ?2, ?3)
				ON CONFLICT(user_id, song_id) DO UPDATE SET starred = CASE WHEN ?3 IS NULL THEN NULL ELSE coalesce(starred, ?3) END`, c.user.ID, n, at); err != nil {
				return err
			}
		}
		for _, n := range named {
			if _, err := tx.Exec(`INSERT INTO music_name_marks(user_id, kind, key, starred) VALUES (?1, ?2, ?3, ?4)
				ON CONFLICT(user_id, kind, key) DO UPDATE SET starred = CASE WHEN ?4 IS NULL THEN NULL ELSE coalesce(starred, ?4) END`, c.user.ID, n.kind, n.key, at); err != nil {
				return err
			}
		}
		return nil
	})
}

func (c *call) change(fn func(*sql.Tx) error) error {
	// Done even if the app gives up on the answer.
	tx, err := c.DB().BeginTx(context.WithoutCancel(c.r.Context()), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *call) setRating() (obj, error) {
	rating, err := strconv.Atoi(c.q.Get("rating"))
	if err != nil || rating < 0 || rating > 5 {
		return nil, apiError{0, "a rating is from 0 (none) to 5"}
	}
	return nil, c.rate(c.q.Get("id"), rating)
}

func (c *call) rate(id string, rating int) error {
	if strings.HasPrefix(id, "al-") || strings.HasPrefix(id, "ar-") {
		kind, key, err := c.named(id)
		if err != nil {
			return err
		}
		return c.change(func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO music_name_marks(user_id, kind, key, rating) VALUES (?, ?, ?, ?)
				ON CONFLICT(user_id, kind, key) DO UPDATE SET rating = excluded.rating`, c.user.ID, kind, key, rating)
			return err
		})
	}
	n, err := c.songID(id)
	if err != nil {
		return err
	}
	if err := c.sees([]int64{n}); err != nil {
		return err
	}
	return c.change(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO music_marks(user_id, song_id, rating) VALUES (?, ?, ?)
			ON CONFLICT(user_id, song_id) DO UPDATE SET rating = excluded.rating`, c.user.ID, n, rating)
		return err
	})
}

// mostPlays is how many an app can tell at once: nobody else can change
// anything while they are written.
const mostPlays = 500

// scrobble: a song was played (or, with submission=false, is playing now).
func (c *call) scrobble() (obj, error) {
	ids, err := c.songIDs("id")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errMissing
	}
	if len(ids) > mostPlays {
		return nil, apiError{0, "too many plays at once"}
	}
	if err := c.sees(ids); err != nil {
		return nil, err
	}
	now := time.Now()
	app := clean(c.q.Get("c"), 60)
	if c.q.Get("submission") == "false" {
		song := ids[len(ids)-1]
		var seconds float64
		if err := c.DB().QueryRowContext(c.r.Context(), `SELECT duration FROM music_songs WHERE id = ?`, song).Scan(&seconds); err != nil {
			return nil, err
		}
		c.playing.set(c.user.ID, app, playingSong{song, now, time.Duration(seconds * float64(time.Second))})
		select {
		case c.brainz.now <- nowThere{c.user.ID, song}:
		default: // it isn't keeping up, and this is of no use later
		}
		return nil, nil
	}
	defer c.sendSoon()
	return nil, c.change(func(tx *sql.Tx) error {
	plays:
		for i, n := range ids {
			at, told := now.Unix(), false
			if times := c.q["time"]; i < len(times) { // apps that were offline tell when
				if ms, err := strconv.ParseInt(times[i], 10, 64); err == nil && ms > 0 && ms/1000 < at {
					at, told = ms/1000, true
				}
			}
			for tries := 1; ; tries++ {
				res, err := tx.Exec(`INSERT OR IGNORE INTO music_plays(user_id, song_id, at, app, title, artist, album) SELECT ?, id, ?, ?, title, artist, album FROM music_songs WHERE id = ?`,
					c.user.ID, at, app, n)
				if err != nil {
					return err
				}
				if new, _ := res.RowsAffected(); new > 0 {
					break
				}
				if told || tries == 50 { // the same play again (the app missed the answer), or the song is gone
					continue plays
				}
				at-- // several at once from an app that doesn't tell when
			}
			if _, err := tx.Exec(`INSERT INTO music_marks(user_id, song_id, plays, played) VALUES (?, ?, 1, ?)
				ON CONFLICT(user_id, song_id) DO UPDATE SET plays = plays + 1, played = max(coalesce(played, 0), excluded.played)`, c.user.ID, n, at); err != nil {
				return err
			}
		}
		return nil
	})
}

// nowPlaying is what each person's apps say is playing.
type nowPlaying struct {
	mu sync.Mutex
	by map[int64]map[string]playingSong // person → app
}

type playingSong struct {
	song  int64
	at    time.Time
	lasts time.Duration
}

func (p *nowPlaying) set(user int64, app string, s playingSong) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.by == nil {
		p.by = map[int64]map[string]playingSong{}
	}
	if p.by[user] == nil || len(p.by[user]) > 20 {
		p.by[user] = map[string]playingSong{}
	}
	p.by[user][app] = s
}

// of is what someone's apps play. None says when it stops: a song is over
// when its time has passed, and a little for a pause.
func (p *nowPlaying) of(user int64) map[string]playingSong {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := map[string]playingSong{}
	for app, s := range p.by[user] {
		if time.Since(s.at) < s.lasts+time.Minute {
			out[app] = s
		}
	}
	return out
}

// getNowPlaying tells what the person plays, and those who show it.
func (c *call) getNowPlaying() (obj, error) {
	now, err := c.now()
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for i, x := range now {
		s := x["song"].(obj)
		s["username"], s["playerName"], s["playerId"] = x["person"].(person).Name, x["app"], i+1
		s["minutesAgo"] = (time.Now().Unix() - x["since"].(int64)) / 60
		out = append(out, s)
	}
	return obj{"nowPlaying": obj{"entry": out}}, nil
}

// ---- playlists ----

const maxPlaylists, maxPlaylistSongs = 1000, 20000

// playlists lists the person's playlists and everyone's (public) ones. The
// songs counted are those the person sees.
func (c *call) playlists(more string, args ...any) ([]obj, error) {
	w, seen := c.where("")
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT p.id, p.name, p.comment, p.public, p.user_id, u.username, p.created_at, p.changed_at, count(f.id), coalesce(sum(f.duration), 0),
		coalesce(min(CASE WHEN f.art > 0 THEN printf('%06d', s.pos) || '-' || f.art || '-' || f.picture END), ''), EXISTS (SELECT 1 FROM music_smart x WHERE x.playlist_id = p.id) OR EXISTS (SELECT 1 FROM music_brainz_lists x WHERE x.playlist_id = p.id)
		FROM music_playlists p JOIN users u ON u.id = p.user_id LEFT JOIN music_playlist_songs s ON s.playlist_id = p.id LEFT JOIN music_songs f ON f.id = s.song_id AND `+w+`
		WHERE (p.user_id = ? OR p.public) `+more+` GROUP BY p.id ORDER BY p.name COLLATE NOCASE, p.id`, append(append(seen, c.user.ID), args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var id, owner, created, changed int64
		var name, comment, user, art string
		var public, smart bool
		var count int
		var duration float64
		if err := rows.Scan(&id, &name, &comment, &public, &owner, &user, &created, &changed, &count, &duration, &art, &smart); err != nil {
			return nil, err
		}
		o := obj{"id": "pl-" + strconv.FormatInt(id, 10), "name": name, "comment": comment, "public": public, "owner": user, "readonly": owner != c.user.ID || smart,
			"created": when(created), "changed": when(changed), "songCount": count, "duration": int(duration)}
		if p := strings.Split(art, "-"); len(p) == 3 {
			n, _ := strconv.ParseInt(p[1], 10, 64)
			picture, _ := strconv.ParseInt(p[2], 10, 64)
			o["coverArt"] = artID(n, picture)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (c *call) getPlaylists() (obj, error) {
	if err := c.freshen(0, false); err != nil {
		return nil, err
	}
	p, err := c.playlists("")
	return obj{"playlists": obj{"playlist": p}}, err
}

func playlistID(s string) (int64, error) {
	if s == "" {
		return 0, errMissing
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "pl-"), 10, 64)
	if err != nil {
		return 0, errUnknown
	}
	return n, nil
}

func (c *call) playlist(id int64) (obj, error) {
	p, err := c.playlists(`AND p.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(p) == 0 {
		return nil, errUnknown
	}
	p[0]["entry"], err = c.songsJoin(`JOIN music_playlist_songs s ON s.song_id = f.id `, `s.playlist_id = ?`, `ORDER BY s.pos`, id)
	return obj{"playlist": p[0]}, err
}

func (c *call) getPlaylist() (obj, error) {
	id, err := playlistID(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	if err := c.freshen(id, false); err != nil {
		return nil, err
	}
	return c.playlist(id)
}

// mine checks that a playlist is the person's own.
func (c *call) mine(name string) (int64, error) {
	id, err := playlistID(c.q.Get(name))
	if err != nil {
		return 0, err
	}
	var own, public bool
	err = c.DB().QueryRowContext(c.r.Context(), `SELECT user_id = ?, public FROM music_playlists WHERE id = ?`, c.user.ID, id).Scan(&own, &public)
	switch {
	case errors.Is(err, sql.ErrNoRows) || err == nil && !own && !public:
		return 0, errUnknown
	case err != nil:
		return 0, err
	case !own:
		return 0, errNotYours
	}
	return id, nil
}

func (c *call) createPlaylist() (obj, error) {
	songs, err := c.songIDs("songId")
	if err != nil {
		return nil, err
	}
	if err := c.sees(songs); err != nil {
		return nil, err
	}
	name := clean(c.q.Get("name"), 200)
	var id int64
	if c.q.Get("playlistId") != "" { // its songs are replaced
		if id, err = c.mine("playlistId"); err != nil {
			return nil, err
		}
		if err := c.byHand(id); err != nil {
			return nil, err
		}
	} else if name == "" {
		return nil, errMissing
	}
	err = c.change(func(tx *sql.Tx) error {
		if id == 0 {
			var n int
			if err := tx.QueryRow(`SELECT count(*) FROM music_playlists WHERE user_id = ?`, c.user.ID).Scan(&n); err != nil {
				return err
			}
			if n >= maxPlaylists {
				return apiError{0, "too many playlists"}
			}
			if err := tx.QueryRow(`INSERT INTO music_playlists(user_id, name) VALUES (?, ?) RETURNING id`, c.user.ID, name).Scan(&id); err != nil {
				return err
			}
		} else if name != "" {
			if _, err := tx.Exec(`UPDATE music_playlists SET name = ? WHERE id = ?`, name, id); err != nil {
				return err
			}
		}
		return c.setSongs(tx, id, songs)
	})
	if err != nil {
		return nil, err
	}
	return c.playlist(id)
}

func (c *call) setSongs(tx *sql.Tx, id int64, songs []int64) error {
	if len(songs) > maxPlaylistSongs {
		return apiError{0, "too many songs in one playlist"}
	}
	if _, err := tx.Exec(`DELETE FROM music_playlist_songs WHERE playlist_id = ?`, id); err != nil {
		return err
	}
	for i, n := range songs {
		if _, err := tx.Exec(`INSERT INTO music_playlist_songs(playlist_id, pos, song_id) VALUES (?, ?, ?)`, id, i, n); err != nil {
			return err
		}
	}
	_, err := tx.Exec(`UPDATE music_playlists SET changed_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

func (c *call) updatePlaylist() (obj, error) {
	id, err := c.mine("playlistId")
	if err != nil {
		return nil, err
	}
	add, err := c.songIDs("songIdToAdd")
	if err != nil {
		return nil, err
	}
	if err := c.sees(add); err != nil {
		return nil, err
	}
	remove := map[int]bool{}
	for _, s := range c.q["songIndexToRemove"] {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, apiError{0, "a position is a number"}
		}
		remove[n] = true
	}
	if len(add)+len(remove) > 0 {
		if err := c.byHand(id); err != nil {
			return nil, err
		}
	}
	return nil, c.change(func(tx *sql.Tx) error {
		if c.q.Has("name") {
			name := clean(c.q.Get("name"), 200)
			if name == "" {
				return errMissing
			}
			if _, err := tx.Exec(`UPDATE music_playlists SET name = ? WHERE id = ?`, name, id); err != nil {
				return err
			}
		}
		if c.q.Has("comment") {
			if _, err := tx.Exec(`UPDATE music_playlists SET comment = ? WHERE id = ?`, clean(c.q.Get("comment"), 1000), id); err != nil {
				return err
			}
		}
		if c.q.Has("public") {
			if _, err := tx.Exec(`UPDATE music_playlists SET public = ? WHERE id = ?`, c.q.Get("public") == "true", id); err != nil {
				return err
			}
		}
		// Positions are those the person sees: songs whose file is away for
		// now are in the playlist, but not in what the app got.
		w, args := c.where("")
		rows, err := tx.Query(`SELECT s.song_id, f.id IS NOT NULL FROM music_playlist_songs s LEFT JOIN music_songs f ON f.id = s.song_id AND `+w+` WHERE s.playlist_id = ? ORDER BY s.pos`, append(args, id)...)
		if err != nil {
			return err
		}
		var songs []int64
		at := 0
		for rows.Next() {
			var n int64
			var seen bool
			if err := rows.Scan(&n, &seen); err != nil {
				rows.Close()
				return err
			}
			if !seen || !remove[at] {
				songs = append(songs, n)
			}
			if seen {
				at++
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(add)+len(remove) == 0 {
			_, err := tx.Exec(`UPDATE music_playlists SET changed_at = ? WHERE id = ?`, time.Now().Unix(), id)
			return err
		}
		return c.setSongs(tx, id, append(songs, add...))
	})
}

func (c *call) deletePlaylist() (obj, error) {
	id, err := c.mine("id")
	if err != nil {
		return nil, err
	}
	_, err = c.DB().ExecContext(c.r.Context(), `DELETE FROM music_playlists WHERE id = ?`, id)
	return nil, err
}

// ---- carrying on in another app ----

func (c *call) saveQueue(byIndex bool) (obj, error) {
	songs, err := c.songIDs("id")
	if err != nil {
		return nil, err
	}
	if len(songs) == 0 {
		_, err := c.DB().ExecContext(c.r.Context(), `DELETE FROM music_queues WHERE user_id = ?`, c.user.ID)
		return nil, err
	}
	current := 0
	if byIndex {
		if current = c.num("currentIndex", 0, 1e6); current >= len(songs) {
			return nil, apiError{0, "currentIndex is outside the queue"}
		}
	} else if n, err := c.songID(c.q.Get("current")); err == nil {
		current = max(slices.Index(songs, n), 0)
	}
	b, _ := json.Marshal(songs)
	_, err = c.DB().ExecContext(c.r.Context(), `INSERT OR REPLACE INTO music_queues(user_id, songs, current, position, changed_at, changed_by) VALUES (?, ?, ?, ?, ?, ?)`,
		c.user.ID, string(b), current, c.num("position", 0, 1e9), time.Now().UnixMilli(), clean(c.q.Get("c"), 60))
	return nil, err
}

func (c *call) getQueue(byIndex bool) (obj, error) {
	var b, by string
	var current int
	var position, changed int64
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT songs, current, position, changed_at, changed_by FROM music_queues WHERE user_id = ?`, c.user.ID).Scan(&b, &current, &position, &changed, &by)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []int64
	if err := json.Unmarshal([]byte(b), &ids); err != nil {
		return nil, err
	}
	all, err := c.songs(`f.id IN (SELECT value FROM json_each(?))`, ``, b)
	if err != nil {
		return nil, err
	}
	at := map[string]obj{}
	for _, s := range all {
		at[s["id"].(string)] = s
	}
	entries, index := []obj{}, 0
	for i, n := range ids {
		if i == current {
			index = len(entries)
			if at[strconv.FormatInt(n, 10)] == nil {
				position = 0 // that song is gone: the next one, from its start
			}
		}
		if s := at[strconv.FormatInt(n, 10)]; s != nil {
			entries = append(entries, s)
		}
	}
	if len(entries) == 0 {
		return nil, nil
	}
	index = min(index, len(entries)-1)
	o := obj{"entry": entries, "position": position, "username": c.user.Name, "changed": time.UnixMilli(changed).UTC().Format(time.RFC3339), "changedBy": by}
	if byIndex {
		o["currentIndex"] = index
		return obj{"playQueueByIndex": o}, nil
	}
	o["current"] = entries[index]["id"]
	return obj{"playQueue": o}, nil
}

func (c *call) getBookmarks() (obj, error) {
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT song_id, position, comment, created_at, changed_at FROM music_bookmarks WHERE user_id = ? ORDER BY changed_at DESC, song_id LIMIT 1000`, c.user.ID)
	if err != nil {
		return nil, err
	}
	var marks []obj
	for rows.Next() {
		var id, position, created, changed int64
		var comment string
		if err := rows.Scan(&id, &position, &comment, &created, &changed); err != nil {
			rows.Close()
			return nil, err
		}
		marks = append(marks, obj{"position": position, "comment": comment, "created": when(created), "changed": when(changed), "username": c.user.Name, "id": id})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []obj{}
	for _, m := range marks {
		s, err := c.songs(`f.id = ?`, ``, m["id"])
		if err != nil {
			return nil, err
		}
		if len(s) > 0 {
			delete(m, "id")
			m["entry"] = s[0]
			out = append(out, m)
		}
	}
	return obj{"bookmarks": obj{"bookmark": out}}, nil
}

func (c *call) createBookmark() (obj, error) {
	id, err := c.songID(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	if err := c.sees([]int64{id}); err != nil {
		return nil, err
	}
	_, err = c.DB().ExecContext(c.r.Context(), `INSERT INTO music_bookmarks(user_id, song_id, position, comment, created_at, changed_at) VALUES (?1, ?2, ?3, ?4, ?5, ?5)
		ON CONFLICT(user_id, song_id) DO UPDATE SET position = excluded.position, comment = excluded.comment, changed_at = excluded.changed_at`,
		c.user.ID, id, c.num("position", 0, 1e9), clean(c.q.Get("comment"), 500), time.Now().Unix())
	return nil, err
}

func (c *call) deleteBookmark() (obj, error) {
	id, err := c.songID(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	_, err = c.DB().ExecContext(c.r.Context(), `DELETE FROM music_bookmarks WHERE user_id = ? AND song_id = ?`, c.user.ID, id)
	return nil, err
}
