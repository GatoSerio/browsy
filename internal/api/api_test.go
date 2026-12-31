package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/db"
)

type env struct {
	t     *testing.T
	ts    *httptest.Server
	disks string
}

func newEnv(t *testing.T) *env { t.Helper(); return newEnvWith(t, nil) }

// newEnvWith is newEnv with a change to the configuration.
func newEnvWith(t *testing.T, mod func(*config.Config)) *env {
	t.Helper()
	base := t.TempDir()
	disks := filepath.Join(base, "disks")
	for _, d := range []string{"media", "backup", "private"} {
		os.MkdirAll(filepath.Join(disks, d), 0o755)
	}
	os.WriteFile(filepath.Join(base, "secret.txt"), []byte("top secret"), 0o644)
	os.Symlink(base, filepath.Join(disks, "media", "escape"))

	d, err := db.Open(filepath.Join(base, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		d.Close()
		// Close doesn't wait for a query still running, such as a job noting
		// that it ended: it would write while the folder is removed.
		for end := time.Now().Add(10 * time.Second); d.Stats().OpenConnections > 0 && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
	})
	cfg := config.Config{DataDir: base, DisksRoot: disks, RequireMount: false, RescanEvery: time.Hour}
	if mod != nil {
		mod(&cfg)
	}
	srv := New(cfg, d, fstest.MapFS{"index.html": {Data: []byte("<html>")}}, "test")
	ts := httptest.NewServer(srv.Router())
	servers[ts] = srv
	t.Cleanup(ts.Close)
	return &env{t: t, ts: ts, disks: disks}
}

var servers = map[*httptest.Server]*Server{}

func srvOf(e *env) *Server { return servers[e.ts] }

type client struct {
	e *env
	c *http.Client
}

func (e *env) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, c: &http.Client{Jar: jar}}
}

func (c *client) do(method, path string, body any, headers ...string) (int, []byte) {
	c.e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		if method == "POST" && path == "/api/setup" {
			j = withSetupCode(srvOf(c.e), j)
		}
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, c.e.ts.URL+path, rd)
	req.Header.Set("X-Browsy", "1")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.c.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

// withSetupCode adds the server's setup code to a setup request that has
// none: setup always needs it. Tests about the code send one ("" too).
func withSetupCode(s *Server, j []byte) []byte {
	var m map[string]any
	if s == nil || json.Unmarshal(j, &m) != nil {
		return j
	}
	for k := range m {
		if strings.EqualFold(k, "code") {
			return j
		}
	}
	m["code"] = s.setupCode
	out, _ := json.Marshal(m)
	return out
}

func (c *client) ok(method, path string, body any, want int) []byte {
	c.e.t.Helper()
	code, out := c.do(method, path, body)
	if code != want {
		c.e.t.Fatalf("%s %s = %d %s, want %d", method, path, code, out, want)
	}
	return out
}

func q(disk, p string) string { return "disk=" + url.QueryEscape(disk) + "&path=" + url.QueryEscape(p) }

func (c *client) waitJobs() {
	c.e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var jobs []struct{ Status, Error string }
		json.Unmarshal(c.ok("GET", "/api/jobs", nil, 200), &jobs)
		busy := false
		for _, j := range jobs {
			if j.Status == "queued" || j.Status == "running" {
				busy = true
			}
			if j.Status == "failed" {
				c.e.t.Fatalf("job failed: %s", j.Error)
			}
		}
		if !busy {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.e.t.Fatal("jobs did not finish")
}

func TestEndToEnd(t *testing.T) {
	e := newEnv(t)
	admin := e.client()

	// --- setup and login ---
	admin.ok("GET", "/api/me", nil, 401)
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "short"}, 400)
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("GET", "/api/me", nil, 200)
	e.client().ok("POST", "/api/setup", map[string]string{"username": "evil", "password": "a-long-password"}, 409)

	// CSRF: state-changing request without the header is refused.
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/fs/mkdir", strings.NewReader(`{}`))
	if res, _ := admin.c.Do(req); res.StatusCode != 403 {
		t.Fatalf("missing CSRF header: %d", res.StatusCode)
	}

	// --- files ---
	admin.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "", "name": "Photos"}, 200)
	admin.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "", "name": "../x"}, 400)
	admin.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "", "name": ".browsy-trash"}, 400)

	// Chunked upload with a resume after an offset mismatch.
	content := bytes.Repeat([]byte("0123456789"), 1000)
	var up struct {
		ID     string
		Offset int64
	}
	json.Unmarshal(admin.ok("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "Photos", "name": "Trip/a.txt", "size": len(content)}, 200), &up)
	code, _ := admin.do("PATCH", "/api/uploads/"+up.ID, content[:4000], "Upload-Offset", "0")
	if code != 200 {
		t.Fatalf("chunk 1: %d", code)
	}
	code, _ = admin.do("PATCH", "/api/uploads/"+up.ID, content[4000:], "Upload-Offset", "0")
	if code != 409 {
		t.Fatalf("wrong offset accepted: %d", code)
	}
	code, out := admin.do("PATCH", "/api/uploads/"+up.ID, content[4000:], "Upload-Offset", "4000")
	if code != 200 || !strings.Contains(string(out), `"done":true`) {
		t.Fatalf("chunk 2: %d %s", code, out)
	}
	got, _ := os.ReadFile(filepath.Join(e.disks, "media", "Photos", "Trip", "a.txt"))
	if !bytes.Equal(got, content) {
		t.Fatal("uploaded content differs")
	}

	var listing struct {
		Path    string
		Entries []struct {
			Name  string
			IsDir bool
		}
	}
	json.Unmarshal(admin.ok("GET", "/api/fs/list?"+q("media", "Photos/Trip"), nil, 200), &listing)
	if len(listing.Entries) != 1 || listing.Entries[0].Name != "a.txt" {
		t.Fatalf("listing: %+v", listing)
	}

	// Range request.
	req, _ = http.NewRequest("GET", e.ts.URL+"/api/fs/raw?"+q("media", "Photos/Trip/a.txt"), nil)
	req.Header.Set("Range", "bytes=10-19")
	res, _ := admin.c.Do(req)
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 206 || string(body) != "0123456789" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("range: %d %q", res.StatusCode, body)
	}

	// Traversal and symlink escapes.
	for _, p := range []string{"../../secret.txt", "escape/secret.txt", "escape"} {
		if code, _ := admin.do("GET", "/api/fs/raw?"+q("media", p), nil); code == 200 {
			t.Fatalf("escaped with %q", p)
		}
	}
	admin.ok("GET", "/api/fs/list?"+q("media", ".browsy-tmp"), nil, 404)
	admin.ok("GET", "/api/fs/list?"+q("../", ""), nil, 400)

	// Rename, copy across disks, move within disk.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "Photos/Trip", "from": "a.txt", "to": "b.txt"}, 200)
	admin.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "Photos", "names": []string{"Trip"},
		"destDisk": "backup", "destDir": ""}, 202)
	admin.waitJobs()
	if _, err := os.Stat(filepath.Join(e.disks, "backup", "Trip", "b.txt")); err != nil {
		t.Fatal("copy missing")
	}
	// Copying again with "rename" keeps both.
	admin.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "Photos", "names": []string{"Trip"},
		"destDisk": "backup", "destDir": "", "conflict": "rename"}, 202)
	admin.waitJobs()
	if _, err := os.Stat(filepath.Join(e.disks, "backup", "Trip (1)", "b.txt")); err != nil {
		t.Fatal("keep-both copy missing")
	}
	// A folder cannot go inside itself.
	admin.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "media", "dir": "", "names": []string{"Photos"},
		"destDisk": "media", "destDir": "Photos/Trip"}, 400)

	// Zip download.
	zbody := admin.ok("GET", "/api/fs/zip?disk=backup&dir=&name=Trip", nil, 200)
	zr, err := zip.NewReader(bytes.NewReader(zbody), int64(len(zbody)))
	if err != nil || len(zr.File) != 2 || zr.File[1].Name != "Trip/b.txt" {
		t.Fatalf("zip: %v %d", err, len(zr.File))
	}

	// Delete → trash → restore.
	admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "Photos", "names": []string{"Trip"}}, 200)
	if _, err := os.Stat(filepath.Join(e.disks, "media", "Photos", "Trip")); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}
	var trash []struct{ ID, OriginalPath string }
	json.Unmarshal(admin.ok("GET", "/api/trash", nil, 200), &trash)
	if len(trash) != 1 || trash[0].OriginalPath != "Photos/Trip" {
		t.Fatalf("trash: %+v", trash)
	}
	admin.ok("POST", "/api/trash/restore", map[string]any{"ids": []string{trash[0].ID}}, 200)
	if _, err := os.Stat(filepath.Join(e.disks, "media", "Photos", "Trip", "b.txt")); err != nil {
		t.Fatal("not restored")
	}

	// --- users and permissions ---
	var created struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "ana", "password": "another-password", "role": "user"}, 200), &created)
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", created.ID), map[string]string{"media": "read", "backup": "write"}, 200)

	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "wrong-password"}, 401)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	ana.ok("GET", "/api/admin/users", nil, 403)
	var dl []struct{ Name, Access string }
	json.Unmarshal(ana.ok("GET", "/api/disks", nil, 200), &dl)
	if len(dl) != 2 {
		t.Fatalf("ana sees disks %+v", dl)
	}
	ana.ok("GET", "/api/fs/list?"+q("private", ""), nil, 404)
	ana.ok("GET", "/api/fs/list?"+q("media", "Photos"), nil, 200)
	ana.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "", "name": "nope"}, 403)
	ana.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "backup", "dir": "", "name": "ana"}, 200)
	// Read-only source can be copied from but not moved from.
	ana.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "media", "dir": "Photos", "names": []string{"Trip"},
		"destDisk": "backup", "destDir": "ana"}, 403)
	// Ana sees only trash on disks she can write to, and not the admin's jobs.
	json.Unmarshal(ana.ok("GET", "/api/trash", nil, 200), &trash)
	if len(trash) != 0 {
		t.Fatalf("ana sees trash %+v", trash)
	}

	// --- search and thumbnails ---
	os.MkdirAll(filepath.Join(e.disks, "private", "Plans"), 0o755)
	os.WriteFile(filepath.Join(e.disks, "private", "Plans", "trip-budget.txt"), []byte("x"), 0o644)
	for _, d := range []string{"media", "backup", "private"} {
		if err := srvOf(e).Index.ScanDisk(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	type hits struct {
		Hits  []struct{ Disk, Path string }
		Total int
	}
	var h hits
	json.Unmarshal(admin.ok("GET", "/api/search?q=trip", nil, 200), &h)
	if h.Total < 3 { // Photos/Trip, backup copies, private/Plans/trip-budget.txt
		t.Fatalf("admin search: %+v", h)
	}
	json.Unmarshal(ana.ok("GET", "/api/search?q=trip", nil, 200), &h)
	for _, x := range h.Hits {
		if x.Disk == "private" {
			t.Fatalf("ana found a file on a disk she cannot read: %+v", x)
		}
	}
	json.Unmarshal(ana.ok("GET", "/api/search?q=budget&disk=private", nil, 200), &h)
	if h.Total != 0 {
		t.Fatalf("disk filter bypassed access: %+v", h)
	}
	// An operation through the API updates the index without a rescan.
	ana.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "backup", "dir": "ana", "name": "Receipts"}, 200)
	deadline := time.Now().Add(3 * time.Second)
	for {
		json.Unmarshal(ana.ok("GET", "/api/search?q=receipts", nil, 200), &h)
		if h.Total == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if h.Total != 1 {
		t.Fatalf("new folder not searchable: %+v", h)
	}
	ana.ok("GET", "/api/thumb?"+q("private", "Plans/trip-budget.txt"), nil, 404)
	ana.ok("GET", "/api/thumb?"+q("backup", "Trip/b.txt"), nil, 404) // not an image

	// The last admin cannot be demoted.
	var me struct{ ID int64 }
	json.Unmarshal(admin.ok("GET", "/api/me", nil, 200), &me)
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", me.ID), map[string]string{"role": "user"}, 400)

	// Disabling a user ends their sessions.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", created.ID), map[string]bool{"disabled": true}, 200)
	ana.ok("GET", "/api/me", nil, 401)
}

func TestLoginThrottle(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	c.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	other := e.client()
	for i := 0; i < 5; i++ {
		other.ok("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "bad-password"}, 401)
	}
	other.ok("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, 429)
}

func TestThumbnails(t *testing.T) {
	e := newEnv(t)
	if !srvOf(e).Thumbs.Supported("a.png") {
		t.Skip("no thumbnail tools installed")
	}
	c := e.client()
	c.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	// A tiny valid PNG (1x1).
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 0x49, 0x48, 0x44, 0x52, 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89, 0, 0, 0, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0xf0, 0x1f, 0, 0x05, 0x00, 0x01, 0xff, 0x89, 0x99, 0x3d, 0x1d, 0, 0, 0, 0, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}
	os.WriteFile(filepath.Join(e.disks, "media", "dot.png"), png, 0o644)
	os.WriteFile(filepath.Join(e.disks, "media", "broken.png"), []byte("not an image"), 0o644)
	body := c.ok("GET", "/api/thumb?"+q("media", "dot.png"), nil, 200)
	if len(body) < 100 || body[0] != 0xff || body[1] != 0xd8 {
		t.Fatalf("thumbnail is not a JPEG (%d bytes)", len(body))
	}
	c.ok("GET", "/api/thumb?"+q("media", "broken.png"), nil, 404)
	c.ok("GET", "/api/thumb?"+q("media", "broken.png"), nil, 404) // cached failure
	c.ok("GET", "/api/thumb?"+q("media", "dot.png")+"&size=999", nil, 404)
}

func TestHealthAndUsage(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	os.WriteFile(filepath.Join(e.disks, "media", "a.bin"), make([]byte, 1000), 0o644)
	srv := srvOf(e)
	if err := srv.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}

	var u struct {
		Total    struct{ Size int64 }
		Children []struct {
			Name string
			Size int64
		}
	}
	json.Unmarshal(admin.ok("GET", "/api/disks/media/usage?path=", nil, 200), &u)
	if u.Total.Size != 1000 || len(u.Children) == 0 || u.Children[0].Name != "a.bin" {
		t.Fatalf("usage: %+v", u)
	}
	admin.ok("GET", "/api/disks/media/usage?path=.browsy-trash", nil, 404)
	admin.ok("GET", "/api/disks/nope/usage", nil, 404)

	// Health: no SMART device in tests; the report says why.
	srv.Health.CheckAll(context.Background())
	var h struct {
		Report struct{ Status, Note string }
		Usage  []struct{ Used int64 }
	}
	json.Unmarshal(admin.ok("GET", "/api/disks/media/health", nil, 200), &h)
	if h.Report.Status == "" || h.Report.Status == "ok" || h.Report.Note == "" || len(h.Usage) != 1 {
		t.Fatalf("health: %+v", h)
	}
	var list []struct {
		Name   string
		Health *struct{ Status string }
	}
	json.Unmarshal(admin.ok("GET", "/api/disks", nil, 200), &list)
	if len(list) == 0 || list[0].Health == nil {
		t.Fatalf("disk list lacks health: %+v", list)
	}

	// A user without access to a disk sees neither.
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "guest", "password": "a-long-password", "role": "user"}, 200)
	guest := e.client()
	guest.ok("POST", "/api/auth/login", map[string]string{"username": "guest", "password": "a-long-password"}, 200)
	guest.ok("GET", "/api/disks/media/health", nil, 404)
	guest.ok("GET", "/api/disks/media/usage", nil, 404)
	guest.ok("GET", "/api/admin/alerts", nil, 403)

	// Alert settings: secrets are never returned, empty keeps them.
	admin.ok("PUT", "/api/admin/alerts", map[string]any{"ntfyUrl": "https://ntfy.example/t", "ntfyToken": "s3cret", "usageWarn": 80, "usageCrit": 95}, 200)
	body := admin.ok("PUT", "/api/admin/alerts", map[string]any{"ntfyUrl": "https://ntfy.example/t", "usageWarn": 80, "usageCrit": 95}, 200)
	if strings.Contains(string(body), "s3cret") || !strings.Contains(string(body), `"ntfyTokenSet":true`) {
		t.Fatalf("alerts: %s", body)
	}
	admin.ok("PUT", "/api/admin/alerts", map[string]any{"usageWarn": 95, "usageCrit": 80}, 400)
	if s := srv.Notify.Load(context.Background()); s.NtfyToken != "s3cret" || s.UsageWarn != 80 {
		t.Fatalf("saved: %+v", s)
	}
	admin.ok("POST", "/api/admin/alerts/test", map[string]any{"ntfyUrl": "-"}, 502) // unreachable URL
}

func TestDupesAndCompare(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	content := bytes.Repeat([]byte("photo"), 1000)
	for _, p := range []string{"media/a.jpg", "media/dir/a copy.jpg", "backup/a.jpg"} {
		full := filepath.Join(e.disks, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, content, 0o644)
	}
	os.WriteFile(filepath.Join(e.disks, "backup", "b.txt"), []byte("other"), 0o644)
	srv := srvOf(e)
	for _, d := range []string{"media", "backup"} {
		srv.Index.ScanDisk(context.Background(), d)
	}

	admin.ok("POST", "/api/dupes/scan", map[string]any{"disks": []string{"media", "nope"}}, 404)
	admin.ok("POST", "/api/dupes/scan", map[string]any{"disks": []string{"media", "backup"}}, 202)
	admin.waitJobs()
	var res struct {
		Result struct {
			Total  int
			Groups []struct {
				Copies []struct{ Disk, Path string }
			}
		}
		Scan struct{ Status string }
	}
	json.Unmarshal(admin.ok("GET", "/api/dupes", nil, 200), &res)
	if res.Result.Total != 1 || len(res.Result.Groups[0].Copies) != 3 || res.Scan.Status != "done" {
		t.Fatalf("dupes: %+v", res)
	}

	// Trashing every copy is refused; trashing two of three works.
	all := []map[string]string{{"disk": "media", "path": "a.jpg"}, {"disk": "media", "path": "dir/a copy.jpg"}, {"disk": "backup", "path": "a.jpg"}}
	admin.ok("POST", "/api/dupes/trash", map[string]any{"items": all}, 409)
	admin.ok("POST", "/api/dupes/trash", map[string]any{"items": all[:2]}, 202)
	if failed := admin.workedIn("files", "/api/work", "dupes"); len(failed) != 0 {
		t.Fatal(failed)
	}
	for _, x := range all[:2] {
		if _, err := os.Stat(filepath.Join(e.disks, x["disk"], x["path"])); err == nil {
			t.Fatal("still there: ", x["path"])
		}
	}
	if _, err := os.Stat(filepath.Join(e.disks, "backup", "a.jpg")); err != nil {
		t.Fatal("the kept copy is gone")
	}
	// The last copy cannot go either, now that the others are in the trash.
	time.Sleep(100 * time.Millisecond) // index refresh after the trash
	admin.ok("POST", "/api/dupes/trash", map[string]any{"items": all[2:]}, 409)

	// Compare files and folders.
	os.WriteFile(filepath.Join(e.disks, "media", "b.txt"), []byte("other!"), 0o644)
	var fc struct {
		Same      bool
		FirstDiff int64
	}
	json.Unmarshal(admin.ok("GET", "/api/compare/file?adisk=media&apath=b.txt&bdisk=backup&bpath=b.txt", nil, 200), &fc)
	if fc.Same || fc.FirstDiff != 5 {
		t.Fatalf("compare file: %+v", fc)
	}
	admin.ok("GET", "/api/compare/file?adisk=media&apath=..%2F..%2Fsecret.txt&bdisk=backup&bpath=b.txt", nil, 404) // cleaned inside the disk
	srv.Index.ScanDisk(context.Background(), "media")
	var dc struct {
		OnlyA, OnlyB []struct{ Path string }
		Changed      []struct{ Path string }
	}
	json.Unmarshal(admin.ok("GET", "/api/compare/dir?adisk=media&apath=&bdisk=backup&bpath=", nil, 200), &dc)
	if len(dc.Changed) != 1 || dc.Changed[0].Path != "b.txt" {
		t.Fatalf("compare dir: %+v", dc)
	}
	admin.ok("GET", "/api/compare/dir?adisk=media&apath=&bdisk=media&bpath=", nil, 400)
	admin.ok("POST", "/api/compare/verify", map[string]any{"a": map[string]string{"disk": "media", "path": ""}, "b": map[string]string{"disk": "backup", "path": ""}}, 202)
	admin.waitJobs()

	// Similar images: chosen by eye, and gone if they are as they were.
	os.WriteFile(filepath.Join(e.disks, "media", "s1.jpg"), []byte("one"), 0o644)
	os.WriteFile(filepath.Join(e.disks, "media", "s2.jpg"), []byte("two"), 0o644)
	srv.Index.ScanDisk(context.Background(), "media")
	os.WriteFile(filepath.Join(e.disks, "media", "s2.jpg"), []byte("another"), 0o644)
	admin.ok("POST", "/api/similar/trash", map[string]any{"items": []map[string]string{{"disk": "media", "path": "s1.jpg"}, {"disk": "media", "path": "s2.jpg"}}}, 202)
	if failed := admin.workedIn("files", "/api/work", "similar"); len(failed) != 1 || !strings.Contains(failed["media\x00s2.jpg"], "changed") {
		t.Fatal(failed)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "media", "s1.jpg")); err == nil {
		t.Fatal("still there")
	}

	// A user who can only read sees groups but cannot trash.
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "guest", "password": "a-long-password", "role": "user"}, 200)
	var users []struct {
		ID       int64
		Username string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "guest" {
			admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", u.ID), map[string]string{"backup": "read"}, 200)
		}
	}
	guest := e.client()
	guest.ok("POST", "/api/auth/login", map[string]string{"username": "guest", "password": "a-long-password"}, 200)
	guest.ok("POST", "/api/dupes/trash", map[string]any{"items": all[2:]}, 403)
	guest.ok("GET", "/api/compare/dir?adisk=media&apath=&bdisk=backup&bpath=", nil, 404)
}
