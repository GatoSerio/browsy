package fsx

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStoredName(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "Finance"), 0o755)
	os.Mkdir(filepath.Join(dir, "photos"), 0o755)
	os.Mkdir(filepath.Join(dir, "Photos"), 0o755) // only possible on case-sensitive disks
	for in, want := range map[string]string{
		"FINANCE": "Finance", // case differs: the stored name
		"Finance": "Finance",
		"photos":  "photos", // an exact match wins
		"Photos":  "Photos",
		"new.txt": "new.txt", // not there: as typed
	} {
		if got := storedName(dir, in); got != want {
			t.Errorf("storedName(%q) = %q, want %q", in, got, want)
		}
	}
	if !IsInternal(".BROWSY-TRASH/x") || ValidName(".Browsy-Trash") == nil {
		t.Error("internal names must match in any case")
	}
}

func TestCopyIgnoresPlantedPartFile(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "browsy.db")
	os.WriteFile(victim, []byte("precious"), 0o644)
	src := filepath.Join(dir, "src")
	os.Mkdir(src, 0o755)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("new"), 0o644)
	dst := filepath.Join(dir, "dst")
	os.Mkdir(dst, 0o755)
	// A link where the copy keeps its partial file.
	os.Symlink(victim, filepath.Join(dst, ".browsy-part-a.txt"))
	if err := CopyTree(context.Background(), filepath.Join(src, "a.txt"), filepath.Join(dst, "a.txt"), false, false, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "precious" {
		t.Fatalf("the copy wrote through the link: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "a.txt")); string(b) != "new" {
		t.Fatalf("copy = %q", b)
	}
}

func TestFixInternal(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()
	os.Symlink(elsewhere, filepath.Join(root, TmpDir))
	os.Mkdir(filepath.Join(root, TrashDir), 0o700)
	FixInternal(root)
	if _, err := os.Lstat(filepath.Join(root, TmpDir)); err == nil {
		t.Fatal("linked temporary folder kept")
	}
	if fi, err := os.Stat(filepath.Join(root, TrashDir)); err != nil || !fi.IsDir() {
		t.Fatal("real trash folder removed")
	}
	if _, err := os.Stat(elsewhere); err != nil {
		t.Fatal("removed what the link pointed to")
	}
}
