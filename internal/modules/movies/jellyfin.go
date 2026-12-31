package movies

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// The part of Jellyfin's API (https://api.jellyfin.org) that its app for
// Android TV uses for films, at /jellyfin and at Browsy's own address. Written from what that app asks.

// apiVersion is the Jellyfin this answers like. Apps refuse one that is too
// old for them.
const apiVersion = "12.4.0"

// atRoot is where these apps ask, also for what isn't here: an answer that it
// isn't is better than a page.
var atRoot = []string{
	"artists", "audio", "branding", "clientlog", "displaypreferences", "genres", "items", "livestreams", "livetv",
	"localization", "mediasegments", "movies/recommendations", "musicgenres", "persons", "playback", "plugins",
	"quickconnect", "search/hints", "sessions", "shows", "socket", "studios", "syncplay", "system", "trailers",
	"userfavoriteitems", "userimage", "useritems", "userplayeditems", "users", "userviews", "videos", "web",
}

type obj = map[string]any

// call is one request from someone who is known.
type call struct {
	*library
	w    http.ResponseWriter
	r    *http.Request
	q    url.Values // with names in small letters
	user module.User
	key  string // the app password it came with
}

// appRoutes: apps write the same address with small and big letters.
func (l *library) appRoutes(r chi.Router) {
	mux := chi.NewRouter()
	l.jellyfin(mux)
	mux.NotFound(l.notKnown)
	mux.MethodNotAllowed(l.notKnown)
	r.HandleFunc("/*", func(w http.ResponseWriter, r *http.Request) {
		chi.RouteContext(r.Context()).RoutePath = "/" + strings.ToLower(strings.Trim(chi.URLParam(r, "*"), "/"))
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

// webApps is for those of Jellyfin's apps that show the pages of the server
// in a window of their own: on Windows, Mac and Linux, Android phones and
// iPhones. They get Browsy's pages for films, and its login. The one for
// Windows wants an address that ends in /web/, which must not send it
// elsewhere; the one for Android waits for a file by such a name, and then
// answers it itself (web/src/lib/app.ts).
func (l *library) webApps(r chi.Router) {
	both := func(p string, h http.HandlerFunc) { r.Get(p, h); r.Head(p, h) }
	both("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/jellyfin/web/", http.StatusFound)
	})
	page := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="color-scheme" content="dark"><meta http-equiv="refresh" content="0;url=/movies"><title>Browsy</title><a href="/movies">Browsy</a>`)
	}
	both("/web", page)
	both("/web/index.html", page)
	r.Get("/web/main.browsy.bundle.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	})
}

func (l *library) jellyfin(r chi.Router) {
	// Before anyone logs in.
	l.webApps(r)
	r.Get("/system/info/public", l.publicInfo)
	r.Get("/system/ping", func(w http.ResponseWriter, r *http.Request) { l.JSON(w, http.StatusOK, "Jellyfin Server") })
	r.Get("/branding/configuration", func(w http.ResponseWriter, r *http.Request) {
		l.JSON(w, http.StatusOK, obj{"LoginDisclaimer": "", "CustomCss": "", "SplashscreenEnabled": false})
	})
	r.Get("/users/public", func(w http.ResponseWriter, r *http.Request) { l.JSON(w, http.StatusOK, []obj{}) }) // who has an account is nobody's business
	r.Post("/users/authenticatebyname", l.login)
	r.Get("/quickconnect/enabled", func(w http.ResponseWriter, r *http.Request) { l.JSON(w, http.StatusOK, true) })
	r.Post("/quickconnect/initiate", l.codeStart)
	r.Get("/quickconnect/connect", l.codeState)
	r.Post("/users/authenticatewithquickconnect", l.codeLogin)

	r.Get("/socket", l.socket) // what the TV is told to play (tv.go)

	get := func(p string, fn func(*call) (any, error)) { r.Get(p, l.loggedOnly(fn)) }
	post := func(p string, fn func(*call) (any, error)) { r.Post(p, l.loggedOnly(fn)) }
	none := func(*call) (any, error) { return list(nil, 0, 0), nil }
	empty := func(*call) (any, error) { return []obj{}, nil }
	nothing := func(*call) (any, error) { return nil, nil }

	get("/system/info", (*call).info)
	get("/users/me", (*call).me)
	get("/users/{id}", (*call).me)
	post("/sessions/capabilities", (*call).canDo)
	post("/sessions/capabilities/full", (*call).canDo)
	post("/sessions/logout", nothing)
	get("/displaypreferences/{id}", (*call).prefs)
	post("/displaypreferences/{id}", (*call).prefsSave)

	get("/userviews", (*call).views)
	get("/items", (*call).items)
	get("/items/latest", (*call).latest)
	get("/useritems/resume", (*call).resume)
	get("/genres", (*call).genres)
	get("/items/{id}", (*call).item)
	get("/items/{id}/similar", (*call).similar)
	get("/items/{id}/intros", none)
	get("/items/{id}/localtrailers", empty)
	get("/items/{id}/specialfeatures", empty)
	get("/videos/{id}/additionalparts", none)
	get("/items/filters", (*call).filters)
	get("/items/filters2", (*call).filters2)
	get("/persons", (*call).persons)
	get("/studios", none)
	get("/shows/nextup", (*call).nextUp)
	get("/shows/{id}/seasons", (*call).showSeasons)
	get("/shows/{id}/episodes", (*call).showEpisodes)
	get("/shows/{id}/similar", (*call).similar)
	get("/shows/upcoming", none)
	get("/mediasegments/{id}", none)

	r.Get("/playback/bitratetest", l.ticketed((*call).speedTest))
	post("/items/{id}/playbackinfo", (*call).playbackInfo)
	get("/items/{id}/playbackinfo", (*call).playbackInfo)
	r.Delete("/videos/activeencodings", l.loggedOnly(nothing))
	post("/sessions/playing", (*call).playing)
	post("/sessions/playing/progress", (*call).playing)
	post("/sessions/playing/stopped", (*call).stopped)
	post("/sessions/playing/ping", nothing)
	post("/userplayeditems/{id}", func(c *call) (any, error) { return c.mark("seen", true) })
	r.Delete("/userplayeditems/{id}", l.loggedOnly(func(c *call) (any, error) { return c.mark("seen", false) }))
	post("/userfavoriteitems/{id}", func(c *call) (any, error) { return c.mark("favorite", true) })
	r.Delete("/userfavoriteitems/{id}", l.loggedOnly(func(c *call) (any, error) { return c.mark("favorite", false) }))

	// The app's player and pictures come without a login: they show the
	// ticket that was in the address.
	for p, fn := range map[string]func(*call) error{
		"/items/{id}/images/{type}":                                    (*call).picture,
		"/items/{id}/images/{type}/{index}":                            (*call).picture,
		"/audio/{id}/stream":                                           (*call).sendSong,
		"/audio/{id}/stream.{ext}":                                     (*call).sendSong,
		"/audio/{id}/universal":                                        (*call).sendSong,
		"/videos/{id}/stream":                                          (*call).stream,
		"/videos/{id}/stream.{ext}":                                    (*call).stream,
		"/videos/{id}/{source}/subtitles/{index}/stream.{ext}":         (*call).subtitle,
		"/videos/{id}/{source}/subtitles/{index}/{start}/stream.{ext}": (*call).subtitle,
	} {
		r.Get(p, l.ticketed(fn))
		r.Head(p, l.ticketed(fn))
	}
}

// refused is an answer with only a status.
type refused int

func (r refused) Error() string { return http.StatusText(int(r)) }

const notFound = refused(http.StatusNotFound)

func (l *library) answer(w http.ResponseWriter, r *http.Request, v any, err error) {
	var no refused
	switch {
	case errors.As(err, &no):
		w.WriteHeader(int(no))
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
	case err != nil:
		if r.Context().Err() == nil {
			slog.Error("movies: app", "path", r.URL.Path, "err", err)
		}
		w.WriteHeader(http.StatusInternalServerError)
	case v == nil:
		w.WriteHeader(http.StatusNoContent)
	default:
		l.JSON(w, http.StatusOK, v)
	}
}

// loggedOnly is a handler for someone who is logged in.
func (l *library) loggedOnly(fn func(*call) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := l.who(w, r, sent(r)["Token"])
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		v, err := fn(c)
		l.answer(c.w, c.r, v, err)
	}
}

func (l *library) ticketed(fn func(*call) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := sent(r)["Token"]
		if key == "" {
			key = l.unticket(r.URL.Query().Get("tag"))
		}
		c, ok := l.who(w, r, key)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if err := fn(c); err != nil {
			l.answer(c.w, c.r, nil, err)
		}
	}
}

func (l *library) who(w http.ResponseWriter, r *http.Request, key string) (*call, bool) {
	if key == "" {
		return nil, false
	}
	w, r, ok := l.App(w, r, "", key, nil)
	if !ok {
		return nil, false
	}
	q := url.Values{}
	for k, v := range r.URL.Query() {
		q[strings.ToLower(k)] = append(q[strings.ToLower(k)], v...)
	}
	return &call{library: l, w: w, r: r, q: q, user: l.User(r), key: key}, true
}

// Swiftfin sends the values as they are, without quotes.
var pair = regexp.MustCompile(`(\w+)=(?:"([^"]*)"|([^",]*))`)

// sent is what an app says about itself in its header: Client, Version,
// Device, DeviceId and, once logged in, Token.
func sent(r *http.Request) map[string]string {
	out := map[string]string{}
	for _, name := range []string{"X-Emby-Authorization", "Authorization"} {
		h := r.Header.Get(name)
		if kind, rest, ok := strings.Cut(h, " "); ok && (strings.EqualFold(kind, "MediaBrowser") || strings.EqualFold(kind, "Emby")) {
			for _, m := range pair.FindAllStringSubmatch(rest, 20) {
				v, err := url.QueryUnescape(m[2]) // a space comes as a +
				if err != nil {
					v = m[2]
				}
				if m[3] != "" {
					v = strings.TrimSpace(m[3])
				}
				out[m[1]] = v
			}
		}
	}
	for _, name := range []string{"X-Emby-Token", "X-MediaBrowser-Token"} {
		if v := r.Header.Get(name); v != "" && out["Token"] == "" {
			out["Token"] = v
		}
	}
	if out["Token"] == "" {
		for k, v := range r.URL.Query() {
			if k = strings.ToLower(k); k == "api_key" || k == "apikey" {
				out["Token"] = v[0]
			}
		}
	}
	return out
}

// A ticket goes in the addresses of pictures and films, which apps open
// without a login. It is the app's password, sealed: only Browsy can read
// it, it opens nothing but those, and stops working when the app is
// disconnected.
const ticketFor = "pictures and films"

func (l *library) ticket(key string) string {
	if t, ok := l.tickets.Load(key); ok {
		return t.(string)
	}
	t, err := l.Seal(key, ticketFor)
	if err != nil {
		slog.Error("movies: ticket", "err", err)
		return ""
	}
	// The same one each time, as pictures are kept by their address.
	kept, _ := l.tickets.LoadOrStore(key, strings.NewReplacer("+", "-", "/", "_", "=", "").Replace(t))
	return kept.(string)
}

func (l *library) unticket(tag string) string {
	t, _, _ := strings.Cut(tag, ".")
	if t == "" {
		return ""
	}
	t = strings.NewReplacer("-", "+", "_", "/").Replace(t)
	key, err := l.Unseal(t+strings.Repeat("=", (4-len(t)%4)%4), ticketFor)
	if err != nil {
		return ""
	}
	return key
}

// readBody reads what an app sent. It may say more than this knows.
func readBody(r *http.Request, v any) error {
	err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
	if err != nil && !errors.Is(err, io.EOF) {
		return refused(http.StatusBadRequest)
	}
	return nil
}

// ---- who is there ----

func (l *library) publicInfo(w http.ResponseWriter, r *http.Request) {
	l.JSON(w, http.StatusOK, l.infoOf(r))
}

func (l *library) infoOf(r *http.Request) obj {
	return obj{"LocalAddress": "", "ServerName": "Browsy", "Version": apiVersion, "ProductName": "Jellyfin Server",
		"OperatingSystem": "", "Id": l.server, "StartupWizardCompleted": true}
}

func (c *call) info() (any, error) { return c.infoOf(c.r), nil }

func (l *library) userID(u module.User) string {
	sum := sha256.Sum256([]byte("user " + l.server + " " + strconv.FormatInt(u.ID, 10)))
	return hex.EncodeToString(sum[:16])
}

func (l *library) userOf(u module.User) obj {
	return obj{
		"Name": u.Name, "ServerId": l.server, "Id": l.userID(u),
		"HasPassword": true, "HasConfiguredPassword": true, "HasConfiguredEasyPassword": false, "EnableAutoLogin": false,
		"Configuration": obj{
			"PlayDefaultAudioTrack": true, "SubtitleLanguagePreference": "", "DisplayMissingEpisodes": false, "GroupedFolders": []string{},
			"SubtitleMode": "Default", "DisplayCollectionsView": false, "EnableLocalPassword": false, "OrderedViews": []string{},
			"LatestItemsExcludes": []string{}, "MyMediaExcludes": []string{}, "HidePlayedInLatest": true,
			"RememberAudioSelections": true, "RememberSubtitleSelections": true, "EnableNextEpisodeAutoPlay": true,
		},
		// Nobody is an admin there, and nothing is deleted from an app.
		"Policy": obj{
			"IsAdministrator": false, "IsHidden": true, "IsDisabled": false, "EnableUserPreferenceAccess": true,
			"EnableRemoteControlOfOtherUsers": false, "EnableSharedDeviceControl": false, "EnableRemoteAccess": true,
			"EnableLiveTvManagement": false, "EnableLiveTvAccess": false, "EnableMediaPlayback": true,
			"EnableAudioPlaybackTranscoding": false, "EnableVideoPlaybackTranscoding": false, "EnablePlaybackRemuxing": false,
			"ForceRemoteSourceTranscoding": false, "EnableContentDeletion": false, "EnableContentDownloading": false,
			"EnableSyncTranscoding": false, "EnableMediaConversion": false, "EnableAllDevices": true, "EnableAllChannels": false,
			"EnableAllFolders": true, "InvalidLoginAttemptCount": 0, "LoginAttemptsBeforeLockout": -1, "MaxActiveSessions": 0,
			"EnablePublicSharing": false, "RemoteClientBitrateLimit": 0, "AuthenticationProviderId": "Browsy",
			"PasswordResetProviderId": "Browsy", "SyncPlayAccess": "None",
		},
	}
}

func (c *call) me() (any, error) { return c.userOf(c.user), nil }

func (l *library) loggedIn(u module.User, key string) obj {
	return obj{"User": l.userOf(u), "AccessToken": key, "ServerId": l.server}
}

// login takes a name and an app password made in Browsy. That password is
// also what the app shows from then on.
func (l *library) login(w http.ResponseWriter, r *http.Request) {
	var req struct{ Username, Pw string }
	if err := readBody(r, &req); err != nil {
		l.answer(w, r, nil, err)
		return
	}
	if req.Username == "" || req.Pw == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w, r, ok := l.App(w, r, req.Username, req.Pw, nil)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	l.JSON(w, http.StatusOK, l.loggedIn(l.User(r), req.Pw))
}

// ---- logging in with a code ----

// The TV shows a code (Jellyfin calls it Quick Connect), the person types it
// in Browsy, and the TV gets an app password of its own: nobody types that
// with a remote.

const (
	codeLasts    = 10 * time.Minute
	codesAll     = 300 // waiting at once
	codesNetwork = 10  // from one network
)

type code struct {
	secret, code, network string
	device, app, version  string
	deviceID, ip          string
	home                  bool
	since                 time.Time
	user                  module.User
	key                   string // the app password, once someone typed the code
}

type codes struct {
	mu  sync.Mutex
	all []*code
}

// find is one that is still waiting. Call it with mu.
func (cs *codes) find(is func(*code) bool) *code {
	cs.all = slices.DeleteFunc(cs.all, func(c *code) bool { return time.Since(c.since) > codeLasts })
	if i := slices.IndexFunc(cs.all, is); i >= 0 {
		return cs.all[i]
	}
	return nil
}

func (c *code) state() obj {
	return obj{"Authenticated": c.key != "", "Secret": c.secret, "Code": c.code, "DeviceId": c.deviceID, "DeviceName": c.device,
		"AppName": c.app, "AppVersion": c.version, "DateAdded": stamp(c.since.Unix())}
}

func (l *library) codeStart(w http.ResponseWriter, r *http.Request) {
	about := sent(r)
	c := &code{secret: rand.Text() + rand.Text(), since: time.Now(), device: clean(about["Device"], 40), app: clean(about["Client"], 40),
		version: clean(about["Version"], 20), deviceID: clean(about["DeviceId"], 200)}
	c.ip, c.network, c.home = l.From(r)
	l.codes.mu.Lock()
	defer l.codes.mu.Unlock()
	l.codes.find(func(*code) bool { return false })
	same := 0
	for _, o := range l.codes.all {
		if o.network == c.network {
			same++
		}
	}
	if same >= codesNetwork || len(l.codes.all) >= codesAll {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	for c.code == "" || l.codes.find(func(o *code) bool { return o.code == c.code }) != nil {
		n, err := rand.Int(rand.Reader, big.NewInt(900_000))
		if err != nil {
			l.answer(w, r, nil, err)
			return
		}
		c.code = strconv.FormatInt(n.Int64()+100_000, 10)
	}
	l.codes.all = append(l.codes.all, c)
	l.JSON(w, http.StatusOK, c.state())
}

func (l *library) codeState(w http.ResponseWriter, r *http.Request) {
	var secret string
	for k, v := range r.URL.Query() {
		if strings.EqualFold(k, "secret") {
			secret = v[0]
		}
	}
	l.codes.mu.Lock()
	defer l.codes.mu.Unlock()
	if c := l.codes.find(func(c *code) bool { return c.secret == secret }); c != nil {
		l.JSON(w, http.StatusOK, c.state())
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (l *library) codeLogin(w http.ResponseWriter, r *http.Request) {
	var req struct{ Secret string }
	if err := readBody(r, &req); err != nil {
		l.answer(w, r, nil, err)
		return
	}
	l.codes.mu.Lock()
	c := l.codes.find(func(c *code) bool { return c.secret == req.Secret && c.key != "" })
	if c != nil {
		l.codes.all = slices.DeleteFunc(l.codes.all, func(o *code) bool { return o == c }) // once
	}
	l.codes.mu.Unlock()
	if c == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	l.JSON(w, http.StatusOK, l.loggedIn(c.user, c.key))
}

// ---- how the app shows its lists ----

func (c *call) prefsKey() string {
	return clean(strings.ToLower(c.q.Get("client")), 60) + " " + clean(chi.URLParam(c.r, "id"), 100)
}

func (c *call) prefs() (any, error) {
	out := obj{"Id": chi.URLParam(c.r, "id"), "SortBy": "SortName", "RememberIndexing": false, "PrimaryImageHeight": 250, "PrimaryImageWidth": 250,
		"CustomPrefs": obj{}, "ScrollDirection": "Horizontal", "ShowBackdrop": true, "RememberSorting": false, "SortOrder": "Ascending",
		"ShowSidebar": false, "Client": c.q.Get("client")}
	var kept string
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT value FROM movies_prefs WHERE user_id = ? AND key = ?`, c.user.ID, c.prefsKey()).Scan(&kept)
	if err == nil {
		err = json.Unmarshal([]byte(kept), &out)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	return out, nil
}

func (c *call) prefsSave() (any, error) {
	b, err := io.ReadAll(io.LimitReader(c.r.Body, 64<<10+1))
	if err != nil {
		return nil, err
	}
	var x obj
	if len(b) > 64<<10 || json.Unmarshal(b, &x) != nil {
		return nil, refused(http.StatusBadRequest)
	}
	// Not more than any app needs: an app could fill the disk.
	var n int
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT count(*) FROM movies_prefs WHERE user_id = ? AND key != ?`, c.user.ID, c.prefsKey()).Scan(&n); err != nil {
		return nil, err
	}
	if n >= 500 {
		return nil, refused(http.StatusInsufficientStorage)
	}
	_, err = c.DB().ExecContext(c.r.Context(), `INSERT INTO movies_prefs(user_id, key, value) VALUES (?, ?, ?)
		ON CONFLICT (user_id, key) DO UPDATE SET value = excluded.value`, c.user.ID, c.prefsKey(), string(b))
	return nil, err
}

// ---- what isn't answered ----

// unknown counts what apps asked and this doesn't know, for whoever finds
// out why something doesn't work on their TV.
type unknown struct {
	mu   sync.Mutex
	asks map[string]int
}

var (
	anID     = regexp.MustCompile(`[0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12}`)
	aNumber  = regexp.MustCompile(`/\d+`)
	plainAsk = regexp.MustCompile(`^[a-z0-9/._{}-]{1,120}$`)
)

func (l *library) notKnown(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNotFound)
	// Only from someone who is logged in: strangers would fill it with theirs.
	if _, _, ok := l.App(w, r, "", sent(r)["Token"], nil); !ok {
		return
	}
	p := aNumber.ReplaceAllString(anID.ReplaceAllString(chi.RouteContext(r.Context()).RoutePath, "{id}"), "/{n}")
	if !plainAsk.MatchString(p) {
		return
	}
	l.unknown.mu.Lock()
	defer l.unknown.mu.Unlock()
	if l.unknown.asks == nil {
		l.unknown.asks = map[string]int{}
	}
	if k := r.Method + " " + p; l.unknown.asks[k] > 0 || len(l.unknown.asks) < 100 {
		l.unknown.asks[k]++
	}
}

func stamp(unix int64) string { return time.Unix(unix, 0).UTC().Format("2006-01-02T15:04:05.0000000Z") }

func list(items []obj, all, from int) obj {
	if items == nil {
		items = []obj{}
	}
	return obj{"Items": items, "TotalRecordCount": all, "StartIndex": from}
}

// background is for what must be kept even if the app hangs up.
func background(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
}
