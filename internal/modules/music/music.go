// Package music is the music library: songs from the folders an admin chose,
// by artist, album and genre, with each person's own stars, ratings, plays
// and playlists. It speaks Subsonic, so music apps on phones and computers
// can use it, and other programs that look after music (taggers,
// downloaders) can too. The files stay where they are, and are only read:
// what people put right about songs is kept here.
package music

import (
	"context"
	"embed"
	"io/fs"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/module/works"
)

//go:embed migrations/*.sql
var migrations embed.FS

func init() {
	sub, _ := fs.Sub(migrations, "migrations")
	module.Register(module.Module{ID: "music", Name: "Music", Migrations: sub, New: start})
}

// LookEvery is how often the library looks whether the file index changed. Tests shorten it.
var LookEvery = 5 * time.Second

// sweepEvery is how often every file is looked at, for disks that can't tell
// that a file was written to.
const sweepEvery = 12 * time.Hour

type library struct {
	module.Host
	wake chan struct{}
	mu   sync.Mutex // one sync at a time

	seen  map[string]int64 // disk → index version at the last sync
	swept time.Time        // when every file was last looked at

	known atomic.Pointer[[]folder] // the library's folders, for touched

	ask     sync.Mutex
	dirty   bool           // look again even if the index didn't change
	sweep   bool           // look at every file again
	reread  bool           // and read them all
	folders map[place]bool // folders whose files were written to

	scanned    atomic.Int64 // when the last sync ended, unix ms
	busy       atomic.Bool
	todo, done atomic.Int64 // files to read in this sync, and read

	ffmpeg  string // "" if there is none
	making  *module.Slots
	waves   *module.Slots
	playing nowPlaying
	brings  brings
	brainz  brainz
	about   about
	works   works.Works
	editing sync.Mutex    // one change of details at a time
	wrote   sync.Map      // place → size and time of files whose details were written here
	asks    *module.Slots // questions to other places going on
}

func start(h module.Host) (*module.Running, error) {
	l := &library{Host: h, wake: make(chan struct{}, 1), folders: map[place]bool{}, making: module.NewSlots(4, 2), waves: module.NewSlots(2, 1),
		brainz: brainz{wake: make(chan struct{}, 1), now: make(chan nowThere, 50)}, about: about{turn: make(chan struct{}, 1), wake: make(chan struct{}, 1)}, asks: module.NewSlots(4, 2),
		brings: brings{wrong: auth.NewThrottle(10, 15*time.Minute)}}
	l.works.Queue, l.works.Kinds, l.works.Said = h.Queue, workKinds, said
	l.ffmpeg, _ = exec.LookPath("ffmpeg")
	if _, err := l.allFolders(context.Background()); err != nil {
		return nil, err
	}
	return &module.Running{
		Routes:      l.routes,
		AdminRoutes: l.adminRoutes,
		Linked:      l.linkedName,
		LinkRoutes:  l.linkRoutes,
		AppPath:     "rest",
		AppRoutes:   l.appRoutes,
		Moved:       l.moved,
		Touched:     l.touched,
		Tools:       l.tools(),
		Suggests:    l.suggests(),
		Songs:       l.forApps(),
		Run: func(ctx context.Context) {
			l.sendPlays(ctx)
			l.askAbout(ctx)
			module.Every(ctx, LookEvery, l.wake, func() { l.look(ctx) })
		},
	}, nil
}

func (l *library) wakeUp() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// changed makes the library look again now: at what the index says, at every
// file (sweep), or reading every one again (reread).
func (l *library) changed(sweep, reread bool) {
	l.ask.Lock()
	l.dirty = true
	l.sweep = l.sweep || sweep
	l.reread = l.reread || reread
	l.ask.Unlock()
	l.wakeUp()
}

// touched: something wrote to the files in a folder. A tagger that puts a
// song's date back leaves no other trace.
func (l *library) touched(disk, dir string) {
	if fs := l.known.Load(); fs == nil || !inside(*fs, disk, dir) {
		return
	}
	l.ask.Lock()
	l.folders[place{disk, dir}] = true
	l.ask.Unlock()
	l.wakeUp()
}
