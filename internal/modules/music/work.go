package music

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// Long work on the library: it goes on in Browsy's queue after the person has
// left the page, and what they add meanwhile joins it. What failed is kept to
// be shown until the next of its kind.

const (
	workCopies = "copies"
	workInside = "inside"
	workNames  = "names"
	workSave   = "save"
	workAlbums = "look-albums"
	workLyrics = "look-lyrics"

	workShown = 1000 // of what waits, for the page
)

var workTitles = map[string]string{
	workCopies: "Songs that are there twice, to the trash",
	workInside: "Save details inside the songs",
	workNames:  "Write names in one way",
	workSave:   "Save the details found",
	workAlbums: "Look up covers, years and genres",
	workLyrics: "Look up lyrics",
}

// step is one thing to do; key is how the page knows it.
type step struct {
	key string
	do  func(c *call) error
}

type work struct {
	open    bool // takes more
	on      module.Work
	todo    []step
	done    int
	failed  map[string]string
	stopped bool   // before all was done
	first   string // the first thing that went wrong
}

type works struct {
	sync.Mutex
	of map[string]*work // kind and person
}

// errStop ends the work: going on would make it worse.
type errStop struct{ error }

func (w *works) get(kind string, user int64) *work { return w.of[fmt.Sprint(kind, " ", user)] }

// queue does steps in the background, together with those of this kind that
// are going on. Those that wait already aren't added again. between, if any,
// runs now and then and at the end.
func (c *call) queue(kind string, steps []step, between func(context.Context) error) int {
	lane := "changes"
	if kind == workAlbums || kind == workLyrics {
		lane = kind // hours, and mostly waiting for an answer
	}
	c.works.Lock()
	defer c.works.Unlock()
	w := c.works.get(kind, c.user.ID)
	if w != nil && w.on != nil {
		if _, err := w.on.Request(); err != nil {
			w = nil // stopped, and ending
		}
	}
	had := map[string]bool{}
	if w != nil && w.open {
		for _, s := range w.todo {
			had[s.key] = true
		}
	}
	steps = slices.DeleteFunc(steps, func(s step) bool {
		was := had[s.key]
		had[s.key] = true
		return was
	})
	if len(steps) == 0 {
		return 0
	}
	if w != nil && w.open {
		w.todo = append(w.todo, steps...)
		for _, s := range steps {
			delete(w.failed, s.key)
		}
		return len(steps)
	}
	w = &work{open: true, todo: steps, failed: map[string]string{}}
	if c.works.of == nil {
		c.works.of = map[string]*work{}
	}
	c.works.of[fmt.Sprint(kind, " ", c.user.ID)] = w
	l := c.library
	l.Queue(c.r, lane, kind, workTitles[kind], func(on module.Work) error { return l.work(w, on, between) })
	return len(steps)
}

func (l *library) work(w *work, on module.Work, between func(context.Context) error) (err error) {
	defer func() { // also if a step crashes
		l.works.Lock()
		w.open, w.stopped, w.todo = false, len(w.todo) > 0, nil
		l.works.Unlock()
	}()
	l.works.Lock()
	w.on = on
	l.works.Unlock()
	tidied, said := time.Now(), 0
	tidy := func(ctx context.Context) {
		if between == nil {
			return
		}
		if err := between(context.WithoutCancel(ctx)); err != nil {
			slog.Warn("music: work", "err", err)
		}
		tidied = time.Now()
	}
	defer func() { tidy(context.Background()) }()
	for {
		l.works.Lock()
		if len(w.todo) == 0 {
			w.open = false
			n, first := len(w.failed), w.first
			l.works.Unlock()
			switch {
			case n == 1:
				return errors.New(first)
			case n > 1:
				return fmt.Errorf("%d didn’t work: %s", n, first)
			}
			return nil
		}
		s, steps := w.todo[0], w.done+len(w.todo)
		l.works.Unlock()
		if steps != said {
			on.Steps(steps)
			said = steps
		}
		r, err := on.Request()
		if err != nil {
			return err
		}
		c := &call{library: l, r: r, q: r.URL.Query()}
		if err = c.scope(); err == nil {
			err = s.do(c)
		}
		if r.Context().Err() != nil && err != nil {
			return r.Context().Err()
		}
		if stop := (errStop{}); errors.As(err, &stop) {
			return stop.error
		}
		l.works.Lock()
		w.todo = w.todo[1:]
		w.done++
		if err != nil {
			w.failed[s.key] = c.why(err)
			w.first = cmp.Or(w.first, w.failed[s.key])
		}
		l.works.Unlock()
		on.Step()
		if time.Since(tidied) > 30*time.Second {
			tidy(r.Context())
		}
	}
}

// why is what went wrong, in words for people.
func (c *call) why(err error) string {
	var no sayNo
	var not apiError
	if errors.As(err, &no) || errors.As(err, &not) {
		return err.Error()
	}
	slog.Warn("music: work", "err", err)
	return "it didn’t work, the log says why"
}

// workNow is what of one kind waits and what failed, for its page.
func (c *call) workNow() (any, error) {
	kind := c.q.Get("kind")
	if workTitles[kind] == "" {
		return nil, sayNo{http.StatusBadRequest, "not understood"}
	}
	c.works.Lock()
	defer c.works.Unlock()
	left, failed := []string{}, map[string]string{}
	n, stopped := 0, false
	if w := c.works.get(kind, c.user.ID); w != nil {
		n, stopped = len(w.todo), w.stopped
		for _, s := range w.todo[:min(n, workShown)] {
			left = append(left, s.key)
		}
		for k, why := range w.failed {
			failed[k] = why
		}
	}
	return obj{"left": left, "n": n, "failed": failed, "stopped": stopped}, nil
}
