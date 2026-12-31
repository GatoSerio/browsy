// Package books is the book library: e-books, audiobooks and PDFs from the
// folders an admin chose, by title, author and series, with shelves of each
// person's own. The files stay where they are; people see the books they
// can read a file of.
package books

import (
	"context"
	"embed"
	"io/fs"
	"sync"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/module/works"
)

//go:embed migrations/*.sql
var migrations embed.FS

func init() {
	sub, _ := fs.Sub(migrations, "migrations")
	module.Register(module.Module{ID: "books", Name: "Books", Migrations: sub, New: start,
		Commands: map[string]func() error{"kepub": kepubCommand, "unmobi": unmobiCommand, "kobomarks": koboMarksCommand,
			"unrar":       func() error { return unrarCommand(false) },
			"unrar-first": func() error { return unrarCommand(true) }}})
}

// LookEvery is how often the library looks whether the file index changed. Tests shorten it.
var LookEvery = 5 * time.Second

type library struct {
	module.Host
	wake  chan struct{}
	dirty atomic.Bool      // look again even if the index didn't change
	mu    sync.Mutex       // one sync at a time
	seen  map[string]int64 // disk → index version at the last sync

	pairs      pairs         // e-readers waiting to be connected
	converting *module.Slots // room for conversions at one time
	covering   *module.Slots // for covers
	asks       *module.Slots // and for questions to online sources
	works      works.Works

	mail mailer
	kobo koboSync
	dict dictionary // words looked up lately

	todo, done atomic.Int64 // files to read in this sync, and read
}

func start(h module.Host) (*module.Running, error) {
	l := &library{Host: h, wake: make(chan struct{}, 1), converting: module.NewSlots(2, 1), covering: module.NewSlots(2, 1), asks: module.NewSlots(6, 3)}
	l.works.Queue, l.works.Kinds = h.Queue, workKinds
	return &module.Running{
		Routes:      l.routes,
		AdminRoutes: l.adminRoutes,
		// /kobo is short to type on an e-reader.
		DeviceRoutes: l.deviceRoutes,
		Shortcut:     "kobo",
		AppPath:      koboSyncAt,
		AppRoutes:    l.koboSyncRoutes,
		Moved:        l.moved,
		Tools:        l.tools(),
		Suggests:     l.suggests(),
		Run: func(ctx context.Context) {
			go module.Every(ctx, time.Minute, nil, func() { l.lookIncoming(ctx) })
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
