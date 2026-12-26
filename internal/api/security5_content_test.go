package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// zipNames lists a zip download's entries.
func zipNames(t *testing.T, body []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range zr.File {
		out = append(out, f.Name)
	}
	return out
}

// A share link to a whole disk must not zip Browsy's own folders (trash,
// versions, unfinished uploads) for anyone with the link.
func TestShareZipOfWholeDiskSkipsInternal(t *testing.T) {
	e, admin, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "deleted-secret.txt"), []byte("I deleted this"))
	writeFile(t, filepath.Join(e.disks, "media", "kept", "a.txt"), []byte("kept"))
	admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "", "names": []string{"deleted-secret.txt"}}, 200)
	var up struct{ ID string }
	json.Unmarshal(admin.ok("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "", "name": "inflight.bin", "size": 10}, 200), &up)
	admin.do("PATCH", "/api/uploads/"+up.ID, []byte("PARTIAL"), "Upload-Offset", "0")
	// Upper case too: on FAT disks the names are case-insensitive.
	writeFile(t, filepath.Join(e.disks, "media", ".BROWSY-versions", "old.txt"), []byte("old"))

	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": ""}, 201), &sh)
	anon := e.client()
	code, body := anon.do("GET", "/api/s/"+sh.Token+"/zip", nil)
	if code != 200 {
		t.Fatalf("zip = %d", code)
	}
	names := zipNames(t, body)
	found := false
	for _, n := range names {
		if strings.Contains(strings.ToLower(n), ".browsy-") {
			t.Errorf("internal entry in the share zip: %s", n)
		}
		found = found || strings.HasSuffix(n, "kept/a.txt")
	}
	if !found {
		t.Errorf("ordinary files missing from the zip: %v", names)
	}

	// The signed-in zip of folders skips them too (they can only be at a
	// disk's top, which fsZip never walks from, but check anyway).
	code, body = admin.do("GET", "/api/fs/zip?disk=media&dir=&name=kept", nil)
	if code != 200 {
		t.Fatalf("fs zip = %d", code)
	}
	if got := strings.Join(zipNames(t, body), " "); !strings.Contains(got, "kept/a.txt") {
		t.Errorf("fs zip: %s", got)
	}
}

// get makes a request and returns the whole response (headers included).
func get(t *testing.T, c *http.Client, url string, headers ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("X-Browsy", "1")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

// A user's .js or .css file is never handed to the browser as code: not
// as a script, worker or style sheet (refused), and plain text otherwise.
// After any script injection, a stored .js could otherwise be installed
// as a service worker that keeps control of Browsy's origin.
func TestUserFilesNeverServedAsCode(t *testing.T) {
	e, admin, _ := ncEnv(t)
	var ap struct{ Password string }
	json.Unmarshal(admin.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Test"}, 201), &ap)
	writeFile(t, filepath.Join(e.disks, "media", "sw.js"), []byte("self.onfetch=()=>{}"))
	writeFile(t, filepath.Join(e.disks, "media", "m.mjs"), []byte("export {}"))
	writeFile(t, filepath.Join(e.disks, "media", "s.css"), []byte("body{}"))
	writeFile(t, filepath.Join(e.disks, "media", "ok.txt"), []byte("hello"))
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	f, _ := zw.Create("in/sw.js")
	f.Write([]byte("self.onfetch=()=>{}"))
	zw.Close()
	writeFile(t, filepath.Join(e.disks, "media", "pack.zip"), zb.Bytes())
	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": ""}, 201), &sh)

	base := e.ts.URL
	type target struct {
		url  string
		auth bool // app password (network drive) instead of the session
	}
	targets := []target{
		{base + "/api/fs/raw?disk=media&path=sw.js", false},
		{base + "/api/fs/raw?disk=media&path=m.mjs", false},
		{base + "/api/fs/raw?disk=media&path=s.css", false},
		{base + "/api/sync/file?disk=media&path=sw.js", false},
		{base + "/api/archive/raw?disk=media&path=pack.zip&entry=in/sw.js", false},
		{base + "/api/s/" + sh.Token + "/raw?path=sw.js", false},
		{base + "/dav/media/sw.js", true},
		{base + "/remote.php/dav/files/paulo/media/sw.js", true},
	}
	do := func(tg target, headers ...string) (*http.Response, string) {
		if tg.auth {
			req, _ := http.NewRequest("GET", tg.url, nil)
			req.SetBasicAuth("paulo", ap.Password)
			for i := 0; i+1 < len(headers); i += 2 {
				req.Header.Set(headers[i], headers[i+1])
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			b, _ := io.ReadAll(res.Body)
			return res, string(b)
		}
		return get(t, admin.c, tg.url, headers...)
	}
	for _, tg := range targets {
		res, body := do(tg)
		if res.StatusCode != 200 {
			t.Errorf("%s = %d %s", tg.url, res.StatusCode, body)
			continue
		}
		if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Errorf("%s served as %q", tg.url, ct)
		}
		if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'self'") || !strings.Contains(csp, "sandbox") {
			t.Errorf("%s CSP %q", tg.url, csp)
		}
		for _, h := range [][]string{
			{"Service-Worker", "script"},
			{"Sec-Fetch-Dest", "serviceworker"},
			{"Sec-Fetch-Dest", "script"},
			{"Sec-Fetch-Dest", "worker"},
			{"Sec-Fetch-Dest", "sharedworker"},
			{"Sec-Fetch-Dest", "style"},
			{"Sec-Fetch-Dest", "paintworklet"},
			{"Sec-Fetch-Dest", "xslt"},
		} {
			if res, _ := do(tg, h...); res.StatusCode != http.StatusForbidden {
				t.Errorf("%s with %s: %s = %d, want 403", tg.url, h[0], h[1], res.StatusCode)
			}
		}
	}
	// Ordinary uses still work: shown in the page, opened, downloaded.
	for _, dest := range []string{"", "empty", "document", "iframe", "image", "video"} {
		res, body := get(t, admin.c, base+"/api/fs/raw?disk=media&path=ok.txt", "Sec-Fetch-Dest", dest)
		if res.StatusCode != 200 || body != "hello" || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") {
			t.Errorf("dest %q: %d %q %s", dest, res.StatusCode, body, res.Header.Get("Content-Type"))
		}
	}
}
