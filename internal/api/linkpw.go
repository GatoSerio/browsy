package api

import (
	"context"
	"net/http"
	"time"
)

// Link passwords (share links and upload links). Each address gets a few
// tries: a hard limit, counted by crowdIP. Wrong passwords from everywhere
// also count per link, but past that limit tries are only slowed down (one
// at a time, a second each), never refused: strangers guessing can't lock
// out the person who has the right password.

var linkSlowTry = time.Second

// linkPasswordTry reserves a try at the password of the link with key
// ("share:" or "upload:" and its token), or answers the request itself.
// Call done with whether the password was wrong.
func (s *Server) linkPasswordTry(w http.ResponseWriter, r *http.Request, key string) (done func(wrong bool), ok bool) {
	ipDone, ok := s.Throttle.Begin("ip:" + crowdIP(r))
	if !ok {
		fail(w, http.StatusTooManyRequests, "too many wrong passwords, try again in a few minutes")
		return nil, false
	}
	if linkDone, ok := s.Throttle.Begin(key); ok {
		return func(wrong bool) { linkDone(wrong); ipDone(wrong) }, true
	}
	// Many wrong passwords on this link lately: one try at a time, slowly.
	v, _ := s.linkTries.LoadOrStore(key, make(chan struct{}, 1))
	slot := v.(chan struct{})
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		ipDone(false)
		fail(w, http.StatusTooManyRequests, "many tries at this link's password right now: try again in a minute")
		return nil, false
	}
	select {
	case <-time.After(linkSlowTry):
	case <-r.Context().Done():
	}
	return func(wrong bool) {
		if wrong {
			s.Throttle.Fail(key)
		}
		<-slot
		ipDone(wrong)
	}, true
}
