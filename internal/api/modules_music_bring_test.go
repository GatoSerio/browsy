package api

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type bringing struct {
	Server, Step, Problem string
	Plan                  struct {
		Songs, Found, Played, Plays, Starred, Rated, Albums, Artists, Missing int
		Playlists                                                             []struct {
			Name, State  string
			Songs, Found int
		}
		MissingList []struct{ Title, Artist string }
	}
}

// otherServer is a music server as older ones are: nothing for an empty
// search, one thing without a list around it, and no tokens if plain.
func otherServer(t *testing.T, plain bool, more *atomic.Bool) *httptest.Server {
	songs := map[string]string{
		"a1": `{"id":"s1","title":"ONDA","artist":"Bia Sol","album":"Outro nome","albumId":"a1","duration":101,"playCount":7,"played":"2024-05-01T10:00:00.123Z","userRating":4},
			{"id":"s2","title":"Sal (Radio)","artist":"Bia Sol • Rui Lua","album":"Mar","albumId":"a1","duration":120,"playCount":2},
			{"id":"s3","title":"Onda","artist":"Bia Sol","album":"Ao vivo","albumId":"a1","duration":250,"playCount":9}`,
		"a2": `{"id":44,"title":"Purr","artist":"The Cats","album":"Milk","albumId":"a2","duration":60,"playCount":1},
			{"id":"s5","title":"Nova - Chegada","artist":"[Unknown Artist]","album":"[Unknown Album]","albumId":"a2","duration":90,"playCount":3}`,
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		say := func(s string) { fmt.Fprintf(w, `{"subsonic-response":{"status":"ok","version":"1.16.1"%s}}`, s) }
		no := func(code int) {
			fmt.Fprintf(w, `{"subsonic-response":{"status":"failed","error":{"code":%d,"message":"no"}}}`, code)
		}
		sum := md5.Sum([]byte("their-secret" + q.Get("s")))
		switch {
		case q.Get("t") != "" && plain:
			no(41)
			return
		case q.Get("u") != "bia" || q.Get("p") != "enc:"+hex.EncodeToString([]byte("their-secret")) && q.Get("t") != hex.EncodeToString(sum[:]):
			no(40)
			return
		}
		list := `{"id":"s1","title":"Onda","artist":"Bia Sol","album":"Mar","duration":100},{"id":44,"title":"Purr","artist":"The Cats","album":"Milk","duration":60}`
		if more.Load() {
			list += `,{"id":"s2","title":"Sal","artist":"Bia Sol","album":"Mar","duration":120}`
		}
		switch strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/music/rest/"), ".view") {
		case "ping":
			say("")
		case "search3":
			say(`,"searchResult3":{}`)
		case "getAlbumList2":
			if q.Get("offset") == "0" {
				say(`,"albumList2":{"album":[{"id":"a1"},{"id":"a2"}]}`)
			} else {
				say(`,"albumList2":{}`)
			}
		case "getAlbum":
			say(`,"album":{"song":[` + songs[q.Get("id")] + `]}`)
		case "getStarred2":
			say(`,"starred2":{"song":{"id":44,"title":"Purr","artist":"The Cats","album":"Milk","duration":60,"starred":"2023-01-02T03:04:05Z"},"album":{"id":"a2","name":"Milk","artist":"The Cats","starred":"2023-01-02T03:04:05Z"},"artist":[{"id":"x","name":"BIA SOL"},{"id":"y","name":"Ghost"}]}`)
		case "getPlaylists":
			say(`,"playlists":{"playlist":[{"id":"p1","name":"Verão","owner":"bia"},{"id":"p2","name":"Of someone else","owner":"rita"}]}`)
		case "getPlaylist":
			say(`,"playlist":{"id":"p1","entry":[` + list + `]}`)
		default:
			no(0)
		}
	}))
}

func TestMusicBring(t *testing.T) {
	m := newMusic(t, false)
	for _, plain := range []bool{false, true} {
		var more atomic.Bool
		ts := otherServer(t, plain, &more)
		defer ts.Close()
		type body = map[string]string
		const at = "/api/m/music/bring"
		state := func(c *client) (b bringing) {
			t.Helper()
			soon(t, "read", func() bool {
				b = bringing{}
				json.Unmarshal(c.ok("GET", at, nil, 200), &b)
				return b.Step != "reading"
			})
			return b
		}
		login := body{"server": ts.URL + "/music/app/#/album", "username": "bia", "password": "their-secret"}

		if !plain {
			// Only an admin says where: others could look around the network.
			m.ana.ok("POST", at, login, 403)
			for _, b := range []body{{"server": "ftp://x", "username": "a", "password": "b"}, {"server": "http://a:b@x", "username": "a", "password": "b"}} {
				m.admin.ok("POST", at, b, 400)
			}
			if b := string(m.admin.ok("POST", at, body{"server": ts.URL + "/music", "username": "bia", "password": "wrong-one"}, 502)); !strings.Contains(b, "username or password") || strings.Contains(b, "wrong-one") {
				t.Fatal(b)
			}
			m.admin.ok("POST", at, body{"server": ts.URL, "username": "bia", "password": "wrong-one"}, 502)
			away := httptest.NewServer(http.RedirectHandler("http://localhost:1/", 302))
			defer away.Close()
			if b := string(m.admin.ok("POST", at, body{"server": away.URL, "username": "bia", "password": "x"}, 502)); !strings.Contains(b, "another one") {
				t.Fatal(b)
			}
			m.admin.ok("POST", at+"/save", nil, 409)
		}
		m.admin.ok("POST", at, login, 200)
		b := state(m.admin)
		if p := b.Plan; b.Step != "ready" || b.Server != ts.URL+"/music" || p.Songs != 5 || p.Found != 4 || p.Played != 4 || p.Plays != 13 || p.Starred != 1 || p.Rated != 1 || p.Albums != 1 || p.Artists != 1 ||
			p.Missing != 1 || p.MissingList[0].Title != "Onda" || len(p.Playlists) != 1 || p.Playlists[0].Found != 2 {
			t.Fatalf("%+v", b)
		}
		if plain {
			continue
		}
		// Nothing is written before the person says so.
		if s := m.rita.ok("getStarred2").Starred2; len(s.Song) != 0 {
			t.Fatalf("%+v", s)
		}
		// What was done here counts too: more plays, and an own rating.
		all := m.rita.all()
		m.rita.ok("setRating", "id", all["Onda"].ID, "rating", "2")
		for range 5 {
			m.rita.ok("scrobble", "id", all["Purr"].ID)
		}
		for range 2 { // twice is as good as once
			m.admin.ok("POST", at+"/save", nil, 200)
			var got string
			m.s.DB.QueryRow(`SELECT group_concat(s.title || ' ' || m.plays || ' ' || m.rating || ' ' || coalesce(m.starred, '-'), '; ' ORDER BY s.title) FROM music_songs s JOIN music_marks m ON m.song_id = s.id AND m.user_id = 1`).Scan(&got)
			if got != "Chegada 3 0 -; Onda 7 2 -; Purr 5 0 1672628645; Sal 2 0 -" {
				t.Fatal(got)
			}
			if s := m.rita.ok("getStarred2").Starred2; songTitles(s.Song) != "Purr" || songTitles(s.Album) != "Milk" || len(s.Artist) != 1 {
				t.Fatalf("%+v", s)
			}
			var lists int
			if m.s.DB.QueryRow(`SELECT count(*) FROM music_playlists`).Scan(&lists); lists != 1 {
				t.Fatal(lists)
			}
			m.admin.ok("GET", at, nil, 200)
			m.admin.ok("POST", at, login, 200)
			if b = state(m.admin); b.Plan.Playlists[0].State != "same" {
				t.Fatalf("%+v", b)
			}
		}
		// A longer list there comes along, unless it was changed here.
		more.Store(true)
		m.admin.ok("POST", at, login, 200)
		if b = state(m.admin); b.Plan.Playlists[0].State != "update" || b.Plan.Playlists[0].Found != 3 {
			t.Fatalf("%+v", b)
		}
		var id int64
		m.s.DB.QueryRow(`SELECT id FROM music_playlists`).Scan(&id)
		m.rita.ok("updatePlaylist", "playlistId", fmt.Sprint(id), "songIndexToRemove", "0")
		if b = state(m.admin); b.Plan.Playlists[0].State != "changed" {
			t.Fatalf("%+v", b)
		}
		m.admin.ok("POST", at+"/save", nil, 200)
		var n int
		if m.s.DB.QueryRow(`SELECT count(*) FROM music_playlist_songs`).Scan(&n); n != 1 {
			t.Fatal(n)
		}
		// Someone else: their own login, the admin's server whatever they
		// send, and only the songs they can open.
		m.ana.ok("POST", at, body{"server": "http://localhost:1", "username": "bia", "password": "their-secret"}, 200)
		if b = state(m.ana); b.Step != "ready" || b.Server != ts.URL+"/music" || b.Plan.Found != 3 || b.Plan.Missing != 2 {
			t.Fatalf("%+v", b)
		}
		if b = state(m.admin); b.Step != "" {
			t.Fatalf("someone else's: %+v", b)
		}
		m.ana.ok("DELETE", at, nil, 200)
		if b = state(m.ana); b.Step != "" {
			t.Fatalf("%+v", b)
		}
	}
}
