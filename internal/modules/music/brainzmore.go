package music

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/mediatags"
)

// What else goes between Browsy and ListenBrainz, for those who want it:
// their hearts go there, and the playlists it makes for them come here.

// recordingOf is a song's number in MusicBrainz, or null. There is an index
// on just this.
const recordingOf = `json_extract(nullif(f.brainz, ''), '$.recording_mbid')`

// ---- the numbers someone chose ----

// chosenNumbers gives a song the numbers someone chose for it, over those there
// are. own is what the file says; if that changed since, the file is right.
func chosenNumbers(ctx context.Context, q querier, id int64, own string, now mediatags.Brainz) (mediatags.Brainz, error) {
	var ids, was string
	err := q.QueryRowContext(ctx, `SELECT ids, was FROM music_brainz_ids WHERE song_id = ?`, id).Scan(&ids, &was)
	if errors.Is(err, sql.ErrNoRows) {
		return now, nil
	}
	if err == nil && was != own {
		_, err = q.ExecContext(ctx, `DELETE FROM music_brainz_ids WHERE song_id = ?`, id)
		return now, err
	}
	var x mediatags.Brainz
	if err == nil {
		err = json.Unmarshal([]byte(ids), &x)
	}
	if err != nil {
		return now, err
	}
	if x.Recording != "" {
		now.Recording, now.Track, now.Artists = x.Recording, x.Track, x.Artists
	}
	if x.Release != "" {
		now.Release, now.ReleaseGroup, now.Track = x.Release, x.ReleaseGroup, x.Track
	}
	return now, nil
}

// keepNumbers keeps what someone chose; nothing takes it out.
func keepNumbers(ctx context.Context, q querier, id int64, x, own mediatags.Brainz) error {
	if x.Recording == "" && x.Release == "" {
		_, err := q.ExecContext(ctx, `DELETE FROM music_brainz_ids WHERE song_id = ?`, id)
		return err
	}
	ids, _ := json.Marshal(x)
	was, _ := json.Marshal(own)
	_, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO music_brainz_ids(song_id, ids, was) VALUES (?, ?, ?)`, id, string(ids), string(was))
	return err
}

// ---- who wants what ----

type brainzAccount struct {
	user                int64
	name, sealed, token string
}

// accounts are those with a token that works and what cond asks for.
func (l *library) accounts(ctx context.Context, cond string, args ...any) ([]brainzAccount, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT user_id, name, token FROM music_listenbrainz WHERE problem = '' AND `+cond, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []brainzAccount
	for rows.Next() {
		var a brainzAccount
		if err := rows.Scan(&a.user, &a.name, &a.sealed); err != nil {
			return nil, err
		}
		a.token, _ = l.Unseal(a.sealed, l.sealedFor(a.user)) // without its key: ListenBrainz says no
		out = append(out, a)
	}
	return out, rows.Err()
}

func (l *library) tokenEnded(ctx context.Context, user int64, sealed string) error {
	_, err := l.DB().ExecContext(ctx, `UPDATE music_listenbrainz SET problem = ? WHERE user_id = ? AND token = ?`,
		"ListenBrainz no longer takes your token. Copy it from there again.", user, sealed)
	return err
}

func (l *library) brainzChoose(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hearts bool `json:"hearts"`
		Lists  bool `json:"lists"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	me := l.User(r).ID
	_, err := l.DB().ExecContext(r.Context(), `UPDATE music_listenbrainz SET hearts = ?2, lists_next = CASE WHEN lists = ?3 THEN lists_next ELSE 0 END, lists = ?3 WHERE user_id = ?1`, me, req.Hearts, req.Lists)
	if err == nil && !req.Lists { // the playlists stay, as any others
		_, err = l.DB().ExecContext(r.Context(), `DELETE FROM music_brainz_lists WHERE user_id = ?`, me)
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.sendSoon()
	l.listening(w, r)
}

// ---- hearts ----

const heartsAtOnce = 25 // it takes only so many questions in a while

// sendHearts makes the hearts there those here: each round some. Songs are
// known there by their recording, so only those that have its number go.
func (l *library) sendHearts(ctx context.Context) error {
	all, err := l.accounts(ctx, `hearts = 1`)
	if err != nil {
		return err
	}
	for _, a := range all {
		err := l.heartsOf(ctx, a)
		if errors.Is(err, errToken) {
			err = l.tokenEnded(ctx, a.user, a.sealed)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (l *library) heartsOf(ctx context.Context, a brainzAccount) error {
	const loved = `EXISTS (SELECT 1 FROM music_songs f JOIN music_marks m ON m.song_id = f.id AND m.user_id = h.user_id AND m.starred > 0 WHERE ` + recordingOf + ` = h.recording)`
	// One whose songs are all gone from here keeps its heart.
	rows, err := l.DB().QueryContext(ctx, `SELECT * FROM (SELECT DISTINCT `+recordingOf+` AS r, 1 FROM music_marks m JOIN music_songs f ON f.id = m.song_id
			WHERE m.user_id = ?1 AND m.starred > 0 AND r IS NOT NULL AND r NOT IN (SELECT recording FROM music_brainz_hearts WHERE user_id = ?1)
		UNION ALL SELECT h.recording, 0 FROM music_brainz_hearts h WHERE h.user_id = ?1 AND NOT `+loved+`
			AND EXISTS (SELECT 1 FROM music_songs f WHERE `+recordingOf+` = h.recording)) LIMIT ?2`, a.user, heartsAtOnce)
	if err != nil {
		return err
	}
	defer rows.Close()
	type heart struct {
		recording string
		score     int
	}
	var todo []heart
	for rows.Next() {
		var h heart
		if err := rows.Scan(&h.recording, &h.score); err != nil {
			return err
		}
		todo = append(todo, h)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, h := range todo {
		// Not if they disconnected, gave another token or no longer want it meanwhile.
		var still bool
		if err := l.DB().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM music_listenbrainz WHERE user_id = ? AND token = ? AND hearts = 1)`, a.user, a.sealed).Scan(&still); err != nil || !still {
			return err
		}
		_, err := l.tell(ctx, "POST", "/1/feedback/recording-feedback", a.token, map[string]any{"recording_mbid": h.recording, "score": h.score})
		if errors.Is(err, errRefused) {
			slog.Warn("music: a heart that ListenBrainz doesn't take was left out", "err", err)
		} else if err != nil {
			return err
		}
		q, args := `DELETE FROM music_brainz_hearts WHERE user_id = ? AND recording = ?`, []any{a.user, h.recording}
		if h.score == 1 { // nor is it noted for another token
			q, args = `INSERT OR IGNORE INTO music_brainz_hearts(user_id, recording) SELECT user_id, ?2 FROM music_listenbrainz WHERE user_id = ?1 AND token = ?3`, append(args, a.sealed)
		}
		if _, err := l.DB().ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return nil
}

// ---- playlists made for people ----

const (
	listsEvery  = 6 * time.Hour
	listsAgain  = 30 * time.Minute // after a failure
	mostLists   = 10
	mostInLists = 500
)

// listNames are the kinds made again and again. Of others, such as those
// at the end of a year, the title is the name.
var listNames = map[string]string{"daily-jams": "Daily Jams", "weekly-jams": "Weekly Jams", "weekly-exploration": "Weekly Exploration"}

type trackThere struct {
	Recording string `json:"recording"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Album     string `json:"album"`
	Seconds   int    `json:"seconds"`
}

// oneOrMore is text, or a list of it.
type oneOrMore []string

func (o *oneOrMore) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*o = oneOrMore{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(o))
}

// numberIn is the number at the end of an address of this kind.
func (o oneOrMore) numberIn(kind string) string {
	for _, s := range o {
		if _, n, ok := strings.Cut(s, "/"+kind+"/"); ok && mbidRe.MatchString(strings.Trim(n, "/")) {
			return strings.Trim(n, "/")
		}
	}
	return ""
}

type jspf struct {
	Playlist struct {
		ID        oneOrMore `json:"identifier"`
		Title     string
		Date      string
		Extension map[string]struct {
			More struct {
				Algorithm struct {
					Patch string `json:"source_patch"`
				} `json:"algorithm_metadata"`
			} `json:"additional_metadata"`
		}
		Track []struct {
			ID       oneOrMore `json:"identifier"`
			Title    string
			Creator  string
			Album    string
			Duration float64 // ms
		}
	}
}

// askLists looks for new playlists of those whose time has come.
func (l *library) askLists(ctx context.Context) error {
	now := time.Now().Unix()
	all, err := l.accounts(ctx, `lists = 1 AND lists_next <= ?`, now)
	if err != nil || len(all) == 0 {
		return err
	}
	if on, err := l.placeOn(ctx, "listenbrainz"); err != nil || !on {
		return err
	}
	for _, a := range all {
		err := l.listsOf(ctx, a)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, errToken) {
			if err := l.tokenEnded(ctx, a.user, a.sealed); err != nil {
				return err
			}
			continue
		}
		next := listsEvery
		if err != nil {
			slog.Warn("music: playlists from ListenBrainz", "err", err)
			next = listsAgain
		}
		if _, err := l.DB().ExecContext(ctx, `UPDATE music_listenbrainz SET lists_next = ? WHERE user_id = ? AND lists_next <= ? AND lists = 1`, now+int64(next/time.Second), a.user, now); err != nil {
			return err
		}
	}
	return nil
}

func (l *library) listsOf(ctx context.Context, a brainzAccount) error {
	b, _, err := brainzAsk(ctx, "GET", "/1/user/"+url.PathEscape(a.name)+"/playlists/createdfor?count=25", a.token, nil)
	if err != nil {
		return err
	}
	var found struct{ Playlists []jspf }
	if err := json.Unmarshal(b, &found); err != nil {
		return err
	}
	// Of each kind, the last.
	slices.SortStableFunc(found.Playlists, func(x, y jspf) int { return cmp.Compare(y.Playlist.Date, x.Playlist.Date) })
	seen := map[string]bool{}
	for _, p := range found.Playlists {
		id, title, kind := p.Playlist.ID.numberIn("playlist"), clean(p.Playlist.Title, 200), ""
		for _, x := range p.Playlist.Extension {
			kind = cmp.Or(kind, clean(x.More.Algorithm.Patch, 100))
		}
		if kind = cmp.Or(kind, title); id == "" || kind == "" || seen[kind] || len(seen) >= mostLists {
			continue
		}
		seen[kind] = true
		var left bool
		if err := l.DB().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM music_brainz_lists WHERE user_id = ? AND kind = ? AND (there = ? OR created AND playlist_id IS NULL))`, a.user, kind, id).Scan(&left); err != nil {
			return err
		}
		if left {
			continue
		}
		b, _, err := brainzAsk(ctx, "GET", "/1/playlist/"+id, a.token, nil)
		if err != nil {
			return err
		}
		var whole jspf
		if err := json.Unmarshal(b, &whole); err != nil {
			return err
		}
		tracks := []trackThere{}
		for _, t := range whole.Playlist.Track[:min(len(whole.Playlist.Track), mostInLists)] {
			tracks = append(tracks, trackThere{t.ID.numberIn("recording"), clean(t.Title, 500), clean(t.Creator, 500), clean(t.Album, 500), int(min(max(t.Duration, 0), 1e9) / 1000)})
		}
		text, _ := json.Marshal(tracks)
		if _, err := l.DB().ExecContext(ctx, `INSERT INTO music_brainz_lists(user_id, kind, name, there, tracks) SELECT user_id, ?2, ?3, ?4, ?5 FROM music_listenbrainz WHERE user_id = ?1 AND lists = 1
			ON CONFLICT(user_id, kind) DO UPDATE SET name = excluded.name, there = excluded.there, tracks = excluded.tracks, made_at = 0`,
			a.user, kind, cmp.Or(listNames[kind], title, kind), id, string(text)); err != nil {
			return err
		}
	}
	return nil
}

// brainzLists makes the playlists of what came, with the songs that are here
// and the person sees. It is done when they look, as only then is that known;
// and again after the library changed.
func (c *call) brainzLists() error {
	ctx := c.r.Context()
	rows, err := c.DB().QueryContext(ctx, `SELECT kind, name, tracks FROM music_brainz_lists WHERE user_id = ? AND (NOT created OR playlist_id IS NOT NULL) AND (made_at < ? OR made_at < ?)`,
		c.user.ID, max(c.scanned.Load(), 1), time.Now().Add(-dailyFresh).UnixMilli())
	if err != nil {
		return err
	}
	defer rows.Close()
	type list struct{ kind, name, tracks string }
	var old []list
	for rows.Next() {
		var x list
		if err := rows.Scan(&x.kind, &x.name, &x.tracks); err != nil {
			return err
		}
		old = append(old, x)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	if len(old) == 0 {
		return nil
	}
	started := time.Now().UnixMilli()
	f, err := c.finder()
	if err != nil {
		return err
	}
	for _, x := range old {
		var tracks []trackThere
		if err := json.Unmarshal([]byte(x.tracks), &tracks); err != nil {
			return err
		}
		ids, err := c.here(f, tracks)
		if err != nil {
			return err
		}
		if err := c.change(func(tx *sql.Tx) error {
			// First a write, so that two at once wait for each other.
			var playlist sql.NullInt64
			var created bool
			err := tx.QueryRow(`UPDATE music_brainz_lists SET made_at = ?, found = ? WHERE user_id = ? AND kind = ? AND tracks = ? RETURNING playlist_id, created`,
				started, len(ids), c.user.ID, x.kind, x.tracks).Scan(&playlist, &created)
			if errors.Is(err, sql.ErrNoRows) {
				return nil // others came, or they are no longer wanted
			}
			if err != nil || created && !playlist.Valid {
				return err
			}
			if !created {
				var n int
				if err := tx.QueryRow(`SELECT count(*) FROM music_playlists WHERE user_id = ?`, c.user.ID).Scan(&n); err != nil || n >= maxPlaylists || len(ids) == 0 {
					return err
				}
				if err := tx.QueryRow(`INSERT INTO music_playlists(user_id, name, comment) VALUES (?, ?, 'Made for you by ListenBrainz') RETURNING id`, c.user.ID, x.name).Scan(&playlist); err != nil {
					return err
				}
				if _, err := tx.Exec(`UPDATE music_brainz_lists SET created = 1, playlist_id = ? WHERE user_id = ? AND kind = ?`, playlist.Int64, c.user.ID, x.kind); err != nil {
					return err
				}
			}
			had, err := idsOf(tx.Query(`SELECT song_id FROM music_playlist_songs WHERE playlist_id = ? ORDER BY pos`, playlist.Int64))
			if err != nil || slices.Equal(had, ids) {
				return err
			}
			return c.setSongs(tx, playlist.Int64, ids)
		}); err != nil {
			return err
		}
	}
	return nil
}

// here are the songs the person has of these: by their number, or else by
// title, artist, and album or length.
func (c *call) here(f *finder, tracks []trackThere) ([]int64, error) {
	numbers := []string{}
	for _, t := range tracks {
		if t.Recording != "" {
			numbers = append(numbers, t.Recording)
		}
	}
	text, _ := json.Marshal(numbers)
	w, args := c.where(recordingOf+` IN (SELECT value FROM json_each(?))`, string(text))
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT `+recordingOf+`, min(f.id) FROM music_songs f WHERE `+w+` GROUP BY 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	by := map[string]int64{}
	for rows.Next() {
		var r string
		var id int64
		if err := rows.Scan(&r, &id); err != nil {
			return nil, err
		}
		by[r] = id
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []int64
	for _, t := range tracks {
		id := by[t.Recording]
		if id == 0 {
			id = f.find(theirSong{id: strings.Join([]string{t.Title, t.Artist, t.Album, strconv.Itoa(t.Seconds)}, "\n"), title: t.Title, artists: []string{t.Artist}, album: t.Album, seconds: t.Seconds})
		}
		if id != 0 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}
