package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func setup(t *testing.T) (root, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "disk")
	outside = filepath.Join(base, "secret")
	for _, d := range []string{root, outside, filepath.Join(root, "photos")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "passwd"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink inside the disk that points outside of it.
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	// Symlink that stays inside the disk.
	if err := os.Symlink(filepath.Join(root, "photos"), filepath.Join(root, "pics")); err != nil {
		t.Fatal(err)
	}
	return root, outside
}

func TestResolve(t *testing.T) {
	root, _ := setup(t)
	realRoot, _ := filepath.EvalSymlinks(root)

	ok := map[string]string{
		"":                    realRoot,
		"/":                   realRoot,
		"photos":              filepath.Join(realRoot, "photos"),
		"/photos/../photos/":  filepath.Join(realRoot, "photos"),
		"../../photos":        filepath.Join(realRoot, "photos"), // clamped at root
		"photos/new/file.jpg": filepath.Join(realRoot, "photos/new/file.jpg"),
		"pics/a.jpg":          filepath.Join(realRoot, "photos/a.jpg"),
	}
	for in, want := range ok {
		got, err := Resolve(root, in)
		if err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	bad := []string{
		"escape",
		"escape/passwd",
		"escape/new-file",
		"photos/../escape/passwd",
		"photos\x00/x",
	}
	for _, in := range bad {
		if got, err := Resolve(root, in); err == nil {
			t.Errorf("Resolve(%q) = %q; want error", in, got)
		}
	}
}
