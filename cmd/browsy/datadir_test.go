package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/GatoSerio/browsy/internal/db"
)

// The data folder and the database are private to Browsy's user, both when
// made now and when an older version left them readable by everyone; the
// umask is put back afterwards.
func TestDataDirPrivate(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)

	// New install.
	dir := filepath.Join(t.TempDir(), "data")
	dbPath := filepath.Join(dir, "browsy.db")
	err := withUmask(0o077, func() error {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		d, err := db.Open(dbPath)
		if err == nil {
			d.Close()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if now := syscall.Umask(0o022); now != 0o022 {
		t.Fatalf("umask left at %o", now)
	}
	if fi, _ := os.Stat(dbPath); fi.Mode().Perm() != 0o600 {
		t.Fatalf("new database mode %v", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("new data folder mode %v", fi.Mode().Perm())
	}

	// Left open by an older version.
	os.Chmod(dir, 0o755)
	os.Chmod(dbPath, 0o644)
	os.WriteFile(dbPath+"-wal", nil, 0o644)
	makePrivate(dir, dbPath)
	for p, want := range map[string]os.FileMode{dir: 0o700, dbPath: 0o600, dbPath + "-wal": 0o600} {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", p, fi.Mode().Perm(), want)
		}
	}
}
