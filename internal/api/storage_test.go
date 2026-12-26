package api

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestDiskCategories(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	backup := filepath.Join(e.disks, "backup")
	put := func(p string, n int) { writeFile(t, filepath.Join(backup, p), make([]byte, n)) }
	put("Films/a.mkv", 1000)
	put("Photos/b.JPG", 200)
	put("Music/c.flac", 300)
	put("Docs/d.pdf", 40)
	put("Docs/e.docx", 50)
	put("Docs/f.txt", 10)
	put("zips/g.zip", 70)
	put("misc/h.bin", 5)
	// Backups: by folder name, bundle, extension, and a scheduled copy's
	// destination. A video in there is a backup, counted once.
	put("Old Laptop/Backups/film.mp4", 2000)
	put("TIME MACHINE/x.dat", 100)
	put("Mac.sparsebundle/bands/0", 400)
	put("db/site.bak", 30)
	put("db/disk.vbk", 60)
	put("copies/Family/photo.jpg", 500)
	put("backupish/not-a-backup.jpg", 7) // only whole folder names count

	srv := srvOf(e)
	if err := srv.Index.ScanDisk(context.Background(), "backup"); err != nil {
		t.Fatal(err)
	}
	get := func() (map[string][2]int64, int64, []string) {
		var c struct {
			Size       int64
			Indexed    bool
			Categories []struct {
				Name        string
				Size, Files int64
			}
		}
		json.Unmarshal(admin.ok("GET", "/api/disks/backup/categories", nil, 200), &c)
		m := map[string][2]int64{}
		var order []string
		for _, k := range c.Categories {
			m[k.Name] = [2]int64{k.Size, k.Files}
			order = append(order, k.Name)
		}
		if !c.Indexed {
			t.Fatal("not indexed")
		}
		return m, c.Size, order
	}
	m, total, order := get()
	if len(order) != 7 || order[0] != "videos" || order[5] != "backups" || order[6] != "other" {
		t.Fatalf("order %v", order)
	}
	want := map[string][2]int64{
		"videos": {1000, 1}, "photos": {200 + 500 + 7, 3}, "music": {300, 1}, "documents": {100, 3},
		"archives": {70, 1}, "backups": {2000 + 100 + 400 + 30 + 60, 5}, "other": {5, 1},
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %v", k, m[k], v)
		}
	}
	if total != 4772 {
		t.Errorf("total %d", total)
	}

	// A scheduled copy into copies/Family makes those files backups.
	admin.ok("POST", "/api/admin/copies", map[string]any{"name": "f", "srcDisk": "media", "srcPath": "", "dstDisk": "backup", "dstPath": "copies/Family"}, 200)
	m, _, _ = get()
	if m["photos"] != [2]int64{207, 2} || m["backups"] != [2]int64{3090, 6} {
		t.Fatalf("with a copy: %v", m)
	}

	// People who can't read the whole disk get nothing.
	ana := e.client()
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-password", "role": "user"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	if code, _ := ana.do("GET", "/api/disks/backup/categories", nil); code == 200 {
		t.Fatal("a user without access saw the disk's categories")
	}
}
