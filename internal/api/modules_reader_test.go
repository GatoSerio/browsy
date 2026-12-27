package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/books"
)

func TestBooksReader(t *testing.T) {
	var asked atomic.Int32
	var agent atomic.Value
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		agent.Store(r.UserAgent())
		page := map[string]string{
			"grave":  `<h2>English</h2><h3>Noun</h3><ol><li>A place of burial.</li></ol><h2>Portuguese</h2><h3>Adjective</h3><ol><li>serious</li></ol>`,
			"Lisboa": `<h2>Portuguese</h2><h3>Proper noun</h3><ol><li>Lisbon</li></ol>`,
			"lisboa": `<h2>Portuguese</h2><h3>Noun</h3><ol><li>a lettuce</li></ol>`,
			"pedido": `<h2>Portuguese</h2><h3>Noun</h3><ol><li>request</li></ol>`,
		}[r.URL.Query().Get("page")]
		switch {
		case r.URL.Path != "/en/w/api.php" || r.URL.Query().Get("page") == "broken":
			w.WriteHeader(500)
		case page == "":
			io.WriteString(w, `{"error":{"code":"missingtitle"}}`)
		default:
			json.NewEncoder(w).Encode(map[string]any{"parse": map[string]string{"title": r.URL.Query().Get("page"), "text": page}})
		}
	}))
	old := books.Sources
	books.Sources.Wiktionary = src.URL + "/{lang}"
	t.Cleanup(func() { books.Sources = old; src.Close() })

	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	realEPUB(t, filepath.Join(e.disks, "media", "Livros", "emma.epub"), "Emma", "Jane Austen", nil)
	admin, ana, rui := e.client(), e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "rui", "password": "rui-password-1"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros", "access": "read"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	rui.ok("POST", "/api/auth/login", map[string]string{"username": "rui", "password": "rui-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 1 })

	// Bookmarks: each person's own, and only in books they can read.
	const marks = "/api/m/books/bookmarks"
	const here = marks + "?disk=media&path=Livros/emma.epub"
	add := func(at int, frac float64) map[string]any {
		return map[string]any{"disk": "media", "path": "Livros/emma.epub", "at": at, "frac": frac, "label": "It  was\na day", "note": ""}
	}
	type mark struct {
		ID          int64
		At          int
		Label, Note string
	}
	list := func(b []byte) (m []mark) {
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	admin.ok("POST", marks, add(3, 0.5), 200)
	m := list(admin.ok("POST", marks, add(1, 0), 200))
	if len(m) != 2 || m[0].At != 1 || m[0].Label != "It was a day" {
		t.Fatalf("%+v", m)
	}
	admin.ok("POST", marks, add(-1, 0), 400)
	admin.ok("POST", marks, add(1, 1.5), 400)
	rui.ok("POST", marks, add(1, 0), 404)
	rui.ok("GET", here, nil, 404)
	if n := list(ana.ok("GET", here, nil, 200)); len(n) != 0 {
		t.Fatalf("ana sees %+v", n)
	}
	one := marks + "/" + itoa(m[0].ID)
	ana.ok("PATCH", one, map[string]string{"note": "mine"}, 404)
	ana.ok("DELETE", one, nil, 404)
	admin.ok("PATCH", one, map[string]string{"note": "a good line"}, 204)
	if m = list(admin.ok("GET", here, nil, 200)); m[0].Note != "a good line" {
		t.Fatalf("%+v", m)
	}
	admin.ok("DELETE", one, nil, 204)
	if m = list(admin.ok("GET", here, nil, 200)); len(m) != 1 || m[0].At != 3 {
		t.Fatalf("%+v", m)
	}

	// Highlights: a passage with a colour.
	type light struct {
		ID           int64
		Colour, Note string
		Label        string
		Frac, Upto   float64
	}
	lit := add(2, 0.25)
	lit["upto"], lit["colour"], lit["label"] = 0.5, "green", strings.TrimSpace(strings.Repeat("word ", 200))
	var ls []light
	json.Unmarshal(admin.ok("POST", marks, lit, 200), &ls)
	if len(ls) != 2 || ls[0].Colour != "green" || ls[0].Upto != 0.5 || len(ls[0].Label) != 999 || ls[1].Colour != "" {
		t.Fatalf("%+v", ls)
	}
	of := marks + "/" + itoa(ls[0].ID)
	admin.ok("PATCH", of, map[string]string{"colour": "red"}, 400)
	admin.ok("PATCH", of, map[string]string{"note": "why"}, 204)
	admin.ok("PATCH", of, map[string]string{"colour": "pink"}, 204)
	admin.ok("PATCH", marks+"/"+itoa(ls[1].ID), map[string]string{"colour": "pink"}, 204)
	json.Unmarshal(admin.ok("GET", here, nil, 200), &ls)
	if ls[0].Colour != "pink" || ls[0].Note != "why" || ls[1].Colour != "" {
		t.Fatalf("%+v", ls)
	}
	lit["upto"] = 0.1
	admin.ok("POST", marks, lit, 400)
	lit["upto"], lit["colour"] = 0.5, "url(x)"
	admin.ok("POST", marks, lit, 400)

	// Words.
	word := func(word, of string) string {
		return "/api/m/books/word?in=en&of=" + of + "&word=" + url.QueryEscape(word)
	}
	b := string(ana.ok("GET", word("“Grave,”", "en-GB"), nil, 200))
	if !strings.Contains(b, "burial") || strings.Contains(b, "serious") || !strings.Contains(b, "https://en.wiktionary.org/wiki/grave") {
		t.Fatal(b)
	}
	n := asked.Load()
	ana.ok("GET", word("grave", "en"), nil, 200) // another word to the cache only by its capital
	ana.ok("GET", word("grave", "en"), nil, 200)
	if asked.Load() != n+1 {
		t.Fatalf("asked %d times", asked.Load()-n)
	}
	if b = string(ana.ok("GET", word("grave", "fr"), nil, 200)); !strings.Contains(b, "burial") || !strings.Contains(b, "serious") {
		t.Fatal(b)
	}
	if b = string(ana.ok("GET", word("Lisboa", "pt"), nil, 200)); !strings.Contains(b, "Lisbon") || !strings.Contains(b, "lettuce") {
		t.Fatal(b)
	}
	if b = string(ana.ok("GET", word("pedidos", "pt"), nil, 200)); !strings.Contains(b, "request") {
		t.Fatal(b)
	}
	ana.ok("GET", word("xyzzy", "en"), nil, 404)
	ana.ok("GET", word("broken", "en"), nil, 502)
	ana.ok("GET", word("...", "en"), nil, 400)
	ana.ok("GET", word("a|b", "en"), nil, 400)
	ana.ok("GET", word(strings.Repeat("a", 61), "en"), nil, 400)
	ana.ok("GET", "/api/m/books/word?in=../x&word=a", nil, 400)

	// Who runs it is said only if an admin wants to.
	if a := agent.Load().(string); strings.Contains(a, "http") || strings.Contains(a, "@") || !strings.HasPrefix(a, "Browsy (") {
		t.Fatal(a)
	}
	const wik = "/api/m/books/admin/settings/wiktionary"
	for _, c := range []string{"x", "https://", "javascript:alert(1)", "https://a.org/) evil", "a@b.org\r\nX: y", "https://me:pw@a.org", "Me <a@b.org>"} {
		admin.ok("PATCH", wik, map[string]any{"contact": c}, 400)
	}
	admin.ok("PATCH", "/api/m/books/admin/settings/google", map[string]any{"contact": "a@b.org"}, 400)
	ana.ok("PATCH", wik, map[string]any{"contact": "a@b.org"}, 403)
	for _, c := range []string{"https://books.example.org", "me@example.org", ""} {
		if b := string(admin.ok("PATCH", wik, map[string]any{"contact": c}, 200)); !strings.Contains(b, c) {
			t.Fatal(b)
		}
		ana.ok("GET", word("new"+itoa(int64(len(c))), "en"), nil, 404)
		a := agent.Load().(string)
		if want := "Browsy (self-hosted file server; " + c + ")"; c != "" && a != want || c == "" && strings.Contains(a, "@") {
			t.Fatal(a)
		}
	}

	// Off for everyone; never among the sources of details.
	if b := string(admin.ok("GET", "/api/m/books/admin/settings", nil, 200)); !strings.Contains(b, "wiktionary") {
		t.Fatal(b)
	}
	admin.ok("PATCH", "/api/m/books/admin/settings/wiktionary", map[string]any{"on": false}, 200)
	ana.ok("GET", word("grave", "en"), nil, 403)
}
