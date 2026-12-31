package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/jobs"
)

func (s *Server) jobsList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	writeJSON(w, http.StatusOK, s.Jobs.List(u.ID, u.IsAdmin()))
}

func (s *Server) jobCancel(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	if !s.Jobs.Cancel(chi.URLParam(r, "id"), u.ID, u.IsAdmin()) {
		fail(w, http.StatusNotFound, "no such job")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// eventsPing is how often an event stream is kept alive and its login
// checked; eventsCheck is how old that check may be when an event is sent.
var (
	eventsPing  = 25 * time.Second
	eventsCheck = 2 * time.Second
)

// events streams job progress and folder changes with Server-Sent Events.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	u := userFrom(r)
	// Changes in closed folders would give their names and activity away.
	canSee := func(disk, dir string) bool { return s.permsFor(u).Shows(disk, dir) }
	ch, unsubscribe := s.Jobs.Subscribe(u.ID, u.IsAdmin(), canSee)
	defer unsubscribe()
	q := r.URL.Query()
	if leave, ok := s.players.join(&playerTab{user: u.ID, device: q.Get("device"), tab: q.Get("tab")}, browserName(r.UserAgent())); ok {
		told := func() { s.Jobs.Tell(u.ID, jobs.Event{Type: "players"}) }
		told()
		defer told()
		defer leave()
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	// The stream lasts for hours: it ends when the login does (logged out,
	// password changed, account disabled) or the person's role changes, so
	// the browser connects again as who they are now, if anyone.
	checked := time.Now()
	stillIn := func() bool {
		checked = time.Now()
		now, err := s.Sessions.Check(r.Context(), r)
		if errors.Is(err, auth.ErrNoSession) {
			return false
		}
		return err != nil || (now.IsAdmin() == u.IsAdmin() && now.UsesWeb()) // the database busy: not a logout
	}
	ping := time.NewTicker(eventsPing)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			if !stillIn() {
				return
			}
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-ch:
			if time.Since(checked) > eventsCheck && !stillIn() {
				return
			}
			b, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}
