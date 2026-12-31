package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/GatoSerio/browsy/internal/module"
)

// tScreen is the TV with Jellyfin's app open, doing as it does: it keeps a
// line to the server, gets the songs it is told to play, and says what plays.
type tScreen struct {
	tv
	line   *websocket.Conn
	mu     sync.Mutex
	ids    []string
	at     int
	pos    int64
	paused bool
	volume int
	asleep bool
	told   chan string
}

func (a tv) screen() *tScreen {
	a.e.t.Helper()
	x := &tScreen{tv: a, volume: 80, told: make(chan string, 50)}
	x.connect()
	return x
}

func (x *tScreen) connect() {
	x.e.t.Helper()
	line, _, err := websocket.Dial(context.Background(), x.server()+"/socket", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {
		`MediaBrowser Client="Jellyfin+for+Android+TV", Version="0.20.3", DeviceId="abc", Device="Sala+TV", Token="` + x.token + `"`}}})
	if err != nil {
		x.e.t.Fatal(err)
	}
	x.line = line
	x.e.t.Cleanup(func() { line.CloseNow() })
	go func() {
		for {
			_, b, err := line.Read(context.Background())
			if err != nil {
				return
			}
			var m struct {
				MessageType, MessageID string
				Data                   json.RawMessage
			}
			json.Unmarshal(b, &m)
			if m.MessageID == "" {
				panic("the app wants an id")
			}
			x.obey(m.MessageType, m.Data)
		}
	}()
}

func (x *tScreen) say(what string) {
	b := map[string]any{"ItemId": x.ids[x.at], "PositionTicks": x.pos, "IsPaused": x.paused, "VolumeLevel": x.volume, "CanSeek": true, "PlayMethod": "DirectPlay"}
	x.ask("POST", "/Sessions/Playing"+what, b)
}

func (x *tScreen) obey(kind string, data json.RawMessage) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.asleep {
		return
	}
	var d struct {
		ItemIds                               []string
		PlayCommand, ControllingUserId        string
		Command, Name                         string
		SeekPositionTicks, StartPositionTicks int64
		Arguments                             map[string]string
	}
	switch kind {
	case "ForceKeepAlive", "KeepAlive":
		x.told <- kind + string(data)
		return
	}
	json.Unmarshal(data, &d)
	if len(d.ControllingUserId) != 32 {
		panic("the app wants to know who")
	}
	x.told <- kind + " " + d.PlayCommand + d.Command + d.Name
	switch d.PlayCommand + d.Command + d.Name {
	case "PlayNow":
		if len(x.ids) > 0 {
			x.say("/Stopped")
		}
		x.ids, x.at, x.pos, x.paused = d.ItemIds, 0, d.StartPositionTicks, false
		x.say("")
	case "Pause", "Unpause":
		x.paused = d.Command == "Pause"
		x.say("/Progress")
	case "Seek":
		x.pos = d.SeekPositionTicks
		x.say("/Progress")
	case "NextTrack":
		x.say("/Stopped")
		x.at, x.pos = x.at+1, 0
		x.say("")
	case "SetVolume":
		x.volume, _ = strconv.Atoi(d.Arguments["Volume"])
		if len(x.ids) > 0 {
			x.say("/Progress")
		}
	case "Stop":
		x.say("/Stopped")
		x.ids = nil
	}
}

func TestPlayersTV(t *testing.T) {
	m := newMusic(t, false, "movies")
	a := m.admin.withCode()
	if code, _, _ := (tv{e: m.env}).ask("GET", "/socket", nil); code != 401 {
		t.Fatal(code)
	}
	can := "/Sessions/Capabilities?playableMediaTypes=Video&playableMediaTypes=Audio&supportsMediaControl=true&supportedCommands=DisplayContent&supportedCommands=SetVolume"
	a.is(204, "POST", can, nil)
	if n := len(m.admin.players()); n != 0 {
		t.Fatal("there without a line")
	}
	x := a.screen()
	soon(t, "the TV", func() bool { return len(m.admin.players()) == 1 })
	if got := <-x.told; got != "ForceKeepAlive60" {
		t.Fatal(got)
	}
	x.line.Write(context.Background(), websocket.MessageText, []byte(`{"MessageType":"KeepAlive"}`))
	if got := <-x.told; got != "KeepAlive" {
		t.Fatal(got)
	}
	is := m.admin.players()[0]
	if is.Name != "Sala TV" || is.NoVolume || is.Playing || len(m.ana.players()) != 0 {
		t.Fatalf("%+v", is)
	}
	tell := func(what map[string]any, status int) (p module.Player) {
		t.Helper()
		b := m.admin.ok("POST", "/api/players/"+is.ID, what, status)
		json.Unmarshal(b, &p)
		return p
	}
	all := m.rita.all()
	onda, sal, purr := all["Onda"], all["Sal"], all["Purr"]
	list := func(at int, seconds float64, ids ...string) map[string]any {
		return map[string]any{"module": "music", "items": ids, "at": at, "seconds": seconds}
	}

	// It plays from the one asked for, as far as it was.
	p := tell(map[string]any{"do": "play", "list": list(1, 30, purr.ID, onda.ID, sal.ID), "volume": 0.4}, 200)
	if !p.Playing || p.Title != "Onda" || p.Artist != "Bía Sol" || p.Seconds < 29 || p.Volume != 0.4 || p.Length < 99 || !strings.HasPrefix(p.Cover, "/api/m/music/rest/getCoverArt?") {
		t.Fatalf("%+v", p)
	}
	// Pictures are made by ffmpeg. Without it, the one asked for is found and
	// may be seen, and that is as far as it goes.
	_, noFFmpeg := exec.LookPath("ffmpeg")
	picture := func(code int, b []byte) {
		t.Helper()
		if noFFmpeg != nil {
			if code != 404 || !strings.Contains(string(b), "no thumbnail") {
				t.Fatalf("%d %.200s", code, b)
			}
		} else if code != 200 || !strings.HasPrefix(string(b), "\xff\xd8") {
			t.Fatalf("%d %.200s", code, b)
		}
	}
	picture(m.admin.do("GET", p.Cover, nil))

	// What the app asks to play it: the songs, how, the file and the cover.
	x.mu.Lock()
	ids := x.ids
	x.mu.Unlock()
	var items struct {
		Items []struct {
			ID, Name, Type, MediaType, Album, AlbumArtist string
			RunTimeTicks                                  int64
			ImageTags                                     map[string]string
		}
	}
	a.get("/Items?ids="+strings.Join(ids, "&ids=")+"&limit=150", &items)
	if len(items.Items) != 2 || items.Items[1].Name != "Sal" || items.Items[0].MediaType != "Audio" || items.Items[0].RunTimeTicks < 990_000_000 {
		t.Fatalf("%+v", items)
	}
	dashed := ids[0][:8] + "-" + ids[0][8:12] + "-" + ids[0][12:16] + "-" + ids[0][16:20] + "-" + ids[0][20:]
	var how struct{ MediaSources []tSource }
	code, _, b := a.ask("POST", "/Items/"+dashed+"/PlaybackInfo", map[string]any{"EnableDirectPlay": true})
	if json.Unmarshal(b, &how); code != 200 || len(how.MediaSources) != 1 || !how.MediaSources[0].SupportsDirectPlay || how.MediaSources[0].Container != "mp3" {
		t.Fatalf("%d %s", code, b)
	}
	stranger := tv{e: m.env}
	file := "/Audio/" + dashed + "/stream?static=true&container=mp3&tag=" + how.MediaSources[0].ETag
	if code, h, b := stranger.ask("GET", file, nil, "Range", "bytes=0-2"); code != 206 || string(b) != "ID3" || h.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("%d %q", code, b)
	}
	stranger.is(401, "GET", "/Audio/"+dashed+"/stream?static=true", nil)
	uid := func(id string) string {
		n, _ := strconv.Atoi(id)
		return ids[0][:16] + fmt.Sprintf("%016x", n)
	}
	for _, id := range []string{ids[0], uid(purr.ID)} { // inside the file, and beside it
		a.get("/Items?ids="+id, &items)
		code, _, b := stranger.ask("GET", "/Items/"+id+"/Images/Primary?tag="+items.Items[0].ImageTags["Primary"], nil)
		picture(code, b)
	}

	if p = tell(map[string]any{"do": "pause"}, 200); p.Playing || p.Title != "Onda" {
		t.Fatalf("%+v", p)
	}
	if p = tell(map[string]any{"do": "resume"}, 200); !p.Playing {
		t.Fatalf("%+v", p)
	}
	// Half of it, and it counts as heard; what was only begun doesn't.
	if p = tell(map[string]any{"do": "seek", "to": 55}, 200); p.Seconds < 54 {
		t.Fatalf("%+v", p)
	}
	if p = tell(map[string]any{"do": "skip"}, 200); p.Title != "Sal" || !p.Playing || p.Seconds > 5 {
		t.Fatalf("%+v", p)
	}
	if now := m.rita.all(); now["Onda"].PlayCount != 1 || now["Sal"].PlayCount != 0 {
		t.Fatal(now["Onda"].PlayCount, now["Sal"].PlayCount)
	}
	if p = tell(map[string]any{"do": "volume", "volume": 0.25}, 200); p.Volume != 0.25 {
		t.Fatalf("%+v", p)
	}
	for _, how := range []string{"next", "last"} {
		tell(map[string]any{"do": how, "list": list(0, 0, purr.ID)}, 409)
	}
	tell(map[string]any{"do": "play", "list": map[string]any{"module": "books", "items": []string{"1"}}}, 409)
	tell(map[string]any{"do": "play", "list": list(0, 0, "99999")}, 409)

	// Another device goes on with it.
	if p = tell(map[string]any{"do": "give"}, 200); p.Playing || p.List == nil || p.List.Module != "music" || p.List.At != 1 || len(p.List.Items) != 2 || p.List.Items[1] != sal.ID {
		t.Fatalf("%+v", p)
	}
	if p = m.admin.players()[0]; p.Title != "" {
		t.Fatalf("%+v", p)
	}

	// And films.
	m.admin.letAgentsIn()
	claude, _, _ := m.admin.agent("Claude", "music", "movies")
	writeAt(t, filepath.Join(m.disks, "media", "Films", "Barco (1999).mkv"), []byte(aFilm))
	for _, e := range []string{"S01E01", "S01E02", "S01E03"} {
		writeAt(t, filepath.Join(m.disks, "media", "Films", "Série", "Série "+e+".mkv"), []byte(aFilm))
	}
	m.admin.ok("POST", "/api/m/movies/admin/folders", map[string]string{"disk": "media", "path": "Films"}, 200)
	if err := m.s.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	var films tToldList
	soon(t, "films", func() bool {
		claude.gets("movies_find", nil, &films)
		return films.Total == 2 && films.List[1].Episodes == 3
	})
	barco, serie := films.List[0], films.List[1]
	m.admin.ok("PUT", "/api/m/movies/item/"+barco.ID+"/place", map[string]any{"at": 600}, 200)
	var tvs struct {
		Players []struct{ ID, Name, Title string }
	}
	if claude.gets("movies_players", nil, &tvs); len(tvs.Players) != 1 || tvs.Players[0].Name != "Sala TV" {
		t.Fatalf("%+v", tvs)
	}
	var on struct {
		Playing  bool
		Title    string
		AtMinute int
	}
	x.mu.Lock()
	x.ids = nil
	x.mu.Unlock()
	if claude.gets("movies_play", map[string]any{"player": is.ID, "id": barco.ID}, &on); !on.Playing || on.Title != "Barco" || on.AtMinute != 10 {
		t.Fatalf("%+v", on)
	}
	if p = tell(map[string]any{"do": "give"}, 200); !p.Playing || p.List != nil {
		t.Fatalf("a film stays: %+v", p)
	}
	if claude.gets("movies_control_player", map[string]any{"player": is.ID, "do": "seek", "minute": 20}, &on); on.AtMinute != 20 {
		t.Fatalf("%+v", on)
	}
	if claude.gets("movies_control_player", map[string]any{"player": is.ID, "do": "pause"}, &on); on.Playing {
		t.Fatalf("%+v", on)
	}
	var eps tToldList
	claude.gets("movies_episodes", map[string]any{"series": serie.ID}, &eps)
	m.admin.ok("PUT", "/api/m/movies/item/"+eps.List[0].ID+"/seen", map[string]bool{"on": true}, 200)
	claude.gets("movies_play", map[string]any{"player": is.ID, "id": serie.ID}, &on)
	x.mu.Lock()
	if !on.Playing || len(x.ids) != 2 || x.ids[0] != eps.List[1].ID {
		t.Fatalf("%+v %v", on, x.ids)
	}
	x.mu.Unlock()
	claude.no("movies_play", map[string]any{"player": "a-browser-1", "id": barco.ID}, "that TV")
	claude.no("movies_play", map[string]any{"player": is.ID, "id": "x"}, "no such film")

	// An agent plays music there.
	var out struct{ Playing bool }
	if claude.gets("music_play", map[string]any{"player": is.ID, "album": onda.AlbumID}, &out); !out.Playing {
		t.Fatal("silent")
	}

	// A TV that is gone.
	x.mu.Lock()
	x.asleep = true
	x.mu.Unlock()
	if b := m.admin.ok("POST", "/api/players/"+is.ID, map[string]any{"do": "play", "list": list(0, 0, purr.ID)}, 409); !strings.Contains(string(b), "asleep") {
		t.Fatal(string(b))
	}
	x.line.CloseNow()
	soon(t, "gone", func() bool { return len(m.admin.players()) == 0 })

	// Bia sees Music, and not Music-raw: so does her TV.
	bia := m.ana.withCode()
	hidden := uid(all["Chegada"].ID)
	a.is(200, "GET", "/Items/"+hidden, nil)
	bia.is(404, "GET", "/Items/"+hidden, nil)
	bia.is(404, "GET", "/Audio/"+hidden+"/stream", nil)
	bia.is(404, "GET", "/Items/"+hidden+"/Images/Primary", nil)
	bia.is(200, "GET", "/Items/"+ids[0], nil)
	// An app that can't be told isn't there.
	bia.is(204, "POST", "/Sessions/Capabilities/Full", map[string]any{"SupportsMediaControl": false, "SupportedCommands": []string{}})
	bia.short = true
	y := bia.screen()
	<-y.told
	time.Sleep(100 * time.Millisecond)
	if len(m.ana.players()) != 0 {
		t.Fatal("there")
	}
}
