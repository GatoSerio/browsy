package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNextCopyRun(t *testing.T) {
	loc := time.Local
	mon := time.Date(2026, 12, 7, 10, 0, 0, 0, loc) // a Monday
	if got := nextCopyRun(180, 127, mon); !got.Equal(time.Date(2026, 12, 8, 3, 0, 0, 0, loc)) {
		t.Errorf("daily 03:00 after Mon 10:00 = %v", got)
	}
	if got := nextCopyRun(11*60, 127, mon); !got.Equal(time.Date(2026, 12, 7, 11, 0, 0, 0, loc)) {
		t.Errorf("later today = %v", got)
	}
	if got := nextCopyRun(120, 1, mon); !got.Equal(time.Date(2026, 12, 13, 2, 0, 0, 0, loc)) { // Sundays only
		t.Errorf("Sundays = %v", got)
	}
}

func TestCopyJobs(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media, backup := filepath.Join(e.disks, "media"), filepath.Join(e.disks, "backup")
	old := time.Now().Add(-48 * time.Hour)
	put := func(p, body string) {
		writeFile(t, p, []byte(body))
		os.Chtimes(p, old, old)
	}
	put(filepath.Join(media, "Family", "a.txt"), "aaa")
	put(filepath.Join(media, "Family", "sub", "b.txt"), "bbb")
	os.MkdirAll(filepath.Join(backup, "copies"), 0o755)

	// Validation.
	admin.ok("POST", "/api/admin/copies", map[string]any{"name": "x", "srcDisk": "media", "srcPath": "Family", "dstDisk": "media", "dstPath": "Family/inside"}, 400)
	admin.ok("POST", "/api/admin/copies", map[string]any{"name": "x", "srcDisk": "media", "srcPath": "Family", "dstDisk": "nope", "dstPath": ""}, 400)
	admin.ok("POST", "/api/admin/copies", map[string]any{"name": "x", "srcDisk": "media", "srcPath": "Family", "dstDisk": "backup", "days": 0}, 400)

	var c struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/copies", map[string]any{"name": "Family backup", "srcDisk": "media", "srcPath": "Family",
		"dstDisk": "backup", "dstPath": "copies/Family", "mode": "mirror", "atMinute": 150, "days": 127}, 200), &c)
	type report struct {
		Copied, Updated, Removed, Same, ErrorCount int
		Note                                       string
	}
	run := func() report {
		t.Helper()
		admin.ok("POST", "/api/admin/copies/"+itoa(c.ID)+"/run", nil, 202)
		admin.waitJobs()
		var list []struct {
			ID         int64
			LastStatus string
			LastReport report
			NextRun    *time.Time
		}
		json.Unmarshal(admin.ok("GET", "/api/admin/copies", nil, 200), &list)
		if len(list) != 1 || list[0].NextRun == nil {
			t.Fatalf("list = %+v", list)
		}
		if list[0].LastStatus != "ok" {
			t.Fatalf("status %s: %+v", list[0].LastStatus, list[0].LastReport)
		}
		return list[0].LastReport
	}
	read := func(p string) string {
		b, _ := os.ReadFile(filepath.Join(backup, "copies", "Family", p))
		return string(b)
	}

	// First run copies everything, keeping dates.
	if r := run(); r.Copied != 2 || r.Updated+r.Removed != 0 {
		t.Fatalf("first run %+v", r)
	}
	if read("sub/b.txt") != "bbb" {
		t.Fatal("not copied")
	}
	if fi, _ := os.Stat(filepath.Join(backup, "copies", "Family", "a.txt")); fi.ModTime().Unix() != old.Unix() {
		t.Fatal("date not kept")
	}
	// Nothing changed: nothing copied.
	if r := run(); r.Copied+r.Updated+r.Removed != 0 || r.Same != 2 {
		t.Fatalf("second run %+v", r)
	}
	// A change, a new file and a deletion.
	writeFile(t, filepath.Join(media, "Family", "a.txt"), []byte("aaa v2"))
	writeFile(t, filepath.Join(media, "Family", "c.txt"), []byte("new"))
	os.RemoveAll(filepath.Join(media, "Family", "sub"))
	if r := run(); r.Copied != 1 || r.Updated != 1 || r.Removed != 1 {
		t.Fatalf("third run %+v", r)
	}
	if read("a.txt") != "aaa v2" || read("c.txt") != "new" {
		t.Fatal("changes not copied")
	}
	if _, err := os.Stat(filepath.Join(backup, "copies", "Family", "sub")); !os.IsNotExist(err) {
		t.Fatal("mirror kept a deleted folder")
	}
	// The old version and the removed folder are in the backup disk's trash.
	var trash []struct{ Disk, OriginalPath string }
	json.Unmarshal(admin.ok("GET", "/api/trash", nil, 200), &trash)
	got := map[string]bool{}
	for _, it := range trash {
		got[it.Disk+"/"+it.OriginalPath] = true
	}
	if !got["backup/copies/Family/a.txt"] || !got["backup/copies/Family/sub"] {
		t.Fatalf("trash = %+v", trash)
	}

	// An empty source never empties the copy.
	os.RemoveAll(filepath.Join(media, "Family"))
	os.MkdirAll(filepath.Join(media, "Family"), 0o755)
	if r := run(); r.Removed != 0 || !strings.Contains(r.Note, "empty") {
		t.Fatalf("empty source run %+v", r)
	}
	if read("c.txt") != "new" {
		t.Fatal("copy emptied")
	}

	// A missing source folder fails, and the run is reported.
	os.RemoveAll(filepath.Join(media, "Family"))
	admin.ok("POST", "/api/admin/copies/"+itoa(c.ID)+"/run", nil, 202)
	var list []struct {
		LastStatus string
		LastReport report
	}
	for i := 0; i < 250; i++ {
		json.Unmarshal(admin.ok("GET", "/api/admin/copies", nil, 200), &list)
		if list[0].LastStatus != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if list[0].LastStatus != "failed" {
		t.Fatalf("missing source: %+v", list[0])
	}

	// Edit, then delete; regular users can't see any of it.
	admin.ok("PATCH", "/api/admin/copies/"+itoa(c.ID), map[string]any{"enabled": false, "mode": "copy"}, 200)
	ana := e.client()
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-password", "role": "user"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	ana.ok("GET", "/api/admin/copies", nil, 403)
	admin.ok("DELETE", "/api/admin/copies/"+itoa(c.ID), nil, 200)
}
