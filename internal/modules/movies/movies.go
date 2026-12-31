// Package movies is a trial of a film library: films from the folders an
// admin chose, for the Jellyfin app on a TV. It answers the part of
// Jellyfin's API that app needs to list films and play them as they are;
// nothing is converted. The files are only read.
package movies

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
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
	module.Register(module.Module{ID: "movies", Name: "Movies", Migrations: sub, New: start})
}

// LookEvery is how often the library looks whether the file index changed. Tests shorten it.
var LookEvery = 5 * time.Second

type library struct {
	module.Host
	server  string // its id, to the apps
	ffprobe string // "" if there is none
	ffmpeg  string
	making  *module.Slots // what ffmpeg does at once
	parts   allParts

	wake  chan struct{}
	dirty atomic.Bool      // look again even if the index didn't change
	seen  map[string]int64 // disk → index version at the last look
	todo  atomic.Int64     // films still to be read

	codes   codes
	guesses *auth.Throttle // codes typed that weren't there
	tickets sync.Map       // an app's password → its ticket
	unknown unknown

	works   works.Works
	syncing sync.Mutex // while the lists change
	halfway time.Time  // until then a series is on its way to another folder (orderOne); under syncing
	online  online
	brings  brings
	words   wordsLogin
	trakt   trakt
	tvs     tvs
}

func start(h module.Host) (*module.Running, error) {
	l := &library{Host: h, wake: make(chan struct{}, 1), guesses: auth.NewThrottle(10, 15*time.Minute), brings: brings{wrong: auth.NewThrottle(10, 15*time.Minute)}}
	l.works.Queue, l.works.Kinds = h.Queue, workKinds
	l.ffprobe, _ = exec.LookPath("ffprobe")
	l.ffmpeg, _ = exec.LookPath("ffmpeg")
	l.making = module.NewSlots(8, 4)
	l.clearParts()
	l.trakt.wake = make(chan struct{}, 1)
	l.online.wake, l.online.pictures = make(chan struct{}, 1), make(chan struct{}, 4)
	if lang, err := l.setting(context.Background(), "language"); err != nil {
		return nil, err
	} else if lang != "" {
		l.online.lang.Store(lang)
	}
	if err := l.DB().QueryRow(`SELECT id FROM movies_server`).Scan(&l.server); err != nil {
		return nil, err
	}
	return &module.Running{
		Alone:       true,
		Routes:      l.routes,
		AdminRoutes: l.adminRoutes,
		AppPath:     "jellyfin",
		AppRoutes:   l.appRoutes,
		AppAtRoot:   atRoot,
		Moved:       l.moved,
		Linked:      l.linkedName,
		Tools:       l.tools(),
		Suggests:    l.suggests(),
		LinkRoutes:  l.linkRoutes,
		Run: func(ctx context.Context) {
			go module.Every(ctx, min(tellEvery, TellAfter), nil, func() { l.tellNews(ctx) })
			go module.Every(ctx, SendEvery, l.trakt.wake, func() { l.sendTrakt(ctx) })
			go module.Every(ctx, onlineEvery, l.online.wake, func() {
				l.lookOnline(ctx)
				l.tidyPictures()
			})
			module.Every(ctx, LookEvery, l.wake, func() { l.look(ctx) })
		},
	}, nil
}

// changed makes the library look again now.
func (l *library) changed() {
	l.dirty.Store(true)
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// look brings the library up to date, if anything happened.
func (l *library) look(ctx context.Context) {
	folders, err := l.folders(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("movies: sync", "err", err)
		}
		return
	}
	dirty := l.dirty.Swap(false)
	now := map[string]int64{}
	for _, f := range folders {
		v := l.IndexVersion(f.Disk)
		now[f.Disk] = v
		if old, ok := l.seen[f.Disk]; !ok || old != v {
			dirty = true
		}
	}
	if !dirty {
		return
	}
	if err := l.sync(ctx, folders); err != nil {
		if ctx.Err() == nil {
			slog.Warn("movies: sync", "err", err)
		}
		l.seen = nil // all of it again
		return
	}
	l.seen = now
	l.askSoon()
}
