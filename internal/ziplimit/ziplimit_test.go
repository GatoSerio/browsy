package ziplimit

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func makeZip(t *testing.T, n int, comment string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < n; i++ {
		w, err := zw.Create(fmt.Sprint(i))
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("x"))
	}
	zw.SetComment(comment)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var small = Limit{Entries: 100, DirBytes: 1 << 20}

func TestWithinLimit(t *testing.T) {
	for _, n := range []int{0, 1, 100} {
		b := makeZip(t, n, "a comment")
		zr, err := small.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatalf("%d entries: %v", n, err)
		}
		if len(zr.File) != n {
			t.Fatalf("%d entries read as %d", n, len(zr.File))
		}
	}
}

func TestTooMany(t *testing.T) {
	b := makeZip(t, 101, "")
	if _, err := small.NewReader(bytes.NewReader(b), int64(len(b))); !errors.Is(err, ErrTooMany) {
		t.Fatalf("err %v", err)
	}
	// The same with data before the zip (a self-extracting archive).
	b = append(bytes.Repeat([]byte("MZ"), 5000), b...)
	if _, err := small.NewReader(bytes.NewReader(b), int64(len(b))); !errors.Is(err, ErrTooMany) {
		t.Fatalf("prefixed: err %v", err)
	}
}

// archive/zip reads headers until one is not valid and compares only the
// low 16 bits of the count, so the count in the directory end can lie.
func TestLyingCount(t *testing.T) {
	lim := Limit{Entries: 200, DirBytes: 1 << 30}
	// A plain directory end that says 101 entries, then 65536 more
	// headers spliced in before it.
	c := makeZip(t, 101, "")
	cend := bytes.LastIndex(c, []byte("PK\x05\x06"))
	cdir := binary.LittleEndian.Uint32(c[cend+16:])
	var extra bytes.Buffer
	hdr := c[cdir : cdir+46+1] // the first header (name "0")
	for i := 0; i < 65536; i++ {
		extra.Write(hdr)
	}
	d := append([]byte{}, c[:cend]...)
	d = append(d, extra.Bytes()...)
	d = append(d, c[cend:]...)
	if zr, err := zip.NewReader(bytes.NewReader(d), int64(len(d))); err != nil || len(zr.File) != 101+65536 {
		t.Fatalf("crafted zip not read as expected: %v", err)
	}
	if _, err := lim.NewReader(bytes.NewReader(d), int64(len(d))); !errors.Is(err, ErrTooMany) {
		t.Fatalf("err %v", err)
	}
}

func TestDirBytes(t *testing.T) {
	b := makeZip(t, 50, "")
	lim := Limit{Entries: 1000, DirBytes: 40 * 47}
	if _, err := lim.NewReader(bytes.NewReader(b), int64(len(b))); !errors.Is(err, ErrTooMany) {
		t.Fatalf("err %v", err)
	}
}

func TestNotZip(t *testing.T) {
	b := []byte("not a zip at all")
	if _, err := NewReader(bytes.NewReader(b), int64(len(b))); err == nil || errors.Is(err, ErrTooMany) {
		t.Fatalf("err %v", err)
	}
}

func TestOpenReader(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(p, makeZip(t, 3, ""), 0o600)
	rc, err := OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if len(rc.File) != 3 {
		t.Fatalf("%d files", len(rc.File))
	}
}

// A million entries used ~330 MB in zip.NewReader.
func TestMillionEntriesCheap(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < 1000000; i++ {
		zw.CreateRaw(&zip.FileHeader{Name: fmt.Sprint(i), Method: zip.Store})
	}
	zw.Close()
	b := buf.Bytes()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := NewReader(bytes.NewReader(b), int64(len(b)))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooMany) {
		t.Fatalf("err %v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 16<<20 {
		t.Fatalf("allocated %d MB", n>>20)
	}
}
