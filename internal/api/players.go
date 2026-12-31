package api

import (
	"cmp"
	"context"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/jobs"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/go-chi/chi/v5"
)

// A person's devices with Browsy open, each of which can be told what to
// play from another, or by an AI agent. A device is there for as long as its
// event stream is (events.go): nothing of this is kept.

type players struct {
	mu     sync.Mutex
	tabs   []*playerTab
	answer map[int64]chan module.Player
	last   int64 // the number of the last thing told
}

// playerTab is one open page. A device may have several.
type playerTab struct {
	user    int64
	device  string
	tab     string
	lastSay time.Time
	now     module.Player
	do      func(context.Context, module.Tell) (module.Player, error) // for one that isn't a page
}

const (
	mostTabs   = 50 // of a person
	mostToPlay = 1000
)

var tabName = regexp.MustCompile(`^[A-Za-z0-9-]{8,40}$`)

// playerAnswer is how long a device has to answer.
var playerAnswer = 8 * time.Second

// join is called as a page opens its event stream, and leave as that ends.
// It says no if there are too many, or the names aren't right.
func (p *players) join(t *playerTab, name string) (leave func(), ok bool) {
	if !tabName.MatchString(t.device) || !tabName.MatchString(t.tab) {
		return nil, false
	}
	user, tab := t.user, t.tab
	t.lastSay, t.now = time.Now(), module.Player{ID: t.device, Name: name, Volume: 1}
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, x := range p.tabs {
		if x.user != user {
			continue
		}
		if n++; x.tab == tab { // the same page, connecting again
			t.now = x.now
		}
	}
	if n >= mostTabs {
		return nil, false
	}
	p.tabs = slices.DeleteFunc(p.tabs, func(x *playerTab) bool { return x.user == user && x.tab == tab })
	p.tabs = append(p.tabs, t)
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.tabs = slices.DeleteFunc(p.tabs, func(x *playerTab) bool { return x == t })
	}, true
}

// of are the person's devices, by name. Of one with several pages open it is
// the one that plays, or was last used.
func (p *players) of(user int64) []*playerTab {
	p.mu.Lock()
	defer p.mu.Unlock()
	by := map[string]*playerTab{}
	for _, t := range p.tabs {
		if t.user != user {
			continue
		}
		x := by[t.device]
		if x == nil || t.now.Playing && !x.now.Playing || t.now.Playing == x.now.Playing && t.lastSay.After(x.lastSay) {
			by[t.device] = t
		}
	}
	out := []*playerTab{}
	for _, t := range by {
		c := *t
		if c.now.Playing { // it goes on since it said so
			c.now.Seconds = min(c.now.Seconds+time.Since(c.lastSay).Seconds(), cmp.Or(c.now.Length, math.MaxFloat64))
		}
		out = append(out, &c)
	}
	slices.SortFunc(out, func(a, b *playerTab) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.now.Name), strings.ToLower(b.now.Name)), strings.Compare(a.device, b.device))
	})
	return out
}

func (s *Server) playersOf(user int64) []module.Player {
	out := []module.Player{}
	for _, t := range s.players.of(user) {
		out = append(out, t.now)
	}
	return out
}

// tellPlayer has a device do something, and waits for its answer: a phone may
// be asleep and not know it is gone.
func (s *Server) tellPlayer(ctx context.Context, user int64, device string, what module.Tell) (module.Player, error) {
	no := func(why string) (module.Player, error) { return module.Player{}, module.Refused(why) }
	if !slices.Contains(module.Tells, what.Do) {
		return no("not understood")
	}
	if needs := what.Do == "play" || what.Do == "next" || what.Do == "last"; needs != (what.List != nil) {
		return no("not understood")
	}
	if l := what.List; l != nil {
		if len(l.Items) == 0 || len(l.Items) > mostToPlay || l.At < 0 || l.At >= len(l.Items) || l.Seconds < 0 {
			return no("play 1 to 1000 things")
		}
	}
	if what.Volume != nil && (*what.Volume < 0 || *what.Volume > 1) || what.Do == "volume" && what.Volume == nil || what.To < 0 {
		return no("not understood")
	}
	tabs := s.players.of(user)
	i := slices.IndexFunc(tabs, func(t *playerTab) bool { return t.device == device })
	if i < 0 {
		return no("that device isn’t there: open Browsy on it")
	}
	if t := tabs[i]; t.do != nil {
		now, err := t.do(ctx, what)
		now.ID, now.Name = t.device, t.now.Name
		return now, err
	}
	p := &s.players
	p.mu.Lock()
	p.last++
	id, answer := p.last, make(chan module.Player, 1)
	if p.answer == nil {
		p.answer = map[int64]chan module.Player{}
	}
	p.answer[id] = answer
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.answer, id)
		p.mu.Unlock()
	}()
	s.Jobs.Tell(user, jobs.Event{Type: "play", Tab: tabs[i].tab, ID: id, Play: &what})
	select {
	case now := <-answer:
		return now, nil
	case <-ctx.Done():
		return module.Player{}, ctx.Err()
	case <-time.After(playerAnswer):
		return no("that device doesn’t answer: it may be asleep")
	}
}

func (h moduleHost) Players(r *http.Request) []module.Player { return h.s.playersOf(userFrom(r).ID) }

func (h moduleHost) TellPlayer(r *http.Request, device string, what module.Tell) (module.Player, error) {
	if what.List != nil {
		what.List.Module = h.id
	}
	return h.s.tellPlayer(r.Context(), userFrom(r).ID, device, what)
}

func (h moduleHost) AddPlayer(r *http.Request, id, name string, do func(context.Context, module.Tell) (module.Player, error)) (func(module.Player), func()) {
	s, user := h.s, userFrom(r).ID
	news := func() { s.Jobs.Tell(user, jobs.Event{Type: "players"}) }
	p, t := &s.players, &playerTab{user: user, device: id, tab: id, do: do}
	leave, ok := p.join(t, name)
	if !ok {
		return func(module.Player) {}, func() {}
	}
	news()
	return func(now module.Player) {
			p.mu.Lock()
			now.ID, now.Name, now.List = id, name, nil
			t.now, t.lastSay = now, time.Now()
			p.mu.Unlock()
			news()
		}, func() {
			leave()
			news()
		}
}

func (h moduleHost) Songs(r *http.Request) *module.Songs {
	for _, m := range h.s.modules {
		if u := userFrom(r); m.Songs != nil && (u.IsAdmin() || u.Only == "" || u.Only == m.id) {
			songs := *m.Songs
			songs.Module = m.id
			return &songs
		}
	}
	return nil
}

// ---- for the web app ----

func (s *Server) playersList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.playersOf(userFrom(r).ID))
}

func (s *Server) playersTell(w http.ResponseWriter, r *http.Request) {
	var what module.Tell
	if !readJSON(w, r, &what) {
		return
	}
	now, err := s.tellPlayer(r.Context(), userFrom(r).ID, chi.URLParam(r, "id"), what)
	if no, ok := err.(module.Refused); ok {
		fail(w, http.StatusConflict, string(no))
		return
	}
	if err != nil {
		return // they left
	}
	writeJSON(w, http.StatusOK, now)
}

// playersSay: a page says what it plays, by itself or as it did what it was
// told.
func (s *Server) playersSay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Tab    string        `json:"tab"`
		Answer int64         `json:"answer"`
		Now    module.Player `json:"now"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	user, now := userFrom(r).ID, req.Now
	now.Title, now.Artist = shortText(now.Title, 300), shortText(now.Artist, 300)
	if !strings.HasPrefix(now.Cover, "/api/m/") || len(now.Cover) > 300 {
		now.Cover = ""
	}
	now.Volume, now.Seconds, now.Length = min(max(now.Volume, 0), 1), max(now.Seconds, 0), max(now.Length, 0)
	list := now.List
	now.List = nil
	p := &s.players
	p.mu.Lock()
	i := slices.IndexFunc(p.tabs, func(t *playerTab) bool { return t.user == user && t.tab == req.Tab })
	if i < 0 {
		p.mu.Unlock()
		fail(w, http.StatusConflict, "not connected") // it says so again once it is
		return
	}
	t := p.tabs[i]
	now.ID, now.Name = t.device, cmp.Or(shortText(now.Name, 60), t.now.Name)
	t.now, t.lastSay = now, time.Now()
	now.List = list
	if a := p.answer[req.Answer]; a != nil {
		select {
		case a <- now:
		default:
		}
	}
	p.mu.Unlock()
	s.Jobs.Tell(user, jobs.Event{Type: "players"})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
