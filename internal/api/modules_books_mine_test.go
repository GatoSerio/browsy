package api

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
)

func TestBooksMine(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	for _, n := range []string{"1", "2", "4", "7"} {
		bookFile(t, filepath.Join(lib, n+".epub"), "Tome "+n, "A Writer", "")
	}
	bookFile(t, filepath.Join(lib, "alone.epub"), "Alone", "A Writer", "")
	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "owner", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros/1.epub", "access": "read"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 5 })
	id := map[string]int64{}
	for _, b := range admin.books("") {
		id[strings.TrimPrefix(b.Title, "Tome ")] = b.ID
	}
	for _, n := range []int{1, 2, 4, 7} {
		admin.ok("PATCH", fmt.Sprintf("/api/m/books/books/%d", id[fmt.Sprint(n)]), map[string]any{"title": fmt.Sprintf("Tome %d", n), "authors": []string{"A Writer"}, "series": "Tomes", "seriesIndex": n}, 200)
	}
	at := func(n string) string { return fmt.Sprintf("/api/m/books/books/%d", id[n]) }
	list := func(c *client, q string) string { t.Helper(); return titles(c.books(q)) }
	is := func(c *client, q, want string) {
		t.Helper()
		if got := list(c, q); got != want {
			t.Fatalf("%s: %q, want %q", q, got, want)
		}
	}
	type series struct {
		Name        string
		Books, Read int
		Missing     []int
		Next        int64
	}
	look := func(c *client) series {
		t.Helper()
		var out []series
		json.Unmarshal(c.ok("GET", "/api/m/books/series", nil, 200), &out)
		if len(out) != 1 {
			t.Fatal(out)
		}
		return out[0]
	}
	next := func(c *client) string {
		t.Helper()
		var h struct{ Next []tBook }
		json.Unmarshal(c.ok("GET", "/api/m/books/home", nil, 200), &h)
		return titles(h.Next)
	}

	if x := look(admin); x.Books != 4 || x.Read != 0 || fmt.Sprint(x.Missing) != "[3 5 6]" || x.Next != id["1"] || next(admin) != "" {
		t.Fatal(x, next(admin))
	}

	// Each has their own stars and list, for what they can open.
	admin.ok("PUT", at("1")+"/mine", map[string]any{"want": true}, 200)
	admin.ok("PUT", at("4")+"/mine", map[string]any{"stars": 5}, 200)
	admin.ok("PUT", at("1")+"/mine", map[string]any{"stars": 2}, 200)
	admin.ok("PUT", at("1")+"/mine", map[string]any{"stars": 6}, 400)
	ana.ok("PUT", at("2")+"/mine", map[string]any{"stars": 1}, 404)
	is(admin, "state=want", "Tome 1") // the stars left it
	is(ana, "state=want", "")
	is(admin, "sort=stars&limit=2", "Tome 4|Tome 1")
	is(admin, "state=unread&limit=200", "Alone|Tome 1|Tome 2|Tome 4|Tome 7")

	// Started, it is no longer to be read; finished, the next one is.
	place := func(n string, progress float64, finished bool) {
		t.Helper()
		admin.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/" + n + ".epub", "progress": progress, "finished": finished}, 204)
	}
	place("1", 0.4, false)
	is(admin, "state=want", "")
	is(admin, "state=reading", "Tome 1")
	is(admin, "state=read", "")
	admin.ok("PUT", at("1")+"/finished", nil, 200)
	is(admin, "state=read", "Tome 1")
	is(admin, "state=reading", "")
	is(admin, "state=unread", "Alone|Tome 2|Tome 4|Tome 7")
	if x := look(admin); x.Read != 1 || x.Next != id["2"] || next(admin) != "Tome 2" {
		t.Fatal(x, next(admin))
	}
	if x := look(ana); x.Books != 1 || x.Read != 0 || x.Next != id["1"] || len(x.Missing) != 0 || next(ana) != "" {
		t.Fatal(x)
	}
	place("2", 0.1, false) // it shows under Continue already
	if x := look(admin); x.Next != id["2"] || next(admin) != "" {
		t.Fatal(x, next(admin))
	}
	admin.ok("DELETE", at("2")+"/place", nil, 200)
	admin.ok("PUT", at("4")+"/finished", nil, 200) // 2 was skipped
	if x := look(admin); x.Read != 2 || x.Next != id["7"] || next(admin) != "Tome 7" {
		t.Fatal(x, next(admin))
	}
	admin.ok("PUT", at("7")+"/finished", nil, 200)
	if x := look(admin); x.Next != 0 || next(admin) != "" {
		t.Fatal(x, next(admin))
	}
}
