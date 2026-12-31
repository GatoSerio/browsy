package api

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// tPage is a page with Browsy open, which does what it is told.
type tPage struct {
	c        *client
	tab      string
	told     chan module.Tell
	now      module.Player
	asleep   bool
	shutDown func()
}

func (c *client) open(device, tab string, now module.Player) *tPage {
	c.e.t.Helper()
	r, _ := http.NewRequest("GET", c.e.ts.URL+"/api/events?device="+device+"&tab="+tab, nil)
	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Chrome/140")
	res, err := c.c.Do(r)
	if err != nil || res.StatusCode != 200 {
		c.e.t.Fatal(err, res)
	}
	p := &tPage{c: c, tab: tab, told: make(chan module.Tell, 10), now: now, shutDown: func() { res.Body.Close() }}
	c.e.t.Cleanup(p.shutDown)
	lines := bufio.NewScanner(res.Body)
	lines.Scan() // there once it says something
	go func() {
		for lines.Scan() {
			data, ok := strings.CutPrefix(lines.Text(), "data: ")
			var ev struct {
				Type, Tab string
				ID        int64
				Play      module.Tell
			}
			if !ok || json.Unmarshal([]byte(data), &ev) != nil || ev.Type != "play" || ev.Tab != tab || p.asleep {
				continue
			}
			now := p.now
			now.Playing = ev.Play.Do != "pause"
			if ev.Play.Do == "give" {
				now.List = &module.ToPlay{Module: "music", Items: []string{"7"}, Seconds: 12}
			}
			p.told <- ev.Play
			p.say(now, ev.ID)
		}
	}()
	return p
}

func (p *tPage) say(now module.Player, answer int64) {
	p.c.do("PUT", "/api/players", map[string]any{"tab": p.tab, "answer": answer, "now": now})
}

func (c *client) players() (out []module.Player) {
	c.e.t.Helper()
	json.Unmarshal(c.ok("GET", "/api/players", nil, 200), &out)
	return out
}

func TestPlayers(t *testing.T) {
	m := newMusic(t, true)
	if n := len(m.admin.players()); n != 0 {
		t.Fatal(n)
	}
	pc := m.admin.open("device-one", "tab-aaaa-1", module.Player{Title: "Onda", Volume: 0.5, Cover: "https://elsewhere/x.jpg"})
	ps := m.admin.players()
	if len(ps) != 1 || ps[0].Name != "Windows · Chrome" || ps[0].ID != "device-one" {
		t.Fatalf("%+v", ps)
	}
	m.admin.open("bad", "tab-aaaa-2", module.Player{}) // no device
	if len(m.admin.players()) != 1 || len(m.ana.players()) != 0 {
		t.Fatal("others")
	}
	// It has the name chosen on it. Of two pages, the one that plays does it.
	other := m.admin.open("device-one", "tab-aaaa-3", module.Player{Name: "yoga-pf"})
	pc.say(module.Player{Name: "yoga-pf", Title: "Onda", Playing: true, Length: 100, Volume: 7, Cover: "https://elsewhere/x.jpg"}, 0)
	other.say(module.Player{Name: "yoga-pf"}, 0)
	ps = m.admin.players()
	if len(ps) != 1 || ps[0].Name != "yoga-pf" || ps[0].Title != "Onda" || ps[0].Volume != 1 || ps[0].Cover != "" || ps[0].Seconds <= 0 {
		t.Fatalf("%+v", ps)
	}
	tell := func(c *client, what map[string]any, status int) (p module.Player) {
		t.Helper()
		json.Unmarshal(c.ok("POST", "/api/players/device-one", what, status), &p)
		return p
	}
	list := map[string]any{"module": "music", "items": []string{"1", "2"}, "at": 1, "seconds": 3.5}
	if p := tell(m.admin, map[string]any{"do": "play", "list": list}, 200); !p.Playing || p.Title != "Onda" {
		t.Fatalf("%+v", p)
	}
	if x := <-pc.told; x.Do != "play" || x.List.At != 1 || len(x.List.Items) != 2 || x.List.Seconds != 3.5 {
		t.Fatalf("%+v", x)
	}
	if p := tell(m.admin, map[string]any{"do": "give"}, 200); p.List == nil || p.List.Items[0] != "7" {
		t.Fatalf("%+v", p)
	}
	<-pc.told
	if m.admin.players()[0].List != nil {
		t.Fatal("the list is kept")
	}
	for _, what := range []map[string]any{{"do": "play"}, {"do": "pause", "list": list}, {"do": "explode"}, {"do": "volume"}, {"do": "volume", "volume": 2},
		{"do": "play", "list": map[string]any{"module": "music", "items": []string{}}}, {"do": "play", "list": map[string]any{"module": "music", "items": []string{"1"}, "at": 1}}} {
		tell(m.admin, what, 409)
	}
	// Nobody else reaches it, or speaks for it.
	tell(m.ana, map[string]any{"do": "pause"}, 409)
	m.ana.ok("PUT", "/api/players", map[string]any{"tab": "tab-aaaa-1", "now": map[string]any{"title": "x"}}, 409)

	// An agent plays.
	m.admin.letAgentsIn()
	a, _, _ := m.admin.agent("Claude", "music")
	var where struct {
		Players []struct{ ID, Name, Title string }
	}
	if a.gets("music_players", nil, &where); len(where.Players) != 1 || where.Players[0].Name != "yoga-pf" {
		t.Fatalf("%+v", where)
	}
	purr := m.rita.all()["Purr"]
	var out struct {
		Playing bool
		Songs   int
	}
	a.gets("music_play", map[string]any{"player": "device-one", "album": m.rita.all()["Onda"].AlbumID, "volume": 30}, &out)
	if x := <-pc.told; !out.Playing || out.Songs != 2 || x.List.Module != "music" || len(x.List.Items) != 2 || *x.Volume != 0.3 {
		t.Fatalf("%+v %+v", out, x)
	}
	a.gets("music_play", map[string]any{"player": "device-one", "songs": []string{purr.ID}, "when": "next"}, nil)
	if x := <-pc.told; x.Do != "next" || x.List.Items[0] != purr.ID {
		t.Fatalf("%+v", x)
	}
	a.gets("music_control_player", map[string]any{"player": "device-one", "do": "pause"}, &out)
	if <-pc.told; out.Playing {
		t.Fatal("still plays")
	}
	a.no("music_play", map[string]any{"player": "device-one"}, "one of them")
	a.no("music_play", map[string]any{"player": "device-one", "songs": []string{"999x"}}, "")
	a.no("music_play", map[string]any{"player": "device-two", "songs": []string{purr.ID}}, "open Browsy on it")

	// One that is asleep, and one that is closed.
	pc.asleep, other.asleep = true, true
	playerAnswer = time.Second
	t.Cleanup(func() { playerAnswer = 8 * time.Second })
	began := time.Now()
	if b := m.admin.ok("POST", "/api/players/device-one", map[string]any{"do": "resume"}, 409); !strings.Contains(string(b), "asleep") || time.Since(began) < playerAnswer {
		t.Fatal(string(b))
	}
	pc.shutDown()
	other.shutDown()
	soon(t, "closed", func() bool { return len(m.admin.players()) == 0 })
}
