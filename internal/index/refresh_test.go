package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
)

func seenOf(t *testing.T, ix *Indexer, disk, p string) (n int64) {
	t.Helper()
	if err := ix.db.QueryRow(`SELECT seen FROM files WHERE disk = ? AND path = ?`, disk, p).Scan(&n); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return n
}

// Refreshing a folder writes only what is different.
func TestRefreshWritesOnlyChanges(t *testing.T) {
	ix, root := setup(t)
	ctx := context.Background()
	if err := ix.ScanDisk(ctx, "media"); err != nil {
		t.Fatal(err)
	}
	ver, notes, pdf := ix.Version("media"), seenOf(t, ix, "media", "Docs/notes.txt"), seenOf(t, ix, "media", "Docs/Relatório anual.pdf")
	if changed, err := ix.Refresh(ctx, "media", "Docs"); err != nil || changed {
		t.Fatalf("unchanged folder: changed=%v err=%v", changed, err)
	}
	if ix.Version("media") != ver {
		t.Fatal("an unchanged folder counted as an index change")
	}
	os.WriteFile(filepath.Join(root, "media/Docs/notes.txt"), []byte("hello again"), 0o644)
	if changed, err := ix.Refresh(ctx, "media", "Docs"); err != nil || !changed {
		t.Fatalf("changed folder: changed=%v err=%v", changed, err)
	}
	if seenOf(t, ix, "media", "Docs/notes.txt") == notes || seenOf(t, ix, "media", "Docs/Relatório anual.pdf") != pdf {
		t.Fatal("only the changed file should have been written")
	}
	os.Remove(filepath.Join(root, "media/Docs/notes.txt"))
	if changed, _ := ix.Refresh(ctx, "media", "Docs"); !changed {
		t.Fatal("a deleted file is a change")
	}
	// While a scan runs, every row is marked: its clean-up must not drop
	// entries it passed before they were moved there.
	ix.scanning["media"] = true
	ix.RefreshDir(ctx, "media", "Docs")
	delete(ix.scanning, "media")
	if seenOf(t, ix, "media", "Docs/Relatório anual.pdf") == pdf {
		t.Fatal("rows not marked as seen during a scan")
	}
}

// A folder moved while a scan runs keeps its contents in the index.
func TestMovedDuringScanKeepsContents(t *testing.T) {
	ix, root := setup(t)
	ctx := context.Background()
	ix.ScanDisk(ctx, "media")
	gen := time.Now().UnixNano() // a scan starts here, and passes Archive/ first
	os.Mkdir(filepath.Join(root, "media/Archive"), 0o755)
	os.Rename(filepath.Join(root, "media/Photos"), filepath.Join(root, "media/Archive/Photos"))
	if err := ix.Moved(ctx, "media", "Photos", "media", "Archive/Photos"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"Archive/Photos", "Archive/Photos/Holidays 2023/Café.jpg"} {
		if seenOf(t, ix, "media", p) < gen {
			t.Errorf("%s would be dropped at the end of the scan", p)
		}
	}
}

func TestFolderTotalsAddUp(t *testing.T) {
	ix, _ := setup(t)
	ctx := context.Background()
	ix.ScanDisk(ctx, "media")
	m, err := ix.computeTotals(ctx, "media")
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]Agg{
		"":                     {Size: 11, Files: 4, Dirs: 3},
		"Photos":               {Size: 3, Files: 2, Dirs: 1},
		"Photos/Holidays 2023": {Size: 3, Files: 2},
		"Docs":                 {Size: 8, Files: 2},
	} {
		if m[p] != want {
			t.Errorf("%q = %+v, want %+v", p, m[p], want)
		}
	}
}

// Changes made outside Browsy are reported, with the folder they are in.
func TestOutsideChangesAreReported(t *testing.T) {
	ix, root := setup(t)
	got := make(chan string, 64)
	ix.OnChange = func(disk, dir string) { got <- disk + ":" + dir }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { ix.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for i := 0; !ix.Scanned("media") || !ix.Scanned("backup"); i++ {
		if i > 100 {
			t.Fatal("not scanned")
		}
		time.Sleep(50 * time.Millisecond)
	}
	expect := func(want string) {
		t.Helper()
		for deadline := time.After(8 * time.Second); ; {
			select {
			case g := <-got:
				if g == want {
					return
				}
			case <-deadline:
				t.Fatalf("no change reported for %s", want)
			}
		}
	}
	os.WriteFile(filepath.Join(root, "media/Docs/new.txt"), []byte("x"), 0o644)
	expect("media:Docs")
	// A folder renamed through Browsy, which tells the index itself, is
	// still watched, and so is what is in it.
	os.Rename(filepath.Join(root, "media/Photos"), filepath.Join(root, "media/Pictures"))
	if err := ix.Moved(ctx, "media", "Photos", "media", "Pictures"); err != nil {
		t.Fatal(err)
	}
	for i := 0; !ix.w.watching(filepath.Join(root, "media/Pictures/Holidays 2023")); i++ {
		if i > 100 {
			t.Fatal("a renamed folder isn't watched")
		}
		time.Sleep(50 * time.Millisecond)
	}
	os.WriteFile(filepath.Join(root, "media/Pictures/Holidays 2023/late.txt"), []byte("x"), 0o644)
	expect("media:Pictures/Holidays 2023")
	watched := ix.w.count()
	os.Remove(filepath.Join(root, "media/Docs/new.txt"))
	expect("media:Docs")
	if ix.w.count() != watched {
		t.Fatal("deleting a file changed the watched folders")
	}
	os.RemoveAll(filepath.Join(root, "media/Pictures"))
	expect("media:")
	if ix.w.watching(filepath.Join(root, "media/Pictures/Holidays 2023")) {
		t.Fatal("a deleted folder is still watched")
	}
}

func bigIndex(b *testing.B, dirs, files int) *Indexer {
	base := b.TempDir()
	for d := range dirs {
		dir := filepath.Join(base, "disks/media/a/b/c", fmt.Sprintf("d%03d", d))
		os.MkdirAll(dir, 0o755)
		for f := range files {
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("IMG_%05d.jpg", f)), []byte("x"), 0o644)
		}
	}
	d, err := db.Open(filepath.Join(base, "t.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { d.Close() })
	ix := New(d, filepath.Join(base, "disks"), false, time.Hour)
	if err := ix.ScanDisk(context.Background(), "media"); err != nil {
		b.Fatal(err)
	}
	return ix
}

func BenchmarkRefreshUnchanged(b *testing.B) {
	ix := bigIndex(b, 1, 5000)
	for b.Loop() {
		ix.RefreshDir(context.Background(), "media", "a/b/c/d000")
	}
}

func BenchmarkTotals(b *testing.B) {
	ix := bigIndex(b, 100, 200)
	for b.Loop() {
		ix.computeTotals(context.Background(), "media")
	}
}

// A file moved into a folder while it is read stays in the index, with its ID:
// sync clients would otherwise take it for deleted, and get it again.
func TestRefreshWhileFilesArrive(t *testing.T) {
	ix, root := setup(t)
	ctx := context.Background()
	const n = 300
	at := func(p string) string { return filepath.Join(root, "media", p) }
	os.MkdirAll(at("From"), 0o755)
	os.MkdirAll(at("To"), 0o755)
	for i := range n {
		os.WriteFile(at(fmt.Sprintf("From/%d.txt", i)), []byte(fmt.Sprint(i)), 0o644)
	}
	if err := ix.ScanDisk(ctx, "media"); err != nil {
		t.Fatal(err)
	}
	ids := func(dir string) map[string]int64 {
		rows, err := ix.db.Query(`SELECT name, id FROM files WHERE disk = 'media' AND parent = ?`, dir)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]int64{}
		for rows.Next() {
			var name string
			var id int64
			if err := rows.Scan(&name, &id); err != nil {
				t.Fatal(err)
			}
			out[name] = id
		}
		return out
	}
	before := ids("From")
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					ix.RefreshDir(ctx, "media", "To")
				}
			}
		})
	}
	for i := range n {
		from, to := fmt.Sprintf("From/%d.txt", i), fmt.Sprintf("To/%d.txt", i)
		if err := os.Rename(at(from), at(to)); err != nil {
			t.Fatal(err)
		}
		if err := ix.Moved(ctx, "media", from, "media", to); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	readers.Wait()
	after := ids("To")
	lost := 0
	for name, id := range before {
		if after[name] != id {
			lost++
		}
	}
	if lost > 0 {
		t.Fatalf("%d of %d moved files lost their ID or their place in the index", lost, n)
	}
}

// A file put back while its folder is being read stays in the index.
func TestRefreshOfAFilePutBack(t *testing.T) {
	ix, root := setup(t)
	ctx := context.Background()
	if err := ix.ScanDisk(ctx, "media"); err != nil {
		t.Fatal(err)
	}
	file, away := filepath.Join(root, "media/Docs/notes.txt"), filepath.Join(root, "notes.txt")
	for i := range 300 {
		if err := os.Rename(file, away); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Go(func() { ix.RefreshDir(ctx, "media", "Docs") })
		time.Sleep(time.Duration(i%30) * 20 * time.Microsecond)
		if err := os.Rename(away, file); err != nil {
			t.Fatal(err)
		}
		ix.RefreshDir(ctx, "media", "Docs")
		wg.Wait()
		seenOf(t, ix, "media", "Docs/notes.txt")
	}
}
