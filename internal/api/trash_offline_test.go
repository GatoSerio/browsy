package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Items in the trash of a disk that is not there (unmounted) are not
// listed, don't stop emptying the trash, and come back with the disk.
func TestTrashOfflineDisk(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "a.txt"), []byte("a"))
	writeFile(t, filepath.Join(e.disks, "backup", "b.txt"), []byte("b"))
	admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "", "names": []string{"a.txt"}}, 200)
	admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "backup", "dir": "", "names": []string{"b.txt"}}, 200)

	list := func() []string {
		var trash []struct{ Disk string }
		json.Unmarshal(admin.ok("GET", "/api/trash", nil, 200), &trash)
		var out []string
		for _, it := range trash {
			out = append(out, it.Disk)
		}
		return out
	}
	if got := list(); len(got) != 2 {
		t.Fatalf("trash = %v", got)
	}

	// The backup disk goes away.
	backup := filepath.Join(e.disks, "backup")
	if err := os.Rename(backup, backup+".away"); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 1 || got[0] != "media" {
		t.Fatalf("trash with backup away = %v", got)
	}
	admin.ok("POST", "/api/trash/purge", map[string]any{"all": true}, 202)
	admin.waitJobs()
	if got := list(); len(got) != 0 {
		t.Fatalf("trash after emptying = %v", got)
	}

	// It comes back, and so does its trash.
	if err := os.Rename(backup+".away", backup); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 1 || got[0] != "backup" {
		t.Fatalf("trash with backup back = %v", got)
	}
}
