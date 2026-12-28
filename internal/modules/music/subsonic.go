package music

import (
	"bytes"
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// The Subsonic protocol (http://www.subsonic.org/pages/api.jsp), with the
// parts of OpenSubsonic (https://opensubsonic.netlify.app) music apps use:
// /rest/<method>, for apps. The web app uses the same methods, at
// /api/m/music/rest/<method>, with its own login.

const apiVersion = "1.16.1"

// obj is an answer: attributes and elements in XML, fields in JSON. In XML,
// "value" is an element's text.
type obj = map[string]any

// call is one request.
type call struct {
	*library
	w http.ResponseWriter
	r *http.Request
	q url.Values

	user  module.User
	cond  string // the songs (alias f) the person sees
	args  []any
	admin bool
}

// apiError is an answer that says no, as Subsonic has them.
type apiError struct {
	code int
	msg  string
}

func (e apiError) Error() string { return e.msg }

var (
	errMissing  = apiError{10, "a parameter is missing"}
	errUnknown  = apiError{70, "not found"}
	errNotYours = apiError{50, "you may not do that"}
)

// sent: the method answered by itself (a song, a picture).
var sent = obj{}

type method struct {
	fn     func(*call) (obj, error)
	writes bool // from the web app, only with POST
}

func (l *library) methods() map[string]method {
	return map[string]method{
		"ping":                      {fn: func(*call) (obj, error) { return nil, nil }},
		"getLicense":                {fn: func(*call) (obj, error) { return obj{"license": obj{"valid": true}}, nil }},
		"getOpenSubsonicExtensions": {fn: (*call).extensions},
		"tokenInfo":                 {fn: func(c *call) (obj, error) { return obj{"tokenInfo": obj{"username": c.user.Name}}, nil }},
		"getMusicFolders":           {fn: (*call).musicFolders},
		"getScanStatus":             {fn: (*call).scanStatus},
		"startScan":                 {fn: (*call).startScan, writes: true},
		"getUser":                   {fn: (*call).getUser},
		"getUsers":                  {fn: func(c *call) (obj, error) { return obj{"users": obj{"user": []obj{c.userOf()}}}, nil }},

		"getArtists":        {fn: (*call).getArtists},
		"getArtist":         {fn: (*call).getArtist},
		"getAlbum":          {fn: (*call).getAlbum},
		"getSong":           {fn: (*call).getSong},
		"getGenres":         {fn: (*call).getGenres},
		"getAlbumList":      {fn: func(c *call) (obj, error) { return c.albumList("albumList") }},
		"getAlbumList2":     {fn: func(c *call) (obj, error) { return c.albumList("albumList2") }},
		"getRandomSongs":    {fn: (*call).randomSongs},
		"getSongsByGenre":   {fn: (*call).songsByGenre},
		"search2":           {fn: func(c *call) (obj, error) { return c.search("searchResult2") }},
		"search3":           {fn: func(c *call) (obj, error) { return c.search("searchResult3") }},
		"getStarred":        {fn: func(c *call) (obj, error) { return c.starred("starred") }},
		"getStarred2":       {fn: func(c *call) (obj, error) { return c.starred("starred2") }},
		"getTopSongs":       {fn: (*call).topSongs},
		"getSimilarSongs":   {fn: func(c *call) (obj, error) { return c.similar("similarSongs") }},
		"getSimilarSongs2":  {fn: func(c *call) (obj, error) { return c.similar("similarSongs2") }},
		"getArtistInfo":     {fn: func(c *call) (obj, error) { return c.artistInfo("artistInfo") }},
		"getArtistInfo2":    {fn: func(c *call) (obj, error) { return c.artistInfo("artistInfo2") }},
		"getAlbumInfo":      {fn: func(*call) (obj, error) { return obj{"albumInfo": obj{}}, nil }},
		"getAlbumInfo2":     {fn: func(*call) (obj, error) { return obj{"albumInfo": obj{}}, nil }},
		"getIndexes":        {fn: (*call).getIndexes},
		"getMusicDirectory": {fn: (*call).directory},

		"stream":            {fn: (*call).stream},
		"download":          {fn: (*call).download},
		"getCoverArt":       {fn: (*call).coverArt},
		"getLyrics":         {fn: (*call).lyrics},
		"getLyricsBySongId": {fn: (*call).lyricsByID},

		"star":           {fn: func(c *call) (obj, error) { return c.star(true) }, writes: true},
		"unstar":         {fn: func(c *call) (obj, error) { return c.star(false) }, writes: true},
		"setRating":      {fn: (*call).setRating, writes: true},
		"scrobble":       {fn: (*call).scrobble, writes: true},
		"getNowPlaying":  {fn: (*call).getNowPlaying},
		"getPlaylists":   {fn: (*call).getPlaylists},
		"getPlaylist":    {fn: (*call).getPlaylist},
		"createPlaylist": {fn: (*call).createPlaylist, writes: true},
		"updatePlaylist": {fn: (*call).updatePlaylist, writes: true},
		"deletePlaylist": {fn: (*call).deletePlaylist, writes: true},

		"getPlayQueue":         {fn: func(c *call) (obj, error) { return c.getQueue(false) }},
		"getPlayQueueByIndex":  {fn: func(c *call) (obj, error) { return c.getQueue(true) }},
		"savePlayQueue":        {fn: func(c *call) (obj, error) { return c.saveQueue(false) }, writes: true},
		"savePlayQueueByIndex": {fn: func(c *call) (obj, error) { return c.saveQueue(true) }, writes: true},
		"getBookmarks":         {fn: (*call).getBookmarks},
		"createBookmark":       {fn: (*call).createBookmark, writes: true},
		"deleteBookmark":       {fn: (*call).deleteBookmark, writes: true},

		"getShares":   {fn: (*call).getShares},
		"createShare": {fn: (*call).createShare, writes: true},
		"updateShare": {fn: (*call).updateShare, writes: true},
		"deleteShare": {fn: (*call).deleteShare, writes: true},

		// Asked for by many apps, to see if there are any.
		"getInternetRadioStations": {fn: func(*call) (obj, error) { return obj{"internetRadioStations": obj{}}, nil }},
		"getPodcasts":              {fn: func(*call) (obj, error) { return obj{"podcasts": obj{}}, nil }},
		"getNewestPodcasts":        {fn: func(*call) (obj, error) { return obj{"newestPodcasts": obj{}}, nil }},
		"getVideos":                {fn: func(*call) (obj, error) { return obj{"videos": obj{}}, nil }},
	}
}

func (l *library) appRoutes(r chi.Router) {
	all := l.methods()
	serve := func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// Web players run on addresses of their own. Nothing here believes a
		// cookie, so a page can't use anyone's login.
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Headers", "*")
		h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		h.Set("Cache-Control", "no-store")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		c := &call{library: l, w: w, r: r, q: r.Form}
		name := strings.TrimSuffix(chi.URLParam(r, "method"), ".view")
		if name == "getOpenSubsonicExtensions" { // apps ask before they log in
			c.answer(c.extensions())
			return
		}
		if err := c.login(); err != nil {
			c.answer(nil, err)
			return
		}
		m, ok := all[name]
		if !ok {
			c.answer(nil, apiError{0, "Browsy doesn't have " + strconv.Quote(name)})
			return
		}
		c.run(m)
	}
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodOptions} {
		r.Method(m, "/{method}", http.HandlerFunc(serve))
	}
}

// webMethod serves the same to the web app, whose person has logged in.
func (l *library) webMethod(all map[string]method) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		m, ok := all[chi.URLParam(r, "method")]
		if !ok {
			l.Fail(w, http.StatusNotFound, "not found")
			return
		}
		// A GET can be forged by another site.
		if m.writes && r.Method != http.MethodPost {
			l.Fail(w, http.StatusMethodNotAllowed, "use POST")
			return
		}
		if err := r.ParseForm(); err != nil {
			l.Fail(w, http.StatusBadRequest, "bad request")
			return
		}
		r.Form.Set("f", "json")
		(&call{library: l, w: w, r: r, q: r.Form}).run(m)
	}
}

func (c *call) run(m method) {
	defer func() {
		if e := recover(); e != nil {
			if e == http.ErrAbortHandler {
				panic(e)
			}
			slog.Error("music: crash", "err", e, "stack", string(debug.Stack()))
			c.answer(nil, errors.New("crash"))
		}
	}()
	if err := c.scope(); err != nil {
		c.answer(nil, err)
		return
	}
	o, err := m.fn(c)
	if err == nil && isSent(o) {
		return
	}
	c.answer(o, err)
}

func isSent(o obj) bool { _, ok := o["\x00sent"]; return ok }

func init() { sent["\x00sent"] = true }

// login finds who is asking, by what the app sent.
func (c *call) login() error {
	name, password := c.q.Get("u"), c.q.Get("p")
	key, token, salt := c.q.Get("apiKey"), c.q.Get("t"), c.q.Get("s")
	var proof func(string) bool
	switch {
	case key != "":
		if name != "" {
			return apiError{43, "send an API key without a username"}
		}
		password = key
	case name == "":
		return errMissing
	case password != "":
		if x, ok := strings.CutPrefix(password, "enc:"); ok {
			b, err := hex.DecodeString(x)
			if err != nil {
				return apiError{40, "wrong username or password"}
			}
			password = string(b)
		}
	case token != "":
		token = strings.ToLower(token)
		proof = func(pw string) bool {
			sum := md5.Sum([]byte(pw + salt))
			return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(token)) == 1
		}
	default:
		return errMissing
	}
	w, r, ok := c.App(c.w, c.r, name, password, proof)
	if !ok {
		if key != "" {
			return apiError{44, "this API key doesn't work: make one in Browsy, in Music, Apps"}
		}
		return apiError{40, "wrong username or password. Music apps have a password of their own: make one in Browsy, in Music, Apps"}
	}
	c.w, c.r = w, r
	return nil
}

// isHere is what scope asks of a song's file.
const isHere = `f.missing_since IS NULL`

// scope works out which songs the person sees: those they can read, but for
// the folders they left out, in the folder the app asks for.
func (c *call) scope() error {
	c.user = c.User(c.r)
	c.admin = c.user.Admin
	cond, args, err := c.Readable(c.r)
	if err != nil {
		return err
	}
	c.cond = isHere + ` AND (` + cond + `) AND f.folder_id NOT IN (SELECT folder_id FROM music_hidden WHERE user_id = ?)`
	c.args = append(slices.Clone(args), c.user.ID)
	if f := c.q.Get("musicFolderId"); f != "" {
		n, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return errUnknown
		}
		if n >= 0 { // some apps send -1 for all
			c.cond += ` AND f.folder_id = ?`
			c.args = append(c.args, n)
		}
	}
	return nil
}

// where puts the person's songs and more conditions together, with their
// arguments in order.
func (c *call) where(more string, args ...any) (string, []any) {
	if more != "" {
		more = ` AND (` + more + `)`
	}
	return c.cond + more, append(slices.Clone(c.args), args...)
}

func (c *call) num(name string, def, most int) int {
	n, err := strconv.Atoi(c.q.Get(name))
	if err != nil || n < 0 {
		return def
	}
	return min(n, most)
}

func (c *call) songID(s string) (int64, error) {
	if s == "" {
		return 0, errMissing
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, errUnknown
	}
	return n, nil
}

// ---- answers ----

func (c *call) answer(o obj, err error) {
	out := obj{"status": "ok", "version": apiVersion, "type": "browsy", "serverVersion": apiVersion, "openSubsonic": true}
	if err != nil {
		var no apiError
		if !errors.As(err, &no) {
			if c.r.Context().Err() == nil {
				slog.Warn("music: request", "err", err)
			}
			no = apiError{0, "something went wrong in Browsy"}
			if errors.Is(err, os.ErrNotExist) {
				no = errUnknown
			}
		}
		out["status"] = "failed"
		out["error"] = obj{"code": no.code, "message": no.msg}
	}
	for k, v := range o {
		out[k] = v
	}
	h := c.w.Header()
	h.Del("Content-Length")
	h.Del("ETag")
	h.Set("Cache-Control", "no-store")
	switch c.q.Get("f") {
	case "json":
		h.Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(c.w).Encode(obj{"subsonic-response": out})
	case "jsonp":
		name := c.q.Get("callback")
		if !validCallback.MatchString(name) {
			http.Error(c.w, "bad callback", http.StatusBadRequest)
			return
		}
		b, _ := json.Marshal(obj{"subsonic-response": out})
		h.Set("Content-Type", "application/javascript; charset=utf-8")
		fmt.Fprintf(c.w, "%s(%s);", name, b)
	default:
		h.Set("Content-Type", "application/xml; charset=utf-8")
		out["xmlns"] = "http://subsonic.org/restapi"
		var b bytes.Buffer
		b.WriteString(xml.Header)
		writeXML(&b, "subsonic-response", out)
		c.w.Write(b.Bytes())
	}
}

var validCallback = regexp.MustCompile(`^[A-Za-z_$][\w$.]{0,99}$`)

// element is a text with an element of its own in XML, not an attribute.
type element string

func writeXML(b *bytes.Buffer, name string, v any) {
	o, ok := v.(obj)
	if !ok {
		b.WriteString("<" + name + ">")
		xml.EscapeText(b, []byte(fmt.Sprint(v)))
		b.WriteString("</" + name + ">")
		return
	}
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b.WriteString("<" + name)
	var inner []string
	text := ""
	for _, k := range keys {
		switch x := o[k].(type) {
		case obj, []obj, []string, []int, json.RawMessage, element:
			inner = append(inner, k)
		default:
			if k == "value" {
				text = fmt.Sprint(x)
				continue
			}
			b.WriteString(" " + k + `="`)
			xml.EscapeText(b, []byte(fmt.Sprint(x)))
			b.WriteString(`"`)
		}
	}
	if len(inner) == 0 && text == "" {
		b.WriteString("/>")
		return
	}
	b.WriteString(">")
	xml.EscapeText(b, []byte(text))
	for _, k := range inner {
		switch x := o[k].(type) {
		case obj:
			writeXML(b, k, x)
		case []obj:
			for _, y := range x {
				writeXML(b, k, y)
			}
		case []string:
			for _, y := range x {
				writeXML(b, k, y)
			}
		case []int:
			for _, y := range x {
				writeXML(b, k, y)
			}
		case element:
			writeXML(b, k, x)
		case json.RawMessage:
			var y obj
			if json.Unmarshal(x, &y) == nil {
				writeXML(b, k, y)
			}
		}
	}
	b.WriteString("</" + name + ">")
}

func when(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.RFC3339) }

// ---- the server ----

func (c *call) extensions() (obj, error) {
	one := func(name string) obj { return obj{"name": name, "versions": []int{1}} }
	return obj{"openSubsonicExtensions": []obj{one("apiKeyAuthentication"), one("formPost"), one("songLyrics"), one("transcodeOffset"), one("indexBasedQueue")}}, nil
}

func (c *call) musicFolders() (obj, error) {
	folders, err := c.shownFolders()
	if err != nil {
		return nil, err
	}
	out := []obj{}
	for _, f := range folders {
		out = append(out, obj{"id": f.ID, "name": f.name()})
	}
	return obj{"musicFolders": obj{"musicFolder": out}}, nil
}

// shownFolders are the folders with songs the person sees.
func (c *call) shownFolders() (out []folder, err error) {
	all, err := c.allFolders(c.r.Context())
	if err != nil {
		return nil, err
	}
	w, args := c.where("")
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT DISTINCT f.folder_id FROM music_songs f WHERE `+w, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	has := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		has[id] = true
	}
	for _, f := range all {
		if has[f.ID] {
			out = append(out, f)
		}
	}
	return out, rows.Err()
}

func (c *call) scanStatus() (obj, error) {
	w, args := c.where("")
	var n int
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT count(*) FROM music_songs f WHERE `+w, args...).Scan(&n); err != nil {
		return nil, err
	}
	c.ask.Lock()
	waiting := c.dirty || c.sweep || c.reread
	c.ask.Unlock()
	o := obj{"scanning": waiting || c.busy.Load(), "count": n}
	if t := c.scanned.Load(); t > 0 {
		o["lastScan"] = time.UnixMilli(t).UTC().Format(time.RFC3339)
	}
	return obj{"scanStatus": o}, nil
}

// startScan: a program that looks after the music says it is done with it.
// Reading every song again is for admins.
func (c *call) startScan() (obj, error) {
	full := c.q.Get("fullScan") == "true"
	if full && !c.admin {
		return nil, errNotYours
	}
	c.changed(true, full)
	o, err := c.scanStatus()
	if err == nil {
		o["scanStatus"].(obj)["scanning"] = true // however quick it is
	}
	return o, err
}

func (c *call) userOf() obj {
	_, links := c.Linkable(c.r)
	return obj{"username": c.user.Name, "adminRole": c.admin, "scrobblingEnabled": true, "settingsRole": false, "downloadRole": true, "uploadRole": false,
		"playlistRole": true, "coverArtRole": false, "commentRole": false, "podcastRole": false, "streamRole": true, "jukeboxRole": false, "shareRole": links, "videoConversionRole": false}
}

func (c *call) getUser() (obj, error) {
	if n := c.q.Get("username"); n != "" && !strings.EqualFold(n, c.user.Name) {
		return nil, errNotYours
	}
	return obj{"user": c.userOf()}, nil
}
