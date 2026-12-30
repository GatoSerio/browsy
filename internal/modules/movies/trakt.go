package movies

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/go-chi/chi/v5"
)

// Telling Trakt what a person sees and thinks of it, for those who connect
// their account, and bringing over what they saw elsewhere. An admin gives the
// app Trakt made for this server.

// TraktAt is where it is, TraktLogin where logins are made and renewed, and
// SendEvery how often what waits is tried again. Tests change them.
var (
	TraktAt    = "https://api.trakt.tv"
	TraktLogin = "https://auth.trakt.tv"
	SendEvery  = time.Minute
)

const (
	traktFor    = "movies: trakt"
	traktAtOnce = 100
	traktGap    = 1100 * time.Millisecond // it takes one change a second
	traktPage   = 250
)

type trakt struct {
	wake   chan struct{}
	mu     sync.Mutex // one thing at a time
	pause  time.Time
	failed int
	asks   sync.Map // user → *traktAsk: who is connecting
}

type traktAsk struct {
	mu     sync.Mutex
	device string
	every  time.Duration
	asked  time.Time
	until  time.Time
}

type traktToken struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Lasts   int64  `json:"expires_in"`
	Made    int64  `json:"created_at"`
}

func (t traktToken) ends() int64 { return cmp.Or(t.Made, time.Now().Unix()) + t.Lasts }

type traktAppOf struct {
	ID     string `json:"id"`
	Secret string `json:"secret"` // only older apps have one
}

// with is what is asked of a login, signed by the app.
func (a traktAppOf) with(o obj) obj {
	o["client_id"] = a.ID
	if a.Secret != "" {
		o["client_secret"] = a.Secret
	}
	return o
}

// traktSaid is an answer that isn't what was asked for.
type traktSaid int

func (e traktSaid) Error() string { return fmt.Sprintf("Trakt answered %d", int(e)) }

const (
	traktGone    = "gone"    // it no longer takes the login
	traktBlocked = "blocked" // the account there is locked
)

var traktClient = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // the login goes nowhere else
}

func (l *library) tellTrakt() {
	select {
	case l.trakt.wake <- struct{}{}:
	default:
	}
}

func traktSeal(user int64) string { return traktFor + " " + strconv.FormatInt(user, 10) }

func (l *library) traktID(ctx context.Context) (a traktAppOf, err error) {
	sealed, err := l.setting(ctx, "trakt")
	if err != nil || sealed == "" {
		return a, err
	}
	b, err := l.Unseal(sealed, traktFor)
	if err != nil {
		return a, err
	}
	return a, json.Unmarshal([]byte(b), &a)
}

func askTrakt(ctx context.Context, a traktAppOf, token, method, what string, body, into any) (http.Header, error) {
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		in = bytes.NewReader(b)
	}
	at := TraktAt
	if strings.HasPrefix(what, "/oauth/") {
		at = TraktLogin
	}
	r, err := http.NewRequestWithContext(ctx, method, at+what, in)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "Browsy (self-hosted file server)")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("trakt-api-version", "2")
	r.Header.Set("trakt-api-key", a.ID)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := traktClient.Do(r)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return res.Header, traktSaid(res.StatusCode)
	}
	if err == nil && into != nil {
		err = json.Unmarshal(b, into)
	}
	return res.Header, err
}

// ---- for admins ----

func (l *library) traktApp(w http.ResponseWriter, r *http.Request) {
	a, err := l.traktID(r.Context())
	if err != nil {
		slog.Warn("movies: Trakt", "err", err)
	}
	l.JSON(w, http.StatusOK, obj{"on": a.ID != ""})
}

func (l *library) traktAppSet(w http.ResponseWriter, r *http.Request) {
	var a traktAppOf
	if !l.Read(w, r, &a) {
		return
	}
	a.ID, a.Secret = strings.TrimSpace(a.ID), strings.TrimSpace(a.Secret)
	if len(a.ID)+len(a.Secret) > 1000 || a.ID == "" && a.Secret != "" {
		l.Fail(w, http.StatusBadRequest, "give the client ID")
		return
	}
	sealed := ""
	if a.ID != "" {
		// The only thing that can be asked without anyone's account.
		if _, err := askTrakt(r.Context(), a, "", "POST", "/oauth/device/code", obj{"client_id": a.ID}, nil); err != nil {
			var no traktSaid
			if errors.As(err, &no) && no >= 400 && no < 500 && no != http.StatusTooManyRequests {
				l.Fail(w, http.StatusBadRequest, "Trakt doesn't know that client ID")
				return
			}
			slog.Warn("movies: Trakt", "err", err)
			l.Fail(w, http.StatusBadGateway, "Trakt didn't answer, try again in a while")
			return
		}
		b, _ := json.Marshal(a)
		var err error
		if sealed, err = l.Seal(string(b), traktFor); err != nil {
			l.Error(w, err)
			return
		}
	}
	if err := l.set(r.Context(), "trakt", sealed); err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "movies_trakt_app", "", "", obj{"on": a.ID != ""})
	l.traktApp(w, r)
}

// ---- connecting ----

func (l *library) traktRoutes(r chi.Router) {
	r.Get("/trakt", l.fromWeb((*call).traktState))
	r.Post("/trakt/connect", l.fromWeb((*call).traktConnect))
	r.Post("/trakt/check", l.fromWeb((*call).traktCheck))
	r.Post("/trakt/sync", l.fromWeb((*call).traktSync))
	r.Delete("/trakt", l.fromWeb((*call).traktLeave))
}

const errTrakt = refusal("Trakt didn't answer, try again in a while")

func (c *call) traktState() (any, error) {
	a, err := c.traktID(c.r.Context())
	if err != nil {
		slog.Warn("movies: Trakt", "err", err)
	}
	o := obj{"app": a.ID != "", "on": false}
	var name, problem string
	err = c.DB().QueryRowContext(c.r.Context(), `SELECT name, problem FROM movies_trakt WHERE user_id = ?`, c.user.ID).Scan(&name, &problem)
	if errors.Is(err, sql.ErrNoRows) {
		return o, nil
	}
	o["on"], o["name"], o["problem"] = true, name, problem
	return o, err
}

func (c *call) traktConnect() (any, error) {
	a, err := c.traktID(c.r.Context())
	if err != nil || a.ID == "" {
		return nil, refusal("an admin has to set Trakt up first")
	}
	var x struct {
		Device string `json:"device_code"`
		Code   string `json:"user_code"`
		URL    string `json:"verification_url"`
		Lasts  int    `json:"expires_in"`
		Every  int    `json:"interval"`
	}
	if _, err := askTrakt(c.r.Context(), a, "", "POST", "/oauth/device/code", obj{"client_id": a.ID}, &x); err != nil || x.Device == "" {
		slog.Warn("movies: Trakt", "err", err)
		return nil, errTrakt
	}
	u, err := url.Parse(x.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		x.URL = "https://trakt.tv/activate"
	}
	every := time.Duration(min(max(x.Every, 1), 60)) * time.Second
	c.trakt.asks.Store(c.user.ID, &traktAsk{device: x.Device, every: every, asked: time.Now(), until: time.Now().Add(time.Duration(min(max(x.Lasts, 60), 3600)) * time.Second)})
	return obj{"code": clean(x.Code, 20), "url": x.URL, "every": every / time.Second}, nil
}

// traktCheck says whether the person typed the code there yet.
func (c *call) traktCheck() (any, error) {
	waiting := obj{"state": "waiting"}
	v, ok := c.trakt.asks.Load(c.user.ID)
	if !ok {
		return obj{"state": "over"}, nil
	}
	ask := v.(*traktAsk)
	ask.mu.Lock()
	defer ask.mu.Unlock()
	if time.Now().After(ask.until) {
		c.trakt.asks.CompareAndDelete(c.user.ID, v)
		return obj{"state": "over"}, nil
	}
	if time.Since(ask.asked) < ask.every*9/10 {
		return waiting, nil
	}
	ask.asked = time.Now()
	ctx := c.r.Context()
	a, err := c.traktID(ctx)
	if err != nil {
		return nil, err
	}
	var t traktToken
	_, err = askTrakt(ctx, a, "", "POST", "/oauth/device/token", a.with(obj{"code": ask.device}), &t)
	var no traktSaid
	switch {
	case errors.As(err, &no) && no == http.StatusTooManyRequests:
		ask.every += time.Second
		return waiting, nil
	case errors.As(err, &no) && no >= 500, errors.As(err, &no) && no == http.StatusBadRequest: // not typed yet
		return waiting, nil
	case errors.As(err, &no):
		c.trakt.asks.CompareAndDelete(c.user.ID, v)
		if no == http.StatusTeapot { // they said no
			return obj{"state": "refused"}, nil
		}
		slog.Warn("movies: Trakt", "err", err)
		return obj{"state": "over"}, nil
	case err != nil:
		return waiting, nil
	case t.Access == "":
		return nil, errTrakt
	}
	c.trakt.asks.CompareAndDelete(c.user.ID, v)
	var who struct {
		User struct {
			Name string `json:"username"`
		} `json:"user"`
	}
	if _, err := askTrakt(ctx, a, t.Access, "GET", "/users/settings", nil, &who); err != nil {
		slog.Debug("movies: Trakt", "err", err) // connected all the same
	}
	b, _ := json.Marshal(t)
	sealed, err := c.Seal(string(b), traktSeal(c.user.ID))
	if err != nil {
		return nil, err
	}
	// What was seen until now goes only if they ask for it.
	_, err = c.DB().ExecContext(ctx, `INSERT INTO movies_trakt(user_id, name, token, ends, sent, stars) VALUES (?1, ?2, ?3, ?4, coalesce((SELECT max(id) FROM movies_diary), 0), ?5)
		ON CONFLICT (user_id) DO UPDATE SET name = excluded.name, token = excluded.token, ends = excluded.ends, problem = ''`, c.user.ID, clean(who.User.Name, 100), sealed, t.ends(), time.Now().UnixMilli())
	return obj{"state": "on"}, err
}

func (c *call) traktLeave() (any, error) {
	c.trakt.mu.Lock()
	defer c.trakt.mu.Unlock()
	ctx := c.r.Context()
	if t, a, err := c.traktTokenOf(ctx, c.user.ID); err == nil {
		if _, err := askTrakt(ctx, a, t, "POST", "/oauth/revoke", a.with(obj{"token": t}), nil); err != nil {
			slog.Debug("movies: Trakt", "err", err) // it is forgotten here all the same
		}
	}
	_, err := c.DB().ExecContext(ctx, `DELETE FROM movies_trakt WHERE user_id = ?`, c.user.ID)
	return obj{"ok": true}, err
}

// brought: what was just brought from elsewhere isn't sent on: it may well
// be there already.
func (l *library) brought(ctx context.Context, user int64) {
	if _, err := l.DB().ExecContext(ctx, `UPDATE movies_trakt SET sent = coalesce((SELECT max(id) FROM movies_diary), 0), stars = ? WHERE user_id = ?`, time.Now().UnixMilli(), user); err != nil {
		slog.Warn("movies: Trakt", "err", err)
	}
}

// ---- the login ----

// traktTokenOf is a login that works for a while yet, a new one if it has to be.
func (l *library) traktTokenOf(ctx context.Context, user int64) (string, traktAppOf, error) {
	a, err := l.traktID(ctx)
	if err != nil {
		return "", a, err
	}
	if a.ID == "" {
		return "", a, errors.New("no app for Trakt")
	}
	var sealed string
	var ends int64
	if err := l.DB().QueryRowContext(ctx, `SELECT token, ends FROM movies_trakt WHERE user_id = ? AND problem = ''`, user).Scan(&sealed, &ends); err != nil {
		return "", a, err
	}
	b, err := l.Unseal(sealed, traktSeal(user))
	var t traktToken
	if err == nil {
		err = json.Unmarshal([]byte(b), &t)
	}
	if err != nil { // a database restored without its key
		return "", a, l.traktStop(ctx, user, traktGone)
	}
	if time.Now().Add(10*time.Minute).Unix() < ends {
		return t.Access, a, nil
	}
	var next traktToken
	_, err = askTrakt(ctx, a, "", "POST", "/oauth/token", a.with(obj{"refresh_token": t.Refresh, "redirect_uri": "urn:ietf:wg:oauth:2.0:oob", "grant_type": "refresh_token"}), &next)
	var no traktSaid
	if errors.As(err, &no) && (no == http.StatusUnauthorized || no == http.StatusBadRequest) {
		return "", a, l.traktStop(ctx, user, traktGone)
	}
	if err != nil {
		return "", a, err
	}
	nb, _ := json.Marshal(next)
	if sealed, err = l.Seal(string(nb), traktSeal(user)); err != nil {
		return "", a, err
	}
	// The old one no longer works: this must be kept whatever happens now.
	_, err = l.DB().ExecContext(context.WithoutCancel(ctx), `UPDATE movies_trakt SET token = ?, ends = ? WHERE user_id = ?`, sealed, next.ends(), user)
	return next.Access, a, err
}

var errTraktStopped = errors.New("Trakt no longer takes the login")

func (l *library) traktStop(ctx context.Context, user int64, why string) error {
	if _, err := l.DB().ExecContext(ctx, `UPDATE movies_trakt SET problem = ? WHERE user_id = ?`, why, user); err != nil {
		return err
	}
	return errTraktStopped
}

// ---- sending ----

type traktIDs struct {
	TMDB int    `json:"tmdb,omitempty"`
	IMDB string `json:"imdb,omitempty"`
}

type traktThing struct {
	Title   string        `json:"title,omitempty"`
	Year    int           `json:"year,omitempty"`
	IDs     traktIDs      `json:"ids"`
	Watched string        `json:"watched_at,omitempty"`
	Rating  int           `json:"rating,omitempty"`
	Rated   string        `json:"rated_at,omitempty"`
	Seasons []traktSeason `json:"seasons,omitempty"`
}

type traktSeason struct {
	Number   int            `json:"number"`
	Episodes []traktEpisode `json:"episodes"`
}

type traktEpisode struct {
	Number  int    `json:"number"`
	Watched string `json:"watched_at,omitempty"`
	Last    string `json:"last_watched_at,omitempty"`
	Rating  int    `json:"rating,omitempty"`
	Rated   string `json:"rated_at,omitempty"`
}

type traktList struct {
	Movies []*traktThing `json:"movies,omitempty"`
	Shows  []*traktThing `json:"shows,omitempty"`
}

func traktIDsOf(ids map[string]string) traktIDs {
	x := traktIDs{TMDB: atoi(ids["Tmdb"])}
	if strings.HasPrefix(ids["Imdb"], "tt") {
		x.IMDB = ids["Imdb"]
	}
	return x
}

func (t traktIDs) none() bool { return t.TMDB == 0 && t.IMDB == "" }

func (t *traktList) episode(show traktThing, season int, e traktEpisode) {
	i := slices.IndexFunc(t.Shows, func(s *traktThing) bool { return s.IDs == show.IDs && s.Rating == 0 })
	if i < 0 {
		i = len(t.Shows)
		t.Shows = append(t.Shows, &show)
	}
	s := t.Shows[i]
	n := slices.IndexFunc(s.Seasons, func(x traktSeason) bool { return x.Number == season })
	if n < 0 {
		n = len(s.Seasons)
		s.Seasons = append(s.Seasons, traktSeason{Number: season})
	}
	s.Seasons[n].Episodes = append(s.Seasons[n].Episodes, e)
}

func traktDay(at int64) string { return time.Unix(at, 0).UTC().Format("2006-01-02T15:04:05.000Z") }

// watched puts what was seen in the words of Trakt. What nothing says the
// number of can't go.
func watched(rows []diaryRow) (t traktList, n int) {
	for _, d := range rows {
		x := traktThing{Title: d.title, Year: d.year, IDs: traktIDsOf(d.ids)}
		if x.IDs.none() || d.show != "" && d.episode == 0 {
			continue
		}
		n++
		if d.show == "" {
			x.Watched = traktDay(d.at)
			t.Movies = append(t.Movies, &x)
			continue
		}
		x.Title = d.show
		for e := d.episode; e <= max(d.episode, d.last); e++ {
			t.episode(x, d.season, traktEpisode{Number: e, Watched: traktDay(d.at)})
		}
	}
	return t, n
}

func (l *library) sendTrakt(ctx context.Context) {
	l.trakt.mu.Lock()
	defer l.trakt.mu.Unlock()
	if time.Now().Before(l.trakt.pause) {
		return
	}
	rows, err := l.DB().QueryContext(ctx, `SELECT t.user_id FROM movies_trakt t JOIN users u ON u.id = t.user_id WHERE t.problem = '' AND `+auth.Active("u")+` AND (
		EXISTS (SELECT 1 FROM movies_diary d WHERE d.user_id = t.user_id AND d.id > t.sent)
		OR EXISTS (SELECT 1 FROM movies_marks m WHERE m.user_id = t.user_id AND m.stars_at > t.stars) OR EXISTS (SELECT 1 FROM movies_show_marks m WHERE m.user_id = t.user_id AND m.stars_at > t.stars))`)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("movies: Trakt", "err", err)
		}
		return
	}
	var users []int64
	for rows.Next() {
		var u int64
		if err = rows.Scan(&u); err != nil {
			break
		}
		users = append(users, u)
	}
	rows.Close()
	for _, u := range users {
		if err := l.sendTraktOf(ctx, u); err != nil && ctx.Err() == nil && !errors.Is(err, errTraktStopped) {
			slog.Warn("movies: Trakt not told, it waits", "err", err)
		}
		if ctx.Err() != nil || time.Now().Before(l.trakt.pause) {
			return
		}
	}
}

func (l *library) sendTraktOf(ctx context.Context, user int64) error {
	token, a, err := l.traktTokenOf(ctx, user)
	if err != nil {
		if !errors.Is(err, errTraktStopped) {
			l.traktRest(nil)
		}
		return err
	}
	var sent int64
	if err := l.DB().QueryRowContext(ctx, `SELECT sent FROM movies_trakt WHERE user_id = ?`, user).Scan(&sent); err != nil {
		return err
	}
	for {
		rows, err := l.diary(ctx, user, `id IN (SELECT id FROM movies_diary WHERE user_id = ? AND id > ? ORDER BY id LIMIT ?)`, user, sent, traktAtOnce)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		if list, n := watched(rows); n > 0 {
			if err := l.toTrakt(ctx, a, user, token, "/sync/history", list); err != nil {
				return err
			}
		}
		for _, d := range rows {
			sent = max(sent, d.id)
		}
		if _, err := l.DB().ExecContext(ctx, `UPDATE movies_trakt SET sent = ? WHERE user_id = ?`, sent, user); err != nil {
			return err
		}
	}
	return l.sendStars(ctx, a, user, token)
}

// toTrakt sends one change. If it isn't taken now, all of it rests.
func (l *library) toTrakt(ctx context.Context, a traktAppOf, user int64, token, what string, body any) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(min(traktGap, SendEvery)):
	}
	h, err := askTrakt(ctx, a, token, "POST", what, body, nil)
	var no traktSaid
	switch {
	case err == nil:
		l.trakt.failed = 0
		return nil
	case errors.As(err, &no) && no == http.StatusUnauthorized:
		return l.traktStop(ctx, user, traktGone)
	case errors.As(err, &no) && (no == http.StatusLocked || no == http.StatusForbidden):
		return l.traktStop(ctx, user, traktBlocked)
	case errors.As(err, &no) && (no == http.StatusBadRequest || no == http.StatusUnprocessableEntity):
		slog.Warn("movies: Trakt refused what was sent", "to", what) // it would refuse it for ever
		return nil
	case ctx.Err() == nil:
		l.traktRest(h)
	}
	return err
}

func (l *library) traktRest(h http.Header) {
	l.trakt.failed++
	wait := min(SendEvery<<min(l.trakt.failed-1, 6), time.Hour)
	if s, _ := strconv.Atoi(h.Get("Retry-After")); s > 0 && s < 3600 {
		wait = time.Duration(s+1) * time.Second
	}
	l.trakt.pause = time.Now().Add(wait)
}

// sendStars sends what a person thinks of things since the last time.
func (l *library) sendStars(ctx context.Context, a traktAppOf, user int64, token string) error {
	rows, err := l.DB().QueryContext(ctx, `SELECT m.stars, m.stars_at, f.title, coalesce(s.title, ''), f.season, f.episode, coalesce(s.year, f.year), coalesce(s.ids, f.ids), f.show_id IS NOT NULL
			FROM movies_marks m JOIN movies_trakt t ON t.user_id = m.user_id JOIN movies_films f ON f.id = m.film_id LEFT JOIN movies_shows s ON s.id = f.show_id WHERE m.user_id = ?1 AND m.stars_at > t.stars
		UNION ALL SELECT m.stars, m.stars_at, '', s.title, 0, 0, s.year, s.ids, 0
			FROM movies_show_marks m JOIN movies_trakt t ON t.user_id = m.user_id JOIN movies_shows s ON s.id = m.show_id WHERE m.user_id = ?1 AND m.stars_at > t.stars
		ORDER BY 2 LIMIT ?2`, user, traktAtOnce)
	if err != nil {
		return err
	}
	defer rows.Close()
	var given, taken traktList
	last, n, gone := int64(0), 0, 0
	for rows.Next() {
		var stars, season, episode, year int
		var at int64
		var title, show, b string
		var isEpisode bool
		if err := rows.Scan(&stars, &at, &title, &show, &season, &episode, &year, &b, &isEpisode); err != nil {
			return err
		}
		last = at
		ids := map[string]string{}
		if err := json.Unmarshal([]byte(b), &ids); err != nil {
			return err
		}
		x := traktThing{Title: cmp.Or(show, title), Year: year, IDs: traktIDsOf(ids)}
		if x.IDs.none() || isEpisode && episode == 0 {
			continue
		}
		to, day := &given, traktDay(at/1000)
		if stars == 0 {
			to, day = &taken, ""
			gone++
		} else {
			n++
		}
		switch {
		case isEpisode:
			to.episode(x, season, traktEpisode{Number: episode, Rating: stars, Rated: day})
		case show != "":
			x.Rating, x.Rated = stars, day
			to.Shows = append(to.Shows, &x)
		default:
			x.Rating, x.Rated = stars, day
			to.Movies = append(to.Movies, &x)
		}
	}
	if err := cmp.Or(rows.Err(), rows.Close()); err != nil || last == 0 {
		return err
	}
	if n > 0 {
		if err := l.toTrakt(ctx, a, user, token, "/sync/ratings", given); err != nil {
			return err
		}
	}
	if gone > 0 {
		if err := l.toTrakt(ctx, a, user, token, "/sync/ratings/remove", taken); err != nil {
			return err
		}
	}
	_, err = l.DB().ExecContext(ctx, `UPDATE movies_trakt SET stars = ? WHERE user_id = ?`, last, user)
	return err
}

// ---- both ways, when asked ----

type traktWatched struct {
	Last    string        `json:"last_watched_at"`
	Rating  int           `json:"rating"`
	Movie   traktThing    `json:"movie"`
	Show    traktThing    `json:"show"`
	Seasons []traktSeason `json:"seasons"`
}

func (c *call) fromTrakt(a traktAppOf, token, what string) (out []traktWatched, err error) {
	for page := 1; page <= 400; page++ {
		sep := "?"
		if strings.Contains(what, "?") {
			sep = "&"
		}
		var some []traktWatched
		h, err := askTrakt(c.r.Context(), a, token, "GET", what+sep+"page="+strconv.Itoa(page)+"&limit="+strconv.Itoa(traktPage), nil, &some)
		if err != nil {
			return nil, err
		}
		out = append(out, some...)
		// It may give fewer a page than was asked, and count the pages wrong.
		each := traktPage
		if n := atoi(h.Get("X-Pagination-Limit")); n > 0 {
			each = min(each, n)
		}
		if pages := h.Get("X-Pagination-Page-Count"); pages == "" || len(some) == 0 || len(some) < each && page >= atoi(pages) {
			break
		}
	}
	return out, nil
}

// traktSync brings what was seen and rated there, and sends what was seen
// here and isn't there.
func (c *call) traktSync() (any, error) {
	var req struct {
		Send  bool `json:"send"`
		Bring bool `json:"bring"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	c.sendTrakt(c.r.Context()) // what waits goes first
	c.trakt.mu.Lock()
	defer c.trakt.mu.Unlock()
	ctx, cancel := context.WithTimeout(c.r.Context(), 5*time.Minute)
	defer cancel()
	c.r = c.r.WithContext(ctx)
	token, a, err := c.traktTokenOf(ctx, c.user.ID)
	if err != nil {
		slog.Warn("movies: Trakt", "err", err)
		return nil, refusal("Trakt no longer takes the login: connect it again")
	}
	var movies, shows, ratedMovies, ratedShows []traktWatched
	for _, x := range []struct {
		into *[]traktWatched
		what string
	}{{&movies, "/sync/watched/movies"}, {&shows, "/sync/watched/shows?extended=progress"}, {&ratedMovies, "/sync/ratings/movies"}, {&ratedShows, "/sync/ratings/shows"}} {
		if *x.into, err = c.fromTrakt(a, token, x.what); err != nil {
			slog.Warn("movies: Trakt", "err", err)
			return nil, errTrakt
		}
	}
	there := newTraktThere(movies, shows)
	out := obj{"brought": 0, "stars": 0, "sent": 0}
	if req.Send {
		rows, err := c.diary(ctx, c.user.ID, `1`)
		if err != nil {
			return nil, err
		}
		rows = slices.DeleteFunc(rows, there.has)
		sent := 0
		for some := range slices.Chunk(rows, traktAtOnce) {
			list, n := watched(some)
			if n == 0 {
				continue
			}
			if err := c.toTrakt(ctx, a, c.user.ID, token, "/sync/history", list); err != nil {
				return nil, errTrakt
			}
			sent += n
		}
		out["sent"] = sent
		if n := len(rows); n > 0 { // none of them waits any more
			last := slices.MaxFunc(rows, func(a, b diaryRow) int { return cmp.Compare(a.id, b.id) }).id
			if _, err := c.DB().ExecContext(ctx, `UPDATE movies_trakt SET sent = max(sent, ?) WHERE user_id = ?`, last, c.user.ID); err != nil {
				return nil, err
			}
		}
	}
	if req.Bring {
		seen, stars, err := c.bringTrakt(there, ratedMovies, ratedShows)
		if err != nil {
			return nil, err
		}
		out["brought"], out["stars"] = seen, stars
		c.brought(ctx, c.user.ID)
	}
	return out, nil
}

// traktThere is what was seen there, and when last.
type traktThere map[string]int64

func traktKeys(t traktIDs, more string) (out []string) {
	if t.TMDB > 0 {
		out = append(out, "tmdb"+strconv.Itoa(t.TMDB)+more)
	}
	if t.IMDB != "" {
		out = append(out, t.IMDB+more)
	}
	return out
}

func numbered(season, episode int) string { return fmt.Sprintf(" %d/%d", season, episode) }

func newTraktThere(movies, shows []traktWatched) traktThere {
	t := traktThere{}
	at := func(s string) int64 {
		x, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return 0
		}
		return min(max(x.Unix(), 0), time.Now().Unix())
	}
	for _, m := range movies {
		for _, k := range traktKeys(m.Movie.IDs, " movie") {
			t[k] = at(m.Last)
		}
	}
	for _, s := range shows {
		for _, x := range s.Seasons {
			for _, e := range x.Episodes {
				for _, k := range traktKeys(s.Show.IDs, numbered(x.Number, e.Number)) {
					t[k] = at(cmp.Or(e.Last, s.Last))
				}
			}
		}
	}
	return t
}

func (t traktThere) at(ids traktIDs, more string) (at int64, ok bool) {
	for _, k := range traktKeys(ids, more) {
		if at, ok = t[k]; ok {
			return at, true
		}
	}
	return 0, false
}

func (t traktThere) has(d diaryRow) bool {
	more := " movie"
	if d.show != "" {
		more = numbered(d.season, d.episode)
	}
	_, ok := t.at(traktIDsOf(d.ids), more)
	return ok
}

func (c *call) bringTrakt(there traktThere, movies, shows []traktWatched) (seen, stars int, err error) {
	ctx := c.r.Context()
	films, err := c.filmsOf(c.r, `1`)
	if err != nil {
		return 0, 0, err
	}
	series, err := c.showsOf(c.r, `1`)
	if err != nil {
		return 0, 0, err
	}
	idsOf := func(b string) traktIDs {
		ids := map[string]string{}
		_ = json.Unmarshal([]byte(b), &ids)
		return traktIDsOf(ids)
	}
	ofShow := map[int64]traktIDs{}
	for _, s := range series {
		ofShow[s.id] = idsOf(s.ids)
	}
	rated := map[string]int{}
	for _, m := range movies {
		for _, k := range traktKeys(m.Movie.IDs, " movie") {
			rated[k] = m.Rating
		}
	}
	for _, s := range shows {
		for _, k := range traktKeys(s.Show.IDs, "") {
			rated[k] = s.Rating
		}
	}
	rate := func(table, col string, id int64, had int, keys []string) error {
		for _, k := range keys {
			if n := rated[k]; n > 0 && n <= 10 && had == 0 {
				stars++
				_, err := c.DB().ExecContext(ctx, `INSERT INTO `+table+`(user_id, `+col+`, stars) VALUES (?, ?, ?) ON CONFLICT (user_id, `+col+`) DO UPDATE SET stars = excluded.stars`, c.user.ID, id, n)
				return err
			}
		}
		return nil
	}
	for _, f := range films {
		ids, more := idsOf(f.ids), " movie"
		if f.kind == "Episode" {
			ids, more = ofShow[f.show.id], numbered(f.season, f.episode)
		} else if err := rate("movies_marks", "film_id", f.id, f.stars, traktKeys(ids, more)); err != nil {
			return seen, stars, err
		}
		at, ok := there.at(ids, more)
		if !ok || f.seen || f.kind == "Episode" && f.episode == 0 {
			continue
		}
		if err := c.sawThen(ctx, c.user.ID, f.id, at); err != nil {
			return seen, stars, err
		}
		seen++
	}
	for _, s := range series {
		if err := rate("movies_show_marks", "show_id", s.id, s.stars, traktKeys(ofShow[s.id], "")); err != nil {
			return seen, stars, err
		}
	}
	return seen, stars, nil
}

// sawThen marks a film as seen some time ago; at is 0 if nothing says when.
func (l *library) sawThen(ctx context.Context, user, film, at int64) error {
	if _, err := l.DB().ExecContext(ctx, `INSERT INTO movies_marks(user_id, film_id, seen, plays, played) VALUES (?, ?, 1, 1, nullif(?, 0))
		ON CONFLICT (user_id, film_id) DO UPDATE SET seen = 1, position = 0, want = 0, plays = max(plays, 1), played = nullif(max(coalesce(played, 0), coalesce(excluded.played, 0)), 0)`, user, film, at); err != nil || at == 0 {
		return err
	}
	return l.saw(ctx, user, film, time.Unix(at, 0))
}
