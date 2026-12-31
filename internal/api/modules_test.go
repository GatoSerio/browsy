package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/books"
)

func init() { books.LookEvery = 30 * time.Millisecond }

func TestModulesOff(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	c.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	c.ok("GET", "/api/m/books/", nil, 404)
	if b := c.ok("GET", "/api/me", nil, 200); !strings.Contains(string(b), `"modules":[]`) {
		t.Fatalf("%s", b)
	}
	var n int
	srvOf(e).DB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name LIKE 'books%'`).Scan(&n)
	if n != 0 {
		t.Fatal("a module that is off made tables")
	}
}

func TestModuleUnknown(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"nonsense", "books", "books"} })
	if ids := srvOf(e).moduleIDs(); len(ids) != 1 || ids[0] != "books" {
		t.Fatal(ids)
	}
}

func bookFile(t *testing.T, p, title, author, extra string) {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, s := range map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="b.opf"/></rootfiles></container>`,
		"b.opf":                  `<package><metadata><title>` + title + `</title><creator>` + author + `</creator>` + extra + `</metadata></package>`,
	} {
		w, _ := z.Create(name)
		w.Write([]byte(s))
	}
	z.Close()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

type tBook struct {
	ID      int64
	Title   string
	Series  string
	Year    int
	Edited  bool
	CanEdit bool
	Authors []struct {
		ID   int64
		Name string
	}
	Files   []struct{ Disk, Path, Format string }
	Shelves []int64
}

func (c *client) books(query string) []tBook {
	c.e.t.Helper()
	var out struct {
		Books []tBook
		Total int
	}
	json.Unmarshal(c.ok("GET", "/api/m/books/?"+query, nil, 200), &out)
	return out.Books
}

func titles(bs []tBook) string {
	var out []string
	for _, b := range bs {
		out = append(out, b.Title)
	}
	return strings.Join(out, "|")
}

func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never happened: " + what)
}

func TestBooks(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	bookFile(t, filepath.Join(lib, "maias.epub"), "Os Maias", "Eça de Queirós", `<language>pt</language><date>1888</date>`)
	bookFile(t, filepath.Join(lib, "Kid", "hobbit.epub"), "The Hobbit", "J.R.R. Tolkien", `<meta name="calibre:series" content="Middle-earth"/>`)
	os.WriteFile(filepath.Join(lib, "Eca de Queiros - Os Maias.m4b"), []byte("not really audio"), 0o644)
	os.WriteFile(filepath.Join(lib, "Private notes.pdf"), []byte("%PDF"), 0o644)
	bookFile(t, filepath.Join(lib, ".hidden", "x.epub"), "Hidden", "X", "")
	bookFile(t, filepath.Join(e.disks, "media", "outside.epub"), "Outside", "X", "")
	os.Symlink(filepath.Join(e.disks, "media", "outside.epub"), filepath.Join(lib, "link.epub"))

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	scan := func() { s.Index.ScanDisk(ctx, "media") }
	scan()

	// The library is what an admin chose.
	e.client().ok("GET", "/api/m/books/", nil, 401)
	ana.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 403)
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Nope"}, 404)
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "three books, all read", func() bool {
		return strings.Contains(string(admin.ok("GET", "/api/m/books/status", nil, 200)), `"reading":false`) && len(admin.books("")) == 3
	})

	if b := string(admin.ok("GET", "/api/m/books/?limit=1&offset=1", nil, 200)); !strings.Contains(b, `"total":3`) || strings.Count(b, `"title"`) != 1 {
		t.Fatal(b)
	}
	// The EPUB and the audiobook are one book; articles don't sort.
	all := admin.books("")
	if got := titles(all); got != "The Hobbit|Os Maias|Private notes" {
		t.Fatal(got)
	}
	maias := all[1]
	if len(maias.Files) != 2 || maias.Files[0].Format != "epub" || maias.Files[1].Format != "m4b" || maias.Authors[0].Name != "Eça de Queirós" || maias.Year != 1888 {
		t.Fatalf("%+v", maias)
	}
	for q, want := range map[string]string{
		"q=eca+mai": "Os Maias", "q=%22": "", "q=tolk": "The Hobbit", "format=pdf": "Private notes", "series=middle-earth": "The Hobbit",
		"sort=author": "Os Maias|The Hobbit|Private notes", fmt.Sprintf("author=%d", maias.Authors[0].ID): "Os Maias", "author=x": "", "shelf=": "",
	} {
		if got := titles(admin.books(q)); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}

	// People see the books they can read a file of, and only those files.
	hobbit := all[0]
	path := func(b tBook) string { return fmt.Sprintf("/api/m/books/books/%d", b.ID) }
	if got := ana.books(""); len(got) != 0 {
		t.Fatalf("ana sees %v", got)
	}
	ana.ok("GET", path(maias), nil, 404)
	var users []struct {
		ID       int64
		Username string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	var anaID int64
	for _, u := range users {
		if u.Username == "ana" {
			anaID = u.ID
		}
	}
	grant := func(p, access string) {
		t.Helper()
		admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": anaID, "disk": "media", "path": p, "access": access}, 200)
	}
	grant("Livros", "read")
	grant("Livros/Kid", "none")
	grant("Livros/maias.epub", "none")
	if got := ana.books(""); titles(got) != "Os Maias|Private notes" || len(got[0].Files) != 1 || got[0].Files[0].Format != "m4b" {
		t.Fatalf("%+v", got)
	}
	for _, list := range []string{"authors", "series"} {
		if b := string(ana.ok("GET", "/api/m/books/"+list, nil, 200)); strings.Contains(b, "Tolkien") || strings.Contains(b, "Middle") {
			t.Fatalf("%s: %s", list, b)
		}
	}
	ana.ok("GET", path(hobbit), nil, 404)

	// Shelves are each person's own.
	var shelf struct{ ID int64 }
	json.Unmarshal(ana.ok("POST", "/api/m/books/shelves", map[string]string{"name": "To read"}, 200), &shelf)
	ana.ok("POST", "/api/m/books/shelves", map[string]string{"name": "to READ"}, 409)
	ana.ok("POST", "/api/m/books/shelves", map[string]string{"name": " "}, 400)
	on := func(b tBook) string { return fmt.Sprintf("/api/m/books/shelves/%d/books/%d", shelf.ID, b.ID) }
	ana.ok("PUT", on(maias), nil, 200)
	ana.ok("PUT", on(maias), nil, 200)
	ana.ok("PUT", on(hobbit), nil, 404)
	admin.ok("PUT", on(maias), nil, 404)
	admin.ok("DELETE", on(maias), nil, 404)
	admin.ok("DELETE", fmt.Sprintf("/api/m/books/shelves/%d", shelf.ID), nil, 404)
	onShelf := fmt.Sprintf("shelf=%d", shelf.ID)
	if got := titles(ana.books(onShelf)); got != "Os Maias" {
		t.Fatal(got)
	}
	if got := admin.books(onShelf); len(got) != 0 {
		t.Fatal("someone else's shelf shows")
	}

	// Typed details need the right to change the files, and win over them.
	edit := map[string]any{"title": "Os Maias (1888)", "authors": []string{"Eça de Queirós"}, "series": "", "seriesIndex": 0, "year": 1888, "language": "pt", "publisher": "", "description": "", "isbn": ""}
	ana.ok("PATCH", path(maias), edit, 403)
	bad := map[string]any{"title": "x", "isbn": "123"}
	admin.ok("PATCH", path(maias), bad, 400)
	admin.ok("PATCH", path(maias), map[string]any{"title": " "}, 400)
	admin.ok("PATCH", path(maias), edit, 200)

	// Moved outside Browsy: the same book, still on the shelf. As halfway
	// through a scan, the index knows its new place and still lists the old one.
	os.MkdirAll(filepath.Join(lib, "Eça"), 0o755)
	if err := os.Rename(filepath.Join(lib, "maias.epub"), filepath.Join(lib, "Eça", "novo.epub")); err != nil {
		t.Fatal(err)
	}
	s.Index.RefreshDir(ctx, "media", "Livros/Eça")
	var got tBook
	load := func(c *client) tBook {
		got = tBook{}
		json.Unmarshal(c.ok("GET", path(maias), nil, 200), &got)
		return got
	}
	soon(t, "the moved file is known", func() bool {
		b := load(admin)
		return len(b.Files) == 2 && b.Files[0].Path == "Livros/Eça/novo.epub"
	})
	scan()
	time.Sleep(3 * books.LookEvery)
	load(admin)
	if len(got.Files) != 2 || !got.Edited || got.Title != "Os Maias (1888)" || len(load(ana).Shelves) != 1 {
		t.Fatalf("%+v", got)
	}

	// Moved by Browsy: the library's folder follows.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "", "from": "Livros", "to": "Books"}, 200)
	scan()
	soon(t, "the renamed folder is the library", func() bool {
		b := admin.books("")
		return len(b) == 3 && strings.HasPrefix(b[0].Files[0].Path, "Books/")
	})
	if b := string(admin.ok("GET", "/api/m/books/admin/folders", nil, 200)); !strings.Contains(b, `"path":"Books"`) {
		t.Fatal(b)
	}

	// Back to what the files say.
	admin.ok("DELETE", path(maias)+"/edits", nil, 200)
	if b := load(admin); b.Edited || b.Title != "Os Maias" {
		t.Fatalf("%+v", b)
	}

	// Deleted and restored: gone, then back with its shelf.
	ana.ok("PUT", on(all[2]), nil, 200)
	notes := filepath.Join(e.disks, "media", "Books", "Private notes.pdf")
	os.Rename(notes, filepath.Join(e.disks, "notes.tmp"))
	scan()
	soon(t, "gone for ana", func() bool { return titles(ana.books(onShelf)) == "Os Maias" })
	os.Rename(filepath.Join(e.disks, "notes.tmp"), notes)
	scan()
	soon(t, "back for ana", func() bool { return titles(ana.books(onShelf)) == "Os Maias|Private notes" })

	// Without its folder the library is empty; with it, the books are the same ones.
	var folders []struct{ ID int64 }
	json.Unmarshal(admin.ok("GET", "/api/m/books/admin/folders", nil, 200), &folders)
	admin.ok("DELETE", fmt.Sprintf("/api/m/books/admin/folders/%d", folders[0].ID), nil, 200)
	soon(t, "no books", func() bool { return len(admin.books("")) == 0 })
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Books"}, 200)
	soon(t, "the same books", func() bool { b := admin.books(""); return len(b) == 3 && b[1].ID == maias.ID })

	// Shelves go with their person.
	admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d", anaID), nil, 200)
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM books_shelf_books`).Scan(&n)
	if n != 0 {
		t.Fatal("shelves left behind")
	}
}
