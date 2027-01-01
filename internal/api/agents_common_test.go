package api

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
)

func TestAgentsStatusAndSearch(t *testing.T) {
	m := newMusic(t, true)
	m.admin.letAgentsIn()
	a, id, _ := m.admin.agent("Claude", "music")
	var is struct {
		Version string
		Key     struct {
			Name     string
			MaySee   []string
			Pictures bool
		}
		NotLetInto         []string
		ToChangeThat       string
		Disks              []struct{ Disk, State, LastLooked string }
		SuggestionsWaiting struct{ All, Yours int }
	}
	a.gets("status", nil, &is)
	if is.Version != "test" || is.Key.Name != "Claude" || !slices.Equal(is.Key.MaySee, []string{"music"}) || is.Key.Pictures || !slices.Equal(is.NotLetInto, []string{"files", "calendar", "contacts", "notes", "recipes", "shares", "care"}) ||
		is.ToChangeThat == "" || len(is.Disks) == 0 || is.Disks[0].State != "done" || is.Disks[0].LastLooked == "" {
		t.Fatalf("%+v", is)
	}
	var l struct {
		Songs []struct{ ID, Title string }
	}
	a.gets("music_find_songs", nil, &l)
	var got struct {
		Found map[string]map[string]any
	}
	a.gets("search", map[string]any{"text": l.Songs[0].Title}, &got)
	if len(got.Found["music_find_songs"]["songs"].([]any)) == 0 || got.Found["files_find"] != nil || len(got.Found) != 3 {
		t.Fatalf("%+v", got)
	}
	a.no("search", map[string]any{"text": " "}, "say what to look for")
	m.admin.ok("PUT", "/api/me/agents/"+itoa(id), map[string]any{"areas": []string{"music", "files"}}, 200)
	a.gets("search", map[string]any{"text": "mp3", "limit": 1}, &got)
	if n := len(got.Found["files_find"]["files"].([]any)); n != 1 {
		t.Fatalf("%d %+v", n, got)
	}
	var new map[string]map[string]json.RawMessage
	a.gets("recent", nil, &new)
	if new["music"]["added"] == nil || new["music"]["played"] == nil || new["files"]["changed"] == nil || new["files"]["used"] == nil {
		t.Fatalf("%s", new)
	}
	if s, _ := a.use("recent", nil); strings.Contains(s, `"error"`) {
		t.Fatal(s)
	}
}

// What a person can't open doesn't show, however it is asked for.
func TestAgentsCommonAccess(t *testing.T) {
	e, _, ana := filesEnv(t)
	a, _, _ := ana.agent("Claude", "files")
	secret := filepath.Join(e.disks, "media", "Hidden", "topsecret.txt")
	os.MkdirAll(filepath.Dir(secret), 0o755)
	writeFile(t, secret, []byte("x"))
	srvOf(e).Index.ScanDisk(t.Context(), "media")
	srvOf(e).DB.Exec(`INSERT INTO recent(user_id, disk, path, action, at) SELECT id, 'media', 'Hidden/topsecret.txt', 'opened', 1 FROM users`)
	for tool, args := range map[string]any{"search": map[string]any{"text": "topsecret"}, "recent": nil, "status": nil} {
		if s, ok := a.use(tool, args); !ok || strings.Contains(s, "topsecret.txt") {
			t.Fatal(tool, ok, s)
		}
	}
}

func TestAgentsCheckAndWithdraw(t *testing.T) {
	m := newMusic(t, true)
	m.admin.letAgentsIn()
	a, _, _ := m.admin.agent("Claude", "music")
	other, _, _ := m.admin.agent("Muse", "music")
	var l struct{ Songs []struct{ ID string } }
	a.gets("music_find_songs", nil, &l)
	song := func(i int, year string) any {
		return map[string]any{"id": l.Songs[i].ID, "set": map[string]any{"year": year}}
	}
	ask := map[string]any{"title": "Anos", "why": "Do disco", "songs": []any{song(0, "1971"), song(1, "1972"), map[string]any{"id": "so-none", "set": map[string]any{"year": "1"}}}, "check": true}
	var would struct {
		WouldSuggest []struct {
			Key     string
			Changes []struct{ Field, To string }
		}
		LeftOut []struct{ ID, Why string }
	}
	a.gets("music_suggest_details", ask, &would)
	if len(would.WouldSuggest) != 2 || would.WouldSuggest[0].Changes[0].To != "1971" || len(would.LeftOut) != 1 {
		t.Fatalf("%+v", would)
	}
	type tList struct {
		Suggestions []struct{ ID, Waiting int }
	}
	list := func() (out tList) { a.gets("suggestions", nil, &out); return out }
	if n := len(list().Suggestions); n != 0 {
		t.Fatal(n)
	}
	a.no("music_suggest_details", map[string]any{"title": "x", "why": "y", "songs": []any{}, "check": "maybe"}, "check")
	ask["check"] = false
	var did struct{ Suggested int }
	if a.gets("music_suggest_details", ask, &did); did.Suggested != 2 {
		t.Fatal(did)
	}
	id := list().Suggestions[0].ID
	other.no("suggestions_withdraw", map[string]any{"id": id}, "no such suggestion")
	var back struct{ Withdrawn int }
	if a.gets("suggestions_withdraw", map[string]any{"id": id, "things": []string{l.Songs[0].ID}}, &back); back.Withdrawn != 1 || list().Suggestions[0].Waiting != 1 {
		t.Fatal(back, list())
	}
	if page := m.admin.suggestion(int64(id)); len(page) != 1 {
		t.Fatal(page)
	}
	if a.gets("suggestions_withdraw", map[string]any{"id": id}, &back); back.Withdrawn != 1 || len(list().Suggestions) != 0 {
		t.Fatal(back, list())
	}
	// It may be suggested again.
	if a.gets("music_suggest_details", ask, &did); did.Suggested != 2 {
		t.Fatal(did)
	}
}

func TestAgentsMarks(t *testing.T) {
	t.Run("music", func(t *testing.T) {
		m := newMusic(t, true)
		m.admin.letAgentsIn()
		a, _, _ := m.admin.agent("Claude", "music")
		var songs struct {
			Songs []struct{ ID, AlbumID string }
		}
		a.gets("music_find_songs", nil, &songs)
		s := songs.Songs[0]
		a.gets("music_mark", map[string]any{"ids": []string{s.ID, s.AlbumID}, "favorite": true, "stars": 4}, nil)
		find := func(args map[string]any) int { a.gets("music_find_songs", args, &songs); return len(songs.Songs) }
		if n := find(map[string]any{"rating": 4}); n != 1 || songs.Songs[0].ID != s.ID {
			t.Fatal(n)
		}
		if n := find(map[string]any{"starred": true}); n != 1 {
			t.Fatal(n)
		}
		a.no("music_mark", map[string]any{"ids": []string{s.ID, "nonsense"}, "stars": 0}, "")
		if n := find(map[string]any{"rating": 4}); n != 1 { // all or none
			t.Fatal(n)
		}
		a.gets("music_mark", map[string]any{"ids": []string{s.ID}, "favorite": false, "stars": 0}, nil)
		if n := find(map[string]any{"rating": 1}) + find(map[string]any{"starred": true}); n != 0 {
			t.Fatal(n)
		}
		a.no("music_mark", map[string]any{"ids": []string{s.ID}}, "say what to change")
	})
	t.Run("movies", func(t *testing.T) {
		m := newMovies(t)
		m.admin.letAgentsIn()
		a, _, _ := m.ana.agent("Claude", "movies")
		var l struct {
			List []struct {
				ID, Kind string
				Seen     bool
				Stars    float64
			}
		}
		find := func(kind string) { l.List = nil; a.gets("movies_find", map[string]any{"kind": kind}, &l) }
		for tool, args := range map[string]any{"recent": nil, "search": map[string]any{"text": "a"}} {
			if s, ok := a.use(tool, args); !ok || strings.Contains(s, `"error"`) || !strings.Contains(s, "movies") {
				t.Fatal(tool, s)
			}
		}
		find("film")
		film := l.List[0].ID
		a.gets("movies_mark", map[string]any{"ids": []string{film}, "seen": true, "day": "2024-02-29", "stars": 3.5}, nil)
		if find("film"); !l.List[0].Seen || l.List[0].Stars != 3.5 {
			t.Fatalf("%+v", l)
		}
		if s, ok := a.use("movies_history", nil); !ok || !strings.Contains(s, "2024-02-29") {
			t.Fatal(s)
		}
		find("series")
		series := l.List[0].ID
		var eps struct{ List []struct{ ID string } }
		s, ok := a.use("movies_episodes", map[string]any{"series": series})
		if json.Unmarshal([]byte(s), &eps); !ok || len(eps.List) == 0 {
			t.Fatal(s)
		}
		a.gets("movies_mark", map[string]any{"ids": []string{eps.List[0].ID}, "seen": true}, nil)
		if find("series"); !l.List[0].Seen {
			t.Fatalf("%+v", l)
		}
		a.gets("movies_mark", map[string]any{"ids": []string{series}, "seen": false}, nil)
		if find("series"); l.List[0].Seen {
			t.Fatalf("%+v", l)
		}
		a.no("movies_mark", map[string]any{"ids": []string{series}, "seen": true, "day": "2024-01-01"}, "whole series")
		a.no("movies_mark", map[string]any{"ids": []string{film}, "seen": true, "day": time.Now().AddDate(0, 0, 2).Format(time.DateOnly)}, "the day")
		a.no("movies_mark", map[string]any{"ids": []string{film}, "stars": math.Pi}, "")
		a.no("movies_mark", map[string]any{"ids": []string{"nonsense"}, "seen": true}, "there is no film")
	})
	t.Run("books", func(t *testing.T) {
		e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		realEPUB(t, filepath.Join(e.disks, "media", "Livros", "emma.epub"), "Emma", "Jane Austen", nil)
		admin := e.client()
		admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
		srvOf(e).startModules(ctx)
		srvOf(e).Index.ScanDisk(ctx, "media")
		admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
		soon(t, "books", func() bool { return len(admin.books("")) == 1 })
		admin.letAgentsIn()
		a, _, _ := admin.agent("Claude", "books")
		var l struct{ Books []struct{ ID int64 } }
		a.gets("books_find", nil, &l)
		id := l.Books[0].ID
		for tool, args := range map[string]any{"recent": nil, "search": map[string]any{"text": "emma"}} {
			if s, ok := a.use(tool, args); !ok || strings.Contains(s, `"error"`) || !strings.Contains(s, "Emma") {
				t.Fatal(tool, s)
			}
		}
		days := func() (out []string) {
			s, _ := a.use("books_history", nil)
			for _, d := range []string{"2020-05-01", "2024-02-29"} {
				if strings.Contains(s, d) {
					out = append(out, d)
				}
			}
			return out
		}
		a.gets("books_mark", map[string]any{"ids": []int64{id}, "read": true, "day": "2024-02-29", "stars": 5}, nil)
		a.gets("books_mark", map[string]any{"ids": []int64{id}, "read": true, "day": "2020-05-01"}, nil) // read twice
		a.gets("books_mark", map[string]any{"ids": []int64{id}, "read": true, "day": "2020-05-01"}, nil)
		if d := days(); len(d) != 2 {
			t.Fatal(d)
		}
		if a.gets("books_find", map[string]any{"state": "read"}, &l); len(l.Books) != 1 {
			t.Fatal(l)
		}
		a.gets("books_mark", map[string]any{"ids": []int64{id}, "read": false}, nil)
		if d := days(); !slices.Equal(d, []string{"2020-05-01"}) {
			t.Fatal(d)
		}
		a.no("books_mark", map[string]any{"ids": []int64{id}, "stars": 6}, "")
		a.no("books_mark", map[string]any{"ids": []int64{id}, "day": "2024-01-01", "stars": 2}, "a day goes with read")
		a.no("books_mark", map[string]any{"ids": []int64{id}}, "say what to change")
	})
}
