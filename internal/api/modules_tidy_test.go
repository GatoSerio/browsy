package api

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/fsx"
)

type tMove struct {
	ID       int64
	Title    string
	Disk     string
	From, To string
	ToDisk   string
	Along    int
	State    string
}

type tPlan struct {
	Moves   []tMove
	InPlace int
}

func TestBooksTidy(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	top := filepath.Join(e.disks, "media")
	lib := filepath.Join(top, "Livros")
	write := func(p, text string) {
		t.Helper()
		os.MkdirAll(filepath.Dir(filepath.Join(top, p)), 0o755)
		if err := os.WriteFile(filepath.Join(top, p), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bookFile(t, filepath.Join(lib, "a", "maias.epub"), "Os Maias", "Eça de Queirós", "<date>1888</date>")
	write("Livros/a/maias.jpg", "its picture")
	write("Livros/a/notes.md", "not a book's")
	// A folder of its own, as Calibre has: its details and cover go along.
	bookFile(t, filepath.Join(lib, "calibre", "Dune (12)", "dune.EPUB"), "Wrong", "Wrong", "")
	write("Livros/calibre/Dune (12)/metadata.opf", "<package><metadata><title>Dune</title><creator>Frank Herbert</creator></metadata></package>")
	write("Livros/calibre/Dune (12)/cover.jpg", "a cover")
	// Twice the same book, and one already in place.
	bookFile(t, filepath.Join(lib, "x1.epub"), "Twice", "Ana Um", "")
	bookFile(t, filepath.Join(lib, "x2.epub"), "Twice", "Ana Um", " ")
	bookFile(t, filepath.Join(lib, "Ana Um", "Good - Ana Um.epub"), "Good", "Ana Um", "")
	// One Ana can open, in a folder given to her.
	bookFile(t, filepath.Join(lib, "Kid", "hobbit.epub"), "The Hobbit", "J.R.R. Tolkien", "")
	bookFile(t, filepath.Join(lib, "_New", "sub", "new.epub"), "Brand New", "Ana Um", "")
	old := time.Now().Add(-time.Hour)
	filepath.Walk(top, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, old, old) })
	bookFile(t, filepath.Join(lib, "late.epub"), "Late", "Ana Um", "")

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros/Kid", "access": "write"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]any{"disk": "media", "path": "Livros"}, 200)
	admin.ok("POST", "/api/m/books/admin/folders", map[string]any{"disk": "media", "path": "Livros/_New", "incoming": true}, 200)
	admin.ok("POST", "/api/m/books/admin/folders", map[string]any{"disk": "media", "path": "Livros", "incoming": true}, 409)
	soon(t, "books", func() bool { return len(admin.books("")) == 8 })
	if b := string(admin.ok("GET", "/api/m/books/status", nil, 200)); !strings.Contains(b, `"arrived":1`) {
		t.Fatal(b)
	}
	if b := string(ana.ok("GET", "/api/m/books/status", nil, 200)); !strings.Contains(b, `"arrived":0`) {
		t.Fatal(b)
	}
	ana.ok("GET", "/api/m/books/admin/tidy", nil, 403)
	ana.ok("POST", "/api/m/books/admin/tidy", map[string]any{}, 403)

	plan := func(query string) (map[string]tMove, tPlan) {
		t.Helper()
		var p tPlan
		json.Unmarshal(admin.ok("GET", "/api/m/books/admin/tidy?"+query, nil, 200), &p)
		by := map[string]tMove{}
		for _, m := range p.Moves {
			by[strings.TrimPrefix(m.From, "Livros/")] = m
		}
		return by, p
	}
	by, p := plan("")
	if len(by) != 6 || p.InPlace != 1 {
		t.Fatalf("%+v", p)
	}
	for from, want := range map[string]struct {
		to, state string
		along     int
	}{
		"a/maias.epub":                {"Eça de Queirós/Os Maias - Eça de Queirós (1888).epub", "ready", 1},
		"calibre/Dune (12)/dune.EPUB": {"Frank Herbert/Dune - Frank Herbert.epub", "ready", 2},
		"x1.epub":                     {"Ana Um/Twice - Ana Um.epub", "ready", 0},
		"x2.epub":                     {"Ana Um/Twice - Ana Um.epub", "taken", 0},
		"late.epub":                   {"Ana Um/Late - Ana Um.epub", "arriving", 0},
		"Kid/hobbit.epub":             {"J.R.R. Tolkien/The Hobbit - J.R.R. Tolkien.epub", "audience", 0},
	} {
		if m := by[from]; m.To != "Livros/"+want.to || m.State != want.state || m.Along != want.along {
			t.Errorf("%s: %+v", from, m)
		}
	}
	admin.ok("GET", "/api/m/books/admin/tidy?pattern="+url.QueryEscape("{nope}"), nil, 400)

	// Whoever reads, shelves or edits a book finds it as it was after a move.
	find := func(title string) tBook {
		t.Helper()
		for _, b := range admin.books("") {
			if b.Title == title {
				return b
			}
		}
		t.Fatal("no " + title)
		return tBook{}
	}
	dune := find("Dune")
	admin.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/calibre/Dune (12)/dune.EPUB", "at": 3, "progress": 0.4}, 204)

	move := func(pattern string, want string, ms ...tMove) {
		t.Helper()
		var list []map[string]any
		for _, m := range ms {
			list = append(list, map[string]any{"id": m.ID, "toDisk": m.ToDisk, "to": m.To})
		}
		b := string(admin.ok("POST", "/api/m/books/admin/tidy", map[string]any{"pattern": pattern, "incoming": strings.Contains(want, "incoming"), "moves": list}, 200))
		if !strings.Contains(b, strings.TrimPrefix(want, "incoming ")) {
			t.Fatalf("%s, want %s", b, want)
		}
	}
	// Shown one place, asked for another: nothing moves.
	odd := by["x1.epub"]
	odd.To = "Livros/../../etc/x.epub"
	move("", `"moved":0`, odd)
	move("{title}", `"moved":0`, by["x1.epub"])
	move("", `"moved":0`, by["x2.epub"], by["late.epub"])
	// Someone took the name meanwhile: it isn't replaced.
	write("Livros/Ana Um/Twice - Ana Um.epub", "mine")
	move("", `"moved":0`, by["x1.epub"])
	if b, _ := os.ReadFile(filepath.Join(lib, "Ana Um", "Twice - Ana Um.epub")); string(b) != "mine" {
		t.Fatal("replaced")
	}
	os.Remove(filepath.Join(lib, "Ana Um", "Twice - Ana Um.epub"))

	move("", `"moved":3`, by["a/maias.epub"], by["calibre/Dune (12)/dune.EPUB"], by["Kid/hobbit.epub"])
	for p, there := range map[string]bool{
		"Eça de Queirós/Os Maias - Eça de Queirós (1888).epub": true,
		"Eça de Queirós/Os Maias - Eça de Queirós (1888).jpg":  true,
		"a/notes.md": true, // so its folder stays
		"Frank Herbert/Dune - Frank Herbert.epub":         true,
		"Frank Herbert/Dune - Frank Herbert.opf":          true,
		"Frank Herbert/Dune - Frank Herbert.jpg":          true,
		"calibre":                                         false,
		"Kid":                                             true, // empty, but Ana's
		"J.R.R. Tolkien/The Hobbit - J.R.R. Tolkien.epub": true,
	} {
		if _, err := os.Lstat(filepath.Join(lib, p)); (err == nil) != there {
			t.Errorf("%s: %v", p, err)
		}
	}
	// The details still come from its .opf, also after all is read again.
	soon(t, "the index", func() bool { _, p := plan(""); return p.InPlace == 4 })
	now := time.Now().Add(-10 * time.Minute)
	os.Chtimes(filepath.Join(lib, "Frank Herbert", "Dune - Frank Herbert.epub"), now, now)
	s.Index.ScanDisk(ctx, "media")
	time.Sleep(200 * time.Millisecond)
	if b := find("Dune"); b.ID != dune.ID || len(b.Files) != 1 || !strings.HasPrefix(b.Files[0].Path, "Livros/Frank Herbert/") {
		t.Fatalf("%+v", b)
	}
	if b := string(admin.ok("GET", "/api/m/books/home", nil, 200)); !strings.Contains(b, `"reading":[{"id"`) {
		t.Fatal(b)
	}

	// New books.
	in, _ := plan("incoming=1")
	if m := in["_New/sub/new.epub"]; len(in) != 1 || m.To != "Livros/Ana Um/Brand New - Ana Um.epub" || m.State != "ready" {
		t.Fatalf("%+v", in)
	}
	move("", `incoming "moved":1`, in["_New/sub/new.epub"])
	if _, err := os.Lstat(filepath.Join(lib, "_New", "sub")); err == nil {
		t.Error("the empty folder stayed")
	}
	if _, err := os.Lstat(filepath.Join(lib, "_New")); err != nil {
		t.Error("the folder for new books went away")
	}
	if b := string(admin.ok("GET", "/api/m/books/status", nil, 200)); !strings.Contains(b, `"arrived":0`) {
		t.Fatal(b)
	}
}

// A link in the way leads nowhere it shouldn't.
func TestBooksTidyLinks(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	bookFile(t, filepath.Join(lib, "x.epub"), "X", "Out Side", "")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(lib, "x.epub"), old, old)
	out := t.TempDir()
	os.Symlink(out, filepath.Join(lib, "Out Side"))
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]any{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 1 })
	var p tPlan
	json.Unmarshal(admin.ok("GET", "/api/m/books/admin/tidy", nil, 200), &p)
	m := p.Moves[0]
	b := string(admin.ok("POST", "/api/m/books/admin/tidy", map[string]any{"moves": []map[string]any{{"id": m.ID, "toDisk": m.ToDisk, "to": m.To}}}, 200))
	if !strings.Contains(b, `"moved":0`) {
		t.Fatal(b)
	}
	if des, _ := os.ReadDir(out); len(des) != 0 {
		t.Fatal("written outside the disk")
	}
	if _, err := os.Lstat(filepath.Join(lib, "x.epub")); err != nil {
		t.Fatal(err)
	}
}

// Between disks the book is copied, and the original goes to the trash.
func TestBooksTidyDisks(t *testing.T) {
	shm, err := os.MkdirTemp("/dev/shm", "browsy-test-")
	if err != nil {
		t.Skip("no other filesystem to try with")
	}
	t.Cleanup(func() { os.RemoveAll(shm) })
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	other := filepath.Join(e.disks, "other")
	os.Mkdir(other, 0o755)
	if err := unix.Mount(shm, other, "", unix.MS_BIND, ""); err != nil {
		t.Skip("can't mount here: ", err)
	}
	t.Cleanup(func() { unix.Unmount(other, unix.MNT_DETACH) })
	if fsx.SameDevice(other, filepath.Join(e.disks, "media")) {
		t.Skip("no other filesystem to try with")
	}
	bookFile(t, filepath.Join(shm, "in", "x.epub"), "X", "Ana Um", "")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(shm, "in", "x.epub"), old, old)
	os.MkdirAll(filepath.Join(e.disks, "media", "Livros"), 0o755)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	s.Index.ScanDisk(ctx, "other")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]any{"disk": "media", "path": "Livros"}, 200)
	admin.ok("POST", "/api/m/books/admin/folders", map[string]any{"disk": "other", "path": "in", "incoming": true}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 1 })
	id := admin.books("")[0].ID
	var p tPlan
	json.Unmarshal(admin.ok("GET", "/api/m/books/admin/tidy?incoming=1", nil, 200), &p)
	m := p.Moves[0]
	b := string(admin.ok("POST", "/api/m/books/admin/tidy", map[string]any{"incoming": true, "moves": []map[string]any{{"id": m.ID, "toDisk": m.ToDisk, "to": m.To}}}, 200))
	if !strings.Contains(b, `"moved":1`) || m.ToDisk != "media" {
		t.Fatal(b, m)
	}
	if st, err := os.Stat(filepath.Join(e.disks, "media", m.To)); err != nil || st.ModTime().Unix() != old.Unix() {
		t.Fatal(st, err)
	}
	if _, err := os.Stat(filepath.Join(shm, "in", "x.epub")); err == nil {
		t.Fatal("still there")
	}
	if b := string(admin.ok("GET", "/api/trash", nil, 200)); !strings.Contains(b, "x.epub") {
		t.Fatal(b)
	}
	if bs := admin.books(""); len(bs) != 1 || bs[0].ID != id || bs[0].Files[0].Disk != "media" {
		t.Fatalf("%+v", bs)
	}
}
