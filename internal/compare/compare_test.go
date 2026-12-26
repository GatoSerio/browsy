package compare

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/index"
)

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	w := func(n, c string) *os.File {
		p := filepath.Join(dir, n)
		os.WriteFile(p, []byte(c), 0o644)
		f, _ := os.Open(p)
		t.Cleanup(func() { f.Close() })
		return f
	}
	r, _ := Files(context.Background(), w("a", "hello world"), w("b", "hello world"), "", "")
	if !r.Same || r.FirstDiff != -1 || !r.A.IsText {
		t.Fatalf("same: %+v", r)
	}
	r, _ = Files(context.Background(), w("c", "hello world"), w("d", "hello there"), "", "")
	if r.Same || r.FirstDiff != 6 {
		t.Fatalf("diff: %+v", r)
	}
	r, _ = Files(context.Background(), w("e", "hello"), w("f", "hello world"), "", "")
	if r.Same || r.FirstDiff != 5 {
		t.Fatalf("prefix: %+v", r)
	}
	r, _ = Files(context.Background(), w("g", "bin\x00ary"), w("h", "x"), "", "")
	if r.A.IsText || !r.B.IsText {
		t.Fatalf("text detection: %+v", r)
	}
}

func TestDirs(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "disks")
	old := time.Now().Add(-48 * time.Hour)
	mk := func(p, c string, mt time.Time) {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(c), 0o644)
		os.Chtimes(full, mt, mt)
	}
	mk("media/Photos/same.jpg", "same", old)
	mk("backup/Photos/same.jpg", "same", old.Add(time.Second)) // FAT rounding
	mk("media/Photos/edited.jpg", "edited version", time.Now())
	mk("backup/Photos/edited.jpg", "original", old)
	mk("media/Photos/new/1.jpg", "1", old)
	mk("media/Photos/new/2.jpg", "22", old)
	mk("backup/Photos/gone.jpg", "x", old)
	mk("media/Photos/touched.jpg", "abc", time.Now())
	mk("backup/Photos/touched.jpg", "abc", old)

	d, err := db.Open(filepath.Join(base, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ix := index.New(d, root, false, time.Hour)
	for _, disk := range []string{"media", "backup"} {
		ix.ScanDisk(context.Background(), disk)
	}
	none := func(string, string) string { return "" }
	r, err := Dirs(context.Background(), d, Side{"media", "Photos"}, Side{"backup", "Photos"}, none)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.OnlyA) != 1 || r.OnlyA[0].Path != "new" || r.OnlyA[0].Files != 2 || r.OnlyA[0].Size != 3 {
		t.Fatalf("onlyA: %+v", r.OnlyA)
	}
	if len(r.OnlyB) != 1 || r.OnlyB[0].Path != "gone.jpg" {
		t.Fatalf("onlyB: %+v", r.OnlyB)
	}
	if len(r.Changed) != 2 || r.Changed[0].Path != "edited.jpg" || r.Changed[0].Newer != "a" || r.Changed[1].Reason != "same size, different date" {
		t.Fatalf("changed: %+v", r.Changed)
	}
	if r.Same != 1 || r.Unverified != 1 {
		t.Fatalf("same: %+v", r)
	}
	// With equal hashes the touched file counts as verified-same.
	hashes := func(disk, p string) string {
		if filepath.Base(p) == "touched.jpg" {
			return "h1"
		}
		return ""
	}
	r, _ = Dirs(context.Background(), d, Side{"media", "Photos"}, Side{"backup", "Photos"}, hashes)
	if r.Same != 2 || r.Verified != 1 || len(r.Changed) != 1 {
		t.Fatalf("verified: %+v", r)
	}
	pairs, _ := SameSizePairs(context.Background(), d, Side{"media", "Photos"}, Side{"backup", "Photos"})
	if len(pairs) != 2 { // same.jpg and touched.jpg
		t.Fatalf("pairs: %+v", pairs)
	}
}
