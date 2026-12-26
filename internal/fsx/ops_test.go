package fsx

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUniqueName(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "a.txt"), "")
	write(t, filepath.Join(d, "a (1).txt"), "")
	write(t, filepath.Join(d, ".env"), "")
	cases := map[string]string{"a.txt": "a (2).txt", "b.txt": "b.txt", ".env": ".env (1)"}
	for in, want := range cases {
		if got := UniqueName(d, in); got != want {
			t.Errorf("UniqueName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsInternal(t *testing.T) {
	for p, want := range map[string]bool{
		".browsy-trash":        true,
		"/.browsy-trash/x":     true,
		"a/../.browsy-tmp/y":   true,
		"photos/.browsy-trash": false,
		"photos":               false,
		"":                     false,
	} {
		if got := IsInternal(p); got != want {
			t.Errorf("IsInternal(%q) = %v", p, got)
		}
	}
}

func TestCopyTree(t *testing.T) {
	d := t.TempDir()
	src := filepath.Join(d, "src")
	write(t, filepath.Join(src, "a.txt"), "hello")
	write(t, filepath.Join(src, "sub", "b.txt"), "world!")

	var bytes, files int64
	err := CopyTree(context.Background(), src, filepath.Join(d, "dst"), false, true, func(n int64, done bool) {
		bytes += n
		if done {
			files++
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if bytes != 11 || files != 2 {
		t.Errorf("progress: %d bytes, %d files", bytes, files)
	}
	got, _ := os.ReadFile(filepath.Join(d, "dst", "sub", "b.txt"))
	if string(got) != "world!" {
		t.Errorf("copied content %q", got)
	}
	if err := CopyTree(context.Background(), src, filepath.Join(src, "sub", "inner"), false, false, nil); err == nil {
		t.Error("copy into itself allowed")
	}
	fc, fb, _ := Totals(context.Background(), src)
	if fc != 2 || fb != 11 {
		t.Errorf("Totals = %d files, %d bytes", fc, fb)
	}
}
