package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/music"
)

// Regression tests for the review of Books and Music, December 2026: books
// shared between people who can't open each other's files, places on the
// internet an admin turned off, and what one person can do to the others.
// Files made to use up the memory or the disk are tested in the modules.

type s11Books struct {
	*env
	lib               string
	admin, alice, bob *client
	id                map[string]int64
	scan              func()
}

func newS11Books(t *testing.T) *s11Books {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	b := &s11Books{env: e, lib: filepath.Join(e.disks, "media", "Livros"), admin: e.client(), alice: e.client(), bob: e.client(), id: map[string]int64{}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b.admin.ok("POST", "/api/setup", map[string]string{"username": "owner", "password": "a-long-password"}, 200)
	for name, c := range map[string]*client{"alice": b.alice, "bob": b.bob} {
		os.MkdirAll(filepath.Join(b.lib, name), 0o755)
		var made struct{ ID int64 }
		json.Unmarshal(b.admin.ok("POST", "/api/admin/users", map[string]any{"username": name, "password": name + "-password-1"}, 200), &made)
		b.id[name] = made.ID
		b.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros/" + name, "access": "write"}, 200)
		c.ok("POST", "/api/auth/login", map[string]string{"username": name, "password": name + "-password-1"}, 200)
	}
	s.startModules(ctx)
	b.scan = func() {
		t.Helper()
		if err := s.Index.ScanDisk(ctx, "media"); err != nil {
			t.Fatal(err)
		}
	}
	b.scan()
	b.admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	return b
}

func (b *s11Books) details(c *client) string {
	b.t.Helper()
	return string(c.ok("GET", fmt.Sprintf("/api/m/books/books/%d", c.books("")[0].ID), nil, 200))
}

func TestSec11BooksOfOthers(t *testing.T) {
	b := newS11Books(t)
	bookFile(t, filepath.Join(b.lib, "alice", "secret.epub"), "Living With It", "Jane Doe", `<description>private description</description><publisher>Secret Clinic</publisher>`)
	b.scan()
	soon(t, "alice's", func() bool { return len(b.alice.books("")) == 1 })
	os.WriteFile(filepath.Join(b.lib, "bob", "Jane Doe - Living With It.pdf"), []byte("%PDF"), 0o644)
	b.scan()
	soon(t, "bob's", func() bool { return len(b.bob.books("")) == 1 })
	if d := b.details(b.bob); strings.Contains(d, "private") || strings.Contains(d, "Clinic") {
		t.Fatal("bob reads what alice's file says:", d)
	}
	if !strings.Contains(b.details(b.alice), `"canEdit":true`) {
		t.Fatal("alice can't change her own book any more")
	}
	// Of the same people, it is one book.
	os.WriteFile(filepath.Join(b.lib, "alice", "Jane Doe - Living With It.pdf"), []byte("%PDF-2"), 0o644)
	b.scan()
	soon(t, "one book, two files", func() bool { x := b.alice.books(""); return len(x) == 1 && len(x[0].Files) == 2 })
}

func TestSec11MissingBook(t *testing.T) {
	b := newS11Books(t)
	file, away := filepath.Join(b.lib, "alice", "b.epub"), filepath.Join(b.disks, "away")
	bookFile(t, file, "Common Book", "Some One", "")
	raw, _ := os.ReadFile(file)
	b.scan()
	soon(t, "alice's", func() bool { return len(b.alice.books("")) == 1 })
	id := b.alice.books("")[0].ID
	b.alice.ok("PATCH", fmt.Sprintf("/api/m/books/books/%d", id), map[string]any{"title": "Common Book", "authors": []string{"Some One"}, "description": "typed by alice"}, 200)
	b.alice.ok("POST", "/api/m/books/bookmarks", map[string]any{"disk": "media", "path": "Livros/alice/b.epub", "at": 0, "frac": 0.1, "label": "x", "note": "my note"}, 200)
	os.Rename(file, away)
	b.scan()
	soon(t, "it is away", func() bool { return len(b.alice.books("")) == 0 })
	os.WriteFile(filepath.Join(b.lib, "bob", "mine.epub"), raw, 0o644)
	b.scan()
	soon(t, "bob's", func() bool { return len(b.bob.books("")) == 1 })
	if d := b.details(b.bob); strings.Contains(d, "typed by alice") {
		t.Fatal("bob got alice's book:", d)
	}
	// Back under another name in her folder: still hers.
	os.Rename(away, filepath.Join(b.lib, "alice", "renamed.epub"))
	b.scan()
	soon(t, "it is back", func() bool { return len(b.alice.books("")) == 1 })
	if d := b.details(b.alice); !strings.Contains(d, "typed by alice") {
		t.Fatal(d)
	}
	if d := string(b.alice.ok("GET", "/api/m/books/bookmarks?disk=media&path=Livros/alice/renamed.epub", nil, 200)); !strings.Contains(d, "my note") {
		t.Fatal("her bookmark is gone:", d)
	}
}

func TestSec11MusicPlacesOff(t *testing.T) {
	m := newMusic(t, false)
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		png.Encode(w, image.NewGray(image.Rect(0, 0, 50, 50)))
	}))
	defer srv.Close()
	old := music.LookupAt(music.LookAt{Brainz: srv.URL, Covers: srv.URL, Deezer: srv.URL, DeezerImages: srv.URL, Lyrics: srv.URL, Gap: time.Millisecond})
	defer music.LookupAt(old)
	id, cover := m.rita.all()["Purr"].ID, "dz:"+strings.Repeat("a", 32)
	// Bia only reads here.
	m.ana.ok("GET", "/api/m/music/lookup/cover?id="+cover, nil, 403)
	m.admin.ok("GET", "/api/m/music/lookup/cover?id="+cover, nil, 200)
	if asked.Load() != 1 {
		t.Fatal(asked.Load())
	}
	m.admin.ok("PUT", "/api/m/music/admin/places", map[string]any{"id": "deezer", "on": false}, 200)
	m.admin.ok("GET", "/api/m/music/lookup/cover?id="+cover, nil, 404)
	m.admin.ok("GET", "/api/m/music/lookup/more?id=dz:12&song="+id, nil, 403)
	m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"songs": []any{map[string]any{"id": id, "set": map[string]any{}}}, "cover": cover}, 502)
	if asked.Load() != 1 {
		t.Fatal("a place that is off was asked")
	}
}

func TestSec11MusicOnePerson(t *testing.T) {
	m := newMusic(t, false)
	// Someone who may change songs can't hide the admins' list from them.
	m.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": 2, "disk": "media", "path": "Music", "access": "write"}, 200)
	m.ana.ok("POST", "/api/m/music/names/apart", map[string]string{"kind": "copy", "names": "1,2"}, 403)
	m.ana.ok("POST", "/api/m/music/names/apart", map[string]string{"kind": "artist", "names": "a|b"}, 200)

	// Thousands of plays at once would keep everyone else waiting.
	q := url.Values{"apiKey": {m.bia.password}, "f": {"json"}, "id": slices.Repeat([]string{m.bia.all()["Purr"].ID}, 501)}
	r, err := http.PostForm(m.ts.URL+"/rest/scrobble", q)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(r.Body)
	if !strings.Contains(b.String(), "too many plays") {
		t.Fatal(b.String())
	}
}

func TestSec11MusicBringGuesses(t *testing.T) {
	m := newMusic(t, false)
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		fmt.Fprint(w, `{"subsonic-response":{"status":"failed","version":"1.16.1","error":{"code":40,"message":"Wrong username or password"}}}`)
	}))
	defer srv.Close()
	guess := func(i int, want int) {
		t.Helper()
		m.admin.ok("POST", "/api/m/music/bring", map[string]string{"server": srv.URL, "username": "bia", "password": fmt.Sprint("guess", i)}, want)
	}
	for i := range 10 {
		guess(i, 502)
	}
	n := asked.Load()
	guess(10, 429)
	if asked.Load() != n {
		t.Fatal("the other server was asked again")
	}
}
