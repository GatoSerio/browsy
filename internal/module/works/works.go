// Package works is long work, done step by step in Browsy's queue: it goes on
// after the person has left the page, and what they add meanwhile joins it.
// What failed is kept to be shown until the next of its kind.
package works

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

const shown = 1000 // of what waits, for the page

// Step is one thing to do; Key is how the page knows it.
type Step struct {
	Key string
	Do  func(r *http.Request) error
}

// Kind is a sort of work. Those with the same Lane wait for each other.
type Kind struct{ Title, Lane string }

// Say is an error in words for people.
type Say string

func (s Say) Error() string { return string(s) }

// Stop ends the work: going on would make it worse.
type Stop struct{ Err error }

func (s Stop) Error() string { return s.Err.Error() }

type Works struct {
	Queue func(r *http.Request, lane, kind, title string, do func(module.Work) error)
	Kinds map[string]Kind
	// Said is what an error says to people, if it is meant for them. Say
	// always is.
	Said func(error) (string, bool)

	mu sync.Mutex
	of map[string]*work // kind and person
}

type work struct {
	open    bool // takes more
	on      module.Work
	todo    []Step
	done    int
	failed  map[string]string
	stopped bool   // before all was done
	first   string // the first thing that went wrong
}

func at(kind string, user int64) string { return fmt.Sprint(kind, " ", user) }

// Add does steps in the background, together with those of this kind that are
// going on. Those that wait already aren't added again. between, if any, runs
// now and then and at the end. It says how many were added.
func (ws *Works) Add(r *http.Request, user int64, kind string, steps []Step, between func(context.Context) error) int {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	w := ws.of[at(kind, user)]
	if w != nil && w.on != nil {
		if _, err := w.on.Request(); err != nil {
			w = nil // stopped, and ending
		}
	}
	had := map[string]bool{}
	if w != nil && w.open {
		for _, s := range w.todo {
			had[s.Key] = true
		}
	}
	steps = slices.DeleteFunc(steps, func(s Step) bool {
		was := had[s.Key]
		had[s.Key] = true
		return was
	})
	if len(steps) == 0 {
		return 0
	}
	if w != nil && w.open {
		w.todo = append(w.todo, steps...)
		for _, s := range steps {
			delete(w.failed, s.Key)
		}
		return len(steps)
	}
	w = &work{open: true, todo: steps, failed: map[string]string{}}
	if ws.of == nil {
		ws.of = map[string]*work{}
	}
	ws.of[at(kind, user)] = w
	k := ws.Kinds[kind]
	ws.Queue(r, k.Lane, kind, k.Title, func(on module.Work) error { return ws.run(w, on, between) })
	return len(steps)
}

func (ws *Works) run(w *work, on module.Work, between func(context.Context) error) error {
	defer func() { // also if a step crashes
		ws.mu.Lock()
		w.open, w.stopped, w.todo = false, len(w.todo) > 0, nil
		ws.mu.Unlock()
	}()
	ws.mu.Lock()
	w.on = on
	ws.mu.Unlock()
	tidied, said := time.Now(), 0
	tidy := func(ctx context.Context) {
		if between == nil {
			return
		}
		if err := between(context.WithoutCancel(ctx)); err != nil {
			slog.Warn("work", "err", err)
		}
		tidied = time.Now()
	}
	defer func() { tidy(context.Background()) }()
	for {
		ws.mu.Lock()
		if len(w.todo) == 0 {
			w.open = false
			n, first := len(w.failed), w.first
			ws.mu.Unlock()
			switch {
			case n == 1:
				return errors.New(first)
			case n > 1:
				return fmt.Errorf("%d didn’t work: %s", n, first)
			}
			return nil
		}
		s, steps := w.todo[0], w.done+len(w.todo)
		ws.mu.Unlock()
		if steps != said {
			on.Steps(steps)
			said = steps
		}
		r, err := on.Request()
		if err != nil {
			return err
		}
		err = s.Do(r)
		if r.Context().Err() != nil && err != nil {
			return r.Context().Err()
		}
		if stop := (Stop{}); errors.As(err, &stop) {
			return stop.Err
		}
		ws.mu.Lock()
		w.todo = w.todo[1:]
		w.done++
		if err != nil {
			w.failed[s.Key] = ws.Why(err)
			w.first = cmp.Or(w.first, w.failed[s.Key])
		}
		ws.mu.Unlock()
		on.Step()
		if time.Since(tidied) > 30*time.Second {
			tidy(r.Context())
		}
	}
}

// Why is what went wrong, in words for people.
func (ws *Works) Why(err error) string {
	var say Say
	if errors.As(err, &say) {
		return string(say)
	}
	if ws.Said != nil {
		if s, ok := ws.Said(err); ok {
			return s
		}
	}
	slog.Warn("work", "err", err)
	return "it didn’t work, the log says why"
}

// Now is what waits and what failed, by the keys of the steps.
type Now struct {
	Left    []string          `json:"left"` // the first of them
	N       int               `json:"n"`
	Failed  map[string]string `json:"failed"`
	Stopped bool              `json:"stopped"`
}

// Now tells how the work of one kind goes; not ok if there is no such kind.
func (ws *Works) Now(user int64, kind string) (now Now, ok bool) {
	if _, ok := ws.Kinds[kind]; !ok {
		return now, false
	}
	ws.mu.Lock()
	defer ws.mu.Unlock()
	now = Now{Left: []string{}, Failed: map[string]string{}}
	if w := ws.of[at(kind, user)]; w != nil {
		now.N, now.Stopped = len(w.todo), w.stopped
		for _, s := range w.todo[:min(now.N, shown)] {
			now.Left = append(now.Left, s.Key)
		}
		for k, why := range w.failed {
			now.Failed[k] = why
		}
	}
	return now, true
}

const (
	silentMost = 3 // in a row, and it rests
	restMost   = 6 // rests in a row, and it stops
)

// Rest is how long looking up rests when nobody answers. Tests shorten it.
var Rest = 5 * time.Minute

// Rests counts how often in a row nobody answered. Asking on would only make
// it worse.
type Rests struct{ silent, taken int }

// Silent: nobody answered now. It may take a while, and gives an error if the
// work is to end.
func (x *Rests) Silent(ctx context.Context) error {
	if x.silent++; x.silent < silentMost {
		return nil
	}
	if x.taken++; x.taken > restMost {
		return Stop{Say("nobody answers, try again later")}
	}
	x.silent = 0
	select {
	case <-ctx.Done():
	case <-time.After(Rest):
	}
	return ctx.Err()
}

// Answered: somebody did.
func (x *Rests) Answered() { *x = Rests{} }
