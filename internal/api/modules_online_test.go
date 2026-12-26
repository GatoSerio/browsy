package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/books"
)

func TestBooksOnline(t *testing.T) {
	key := ""
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search.json":
			io.WriteString(w, `{"docs":[{"key":"/works/OL1W","title":"Os Maias","author_name":["Eça de Queirós"],"cover_i":7}]}`)
		case r.URL.Path == "/works/OL1W.json":
			io.WriteString(w, `{"description":{"type":"/type/text","value":"Uma família"}}`)
		case r.URL.Path == "/b/id/7-L.jpg" || r.URL.Path == "/b/id/7-M.jpg":
			png.Encode(w, image.NewGray(image.Rect(0, 0, 100, 150)))
		case r.URL.Path == "/books/v1/volumes":
			key = r.Header.Get("X-Goog-Api-Key")
			w.WriteHeader(429)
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
	file := filepath.Join(e.disks, "media", "Livros", "x.epub")
	realEPUB(t, file, "maias_v2_FINAL", "Eca", nil)
	orig, _ := os.ReadFile(file)
	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros", "access": "read"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "a book", func() bool { return len(admin.books("")) == 1 })
	id := admin.books("")[0].ID
	at := fmt.Sprintf("/api/m/books/books/%d", id)

	// The key is the admins' to set, and never shown.
	set := "/api/m/books/admin/settings/"
	ana.ok("PATCH", set+"google", map[string]string{"key": "secret-key"}, 403)
	if b := string(admin.ok("PATCH", set+"google", map[string]string{"key": " secret-key "}, 200)); !strings.Contains(b, `"hasKey":true`) || strings.Contains(b, "secret") {
		t.Fatal(b)
	}
	admin.ok("PATCH", set+"google", map[string]string{"key": "a\nb"}, 400)
	admin.ok("PATCH", set+"goodreads", map[string]string{"key": "x"}, 400)
	admin.ok("PATCH", set+"audible", map[string]string{"region": "com.evil"}, 400)
	admin.ok("PATCH", set+"apple", map[string]string{"region": "p/"}, 400)
	admin.ok("PATCH", set+"apple", map[string]string{"region": "PT"}, 200)
	admin.ok("PATCH", set+"nobody", map[string]bool{"on": true}, 404)

	// Those that don't mean to be asked by programs wait to be turned on.
	names := func() string {
		return strings.TrimSpace(string(ana.ok("GET", "/api/m/books/lookup/sources", nil, 200)))
	}
	if n := names(); n != `["Open Library","Google Books"]` {
		t.Fatal(n)
	}
	admin.ok("GET", "/api/m/books/lookup/more?id=goodreads:5", nil, 400)
	admin.ok("PATCH", set+"goodreads", map[string]bool{"on": true}, 200)
	if n := names(); n != `["Open Library","Google Books","Goodreads"]` {
		t.Fatal(n)
	}
	admin.ok("PATCH", set+"goodreads", map[string]bool{"on": false}, 200)

	// Only who may change the book looks it up.
	q := map[string]string{"title": "Os Maias", "author": "Eça de Queirós", "isbn": ""}
	ana.ok("POST", at+"/lookup", q, 403)
	admin.ok("POST", at+"/lookup", map[string]string{"title": " ", "author": "", "isbn": ""}, 400)
	admin.ok("POST", at+"/lookup", map[string]string{"title": "", "author": "", "isbn": "123"}, 400)
	if b := string(admin.ok("POST", at+"/lookup", q, 200)); !strings.Contains(b, `"cover":"ol:7"`) || !strings.Contains(b, `{"source":"Google Books","busy":true,"key":false}`) || key != "secret-key" {
		t.Fatal(b, key)
	}
	if b := string(admin.ok("GET", "/api/m/books/lookup/more?id=openlibrary:/works/OL1W", nil, 200)); !strings.Contains(b, "Uma família") {
		t.Fatal(b)
	}
	admin.ok("GET", "/api/m/books/lookup/more?id=openlibrary:/../secret", nil, 400)
	admin.ok("GET", "/api/m/books/lookup/cover?id=http://127.0.0.1/", nil, 404)
	if b := admin.ok("GET", "/api/m/books/lookup/cover?id=ol:7", nil, 200); !bytes.HasPrefix(b, []byte("\xff\xd8")) {
		t.Fatal("not a JPEG")
	}

	// Saved with the cover: everyone sees it, and downloads carry it.
	edit := map[string]any{"title": "Os Maias", "authors": []string{"Eça de Queirós"}, "series": "", "seriesIndex": 0, "year": 1888, "language": "pt", "publisher": "", "description": "Uma família", "isbn": "", "cover": "ol:404"}
	admin.ok("PATCH", at, edit, 502)
	edit["cover"] = "ol:7"
	admin.ok("PATCH", at, edit, 200)
	cover := ana.ok("GET", at+"/cover", nil, 200)
	if !bytes.HasPrefix(cover, []byte("\xff\xd8")) || !strings.Contains(string(ana.ok("GET", "/api/m/books/", nil, 200)), `"cover":`) {
		t.Fatal("no cover")
	}
	var pw struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/m/books/devices/password", map[string]string{"name": "x"}, 200), &pw)
	for _, format := range []string{"epub", "kepub"} {
		c, b := e.client().do("GET", fmt.Sprintf("/m/books/get/%d/%s/x", id, format), nil, "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("ana:"+pw.Password)))
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if c != 200 || err != nil {
			t.Fatal(format, c, err)
		}
		read := func(name string) string {
			f, err := z.Open(name)
			if err != nil {
				t.Fatal(format, err)
			}
			b, _ := io.ReadAll(f)
			return string(b)
		}
		if opf := read("b.opf"); !strings.Contains(opf, "<dc:title>Os Maias</dc:title>") || strings.Contains(opf, "FINAL") || read("browsy-cover.jpg") != string(cover) {
			t.Fatal(format, opf)
		}
		if strings.Contains(read("t.xhtml"), "koboSpan") != (format == "kepub") {
			t.Fatal(format, "converted or not, wrongly")
		}
	}
	if now, _ := os.ReadFile(file); !bytes.Equal(now, orig) {
		t.Fatal("the file on the disk changed")
	}

	// Back to the file's.
	admin.ok("DELETE", at+"/edits", nil, 200)
	ana.ok("GET", at+"/cover", nil, 404)
	if got := titles(ana.books("")); got != "maias_v2_FINAL" {
		t.Fatal(got)
	}
}
