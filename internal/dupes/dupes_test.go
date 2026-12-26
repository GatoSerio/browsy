package dupes

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/index"
)

type nopProgress struct{ files, bytes, doneBytes int64 }

func (p *nopProgress) SetTotals(f, b int64)   { p.files, p.bytes, p.doneBytes = f, b, 0 }
func (p *nopProgress) Add(b int64, done bool) { p.doneBytes += b }

func TestScan(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "disks")
	big := bytes.Repeat([]byte("abcdefgh"), 40000) // 320 KB: partial hash path
	bigOther := append([]byte(nil), big...)
	bigOther[160000] = 'X' // same size, same head and tail, different middle
	files := map[string][]byte{
		"media/Photos/a.jpg":         big,
		"media/Photos/copy of a.jpg": big,
		"backup/Photos/a.jpg":        big,
		"backup/Photos/b.jpg":        bigOther,
		"media/small/x.txt":          []byte("same small"),
		"backup/x.txt":               []byte("same small"),
		"media/unique.bin":           []byte("only one of these"),
		"media/empty1":               {},
		"media/empty2":               {},
	}
	for p, c := range files {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, c, 0o644)
	}
	d, err := db.Open(filepath.Join(base, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ix := index.New(d, root, false, time.Hour)
	ctx := context.Background()
	for _, disk := range []string{"media", "backup"} {
		if err := ix.ScanDisk(ctx, disk); err != nil {
			t.Fatal(err)
		}
	}
	f := &Finder{DB: d, Root: root}
	prog := &nopProgress{}
	hashed, errs, err := f.Scan(ctx, []string{"media", "backup"}, 1, prog)
	if err != nil || errs != 0 {
		t.Fatal(err, errs)
	}
	if hashed != 6 { // 4 big + 2 small; unique sizes and empty files are skipped
		t.Fatalf("hashed %d", hashed)
	}
	if prog.doneBytes != prog.bytes {
		t.Fatalf("progress %d/%d", prog.doneBytes, prog.bytes)
	}
	res, err := f.Groups(ctx, Query{Disks: []string{"media", "backup"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 2 || len(res.Groups[0].Copies) != 3 || res.Groups[0].Size != int64(len(big)) {
		t.Fatalf("groups: %+v", res)
	}
	if res.Wasted != int64(len(big))*2+10 {
		t.Fatalf("wasted %d", res.Wasted)
	}
	if len(res.Folders) != 0 {
		// each folder pair shares only one file here (needs >= 2)
		t.Fatalf("folders: %+v", res.Folders)
	}

	// Only one disk visible: the backup copies drop out, and the small pair too.
	res, _ = f.Groups(ctx, Query{Disks: []string{"media"}})
	if res.Total != 1 || len(res.Groups[0].Copies) != 2 {
		t.Fatalf("one disk: %+v", res)
	}

	// A second scan reads nothing new.
	hashed, _, _ = f.Scan(ctx, []string{"media", "backup"}, 1, prog)
	if hashed != 0 {
		t.Fatalf("rescan hashed %d", hashed)
	}

	// A changed file loses its hash and drops out of its group.
	p := filepath.Join(root, "media/Photos/copy of a.jpg")
	os.WriteFile(p, bigOther, 0o644)
	os.Chtimes(p, time.Now().Add(time.Hour), time.Now().Add(time.Hour))
	ix.RefreshDir(ctx, "media", "Photos")
	res, _ = f.Groups(ctx, Query{Disks: []string{"media", "backup"}})
	if len(res.Groups[0].Copies) != 2 {
		t.Fatalf("after change: %+v", res.Groups[0])
	}
	f.Scan(ctx, []string{"media", "backup"}, 1, prog)
	res, _ = f.Groups(ctx, Query{Disks: []string{"media", "backup"}})
	if res.Total != 3 { // a.jpg ×2, b.jpg + changed copy, x.txt ×2
		t.Fatalf("after rescan: %d groups", res.Total)
	}

	// Minimum size skips the small files.
	if _, err := d.Exec(`DELETE FROM hashes`); err != nil {
		t.Fatal(err)
	}
	hashed, _, _ = f.Scan(ctx, []string{"media", "backup"}, 1000, prog)
	if hashed != 4 {
		t.Fatalf("min size: hashed %d", hashed)
	}
}
