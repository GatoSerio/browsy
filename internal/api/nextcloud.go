package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/net/webdav"
	"golang.org/x/sys/unix"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Nextcloud desktop client compatibility (phase 7, the "alternative to
// evaluate first"). The open-source Nextcloud desktop apps for Windows, macOS
// and Linux talk to a small, stable part of the Nextcloud server API:
//
//   - GET  /status.php                         server identification
//   - POST /index.php/login/v2 (+ poll, flow)  "Login flow v2": the app opens
//     a browser, the person logs in to Browsy and approves, the app receives
//     a new app password
//   - GET  /ocs/v{1,2}.php/cloud/capabilities  feature flags
//   - GET  /ocs/v{1,2}.php/cloud/user          who am I
//   - /remote.php/dav/files/<user>/...         WebDAV with oc:fileid,
//     oc:permissions and folder ETags that change when anything below them
//     changes (that is how the app finds changes)
//   - /remote.php/dav/uploads/<user>/...       chunked uploads of big files
//
// Everything else (notifications, end-to-end encryption) is
// left out, and the capabilities say so. Authentication is HTTP Basic with
// an app password, exactly as for the /dav network drive.

const (
	ncVersion   = "30.0.0"
	ncInstance  = "ocbrowsy" // suffix of oc:id, like Nextcloud's instance id
	ncUploadDir = "nc-uploads"
	ncNS        = "http://owncloud.org/ns"
)

func (s *Server) ncRoutes(r chi.Router) {
	r.Get("/status.php", s.ncStatus)
	for _, p := range []string{"/index.php/login/v2", "/login/v2"} {
		r.Post(p, s.ncFlowStart)
		r.Post(p+"/poll", s.ncFlowPoll)
		r.Get(p+"/flow/{token}", s.ncFlowPage)
	}
	for _, v := range []string{"v1", "v2"} {
		base := "/ocs/" + v + ".php"
		r.Get(base+"/cloud/capabilities", s.ncCapabilities)
		r.Get(base+"/cloud/user", s.ncUser)
		r.Get(base+"/cloud/users/{id}", s.ncUserDetails)
		// Anything else the apps ask for (notifications, activity, avatars
		// of the OCS API...) is not there: an OCS "not found" lets them skip
		// it, where the web app's page would be taken for an answer.
		r.HandleFunc(base+"/*", func(w http.ResponseWriter, r *http.Request) { ocs(w, r, http.StatusNotFound, []any{}) })
		r.Delete(base+"/core/apppassword", s.ncDeleteAppPassword)
		s.ncShareRoutes(r, base)
	}
	s.ncPreviewRoutes(r)
	for _, p := range []string{"/index.php/avatar/{user}/{size}", "/index.php/avatar/{user}/{size}/dark", "/avatar/{user}/{size}", "/avatar/{user}/{size}/dark"} {
		r.Get(p, s.ncAvatar)
	}
	r.HandleFunc("/index.php/*", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "not found", http.StatusNotFound) })
	r.Handle("/remote.php", http.HandlerFunc(s.ncRemote))
	r.Handle("/remote.php/*", http.HandlerFunc(s.ncRemote))
}

// ncOrigin is the server address as the client used it. The apps poll and
// sync at this address, so a wrong http:// leaves them waiting forever.
// HTTPS is detected from the connection or the proxy's X-Forwarded-Proto;
// some proxies don't send it (tailscale serve in TCP mode, for example), so
// BROWSY_BASE_URL's scheme is used for its host, and *.ts.net without a port
// is HTTPS (tailscale serve offers nothing else, and browsers force it).
func (s *Server) ncOrigin(r *http.Request) string {
	scheme := "http"
	host := strings.ToLower(r.Host)
	name, port := host, ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		name, port = h, p
	}
	switch {
	case requestIsHTTPS(r), strings.HasSuffix(name, ".ts.net") && (port == "" || port == "443"):
		scheme = "https"
	case s.Cfg.BaseURL != "":
		if u, err := url.Parse(s.Cfg.BaseURL); err == nil && strings.EqualFold(u.Host, r.Host) && u.Scheme == "https" {
			scheme = "https"
		}
	}
	return scheme + "://" + r.Host
}

func (s *Server) ncStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"installed": true, "maintenance": false, "needsDbUpgrade": false,
		"version": ncVersion + ".0", "versionstring": ncVersion, "edition": "",
		"productname": "Browsy", "extendedSupport": false,
	})
}

// ---- OCS ----

func ocs(w http.ResponseWriter, r *http.Request, status int, data any) {
	code, msg := 100, "OK"
	if strings.HasPrefix(r.URL.Path, "/ocs/v2.php") {
		code = 200
	}
	if status >= 400 {
		code, msg = 997, http.StatusText(status)
		if status == http.StatusNotFound {
			code = 998
		}
	}
	st := "ok"
	if status >= 400 {
		st = "failure"
	}
	writeJSON(w, status, map[string]any{"ocs": map[string]any{
		"meta": map[string]any{"status": st, "statuscode": code, "message": msg, "totalitems": "", "itemsperpage": ""},
		"data": data,
	}})
}

func (s *Server) ncAuth(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	u, ok := s.davUser(r)
	if !ok {
		if name, _, has := r.BasicAuth(); has {
			slog.Info("nextcloud app: login refused", "user", name, "method", r.Method, "path", r.URL.Path, "ip", clientIP(r))
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="Browsy", charset="UTF-8"`)
		if strings.HasPrefix(r.URL.Path, "/ocs/") {
			ocs(w, r, http.StatusUnauthorized, []any{})
		} else {
			davUnauthorized(w)
		}
		return nil, false
	}
	return u, true
}

func (s *Server) ncCapabilities(w http.ResponseWriter, r *http.Request) {
	maj, min, mic := 30, 0, 0
	// Signed in, the sharing part follows the person's limits (limits.go),
	// so the apps ask for a link password or an expiry up front, and hide
	// what they may not do.
	lim := Effective{SharePeople: true, ShareLinks: true}
	if _, _, has := r.BasicAuth(); has {
		if u, ok := s.davUser(r); ok {
			lim = s.limitsFor(r.Context(), u.ID)
		}
	}
	expire := map[string]any{"enabled": true, "enforced": false}
	if lim.LinkMaxDays > 0 {
		expire = map[string]any{"enabled": true, "enforced": true, "days": lim.LinkMaxDays}
	}
	ocs(w, r, http.StatusOK, map[string]any{
		"version": map[string]any{"major": maj, "minor": min, "micro": mic, "string": ncVersion, "edition": "", "extendedSupport": false},
		"capabilities": map[string]any{
			"core":  map[string]any{"pollinterval": 60, "webdav-root": "remote.php/webdav"},
			"dav":   map[string]any{"chunking": "1.0"},
			"files": map[string]any{"bigfilechunking": true, "undelete": true, "versioning": true, "blacklisted_files": []string{".htaccess"}},
			// Share links, and sharing with people and groups; not by e-mail or with other servers.
			"files_sharing": map[string]any{
				"api_enabled": lim.SharePeople || lim.ShareLinks, "resharing": false, "group_sharing": lim.SharePeople, "default_permissions": 1,
				"public": map[string]any{
					"enabled": lim.ShareLinks, "upload": false, "upload_files_drop": false, "multiple_links": true, "send_mail": false,
					"password":    map[string]any{"enforced": lim.LinkPassword, "askForOptionalPassword": false},
					"expire_date": expire,
				},
				"user":        map[string]any{"send_mail": false, "expire_date": map[string]any{"enabled": false}},
				"group":       map[string]any{"enabled": lim.SharePeople},
				"federation":  map[string]any{"outgoing": false, "incoming": false},
				"sharebymail": map[string]any{"enabled": false},
			},
		},
	})
}

func (s *Server) ncUser(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ncAuth(w, r)
	if !ok {
		return
	}
	slog.Info("nextcloud app: signed in", "user", u.Username, "client", clientName(r.UserAgent()), "ip", clientIP(r))
	ocs(w, r, http.StatusOK, s.ncUserData(u))
}

// ncUserDetails answers /cloud/users/<id> (the app's profile and the space
// shown in its menu), for the signed-in user only.
func (s *Server) ncUserDetails(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ncAuth(w, r)
	if !ok {
		return
	}
	if !strings.EqualFold(chi.URLParam(r, "id"), u.Username) {
		ocs(w, r, http.StatusNotFound, []any{})
		return
	}
	ocs(w, r, http.StatusOK, s.ncUserData(u))
}

func (s *Server) ncUserData(u *auth.User) map[string]any {
	groups := []string{}
	if u.Role == "admin" {
		groups = append(groups, "admin")
	}
	return map[string]any{
		"id": u.Username, "display-name": u.Username, "displayname": u.Username, "email": "", "enabled": true,
		"phone": "", "address": "", "website": "", "twitter": "", "groups": groups, "subadmin": []string{},
		"language": "", "locale": "", "backend": "Browsy",
		"quota": s.ncQuota(u),
	}
}

// ncQuota reports what the person's own files use, and their space limit,
// or without one the free space of the disk with their home folder (where
// the apps' uploads go by default).
func (s *Server) ncQuota(u *auth.User) map[string]any {
	q := map[string]any{"free": -3, "used": 0, "total": -3, "relative": 0, "quota": -3}
	hd, hp, ok := s.home(u)
	if !ok || !s.homeReady(u) {
		return q
	}
	f := &davFS{s: s, u: u}
	free, used, ok := f.spaceAt(context.Background(), hd, hp)
	if !ok || free+used <= 0 {
		return q
	}
	if l := s.limitsFor(context.Background(), u.ID).Quota; l > 0 {
		q["quota"] = l
	}
	total := free + used
	q["free"], q["used"], q["total"] = free, used, total
	q["relative"] = float64(int64(float64(used)*10000/float64(total))) / 100
	return q
}

// ncDeleteAppPassword is called by the app when the account is removed from
// it: the app password it used is revoked.
func (s *Server) ncDeleteAppPassword(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ncAuth(w, r)
	if !ok {
		return
	}
	_, pw, _ := r.BasicAuth()
	s.DB.ExecContext(r.Context(), `DELETE FROM app_passwords WHERE user_id = ? AND hash = ?`,
		u.ID, hashAppPassword(strings.ToLower(strings.TrimSpace(pw))))
	r = r.WithContext(context.WithValue(r.Context(), userKey, u))
	s.audit(r, "app_password_revoked", "", "", map[string]string{"by": "desktop app"})
	ocs(w, r, http.StatusOK, []any{})
}

// ---- login flow v2 ----

type ncFlow struct {
	login, poll   string
	origin        string
	client, ip    string
	home          bool   // started from the home network
	key           string // slotKey, for the per-network cap
	wide          string // wideKey, for choosing which makes room
	created       time.Time
	viewedBy      int64  // who opened its approval page (protects it from being pushed out)
	user, appPass string // set once approved
}

type ncFlows struct {
	mu      sync.Mutex
	byLogin map[string]*ncFlow
	starts  *auth.Throttle // logins started per slotKey, a minute
	wides   *auth.Throttle // logins started per wideKey, in wideStartWindow
}

const (
	ncFlowTTL  = 20 * time.Minute
	maxNCFlows = 200 // pending app logins, in all
)

func randomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// prune drops expired flows; the caller holds mu.
func (f *ncFlows) prune() {
	if f.byLogin == nil {
		f.byLogin = map[string]*ncFlow{}
	}
	for k, v := range f.byLogin {
		if time.Since(v.created) > ncFlowTTL {
			delete(f.byLogin, k)
		}
	}
}

func (f *ncFlows) get(login string) *ncFlow {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prune()
	return f.byLogin[login]
}

// clientName makes a device name from the app's User-Agent, e.g.
// "Mozilla/5.0 (Windows) mirall/3.14.1 (Nextcloud, windows-10.0…)".
func clientName(ua string) string {
	name := "Nextcloud app"
	if strings.Contains(ua, "mirall") {
		name = "Nextcloud desktop"
	} else if strings.Contains(ua, "Android") {
		name = "Nextcloud Android"
	} else if strings.Contains(ua, "iOS") {
		name = "Nextcloud iOS"
	}
	if i := strings.Index(ua, "("); i >= 0 {
		if j := strings.Index(ua[i:], ")"); j > 1 {
			if osName := strings.TrimSpace(ua[i+1 : i+j]); osName != "" && len(osName) < 30 {
				name += " (" + osName + ")"
			}
		}
	}
	return name
}

func (s *Server) ncFlowStart(w http.ResponseWriter, r *http.Request) {
	fl := &s.ncFlows
	fl.mu.Lock()
	fl.prune()
	// Starting needs no login: cap pending logins per network (an IPv4
	// /24 or IPv6 /48, which one person may hold whole), how many a network
	// may start a minute, and how many in all. When all are taken, one
	// waiting login makes room (pickEvictee): the oldest of the wider
	// network (IPv4 /16, IPv6 /40) holding the most, and none started in the
	// last slotGrace unless its network holds clearly more than the
	// newcomer's; one that someone has opened to approve is never pushed
	// out. With nothing that may go, the newcomer gets 429.
	key, wide := slotKey(r), wideKey(r)
	if fl.starts == nil {
		fl.starts, fl.wides = newStartLimit(), newWideStartLimit()
	}
	mine := 0
	var waiting []slotEntry
	for _, f := range fl.byLogin {
		if f.key == key {
			mine++
		}
		if f.appPass == "" && f.viewedBy == 0 {
			waiting = append(waiting, slotEntry{id: f.login, key: f.key, wide: f.wide, created: f.created})
		}
	}
	full := len(fl.byLogin) >= maxNCFlows
	victim := ""
	if full && mine < 5 {
		victim = pickEvictee(waiting, key, wide, time.Now())
	}
	if mine >= 5 || (full && victim == "") || !allowStart(fl.starts, key) || (!fromHome(r) && !allowStart(fl.wides, wide)) {
		fl.mu.Unlock()
		slog.Info("nextcloud login: refused, too many pending logins", "ip", clientIP(r), "from this network", mine)
		http.Error(w, "too many pending logins, try again later", http.StatusTooManyRequests)
		return
	}
	if full {
		delete(fl.byLogin, victim)
	}
	f := &ncFlow{login: randomToken(24), poll: randomToken(32), origin: s.ncOrigin(r),
		client: clientName(r.UserAgent()), ip: clientIP(r), home: fromHome(r), key: key, wide: wide, created: time.Now()}
	fl.byLogin[f.login] = f
	fl.mu.Unlock()
	// The login steps are logged so a stuck app can be followed in docker logs.
	slog.Info("nextcloud login: started", "client", f.client, "ip", f.ip, "address", f.origin)
	writeJSON(w, http.StatusOK, map[string]any{
		"poll":  map[string]string{"token": f.poll, "endpoint": f.origin + "/index.php/login/v2/poll"},
		"login": f.origin + "/index.php/login/v2/flow/" + f.login,
	})
}

func (s *Server) ncFlowPoll(w http.ResponseWriter, r *http.Request) {
	tok := r.FormValue("token")
	fl := &s.ncFlows
	fl.mu.Lock()
	fl.prune()
	var found *ncFlow
	for _, f := range fl.byLogin {
		if tok != "" && f.poll == tok {
			found = f
		}
	}
	if found == nil || found.appPass == "" {
		fl.mu.Unlock()
		state := "waiting for approval"
		if found == nil {
			state = "unknown or expired token"
		}
		slog.Info("nextcloud login: poll", "result", state, "ip", clientIP(r))
		writeJSON(w, http.StatusNotFound, []any{})
		return
	}
	delete(fl.byLogin, found.login) // the password is handed out once
	fl.mu.Unlock()
	slog.Info("nextcloud login: poll", "result", "password collected by the app", "user", found.user, "ip", clientIP(r))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"server": found.origin, "loginName": found.user, "appPassword": found.appPass})
}

// maxViewedFlows is how many waiting app logins one person can keep from
// being pushed out by opening them.
const maxViewedFlows = 3

// ncFlowPage sends the browser to the web app's approval page.
func (s *Server) ncFlowPage(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/connect/"+url.PathEscape(chi.URLParam(r, "token")), http.StatusFound)
}

// GET /api/client-login/{token}: what is asking for access.
func (s *Server) clientLoginInfo(w http.ResponseWriter, r *http.Request) {
	fl := &s.ncFlows
	fl.mu.Lock()
	fl.prune()
	f := fl.byLogin[chi.URLParam(r, "token")]
	if f != nil && f.viewedBy == 0 {
		// Someone is approving it: not pushed out for others. Only a few
		// per person, or one account could open enough to hold every slot.
		u := userFrom(r)
		n := 0
		for _, o := range fl.byLogin {
			if o.viewedBy == u.ID && o.appPass == "" {
				n++
			}
		}
		if n < maxViewedFlows {
			f.viewedBy = u.ID
		}
	}
	fl.mu.Unlock()
	if f == nil {
		fail(w, http.StatusNotFound, "this login request expired or was already used; start again in the app")
		return
	}
	// Anyone can start a login and send the link to someone: the page warns
	// when it came from another address than the person approving, or from
	// outside. The server shown is the configured one when there is one,
	// not the Host the starter sent.
	server := s.Cfg.ShareURL
	if server == "" {
		server = f.origin
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"client": f.client, "ip": f.ip, "outside": !f.home, "created": f.created.UTC(), "server": server,
		"sameAddress": f.ip == clientIP(r), "yourIp": clientIP(r),
	})
}

// POST /api/client-login/{token}: approve; makes an app password for the app.
func (s *Server) clientLoginGrant(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if !readJSON(w, r, &req) || !s.requireConfirmed(w, r) || !requireApps(w, r) {
		return
	}
	u := userFrom(r)
	fl := &s.ncFlows
	fl.mu.Lock()
	fl.prune()
	f := fl.byLogin[chi.URLParam(r, "token")]
	if f == nil || f.appPass != "" {
		fl.mu.Unlock()
		fail(w, http.StatusNotFound, "this login request expired or was already used; start again in the app")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = f.client
	}
	if len(name) > 60 {
		name = name[:60]
	}
	pw := newAppPassword()
	if _, err := s.DB.ExecContext(r.Context(), `INSERT INTO app_passwords(user_id, name, hash, created_at) VALUES (?,?,?,?)`,
		u.ID, name, hashAppPassword(pw), time.Now().Unix()); err != nil {
		fl.mu.Unlock()
		failErr(w, err)
		return
	}
	f.user, f.appPass = u.Username, pw
	android := strings.HasPrefix(f.client, "Nextcloud Android")
	origin := f.origin
	fl.mu.Unlock()
	s.audit(r, "app_password_created", "", "", map[string]string{"name": name, "via": "desktop app login", "ip": f.ip})
	slog.Info("nextcloud login: approved", "user", u.Username, "device", name)
	out := map[string]any{"ok": true}
	if android {
		out["appLink"] = ncAndroidLink(origin, u.Username, pw)
	}
	writeJSON(w, http.StatusOK, out)
}

// ncAndroidLink is the Android app's own login address. The app opens the
// approval page in a Chrome popup that a page can't close by itself, but
// going to this address closes it (the app then collects the password by
// polling as usual); in a normal browser tab it opens the app and hands it
// the login directly. Same format as Nextcloud's own (login flow v1).
func ncAndroidLink(server, user, pw string) string {
	return "nc://login/server:" + url.QueryEscape(server) + "&user:" + url.QueryEscape(user) + "&password:" + url.QueryEscape(pw)
}

// DELETE /api/client-login/{token}: refuse.
func (s *Server) clientLoginDeny(w http.ResponseWriter, r *http.Request) {
	fl := &s.ncFlows
	fl.mu.Lock()
	fl.prune()
	delete(fl.byLogin, chi.URLParam(r, "token"))
	fl.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- /remote.php ----

func (s *Server) ncRemote(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ncAuth(w, r)
	if !ok {
		return
	}
	p := r.URL.Path
	if r.Method == "SEARCH" {
		s.ncSearch(w, r, u)
		return
	}
	if r.Method == "REPORT" {
		s.ncReport(w, r, u) // favorites (ncfavorites.go)
		return
	}
	userPart := func(prefix string) (string, bool) {
		rest := strings.TrimPrefix(p, prefix)
		name, _, _ := strings.Cut(rest, "/")
		if !strings.EqualFold(name, u.Username) {
			http.Error(w, "this is not your folder", http.StatusForbidden)
			return "", false
		}
		return prefix + name, true
	}
	switch {
	case p == "/remote.php/webdav" || strings.HasPrefix(p, "/remote.php/webdav/"):
		s.serveDAV(w, r, u, "/remote.php/webdav", true)
	case strings.HasPrefix(p, "/remote.php/dav/files/"):
		if prefix, ok := userPart("/remote.php/dav/files/"); ok {
			s.serveDAV(w, r, u, prefix, true)
		}
	case strings.HasPrefix(p, "/remote.php/dav/versions/"):
		if prefix, ok := userPart("/remote.php/dav/versions/"); ok {
			s.ncVersions(w, r, u, prefix)
		}
	case strings.HasPrefix(p, "/remote.php/dav/trashbin/"):
		if prefix, ok := userPart("/remote.php/dav/trashbin/"); ok {
			s.ncTrash(w, r, u, prefix)
		}
	case strings.HasPrefix(p, "/remote.php/dav/uploads/"):
		if prefix, ok := userPart("/remote.php/dav/uploads/"); ok {
			s.ncUploads(w, r, u, prefix)
		}
	default:
		http.Error(w, "not found", http.StatusNotFound)
	}
}

// ---- WebDAV additions ----

// ncID is the oc:id form of a file ID, also sent as OC-FileId.
func ncID(id int64) string { return fmt.Sprintf("%08d%s", id, ncInstance) }

// Synthetic IDs for folders that aren't index rows: the disks themselves
// and the top level. They can't collide with index IDs in practice.
const ncSyntheticBase = int64(1) << 50

func (s *Server) diskFileID(disk string) int64 {
	var id int64
	s.DB.QueryRow(`SELECT id FROM disks WHERE name = ?`, disk).Scan(&id)
	if id == 0 {
		h := fnv.New32a()
		h.Write([]byte(disk))
		id = int64(h.Sum32()) + 1<<33
	}
	return ncSyntheticBase + id
}

// ncFileID returns an entry's index ID, indexing its folder first if needed.
func (f *davFS) ncFileID(ctx context.Context, disk, rel string) int64 {
	if rel == "" {
		return f.s.diskFileID(disk)
	}
	if e, err := f.s.Index.Lookup(ctx, 0, disk, rel); err == nil {
		return e.ID
	}
	f.s.Index.RefreshDir(ctx, disk, parentDir(rel))
	if e, err := f.s.Index.Lookup(ctx, 0, disk, rel); err == nil {
		return e.ID
	}
	return 0
}

// shareTypes: how the user shared this item (the apps show a "shared"
// mark): 3 by link, 0 with a person, 1 with a group. Loaded once per request.
func (f *davFS) shareTypes(ctx context.Context, disk, rel string) []int {
	if f.shared == nil {
		f.shared = map[string][]int{}
		add := func(k string, t int) {
			for _, x := range f.shared[k] {
				if x == t {
					return
				}
			}
			f.shared[k] = append(f.shared[k], t)
		}
		rows, err := f.s.DB.QueryContext(ctx, `SELECT disk, path FROM shares
			WHERE user_id = ? AND revoked = 0 AND module = '' AND (expires_at IS NULL OR expires_at > ?)`, f.u.ID, time.Now().Unix())
		if err == nil {
			for rows.Next() {
				var d, p string
				if rows.Scan(&d, &p) == nil {
					add(d+"/"+p, ncShareLink)
				}
			}
			rows.Close()
		}
		rows, err = f.s.DB.QueryContext(ctx, `SELECT disk, path, group_id IS NOT NULL FROM grants WHERE shared_by = ?`, f.u.ID)
		if err == nil {
			for rows.Next() {
				var d, p string
				var group bool
				if rows.Scan(&d, &p, &group) == nil {
					t := 0
					if group {
						t = 1
					}
					add(d+"/"+p, t)
				}
			}
			rows.Close()
		}
	}
	return f.shared[disk+"/"+rel]
}

func (f *davFS) isFavorite(ctx context.Context, disk, rel string) bool {
	if f.favs == nil {
		f.favs = f.s.favoritePaths(ctx, f.u)
	}
	return f.favs[disk+"/"+rel]
}

func ncProp(space, local, value string) webdav.Property {
	var b strings.Builder
	xml.EscapeText(&b, []byte(value))
	return webdav.Property{XMLName: xml.Name{Space: space, Local: local}, InnerXML: []byte(b.String())}
}

// ncPermissions: G read, W write file, C create file, K create folder,
// D delete, N rename, V move (Nextcloud's letters).
func ncPermissions(access Access, isDir, diskRoot bool) string {
	switch {
	case access < Write:
		return "G"
	case diskRoot:
		return "GCK"
	case isDir:
		return "GDNVCK"
	default:
		return "GDNVW"
	}
}

func (f *davFS) ncProps(ctx context.Context, disk, rel string, fi fs.FileInfo) map[xml.Name]webdav.Property {
	access := f.s.accessAt(f.u, disk, rel)
	out := map[xml.Name]webdav.Property{}
	add := func(p webdav.Property) { out[p.XMLName] = p }
	id := f.ncFileID(ctx, disk, rel)
	if id > 0 {
		add(ncProp(ncNS, "id", ncID(id)))
		add(ncProp(ncNS, "fileid", strconv.FormatInt(id, 10)))
	}
	perm := ncPermissions(access, fi.IsDir(), rel == "")
	if access >= Read && f.s.treeAccess(f.u, disk, rel) >= Read {
		// Not for what was only shared with them: they can't share it on.
		if l := f.s.limitsFor(ctx, f.u.ID); (l.ShareLinks || l.SharePeople) && f.s.canMakeLinks(f.u, disk, rel) == "" {
			perm = "R" + perm // may share it
		}
	}
	add(ncProp(ncNS, "permissions", perm))
	fav := "0"
	if f.isFavorite(ctx, disk, rel) {
		fav = "1"
	}
	add(ncProp(ncNS, "favorite", fav))
	var st strings.Builder
	for _, t := range f.shareTypes(ctx, disk, rel) {
		fmt.Fprintf(&st, `<share-type xmlns="%s">%d</share-type>`, ncNS, t)
	}
	add(webdav.Property{XMLName: xml.Name{Space: ncNS, Local: "share-types"}, InnerXML: []byte(st.String())})
	for n, v := range ncNextcloudProps(f.s.Thumbs, fi.Name(), fi.IsDir()) {
		out[n] = webdav.Property{XMLName: n, InnerXML: []byte(v)}
	}
	if fi.IsDir() {
		// Changes whenever anything below changes, and when this folder
		// is replaced by another one (new ID) or access changes.
		// Grants are in it too: the app re-lists a folder only when its ETag changes.
		etag := fmt.Sprintf(`"%x-%x-%d-%x"`, id, f.s.Index.TreeSeq(ctx, disk, rel), access, f.s.permsFor(f.u).Fingerprint(disk, rel))
		add(ncProp("DAV:", "getetag", etag))
		if free, used, ok := f.spaceAt(ctx, disk, rel); ok {
			add(ncProp("DAV:", "quota-available-bytes", strconv.FormatInt(free, 10)))
			add(ncProp("DAV:", "quota-used-bytes", strconv.FormatInt(used, 10)))
		}
	} else {
		add(ncProp(ncNS, "size", strconv.FormatInt(fi.Size(), 10)))
	}
	return out
}

// spaceAt is the free and used space the apps are told about at disk/rel.
// In a home folder, used is what its owner's files take (as on the Account
// page, limit or not) and free is what is left under their limit, if they
// have one, and on the disk. Elsewhere both are the disk's.
func (f *davFS) spaceAt(ctx context.Context, disk, rel string) (free, used int64, ok bool) {
	name, uid, home := f.s.homeOwner(ctx, disk, rel)
	if !home {
		return f.diskSpace(disk)
	}
	used, _ = f.s.homeShown(ctx, name) // never waits for a measure: the apps ask on every listing
	dfree, _, dok := f.diskSpace(disk)
	limit := f.s.limitsFor(ctx, uid).Quota
	switch {
	case limit > 0 && dok:
		return max(0, min(limit-used, dfree)), used, true
	case limit > 0:
		return max(0, limit-used), used, true
	case dok:
		return dfree, used, true
	}
	return 0, 0, false
}

func (f *davFS) diskSpace(disk string) (free, used int64, ok bool) {
	var st unix.Statfs_t
	if unix.Statfs(disks.Dir(f.s.Cfg.DisksRoot, disk), &st) != nil {
		return 0, 0, false
	}
	bs := int64(st.Bsize)
	return int64(st.Bavail) * bs, int64(st.Blocks-st.Bfree) * bs, true
}

// rootProps describes the top level (the list of disks).
func (f *davFS) rootProps(ctx context.Context) map[xml.Name]webdav.Property {
	h := fnv.New64a()
	for _, name := range f.s.topDiskNames(f.u) {
		fmt.Fprintf(h, "%s|%d|%d|%d|%x\n", name, f.s.diskFileID(name), f.s.Index.TreeSeq(ctx, name, ""), f.s.accessTo(f.u, name), f.s.permsFor(f.u).Fingerprint(name, ""))
	}
	for _, m := range f.s.mounts(f.u) {
		if !m.Hidden {
			fmt.Fprintf(h, "m|%s|%s|%s|%d|%d\n", m.Name, m.Disk, m.Path, m.Access, f.s.Index.TreeSeq(ctx, m.Disk, m.Path))
		}
	}
	// With a home folder the top level also shows it, and new folders and
	// files made there go into it (ncalias.go).
	perm := "G"
	if hd, hp, ok := f.s.home(f.u); ok && f.s.homeReady(f.u) {
		perm = "GCK"
		fmt.Fprintf(h, "home|%d\n", f.s.Index.TreeSeq(ctx, hd, hp))
	}
	out := map[xml.Name]webdav.Property{}
	for _, p := range []webdav.Property{
		ncProp(ncNS, "id", ncID(ncSyntheticBase)),
		ncProp(ncNS, "fileid", strconv.FormatInt(ncSyntheticBase, 10)),
		ncProp(ncNS, "permissions", perm),
		ncProp("DAV:", "getetag", fmt.Sprintf(`"r-%x"`, h.Sum64())),
	} {
		out[p.XMLName] = p
	}
	// New files at the top go into their home folder: its space is theirs.
	if hd, hp, ok := f.s.home(f.u); ok && f.s.homeReady(f.u) {
		if free, used, ok := f.spaceAt(ctx, hd, hp); ok {
			for _, p := range []webdav.Property{
				ncProp("DAV:", "quota-available-bytes", strconv.FormatInt(free, 10)),
				ncProp("DAV:", "quota-used-bytes", strconv.FormatInt(used, 10)),
			} {
				out[p.XMLName] = p
			}
		}
	}
	return out
}

func forbidPatch(patches []webdav.Proppatch) []webdav.Propstat {
	ps := webdav.Propstat{Status: http.StatusForbidden}
	for _, p := range patches {
		for _, pr := range p.Props {
			ps.Props = append(ps.Props, webdav.Property{XMLName: pr.XMLName})
		}
	}
	return []webdav.Propstat{ps}
}

func (d *davFile) DeadProps() (map[xml.Name]webdav.Property, error) {
	if d.fs == nil || !d.fs.nc {
		return nil, nil
	}
	fi, err := d.File.Stat()
	if err != nil {
		return nil, err
	}
	props := d.fs.ncProps(context.Background(), d.disk, d.rel, fi)
	if m := d.mount; m != nil {
		// A shared folder at the top: the apps mark it shared (S) and may
		// rename it or take it off the top level (N, D) for this person.
		n := ncProp(ncNS, "permissions", "")
		perm := "S" + strings.TrimPrefix(string(props[n.XMLName].InnerXML), "R")
		if !strings.Contains(perm, "D") {
			perm = strings.Replace(perm, "G", "GDNV", 1)
		}
		props[n.XMLName] = ncProp(ncNS, "permissions", perm)
		owner := m.Owner
		if m.SharedBy != "" {
			owner = m.SharedBy
		}
		if owner != "" {
			for _, p := range []webdav.Property{ncProp(ncNS, "owner-id", owner), ncProp(ncNS, "owner-display-name", owner)} {
				props[p.XMLName] = p
			}
		}
	}
	return props, nil
}

func (d *davFile) Patch(p []webdav.Proppatch) ([]webdav.Propstat, error) { return forbidPatch(p), nil }

func (d *rootDir) DeadProps() (map[xml.Name]webdav.Property, error) {
	if d.fs == nil || !d.fs.nc {
		return nil, nil
	}
	return d.fs.rootProps(context.Background()), nil
}

func (d *rootDir) Patch(p []webdav.Proppatch) ([]webdav.Propstat, error) { return forbidPatch(p), nil }

// ncHeaders adds headers just before the status line goes out.
type ncHeaders struct {
	http.ResponseWriter
	before func(code int)
	done   bool
}

func (h *ncHeaders) WriteHeader(code int) {
	if !h.done {
		h.done = true
		h.before(code)
	}
	h.ResponseWriter.WriteHeader(code)
}

func (h *ncHeaders) Write(b []byte) (int, error) {
	if !h.done {
		h.WriteHeader(http.StatusOK)
	}
	return h.ResponseWriter.Write(b)
}

func (h *ncHeaders) Flush() {
	if f, ok := h.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// parseOCMtime reads X-OC-MTime (unix seconds, possibly fractional).
func parseOCMtime(v string) (time.Time, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || f <= 0 {
		return time.Time{}, false
	}
	sec := int64(f)
	return time.Unix(sec, int64((f-float64(sec))*1e9)), true
}

// ncPrepare does the Nextcloud-specific work around a WebDAV request.
func (s *Server) ncPrepare(w http.ResponseWriter, r *http.Request, fsys *davFS, prefix, src string) (*http.Request, http.ResponseWriter, bool) {
	ctx := r.Context()
	disk, rel := splitDav(src)
	switch r.Method {
	case "PROPFIND":
		// Answer from an up-to-date index: IDs for every entry, and folder
		// ETags that include changes made a moment ago.
		if disk != "" && s.accessAt(fsys.u, disk, rel) >= Read && !fsx.IsInternal(rel) {
			if strings.TrimSpace(r.Header.Get("Depth")) != "0" {
				s.Index.RefreshDir(ctx, disk, rel)
			}
		}
		s.Index.CatchUpTree(ctx)
		return r, w, true

	case "PUT":
		_, _, abs, err := fsys.resolve(src, Write, true)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return nil, nil, false
		}
		var info fs.FileInfo
		if fi, err := os.Stat(abs); err == nil {
			info = fi
		}
		if im := r.Header.Get("If-Match"); im != "" && !etagMatches(im, info) {
			if info != nil && !info.IsDir() {
				w.Header().Set("ETag", strongETag(info))
			}
			http.Error(w, "the file changed on the server", http.StatusPreconditionFailed)
			return nil, nil, false
		}
		mtime, hasMtime := parseOCMtime(r.Header.Get("X-OC-MTime"))
		if hasMtime {
			r = r.WithContext(context.WithValue(ctx, davMtimeKey, mtime))
		}
		out := &ncHeaders{ResponseWriter: w, before: func(code int) {
			if code >= 300 {
				return
			}
			if id := fsys.ncFileID(context.WithoutCancel(ctx), disk, rel); id > 0 {
				w.Header().Set("OC-FileId", ncID(id))
			}
			if et := w.Header().Get("ETag"); et != "" {
				w.Header().Set("OC-ETag", et)
			}
			if hasMtime {
				w.Header().Set("X-OC-MTime", "accepted")
			}
		}}
		return r, out, true

	case "MKCOL", "MOVE", "COPY":
		target := src
		if r.Method != "MKCOL" {
			if d, err := url.Parse(r.Header.Get("Destination")); err == nil {
				target = s.ncAlias(fsys.u, davTarget(prefix, d.Path))
			}
		}
		tdisk, trel := splitDav(target)
		out := &ncHeaders{ResponseWriter: w, before: func(code int) {
			if code >= 300 || tdisk == "" {
				return
			}
			if id := fsys.ncFileID(context.WithoutCancel(ctx), tdisk, trel); id > 0 {
				w.Header().Set("OC-FileId", ncID(id))
			}
		}}
		return r, out, true
	}
	return r, w, true
}

// ---- chunked uploads ----
//
// MKCOL  uploads/<user>/<id>            start (Destination: the final file)
// PUT    uploads/<user>/<id>/<n>        one chunk
// PROPFIND uploads/<user>/<id>          chunks received so far (resume)
// MOVE   uploads/<user>/<id>/.file      assemble into the Destination
// DELETE uploads/<user>/<id>            abort
//
// Chunks are kept on the destination disk when the client says where the
// file goes (chunking v2), otherwise in the data folder. The data folder is
// on the system disk: each user may stage only so much there, and only
// users who can write somewhere may stage at all.

var ncNameRe = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]{0,99}$`)

const (
	// Staged in the data folder (no Destination), per user.
	ncDataStageMax = 4 << 30
	// Room always left free on the disk chunks are written to.
	ncStageReserve = 512 << 20
)

// ncDataStaged is how much a user has staged in the data folder, chunks
// being written included.
func (s *Server) ncDataStaged(u *auth.User) int64 {
	var n int64
	des, _ := os.ReadDir(s.ncStageBase())
	pre := fmt.Sprintf("%d-", u.ID)
	for _, de := range des {
		if !de.IsDir() || !strings.HasPrefix(de.Name(), pre) {
			continue
		}
		n += s.ncStaged(filepath.Join(s.ncStageBase(), de.Name()))
	}
	return n
}

func (s *Server) ncStageBase() string { return filepath.Join(s.Cfg.DataDir, ncUploadDir) }

// ncStage returns the folder holding an upload's chunks ("" if none).
func (s *Server) ncStage(u *auth.User, id string) string {
	key := fmt.Sprintf("%d-%s", u.ID, id)
	if b, err := os.ReadFile(filepath.Join(s.ncStageBase(), key+".where")); err == nil {
		return strings.TrimSpace(string(b))
	}
	d := filepath.Join(s.ncStageBase(), key)
	if fi, err := os.Stat(d); err == nil && fi.IsDir() {
		return d
	}
	return ""
}

// ncSweep removes uploads with no new chunk for uploadIdle.
func (s *Server) ncSweep() {
	base := s.ncStageBase()
	des, _ := os.ReadDir(base)
	idle := func(p string) bool {
		fi, err := os.Stat(p)
		return err != nil || time.Since(fi.ModTime()) >= uploadIdle
	}
	for _, de := range des {
		p := filepath.Join(base, de.Name())
		if !idle(p) {
			continue
		}
		if strings.HasSuffix(de.Name(), ".where") {
			if b, err := os.ReadFile(p); err == nil {
				d := strings.TrimSpace(string(b))
				// The chunks arrive in the staging folder, not here.
				if !idle(d) {
					continue
				}
				if strings.Contains(d, fsx.TmpDir) {
					os.RemoveAll(d)
				}
			}
		}
		os.RemoveAll(p)
	}
}

// ncDestination resolves a Destination header to disk, path and file.
func (s *Server) ncDestination(r *http.Request, fsys *davFS) (disk, rel, root, abs string, err error) {
	d, err := url.Parse(r.Header.Get("Destination"))
	if err != nil || d.Path == "" {
		return "", "", "", "", os.ErrInvalid
	}
	prefix := "/remote.php/dav/files/" + fsys.u.Username
	p := d.Path
	if !strings.HasPrefix(strings.ToLower(p), strings.ToLower(prefix)+"/") {
		return "", "", "", "", os.ErrInvalid
	}
	name := s.ncAlias(fsys.u, davTarget(p[:len(prefix)], p))
	disk, rel = splitDav(name)
	if disk == "" || rel == "" {
		return "", "", "", "", os.ErrPermission
	}
	_, root, abs, err = fsys.resolve(name, Write, true)
	return disk, rel, root, abs, err
}

func (s *Server) ncUploads(w http.ResponseWriter, r *http.Request, u *auth.User, prefix string) {
	w, r = s.throttle(w, r, u)
	r = r.WithContext(context.WithValue(r.Context(), userKey, u))
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, prefix), "/")
	id, chunk, _ := strings.Cut(rest, "/")
	if !ncNameRe.MatchString(id) || (chunk != "" && chunk != ".file" && !ncNameRe.MatchString(chunk)) || strings.Contains(chunk, "/") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	fsys := &davFS{s: s, u: u, nc: true}
	stage := s.ncStage(u, id)
	switch {
	case r.Method == "MKCOL" && chunk == "":
		if stage != "" {
			http.Error(w, "already exists", http.StatusMethodNotAllowed)
			return
		}
		s.ncSweep()
		if s.ncOpenUploads(u) >= maxOpenUploads {
			http.Error(w, "too many unfinished uploads: finish or cancel some first", http.StatusTooManyRequests)
			return
		}
		key := fmt.Sprintf("%d-%s", u.ID, id)
		if err := os.MkdirAll(s.ncStageBase(), 0o700); err != nil {
			failErr(w, err)
			return
		}
		stage = filepath.Join(s.ncStageBase(), key)
		dDisk, dRel, root, _, err := s.ncDestination(r, fsys)
		var total int64
		if tl := r.Header.Get("OC-Total-Length"); tl != "" {
			n, perr := strconv.ParseInt(tl, 10, 64)
			if perr != nil || n < 0 {
				http.Error(w, "bad OC-Total-Length", http.StatusBadRequest)
				return
			}
			total = n
		}
		if err == nil && total > 0 {
			// The declared size counts as used from now on (ncStagedIn).
			if qerr := s.checkWrite(r.Context(), u, dDisk, dRel, total); qerr != nil {
				http.Error(w, qerr.Error(), limitStatus(qerr))
				return
			}
		}
		switch {
		case err == nil:
			// Keep the chunks on the destination disk: big files then never
			// fill the NUC's own disk, and assembling them is a local copy.
			stage = filepath.Join(root, fsx.TmpDir, "nc-"+key)
			if err := os.WriteFile(filepath.Join(s.ncStageBase(), key+".where"), []byte(stage), 0o600); err != nil {
				failErr(w, err)
				return
			}
		case r.Header.Get("Destination") != "" && s.accessDenied(err):
			http.Error(w, "you can't write there", http.StatusForbidden)
			return
		case r.Header.Get("Destination") != "":
			http.Error(w, "the destination folder does not exist", http.StatusConflict)
			return
		case !s.permsFor(u).WritesSomewhere():
			http.Error(w, "you have read-only access", http.StatusForbidden)
			return
		}
		if err := os.MkdirAll(stage, 0o700); err != nil {
			failErr(w, err)
			return
		}
		if err == nil {
			if err := writeNCDest(stage, ncDest{Disk: dDisk, Rel: dRel, Total: total}); err != nil {
				failErr(w, err)
				return
			}
		}
		w.WriteHeader(http.StatusCreated)

	case stage == "":
		http.Error(w, "no such upload", http.StatusNotFound)

	case r.Method == "PUT" && chunk != "" && chunk != ".file":
		// Chunks being sent at once, like a person's own web uploads.
		doneSlot, ok := s.chunkSlots.take(slot{"nc:" + strconv.FormatInt(u.ID, 10), maxChunksPerUser})
		if !ok {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "too many uploads at once: try again shortly", http.StatusServiceUnavailable)
			return
		}
		defer doneSlot()
		hold, refuse := s.ncChunkHold(w, r, u, id, stage, chunk)
		if hold == nil {
			refuse()
			return
		}
		defer hold.release()
		tmp, err := os.CreateTemp(stage, ".part-*")
		if err != nil {
			failErr(w, err)
			return
		}
		limit := r.ContentLength
		if limit < 0 {
			limit = 1 << 62
		}
		n, err := copyRoom(tmp, r.Body, limit, hold, nil)
		cerr := tmp.Close()
		var re *roomError
		if errors.As(err, &re) {
			os.Remove(tmp.Name())
			refuse()
			return
		}
		if err != nil || cerr != nil || (r.ContentLength >= 0 && n != r.ContentLength) {
			os.Remove(tmp.Name())
			http.Error(w, "the chunk was cut short", http.StatusBadRequest)
			return
		}
		if err := os.Rename(tmp.Name(), filepath.Join(stage, chunk)); err != nil {
			os.Remove(tmp.Name())
			failErr(w, err)
			return
		}
		now := time.Now()
		os.Chtimes(stage, now, now) // keeps the sweep away while active
		w.WriteHeader(http.StatusCreated)

	case r.Method == "PROPFIND" && chunk == "":
		s.ncListChunks(w, r, stage)

	case r.Method == "DELETE" && chunk == "":
		os.RemoveAll(stage)
		os.Remove(filepath.Join(s.ncStageBase(), fmt.Sprintf("%d-%s.where", u.ID, id)))
		w.WriteHeader(http.StatusNoContent)

	case r.Method == "MOVE" && chunk == ".file":
		s.ncAssemble(w, r, fsys, id, stage)

	default:
		http.Error(w, "not supported", http.StatusMethodNotAllowed)
	}
}

// ncChunkHold is the room a chunk PUT to stage takes as it arrives (see
// chunkroom.go): on the disk, in the data folder's cap, and in the space
// limit of the home folder it goes to (or the sender's own, while no
// destination is known). A chunk whose declared length doesn't fit is
// refused before it is read. With hold nil, refuse answers the request;
// otherwise refuse answers for the step that didn't fit.
func (s *Server) ncChunkHold(w http.ResponseWriter, r *http.Request, u *auth.User, id, stage, chunk string) (hold *roomHold, refuse func()) {
	s.quota.reserve.Lock()
	room, diskKey, why := s.ncChunkRoom(w, r, u, id, stage, chunk)
	s.quota.reserve.Unlock()
	if room < 0 || r.ContentLength > room {
		return nil, why
	}
	refuse = why
	hold = &roomHold{s: s, diskKeys: []string{diskKey}, holdKeys: []string{"stage:" + stage}}
	hold.check = func(n int64) error {
		room, _, why := s.ncChunkRoom(w, r, u, id, stage, chunk)
		if n > room {
			refuse = why
			return errNoDiskRoom
		}
		return nil
	}
	return hold, func() { refuse() }
}

// ncChunkRoom works out how much more a chunk PUT to stage may hold, with
// what is being written now (the chunk's own room taken so far included)
// counted, and how to refuse when it doesn't fit. Call it under
// s.quota.reserve.
func (s *Server) ncChunkRoom(w http.ResponseWriter, r *http.Request, u *auth.User, id, stage, chunk string) (room int64, diskKey string, refuse func()) {
	d := readNCDest(stage)
	diskKey = "data"
	if d != nil {
		diskKey = "disk:" + d.Disk
	}
	room = freeSpace(stage) - ncStageReserve - s.writing.get(diskKey)
	inData := within(s.ncStageBase(), stage)
	if inData {
		room = min(room, ncDataStageMax-s.ncDataStaged(u))
	}
	// What has arrived (or is arriving) counts toward the person's
	// largest-file and space limits, the chunk being sent again aside.
	staged := s.ncStaged(stage)
	if fi, err := os.Stat(filepath.Join(stage, chunk)); err == nil {
		staged -= fi.Size()
	}
	refuse = func() { http.Error(w, "not enough space for this upload", http.StatusInsufficientStorage) }
	if fr := s.fileRoom(r.Context(), u); fr >= 0 && fr-staged < room {
		room = fr - staged
		refuse = func() { http.Error(w, (&sizeError{fr}).Error(), http.StatusRequestEntityTooLarge) }
	}
	ctx := withoutUpload(r.Context(), "nc-"+fmt.Sprintf("%d-%s", u.ID, id))
	qDisk, qRel := s.Cfg.HomesDisk, u.Username // staged in the data folder: their own space
	if d != nil {
		if d.Total > 0 && d.Total-staged < room {
			room = d.Total - staged
			refuse = func() { http.Error(w, "more than the upload's declared length", http.StatusBadRequest) }
		}
		qDisk, qRel = d.Disk, d.Rel
	}
	if d != nil || (inData && qDisk != "") {
		if qroom, qe := s.quotaRoom(ctx, u, qDisk, qRel); qroom >= 0 && qroom-staged < room {
			room = qroom - staged
			refuse = func() { http.Error(w, qe.Error(), http.StatusInsufficientStorage) }
		}
	}
	return room, diskKey, refuse
}

func (s *Server) accessDenied(err error) bool { return err != nil && os.IsPermission(err) }

type ncChunk struct {
	name string
	size int64
}

func ncChunks(stage string) ([]ncChunk, error) {
	des, err := os.ReadDir(stage)
	if err != nil {
		return nil, err
	}
	var out []ncChunk
	for _, de := range des {
		if de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		if fi, err := de.Info(); err == nil {
			out = append(out, ncChunk{de.Name(), fi.Size()})
		}
	}
	// Chunk names are numbers (chunking v2) or zero-padded offsets (v1).
	sort.Slice(out, func(i, j int) bool {
		a, ea := strconv.ParseInt(out[i].name, 10, 64)
		b, eb := strconv.ParseInt(out[j].name, 10, 64)
		if ea == nil && eb == nil {
			return a < b
		}
		return out[i].name < out[j].name
	})
	return out, nil
}

func (s *Server) ncListChunks(w http.ResponseWriter, r *http.Request, stage string) {
	list, err := ncChunks(stage)
	if err != nil {
		failErr(w, err)
		return
	}
	base := strings.TrimSuffix(r.URL.Path, "/") + "/"
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<d:multistatus xmlns:d="DAV:">`)
	entry := func(href string, dir bool, size int64) {
		b.WriteString("<d:response><d:href>")
		xml.EscapeText(&b, []byte((&url.URL{Path: href}).EscapedPath()))
		b.WriteString("</d:href><d:propstat><d:prop>")
		if dir {
			b.WriteString("<d:resourcetype><d:collection/></d:resourcetype>")
		} else {
			fmt.Fprintf(&b, "<d:resourcetype/><d:getcontentlength>%d</d:getcontentlength>", size)
		}
		b.WriteString("</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
	}
	entry(base, true, 0)
	if strings.TrimSpace(r.Header.Get("Depth")) != "0" {
		for _, c := range list {
			entry(base+c.name, false, c.size)
		}
	}
	b.WriteString("</d:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, b.String())
}

func (s *Server) ncAssemble(w http.ResponseWriter, r *http.Request, fsys *davFS, id, stage string) {
	ctx := r.Context()
	disk, rel, root, abs, err := s.ncDestination(r, fsys)
	switch {
	case os.IsPermission(err):
		http.Error(w, "you can't write there", http.StatusForbidden)
		return
	case err != nil:
		http.Error(w, "bad destination", http.StatusBadRequest)
		return
	}
	if fi, err := os.Stat(filepath.Dir(abs)); err != nil || !fi.IsDir() {
		http.Error(w, "the destination folder does not exist", http.StatusConflict)
		return
	}
	unlock := lockPath(abs)
	defer unlock()
	var info fs.FileInfo
	if fi, err := os.Stat(abs); err == nil {
		if fi.IsDir() {
			http.Error(w, "a folder has that name", http.StatusConflict)
			return
		}
		info = fi
	}
	if im := r.Header.Get("If-Match"); im != "" && !etagMatches(im, info) {
		if info != nil {
			w.Header().Set("ETag", strongETag(info))
		}
		http.Error(w, "the file changed on the server", http.StatusPreconditionFailed)
		return
	}
	if inm := r.Header.Get("If-None-Match"); strings.TrimSpace(inm) == "*" && info != nil {
		http.Error(w, "the file exists", http.StatusPreconditionFailed)
		return
	}
	list, err := ncChunks(stage)
	if err != nil {
		failErr(w, err)
		return
	}
	var total int64
	for _, c := range list {
		total += c.size
	}
	if want := r.Header.Get("OC-Total-Length"); want != "" {
		if n, err := strconv.ParseInt(want, 10, 64); err == nil && n != total {
			http.Error(w, fmt.Sprintf("received %d of %d bytes", total, n), http.StatusBadRequest)
			return
		}
	}
	if err := s.checkFileSize(ctx, fsys.u, total); err != nil {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	// The staged chunks are reserved now instead of counted.
	doneQuota, err := s.reserveQuota(withoutUpload(ctx, fmt.Sprintf("nc-%d-%s", fsys.u.ID, id)), fsys.u, disk, rel, total)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInsufficientStorage)
		return
	}
	defer func() { doneQuota(0) }()
	tmpDir := filepath.Join(root, fsx.TmpDir)
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		failErr(w, err)
		return
	}
	out, err := os.CreateTemp(tmpDir, "nc-file-*")
	if err != nil {
		failErr(w, err)
		return
	}
	tmp := out.Name()
	for _, c := range list {
		in, err := os.Open(filepath.Join(stage, c.name))
		if err == nil {
			_, err = io.Copy(out, in)
			in.Close()
		}
		if err != nil {
			out.Close()
			os.Remove(tmp)
			failErr(w, err)
			return
		}
		os.Remove(filepath.Join(stage, c.name)) // keep peak disk use near one copy
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		failErr(w, err)
		return
	}
	os.Chmod(tmp, 0o644)
	mtime, hasMtime := parseOCMtime(r.Header.Get("X-OC-MTime"))
	if hasMtime {
		os.Chtimes(tmp, mtime, mtime)
	}
	undo := s.keepVersion(fsys.u.ID, disk, abs)
	if err := os.Rename(tmp, abs); err != nil {
		undo()
		os.Remove(tmp)
		failErr(w, err)
		return
	}
	doneQuota(total)
	os.RemoveAll(stage)
	os.Remove(filepath.Join(s.ncStageBase(), fmt.Sprintf("%d-%s.where", fsys.u.ID, id)))

	e, err := s.syncEntry(ctx, disk, rel, abs)
	if err != nil {
		slog.Warn("nextcloud upload: index", "err", err)
	}
	s.changed(disk, parentDir(rel))
	s.audit(r, "dav.upload", disk, rel, map[string]any{"size": total, "chunks": len(list)})
	if fi, err := os.Stat(abs); err == nil {
		w.Header().Set("ETag", strongETag(fi))
		w.Header().Set("OC-ETag", strongETag(fi))
	}
	if e != nil {
		w.Header().Set("OC-FileId", ncID(e.ID))
	}
	if hasMtime {
		w.Header().Set("X-OC-MTime", "accepted")
	}
	if info != nil {
		w.WriteHeader(http.StatusNoContent)
	} else {
		w.WriteHeader(http.StatusCreated)
	}
}
