package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
)

// Highlights, bookmarks and notes in books: a part of its own of a key.
func TestAgentsHighlights(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	realEPUB(t, filepath.Join(lib, "maias.epub"), "Os Maias", "Eca", nil)
	realEPUB(t, filepath.Join(lib, "emma.epub"), "Emma", "Jane Austen", nil)
	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": 2, "disk": "media", "path": "Livros", "access": "read"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 2 })
	admin.letAgentsIn()

	mark := func(c *client, file string, at int, colour, label, note string) {
		t.Helper()
		m := map[string]any{"disk": "media", "path": "Livros/" + file, "at": at, "frac": 0.1, "label": label, "note": note}
		if colour != "" {
			m["colour"], m["upto"] = colour, 0.2
		}
		c.ok("POST", "/api/m/books/bookmarks", m, 200)
	}
	mark(admin, "emma.epub", 4, "yellow", "A memória é estranha", "")
	mark(admin, "emma.epub", 2, "", "Chapter the second", "voltar aqui")
	mark(admin, "maias.epub", 0, "blue", "A casa que os Maias vieram habitar", "a memória da casa")
	mark(ana, "emma.epub", 1, "pink", "Segredo da Ana sobre a memória", "só dela")

	type one struct {
		ID                                                    int64
		Kind, Colour, Title, Authors, Where, Text, Note, Made string
		Book                                                  int64
	}
	type told struct {
		Highlights []one
		More       bool
		Total      int
	}
	texts := func(a tAgent, args map[string]any) (out told, all string) {
		t.Helper()
		a.gets("books_highlights", args, &out)
		for _, h := range out.Highlights {
			all += strings.Fields(h.Text)[len(strings.Fields(h.Text))-1] + " "
		}
		return out, strings.TrimSpace(all)
	}

	// Books alone doesn't show them, not even in a search everywhere.
	b, id, _ := admin.agent("Books only", "books")
	tools, err := b.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range tools.Tools {
		if x.Name == "books_highlights" || x.Name == "books_add_note" {
			t.Fatal(x.Name)
		}
	}
	for _, tool := range []string{"search", "recent", "books_find", "books_history"} {
		args := map[string]any{}
		if tool == "search" {
			args["text"] = "estranha"
		}
		if said, _ := b.use(tool, args); strings.Contains(said, "estranha") || strings.Contains(said, "voltar aqui") {
			t.Fatal(tool, said)
		}
	}
	if said, _ := b.use("status", nil); !strings.Contains(said, `"highlights"`) {
		t.Fatal(said)
	}
	// Ticked later, with the same key.
	admin.ok("PUT", "/api/me/agents/"+itoa(id), map[string]any{"areas": []string{"books", "highlights"}}, 200)
	if _, all := texts(b, nil); all != "habitar second estranha" {
		t.Fatal(all)
	}

	// Alone, it opens nothing else of Books.
	a, _, _ := admin.agent("Claude", "highlights")
	if tools, err = a.ListTools(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, x := range tools.Tools {
		if strings.HasPrefix(x.Name, "books_") && x.Name != "books_highlights" && x.Name != "books_add_note" {
			t.Fatal(x.Name)
		}
	}
	all, _ := texts(a, nil)
	house, second, strange := all.Highlights[0], all.Highlights[1], all.Highlights[2]
	if all.Total != 3 || all.More || house.Title != "Os Maias" || house.Authors != "Eca" || house.Where != "part 1 of the file" || house.Kind != "highlight" || second.Kind != "bookmark" || second.Colour != "" || house.Made == "" {
		t.Fatalf("%+v", all)
	}
	for _, x := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"text": "MEMORIA"}, "habitar estranha"}, // also in a note, and without accents
		{map[string]any{"text": "memória estranha"}, "estranha"},
		{map[string]any{"text": "segredo"}, ""}, // ana's
		{map[string]any{"book": strange.Book}, "second estranha"},
		{map[string]any{"book": 99}, ""},
		{map[string]any{"kind": "bookmark"}, "second"},
		{map[string]any{"kind": "noted"}, "habitar second"},
		{map[string]any{"kind": "highlight", "colour": "yellow"}, "estranha"},
		{map[string]any{"limit": 1, "offset": 1}, "second"},
	} {
		if got, all := texts(a, x.args); all != x.want || got.More != (x.args["limit"] != nil) {
			t.Fatalf("%v: %q %+v", x.args, all, got)
		}
	}
	a.no("books_highlights", map[string]any{"colour": "red"}, "no colour")
	a.no("books_highlights", map[string]any{"kind": "x"}, "no kind")
	if said, ok := a.use("search", map[string]any{"text": "habitar"}); !ok || !strings.Contains(said, "books_highlights") || !strings.Contains(said, "vieram") {
		t.Fatal(said)
	}
	if said, ok := a.use("recent", nil); !ok || !strings.Contains(said, "highlighted") {
		t.Fatal(said)
	}

	// A note goes below what is there, and never in its place.
	var noted struct{ Note string }
	if a.gets("books_add_note", map[string]any{"id": house.ID, "text": " Ver o capítulo 2 \n"}, &noted); noted.Note != "a memória da casa\nVer o capítulo 2" {
		t.Fatalf("%q", noted.Note)
	}
	if a.gets("books_add_note", map[string]any{"id": strange.ID, "text": "nova"}, &noted); noted.Note != "nova" {
		t.Fatalf("%q", noted.Note)
	}
	a.no("books_add_note", map[string]any{"id": house.ID, "text": strings.Repeat("a", 990)}, "too long")
	a.no("books_add_note", map[string]any{"id": house.ID, "text": " "}, "what to write")
	a.no("books_add_note", map[string]any{"id": 99, "text": "x"}, "no such")
	if got, _ := texts(a, map[string]any{"text": "habitar"}); got.Highlights[0].Note != "a memória da casa\nVer o capítulo 2" {
		t.Fatalf("%+v", got)
	}

	// Each person's own, and only in books they can still open.
	hers, _, _ := ana.agent("Muse", "highlights")
	got, _ := texts(hers, nil)
	if got.Total != 1 || got.Highlights[0].Note != "só dela" {
		t.Fatalf("%+v", got)
	}
	hers.no("books_add_note", map[string]any{"id": house.ID, "text": "x"}, "no such")
	a.no("books_add_note", map[string]any{"id": got.Highlights[0].ID, "text": "x"}, "no such")
	var grants []struct{ ID int64 }
	json.Unmarshal(admin.ok("GET", "/api/admin/grants", nil, 200), &grants)
	for _, g := range grants {
		admin.ok("DELETE", "/api/admin/grants/"+itoa(g.ID), nil, 200)
	}
	if n, _ := texts(hers, nil); n.Total != 0 {
		t.Fatalf("%+v", n)
	}
	hers.no("books_add_note", map[string]any{"id": got.Highlights[0].ID, "text": "x"}, "no such")

	// Long passages: the answer stops before it is too much, and goes on from there.
	for i := range 15 {
		mark(admin, "emma.epub", 10+i, "green", strings.Repeat("palavra ", 1200)+"fim"+itoa(int64(i)), "")
	}
	seen, offset := 0, 0
	for range 5 {
		page, _ := texts(a, map[string]any{"colour": "green", "offset": offset})
		if page.Total != 15 || len(page.Highlights) == 0 || len(page.Highlights) > 11 {
			t.Fatal(page.Total, len(page.Highlights))
		}
		offset += len(page.Highlights)
		if seen += len(page.Highlights); !page.More {
			break
		}
	}
	if seen != 15 {
		t.Fatal(seen)
	}
}
