package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
)

type tDouble struct {
	Why   string
	Join  bool
	Files []struct {
		ID, Book     int64
		Title, Path  string
		Same         int
		Audience     int
		Edited, Lock bool
	}
}

func TestBooksDuplicates(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	copyTo := func(from, to string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(lib, from))
		if err != nil {
			t.Fatal(err)
		}
		os.MkdirAll(filepath.Dir(filepath.Join(lib, to)), 0o755)
		if err := os.WriteFile(filepath.Join(lib, to), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	there := func(p string) bool { _, err := os.Lstat(filepath.Join(lib, p)); return err == nil }
	// Identical; the second with its own picture, in a folder of its own.
	bookFile(t, filepath.Join(lib, "maias.epub"), "Os Maias", "Eça de Queirós", "")
	copyTo("maias.epub", "again/maias.epub")
	copyTo("maias.epub", "again/cover.jpg")
	// Another edition, by title and by ISBN; and three that aren't.
	bookFile(t, filepath.Join(lib, "dune1.epub"), "Dune", "Frank Herbert", "<date>1965</date>")
	bookFile(t, filepath.Join(lib, "dune2.epub"), "Dune (Special Edition)", "Frank Herbert", "<date>2005</date><identifier>9780441172719</identifier>")
	bookFile(t, filepath.Join(lib, "dune3.epub"), "Duna", "F. Herbert", "<identifier>9780441172719</identifier>")
	bookFile(t, filepath.Join(lib, "p1.epub"), "Saga (Part 1)", "Ana Um", "")
	bookFile(t, filepath.Join(lib, "p2.epub"), "Saga (Part 2)", "Ana Um", "")
	bookFile(t, filepath.Join(lib, "other.epub"), "Dune", "Someone Else", "")
	// A PDF whose title is a little longer: the same book in another format.
	bookFile(t, filepath.Join(lib, "emma.epub"), "Emma: A Novel", "Jane Austen", "")
	os.WriteFile(filepath.Join(lib, "Jane Austen - Emma.pdf"), []byte("%PDF-1.4"), 0o644)
	// Two names of one file.
	bookFile(t, filepath.Join(lib, "link1.epub"), "Linked", "Ana Um", "")
	if err := os.Link(filepath.Join(lib, "link1.epub"), filepath.Join(lib, "link2.epub")); err != nil {
		t.Fatal(err)
	}

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "", "access": "read"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]any{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 12 })
	ana.ok("GET", "/api/m/books/admin/duplicates", nil, 403)
	ana.ok("POST", "/api/m/books/admin/duplicates/trash", map[string]any{}, 403)

	list := func() map[string]tDouble { // by the first file's title
		t.Helper()
		var l struct{ Groups []tDouble }
		json.Unmarshal(admin.ok("GET", "/api/m/books/admin/duplicates", nil, 200), &l)
		by := map[string]tDouble{}
		for _, g := range l.Groups {
			slices.SortFunc(g.Files, func(a, b struct {
				ID, Book     int64
				Title, Path  string
				Same         int
				Audience     int
				Edited, Lock bool
			}) int {
				return strings.Compare(a.Path, b.Path)
			})
			by[g.Files[0].Title] = g
		}
		return by
	}
	by := list()
	maias, dune, emma, linked := by["Os Maias"], by["Dune"], by["Emma"], by["Linked"]
	if len(by) != 4 || maias.Why != "identical" || maias.Files[0].Same == 0 || len(maias.Files) != 2 || len(dune.Files) != 3 || dune.Why != "isbn" || !emma.Join || emma.Why != "similar" {
		t.Fatalf("%+v", by)
	}

	const goes, stays = 200, 0 // stays: found out just before it would go
	trash := func(want int, keep, gone []int64) {
		t.Helper()
		admin.ok("POST", "/api/m/books/admin/duplicates/trash", map[string]any{"keep": keep, "trash": gone}, max(want, 200))
		if want == goes || want == stays {
			if failed := admin.booksWorked("duplicates"); (len(failed) == 0) != (want == goes) {
				t.Fatal(failed)
			}
		}
	}
	again, first := maias.Files[0], maias.Files[1] // "again/…" sorts first
	trash(400, nil, []int64{again.ID})
	trash(400, []int64{again.ID}, []int64{again.ID})
	trash(409, []int64{dune.Files[0].ID}, []int64{again.ID}) // not of the group
	trash(400, []int64{emma.Files[0].ID}, []int64{emma.Files[1].ID})
	trash(stays, []int64{linked.Files[0].ID}, []int64{linked.Files[1].ID})
	if !there("link1.epub") || !there("link2.epub") || !there("again/maias.epub") {
		t.Fatal("something went")
	}

	// Ana reads and shelves the copy that goes: she has it in the one that stays.
	var shelf struct{ ID int64 }
	json.Unmarshal(ana.ok("POST", "/api/m/books/shelves", map[string]string{"name": "Mine"}, 200), &shelf)
	ana.ok("PUT", "/api/m/books/shelves/"+itoa(shelf.ID)+"/books/"+itoa(again.Book), nil, 200)
	ana.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": again.Path, "at": 4, "progress": 0.5}, 204)
	trash(goes, []int64{first.ID}, []int64{again.ID})
	if there("again") || !there("maias.epub") {
		t.Fatal("the wrong one went, or its folder stayed")
	}
	var b struct {
		Shelves []int64
		Files   []struct {
			Path  string
			Place *struct{ At int64 }
		}
	}
	json.Unmarshal(ana.ok("GET", "/api/m/books/books/"+itoa(first.Book), nil, 200), &b)
	if len(b.Files) != 1 || b.Files[0].Place == nil || b.Files[0].Place.At != 4 || !slices.Contains(b.Shelves, shelf.ID) {
		t.Fatalf("%+v", b)
	}

	// Files that only look identical (same size, start and end) both stay.
	big := make([]byte, 400<<10)
	os.WriteFile(filepath.Join(lib, "Ana Um - Big.pdf"), big, 0o644)
	big[200<<10] = 1
	os.WriteFile(filepath.Join(lib, "Ana Um - Big copy.pdf"), big, 0o644)
	s.Index.ScanDisk(ctx, "media")
	soon(t, "the PDFs", func() bool { _, ok := list()["Big copy"]; return ok })
	g := list()["Big copy"]
	trash(stays, []int64{g.Files[0].ID}, []int64{g.Files[1].ID})
	if !there("Ana Um - Big.pdf") || !there("Ana Um - Big copy.pdf") {
		t.Fatal("one went")
	}

	// Of three editions, one stays.
	trash(goes, []int64{dune.Files[0].ID}, []int64{dune.Files[1].ID, dune.Files[2].ID})
	if !there("dune1.epub") || there("dune2.epub") || there("dune3.epub") {
		t.Fatal("wrong")
	}
	// One comes back from the trash: it is a book again, and on the list.
	var items []struct{ ID, OriginalPath string }
	raw := admin.ok("GET", "/api/trash", nil, 200)
	if json.Unmarshal(raw, &items) != nil {
		var x struct {
			Items []struct{ ID, OriginalPath string }
		}
		json.Unmarshal(raw, &x)
		items = x.Items
	}
	id := ""
	for _, i := range items {
		if strings.HasSuffix(i.OriginalPath, "dune2.epub") {
			id = i.ID
		}
	}
	if id == "" {
		t.Fatal(string(raw))
	}
	admin.ok("POST", "/api/trash/restore", map[string]any{"ids": []string{id}}, 200)
	soon(t, "dune again", func() bool { return len(list()["Dune"].Files) == 2 })

	books := func(g tDouble) (ids []int64) {
		for _, f := range g.Files {
			ids = append(ids, f.Book)
		}
		return ids
	}
	// Two formats made one book, which stays so.
	admin.ok("POST", "/api/m/books/admin/duplicates/join", map[string]any{"books": books(linked)}, 400)
	n := len(admin.books(""))
	// The one book keeps what was given to either.
	for i, id := range books(emma) {
		admin.ok("PUT", fmt.Sprintf("/api/m/books/books/%d/mine", id), map[string]any{"stars": 4 * i, "want": i == 0}, 200)
	}
	admin.ok("POST", "/api/m/books/admin/duplicates/join", map[string]any{"books": books(emma)}, 204)
	if b := admin.books("state=want"); len(b) != 1 {
		t.Fatal(b)
	} else if raw := admin.ok("GET", fmt.Sprintf("/api/m/books/books/%d", b[0].ID), nil, 200); !strings.Contains(string(raw), `"stars":4,"want":true`) {
		t.Fatal(string(raw))
	}
	s.Index.ScanDisk(ctx, "media")
	time.Sleep(200 * time.Millisecond)
	if len(admin.books("")) != n-1 {
		t.Fatal("not one book")
	}
	// Not the same book: not shown again.
	admin.ok("POST", "/api/m/books/admin/duplicates/distinct", map[string]any{"books": books(linked)}, 204)
	admin.ok("POST", "/api/m/books/admin/duplicates/distinct", map[string]any{"books": books(linked)}, 409)
	if _, ok := list()["Linked"]; ok {
		t.Fatal("shown again")
	}

	// All that are nothing but copies at once; what is only alike stays.
	whole, _ := os.ReadFile(filepath.Join(lib, "maias.epub"))
	for _, p := range []string{"more/one.epub", "more/two.epub"} {
		writeAt(t, filepath.Join(lib, p), whole)
	}
	s.Index.ScanDisk(ctx, "media")
	soon(t, "the copies", func() bool { return len(list()["Os Maias"].Files) == 3 })
	var l2 struct{ Easy struct{ Groups, Files int } }
	json.Unmarshal(admin.ok("GET", "/api/m/books/admin/duplicates", nil, 200), &l2)
	m := list()["Os Maias"]
	if l2.Easy.Files != 3 || l2.Easy.Groups != 2 { // and the PDFs that only look it
		t.Fatalf("%+v", l2)
	}
	admin.ok("POST", "/api/m/books/admin/duplicates/trash", map[string]any{"best": true}, 200)
	failed, left := admin.booksWorked("duplicates"), 0
	for _, f := range m.Files {
		if there(strings.TrimPrefix(f.Path, "Livros/")) {
			left++
		}
	}
	if len(failed) != 1 || left != 1 || !there("Ana Um - Big.pdf") || !there("Ana Um - Big copy.pdf") {
		t.Fatal(failed, left)
	}
}
