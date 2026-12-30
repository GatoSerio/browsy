package movies

import (
	"cmp"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// What the web app's own pages and player use.

func (l *library) webRoutes(r chi.Router) {
	get := func(p string, fn func(*call) (any, error)) { r.Get(p, l.fromWeb(fn)) }
	put := func(p string, fn func(*call) (any, error)) { r.Put(p, l.fromWeb(fn)) }
	send := func(p string, fn func(*call) error) {
		h := l.fromWeb(func(c *call) (any, error) { return sent1, fn(c) })
		r.Get(p, h)
		r.Head(p, h)
	}
	get("/home", (*call).webHome)
	get("/all", (*call).webAll)
	get("/item/{id}", (*call).webItem)
	put("/item/{id}/seen", (*call).webMark)
	put("/item/{id}/favorite", (*call).webMark)
	put("/item/{id}/want", (*call).webMark)
	put("/item/{id}/follow", (*call).webFollow)
	get("/person/{id}", (*call).webPerson)
	get("/person/{id}/more", (*call).webPersonMore)
	send("/person/{id}/picture", (*call).webPersonPicture)
	get("/sets", (*call).webSets)
	get("/sets/{id}/more", (*call).webSetMore)
	send("/poster/{name}", (*call).awayPicture)
	get("/notices", (*call).noticesGet)
	put("/notices", (*call).noticesPut)
	put("/item/{id}/place", (*call).webPlace)
	l.diaryRoutes(r)
	l.wordsRoutes(r)
	l.pickRoutes(r)
	get("/calendar", (*call).webCalendar)
	send("/item/{id}/picture/{kind}", (*call).webPicture)
	send("/item/{id}/file", (*call).stream)
	get("/item/{id}/from", (*call).liveFrom)
	send("/item/{id}/live", (*call).live)
	send("/item/{id}/subtitle/{n}", (*call).webSubtitle)
	r.Post("/item/{id}/parts", l.fromWeb((*call).partsStart))
	send("/parts/{set}/{file}", (*call).partsFile)
}

var sent1 = new(int) // the answer was sent already

// errTooMany: ffmpeg is at work for as many as may be at once.
var errTooMany = errors.New("too many")

func (l *library) fromWeb(fn func(*call) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := url.Values{}
		for k, v := range r.URL.Query() {
			q[strings.ToLower(k)] = v
		}
		c := &call{library: l, w: w, r: r, q: q, user: l.User(r)}
		v, err := fn(c)
		var no refused
		var said refusal
		switch {
		case err != nil && r.Context().Err() != nil: // gone already
		case err == errTooMany:
			l.Fail(w, http.StatusTooManyRequests, "too many are watching at once; try again in a while")
		case err == error(refused(http.StatusForbidden)):
			l.Fail(w, http.StatusForbidden, "not at this hour")
		case err == error(refused(http.StatusBadGateway)):
			l.Fail(w, http.StatusBadGateway, "The Movie Database didn't answer, try again in a while")
		case err == error(refused(http.StatusBadRequest)):
			l.Fail(w, http.StatusBadRequest, "bad request")
		case errors.As(err, &said):
			l.Fail(w, http.StatusBadRequest, said.Error())
		case errors.As(err, &no):
			l.Fail(w, int(no), "not found")
		case err != nil:
			l.Error(w, err)
		case v != sent1:
			l.JSON(w, http.StatusOK, v)
		}
	}
}

// version is what an address of a picture ends in, for the browser to keep it.
func version(p string, time int64) string {
	if isOnline(p) {
		return hashID(p)[:12]
	}
	return strconv.FormatInt(time, 36)
}

// card is a film, a series or an episode in a list.
func (f *film) card() obj {
	o := obj{"id": f.uid, "kind": f.kind, "title": f.title, "added": f.added}
	for k, v := range map[string]any{"year": f.year, "seconds": f.seconds, "position": f.position, "season": f.season, "episode": f.episode, "unseen": f.unseen, "rating": f.rating} {
		if v != 0 && v != 0.0 {
			o[k] = v
		}
	}
	if f.seen {
		o["seen"] = true
	}
	if f.favorite {
		o["favorite"] = true
	}
	if f.want {
		o["want"] = true
	}
	if f.stars > 0 {
		o["stars"] = f.stars
	}
	if f.backdrop != "" {
		o["backdrop"] = version(f.backdrop, f.backdropTime)
	}
	if len(f.genres) > 0 {
		o["genres"] = f.genres
	}
	o["picture"] = version(f.poster, f.posterTime)
	o["wide"] = f.kind == "Episode" || f.poster == ""
	if f.kind == "Episode" {
		o["show"], o["showId"] = f.show.title, f.show.uid
		if f.last > f.episode {
			o["last"] = f.last
		}
		if f.unnamed {
			o["title"] = ""
		}
	}
	return o
}

func cards(fs []*film) []obj {
	out := []obj{}
	for _, f := range fs {
		out = append(out, f.card())
	}
	return out
}

func (c *call) webHome() (any, error) {
	goOn, err := c.filmsOf(c.r, `m.position > 0`)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(goOn, func(a, b *film) int { return cmp.Compare(b.played, a.played) })
	next, err := c.next(c.r, "", "", false)
	if err != nil {
		return nil, err
	}
	// A series someone is in the middle of an episode of is there already.
	next = slices.DeleteFunc(next, func(f *film) bool {
		return slices.ContainsFunc(goOn, func(g *film) bool { return g.show.id == f.show.id })
	})
	films, err := c.filmsOf(c.r, isMovie+` AND f.id IN (SELECT id FROM movies_films WHERE show_id IS NULL AND missing_since IS NULL ORDER BY added_at DESC LIMIT 200)`)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	newest := func(fs []*film) []obj {
		fs = slices.DeleteFunc(fs, func(f *film) bool { return f.seen })
		slices.SortStableFunc(fs, func(a, b *film) int { return cmp.Compare(b.added, a.added) })
		return cards(fs[:min(len(fs), 20)])
	}
	until, open, err := c.mayWatch(c.r)
	if err != nil {
		return nil, err
	}
	wanted, err := c.wanted()
	if err != nil {
		return nil, err
	}
	soon, err := c.soon(shows)
	if err != nil {
		return nil, err
	}
	out := obj{"want": wanted, "soon": soon, "goOn": cards(goOn[:min(len(goOn), 20)]), "next": cards(next[:min(len(next), 20)]), "films": newest(films), "shows": newest(shows), "open": open}
	if !until.IsZero() {
		out["until"] = until.Unix()
	}
	return out, nil
}

func (c *call) webAll() (any, error) {
	films, err := c.filmsOf(c.r, isMovie)
	if err != nil {
		return nil, err
	}
	shows, err := c.showsOf(c.r, `1`)
	if err != nil {
		return nil, err
	}
	folders, err := c.folders(c.r.Context())
	if err != nil {
		return nil, err
	}
	key, err := c.setting(c.r.Context(), "tmdb")
	return obj{"films": cards(films), "shows": cards(shows), "setUp": len(folders) > 0, "todo": c.todo.Load(), "reads": c.ffprobe != "", "online": key != ""}, err
}

func (c *call) webItem() (any, error) {
	f, err := c.any()
	if err != nil {
		return nil, err
	}
	o := f.card()
	o["plot"], o["tagline"], o["official"], o["aired"] = f.plot, f.tagline, f.official, f.aired
	back, backTime := f.backdrop, f.backdropTime
	if f.kind != "Movie" && back == "" {
		back, backTime = f.show.backdrop, f.show.backdropTime
	}
	if back != "" {
		o["backdrop"] = version(back, backTime)
	}
	if err := c.webAbout(f, o); err != nil {
		return nil, err
	}
	locked, err := c.isLocked(c.r.Context(), f)
	if err != nil {
		return nil, err
	}
	o["locked"] = locked
	// Kept on a device it plays at any hour: not for who has hours.
	_, limited, err := c.hoursOf(c.r.Context(), c.user.ID)
	if err != nil {
		return nil, err
	}
	o["keeps"] = !limited
	if f.path == "" {
		return c.webShow(f, o)
	}
	o["disk"], o["path"], o["size"] = f.disk, f.path, f.size
	src, err := c.playable(f)
	if err != nil {
		return nil, err
	}
	o["file"] = src
	if f.kind == "Episode" {
		eps, err := c.filmsOf(c.r, `f.show_id = ?`, f.show.id)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(eps, func(e *film) bool { return e.id == f.id }); i >= 0 && i+1 < len(eps) {
			o["next"] = eps[i+1].card()
		}
	}
	return o, nil
}

func (c *call) webShow(f *film, o obj) (any, error) {
	eps, err := c.filmsOf(c.r, `f.show_id = ?`, f.show.id)
	if err != nil {
		return nil, err
	}
	seasons := []obj{}
	var in []obj
	for i, e := range eps {
		x := e.card()
		x["plot"], x["aired"] = e.plot, e.aired
		in = append(in, x)
		if i+1 == len(eps) || eps[i+1].season != e.season {
			s := obj{"id": seasonID(f.show.uid, e.season), "season": e.season, "episodes": in}
			if p := f.show.seasons[e.season]; p.Path != "" {
				s["picture"] = version(p.Path, p.Time)
			}
			seasons, in = append(seasons, s), nil
		}
	}
	if o["seasons"], err = c.withAway(f, seasons, eps); err != nil {
		return nil, err
	}
	if o["follow"], err = c.isFollowed(c.r.Context(), c.user.ID, f.show.id); err != nil {
		return nil, err
	}
	next, err := c.next(c.r, f.show.uid, "", true)
	if err != nil {
		return nil, err
	}
	if len(next) > 0 {
		o["next"] = next[0].card()
	}
	return o, nil
}

func (c *call) webMark() (any, error) {
	var req struct {
		On bool `json:"on"`
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	if _, err := c.mark(path.Base(c.r.URL.Path), req.On); err != nil {
		return nil, err
	}
	return obj{"ok": true}, nil
}

// webPlace keeps where someone is. done: they stopped there.
func (c *call) webPlace() (any, error) {
	var req struct {
		At   float64 `json:"at"`
		Done bool    `json:"done"`
		When int64   `json:"when"` // unix time; 0 for now
	}
	if err := readBody(c.r, &req); err != nil {
		return nil, err
	}
	f, err := c.film()
	if err != nil {
		return nil, err
	}
	at := ticks(min(max(req.At, 0), 1e6))
	when := time.Now()
	if t := time.Unix(req.When, 0); req.When > 0 && t.Before(when) {
		when = t
	}
	return obj{"ok": true}, c.setPlaceAt(f, &at, req.Done, when)
}

func (c *call) webPicture() error {
	f, err := c.any()
	if err != nil {
		return err
	}
	size := "600"
	if c.q.Get("size") == "small" {
		size = "256"
	}
	disk, p := f.disk, ""
	switch chi.URLParam(c.r, "kind") {
	case "poster":
		if disk, p, err = c.posterOf(f); err != nil {
			return err
		}
	case "backdrop":
		if size == "256" {
			size = "600"
		} else {
			size = "1600"
		}
		if p = f.backdrop; p == "" && f.kind != "Movie" {
			disk, p = f.show.disk, f.show.backdrop
		}
	}
	if p == "" {
		return notFound
	}
	return c.sendPicture(c.w, c.r, disk, p, size)
}

// ---- how a browser can play a film ----

// playable is what a browser has to know of a file to choose how to play it.
func (c *call) playable(f *film) (obj, error) {
	in, subs, err := f.read()
	if err != nil {
		return nil, err
	}
	o := obj{"kind": video[formatOf(f.path)].kind, "bitrate": in.Bitrate, "converts": c.ffmpeg != ""}
	audio, words, apps := []obj{}, []obj{}, []obj{}
	n := 0
	for i, s := range in.Streams {
		switch {
		case s.Type == "video" && o["video"] == nil:
			o["video"] = obj{"codec": s.Codec, "code": codeOf(s), "height": s.Height, "range": s.Range}
		case s.Type == "audio":
			audio = append(audio, obj{"n": i, "codec": s.Codec, "code": codeOf(s), "lang": s.Lang, "title": s.Title, "channels": s.Channels, "default": s.Default, "first": n == 0})
			n++
		case s.Type == "subtitle" && (!textSubs[s.Codec] || c.ffmpeg == ""): // a browser can't show them
			apps = append(apps, obj{"lang": s.Lang, "title": s.Title, "forced": s.Forced, "deaf": s.Deaf})
		case s.Type == "subtitle" && textSubs[s.Codec] && c.ffmpeg != "":
			words = append(words, obj{"n": i, "lang": s.Lang, "title": s.Title, "forced": s.Forced, "deaf": s.Deaf})
		}
	}
	for i, s := range subs {
		words = append(words, obj{"n": len(in.Streams) + i, "lang": s.Lang, "title": s.Title, "forced": s.Forced, "deaf": s.Deaf, "beside": true})
	}
	chapters := []obj{}
	for _, ch := range in.Chapters {
		chapters = append(chapters, obj{"at": ch.Start, "name": ch.Name})
	}
	o["audio"], o["subtitles"], o["inApps"], o["chapters"] = audio, words, apps, chapters
	return o, nil
}

// codeOf is a stream's codec as browsers call it, "" if none plays it.
func codeOf(s stream) string {
	hex := func(n int) string { return strings.ToUpper(strconv.FormatInt(int64(n), 16)) }
	two := func(n int) string {
		if n < 10 {
			return "0" + strconv.Itoa(n)
		}
		return strconv.Itoa(n)
	}
	switch s.Codec {
	case "h264":
		profile, ok := map[string]string{"Constrained Baseline": "42E0", "Baseline": "4200", "Main": "4D40", "High": "6400", "High 10": "6E00"}[s.Profile]
		if !ok || s.Level <= 0 {
			profile, s.Level = "6400", 40
		}
		h := hex(s.Level)
		if len(h) < 2 {
			h = "0" + h
		}
		return "avc1." + profile + h
	case "hevc":
		profile := "1.6"
		if s.Bits == 10 {
			profile = "2.4"
		} else if s.Bits > 10 {
			return ""
		}
		return "hvc1." + profile + ".L" + strconv.Itoa(max(s.Level, 30)) + ".B0"
	case "av1":
		return "av01.0." + two(max(s.Level, 0)) + "M." + two(max(s.Bits, 8))
	case "vp9":
		profile := "00"
		if s.Bits == 10 {
			profile = "02"
		}
		return "vp09." + profile + "." + strconv.Itoa(max(s.Level, 10)) + "." + two(max(s.Bits, 8))
	case "vp8":
		return "vp8"
	case "aac":
		return "mp4a.40.2"
	case "mp3":
		return "mp3"
	case "ac3":
		return "ac-3"
	case "eac3":
		return "ec-3"
	case "opus", "vorbis", "flac":
		return s.Codec
	}
	return ""
}

func (l *library) untilTime(r *http.Request) (time.Time, error) {
	until, ok, err := l.mayWatch(r)
	if err == nil && !ok {
		err = refused(http.StatusForbidden)
	}
	return until, err
}
