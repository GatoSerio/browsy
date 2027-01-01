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
	loved []string       // hearts given and taken
	lists map[string]string
	asked []string
	hold  func() // called once, before it answers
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
	if hold := b.hold; hold != nil {
		b.hold = nil
		hold()
	}
	if r.URL.Path == "/1/feedback/recording-feedback" {
		var h struct {
			Recording string `json:"recording_mbid"`
			Score     int
		}
		json.NewDecoder(r.Body).Decode(&h)
		b.loved = append(b.loved, fmt.Sprint(h.Recording[:1], h.Score))
		io.WriteString(w, `{"status":"ok"}`)
		return
	}
	if r.Method == "GET" {
		b.asked = append(b.asked, r.URL.Path)
		if s, ok := b.lists[r.URL.Path]; ok {
			io.WriteString(w, s)
		} else {
			w.WriteHeader(404)
		}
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

// during does something while the first request after what waits is let go is
// still without an answer.
func (b *brainzThere) during(t *testing.T, do func()) {
	t.Helper()
	// Twice away, so that the next round knows all that waits.
	b.set(func() { b.posts = 0 })
	b.until(t, "away", func() bool { return b.posts > 1 })
	came, done := make(chan struct{}), make(chan struct{})
	defer close(done)
	b.set(func() { b.down, b.hold = 0, func() { close(came); <-done } })
	select {
	case <-came:
	case <-time.After(10 * time.Second):
		t.Fatal("nothing came")
	}
	do()
}

// roundOver waits until what was being sent is sent: only then goes what
// someone who is connected hears now.
func (b *brainzThere) roundOver(t *testing.T, c musicApp, song string) {
	t.Helper()
	b.set(func() { b.now = nil })
	c.ok("scrobble", "id", song, "submission", "false")
	b.until(t, "the round is over", func() bool { return len(b.now) > 0 })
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

// Who disconnects while plays or hearts are being sent: nothing more goes.
func TestMusicDisconnectWhileSending(t *testing.T) {
	const at = "/api/m/music"
	start := func(t *testing.T) (there *brainzThere, m *musicEnv, onda, sal, purr string) {
		there = &brainzThere{token: "good"}
		srv := httptest.NewServer(there)
		t.Cleanup(srv.Close)
		music.ListenBrainz = srv.URL
		m = newMusic(t, false)
		for _, c := range []*client{m.admin, m.ana} {
			c.ok("PUT", at+"/listenbrainz", map[string]string{"token": "good"}, 200)
		}
		all := m.rita.all()
		return there, m, all["Onda"].ID, all["Sal"].ID, all["Purr"].ID
	}
	got := func(t *testing.T, there *brainzThere, want ...string) {
		t.Helper()
		there.mu.Lock()
		defer there.mu.Unlock()
		if strings.Join(there.got, "|") != strings.Join(want, "|") {
			t.Fatalf("%q, not %q", there.got, want)
		}
	}

	t.Run("between two batches", func(t *testing.T) {
		there, m, onda, _, purr := start(t)
		// As soon as it is noted that the first went, she (1) disconnects and
		// plays another.
		if _, err := m.s.DB.Exec(`CREATE TRIGGER meanwhile AFTER UPDATE OF sent ON music_listenbrainz WHEN NEW.user_id = 1 BEGIN
			DELETE FROM music_listenbrainz WHERE user_id = 1;
			INSERT INTO music_plays(user_id, at, app, title, artist, album) VALUES (1, 9950, 'test', 'Onda', 'Bia Sol', 'Mar');
		END`); err != nil {
			t.Fatal(err)
		}
		m.rita.ok("scrobble", "id", onda, "time", "9000000")
		soon(t, "played the other", func() bool {
			var n int
			m.s.DB.QueryRow(`SELECT count(*) FROM music_plays WHERE at = 9950`).Scan(&n)
			return n == 1
		})
		there.roundOver(t, m.bia, purr)
		got(t, there, "Bía Sol - Onda @9000 test")
	})

	t.Run("a batch that is refused", func(t *testing.T) {
		there, m, onda, sal, purr := start(t)
		there.set(func() { there.down = 503 })
		m.rita.ok("scrobble", "id", onda, "time", "9000000", "id", sal, "time", "1000000")
		there.during(t, func() {
			m.admin.ok("DELETE", at+"/listenbrainz", nil, 200)
			m.rita.ok("scrobble", "id", onda, "time", "9950000")
		})
		there.roundOver(t, m.bia, purr)
		got(t, there)
	})

	t.Run("while another's go", func(t *testing.T) {
		there, m, onda, _, purr := start(t)
		there.set(func() { there.down = 503 })
		m.rita.ok("scrobble", "id", onda, "time", "9000000")
		m.bia.ok("scrobble", "id", purr, "time", "9000000")
		there.during(t, func() {
			m.ana.ok("DELETE", at+"/listenbrainz", nil, 200)
			m.bia.ok("scrobble", "id", purr, "time", "9950000")
		})
		there.roundOver(t, m.rita, onda)
		got(t, there, "Bía Sol - Onda @9000 test")
	})

	for _, x := range []struct {
		name string
		do   func(t *testing.T, m *musicEnv)
		kept int // hearts known to be there
	}{
		{"hearts", func(t *testing.T, m *musicEnv) { m.admin.ok("DELETE", at+"/listenbrainz", nil, 200) }, 0},
		{"hearts no longer wanted", func(t *testing.T, m *musicEnv) {
			m.admin.ok("PUT", at+"/listenbrainz/choices", map[string]bool{"hearts": false}, 200)
		}, 1},
		{"hearts and another token", func(t *testing.T, m *musicEnv) {
			if _, err := m.s.DB.Exec(`UPDATE music_listenbrainz SET token = 'another' WHERE user_id = 1`); err != nil {
				t.Fatal(err)
			}
		}, 0},
	} {
		t.Run(x.name, func(t *testing.T) {
			there, m, onda, sal, purr := start(t)
			there.set(func() { there.down = 503 })
			for n, id := range map[string]string{"a": onda, "b": sal, "c": purr} {
				m.admin.ok("PUT", at+"/edit", map[string]any{"songs": []any{map[string]any{"id": id, "brainz": map[string]any{"recording_mbid": mbid(n)}}}}, 200)
			}
			m.rita.ok("star", "id", onda, "id", sal, "id", purr)
			m.admin.ok("PUT", at+"/listenbrainz/choices", map[string]bool{"hearts": true}, 200)
			there.during(t, func() { x.do(t, m) })
			there.roundOver(t, m.bia, purr)
			there.set(func() {
				if len(there.loved) != 1 {
					t.Errorf("not only the one on its way: %q", there.loved)
				}
			})
			var kept int
			if err := m.s.DB.QueryRow(`SELECT count(*) FROM music_brainz_hearts`).Scan(&kept); err != nil || kept != x.kept {
				t.Fatal(kept, err)
			}
		})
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

func mbid(c string) string {
	return strings.Repeat(c, 8) + "-" + strings.Repeat(c, 4) + "-" + strings.Repeat(c, 4) + "-" + strings.Repeat(c, 4) + "-" + strings.Repeat(c, 12)
}

// Numbers chosen with an answer of Find online count until the details, or
// the file, say something else.
func TestMusicChosenNumbers(t *testing.T) {
	m := newMusic(t, false)
	onda := m.rita.all()["Onda"].ID
	edit := func(set, brainz map[string]any) {
		t.Helper()
		one := map[string]any{"id": onda, "set": set}
		if brainz != nil {
			one["brainz"] = brainz
		}
		m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"songs": []any{one}}, 200)
	}
	is := func(want string) {
		t.Helper()
		var got []struct{ Brainz map[string]any }
		json.Unmarshal(m.admin.ok("POST", "/api/m/music/edit/look", map[string]any{"songs": []string{onda}}, 200), &got)
		if s := brainzOf(got[0].Brainz); s != want {
			t.Fatalf("%s, not %s", s, want)
		}
	}
	is("<nil> <nil>")
	edit(nil, map[string]any{"recording_mbid": mbid("a"), "release_mbid": "nonsense"})
	is(mbid("a") + " <nil>")
	edit(map[string]any{"title": "Vaga"}, map[string]any{"recording_mbid": mbid("b"), "release_mbid": mbid("c")})
	is(mbid("b") + " " + mbid("c"))
	edit(map[string]any{"genre": "Fado"}, nil)
	is(mbid("b") + " " + mbid("c"))
	edit(map[string]any{"title": "Outra"}, nil)
	is("<nil> <nil>")
	edit(map[string]any{"title": nil}, map[string]any{"recording_mbid": mbid("a")})
	is(mbid("a") + " <nil>")

	// A tagger went over the file, with numbers of its own.
	songFile(t, filepath.Join(m.music, "Bia", "Mar", "01 Onda.mp3"), 100, map[string]string{"TIT2": "Onda", "TPE1": "Bia Sol", "TALB": "Mar", "UFID": "http://musicbrainz.org\x00" + mbid("d")})
	if err := m.s.Index.ScanDisk(t.Context(), "media"); err != nil {
		t.Fatal(err)
	}
	m.rita.ok("startScan")
	soon(t, "the file's", func() bool {
		var n int
		m.s.DB.QueryRow(`SELECT count(*) FROM music_songs WHERE brainz LIKE '%"recording_mbid":"` + mbid("d") + `"%'`).Scan(&n)
		return n == 1
	})
}

func TestMusicHeartsThere(t *testing.T) {
	there := &brainzThere{token: "good"}
	srv := httptest.NewServer(there)
	defer srv.Close()
	music.ListenBrainz = srv.URL
	m := newMusic(t, false)
	const at = "/api/m/music"
	all := m.rita.all()
	onda, sal, purr := all["Onda"].ID, all["Sal"].ID, all["Purr"].ID
	number := func(id, n string) {
		t.Helper()
		m.admin.ok("PUT", at+"/edit", map[string]any{"songs": []any{map[string]any{"id": id, "brainz": map[string]any{"recording_mbid": mbid(n)}}}}, 200)
	}
	loved := func() string { return strings.Join(there.loved, " ") }
	number(onda, "a")
	m.rita.ok("star", "id", onda, "id", purr)
	m.bia.ok("star", "id", sal)
	m.admin.ok("PUT", at+"/listenbrainz", map[string]string{"token": "good"}, 200)
	time.Sleep(100 * time.Millisecond)
	there.until(t, "none unless asked for", func() bool { return loved() == "" })
	var s struct {
		ListenBrainz struct {
			Hearts  bool
			Unknown int
		}
	}
	json.Unmarshal(m.admin.ok("PUT", at+"/listenbrainz/choices", map[string]bool{"hearts": true}, 200), &s)
	if !s.ListenBrainz.Hearts || s.ListenBrainz.Unknown != 1 {
		t.Fatalf("%+v", s)
	}
	there.until(t, "the old one", func() bool { return loved() == "a1" })
	number(purr, "b") // known only now
	there.until(t, "and this", func() bool { return loved() == "a1 b1" })
	m.rita.ok("unstar", "id", onda)
	there.until(t, "taken back", func() bool { return loved() == "a1 b1 a0" })
	// Away, they wait.
	there.set(func() { there.down = 503 })
	m.rita.ok("star", "id", onda)
	time.Sleep(60 * time.Millisecond)
	there.set(func() { there.down = 0 })
	there.until(t, "later", func() bool { return loved() == "a1 b1 a0 a1" })
	time.Sleep(100 * time.Millisecond)
	there.until(t, "each once", func() bool { return loved() == "a1 b1 a0 a1" })
}

func TestMusicListsFromThere(t *testing.T) {
	const at, ext = "/api/m/music", `"extension":{"https://musicbrainz.org/doc/jspf#playlist":{"additional_metadata":{"algorithm_metadata":{"source_patch":"weekly-jams"}}}}`
	about := func(n, date string) string {
		return `{"playlist":{"identifier":"https://listenbrainz.org/playlist/` + mbid(n) + `","title":"Weekly Jams for rita-there, week of ` + date + `","date":"` + date + `",` + ext + `,"track":[]}}`
	}
	track := func(n, title, artist, album string, ms int) string {
		return fmt.Sprintf(`{"identifier":["https://musicbrainz.org/recording/%s"],"title":%q,"creator":%q,"album":%q,"duration":%d}`, mbid(n), title, artist, album, ms)
	}
	whole := func(tracks ...string) string { return `{"playlist":{"track":[` + strings.Join(tracks, ",") + `]}}` }
	made := "/1/user/rita-there/playlists/createdfor"
	there := &brainzThere{token: "good", lists: map[string]string{
		made:                       `{"playlists":[` + about("1", "2026-12-14") + `,` + about("2", "2026-12-21") + `]}`,
		"/1/playlist/" + mbid("1"): whole(),
		"/1/playlist/" + mbid("2"): whole(track("a", "Called otherwise", "X", "", 0), track("e", "Nowhere", "Y", "Z", 1000), track("f", "Sal", "Bia Sol & Rui Lua", "Mar", 120000)),
		"/1/playlist/" + mbid("3"): whole(track("f", "Sal", "Rui Lua", "Mar", 120000)),
	}}
	srv := httptest.NewServer(there)
	defer srv.Close()
	music.ListenBrainz = srv.URL
	m := newMusic(t, false)
	onda := m.rita.all()["Onda"].ID
	m.admin.ok("PUT", at+"/edit", map[string]any{"songs": []any{map[string]any{"id": onda, "brainz": map[string]any{"recording_mbid": mbid("a")}}}}, 200)
	m.admin.ok("PUT", at+"/listenbrainz", map[string]string{"token": "good"}, 200)
	choose := func(on bool) {
		t.Helper()
		m.admin.ok("PUT", at+"/listenbrainz/choices", map[string]bool{"lists": on}, 200)
	}
	mine := func() []tSong { t.Helper(); return m.rita.ok("getPlaylists").Playlists.Playlist }

	// Nothing is asked until an admin lets it.
	choose(true)
	time.Sleep(100 * time.Millisecond)
	there.until(t, "nothing asked", func() bool { return len(there.asked) == 0 })
	m.admin.ok("PUT", at+"/admin/places", map[string]any{"id": "listenbrainz", "on": true}, 200)
	soon(t, "it is here", func() bool { return len(mine()) == 1 })
	p := mine()[0]
	if p.Name != "Weekly Jams" || p.SongCount != 2 {
		t.Fatalf("%+v", p)
	}
	songs := func() string { t.Helper(); return songTitles(m.rita.ok("getPlaylist", "id", p.ID).Playlist.Entry) }
	if s := songs(); s != "Onda|Sal" {
		t.Fatal(s)
	}
	if n := len(m.bia.ok("getPlaylists").Playlists.Playlist); n != 0 {
		t.Fatal("it is rita's alone")
	}
	if _, _, b := m.rita.get("updatePlaylist", "playlistId", p.ID, "songIndexToRemove", "0"); !strings.Contains(string(b), "failed") {
		t.Fatalf("changed by hand: %s", b)
	}
	there.until(t, "only the last", func() bool { return strings.Join(there.asked, " ") == made+" /1/playlist/"+mbid("2") })

	// Next week: the same playlist, with others.
	there.set(func() {
		there.lists[made] = `{"playlists":[` + about("2", "2026-12-21") + `,` + about("3", "2026-12-28") + `]}`
	})
	again := func() {
		t.Helper()
		if _, err := m.s.DB.Exec(`UPDATE music_listenbrainz SET lists_next = 0`); err != nil {
			t.Fatal(err)
		}
	}
	again()
	soon(t, "the new songs", func() bool { return songs() == "Sal" })
	if n := len(mine()); n != 1 {
		t.Fatal(n)
	}

	// Made a normal one, it stays as it is, and no other comes.
	m.admin.ok("DELETE", at+"/smart/"+p.ID, nil, 200)
	m.rita.ok("updatePlaylist", "playlistId", p.ID, "songIdToAdd", onda)
	there.set(func() { there.lists[made], there.asked = `{"playlists":[`+about("2", "2026-12-30")+`]}`, nil })
	again()
	there.until(t, "asked", func() bool { return len(there.asked) > 0 })
	time.Sleep(50 * time.Millisecond)
	if s := songs(); s != "Sal|Onda" || len(mine()) != 1 {
		t.Fatal(s)
	}
	// Chosen anew, it comes again; and it stays after disconnecting.
	choose(false)
	choose(true)
	soon(t, "a new one", func() bool { return len(mine()) == 2 })
	m.admin.ok("DELETE", at+"/listenbrainz", nil, 200)
	if n := len(mine()); n != 2 {
		t.Fatal(n)
	}
}

// Of the songs kept on a device: those one sees, those whose file isn't there
// for now, and no word of the others.
func TestMusicOnDevice(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	onda, sal := all["Onda"].ID, all["Sal"].ID
	ask := func(c *client) string {
		t.Helper()
		var got struct {
			Songs []tSong
			Away  []string
		}
		json.Unmarshal(c.ok("POST", "/api/m/music/device", map[string]any{"songs": []string{onda, sal, "99999", "x"}}, 200), &got)
		return songTitles(got.Songs) + " / " + strings.Join(got.Away, " ")
	}
	if s := ask(m.admin); s != "Onda|Sal / " {
		t.Fatal(s)
	}
	if _, err := m.s.DB.Exec(`UPDATE music_songs SET missing_since = 1 WHERE id = ?`, sal); err != nil {
		t.Fatal(err)
	}
	if s := ask(m.admin); s != "Onda / "+sal {
		t.Fatal(s)
	}
	// Left out of one's library: neither.
	var mine []struct{ ID int }
	json.Unmarshal(m.admin.ok("GET", "/api/m/music/folders", nil, 200), &mine)
	for _, f := range mine {
		m.admin.ok("PUT", fmt.Sprintf("/api/m/music/folders/%d", f.ID), map[string]bool{"hidden": true}, 200)
	}
	if s := ask(m.admin); s != " / " {
		t.Fatal(s)
	}
}
