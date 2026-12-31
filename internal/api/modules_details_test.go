package api

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/books"
)

func TestBooksDetailsWritten(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search.json":
			io.WriteString(w, `{"docs":[{"key":"/works/OL1W","title":"Emma","author_name":["Jane Austen"],"cover_i":7,"first_publish_year":1815}]}`)
		case "/works/OL1W.json":
			io.WriteString(w, `{"description":"A matchmaker"}`)
		case "/b/id/7-L.jpg":
			png.Encode(w, image.NewGray(image.Rect(0, 0, 100, 150)))
		default:
			w.WriteHeader(404)
		}
	}))
	old := books.Sources
	books.Sources.OpenLibrary, books.Sources.OpenLibraryCovers, books.Sources.Google, books.Sources.GoogleCovers = src.URL, src.URL, src.URL, src.URL
	t.Cleanup(func() { books.Sources = old; src.Close() })

	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	realEPUB(t, filepath.Join(lib, "a", "maias.epub"), "maias FINAL", "Eca", nil)
	realEPUB(t, filepath.Join(lib, "emma.epub"), "Emma", "Jane Austen", nil)
	realEPUB(t, filepath.Join(lib, "drm.epub"), "Locked", "Ana Um", map[string]string{"META-INF/rights.xml": "<x/>"})
	calibre := "<package><metadata><title>maias FINAL</title><creator>Eca</creator></metadata></package>"
	os.WriteFile(filepath.Join(lib, "a", "metadata.opf"), []byte(calibre), 0o644)
	before := time.Now().Add(-time.Hour)
	filepath.Walk(lib, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, before, before) })

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 3 })
	for _, p := range []string{"details", "lookup"} {
		ana.ok("GET", "/api/m/books/admin/"+p, nil, 403)
	}

	type row struct {
		ID, Book         int64
		Title, To, State string
		Changes          []struct{ Field, From, To string }
	}
	plan := func(query string) map[string]row {
		t.Helper()
		var p struct{ Files []row }
		json.Unmarshal(admin.ok("GET", "/api/m/books/admin/details?"+query, nil, 200), &p)
		by := map[string]row{}
		for _, f := range p.Files {
			by[f.Title] = f
		}
		return by
	}
	write := func(inside, trash bool, want string, x row) { // want: why not
		t.Helper()
		admin.ok("POST", "/api/m/books/admin/details", map[string]any{"inside": inside, "trashOpf": trash, "only": []int64{x.ID}}, 200)
		kind := "beside"
		if inside {
			kind = "inside"
		}
		if why := admin.booksWorked(kind)[itoa(x.ID)]; !strings.Contains(why, want) || (why == "") != (want == "") {
			t.Fatalf("%s, want %s", why, want)
		}
	}
	if p := plan(""); len(p) != 0 {
		t.Fatalf("%+v", p)
	}
	ids := map[string]int64{}
	for _, b := range admin.books("") {
		ids[b.Title] = b.ID
	}
	edit := func(title string, to map[string]any) {
		t.Helper()
		admin.ok("PATCH", "/api/m/books/books/"+itoa(ids[title]), to, 200)
	}
	edit("maias FINAL", map[string]any{"title": "Os Maias", "authors": []string{"Eça de Queirós"}, "year": 1888, "language": "pt", "description": "Uma família"})
	edit("Locked", map[string]any{"title": "Locked", "authors": []string{"Ana Dois"}})

	// Next to the book: a new .opf, Calibre's as it was.
	x := plan("")["Os Maias"]
	if x.To != "Livros/a/maias.opf" || x.State != "ready" || len(x.Changes) != 5 {
		t.Fatalf("%+v", x)
	}
	write(false, false, "changed", row{ID: 999})
	write(false, false, "", x)
	if b, _ := os.ReadFile(filepath.Join(lib, "a", "metadata.opf")); string(b) != calibre {
		t.Fatal("Calibre's file changed")
	}
	if b, _ := os.ReadFile(filepath.Join(lib, "a", "maias.opf")); !strings.Contains(string(b), "Eça de Queirós") {
		t.Fatal(string(b))
	}
	soon(t, "the .opf", func() bool { _, there := plan("")["Os Maias"]; return !there })
	if n := len(admin.books("")); n != 3 {
		t.Fatal(n, "books")
	}

	// Inside: the old file is kept, the .opf goes, and so the place stays.
	admin.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/a/maias.epub", "at": 0, "frac": 0.5, "progress": 0.5}, 204)
	orig, _ := os.ReadFile(filepath.Join(lib, "a", "maias.epub"))
	in := plan("inside=1")
	write(true, true, `protected`, in["Locked"])
	write(true, true, "", in["Os Maias"])
	now, _ := os.ReadFile(filepath.Join(lib, "a", "maias.epub"))
	if string(now) == string(orig) || len(now) == 0 {
		t.Fatal("not written")
	}
	if _, err := os.Lstat(filepath.Join(lib, "a", "maias.opf")); err == nil {
		t.Fatal("the .opf stayed")
	}
	var vs []struct{ ID string }
	raw := admin.ok("GET", "/api/fs/versions?disk=media&path=Livros/a/maias.epub", nil, 200)
	if json.Unmarshal(raw, &vs) != nil {
		var v struct{ Versions []struct{ ID string } }
		json.Unmarshal(raw, &v)
		vs = v.Versions
	}
	if len(vs) != 1 {
		t.Fatal(string(raw))
	}
	if b, _ := os.ReadFile(filepath.Join(e.disks, "media", ".browsy-versions", vs[0].ID)); string(b) != string(orig) {
		t.Fatal("the version isn't the old file")
	}
	soon(t, "the file read again", func() bool { _, there := plan("inside=1")["Os Maias"]; return !there })
	if b := string(admin.ok("GET", "/api/m/books/home", nil, 200)); !strings.Contains(b, `"reading":[{"id"`) {
		t.Fatal(b)
	}
	// The file says it all by itself now.
	admin.ok("DELETE", "/api/m/books/books/"+itoa(ids["maias FINAL"])+"/edits", nil, 200)
	os.Remove(filepath.Join(lib, "a", "metadata.opf"))
	s.Index.ScanDisk(ctx, "media")
	soon(t, "its own details", func() bool {
		return strings.Contains(string(admin.ok("GET", "/api/m/books/books/"+itoa(ids["maias FINAL"]), nil, 200)), "Uma família")
	})

	// Many at once: what is missing is offered, and taken when chosen.
	lookPace := books.LookPace
	books.LookPace = time.Millisecond
	t.Cleanup(func() { books.LookPace = lookPace })
	const at = "/api/m/books/admin/lookup"
	type found struct {
		Rows []struct {
			ID, Book int64
			Error    string
			Changes  []struct {
				Field, To string
				Missing   bool
			}
		}
		Unknown                             []struct{ Title string }
		N, Chosen, None, Last, Todo, Rested int64
	}
	list := func() (f found) {
		t.Helper()
		json.Unmarshal(admin.ok("GET", at, nil, 200), &f)
		return f
	}
	look := func(again bool) found {
		t.Helper()
		admin.ok("POST", at, map[string]bool{"again": again}, 200)
		if failed := admin.booksWorked("look"); len(failed) != 0 {
			t.Fatal(failed)
		}
		return list()
	}
	save := func(want string, f found, flipped ...string) {
		t.Helper()
		admin.ok("POST", at+"/save", map[string]any{"last": f.Last, "flipped": map[int64][]string{f.Rows[0].ID: flipped}}, 200)
		if why := admin.booksWorked("save")[itoa(f.Rows[0].ID)]; !strings.Contains(why, want) || (why == "") != (want == "") {
			t.Fatalf("%s, want %s", why, want)
		}
	}
	ana.ok("POST", at, nil, 403)
	if f := list(); f.Todo != 3 || f.Last != 0 {
		t.Fatalf("%+v", f)
	}
	f := look(false)
	if len(f.Rows) != 1 || f.Rows[0].Book != ids["Emma"] || f.N != 1 || f.Chosen != 1 || f.None != 2 || len(f.Unknown) != 2 || f.Todo != 0 || f.Rested != 2 {
		t.Fatalf("%+v", f)
	}
	if b, _ := json.Marshal(f.Rows[0].Changes); !strings.Contains(string(b), `"To":"A matchmaker","Missing":true`) || !strings.Contains(string(b), `"To":"ol:7","Missing":false`) {
		t.Fatal(string(b))
	}
	save("", f, "cover")
	emma := plan("inside=1")["Emma"]
	if n := len(emma.Changes); n < 2 || emma.Changes[n-1].Field != "cover" {
		t.Fatalf("%+v", emma)
	}
	if f := list(); f.N != 0 || f.Rested != 3 {
		t.Fatalf("%+v", f)
	}
	write(true, false, "", emma)
	soon(t, "the cover inside", func() bool { _, there := plan("inside=1")["Emma"]; return !there })
	// What someone changed meanwhile stays.
	s.DB.Exec(`UPDATE books_books SET description = '' WHERE id = ?`, ids["Emma"])
	if f = look(true); len(f.Rows) != 1 {
		t.Fatalf("%+v", f)
	}
	edit("Emma", map[string]any{"title": "Emma", "authors": []string{"Jane Austen"}, "description": "Mine"})
	save("meanwhile", f)
	if f = list(); len(f.Rows) != 1 || !strings.Contains(f.Rows[0].Error, "meanwhile") {
		t.Fatalf("%+v", f)
	}
	if b := string(admin.ok("GET", "/api/m/books/books/"+itoa(ids["Emma"]), nil, 200)); !strings.Contains(b, "Mine") {
		t.Fatal(b)
	}
	admin.ok("POST", at+"/forget", map[string]any{"last": f.Last}, 204)
	if f = list(); len(f.Rows) != 0 {
		t.Fatalf("%+v", f)
	}
}

func (c *client) booksWorked(kind string) map[string]string {
	c.e.t.Helper()
	return c.workedIn("books", "/api/m/books/admin/work", kind)
}
