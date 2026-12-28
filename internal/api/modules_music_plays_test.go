package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/modules/music"
)

func init() { music.SendEvery = 20 * time.Millisecond }

// brainzThere stands in for ListenBrainz.
type brainzThere struct {
	mu    sync.Mutex
	down  int    // answers this instead
	token string // the one it takes
	got   []string
	now   []string
	posts int
	last  map[string]any // what it was told besides, the last time
}

func (b *brainzThere) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	good := r.Header.Get("Authorization") == "Token "+b.token
	if r.URL.Path == "/1/validate-token" {
		fmt.Fprintf(w, `{"code":200,"valid":%v,"user_name":"rita-there"}`, good)
		return
	}
	b.posts++
	if b.down != 0 {
		w.WriteHeader(b.down)
		return
	}
	if !good {
		w.WriteHeader(401)
		return
	}
	var x struct {
		Type    string `json:"listen_type"`
		Payload []struct {
			At    *int64 `json:"listened_at"`
			Track struct {
				Artist string         `json:"artist_name"`
				Title  string         `json:"track_name"`
				More   map[string]any `json:"additional_info"`
			} `json:"track_metadata"`
		}
	}
	body, _ := io.ReadAll(r.Body)
	if json.Unmarshal(body, &x) != nil {
		w.WriteHeader(400)
		return
	}
	var list []string
	for _, p := range x.Payload {
		if (x.Type == "playing_now") != (p.At == nil) || p.Track.Title == "Sal" && *p.At == 1000 {
			w.WriteHeader(400)
			return
		}
		s := p.Track.Artist + " - " + p.Track.Title
		if p.At != nil {
			s = fmt.Sprintf("%s @%d %v", s, *p.At, p.Track.More["media_player"])
		}
		list, b.last = append(list, s), p.Track.More
	}
	if x.Type == "playing_now" {
		b.now = append(b.now, list...)
	} else {
		b.got = append(b.got, list...)
	}
	io.WriteString(w, `{"status":"ok"}`)
}

func (b *brainzThere) set(fn func()) { b.mu.Lock(); fn(); b.mu.Unlock() }

func (b *brainzThere) until(t *testing.T, what string, fn func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		b.mu.Lock()
		ok := fn()
		b.mu.Unlock()
		if ok {
			return
		}
	}
	t.Fatalf("%s: got %q, now %q", what, b.got, b.now)
}

type tListening struct {
	Me  int64
	Now []struct {
		Person struct{ Name string }
		App    string
		Song   tSong
	}
	People []struct {
		ID   int64
		Name string
	}
	Shown        bool
	ListenBrainz struct {
		Name, Problem string
		Waiting       int
	}
}
type tPlays struct {
	Plays []struct {
		At                 int64
		App, Title, Artist string
		Song               *tSong
	}
	Next string
}

func (p tPlays) String() string {
	var s []string
	for _, x := range p.Plays {
		s = append(s, fmt.Sprintf("%s@%d", x.Title, x.At))
	}
	return strings.Join(s, " ")
}

func TestMusicPlays(t *testing.T) {
	there := &brainzThere{token: "good"}
	srv := httptest.NewServer(there)
	defer srv.Close()
	music.ListenBrainz = srv.URL
	m := newMusic(t, false)
	const at = "/api/m/music"
	state := func(c *client) (x tListening) {
		t.Helper()
		json.Unmarshal(c.ok("GET", at+"/listening", nil, 200), &x)
		return x
	}
	played := func(c *client, q string) (x tPlays) {
		t.Helper()
		json.Unmarshal(c.ok("GET", at+"/plays"+q, nil, 200), &x)
		return x
	}
	all := m.rita.all()
	onda, sal, nova := all["Onda"].ID, all["Sal"].ID, all["Chegada"].ID

	// Told twice, it counts once.
	m.rita.ok("scrobble", "id", onda, "time", "5000000")
	m.rita.ok("scrobble", "id", onda, "time", "5000000")
	m.rita.ok("scrobble", "id", sal, "time", "7000000", "id", nova, "time", "6000000")
	rita, bia := m.admin, m.ana
	if p := played(rita, ""); p.String() != "Sal@7000 Chegada@6000 Onda@5000" || p.Plays[0].App != "test" || p.Plays[0].Song == nil {
		t.Fatalf("%+v", p)
	}
	if n := m.rita.ok("getSong", "id", onda).Song.PlayCount; n != 1 {
		t.Fatal(n)
	}

	// Several without a time are several.
	purr := all["Purr"].ID
	m.bia.ok("scrobble", "id", purr, "id", purr)
	m.bia.ok("scrobble", "id", purr)
	if n, p := m.bia.ok("getSong", "id", purr).Song.PlayCount, played(bia, ""); n != 3 || len(p.Plays) != 3 {
		t.Fatal(n, p)
	}
	bia.ok("DELETE", at+"/plays", nil, 200)

	// Nobody sees another's until they show it, an admin neither.
	me := state(rita).Me
	who := fmt.Sprintf("?person=%d", me)
	m.rita.ok("scrobble", "id", onda, "submission", "false")
	if s := state(bia); len(s.People) != 0 || len(s.Now) != 0 {
		t.Fatalf("%+v", s)
	}
	bia.ok("GET", at+"/plays"+who, nil, 404)
	bia.ok("GET", at+"/most"+who, nil, 404)
	other := fmt.Sprintf("?person=%d", state(bia).Me)
	rita.ok("GET", at+"/plays"+other, nil, 404)
	if s := state(rita); len(s.Now) != 1 || s.Now[0].Song.Title != "Onda" || s.Shown {
		t.Fatalf("%+v", s)
	}
	rita.ok("PUT", at+"/listening", map[string]bool{"shown": true}, 200)
	if s := state(bia); len(s.People) != 1 || len(s.Now) != 1 || s.Shown {
		t.Fatalf("%+v", s)
	}
	if n := m.bia.ok("getNowPlaying").NowPlaying.Entry; songTitles(n) != "Onda" {
		t.Fatalf("%+v", n)
	}
	// Only what they can open themselves.
	if p := played(bia, who); p.String() != "Sal@7000 Onda@5000" {
		t.Fatalf("%s", p)
	}
	var most struct {
		Plays   int
		Songs   []struct{ Song tSong }
		Artists []struct {
			Name  string
			Plays int
		}
	}
	json.Unmarshal(bia.ok("GET", at+"/most"+who, nil, 200), &most)
	if most.Plays != 2 || len(most.Songs) != 2 || most.Artists[0].Name != "Bía Sol" || most.Artists[0].Plays != 2 {
		t.Fatalf("%+v", most)
	}
	json.Unmarshal(rita.ok("GET", at+"/most?days=7", nil, 200), &most)
	if most.Plays != 0 {
		t.Fatalf("%+v", most)
	}
	rita.ok("PUT", at+"/listening", map[string]bool{"shown": false}, 200)
	bia.ok("GET", at+"/plays"+who, nil, 404)

	// Pages.
	var many []string
	for i := range 120 {
		many = append(many, "id", onda, "time", fmt.Sprint(8000000+i*1000))
	}
	m.rita.ok("scrobble", many...)
	seen, next := 0, ""
	for {
		p := played(rita, "?before="+next)
		seen += len(p.Plays)
		if next = p.Next; next == "" {
			break
		}
	}
	if seen != 123 {
		t.Fatal(seen)
	}

	// ListenBrainz: only what comes after connecting.
	rita.ok("PUT", at+"/listenbrainz", map[string]string{"token": "bad"}, 400)
	if b := rita.ok("PUT", at+"/listenbrainz", map[string]string{"token": " good "}, 200); strings.Contains(string(b), "good") {
		t.Fatalf("%s", b)
	}
	var kept string
	m.s.DB.QueryRow(`SELECT token FROM music_listenbrainz`).Scan(&kept)
	if kept == "" || strings.Contains(kept, "good") {
		t.Fatal("not sealed:", kept)
	}
	m.rita.ok("scrobble", "id", onda, "submission", "false")
	there.until(t, "playing now", func() bool { return len(there.now) == 1 && there.now[0] == "Bía Sol - Onda" })
	m.rita.ok("scrobble", "id", onda, "time", "9900000")
	there.until(t, "one", func() bool { return len(there.got) == 1 && there.got[0] == "Bía Sol - Onda @9900 test" })

	// Away, they wait; and one it doesn't take doesn't hold the others.
	there.set(func() { there.down, there.posts = 503, 0 })
	m.rita.ok("scrobble", "id", onda, "time", "9910000", "id", sal, "time", "1000000", "id", onda, "time", "9920000")
	there.until(t, "tried", func() bool { return there.posts > 1 })
	if n := state(rita).ListenBrainz.Waiting; n != 3 {
		t.Fatal(n)
	}
	there.set(func() { there.down = 0 })
	there.until(t, "the rest", func() bool { return len(there.got) == 3 && there.got[2] == "Bía Sol - Onda @9920 test" })
	there.until(t, "none waits", func() bool { return state(rita).ListenBrainz.Waiting == 0 })

	// A token that ended: it says so, and what waited goes with the new one.
	there.set(func() { there.token = "new" })
	m.rita.ok("scrobble", "id", onda, "time", "9930000")
	there.until(t, "told", func() bool { return state(rita).ListenBrainz.Problem != "" })
	rita.ok("PUT", at+"/listenbrainz", map[string]string{"token": "new"}, 200)
	there.until(t, "after", func() bool { return len(there.got) == 4 })

	// Nobody else's go, nor hers once disconnected.
	m.bia.ok("scrobble", "id", onda, "time", "9940000")
	rita.ok("DELETE", at+"/listenbrainz", nil, 200)
	m.rita.ok("scrobble", "id", onda, "time", "9950000")
	time.Sleep(100 * time.Millisecond)
	there.until(t, "no more", func() bool { return len(there.got) == 4 })

	// Forgetting empties the list, and the numbers stay.
	rita.ok("DELETE", at+"/plays", nil, 200)
	if p := played(rita, ""); len(p.Plays) != 0 {
		t.Fatalf("%s", p)
	}
	if n := m.rita.ok("getSong", "id", sal).Song.PlayCount; n != 2 {
		t.Fatal(n)
	}
	if p := played(bia, ""); len(p.Plays) != 1 {
		t.Fatalf("%s", p)
	}
}

// The numbers a tagger wrote go too; not those of a song that is something
// else than its file says.
func TestMusicPlaysBrainz(t *testing.T) {
	there := &brainzThere{token: "good"}
	srv := httptest.NewServer(there)
	defer srv.Close()
	music.ListenBrainz = srv.URL
	m := newMusic(t, true)
	const recording, release = "11111111-aaaa-4aaa-8aaa-111111111111", "22222222-aaaa-4aaa-8aaa-222222222222"
	songFile(t, filepath.Join(m.music, "Bia", "Mar", "03 Areia.mp3"), 100, map[string]string{"TIT2": "Areia", "TPE1": "Bia Sol", "TALB": "Mar",
		"UFID": "http://musicbrainz.org\x00" + recording, "TXXX": "MusicBrainz Album Id\x00" + release})
	soon(t, "there", func() bool { return m.rita.all()["Areia"].ID != "" })
	id := m.rita.all()["Areia"].ID
	m.admin.ok("PUT", "/api/m/music/listenbrainz", map[string]string{"token": "good"}, 200)
	at := 9000000
	told := func(want string) {
		t.Helper()
		there.set(func() { there.got, there.now = nil, nil })
		m.rita.ok("scrobble", "id", id, "submission", "false")
		there.until(t, "now", func() bool { return len(there.now) == 1 && brainzOf(there.last) == want })
		at += 1000
		m.rita.ok("scrobble", "id", id, "time", fmt.Sprint(at))
		there.until(t, "played", func() bool { return len(there.got) == 1 && brainzOf(there.last) == want })
	}
	told(recording + " " + release)
	fix := func(set map[string]any) {
		t.Helper()
		m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"songs": []any{map[string]any{"id": id, "set": set}}}, 200)
	}
	fix(map[string]any{"genre": "Fado"})
	told(recording + " " + release)
	fix(map[string]any{"title": "Pedra"})
	told("<nil> " + release)
	fix(map[string]any{"title": nil, "album": "Terra"})
	told(recording + " <nil>")
}

func brainzOf(more map[string]any) string {
	return fmt.Sprint(more["recording_mbid"], " ", more["release_mbid"])
}
