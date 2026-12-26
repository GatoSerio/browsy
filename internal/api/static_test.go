package api

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestStaticCompressedAndCached(t *testing.T) {
	h := spaHandler(fstest.MapFS{
		"index.html":       {Data: []byte("<html>")},
		"assets/app.js":    {Data: []byte("plain")},
		"assets/app.js.br": {Data: []byte("brotli")},
		"assets/app.js.gz": {Data: []byte("gzip")},
	})
	get := func(path, enc string, headers ...string) *http.Response {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept-Encoding", enc)
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result()
	}
	for _, c := range []struct{ enc, body, want string }{
		{"gzip, deflate, br, zstd", "brotli", "br"},
		{"gzip, br;q=0", "gzip", "gzip"},
		{"gzip", "gzip", "gzip"},
		{"", "plain", ""},
	} {
		res := get("/assets/app.js", c.enc)
		body, _ := io.ReadAll(res.Body)
		if string(body) != c.body || res.Header.Get("Content-Encoding") != c.want || !strings.Contains(res.Header.Get("Content-Type"), "javascript") ||
			!strings.Contains(res.Header.Get("Cache-Control"), "immutable") || res.Header.Get("Vary") != "Accept-Encoding" {
			t.Errorf("%q: %s %v", c.enc, body, res.Header)
		}
	}
	if a, b := get("/assets/app.js", "br").Header.Get("ETag"), get("/assets/app.js", "gzip").Header.Get("ETag"); a == "" || a == b {
		t.Errorf("each encoding needs its own ETag: %s %s", a, b)
	}
	// Any other path, folders included, is the app's page; unchanged, a 304.
	for _, p := range []string{"/", "/files/media", "/assets", "/assets/", "/../secret"} {
		res := get(p, "br")
		if body, _ := io.ReadAll(res.Body); res.StatusCode != 200 || string(body) != "<html>" || res.Header.Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: %d %s", p, res.StatusCode, body)
		}
		if again := get(p, "br", "If-None-Match", res.Header.Get("ETag")); again.StatusCode != http.StatusNotModified {
			t.Errorf("%s again: %d", p, again.StatusCode)
		}
	}
}

func TestLongListsAreCompressed(t *testing.T) {
	e, admin, _ := ncEnv(t)
	for i := range 100 {
		writeFile(t, filepath.Join(e.disks, "media", "many", fmt.Sprintf("file-%03d.txt", i)), []byte("x"))
	}
	writeFile(t, filepath.Join(e.disks, "media", "few", "a.txt"), []byte("x"))
	get := func(dir string) *http.Response {
		req, _ := http.NewRequest("GET", e.ts.URL+"/api/fs/list?"+q("media", dir), nil)
		req.Header.Set("Accept-Encoding", "gzip") // set here, the client doesn't unpack it
		res, err := admin.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	res := get("many")
	if res.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("not compressed: %v", res.Header)
	}
	zr, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Entries []entry }
	if err := json.NewDecoder(zr).Decode(&list); err != nil || len(list.Entries) != 100 {
		t.Fatalf("%d entries, %v", len(list.Entries), err)
	}
	if res := get("few"); res.Header.Get("Content-Encoding") != "" {
		t.Fatal("a short answer was compressed")
	}
	if res := get("missing"); res.StatusCode != http.StatusNotFound {
		t.Fatalf("missing folder: %d", res.StatusCode)
	}
}

// An open event stream ends with its login.
func TestSecEventsEndWithTheLogin(t *testing.T) {
	ping, check := eventsPing, eventsCheck
	eventsPing, eventsCheck = 50*time.Millisecond, 0
	t.Cleanup(func() { eventsPing, eventsCheck = ping, check })
	e, admin, _ := ncEnv(t)
	t.Cleanup(e.ts.Close) // before the timings go back

	req, _ := http.NewRequest("GET", e.ts.URL+"/api/events", nil)
	res, err := admin.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	ended := make(chan struct{})
	pings := make(chan struct{}, 1000)
	go func() {
		defer close(ended)
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			if sc.Text() == ": ping" {
				pings <- struct{}{}
			}
		}
	}()
	for range 3 { // still logged in: it goes on
		select {
		case <-pings:
		case <-time.After(5 * time.Second):
			t.Fatal("no ping")
		}
	}
	if _, err := srvOf(e).DB.Exec(`DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("events still sent after the session ended")
	}
}
