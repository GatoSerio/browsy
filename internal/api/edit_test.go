package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTextEditor(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)

	var created struct{ Path, ETag string }
	json.Unmarshal(admin.ok("POST", "/api/fs/newfile", map[string]string{"disk": "media", "dir": "", "name": "notes.md", "content": "# Hi\n"}, 200), &created)
	if created.Path != "notes.md" || created.ETag == "" {
		t.Fatalf("created = %+v", created)
	}
	admin.ok("POST", "/api/fs/newfile", map[string]string{"disk": "media", "dir": "", "name": "notes.md"}, 409)
	admin.ok("POST", "/api/fs/newfile", map[string]string{"disk": "media", "dir": "", "name": "../x.md"}, 400)

	type doc struct {
		Content, ETag string
		CanWrite      bool
	}
	var d doc
	json.Unmarshal(admin.ok("GET", "/api/fs/text?"+q("media", "notes.md"), nil, 200), &d)
	if d.Content != "# Hi\n" || d.ETag != created.ETag || !d.CanWrite {
		t.Fatalf("get = %+v", d)
	}

	var saved struct{ ETag string }
	json.Unmarshal(admin.ok("PUT", "/api/fs/text", map[string]string{"disk": "media", "path": "notes.md", "content": "# Hello\n", "etag": d.ETag}, 200), &saved)
	if b, _ := os.ReadFile(filepath.Join(e.disks, "media", "notes.md")); string(b) != "# Hello\n" {
		t.Fatalf("on disk: %q", b)
	}
	// No temp file left behind where users can see it.
	if des, _ := os.ReadDir(filepath.Join(e.disks, "media")); len(des) != 4 { // notes.md, escape, .browsy-tmp, .browsy-versions
		t.Errorf("folder now holds %d entries", len(des))
	}

	// A save from the old version is refused, unless forced.
	out := admin.ok("PUT", "/api/fs/text", map[string]string{"disk": "media", "path": "notes.md", "content": "stale", "etag": d.ETag}, 409)
	if !strings.Contains(string(out), `"conflict":true`) {
		t.Fatalf("conflict answer: %s", out)
	}
	admin.ok("PUT", "/api/fs/text", map[string]any{"disk": "media", "path": "notes.md", "content": "forced", "etag": d.ETag, "force": true}, 200)

	// Binary and big files are not opened; folders and escapes are refused.
	os.WriteFile(filepath.Join(e.disks, "media", "bin.dat"), []byte{0, 1, 2}, 0o644)
	admin.ok("GET", "/api/fs/text?"+q("media", "bin.dat"), nil, 415)
	os.WriteFile(filepath.Join(e.disks, "media", "big.txt"), []byte(strings.Repeat("a", maxEditSize+1)), 0o644)
	admin.ok("GET", "/api/fs/text?"+q("media", "big.txt"), nil, 413)
	admin.ok("GET", "/api/fs/text?"+q("media", "escape/secret.txt"), nil, 400)
	admin.ok("PUT", "/api/fs/text", map[string]any{"disk": "media", "path": "", "content": "x", "force": true}, 400)

	// Read-only users can open but not save.
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-password", "role": "user"}, 200)
	var users []struct {
		ID       int64
		Username string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	var anaID int64
	for _, u := range users {
		if u.Username == "ana" {
			anaID = u.ID
		}
	}
	admin.ok("PUT", "/api/admin/users/"+itoa(anaID)+"/permissions", map[string]string{"media": "read"}, 200)
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	json.Unmarshal(ana.ok("GET", "/api/fs/text?"+q("media", "notes.md"), nil, 200), &d)
	if d.CanWrite {
		t.Error("read-only user told they can write")
	}
	ana.ok("PUT", "/api/fs/text", map[string]any{"disk": "media", "path": "notes.md", "content": "x", "etag": d.ETag}, 403)
	ana.ok("POST", "/api/fs/newfile", map[string]string{"disk": "media", "dir": "", "name": "a.txt"}, 403)
}
