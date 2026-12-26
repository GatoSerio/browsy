package thumbs

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A comic listing a million entries used ~330 MB just to open.
func TestCoverManyEntries(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.cbz")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for i := 0; i < 1000000; i++ {
		zw.CreateRaw(&zip.FileHeader{Name: fmt.Sprint(i, ".jpg"), Method: zip.Store})
	}
	zw.Close()
	f.Close()
	var err error
	n := allocated(func() { _, err = coverFile(p, "a.cbz", dir) })
	t.Logf("allocated %d MB, err %v", n>>20, err)
	if err == nil {
		t.Fatal("no error")
	}
	if n > 64<<20 {
		t.Fatalf("allocated %d MB", n>>20)
	}
}

// Deeply nested XML in a book's package file.
func TestCoverDeepXML(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.epub")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("META-INF/container.xml")
	w.Write([]byte(`<container><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`))
	w, _ = zw.Create("c.opf")
	w.Write([]byte("<package>" + strings.Repeat("<a>", (4<<20)/3-10)))
	zw.Close()
	f.Close()
	n := allocated(func() { coverFile(p, "a.epub", dir) })
	t.Logf("allocated %d MB", n>>20)
	if n > 64<<20 {
		t.Fatalf("allocated %d MB", n>>20)
	}
}
