package api

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// runningModule is a module named in BROWSY_MODULES that started.
type runningModule struct {
	id, name string
	*module.Running
	links chi.Router // its LinkRoutes
}

// loadModules starts the modules named in BROWSY_MODULES. One that is
// unknown or fails is logged and left off: files stay reachable.
func (s *Server) loadModules() {
	seen := map[string]bool{}
	for _, id := range s.Cfg.Modules {
		if seen[id] {
			continue
		}
		seen[id] = true
		m, ok := module.Get(id)
		if !ok {
			slog.Error("BROWSY_MODULES: no such module", "module", id, "available", strings.Join(module.IDs(), ","))
			continue
		}
		if m.Migrations != nil {
			if err := db.MigrateModule(s.DB, m.ID, m.Migrations); err != nil {
				slog.Error("module left off: its tables could not be made", "module", id, "err", err)
				continue
			}
		}
		run, err := m.New(moduleHost{s, m.ID})
		if err != nil {
			slog.Error("module left off: it could not start", "module", id, "err", err)
			continue
		}
		on := runningModule{id: m.ID, name: m.Name, Running: run}
		if run.LinkRoutes != nil {
			on.links = chi.NewRouter()
			run.LinkRoutes(on.links)
		}
		s.modules = append(s.modules, on)
		slog.Info("module on", "module", id)
	}
}

// startModules runs the modules' background work.
func (s *Server) startModules(ctx context.Context) {
	for _, m := range s.modules {
		if m.Run != nil {
			goSafe(ctx, "module "+m.id, m.Run)
		}
	}
}

// moduleRoutes adds each module's routes under /m/<id>, inside the part of
// the API that needs a login.
func (s *Server) moduleRoutes(r chi.Router) {
	for _, m := range s.modules {
		r.Route("/m/"+m.id, func(r chi.Router) {
			if m.AdminRoutes != nil {
				r.Route("/admin", func(r chi.Router) {
					r.Use(requireAdmin)
					m.AdminRoutes(r)
				})
			}
			if m.Routes != nil {
				m.Routes(r)
			}
		})
	}
}

// moduleDeviceRoutes adds the modules' routes for e-readers and the like,
// outside the API: /m/<id>.
func (s *Server) moduleDeviceRoutes(r chi.Router) {
	for _, m := range s.modules {
		if m.AppRoutes != nil {
			r.Route("/"+m.AppPath, m.AppRoutes)
		}
		if m.DeviceRoutes == nil {
			continue
		}
		r.Route("/m/"+m.id, m.DeviceRoutes)
		if m.Shortcut != "" {
			r.Get("/"+m.Shortcut, func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/m/"+m.id+"/", http.StatusFound)
			})
		}
	}
}

// appsAtRoot answers apps that were given Browsy's address without the path
// their protocol has here (Jellyfin's: /jellyfin). What they ask for says who
// they are: the web app has no such pages.
func (s *Server) appsAtRoot(next http.Handler) http.Handler {
	apps := map[string]http.Handler{}
	for _, m := range s.modules {
		if len(m.AppAtRoot) == 0 {
			continue
		}
		app := chi.NewRouter()
		m.AppRoutes(app)
		for _, p := range m.AppAtRoot {
			apps[p] = app
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		one, rest, _ := strings.Cut(strings.ToLower(strings.Trim(r.URL.Path, "/")), "/")
		two, _, _ := strings.Cut(rest, "/")
		for _, p := range []string{one, one + "/" + two} {
			if app := apps[p]; app != nil {
				app.ServeHTTP(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// moduleIDs lists the modules that are on, for the web app's menu.
func (s *Server) moduleIDs() []string {
	ids := []string{}
	for _, m := range s.modules {
		ids = append(ids, m.id)
	}
	return ids
}

// standsAlone: a person may be given this module and nothing else.
func (s *Server) standsAlone(id string) bool {
	return slices.ContainsFunc(s.modules, func(m runningModule) bool { return m.id == id && m.Alone })
}

// modulesMoved tells the modules about a rename or move.
func (s *Server) modulesMoved(fromDisk, from, toDisk, to string) {
	for _, m := range s.modules {
		if m.Moved != nil {
			runSafe("module "+m.id+" moved", func() { m.Moved(fromDisk, from, toDisk, to) })
		}
	}
}

// modulesTouched tells the modules that a folder's files were written to.
func (s *Server) modulesTouched(disk, dir string) {
	for _, m := range s.modules {
		if m.Touched != nil {
			runSafe("module "+m.id+" touched", func() { m.Touched(disk, dir) })
		}
	}
}

// moduleHost is the side of the server modules see (module.Host).
type moduleHost struct {
	s  *Server
	id string
}

func (h moduleHost) DB() *sql.DB { return h.s.DB }

func (h moduleHost) User(r *http.Request) module.User {
	u := userFrom(r)
	return module.User{ID: u.ID, Name: u.Username, Admin: u.IsAdmin()}
}

func (h moduleHost) Who(ctx context.Context) int64 {
	if u, ok := ctx.Value(userKey).(*auth.User); ok && u != nil {
		return u.ID
	}
	return 0
}

func (h moduleHost) Readable(r *http.Request) (string, []any, error) {
	names, scopes, err := h.s.searchScopes(r)
	if err != nil {
		return "", nil, err
	}
	cond, args := index.ScopesSQL(names, scopes)
	return cond, args, nil
}

func (h moduleHost) CanRead(r *http.Request, disk, path string) bool {
	return h.s.accessAt(userFrom(r), disk, path) >= Read
}

func (h moduleHost) CanWrite(r *http.Request, disk, path string) bool {
	return h.s.accessAt(userFrom(r), disk, path) >= Write
}

func (h moduleHost) Folder(w http.ResponseWriter, r *http.Request, disk, path string) (string, bool) {
	root, abs, ok := h.s.resolve(w, r, disk, path, Read)
	if !ok {
		return "", false
	}
	st, err := os.Stat(abs)
	if err != nil {
		failErr(w, err)
		return "", false
	}
	if !st.IsDir() {
		fail(w, http.StatusBadRequest, "not a folder")
		return "", false
	}
	return relTo(root, abs), true
}

func (h moduleHost) Files(ctx context.Context, disk, dir string, exts []string) ([]module.File, error) {
	hits, err := h.s.Index.ByExt(ctx, disk, dir, exts)
	if err != nil {
		return nil, err
	}
	out := make([]module.File, 0, len(hits))
	for _, f := range hits {
		if hiddenPath(strings.TrimPrefix(f.Path, dir)) || fsx.IsInternal(f.Path) {
			continue
		}
		out = append(out, module.File{Disk: disk, Path: f.Path, Size: f.Size, MTime: f.MTime.Unix()})
	}
	return out, nil
}

func (h moduleHost) IndexVersion(disk string) int64 { return h.s.Index.Version(disk) }

var errNotPlain = errors.New("not a plain file")

func (h moduleHost) Open(disk, path string) (*os.File, error) {
	if fsx.ValidName(disk) != nil || disks.IsSpacesDir(h.s.Cfg.DisksRoot, disk) || fsx.IsInternal(path) {
		return nil, os.ErrNotExist
	}
	root := disks.Dir(h.s.Cfg.DisksRoot, disk)
	if h.s.Cfg.RequireMount && !disks.IsMountPoint(root) {
		return nil, errOffline
	}
	abs, err := fsx.Resolve(root, path)
	if err != nil {
		return nil, err
	}
	// A link could lead to a file its readers may not open.
	if relTo(root, abs) != cleanRel(path) {
		return nil, errNotPlain
	}
	// Looked at before it is opened: opening a named pipe would wait forever.
	if st, err := os.Lstat(abs); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, errNotPlain
	}
	return os.Open(abs)
}

func (h moduleHost) Thumb(w http.ResponseWriter, r *http.Request, disk, path string) {
	if _, abs, ok := h.s.resolve(w, r, disk, path, Read); ok {
		h.s.serveThumb(w, r, abs)
	}
}

func (h moduleHost) CacheDir() (string, error) {
	dir := filepath.Join(h.s.Cfg.DataDir, "cache", h.id)
	return dir, os.MkdirAll(dir, 0o700)
}

// deviceCookie keeps a device's app password. As the session cookie, over
// https it has the prefix that stops others from setting it.
func (h moduleHost) deviceCookie(r *http.Request) string {
	if h.s.secureCookie(r) {
		return "__Host-browsy_" + h.id
	}
	return "browsy_" + h.id
}

func (h moduleHost) Device(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request, bool) {
	u, ok := h.device(r)
	if !ok {
		return w, r, false
	}
	w, r = h.s.throttle(w, r, u)
	return w, r.WithContext(context.WithValue(r.Context(), userKey, u)), true
}

func (h moduleHost) device(r *http.Request) (*auth.User, bool) {
	if r.Header.Get("Authorization") != "" {
		return h.s.basicUser(r, h.id)
	}
	c, err := r.Cookie(h.deviceCookie(r))
	if err != nil || c.Value == "" {
		return nil, false
	}
	return h.byPassword(r, c.Value)
}

func (h moduleHost) AskPassword(w http.ResponseWriter) { davUnauthorized(w) }

func (h moduleHost) NewDevice(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	return h.newPassword(w, r, name, false)
}

func (h moduleHost) NewApp(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	return h.newPassword(w, r, name, true)
}

func (h moduleHost) newPassword(w http.ResponseWriter, r *http.Request, name string, readable bool) (string, bool) {
	if !h.s.requireConfirmed(w, r) || !userFrom(r).OnlyHas(h.id) && !requireApps(w, r) {
		return "", false
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 60 {
		fail(w, http.StatusBadRequest, "give the device a name of 1 to 60 characters")
		return "", false
	}
	pw := newAppPassword()
	hash, sealed := hashScopedPassword(h.id, pw), ""
	if readable {
		var err error
		if sealed, err = h.s.sealPassword(pw, hash); err != nil {
			failErr(w, err)
			return "", false
		}
	}
	if _, err := h.s.DB.ExecContext(r.Context(), `INSERT INTO app_passwords(user_id, name, hash, created_at, scope, sealed) VALUES (?,?,?,?,?,?)`,
		userFrom(r).ID, name, hash, time.Now().Unix(), h.id, sealed); err != nil {
		failErr(w, err)
		return "", false
	}
	h.s.audit(r, "app_password_created", "", "", map[string]string{"name": name, "only": h.id})
	return pw, true
}

func (h moduleHost) KeepDevice(w http.ResponseWriter, r *http.Request, password string) {
	http.SetCookie(w, &http.Cookie{
		Name: h.deviceCookie(r), Value: password, Path: "/", MaxAge: 5 * 365 * 24 * 3600,
		HttpOnly: true, Secure: h.s.secureCookie(r), SameSite: http.SameSiteLaxMode,
	})
}

func (h moduleHost) From(r *http.Request) (string, string, bool) {
	return clientIP(r), slotKey(r), fromHome(r)
}

func (h moduleHost) MailFrom(ctx context.Context) string { return h.s.Notify.Load(ctx).From() }

func (h moduleHost) Mail(ctx context.Context, to, subject, body string, file *module.Attachment) error {
	return h.s.Notify.MailFile(ctx, to, subject, body, file)
}

func (h moduleHost) Audit(r *http.Request, action, disk, path string, detail any) {
	h.s.audit(r, action, disk, path, detail)
}

func (h moduleHost) JSON(w http.ResponseWriter, status int, v any)      { writeJSON(w, status, v) }
func (h moduleHost) Fail(w http.ResponseWriter, status int, msg string) { fail(w, status, msg) }
func (h moduleHost) Error(w http.ResponseWriter, err error)             { failErr(w, err) }
func (h moduleHost) Read(w http.ResponseWriter, r *http.Request, v any) bool {
	return readJSON(w, r, v)
}
