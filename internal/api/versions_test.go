package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestVersions(t *testing.T) {
	e, admin, nc := ncEnv(t)
	s := srvOf(e)
	file := filepath.Join(e.disks, "media", "docs", "notes.txt")
	writeFile(t, file, []byte("one"))
	old, _ := os.Stat(file)

	type ver struct {
		ID   string
		Size int64
		By   string
	}
	versions := func(p string) []ver {
		var l []ver
		json.Unmarshal(admin.ok("GET", "/api/fs/versions?"+q("media", p), nil, 200), &l)
		return l
	}
	read := func() string { b, _ := os.ReadFile(file); return string(b) }

	// Saving in the editor keeps the old file, without copying it.
	var doc struct{ ETag string }
	json.Unmarshal(admin.ok("GET", "/api/fs/text?"+q("media", "docs/notes.txt"), nil, 200), &doc)
	admin.ok("PUT", "/api/fs/text", map[string]string{"disk": "media", "path": "docs/notes.txt", "content": "two!", "etag": doc.ETag}, 200)
	l := versions("docs/notes.txt")
	if len(l) != 1 || l[0].Size != 3 || l[0].By != "paulo" {
		t.Fatalf("versions = %+v", l)
	}
	vfile := filepath.Join(e.disks, "media", ".browsy-versions", l[0].ID)
	if vi, err := os.Stat(vfile); err != nil || vi.Sys().(*syscall.Stat_t).Ino != old.Sys().(*syscall.Stat_t).Ino {
		t.Fatalf("not a hard link to the old file: %v", err)
	}
	if out := admin.ok("GET", "/api/fs/versions/raw?"+q("media", "docs/notes.txt")+"&id="+l[0].ID, nil, 200); string(out) != "one" {
		t.Fatalf("raw = %q", out)
	}
	// Only this file's versions.
	admin.ok("GET", "/api/fs/versions/raw?"+q("media", "docs/other.txt")+"&id="+l[0].ID, nil, 404)

	// The network drive and the Nextcloud apps keep versions too.
	if code, _ := nc("PUT", "/remote.php/dav/files/paulo/media/docs/notes.txt", "three"); code >= 300 {
		t.Fatalf("PUT = %d", code)
	}
	if l = versions("docs/notes.txt"); len(l) != 2 || l[0].Size != 4 {
		t.Fatalf("after PUT = %+v", l)
	}
	// A new file has nothing to keep.
	nc("PUT", "/remote.php/dav/files/paulo/media/docs/new.txt", "new")
	if l := versions("docs/new.txt"); len(l) != 0 {
		t.Fatalf("new file versions = %+v", l)
	}

	// Restoring puts the old text back, and keeps the current one.
	admin.ok("POST", "/api/fs/versions/restore", map[string]string{"disk": "media", "path": "docs/notes.txt", "id": l[1].ID}, 204)
	if read() != "one" {
		t.Fatalf("restored = %q", read())
	}
	if l = versions("docs/notes.txt"); len(l) != 3 || l[0].Size != 5 {
		t.Fatalf("after restore = %+v", l)
	}
	// The version is a copy now: editing the file in place doesn't change it.
	os.WriteFile(file, []byte("changed in place"), 0o644)
	if out := admin.ok("GET", "/api/fs/versions/raw?"+q("media", "docs/notes.txt")+"&id="+l[2].ID, nil, 200); string(out) != "one" {
		t.Fatalf("version changed with the file: %q", out)
	}

	// Versions follow a rename.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "docs", "from": "notes.txt", "to": "notes2.txt"}, 200)
	if l := versions("docs/notes2.txt"); len(l) != 3 {
		t.Fatalf("after rename = %+v", l)
	}
	file = filepath.Join(e.disks, "media", "docs", "notes2.txt")

	// Each file keeps the newest versionsPerFile.
	for i := 0; i < versionsPerFile+5; i++ {
		s.keepVersion(0, "media", file)
	}
	if l := versions("docs/notes2.txt"); len(l) != versionsPerFile {
		t.Fatalf("kept %d", len(l))
	}
	// Old ones go.
	s.DB.Exec(`UPDATE versions SET created_at = ?`, time.Now().Add(-versionMaxAge-time.Hour).Unix())
	s.pruneVersions(`SELECT id, disk FROM versions WHERE created_at < ?`, time.Now().Add(-versionMaxAge).Unix())
	if l := versions("docs/notes2.txt"); len(l) != 0 {
		t.Fatalf("after cleanup = %+v", l)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.disks, "media", ".browsy-versions")); len(entries) != 0 {
		t.Fatalf("files left: %d", len(entries))
	}
	// The versions folder is hidden from listings.
	var list struct{ Entries []struct{ Name string } }
	json.Unmarshal(admin.ok("GET", "/api/fs/list?"+q("media", ""), nil, 200), &list)
	for _, en := range list.Entries {
		if en.Name == ".browsy-versions" {
			t.Fatal("versions folder listed")
		}
	}
}
