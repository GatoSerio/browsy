// Package api wires HTTP routes.
package api

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"path"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"golang.org/x/net/webdav"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/dupes"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/health"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/module/works"
	"github.com/GatoSerio/browsy/internal/notify"
	"github.com/GatoSerio/browsy/internal/similar"
	"github.com/GatoSerio/browsy/internal/thumbs"
)

func init() {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	// chi routes only the methods it knows; WebDAV adds these.
	for _, m := range []string{"PROPFIND", "PROPPATCH", "MKCOL", "COPY", "MOVE", "LOCK", "UNLOCK", "SEARCH", "REPORT", "MKCALENDAR"} {
		chi.RegisterMethod(m)
	}
}

type Server struct {
	Cfg      config.Config
	DB       *sql.DB
	Web      fs.FS // built React app
	Version  string
	Built    string // build time, if the build set it
	Sessions *auth.Sessions
	Jobs     *jobs.Manager
	Throttle *auth.Throttle
	// AccountThrottle counts failed logins per account from all addresses;
	// past its limit only known devices may try (see netsec.go).
	AccountThrottle *auth.Throttle
	Index           *index.Indexer
	Thumbs          *thumbs.Thumbs
	Notify          *notify.Notifier
	Health          *health.Monitor
	Dupes           *dupes.Finder

	Similar *similar.Finder

	clock *time.Location // for agents' calendar tools; nil: where Browsy runs

	uploadLocks       sync.Map    // upload id → *sync.Mutex
	uploadActive      sync.Map    // upload id → *activeChunk: the chunk being written to it now (chunkroom.go)
	chunkSlots        slotCounter // chunk requests running now, per link, address and person (chunkroom.go)
	internalChecked   sync.Map    // disk root → unix seconds of the last fsx.FixInternal
	passkeyCeremonies ceremonies
	activations       activations // first logins under way (activation.go)
	davSeen           sync.Map    // app password id → last time marked used
	davLSOnce         sync.Once
	davLS             webdav.LockSystem
	davLockBook       davLockBook // whose each WebDAV lock is (dav.go)
	ncFlows           ncFlows
	shareKeyOnce      sync.Once
	appKeyMu          sync.Mutex
	pushMu            sync.Mutex
	planned           map[string]*remindPlan // remind.go; only runRemind touches it
	appAEAD           cipher.AEAD            // seals app passwords (modules_apps.go)
	shareKey          []byte
	readOnly          sync.Map    // disk name → roEntry: is it mounted read-only (cached briefly)
	permsCache        sync.Map    // user id → *perms
	limitsCache       sync.Map    // user id → *limitsEntry (limits.go)
	pacers            sync.Map    // user id → *userPacers: speed limits (throttle.go)
	permsGen          int64       // bumped when grants or groups change
	topCache          sync.Map    // user id → *topEntry: their shared folders (toplevel.go)
	topGen            int64       // bumped when a shared folder is renamed or hidden
	speed             speedLimits // network tests running and data moved, per person
	quota             quotas      // home folder sizes for space limits (quota.go)
	forgot            forgotLimit // "Forgot password?" emails sent lately (accountlinks.go)
	copies            copyRunner  // scheduled copies running now
	copyChecks        copyRunner  // backup checks running now (copycheck.go)
	traffic           traffic     // request counters and records (stats.go)
	dataCache         dataCache   // the About page's storage numbers
	live              liveDocs    // files being edited live (live.go)
	setupCode         string      // asked for when making the first admin (auth.go)
	writing           inflight    // bytes of uploads being written right now (uploadlimits.go)
	linkTries         sync.Map    // link token → slot for slowed-down password tries (linkpw.go)

	setupWrong *auth.Throttle // wrong setup codes from everyone (auth.go)
	linkStarts *auth.Throttle // uploads started per upload link and address (uploadreq.go)

	modules []runningModule // the optional parts that are on (modules.go)

	players players       // where Browsy is open (players.go)
	works   works.Works   // long work on files (dupes.go), and suggestions (suggest.go)
	tools   chan struct{} // room for agents' tools (agents.go)
	trashed trashedFrom

	auto autoChecks // duplicates and similar images kept current (autocheck.go)

	bg context.Context // lives as long as the server, for background work
}

// Start runs background services (indexing) until ctx ends.
func (s *Server) Start(ctx context.Context) {
	s.bg = ctx
	s.dropStrayShares()
	goSafe(ctx, "index", s.Index.Run)
	goSafe(ctx, "health", s.Health.Run)
	goSafe(ctx, "folder tree", s.Index.RunTree)
	goSafe(ctx, "copy schedule", s.runCopySchedule)
	goSafe(ctx, "backup checks", s.runBackupChecks) // weekly backup check (copycheck.go)
	goSafe(ctx, "version cleanup", s.runVersionCleanup)
	goSafe(ctx, "stats", s.runStatsSaver)
	goSafe(ctx, "reminders", s.runReminders)       // recipes: reminders for a bread's schedule
	goSafe(ctx, "calendar reminders", s.runRemind) // on devices, with Browsy closed (remind.go)
	goSafe(ctx, "upload cleanup", s.runUploadSweep)
	goSafe(ctx, "auto checks", s.runAutoChecks)
	s.startModules(ctx)
	if s.Cfg.ContentSearch {
		goSafe(ctx, "content index", s.Index.RunContent)
	}
}

// restartDelay is how long a crashed background task waits to start again.
var restartDelay = time.Minute

// goSafe runs fn in the background. A crash is logged and fn starts again
// after restartDelay, instead of taking the whole server down.
func goSafe(ctx context.Context, name string, fn func(context.Context)) {
	go func() {
		for runSafe(name, func() { fn(ctx) }) && ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(restartDelay):
			}
		}
	}()
}

// runSafe runs fn and reports whether it crashed.
func runSafe(name string, fn func()) (crashed bool) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("background task crashed", "task", name, "panic", r, "stack", string(debug.Stack()))
			crashed = true
		}
	}()
	fn()
	return false
}

func New(cfg config.Config, db *sql.DB, web fs.FS, version string) *Server {
	n := notify.New(db)
	mon := health.NewMonitor(db, cfg.DisksRoot, cfg.RequireMount, cfg.HealthEvery, n)
	mon.BaseURL = cfg.BaseURL
	th := thumbs.New(cfg.ThumbDir(), 2)
	spaces := cfg.SpacesDisk
	if fsx.ValidName(spaces) != nil {
		spaces = ""
	}
	disks.SetSpaces(cfg.DisksRoot, spaces)
	disks.Hidden = func() map[string]bool { return hiddenDisks(db) }
	s := &Server{
		Notify: n, Health: mon,
		Similar: &similar.Finder{DB: db, Root: cfg.DisksRoot, RequireMount: cfg.RequireMount, Thumbs: th},
		Dupes:   &dupes.Finder{DB: db, Root: cfg.DisksRoot, RequireMount: cfg.RequireMount},
		Cfg:     cfg, DB: db, Web: web, Version: version,
		Sessions: &auth.Sessions{DB: db},
		Jobs:     jobs.NewManager(db, 2),
		Throttle: auth.NewThrottle(5, 5*time.Minute),

		AccountThrottle: auth.NewThrottle(20, 15*time.Minute),
		linkStarts:      auth.NewThrottle(linkStartsHourly, time.Hour),
		Index:           index.New(db, cfg.DisksRoot, cfg.RequireMount, cfg.RescanEvery),
		Thumbs:          th,
		bg:              context.Background(),
		tools:           make(chan struct{}, toolsBusy),
	}
	s.works.Kinds = workKinds
	s.works.Queue = func(r *http.Request, lane, kind, title string, do func(module.Work) error) {
		s.queue(r, "files", lane, kind, title, do)
	}
	s.Sessions.Secure = s.secureCookie
	// Files changed outside Browsy show up in open browsers too.
	s.Index.OnChange = s.Jobs.Changed
	s.Index.OnTouch = s.modulesTouched
	s.prepareSetup()
	s.loadModules()
	return s
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(bodyDeadline, s.countTraffic, s.realClient, middleware.Recoverer, securityHeaders)

	r.Route("/api", func(r chi.Router) {
		r.Use(csrfGuard)
		r.Get("/health", s.health)
		r.Get("/setup", s.setupStatus)
		r.Post("/setup", s.setup)
		r.Post("/auth/login", s.login)
		r.Post("/auth/logout", s.logout)
		r.Post("/auth/forgot", s.forgotPassword)
		r.Post("/account-link/info", s.accountLinkInfo)
		r.Post("/account-link", s.accountLinkUse)
		r.Post("/activate/start", s.activateStart) // activation.go
		r.Get("/activate", s.activateState)
		r.Post("/activate/password", s.activatePassword)
		r.Post("/activate/totp/setup", s.activateTOTPSetup)
		r.Post("/activate/totp", s.activateTOTP)
		r.Post("/activate/passkey/begin", s.activatePasskeyBegin)
		r.Post("/activate/passkey/finish", s.activatePasskeyFinish)
		r.Post("/activate/codes", s.activateCodes)
		r.Post("/activate/finish", s.activateFinish)
		r.Post("/auth/passkey/begin", s.passkeyLoginBegin)
		r.Post("/auth/passkey/finish", s.passkeyLoginFinish)

		// Share links: public, no login.
		r.Route("/s/{token}", func(r chi.Router) {
			r.Get("/", s.shareInfo)
			r.Post("/unlock", s.shareUnlock)
			r.With(gzipJSON).Get("/list", s.shareList)
			r.Get("/raw", s.shareRaw)
			r.Get("/zip", s.shareZip)
			r.Get("/thumb", s.shareThumb)
			r.Get("/office", s.shareOffice)
			r.Get("/photo", s.sharePhoto)
			r.Get("/tags", s.shareTags)
			// Links to what a module keeps (modules_links.go).
			r.HandleFunc("/m/*", s.shareModule)
			// Media: chapters of films and audiobooks (media.go).
			r.Get("/chapters", s.shareChapters)
			// Edit links: guests edit the shared text file live (liveguest.go).
			r.Post("/live/open", s.shareLiveOpen)
			r.Get("/live/pull", s.guestLive(s.livePullAs))
			r.Post("/live/push", s.guestLive(s.livePushAs))
			r.Post("/live/cursor", s.guestLive(s.liveCursorAs))
			r.Post("/live/leave", s.guestLive(s.liveLeaveAs))
			r.Post("/live/save", s.guestLive(s.liveSaveAs))
		})

		// Upload requests: public, no login (uploadreq.go).
		r.Route("/u/{token}", func(r chi.Router) {
			r.Get("/", s.requestInfo)
			r.Post("/unlock", s.requestUnlock)
			r.Post("/files", s.requestUploadCreate)
			r.Get("/files/{id}", s.requestUploadStatus)
			r.Patch("/files/{id}", s.requestUploadChunk)
			r.Delete("/files/{id}", s.requestUploadCancel)
		})

		// Sync API for desktop clients: device token or session.
		r.Route("/sync", func(r chi.Router) {
			r.Use(s.requireSyncUser)
			r.Get("/info", s.syncInfo)
			r.Get("/list", s.syncList)
			r.Get("/changes", s.syncChanges)
			r.Get("/file", s.syncDownload)
			r.Put("/file", s.syncUpload)
			r.Delete("/file", s.syncDelete)
			r.Post("/mkdir", s.syncMkdir)
			r.Post("/move", s.syncMove)
		})

		r.Group(func(r chi.Router) {
			r.Use(s.requireUser)
			r.Get("/me", s.me)
			r.Get("/about", s.about)
			r.Post("/me/password", s.changePassword)
			r.Post("/me/confirm", s.confirmPassword)
			r.Get("/me/sessions", s.sessionsList)
			r.Delete("/me/sessions/{id}", s.sessionEnd)
			r.Post("/me/totp/setup", s.totpSetup)
			r.Post("/me/totp/enable", s.totpEnable)
			r.Post("/me/totp/disable", s.totpDisable)
			r.Get("/me/recovery-codes", s.recoveryCodesLeft) // recovery.go
			r.Post("/me/recovery-codes", s.recoveryCodesNew)
			r.Get("/me/passkeys", s.passkeysList)
			r.Post("/me/passkeys/begin", s.passkeyRegisterBegin)
			r.Post("/me/passkeys/finish", s.passkeyRegisterFinish)
			r.Patch("/me/passkeys/{id}", s.passkeyRename)
			r.Delete("/me/passkeys/{id}", s.passkeyDelete)
			r.Get("/client-login/{token}", s.clientLoginInfo)
			r.Post("/client-login/{token}", s.clientLoginGrant)
			r.Delete("/client-login/{token}", s.clientLoginDeny)
			r.Get("/me/app-passwords", s.appPasswordsList)
			r.Post("/me/app-passwords", s.appPasswordCreate)
			r.Delete("/me/app-passwords/{id}", s.appPasswordDelete)
			r.Get("/me/agents", s.agentsList) // AI agents (agents.go)
			r.Post("/me/agents", s.agentCreate)
			r.Put("/me/agents/{id}", s.agentChange)
			r.Delete("/me/agents/{id}", s.agentDelete)
			r.Get("/me/push", s.pushGet) // push.go
			r.Put("/me/push", s.pushPut)
			r.Delete("/me/push", s.pushDelete)

			r.Get("/favorites", s.favoritesList)
			r.Put("/favorites", s.favoriteSet)
			r.Delete("/favorites", s.favoriteDelete)
			r.Get("/recent", s.recentList)
			r.Post("/recent", s.recentOpened)
			r.Delete("/recent", s.recentClear)
			r.Get("/shared-with-me", s.sharedWithMe)
			r.Patch("/shared-with-me", s.sharedRename)
			r.Patch("/me/settings", s.meSettings)
			r.Post("/me/backup-notice", s.meBackupNotice)
			r.Put("/me/avatar", s.myAvatarSet)
			r.Delete("/me/avatar", s.myAvatarDelete)
			r.Get("/avatars/{id}", s.avatarGet)

			s.calendarAPIRoutes(r) // calendar_api.go
			s.contactsAPIRoutes(r) // contacts.go
			s.tasksAPIRoutes(r)    // tasks.go
			s.moduleRoutes(r)      // optional parts: /m/<id> (modules.go)
			r.Get("/people", s.peopleList)
			r.Get("/people-shares", s.peopleSharesList)
			r.Put("/people-shares", s.peopleShareSet)
			r.Delete("/people-shares/{id}", s.peopleShareDelete)

			r.Get("/shares", s.sharesList)
			r.Post("/shares", s.shareCreate)
			r.Patch("/shares/{id}", s.shareUpdate)
			r.Delete("/shares/{id}", s.shareDelete)

			// Files and sharing: upload requests, link emails, saved
			// searches, tags (uploadreq.go, sharestats.go, savedsearch.go, filetags.go).
			r.Get("/upload-requests", s.uploadRequestsList)
			r.Post("/upload-requests", s.uploadRequestCreate)
			r.Patch("/upload-requests/{id}", s.uploadRequestUpdate)
			r.Delete("/upload-requests/{id}", s.uploadRequestDelete)
			r.Get("/upload-requests/{id}/uploads", s.uploadRequestUploads)
			r.Delete("/upload-requests/{id}/uploads/{upload}", s.uploadRequestUploadCancel)
			r.Get("/link-email", s.linkEmailInfo)
			r.Get("/saved-searches", s.savedList)
			r.Post("/saved-searches", s.savedCreate)
			r.Patch("/saved-searches/{id}", s.savedUpdate)
			r.Delete("/saved-searches/{id}", s.savedDelete)
			r.Get("/tags", s.tagsList)
			r.With(gzipJSON).Get("/tags/folder", s.tagsFolder)
			r.Get("/tags/item", s.tagsItem)
			r.Put("/tags/item", s.tagsSet)
			r.Post("/tags/batch", s.tagsBatch)

			r.Get("/disks", s.listDisks)
			r.Get("/disks/{disk}/health", s.diskHealth)
			r.With(gzipJSON).Get("/disks/{disk}/usage", s.diskUsage)
			r.Get("/disks/{disk}/categories", s.diskCategories) // storage by type (storage.go)

			r.With(gzipJSON).Get("/fs/list", s.fsList)
			r.Get("/fs/raw", s.fsRaw)
			r.Get("/fs/zip", s.fsZip)
			r.Get("/fs/office", s.fsOffice)
			r.Get("/fs/photo", s.fsPhoto)
			r.Get("/fs/tags", s.fsTags)
			r.Post("/fs/mkdir", s.fsMkdir)
			r.Post("/fs/rename", s.fsRename)
			r.Get("/fs/versions", s.versionsList)
			r.Get("/fs/versions/raw", s.versionRaw)
			r.Post("/fs/versions/restore", s.versionRestore)
			r.Post("/fs/delete", s.fsDelete)
			r.Post("/fs/transfer", s.fsTransfer)
			r.Post("/fs/newfile", s.fsNewFile)
			r.Post("/fs/import-recipe", s.fsImportRecipe)
			// Documents: Markdown notes with [[wiki links]], files made by the PDF tools.
			r.With(gzipJSON).Get("/notes", s.notesList)
			r.Get("/notes/backlinks", s.notesBacklinks)
			r.Post("/fs/save-new", s.fsSaveNew)
			// Media: photo timeline and map, video frames, chapters (media.go).
			r.With(gzipJSON).Get("/fs/photos", s.fsPhotos)
			r.Get("/fs/frames", s.fsFrames)
			r.Get("/fs/chapters", s.fsChapters)
			r.Get("/fs/text", s.fsTextGet)
			r.Put("/fs/text", s.fsTextSave)
			r.Post("/live/open", s.liveOpen)
			r.Get("/live/pull", s.livePull)
			r.Post("/live/push", s.livePush)
			r.Post("/live/cursor", s.liveCursor)
			r.Post("/live/leave", s.liveLeave)
			r.Post("/live/save", s.liveSave)
			r.Get("/fs/stat", s.fsStat)
			r.Get("/fs/checksum", s.fsChecksum)
			r.With(gzipJSON).Get("/archive/list", s.archiveList)
			r.Get("/archive/raw", s.archiveRaw)
			r.Post("/archive/extract", s.archiveExtract)
			r.Post("/archive/create", s.archiveCreate)

			r.Post("/uploads", s.uploadCreate)
			r.Get("/uploads/{id}", s.uploadStatus)
			r.Patch("/uploads/{id}", s.uploadChunk)
			r.Delete("/uploads/{id}", s.uploadCancel)

			r.With(gzipJSON).Get("/trash", s.trashList)
			r.Get("/trash/settings", s.trashSettingsGet)
			r.Post("/trash/restore", s.trashRestore)
			r.Post("/trash/purge", s.trashPurge)

			r.With(gzipJSON).Get("/search", s.search)
			r.Get("/thumb", s.thumb)
			r.Get("/index", s.indexStatus)

			r.With(gzipJSON).Get("/dupes", s.dupesList)
			r.Post("/dupes/scan", s.dupesScan)
			r.Post("/dupes/trash", s.dupesTrash)
			r.With(gzipJSON).Get("/similar", s.similarList)
			r.Post("/similar/scan", s.similarScan)
			r.Post("/similar/trash", s.similarTrash)
			r.Get("/work", s.workNow)
			r.Get("/autocheck/{kind}", s.autoGet)
			r.Put("/autocheck/{kind}", s.autoSet)
			r.Get("/compare/file", s.compareFile)
			r.With(gzipJSON).Get("/compare/dir", s.compareDir)
			r.Post("/compare/verify", s.compareVerify)

			r.Get("/speedtest/info", s.speedInfo)
			r.Get("/speedtest/ping", s.speedPing)
			r.Get("/speedtest/down", s.speedDown)
			r.Post("/speedtest/up", s.speedUp)
			r.Get("/speedtest/results", s.speedResults)
			r.Post("/speedtest/results", s.speedSave)
			r.Delete("/speedtest/results/{id}", s.speedDelete)

			// Recipes: reminders for the steps of a schedule (reminders.go).
			r.Get("/reminders", s.remindersList)
			r.Post("/reminders", s.remindersSet)
			r.Delete("/reminders", s.remindersDelete)

			// What AI agents would change (suggest.go).
			r.Get("/suggestions", s.suggestionsList)
			r.With(gzipJSON).Get("/suggestions/{id}", s.suggestionGet)
			r.Post("/suggestions/answer", s.suggestionsAnswer)

			r.Get("/jobs", s.jobsList)
			r.Delete("/jobs/{id}", s.jobCancel)
			r.Get("/events", s.events)
			r.Get("/players", s.playersList)
			r.Put("/players", s.playersSay)
			r.Post("/players/{id}", s.playersTell)

			r.Route("/admin", func(r chi.Router) {
				r.Use(requireAdmin)
				r.Get("/users", s.adminUsers)
				r.Get("/two-factor", s.adminTwoFactor)
				r.Post("/users", s.adminCreateUser)
				r.Patch("/users/{id}", s.adminUpdateUser)
				r.Delete("/users/{id}", s.adminDeleteUser)
				r.Put("/users/{id}/permissions", s.adminSetPermissions)
				r.Put("/users/{id}/avatar", s.adminAvatarSet)
				r.Post("/users/{id}/link", s.adminUserLink)
				r.Delete("/users/{id}/link", s.adminUserLinkDelete)
				r.Delete("/users/{id}/avatar", s.adminAvatarDelete)
				r.Get("/groups", s.adminGroups)
				r.Post("/groups", s.adminCreateGroup)
				r.Patch("/groups/{id}", s.adminUpdateGroup)
				r.Delete("/groups/{id}", s.adminDeleteGroup)
				r.Get("/grants", s.adminGrants)
				r.Put("/grants", s.adminSetGrant)
				r.Delete("/grants/{id}", s.adminDeleteGrant)
				r.Get("/access", s.adminAccess)
				r.Get("/copies", s.copyJobsList)
				r.Post("/copies", s.copyJobCreate)
				r.Patch("/copies/{id}", s.copyJobUpdate)
				r.Delete("/copies/{id}", s.copyJobDelete)
				r.Post("/copies/{id}/run", s.copyJobRun)
				// Backup checks and storage by type (home-server care)
				r.Post("/copies/{id}/check", s.copyJobCheck)
				r.With(gzipJSON).Get("/audit", s.adminAudit)
				r.Get("/system", s.adminSystem)
				r.Get("/audit.csv", s.adminAuditCSV)
				r.Post("/index/rescan", s.indexRescan)
				r.Post("/health/check", s.healthCheckNow)
				r.Post("/health/selftest", s.healthSelfTest)
				r.Put("/trash", s.trashSettingsPut)
				r.Put("/agents", s.agentsPut)
				r.Get("/alerts", s.alertsGet)
				r.Put("/alerts", s.alertsPut)
				r.Get("/mounts", s.mountsStatus)
				r.Post("/mounts/{disk}", s.mountsAction)
				r.Post("/alerts/test", s.alertsTest)
				r.Get("/spaces", s.spacesList)
				r.Post("/spaces", s.spaceCreate)
				r.Patch("/spaces/{name}", s.spaceRename)
				r.Delete("/spaces/{name}", s.spaceDelete)
				r.Delete("/disks/{disk}", s.diskForget)
			})
		})
		r.NotFound(func(w http.ResponseWriter, r *http.Request) { fail(w, http.StatusNotFound, "not found") })
	})
	dav := s.davHandler()
	r.Handle(davPrefix, dav)
	r.Handle(davPrefix+"/*", dav)
	r.Handle("/mcp", s.mcpHandler())           // AI agents (agents.go)
	s.ncRoutes(r)                              // Nextcloud desktop client (nextcloud.go)
	s.moduleDeviceRoutes(r)                    // e-readers: /m/<id>, and music apps: /rest (modules.go)
	s.caldavRoutes(r)                          // calendar apps (caldav.go)
	r.Get("/cal/{token}", s.calendarLinkServe) // calendar subscription links (calendar_api.go)
	// Shares from other apps are received by the app's service worker
	// (web/public/share-target.js). One that reaches the server came before
	// the service worker was ready, and its files can't be kept here.
	r.Post("/share-target", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/share?missed=1", http.StatusSeeOther)
	})
	r.Handle("/*", s.appsAtRoot(spaHandler(s.Web)))
	return r
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	dbOK := s.DB.PingContext(r.Context()) == nil
	status := http.StatusOK
	if !dbOK {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{"ok": dbOK, "version": s.Version})
}

// ---- middleware ----

type ctxKey int

const userKey ctxKey = 0

func userFrom(r *http.Request) *auth.User { return r.Context().Value(userKey).(*auth.User) }

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.Sessions.Lookup(r.Context(), r)
		if err != nil {
			if errors.Is(err, auth.ErrNoSession) {
				fail(w, http.StatusUnauthorized, "not logged in")
				return
			}
			// The database didn't answer: not a logout, or the app would
			// show the login page to someone who is logged in.
			if r.Context().Err() == nil { // else the browser gave up on the request
				slog.Error("session lookup", "err", err)
			}
			fail(w, http.StatusServiceUnavailable, "Browsy is busy, try again in a moment")
			return
		}
		own := r.URL.Path == "/api/avatars/"+strconv.FormatInt(u.ID, 10)
		if !u.UsesWeb() && !own && !appsOnlyPath(r.URL.Path) && !s.onlyPath(u, r.URL.Path) {
			if u.Only != "" {
				fail(w, http.StatusForbidden, "your account can't use this part of Browsy")
				return
			}
			fail(w, http.StatusForbidden, "your account uses the apps only: the web app is off for you")
			return
		}
		w, r = s.throttle(w, r, u)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

// appsOnlyPath: what someone who may use the apps only can still do in the
// web app: their account (password, two-step login, passkeys, app
// passwords) and approving an app's login.
func appsOnlyPath(p string) bool {
	return p == "/api/me" || p == "/api/about" || strings.HasPrefix(p, "/api/me/") || strings.HasPrefix(p, "/api/client-login/")
}

// onlyPath: what someone who may use one module only can do besides.
func (s *Server) onlyPath(u *auth.User, p string) bool {
	return s.standsAlone(u.Only) && u.OnlyHas(u.Only) && strings.HasPrefix(path.Clean(p), "/api/m/"+u.Only+"/")
}

// requireApps refuses people who may use the web app only.
func requireApps(w http.ResponseWriter, r *http.Request) bool {
	if !userFrom(r).UsesApps() {
		fail(w, http.StatusForbidden, "your account uses the web app only: ask an admin to turn on the apps for you")
		return false
	}
	return true
}

func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !userFrom(r).IsAdmin() {
			fail(w, http.StatusForbidden, "admins only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfGuard requires a custom header on every state-changing API request.
// Browsers only let other sites send custom headers after a CORS preflight,
// which this server never approves, so a forged cross-site request fails.
func csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			// Bearer tokens aren't sent by browsers on their own, so requests
			// carrying one can't be forged cross-site.
			if r.Header.Get("X-Browsy") != "1" && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				fail(w, http.StatusForbidden, "missing X-Browsy header")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ---- helpers ----

// changed tells clients a folder's contents changed and updates the index.
// Clients hear about it twice: right away (folder listings read the disk) and
// once the index is refreshed (search, compare and usage read the index),
// if that changed it.
func (s *Server) changed(disk, dir string) {
	s.homeChanged(disk, dir)
	s.Jobs.Changed(disk, dir)
	go runSafe("index refresh", func() {
		changed, err := s.Index.Refresh(s.bg, disk, dir)
		if err != nil {
			slog.Warn("index refresh", "disk", disk, "dir", dir, "err", err)
		}
		if changed {
			s.Jobs.Changed(disk, dir)
		}
	})
}

type apiError struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, apiError{Error: msg})
}

func failErr(w http.ResponseWriter, err error) {
	if st := limitStatus(err); st != 0 {
		fail(w, st, err.Error())
		return
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fail(w, http.StatusNotFound, "not found")
	case errors.Is(err, fs.ErrExist):
		fail(w, http.StatusConflict, "already exists")
	case errors.Is(err, fsx.ErrNoFreeName):
		fail(w, http.StatusConflict, "the name is taken here and you can't add another")
	case errors.Is(err, fs.ErrPermission):
		fail(w, http.StatusForbidden, "permission denied on disk")
	case errors.Is(err, errClosedName):
		fail(w, http.StatusForbidden, errClosedName.Error())
	case errors.Is(err, context.Canceled): // they left before the answer
	default:
		slog.Error("request failed", "err", err)
		fail(w, http.StatusInternalServerError, "internal error")
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// throttleIP is the client address for counting failed logins. An IPv6
// client usually holds a whole /64, so that counts as one address.
func throttleIP(r *http.Request) string {
	ip := net.ParseIP(clientIP(r))
	if ip == nil || ip.To4() != nil {
		return clientIP(r)
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// crowdIP is the client address for caps on work anyone may start without
// logging in. An IPv6 client may hold a whole /48, so that counts as one.
func crowdIP(r *http.Request) string {
	ip := net.ParseIP(clientIP(r))
	if ip == nil || ip.To4() != nil {
		return clientIP(r)
	}
	return ip.Mask(net.CIDRMask(48, 128)).String() + "/48"
}

func (s *Server) audit(r *http.Request, action, disk, path string, detail any) {
	u, _ := r.Context().Value(userKey).(*auth.User)
	s.auditAs(u, action, disk, path, detail)
}

// auditAs is audit for work done for someone outside a request (u may be nil).
func (s *Server) auditAs(u *auth.User, action, disk, path string, detail any) {
	var uid any
	if u != nil {
		uid = u.ID
	}
	var dj any
	if detail != nil {
		b, _ := json.Marshal(detail)
		dj = string(b)
	}
	if _, err := s.DB.Exec(`INSERT INTO audit_log(user_id, action, disk_id, path, detail_json) VALUES (?,?,(SELECT id FROM disks WHERE name = ?),?,?)`,
		uid, action, disk, path, dj); err != nil {
		slog.Error("audit", "err", err)
	}
}
