package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/module"
)

// The test program stands in for Browsy when a module starts a command.
func init() {
	if ran, err := module.RunCommand(os.Args); ran {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

// realEPUB is one a converter accepts, with more files if given.
func realEPUB(t *testing.T, p, title, author string, more map[string]string) {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	put := func(name, s string) {
		w, _ := z.Create(name)
		io.WriteString(w, s)
	}
	put("mimetype", "application/epub+zip")
	put("META-INF/container.xml", `<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="b.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)
	if more["b.opf"] == "" {
		put("b.opf", `<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>`+title+`</dc:title><dc:creator>`+author+`</dc:creator></metadata><manifest><item id="t" href="t.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="t"/></spine></package>`)
	}
	if more["t.xhtml"] == "" {
		put("t.xhtml", `<html xmlns="http://www.w3.org/1999/xhtml"><head><title>x</title></head><body><p>Era uma vez. Fim.</p></body></html>`)
	}
	for name, s := range more {
		put(name, s)
	}
	z.Close()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBooksOnEReaders(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	realEPUB(t, filepath.Join(lib, "maias.epub"), "Os Maias", "Eça de Queirós", nil)
	realEPUB(t, filepath.Join(lib, "Kid", "hobbit.epub"), "The Hobbit", "J.R.R. Tolkien", nil)
	realEPUB(t, filepath.Join(lib, "drm.epub"), "Protected", "Shop", map[string]string{"META-INF/rights.xml": "<rights/>"})
	realEPUB(t, filepath.Join(lib, "bomb.epub"), "Bomb", "Mallory", map[string]string{"t.xhtml": "<html><body>" + strings.Repeat("<p>a</p>", 24<<20)})
	os.WriteFile(filepath.Join(lib, "Someone - Notes.pdf"), []byte("%PDF-1.4 notes"), 0o644)
	os.WriteFile(filepath.Join(lib, "Someone - Spoken.m4b"), []byte("audio"), 0o644)

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	for p, access := range map[string]string{"Livros": "read", "Livros/Kid": "none"} {
		admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": p, "access": access}, 200)
	}
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "six books", func() bool { return len(admin.books("")) == 6 })
	id := map[string]int64{}
	for _, b := range admin.books("") {
		id[b.Title] = b.ID
	}

	// An unknown e-reader gets a code, and nothing else.
	kobo := e.client()
	ua := "Mozilla/5.0 (Linux; U; Android 2.0; en-us;) AppleWebKit/538.1 (KHTML, like Gecko) Version/4.0 Mobile Safari/538.1 (Kobo Touch 0390/4.38.23171)"
	get := func(c *client, path string) string {
		t.Helper()
		code, b := c.do("GET", path, nil, "User-Agent", ua)
		if code != 200 {
			t.Fatalf("%s = %d %s", path, code, b)
		}
		return string(b)
	}
	cover, file := fmt.Sprintf("/m/books/cover/%d", id["Os Maias"]), fmt.Sprintf("/m/books/get/%d/epub/x.epub", id["Os Maias"])
	kobo.ok("GET", cover, nil, 401)
	kobo.ok("GET", file, nil, 401)
	kobo.ok("GET", "/m/books/opds", nil, 401)
	codeRe := regexp.MustCompile(`class="code">(\w{3}) (\w{3})<`)
	nextRe := regexp.MustCompile(`href="(/m/books/pair\?s=\w+)"`)
	page := get(kobo, "/kobo")
	m, next := codeRe.FindStringSubmatch(page), nextRe.FindStringSubmatch(page)
	if m == nil || next == nil || strings.Contains(page, "Maias") {
		t.Fatal(page)
	}
	code := map[string]string{"code": strings.ToLower(m[1] + m[2])}
	if got := codeRe.FindStringSubmatch(get(kobo, next[1])); got == nil || got[0] != m[0] {
		t.Fatal("the code changed while waiting")
	}

	// Its owner types the code, with their password given lately.
	kobo.ok("POST", "/api/m/books/devices/connect", code, 401)
	ana.ok("POST", "/api/m/books/devices/check", map[string]string{"code": "AAAAAA"}, 404)
	if b := string(ana.ok("POST", "/api/m/books/devices/check", code, 200)); !strings.Contains(b, `"name":"Kobo"`) || !strings.Contains(b, `"sameNetwork":true`) {
		t.Fatal(b)
	}
	s.DB.Exec(`UPDATE sessions SET confirmed_at = ? WHERE user_id = ?`, time.Now().Add(-time.Hour).UTC(), made.ID)
	if c, b := ana.do("POST", "/api/m/books/devices/connect", code); c != 403 || !strings.Contains(string(b), "reauth") {
		t.Fatalf("%d %s", c, b)
	}
	ana.ok("POST", "/api/me/confirm", map[string]string{"password": "ana-password-1"}, 200)
	ana.ok("POST", "/api/m/books/devices/connect", code, 200)
	ana.ok("POST", "/api/m/books/devices/connect", code, 404)

	// The e-reader now shows her books: what she can open, and can be read.
	home := get(kobo, next[1])
	if !strings.Contains(home, "Os Maias") || !strings.Contains(home, "Notes") || strings.Contains(home, "Hobbit") || strings.Contains(home, "Spoken") {
		t.Fatal(home)
	}
	if again := get(e.client(), next[1]); !strings.Contains(again, "This code has ended") {
		t.Fatal("the connection was handed out twice")
	}
	if a := get(kobo, "/m/books/authors"); !strings.Contains(a, "Eça de Queirós") || strings.Contains(a, "Tolkien") {
		t.Fatal(a)
	}
	for _, p := range []string{"/m/books/series", "/m/books/shelves", "/m/books/?q=maias&p=99", "/m/books/?p=-1", "/m/books/?sort=title"} {
		get(kobo, p)
	}
	kobo.ok("GET", fmt.Sprintf("/m/books/book/%d", id["The Hobbit"]), nil, 404)
	kobo.ok("GET", fmt.Sprintf("/m/books/cover/%d", id["The Hobbit"]), nil, 404)
	kobo.ok("GET", fmt.Sprintf("/m/books/get/%d/epub/x.epub", id["The Hobbit"]), nil, 404)

	// Downloads: made for Kobo, or as they are.
	links := regexp.MustCompile(`href="(/m/books/get/[^"]+)"`).FindAllStringSubmatch(get(kobo, fmt.Sprintf("/m/books/book/%d", id["Os Maias"])), -1)
	if len(links) != 2 || !strings.HasSuffix(links[0][1], "/kepub/Os%20Maias%20-%20Eca%20de%20Queiros.kepub.epub") {
		t.Fatal(links)
	}
	fetch := func(c *client, path string) (*http.Response, []byte) {
		t.Helper()
		res, err := c.c.Get(e.ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, b
	}
	res, b := fetch(kobo, links[0][1])
	if res.StatusCode != 200 || res.Header.Get("Content-Disposition") != `attachment; filename="Os Maias - Eca de Queiros.kepub.epub"` || res.ContentLength != int64(len(b)) {
		t.Fatal(res.StatusCode, res.Header)
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	text, _ := z.Open("t.xhtml")
	if b, _ := io.ReadAll(text); !bytes.Contains(b, []byte("koboSpan")) {
		t.Fatalf("not converted: %s", b)
	}
	orig, _ := os.ReadFile(filepath.Join(lib, "maias.epub"))
	if _, b := fetch(kobo, links[1][1]); !bytes.Equal(b, orig) {
		t.Fatal("the EPUB isn't the file")
	}
	// Copy-protected or made to use up the server: sent as they are.
	for _, title := range []string{"Protected", "Bomb"} {
		res, b := fetch(kobo, fmt.Sprintf("/m/books/get/%d/kepub/x.kepub.epub", id[title]))
		if res.StatusCode != 200 || !strings.Contains(res.Request.URL.Path, "/epub/") || len(b) == 0 {
			t.Fatal(title, res.StatusCode, res.Request.URL)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(s.Cfg.DataDir, "cache", "books")); len(left) != 0 {
		t.Fatal("conversions left behind")
	}

	// The e-reader opens the books and nothing else.
	kobo.ok("GET", "/api/me", nil, 401)
	kobo.ok("GET", "/api/m/books/", nil, 401)
	var pw struct{ Username, Password string }
	json.Unmarshal(ana.ok("POST", "/api/m/books/devices/password", map[string]string{"name": "KOReader"}, 200), &pw)
	if c, _ := davReq(t, e, "PROPFIND", "/dav/", "ana", pw.Password, ""); c != 401 {
		t.Fatalf("a books-only password opens the network drive: %d", c)
	}
	if c, _ := e.client().do("GET", "/api/sync/info", nil, "Authorization", "Bearer "+pw.Password); c != 401 {
		t.Fatalf("a books-only password opens sync: %d", c)
	}

	// Reading apps: the catalog, with that password or a full one.
	opds := func(path, password string, want int) string {
		t.Helper()
		code, b := e.client().do("GET", path, nil, "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("ana:"+password)))
		if code != want {
			t.Fatalf("%s = %d %s", path, code, b)
		}
		return string(b)
	}
	var full struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "all"}, 201), &full)
	opds("/m/books/opds", full.Password, 200)
	opds("/m/books/opds", "wrong", 401)
	for _, p := range []string{"", "/books?sort=added", "/authors", "/series", "/shelves", "/search.xml"} {
		b := opds("/m/books/opds"+p, pw.Password, 200)
		if err := xml.Unmarshal([]byte(b), new(struct{ XMLName xml.Name })); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if strings.Contains(b, "Hobbit") || strings.Contains(b, "Tolkien") {
			t.Fatalf("%s shows a closed book", p)
		}
	}
	found := opds("/m/books/opds/books?q=eca", pw.Password, 200)
	if strings.Count(found, "<entry>") != 1 || !strings.Contains(found, `rel="http://opds-spec.org/acquisition" href="/m/books/get/`) {
		t.Fatal(found)
	}
	if b := opds(file, pw.Password, 200); b != string(orig) {
		t.Fatal("not the file")
	}

	// Revoked in Account: back to a code. Locked out of nothing else.
	var list []struct {
		ID          int64
		Name, Scope string
	}
	json.Unmarshal(ana.ok("GET", "/api/me/app-passwords", nil, 200), &list)
	if len(list) != 3 || list[0].Name != "Kobo" || list[0].Scope != "books" || list[2].Scope != "" {
		t.Fatalf("%+v", list)
	}
	ana.ok("DELETE", fmt.Sprintf("/api/me/app-passwords/%d", list[0].ID), nil, 200)
	for range 10 {
		kobo.ok("GET", cover, nil, 401)
	}
	if p := get(kobo, "/m/books/"); codeRe.FindString(p) == "" {
		t.Fatal(p)
	}
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)

	// Someone limited to the web app can't connect one, nor use one.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", made.ID), map[string]any{"clients": "web"}, 200)
	opds("/m/books/opds", pw.Password, 401)
	ana.ok("POST", "/api/m/books/devices/password", map[string]string{"name": "x"}, 403)
}
