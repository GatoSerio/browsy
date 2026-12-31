package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Someone who closes the browser while things go to the trash: each is where
// it was, or in the list of the trash.
func TestTrashCutShort(t *testing.T) {
	e := newEnv(t)
	c := e.client()
	c.ok("POST", "/api/setup", map[string]string{"username": "rita", "password": "a-long-password"}, 200)
	s, root := srvOf(e), filepath.Join(e.disks, "media")
	file := filepath.Join(root, "cut.txt")
	writeAt(t, file, []byte("x"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.moveToTrash(ctx, 1, "media", root, "", "cut.txt"); err == nil {
		t.Fatal("moved")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	// Not written down: it goes back.
	if _, err := s.DB.Exec(`CREATE TRIGGER no_trash BEFORE INSERT ON trash BEGIN SELECT raise(FAIL, 'full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.moveToTrash(context.Background(), 1, "media", root, "", "cut.txt"); err == nil {
		t.Fatal("moved")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}
