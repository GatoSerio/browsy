package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func davReq(t *testing.T, e *env, method, path, user, pw string, body string, headers ...string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	if user != "" {
		req.SetBasicAuth(user, pw)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

func TestWebDAV(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "Docs", "a.txt"), []byte("hello"))

	var ap struct {
		ID       int64
		Password string
	}
	json.Unmarshal(admin.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Laptop"}, 201), &ap)
	if len(ap.Password) != 29 {
		t.Fatalf("app password %q", ap.Password)
	}
	pw := ap.Password
	dav := func(method, path, body string, headers ...string) (int, string) {
		return davReq(t, e, method, path, "paulo", pw, body, headers...)
	}

	// Authentication: only app passwords, never the account password or a session.
	if code, _ := davReq(t, e, "PROPFIND", "/dav/", "", "", "", "Depth", "1"); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	if code, _ := davReq(t, e, "PROPFIND", "/dav/", "paulo", "a-long-password", "", "Depth", "1"); code != 401 {
		t.Fatalf("account password accepted: %d", code)
	}
	if code, _ := admin.do("PROPFIND", "/dav/", nil, "Depth", "1"); code != 401 {
		t.Fatalf("session cookie accepted: %d", code)
	}
	// Typed in capitals and with spaces it still works.
	if code, _ := davReq(t, e, "PROPFIND", "/dav/", "paulo", " "+strings.ToUpper(pw)+" ", "", "Depth", "1"); code != 207 {
		t.Fatalf("app password in capitals: %d", code)
	}

	code, body := dav("PROPFIND", "/dav/", "", "Depth", "1")
	if code != 207 || !strings.Contains(body, "/dav/media/") || !strings.Contains(body, "/dav/backup/") {
		t.Fatalf("root listing: %d %s", code, body)
	}
	if code, _ := dav("PROPFIND", "/dav/media/", "", "Depth", "infinity"); code != 403 {
		t.Fatalf("depth infinity: %d", code)
	}
	code, body = dav("PROPFIND", "/dav/media/", "", "Depth", "1")
	if code != 207 || !strings.Contains(body, "Docs") || strings.Contains(body, ".browsy") {
		t.Fatalf("disk listing: %d %s", code, body)
	}

	// Write, read, folders, move, copy across disks, delete to trash.
	if code, _ := dav("PUT", "/dav/media/Docs/new.txt", "fresh content"); code != 201 {
		t.Fatalf("put: %d", code)
	}
	if code, got := dav("GET", "/dav/media/Docs/new.txt", ""); code != 200 || got != "fresh content" {
		t.Fatalf("get: %d %q", code, got)
	}
	if code, _ := dav("PUT", "/dav/media/Docs/new.txt", "replaced"); code != 201 && code != 204 {
		t.Fatalf("overwrite: %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(e.disks, "media", "Docs", "new.txt")); string(b) != "replaced" {
		t.Fatalf("on disk: %q", b)
	}
	if code, _ := dav("MKCOL", "/dav/media/Docs/Sub", ""); code != 201 {
		t.Fatalf("mkcol: %d", code)
	}
	if code, _ := dav("MOVE", "/dav/media/Docs/new.txt", "", "Destination", e.ts.URL+"/dav/media/Docs/Sub/moved.txt"); code != 201 {
		t.Fatalf("move: %d", code)
	}
	if code, _ := dav("COPY", "/dav/media/Docs", "", "Destination", e.ts.URL+"/dav/backup/Docs", "Depth", "infinity"); code != 201 {
		t.Fatalf("copy across disks: %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(e.disks, "backup", "Docs", "Sub", "moved.txt")); string(b) != "replaced" {
		t.Fatalf("copied: %q", b)
	}
	if code, _ := dav("MOVE", "/dav/backup/Docs/a.txt", "", "Destination", e.ts.URL+"/dav/media/from-backup.txt"); code != 201 {
		t.Fatalf("move across disks: %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "media", "from-backup.txt")); err != nil {
		t.Fatal("moved file missing")
	}
	if code, _ := dav("DELETE", "/dav/media/Docs/Sub", ""); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	var trash []struct{ OriginalPath string }
	json.Unmarshal(admin.ok("GET", "/api/trash", nil, 200), &trash)
	found := map[string]bool{}
	for _, it := range trash {
		found[it.OriginalPath] = true
	}
	// (In this test both disks share a device, so the move between them
	// was a plain rename and left nothing in the trash.)
	if !found["Docs/Sub"] {
		t.Fatalf("trash: %+v", trash)
	}
	// Nothing is left in the temporary folder.
	if left, _ := os.ReadDir(filepath.Join(e.disks, "media", ".browsy-tmp")); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}

	// Path safety.
	for _, p := range []string{"/dav/media/.browsy-trash/", "/dav/media/escape/secret.txt", "/dav/media/../../secret.txt", "/dav/nope/"} {
		if code, _ := dav("GET", p, ""); code != 404 && code != 405 {
			t.Fatalf("GET %s = %d", p, code)
		}
	}
	if code, _ := dav("PUT", "/dav/media/.browsy-trash/x", "x"); code < 400 {
		t.Fatalf("put into trash: %d", code)
	}
	if code, _ := dav("MKCOL", "/dav/newdisk", ""); code != 403 && code != 404 && code != 405 {
		t.Fatalf("mkcol at root: %d", code)
	}
	if code, _ := dav("DELETE", "/dav/media", ""); code < 400 {
		t.Fatalf("delete a disk: %d", code)
	}

	// A read-only user.
	var ana struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "ana", "password": "another-password", "role": "user"}, 200), &ana)
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", ana.ID), map[string]string{"media": "read"}, 200)
	anaC := e.client()
	anaC.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	var anaAP struct{ Password string }
	json.Unmarshal(anaC.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &anaAP)
	ad := func(method, path, body string, headers ...string) (int, string) {
		return davReq(t, e, method, path, "ana", anaAP.Password, body, headers...)
	}
	code, body = ad("PROPFIND", "/dav/", "", "Depth", "1")
	if code != 207 || !strings.Contains(body, "/dav/media/") || strings.Contains(body, "/dav/backup/") {
		t.Fatalf("ana root: %d %s", code, body)
	}
	if code, _ := ad("GET", "/dav/media/Docs/Sub", ""); code != 404 {
		t.Fatalf("deleted folder: %d", code)
	}
	if code, _ := ad("PUT", "/dav/media/x.txt", "x"); code != 403 {
		t.Fatalf("read-only put: %d", code)
	}
	if code, _ := ad("COPY", "/dav/media/from-backup.txt", "", "Destination", e.ts.URL+"/dav/media/copy.txt"); code != 403 {
		t.Fatalf("read-only copy: %d", code)
	}
	if code, _ := ad("PROPFIND", "/dav/backup/", "", "Depth", "1"); code != 404 {
		t.Fatalf("no access: %d", code)
	}
	// Ana cannot use paulo's password, and revoked passwords stop working.
	if code, _ := davReq(t, e, "PROPFIND", "/dav/", "ana", pw, "", "Depth", "0"); code != 401 {
		t.Fatalf("someone else's password: %d", code)
	}
	admin.ok("DELETE", fmt.Sprintf("/api/me/app-passwords/%d", ap.ID), nil, 200)
	if code, _ := dav("PROPFIND", "/dav/", "", "Depth", "0"); code != 401 {
		t.Fatalf("revoked: %d", code)
	}
	var list []struct{ Name string }
	json.Unmarshal(anaC.ok("GET", "/api/me/app-passwords", nil, 200), &list)
	if len(list) != 1 || list[0].Name != "Phone" {
		t.Fatalf("list: %+v", list)
	}
}

func TestDavUploadCutShort(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "f.txt")
	os.WriteFile(target, []byte("original"), 0o644)
	tmp, _ := os.CreateTemp(dir, "t")
	u := &davUpload{File: tmp, target: target, want: 100}
	io.Copy(u, strings.NewReader("only part"))
	if err := u.Close(); err == nil {
		t.Fatal("short upload accepted")
	}
	if b, _ := os.ReadFile(target); string(b) != "original" {
		t.Fatalf("target replaced: %q", b)
	}
	if _, err := os.Stat(tmp.Name()); err == nil {
		t.Fatal("temp file left")
	}
}
