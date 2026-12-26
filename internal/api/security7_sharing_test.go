package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Restoring a trashed folder whose name is taken again, into a folder the
// person can only read, found every "name (n)" closed to them and looked
// for a free one forever. It now gives up with 409.
func TestSec7RestoreNoFreeName(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	os.MkdirAll(filepath.Join(media, "fam", "drop"), 0o755)
	writeFile(t, filepath.Join(media, "fam", "drop", "f.txt"), []byte("x"))
	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-long-pw"}, 200), &kid)
	grantTo(admin, kid.ID, "media", "fam", "read")
	grantTo(admin, kid.ID, "media", "fam/drop", "write")
	admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "fam", "names": []string{"drop"}}, 200)
	admin.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "fam", "name": "drop"}, 200)
	kc := loginAs(e, "kid")
	var items []struct{ ID string }
	json.Unmarshal(kc.ok("GET", "/api/trash", nil, 200), &items)
	if len(items) != 1 {
		t.Fatalf("kid sees %d trash items", len(items))
	}
	done := make(chan int, 1)
	go func() {
		c, _ := kc.do("POST", "/api/trash/restore", map[string]any{"ids": []string{items[0].ID}})
		done <- c
	}()
	select {
	case c := <-done:
		if c != 409 {
			t.Fatalf("restore: %d", c)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("restore never returned")
	}
	if _, err := os.Stat(filepath.Join(media, "fam", "drop (1)")); err == nil {
		t.Fatal("restored into a folder kid can only read")
	}
}
