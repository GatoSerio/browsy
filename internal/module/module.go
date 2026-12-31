// Package module is how optional parts of Browsy (a book library, later a
// music server…) plug into it. A module is a Go package that registers
// itself; it is compiled in, but does nothing until its ID is listed in
// BROWSY_MODULES: no routes, no background work, no tables.
//
// A module reaches Browsy only through Host, so adding one doesn't change
// the rest of the program. It runs inside Browsy with all of Browsy's own
// rights: only compile in modules you trust. See docs/modules.md.
package module

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"time"

	"github.com/GatoSerio/browsy/internal/notify"
	"github.com/go-chi/chi/v5"
)

// Module describes one module. ID is its name in BROWSY_MODULES, in its
// routes (/api/m/<ID>) and in front of its tables (<ID>_…).
type Module struct {
	ID   string
	Name string // shown to people
	// Migrations holds NNNN_name.sql files at its top, applied in order the
	// first time the module is on. May be nil.
	Migrations fs.FS
	// New starts the module: its tables are there. An error leaves it off;
	// Browsy itself carries on.
	New func(Host) (*Running, error)
	// Commands are jobs run in a process of their own (see Command): work
	// on files from strangers that could crash or never end.
	Commands map[string]func() error
}

// Running is a module that is on. Every field may be nil.
type Running struct {
	// Alone: its pages need nothing of Browsy but its own Routes, so that an
	// admin can let someone use it and nothing else.
	Alone bool
	// Routes adds routes under /api/m/<ID>, for people who are logged in.
	Routes func(chi.Router)
	// AdminRoutes adds routes under /api/m/<ID>/admin, for admins.
	AdminRoutes func(chi.Router)
	// DeviceRoutes adds routes under /m/<ID>, for e-readers and apps that
	// can't use the web app. Nobody has logged in there: each handler asks
	// Host.Device who it is. Only GET and HEAD: they have no protection
	// against forged requests.
	DeviceRoutes func(chi.Router)
	// Shortcut is a short address that leads to /m/<ID>/, for typing on a
	// device: "kobo" for /kobo. Add it to navigateFallbackDenylist in
	// web/vite.config.ts.
	Shortcut string
	// AppRoutes adds routes under /<AppPath>, for apps with a protocol of
	// their own that says where it lives (Subsonic: /rest). Nobody has logged
	// in there: each handler asks Host.App who it is, and must believe
	// nothing else (no cookie), so POST is safe too. Add AppPath to
	// navigateFallbackDenylist in web/vite.config.ts.
	AppPath   string
	AppRoutes func(chi.Router)
	// AppAtRoot has what such an app asks for when it is given Browsy's
	// address alone: the first part of the address, or the first two, in
	// small letters. AppRoutes answers these too, if they are nothing else.
	AppAtRoot []string
	// Linked says what a share link to one of the module's things (item, as
	// the module names it) is called, for the person asking: the one making
	// it or, each time someone opens it, the one who made it. ErrNoLink if
	// they may not share it, fs.ErrNotExist if it isn't there.
	Linked func(r *http.Request, item string) (name string, err error)
	// LinkRoutes adds routes under /api/s/<token>/m, for strangers with a
	// link. To Host, the request is from the person who made the link, so
	// only show what Host.Link names, and of that only what Host.Linkable
	// lets them share. Only GET and HEAD.
	LinkRoutes func(chi.Router)
	// Run works in the background until ctx ends. If it crashes, it is
	// started again after a minute.
	Run func(ctx context.Context)
	// Moved is told that a file or folder was renamed or moved through
	// Browsy, before the file index knows. Changes made outside Browsy only
	// show in the index (Host.Files).
	Moved func(fromDisk, from, toDisk, to string)
	// Touched is told that something happened to the files right inside a
	// folder, even when the index shows no difference: a program can write
	// new tags into a song and put its old date back. Not on disks that
	// can't tell (network disks). It must return at once.
	Touched func(disk, dir string)
	// Tools are what AI agents may do (agent.go), and Suggests, by kind, what
	// they may suggest.
	Tools    []Tool
	Suggests map[string]Suggests
	// Songs is for a module with songs, so that other modules' apps can play
	// them too.
	Songs *Songs
}

// User is the person making a request.
type User struct {
	ID    int64
	Name  string
	Admin bool
}

// File is a file in Browsy's index.
type File struct {
	Disk, Path  string
	Size, MTime int64 // bytes, unix seconds
}

// Why Host.Save didn't replace a file.
var (
	ErrChanged   = errors.New("the file changed meanwhile")
	ErrNoVersion = errors.New("the file as it was couldn't be kept")
)

// ErrNoLink is why Linked says no.
var ErrNoLink = errors.New("you can't make links to anything in it")

// Refused is a rule of the person's that stops something, in words for them.
type Refused string

func (e Refused) Error() string { return string(e) }

// Link is a share link to one of the module's things.
type Link struct {
	ID                 int64
	Item, Label, URL   string
	Made, Ends, Viewed time.Time // Ends and Viewed: zero for never
	Views              int64
}

// ErrMailTooBig is why Host.Mail didn't send.
var ErrMailTooBig = notify.ErrTooBig

// Attachment is a file sent by e-mail. Name is plain letters.
type Attachment = notify.Attachment

// Notice is what Host.Tell shows. Path is the page a press on it opens; one
// with the same Tag takes the other's place.
type Notice struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Path  string `json:"path"`
	Tag   string `json:"tag"`
}

// Work is a piece of work going on in the queue (Host.Queue).
type Work interface {
	// Steps says how many there are; more can come meanwhile.
	Steps(n int)
	// Step says that one is over.
	Step()
	// Request is one to act with as the person who asked, with the rights
	// they have now. An error if the work was stopped, or they are no longer
	// let in: end with it.
	Request() (*http.Request, error)
}

// Host is what Browsy offers a module.
//
// Folder, Readable, CanRead and CanWrite apply the person's access. Files
// and Open don't, as they serve background work for nobody in particular:
// what comes from them must be filtered before it is shown to anyone.
type Host interface {
	DB() *sql.DB
	User(r *http.Request) User
	// Who is the id of the person a request's context belongs to; 0 for work
	// in the background.
	Who(ctx context.Context) int64

	// Readable is an SQL condition for the rows of a table with columns disk
	// and path, under the alias f, that the person may read.
	Readable(r *http.Request) (cond string, args []any, err error)
	CanRead(r *http.Request, disk, path string) bool
	CanWrite(r *http.Request, disk, path string) bool
	// Folder checks that a folder exists and the person may read it, and
	// returns its path as it is on the disk. If not, it has answered.
	Folder(w http.ResponseWriter, r *http.Request, disk, path string) (string, bool)

	// Files lists the indexed files inside a folder ("" for the whole disk)
	// with one of the given extensions (".epub"), hidden ones left out.
	Files(ctx context.Context, disk, dir string, exts []string) ([]File, error)
	// IndexVersion changes whenever the index of a disk does.
	IndexVersion(disk string) int64
	// Open opens a regular file for reading. Links are refused.
	Open(disk, path string) (*os.File, error)

	// Look reads a folder again now, for one that can't tell of its changes
	// by itself (a network disk).
	Look(ctx context.Context, disk, dir string) error
	// Move moves or renames one file as the person asking, making the
	// folders it needs. What belongs to it in Browsy goes along. It never
	// replaces a file (fs.ErrExist). Between disks the file is copied and
	// the original goes to the trash.
	Move(r *http.Request, disk, from, toDisk, to string) error
	// Save writes a file as the person asking, all at once: nobody sees it
	// half done. was nil makes a new one, and never replaces (fs.ErrExist).
	// Else the file must still be as was says (ErrChanged), and is kept
	// among its versions (ErrNoVersion if it can't be).
	Save(r *http.Request, disk, path string, was *File, src io.Reader, size int64) error
	// Trash moves one file to its disk's trash, as the person asking.
	Trash(r *http.Request, disk, path string) error
	// RemoveEmpty removes the folder dir if nothing is in it, and then the
	// ones above it, up to but not including stop. Folders someone was given
	// access to, or shared, stay.
	RemoveEmpty(r *http.Request, disk, dir, stop string)
	// Audience tells who can open or change what is in a folder, which need
	// not exist yet: for two places where it differs, a file moved from one
	// to the other is seen by other people.
	Audience(ctx context.Context, disk, dir string) (string, error)
	// Readers are the ids of who can open a file, in order, without admins,
	// who can open all.
	Readers(ctx context.Context, disk, path string) ([]int64, error)

	// Thumb answers with a file's small picture, if the person may read it.
	Thumb(w http.ResponseWriter, r *http.Request, disk, path string)
	// Picture shows a file to the agent asking, if its key may have pictures:
	// nine frames of a video, spread over it, a page of a PDF (from 1), or
	// the file's small picture. There may be none: a Refused.
	Picture(r *http.Request, disk, path string, page int) ([]byte, error)
	// CacheDir is a folder for files that may go at any time.
	CacheDir() (string, error)

	// Device finds who a request to DeviceRoutes is from: an app password
	// sent with it (HTTP Basic), or one kept by KeepDevice. Carry on with
	// the writer and request it returns. If nobody, it has not answered.
	Device(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request, bool)
	// AskPassword answers 401, for apps that then send an app password.
	AskPassword(w http.ResponseWriter)
	// NewDevice makes the person an app password that opens only this
	// module's DeviceRoutes. They see it, and can revoke it, in Account. If
	// it can't (they must give their password again), it has answered.
	NewDevice(w http.ResponseWriter, r *http.Request, name string) (password string, ok bool)
	// NewApp is NewDevice for a protocol whose apps never send the password
	// itself, only a sum made from it (Subsonic): Browsy keeps it where it
	// can read it back, sealed with a key that isn't in the database.
	NewApp(w http.ResponseWriter, r *http.Request, name string) (password string, ok bool)
	// App finds who a request to AppRoutes is from, by what the app sent:
	// name and password; name and proof, which says whether a password made
	// by NewApp is the one the app knows; or a password alone (an API key).
	// Carry on with the writer and request it returns. If nobody, it has not
	// answered.
	App(w http.ResponseWriter, r *http.Request, name, password string, proof func(password string) bool) (http.ResponseWriter, *http.Request, bool)
	// Seal makes a secret the module must read back (a token for another
	// service) safe to keep in its tables: a copy of the database alone
	// doesn't give it away. Unseal reads it, with the same words for what it
	// is; it fails if the key was lost.
	Seal(secret, what string) (string, error)
	Unseal(sealed, what string) (string, error)
	// KeepDevice makes the browser asking keep an app password from
	// NewDevice, in a cookie.
	KeepDevice(w http.ResponseWriter, r *http.Request, password string)
	// From is the address a request comes from, its network (for limits on
	// what strangers may start), and whether that is at home.
	From(r *http.Request) (ip, network string, home bool)

	// MailFrom is the address Browsy sends e-mail from; "" if an admin
	// hasn't set it up.
	MailFrom(ctx context.Context) string
	// Mail sends one e-mail, with a file or nil. It waits until the mail
	// server has it all. ErrMailTooBig if that server says so.
	Mail(ctx context.Context, to, subject, body string, file *Attachment) error
	// Tell shows a notice on the devices where the person turned them on,
	// also with Browsy closed, and says how many it went to. What it says is
	// not translated: write it in their language.
	Tell(ctx context.Context, user int64, n Notice) (devices int, err error)

	// Link is the item a request to LinkRoutes is for. LinkDownloaded counts
	// a download of it.
	Link(r *http.Request) string
	LinkDownloaded(r *http.Request)
	// Linkable tells which files the person may show to strangers with a
	// link, and whether they may make links at all. What was only shared
	// with them they may not.
	Linkable(r *http.Request) (may func(disk, path string) bool, on bool)
	// MakeLink makes the person a link to item, that ends then (never, if
	// zero); label is "" for the name Linked gives. The web app makes its own
	// at /api/shares, with module and path. Links are the person's that work
	// now, the newest first. Refused if their rules don't let them,
	// fs.ErrNotExist if there is no such link.
	MakeLink(r *http.Request, item, label string, ends time.Time) (Link, error)
	Links(r *http.Request) ([]Link, error)
	ChangeLink(r *http.Request, id int64, label *string, ends *time.Time) error
	DropLink(r *http.Request, id int64) error
	// LinksFollow makes everyone's links to an item lead to another: it is
	// the same thing under a new name.
	LinksFollow(ctx context.Context, from, to string) error

	// Queue does work for the person asking after they have left, also with
	// Browsy closed. They see it in the bar at the bottom, with its title (in
	// languages/server.json), and can stop it. kind is a word for the web app,
	// which has it as the job's type, "m:<module>:<kind>". Work in one lane
	// goes one at a time. do is called even if it was stopped before its turn;
	// it is lost if Browsy restarts, so each step should be whole by itself.
	Queue(r *http.Request, lane, kind, title string, do func(Work) error)

	// Suggest puts what an agent would change on the person's list, under one
	// title and reason. r is the agent's request, and kind one of Suggests.
	// Things that wait there already, or that the person said no to, are left
	// out: it says which, and how many are new.
	Suggest(r *http.Request, kind, title, why string, items []Suggested) (added int, not []NotSuggested, err error)

	// Players are the devices the person asking has Browsy open on, and
	// TellPlayer has one of them play things of this module, or stop. What it
	// can't do is a Refused.
	Players(r *http.Request) []Player
	TellPlayer(r *http.Request, id string, what Tell) (Player, error)
	// AddPlayer adds a device of the person asking that isn't a page of
	// Browsy, such as a TV. do has it do something, and answers with what it
	// says then. Call say when what it plays changes, and leave when it goes.
	AddPlayer(r *http.Request, id, name string, do func(context.Context, Tell) (Player, error)) (say func(Player), leave func())
	// Songs are those of the module that has them; nil if there is none, or
	// the person may not use it.
	Songs(r *http.Request) *Songs

	Audit(r *http.Request, action, disk, path string, detail any)

	JSON(w http.ResponseWriter, status int, v any)
	Fail(w http.ResponseWriter, status int, msg string)
	Error(w http.ResponseWriter, err error) // logs it and answers with its status
	// Read reads a JSON body into v. If it can't, it has answered.
	Read(w http.ResponseWriter, r *http.Request, v any) bool
}

var (
	registry = map[string]Module{}
	validID  = regexp.MustCompile(`^[a-z][a-z0-9]{1,30}$`)
)

// Register makes a module available. Call it from the package's init.
func Register(m Module) {
	if !validID.MatchString(m.ID) || m.New == nil {
		panic("module: bad module " + m.ID)
	}
	if _, dup := registry[m.ID]; dup {
		panic("module: registered twice: " + m.ID)
	}
	registry[m.ID] = m
}

// Get returns a registered module.
func Get(id string) (Module, bool) { m, ok := registry[id]; return m, ok }

// IDs lists the registered modules, sorted.
func IDs() []string {
	out := make([]string, 0, len(registry))
	for id := range registry {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Command prepares one of a module's Commands to run as a process: this
// same program, without its environment. The caller sets Stdin and Stdout.
func Command(ctx context.Context, id, name string) (*exec.Cmd, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, "module", id, name)
	cmd.Env = []string{} // it needs none of Browsy's settings and secrets
	cmd.WaitDelay = 5 * time.Second
	return cmd, nil
}

// RunCommand is the other side: it runs the command that args (os.Args)
// name. ran is false if they don't name one.
func RunCommand(args []string) (ran bool, err error) {
	if len(args) != 4 || args[1] != "module" {
		return false, nil
	}
	fn := registry[args[2]].Commands[args[3]]
	if fn == nil {
		return false, nil
	}
	return true, fn()
}

// Every calls fn now, and then each time d has passed or wake receives,
// until ctx ends.
func Every(ctx context.Context, d time.Duration, wake <-chan struct{}, fn func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for ctx.Err() == nil {
		fn()
		select {
		case <-ctx.Done():
		case <-t.C:
		case <-wake:
		}
	}
}
