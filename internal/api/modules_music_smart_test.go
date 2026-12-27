package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

type tSmart struct{ ID, Rules string }

func (c *client) smart(name, rules string) (s tSmart) {
	c.e.t.Helper()
	json.Unmarshal(c.ok("POST", "/api/m/music/smart", map[string]string{"name": name, "rules": rules}, 200), &s)
	return s
}

func TestMusicSmart(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	entry := func(a musicApp, id string) string {
		t.Helper()
		return songTitles(a.ok("getPlaylist", "id", id).Playlist.Entry)
	}
	m.rita.ok("star", "id", all["Purr"].ID)
	m.rita.ok("setRating", "id", all["Sal"].ID, "rating", "4")
	for _, x := range []struct{ rules, want string }{
		{"genre=pop&sort=title", "Onda|Sal"},
		{"genre=pop&genre=Rock&sort=title", "Onda|Purr|Sal"},
		{"starred=1", "Purr"},
		{"rating=4", "Sal"},
		{"rating=5", ""},
		{"from=1990&to=1999", "Purr"},
		{"bpmFrom=120&bpmTo=130", "Purr"},
		{"sort=longest&size=2", "Sal|Onda"},
		{"added=2&sort=shortest&size=1", "Purr"},
		{"lately=30", ""},
		{"notLately=30&sort=title&size=2&nonsense=1", "Chegada|Onda"},
	} {
		s := m.admin.smart("x", x.rules)
		if got := entry(m.rita, s.ID); got != x.want {
			t.Errorf("%s: %s, want %s", x.rules, got, x.want)
		}
		m.rita.ok("deletePlaylist", "id", s.ID)
	}
	if body := m.admin.ok("POST", "/api/m/music/smart", map[string]string{"name": "x", "rules": "from=1&from=2"}, 400); !strings.Contains(string(body), "rules") {
		t.Fatalf("%s", body)
	}

	// It changes by itself, but not by hand.
	never := m.admin.smart("Never heard", "played=never&sort=title")
	old := func() {
		if _, err := m.s.DB.Exec(`UPDATE music_smart SET made_at = made_at - 100`); err != nil {
			t.Fatal(err)
		}
	}
	m.rita.ok("scrobble", "id", all["Onda"].ID)
	if got := entry(m.rita, never.ID); got != "Chegada|Onda|Purr|Sal" {
		t.Fatal("not before a while", got)
	}
	old()
	if p := m.rita.ok("getPlaylists").Playlists.Playlist; len(p) != 1 || p[0].SongCount != 3 {
		t.Fatalf("%+v", p)
	}
	m.rita.refused(50, "updatePlaylist", "playlistId", never.ID, "songIdToAdd", all["Onda"].ID)
	m.rita.refused(50, "createPlaylist", "playlistId", never.ID, "songId", all["Onda"].ID)
	m.rita.ok("updatePlaylist", "playlistId", never.ID, "name", "New to me", "public", "true")

	// Others have it with the songs they can read, and can't change it.
	if got := entry(m.bia, never.ID); got != "Purr|Sal" {
		t.Fatal(got)
	}
	path := "/api/m/music/smart/" + never.ID
	m.ana.ok("PUT", path, map[string]string{"rules": ""}, 403)
	m.ana.ok("DELETE", path, nil, 403)
	m.ana.ok("POST", "/api/m/music/smart", map[string]string{"rules": "starred=1"}, 400) // no name
	if b := m.ana.ok("GET", "/api/m/music/smart", nil, 200); strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("%s", b)
	}

	m.admin.ok("PUT", path, map[string]string{"rules": "genre=Rock"}, 200)
	if got := entry(m.rita, never.ID); got != "Purr" {
		t.Fatal(got)
	}
	// No order: the same songs all day, unless asked.
	m.admin.ok("PUT", path, map[string]string{"rules": "sort=random"}, 200)
	had := entry(m.rita, never.ID)
	for range 5 {
		old()
		if got := entry(m.rita, never.ID); got != had {
			t.Fatal(got, had)
		}
	}
	again := false
	for range 40 {
		m.admin.ok("POST", path+"/again", nil, 200)
		again = again || entry(m.rita, never.ID) != had
	}
	if !again {
		t.Fatal("always the same order")
	}
	m.admin.ok("DELETE", path, nil, 200)
	m.rita.ok("createPlaylist", "playlistId", never.ID, "songId", all["Onda"].ID)
	if got := entry(m.rita, never.ID); got != "Onda" {
		t.Fatal(got)
	}
	m.admin.ok("DELETE", path, nil, 404)
}

func TestMusicRadio(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	ask := func(c *client, id string, not ...string) (s []tSong) {
		t.Helper()
		json.Unmarshal(c.ok("POST", "/api/m/music/radio", map[string]any{"id": id, "not": not}, 200), &s)
		return s
	}
	got := ask(m.admin, all["Onda"].ID)
	if len(got) != 4 || got[0].Title != "Onda" || got[1].Title != "Sal" {
		t.Fatal(songTitles(got))
	}
	if got := songTitles(ask(m.admin, all["Onda"].ID, all["Onda"].ID, all["Sal"].ID)); got != "Purr|Chegada" && got != "Chegada|Purr" {
		t.Fatal(got)
	}
	if got := ask(m.ana, all["Purr"].ArtistID); len(got) != 3 || got[0].Title != "Purr" {
		t.Fatal(songTitles(got))
	}
	m.ana.ok("POST", "/api/m/music/radio", map[string]any{"id": all["Chegada"].ID}, 404)
	// Music apps get only what has something in common.
	if got := songTitles(m.rita.ok("getSimilarSongs2", "id", all["Onda"].ID).SimilarSongs2.Song); got != "Sal" {
		t.Fatal(got)
	}
}

func TestMusicYear(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	at := func(s string) string {
		x, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(x.UnixMilli())
	}
	for _, p := range [][2]string{
		{"Purr", "2024-05-01T10:00:00Z"},
		{"Onda", "2025-01-01T03:00:00Z"}, // still 2024 in New York
		{"Onda", "2025-03-01T10:00:00Z"}, {"Sal", "2025-03-02T10:00:00Z"}, {"Onda", "2025-03-03T10:00:00Z"}, {"Purr", "2025-03-03T11:00:00Z"},
		{"Onda", "2025-07-09T22:00:00Z"},
	} {
		m.rita.ok("scrobble", "id", all[p[0]].ID, "time", at(p[1]))
	}
	type top struct {
		Name  string
		Plays int
	}
	var y struct {
		Year, Plays, Songs, Artists, Albums, Days, Streak int
		Years, Months, Hours                              []int
		Best                                              struct{ Day string }
		New                                               []top
		Top                                               struct {
			Songs                   []tSong
			Plays                   []int
			Artists, Albums, Genres []top
		}
	}
	get := func(c *client, q string, code int) {
		t.Helper()
		b := c.ok("GET", "/api/m/music/year"+q, nil, code)
		if err := json.Unmarshal(b, &y); err != nil {
			t.Fatal(err)
		}
	}
	get(m.admin, "?year=2025", 200)
	if y.Plays != 6 || y.Songs != 3 || y.Artists != 3 || y.Albums != 2 || y.Days != 5 || y.Streak != 3 || y.Best.Day != "2025-03-03" || !slices.Equal(y.Years, []int{2025, 2024}) || y.Hours[10] == 0 {
		t.Fatalf("%+v", y)
	}
	if songTitles(y.Top.Songs) != "Onda|Purr|Sal" && songTitles(y.Top.Songs) != "Onda|Sal|Purr" || y.Top.Plays[0] != 4 || y.Top.Artists[0].Plays != 5 || y.Top.Genres[0] != (top{"Pop", 5}) {
		t.Fatalf("%+v", y.Top)
	}
	if len(y.New) != 2 || y.New[0].Plays != 5 {
		t.Fatalf("%+v", y.New)
	}
	get(m.admin, "?zone=America/New_York", 200)
	if y.Year != 2025 || y.Plays != 5 || y.Months[0] != 0 {
		t.Fatalf("%+v", y)
	}
	get(m.admin, "?year=1990", 200)
	if y.Plays != 0 {
		t.Fatalf("%+v", y)
	}
	m.ana.ok("GET", "/api/m/music/year?person=1", nil, 404)
	m.admin.ok("PUT", "/api/m/music/listening", map[string]bool{"shown": true}, 200)
	get(m.ana, "?person=1&year=2025", 200)
	if y.Plays != 6 {
		t.Fatalf("%+v", y)
	}
}
