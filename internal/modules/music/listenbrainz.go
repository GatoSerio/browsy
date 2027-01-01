package music

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sending what a person plays to ListenBrainz, for those who gave their
// token. What can't go now waits, in the order Browsy was told.

// ListenBrainz is where plays go, and SendEvery how often those that wait
// are tried again. Tests change them.
var (
	ListenBrainz = "https://api.listenbrainz.org"
	SendEvery    = time.Minute
)

const listensAtOnce = 50

type brainz struct {
	once   sync.Once
	wake   chan struct{}
	now    chan nowThere
	pause  time.Time // it asked for quiet, or doesn't answer
	failed int       // times in a row
}

type nowThere struct{ user, song int64 }

var brainzClient = &http.Client{
	Timeout: 20 * time.Second,
	// The token goes to ListenBrainz and nowhere else.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (l *library) sealedFor(user int64) string { return "listenbrainz:" + strconv.FormatInt(user, 10) }

func (l *library) sendSoon() {
	select {
	case l.brainz.wake <- struct{}{}:
	default:
	}
}

// sendPlays sends plays until ctx ends, only one of it however often the
// module starts again.
func (l *library) sendPlays(ctx context.Context) {
	l.brainz.once.Do(func() {
		go func() {
			for ctx.Err() == nil {
				l.sendUntil(ctx)
			}
		}()
	})
}

func (l *library) sendUntil(ctx context.Context) {
	defer func() {
		if e := recover(); e != nil {
			slog.Error("music: crash while sending plays", "err", e, "stack", string(debug.Stack()))
			l.brainz.pause = time.Now().Add(time.Hour)
		}
	}()
	t := time.NewTicker(SendEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.sendSoon()
		case n := <-l.brainz.now:
			if time.Now().After(l.brainz.pause) {
				l.sendNow(ctx, n)
			}
		case <-l.brainz.wake:
			if time.Now().After(l.brainz.pause) {
				l.sendWaiting(ctx)
			}
			if time.Now().After(l.brainz.pause) {
				if err := l.sendHearts(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("music: hearts not sent, they wait", "err", err)
				}
			}
			if err := l.askLists(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("music: playlists from ListenBrainz", "err", err)
			}
		}
	}
}

type listen struct {
	At    int64 `json:"listened_at,omitempty"`
	Track struct {
		Artist string         `json:"artist_name"`
		Title  string         `json:"track_name"`
		Album  string         `json:"release_name,omitempty"`
		More   map[string]any `json:"additional_info"`
	} `json:"track_metadata"`
}

// listenOf describes a song. Without a title or an artist ListenBrainz
// doesn't take it.
func listenOf(at int64, app, title, artist, album, isrc, brainz string, seconds float64, track int) (x listen, ok bool) {
	x.At = at
	x.Track.Title, x.Track.Artist, x.Track.Album = title, shown(artist), album
	x.Track.More = map[string]any{"submission_client": "Browsy", "media_player": "Browsy"}
	if brainz != "" {
		json.Unmarshal([]byte(brainz), &x.Track.More) // named as they are there
	}
	if app != "" {
		x.Track.More["media_player"] = app
	}
	if names := split(artist); len(names) > 0 {
		x.Track.More["artist_names"] = names
	}
	if seconds >= 1 {
		x.Track.More["duration_ms"] = int(seconds * 1000)
	}
	if track > 0 {
		x.Track.More["tracknumber"] = track
	}
	if isrc != "" {
		x.Track.More["isrc"] = isrc
	}
	return x, title != "" && artist != ""
}

var (
	errToken   = errors.New("ListenBrainz doesn't take the token")
	errRefused = errors.New("ListenBrainz refused what was sent")
)

func brainzAsk(ctx context.Context, method, path, token string, body any) ([]byte, http.Header, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, ListenBrainz+path, rd)
	if err != nil {
		return nil, nil, err
	}
	r.Header.Set("Authorization", "Token "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "Browsy")
	res, err := brainzClient.Do(r)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	switch res.StatusCode {
	case http.StatusOK:
		return b, res.Header, err
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, res.Header, errToken
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return nil, res.Header, fmt.Errorf("%w: %s", errRefused, clean(string(b), 200))
	}
	return nil, res.Header, fmt.Errorf("ListenBrainz answered %d", res.StatusCode)
}

func (l *library) submit(ctx context.Context, token, kind string, list []listen) error {
	_, err := l.tell(ctx, "POST", "/1/submit-listens", token, map[string]any{"listen_type": kind, "payload": list})
	return err
}

// tell sends something. If ListenBrainz doesn't take it now, all of it rests.
func (l *library) tell(ctx context.Context, method, path, token string, body any) ([]byte, error) {
	b, h, err := brainzAsk(ctx, method, path, token, body)
	if err == nil || errors.Is(err, errToken) || errors.Is(err, errRefused) {
		l.brainz.failed = 0
		return b, err
	}
	if ctx.Err() != nil {
		return nil, err
	}
	l.brainz.failed++
	wait := min(SendEvery<<min(l.brainz.failed-1, 6), time.Hour)
	if h != nil {
		if s, _ := strconv.Atoi(h.Get("X-RateLimit-Reset-In")); s > 0 && s < 3600 {
			wait = time.Duration(s+1) * time.Second
		}
	}
	l.brainz.pause = time.Now().Add(wait)
	return nil, err
}

// tokenOf is the person's token; "" if they have none that works.
func (l *library) tokenOf(ctx context.Context, user int64) string {
	var sealed string
	if l.DB().QueryRowContext(ctx, `SELECT token FROM music_listenbrainz WHERE user_id = ? AND problem = ''`, user).Scan(&sealed) != nil {
		return ""
	}
	token, _ := l.Unseal(sealed, l.sealedFor(user))
	return token
}

// sendNow tells what plays at this moment. If it fails, it is no longer news.
func (l *library) sendNow(ctx context.Context, n nowThere) {
	token := l.tokenOf(ctx, n.user)
	if token == "" {
		return
	}
	var title, artist, album, isrc, brainz string
	var seconds float64
	var track int
	if l.DB().QueryRowContext(ctx, `SELECT title, artist, album, isrc, brainz, duration, track FROM music_songs WHERE id = ?`, n.song).Scan(&title, &artist, &album, &isrc, &brainz, &seconds, &track) != nil {
		return
	}
	if x, ok := listenOf(0, "", title, artist, album, isrc, brainz, seconds, track); ok {
		if err := l.submit(ctx, token, "playing_now", []listen{x}); err != nil {
			slog.Debug("music: ListenBrainz not told what plays", "err", err)
		}
	}
}

func (l *library) sendWaiting(ctx context.Context) {
	rows, err := l.DB().QueryContext(ctx, `SELECT user_id, token, sent FROM music_listenbrainz b WHERE problem = ''
		AND EXISTS (SELECT 1 FROM music_plays p WHERE p.user_id = b.user_id AND p.id > b.sent)`)
	if err != nil {
		slog.Warn("music: plays not sent", "err", err)
		return
	}
	type account struct {
		user, sent int64
		sealed     string
	}
	var all []account
	for rows.Next() {
		var a account
		if err = rows.Scan(&a.user, &a.sealed, &a.sent); err != nil {
			break
		}
		all = append(all, a)
	}
	err = errors.Join(err, rows.Err())
	rows.Close()
	for _, a := range all {
		token, bad := l.Unseal(a.sealed, l.sealedFor(a.user))
		if bad != nil { // a restored database without its apps.key
			err = errToken
		} else {
			err = l.sendOf(ctx, a.user, a.sent, a.sealed, token)
		}
		if errors.Is(err, errToken) {
			err = l.tokenEnded(ctx, a.user, a.sealed)
		}
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("music: plays not sent, they wait", "err", err)
			}
			return
		}
	}
}

// sendOf sends one person's plays after the one called sent, as long as they
// are connected with this token: each batch is only read if they still are.
func (l *library) sendOf(ctx context.Context, user, sent int64, sealed, token string) error {
	size := listensAtOnce
	for {
		rows, err := l.DB().QueryContext(ctx, `SELECT p.id, p.at, p.app, p.title, p.artist, p.album, coalesce(f.isrc, ''), coalesce(f.brainz, ''), coalesce(f.duration, 0), coalesce(f.track, 0)
			FROM music_plays p LEFT JOIN music_songs f ON f.id = p.song_id WHERE p.user_id = ? AND p.id > ?
				AND EXISTS (SELECT 1 FROM music_listenbrainz b WHERE b.user_id = p.user_id AND b.token = ?) ORDER BY p.id LIMIT ?`, user, sent, sealed, size)
		if err != nil {
			return err
		}
		last := sent
		var list []listen
		for rows.Next() {
			var at int64
			var app, title, artist, album, isrc, brainz string
			var seconds float64
			var track int
			if err = rows.Scan(&last, &at, &app, &title, &artist, &album, &isrc, &brainz, &seconds, &track); err != nil {
				break
			}
			if x, ok := listenOf(at, app, title, artist, album, isrc, brainz, seconds, track); ok {
				list = append(list, x)
			}
		}
		err = errors.Join(err, rows.Err())
		rows.Close()
		if err != nil || last == sent {
			return err
		}
		if len(list) > 0 {
			kind := "import"
			if len(list) == 1 {
				kind = "single"
			}
			err = l.submit(ctx, token, kind, list)
			if errors.Is(err, errRefused) {
				if len(list) > 1 { // one of them: each by itself
					size = 1
					continue
				}
				slog.Warn("music: a play that ListenBrainz doesn't take was left out", "err", err)
			} else if err != nil {
				return err
			}
		}
		// If they disconnected or gave another token meanwhile, nothing.
		res, err := l.DB().ExecContext(ctx, `UPDATE music_listenbrainz SET sent = ? WHERE user_id = ? AND token = ?`, last, user, sealed)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		sent = last
	}
}

// ---- connecting ----

func (l *library) brainzConnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	token := strings.TrimSpace(req.Token)
	const wrong = "ListenBrainz doesn’t know that token. Copy it again from your settings there."
	if token == "" || len(token) > 200 || strings.ContainsFunc(token, func(c rune) bool { return c <= ' ' || c > '~' }) {
		l.Fail(w, http.StatusBadRequest, wrong)
		return
	}
	b, _, err := brainzAsk(r.Context(), "GET", "/1/validate-token", token, nil)
	var is struct {
		Valid bool   `json:"valid"`
		Name  string `json:"user_name"`
	}
	if errors.Is(err, errToken) || errors.Is(err, errRefused) || err == nil && json.Unmarshal(b, &is) == nil && !is.Valid {
		l.Fail(w, http.StatusBadRequest, wrong)
		return
	}
	if err != nil || !is.Valid || is.Name == "" {
		slog.Warn("music: ListenBrainz didn't answer", "err", err)
		l.Fail(w, http.StatusBadGateway, "ListenBrainz didn’t answer. Try again in a while.")
		return
	}
	me := l.User(r).ID
	sealed, err := l.Seal(token, l.sealedFor(me))
	if err == nil { // someone else there: what was between them ends
		for _, t := range []string{"music_brainz_hearts", "music_brainz_lists"} {
			if err == nil {
				_, err = l.DB().ExecContext(r.Context(), `DELETE FROM `+t+` WHERE user_id = ?1 AND EXISTS (SELECT 1 FROM music_listenbrainz WHERE user_id = ?1 AND name != ?2)`, me, clean(is.Name, 100))
			}
		}
	}
	if err == nil {
		// From now on; but what waited for a token that stopped working goes
		// too, if it is for the same person there.
		_, err = l.DB().ExecContext(r.Context(), `INSERT INTO music_listenbrainz(user_id, name, token, sent)
			VALUES (?1, ?2, ?3, coalesce((SELECT max(id) FROM music_plays WHERE user_id = ?1), 0))
			ON CONFLICT(user_id) DO UPDATE SET sent = CASE WHEN name = excluded.name THEN sent ELSE excluded.sent END,
				hearts = hearts AND name = excluded.name, lists = lists AND name = excluded.name, lists_next = 0,
				name = excluded.name, token = excluded.token, problem = ''`, me, clean(is.Name, 100), sealed)
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "music_listenbrainz_connected", "", "", nil)
	l.sendSoon()
	l.listening(w, r)
}

func (l *library) brainzDisconnect(w http.ResponseWriter, r *http.Request) {
	if _, err := l.DB().ExecContext(r.Context(), `DELETE FROM music_listenbrainz WHERE user_id = ?`, l.User(r).ID); err != nil {
		l.Error(w, err)
		return
	}
	l.listening(w, r)
}
