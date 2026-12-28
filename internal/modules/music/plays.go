package music

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What people listen to and listened to. Each person sees their own, and
// that of those who chose to show it: admins too. Of someone else's, only
// the songs one can open oneself.

const playsPage = 50

// webCall is a call for a request of the web app's own.
func (l *library) webCall(w http.ResponseWriter, r *http.Request) (*call, bool) {
	c := &call{library: l, w: w, r: r, q: r.URL.Query()}
	if err := c.scope(); err != nil {
		l.Error(w, err)
		return nil, false
	}
	return c, true
}

type person struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// showing lists the other people who show what they listen to.
func (c *call) showing() ([]person, error) {
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT u.id, u.username FROM music_sharing s JOIN users u ON u.id = s.user_id
		WHERE u.id != ? AND u.disabled = 0 ORDER BY u.username`, c.user.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []person{}
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// now is what the person and those who show it are playing.
func (c *call) now() ([]obj, error) {
	people, err := c.showing()
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, p := range append([]person{{c.user.ID, c.user.Name}}, people...) {
		for app, x := range c.playing.of(p.ID) {
			s, err := c.songs(`f.id = ?`, ``, x.song)
			if err != nil {
				return nil, err
			}
			if len(s) > 0 {
				out = append(out, obj{"person": p, "app": app, "since": x.at.Unix(), "song": s[0]})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b obj) int { return int(b["since"].(int64) - a["since"].(int64)) })
	return out, nil
}

// listening is the state of all this: what plays now, whose lists one may
// see, and the person's own choices.
func (l *library) listening(w http.ResponseWriter, r *http.Request) {
	c, ok := l.webCall(w, r)
	if !ok {
		return
	}
	now, err := c.now()
	if err != nil {
		l.Error(w, err)
		return
	}
	people, err := c.showing()
	if err != nil {
		l.Error(w, err)
		return
	}
	var shown bool
	var brainz struct {
		Name    string `json:"name"`
		Problem string `json:"problem"`
		Waiting int    `json:"waiting"`
		Hearts  bool   `json:"hearts"`
		Unknown int    `json:"unknown"` // songs with a heart that can't go: they have no number
		Lists   bool   `json:"lists"`
		ListsOn bool   `json:"listsOn"` // an admin lets them come
		Came    []came `json:"came"`
	}
	brainz.Came = []came{}
	err = l.DB().QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM music_sharing WHERE user_id = ?)`, c.user.ID).Scan(&shown)
	if err == nil {
		err = l.DB().QueryRowContext(r.Context(), `SELECT name, problem, (SELECT count(*) FROM music_plays p WHERE p.user_id = b.user_id AND p.id > b.sent), hearts, lists,
			(SELECT count(*) FROM music_marks m JOIN music_songs f ON f.id = m.song_id WHERE m.user_id = b.user_id AND m.starred > 0 AND f.missing_since IS NULL AND `+recordingOf+` IS NULL)
			FROM music_listenbrainz b WHERE user_id = ?`, c.user.ID).Scan(&brainz.Name, &brainz.Problem, &brainz.Waiting, &brainz.Hearts, &brainz.Lists, &brainz.Unknown)
	}
	if err == nil {
		brainz.ListsOn, err = l.placeOn(r.Context(), "listenbrainz")
	}
	if err == nil && brainz.Lists {
		if err = c.brainzLists(); err == nil {
			brainz.Came, err = c.came()
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, obj{"me": c.user.ID, "now": now, "people": people, "shown": shown, "listenbrainz": brainz})
}

// came is a playlist ListenBrainz made for the person.
type came struct {
	Name  string `json:"name"`
	Songs int    `json:"songs"`
	Found int    `json:"found"` // of them, here
}

func (c *call) came() ([]came, error) {
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT name, json_array_length(tracks), found FROM music_brainz_lists WHERE user_id = ? AND (NOT created OR playlist_id IS NOT NULL) ORDER BY name`, c.user.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []came{}
	for rows.Next() {
		var x came
		if err := rows.Scan(&x.Name, &x.Songs, &x.Found); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (l *library) showListening(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Shown bool `json:"shown"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	q := `DELETE FROM music_sharing WHERE user_id = ?`
	if req.Shown {
		q = `INSERT OR IGNORE INTO music_sharing(user_id) VALUES (?)`
	}
	if _, err := l.DB().ExecContext(r.Context(), q, l.User(r).ID); err != nil {
		l.Error(w, err)
		return
	}
	l.listening(w, r)
}

// whose is the person a request is about, and what of their plays (p, with
// their songs f) the one asking may see.
func (c *call) whose() (id int64, cond string, args []any, err error) {
	id = c.user.ID
	if s := c.q.Get("person"); s != "" {
		if id, err = strconv.ParseInt(s, 10, 64); err != nil {
			return 0, "", nil, errUnknown
		}
	}
	if id == c.user.ID {
		return id, `p.user_id = ?`, []any{id}, nil
	}
	people, err := c.showing()
	if err != nil {
		return 0, "", nil, err
	}
	if !slices.ContainsFunc(people, func(p person) bool { return p.ID == id }) {
		return 0, "", nil, errUnknown
	}
	w, args := c.where("")
	return id, `p.user_id = ? AND ` + w, append([]any{id}, args...), nil
}

func (l *library) refused(w http.ResponseWriter, err error) {
	if errors.Is(err, errUnknown) {
		l.Fail(w, http.StatusNotFound, "not found")
		return
	}
	var no sayNo
	if errors.As(err, &no) {
		l.Fail(w, no.status, no.msg)
		return
	}
	var app apiError // from what the web app shares with music apps
	if errors.As(err, &app) {
		status := http.StatusBadRequest
		if app.code == errNotYours.code {
			status = http.StatusForbidden
		}
		l.Fail(w, status, app.msg)
		return
	}
	l.Error(w, err)
}

// sayNo is an answer that says no, and why.
type sayNo struct {
	status int
	msg    string
}

func (e sayNo) Error() string { return e.msg }

// songsByID gives the songs the person sees, of these.
func (c *call) songsByID(ids []int64) (map[int64]obj, error) {
	out := map[int64]obj{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, n := range ids {
		args[i] = n
	}
	s, err := c.songs(`f.id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, ``, args...)
	for _, x := range s {
		n, _ := strconv.ParseInt(x["id"].(string), 10, 64)
		out[n] = x
	}
	return out, err
}

type play struct {
	At     int64  `json:"at"`
	App    string `json:"app"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
	Song   obj    `json:"song,omitempty"` // if it is still there
}

// plays is a page of what someone played, the latest first.
func (l *library) plays(w http.ResponseWriter, r *http.Request) {
	c, ok := l.webCall(w, r)
	if !ok {
		return
	}
	_, cond, args, err := c.whose()
	if err != nil {
		l.refused(w, err)
		return
	}
	var at, before int64
	if s := c.q.Get("before"); s != "" {
		if _, err := fmt.Sscanf(s, "%d-%d", &at, &before); err != nil {
			l.Fail(w, http.StatusBadRequest, "bad request")
			return
		}
		cond += ` AND (p.at, p.id) < (?, ?)`
		args = append(args, at, before)
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT p.id, coalesce(p.song_id, 0), p.at, p.app, p.title, p.artist, p.album
		FROM music_plays p LEFT JOIN music_songs f ON f.id = p.song_id WHERE `+cond+` ORDER BY p.at DESC, p.id DESC LIMIT ?`, append(args, playsPage+1)...)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer rows.Close()
	list, songs, next := []*play{}, []int64{}, ""
	for rows.Next() {
		var id, song int64
		p := &play{}
		if err := rows.Scan(&id, &song, &p.At, &p.App, &p.Title, &p.Artist, &p.Album); err != nil {
			l.Error(w, err)
			return
		}
		if len(list) == playsPage {
			next = fmt.Sprintf("%d-%d", at, before)
			break
		}
		at, before = p.At, id
		p.Artist = shown(p.Artist)
		list, songs = append(list, p), append(songs, song)
	}
	if err := rows.Err(); err != nil {
		l.Error(w, err)
		return
	}
	rows.Close()
	there, err := c.songsByID(songs)
	if err != nil {
		l.Error(w, err)
		return
	}
	for i, p := range list {
		p.Song = there[songs[i]]
	}
	l.JSON(w, http.StatusOK, obj{"plays": list, "next": next})
}

// mostPlayed is what someone played most in the last days (0: ever), of
// what is still in the library.
func (l *library) mostPlayed(w http.ResponseWriter, r *http.Request) {
	c, ok := l.webCall(w, r)
	if !ok {
		return
	}
	id, _, _, err := c.whose()
	if err != nil {
		l.refused(w, err)
		return
	}
	since := int64(0)
	if d := c.num("days", 0, 36500); d > 0 {
		since = time.Now().AddDate(0, 0, -d).Unix()
	}
	seen, args := c.where(`p.user_id = ? AND p.at >= ?`, id, since)
	const joined = ` FROM music_plays p JOIN music_songs f ON f.id = p.song_id `
	type count struct {
		Plays int    `json:"plays"`
		Song  obj    `json:"song,omitempty"`
		ID    string `json:"id,omitempty"`
		Name  string `json:"name,omitempty"`
	}
	var total int
	var seconds float64
	err = l.DB().QueryRowContext(r.Context(), `SELECT count(*), coalesce(sum(f.duration), 0)`+joined+`WHERE `+seen, args...).Scan(&total, &seconds)
	if err != nil {
		l.Error(w, err)
		return
	}
	read := func(q string, each func(*sql.Rows) error) error {
		rows, err := l.DB().QueryContext(r.Context(), q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := each(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	songs, artists, ids := []*count{}, []*count{}, []int64{}
	err = read(`SELECT f.id, count(*) AS n`+joined+`WHERE `+seen+` GROUP BY f.id ORDER BY n DESC, max(p.at) DESC LIMIT 20`, func(rows *sql.Rows) error {
		var n int64
		x := &count{}
		err := rows.Scan(&n, &x.Plays)
		songs, ids = append(songs, x), append(ids, n)
		return err
	})
	if err == nil {
		err = read(`SELECT a.key, max(a.name), count(*) AS n`+joined+`JOIN music_artists a ON a.song_id = f.id AND a.album = 0 WHERE `+seen+`
			GROUP BY a.key ORDER BY n DESC, max(p.at) DESC LIMIT 10`, func(rows *sql.Rows) error {
			x := &count{}
			err := rows.Scan(&x.ID, &x.Name, &x.Plays)
			x.ID = "ar-" + x.ID
			artists = append(artists, x)
			return err
		})
	}
	var there map[int64]obj
	if err == nil {
		there, err = c.songsByID(ids)
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	for i, x := range songs {
		x.Song = there[ids[i]]
	}
	songs = slices.DeleteFunc(songs, func(x *count) bool { return x.Song == nil })
	l.JSON(w, http.StatusOK, obj{"plays": total, "seconds": int(seconds), "songs": songs, "artists": artists})
}

// forgetPlays empties the person's list. The numbers of plays stay.
func (l *library) forgetPlays(w http.ResponseWriter, r *http.Request) {
	if _, err := l.DB().ExecContext(r.Context(), `DELETE FROM music_plays WHERE user_id = ?`, l.User(r).ID); err != nil {
		l.Error(w, err)
		return
	}
	l.listening(w, r)
}
