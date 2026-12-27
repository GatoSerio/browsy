package api

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
)

func TestBooksYear(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	bookFile(t, filepath.Join(lib, "a.epub"), "Mar", "Ana Sal", "")
	bookFile(t, filepath.Join(lib, "b.epub"), "Rio", "Ana Sal", "")
	me := e.client()
	me.ok("POST", "/api/setup", map[string]string{"username": "owner", "password": "a-long-password"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	me.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(me.books("")) == 2 })
	id := map[string]int64{}
	for _, b := range me.books("") {
		id[b.Title] = b.ID
	}
	type year struct {
		Year, Goal, Days, Streak, Most, Today int
		Years, Done, Read, Heard              []int
		Books                                 []struct {
			ID                  int64
			Title, Authors, Day string
			Book                *struct{ ID int64 }
		}
	}
	look := func(q string) (y year) {
		t.Helper()
		if err := json.Unmarshal(me.ok("GET", "/api/m/books/year"+q, nil, 200), &y); err != nil {
			t.Fatal(err)
		}
		return y
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	place := func(name string, progress float64, finished bool, ago time.Duration) {
		t.Helper()
		exec(`UPDATE books_places SET updated_at = ?`, time.Now().Add(-ago).UnixMilli())
		me.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/" + name + ".epub", "at": 0, "progress": progress, "finished": finished}, 204)
	}
	month := time.Now().UTC().Month() - 1
	if y := look(""); y.Year != time.Now().UTC().Year() || len(y.Books) != 0 || y.Goal != 0 || len(y.Years) != 1 {
		t.Fatalf("%+v", y)
	}

	// The time between two pages counts, but not a night in between.
	place("a", 0.1, false, 0)
	place("a", 0.2, false, 2*time.Minute)
	place("a", 0.3, false, 9*time.Hour)
	place("a", 0.4, false, time.Minute)
	y := look("")
	if got := y.Read[month]; got < 179 || got > 182 || y.Heard[month] != 0 || y.Days != 1 || y.Streak != 1 || y.Today != got {
		t.Fatalf("%+v", y)
	}

	// Finished once, however many times it says so.
	place("a", 1, true, 0)
	place("a", 1, true, 0)
	me.ok("PUT", fmt.Sprintf("/api/m/books/books/%d/finished", id["Mar"]), nil, 200)
	me.ok("PUT", fmt.Sprintf("/api/m/books/books/%d/finished", id["Rio"]), nil, 200)
	y = look("")
	if len(y.Books) != 2 || y.Done[month] != 2 || y.Books[0].Book == nil || y.Books[0].Authors != "Ana Sal" {
		t.Fatalf("%+v", y)
	}
	// Not read after all.
	me.ok("DELETE", fmt.Sprintf("/api/m/books/books/%d/place", id["Rio"]), nil, 200)
	if y = look(""); len(y.Books) != 1 || y.Books[0].Title != "Mar" {
		t.Fatalf("%+v", y)
	}

	// The day, one read elsewhere, and out of the list.
	at := fmt.Sprintf("/api/m/books/finished/%d", y.Books[0].ID)
	me.ok("PUT", at+"?zone=Europe/Lisbon", map[string]string{"day": "2020-01-01"}, 204)
	me.ok("PUT", at, map[string]string{"day": "soon"}, 400)
	if y = look("?year=2020&zone=Europe/Lisbon"); len(y.Books) != 1 || y.Books[0].Day != "2020-01-01" || y.Done[0] != 1 || len(y.Years) != 2 {
		t.Fatalf("%+v", y)
	}
	me.ok("POST", "/api/m/books/finished", map[string]string{"title": " Um livro ", "authors": "Rui", "day": "2020-02-03"}, 204)
	me.ok("POST", "/api/m/books/finished", map[string]string{"title": " ", "day": "2020-02-03"}, 400)
	if y = look("?year=2020"); len(y.Books) != 2 || y.Books[0].Title != "Um livro" || y.Books[0].Book != nil {
		t.Fatalf("%+v", y)
	}
	other := e.client()
	me.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200)
	other.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	other.ok("DELETE", at, nil, 404)
	me.ok("DELETE", at, nil, 204)
	if y = look("?year=2020"); len(y.Books) != 1 {
		t.Fatalf("%+v", y)
	}

	me.ok("PUT", "/api/m/books/goal", map[string]int{"year": 2020, "books": 12}, 204)
	me.ok("PUT", "/api/m/books/goal", map[string]int{"year": 2020, "books": -1}, 400)
	if y = look("?year=2020"); y.Goal != 12 {
		t.Fatalf("%+v", y)
	}
	me.ok("PUT", "/api/m/books/goal", map[string]int{"year": 2020, "books": 0}, 204)
	if y = look("?year=2020"); y.Goal != 0 {
		t.Fatalf("%+v", y)
	}

	// Days in a row, across a year's end.
	exec(`DELETE FROM books_hours`)
	for _, d := range []string{"2019-12-30", "2019-12-31", "2020-01-01", "2020-01-02", "2020-01-05"} {
		x, _ := time.Parse(time.DateOnly, d)
		exec(`INSERT INTO books_hours(user_id, hour, heard) SELECT id, ?, 60 FROM users WHERE username = 'owner'`, x.Unix()/3600+12)
	}
	if y = look("?year=2020"); y.Days != 3 || y.Most != 2 || y.Streak != 0 || y.Heard[0] != 180 {
		t.Fatalf("%+v", y)
	}
}
