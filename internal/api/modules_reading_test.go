package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
)

func TestBooksPlaces(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	bookFile(t, filepath.Join(lib, "maias.epub"), "Os Maias", "Eça de Queirós", "")
	bookFile(t, filepath.Join(lib, "Kid", "hobbit.epub"), "The Hobbit", "J.R.R. Tolkien", "")
	os.WriteFile(filepath.Join(lib, "Eca de Queiros - Os Maias.m4b"), []byte("not really audio"), 0o644)
	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros/Kid", "access": "read"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 2 })

	home := func(c *client) (reading, added string) {
		var h struct{ Reading, Added []tBook }
		json.Unmarshal(c.ok("GET", "/api/m/books/home", nil, 200), &h)
		return titles(h.Reading), titles(h.Added)
	}
	put := func(c *client, path string, progress float64, finished bool, want int) {
		t.Helper()
		c.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": path, "at": 3, "frac": 0.5, "progress": progress, "finished": finished}, want)
		time.Sleep(2 * time.Millisecond) // the order is by the millisecond
	}
	maias, audio, hobbit := "Livros/maias.epub", "Livros/Eca de Queiros - Os Maias.m4b", "Livros/Kid/hobbit.epub"

	put(admin, hobbit, 0, false, 204) // only opened
	if r, a := home(admin); r != "" || (a != "The Hobbit|Os Maias" && a != "Os Maias|The Hobbit") {
		t.Fatal(r, a)
	}
	put(admin, maias, 0.2, false, 204)
	put(admin, hobbit, 0.3, false, 204)
	if r, _ := home(admin); r != "The Hobbit|Os Maias" {
		t.Fatal(r)
	}
	put(admin, audio, 0.1, false, 204)
	if r, _ := home(admin); r != "Os Maias|The Hobbit" {
		t.Fatal(r)
	}

	// Each has their own, in what they can open.
	put(ana, maias, 0.5, false, 404)
	if r, a := home(ana); r != "" || a != "The Hobbit" {
		t.Fatal(r, a)
	}
	put(admin, maias, 1.5, false, 400)
	e.client().ok("GET", "/api/m/books/home", nil, 401)

	// Finishing one of its files leaves the other going.
	put(admin, maias, 1, true, 204)
	if r, _ := home(admin); r != "The Hobbit|Os Maias" && r != "Os Maias|The Hobbit" {
		t.Fatal(r)
	}
	put(admin, audio, 1, true, 204)
	put(admin, audio, 0, false, 204) // looking at it again isn't starting it
	if r, _ := home(admin); r != "The Hobbit" {
		t.Fatal(r)
	}
	id := admin.books("q=hobbit")[0].ID
	admin.ok("PUT", fmt.Sprintf("/api/m/books/books/%d/finished", id), nil, 200)
	if r, _ := home(admin); r != "" {
		t.Fatal(r)
	}
	put(admin, hobbit, 0.1, false, 204) // reading it again
	if r, _ := home(admin); r != "The Hobbit" {
		t.Fatal(r)
	}
	// Moving the file keeps the place.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "Livros/Kid", "from": "hobbit.epub", "to": "h.epub"}, 200)
	if r, _ := home(admin); r != "The Hobbit" {
		t.Fatal(r)
	}
	admin.ok("DELETE", fmt.Sprintf("/api/m/books/books/%d/place", id), nil, 200)
	if r, _ := home(admin); r != "" {
		t.Fatal(r)
	}
}
