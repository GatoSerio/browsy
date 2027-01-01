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

// Go 1.27 changed which directory size announces a zip64 end: 0xffff before,
// 0xffffffff since. A zip that says 0xffff has two directories, one for each,
// and the limit has to hold for the one archive/zip reads.
func TestTwoDirectories(t *testing.T) {
	hdr := make([]byte, 46+1)
	binary.LittleEndian.PutUint32(hdr, dirHeaderSig)
	hdr[28] = 1 // a name of one byte
	hdr[46] = 'a'
	const many = 1<<16 + 101
	crowd := bytes.Repeat(hdr, many)

	// build puts a crowded directory at 0, and an empty one at its end. One is
	// named by the zip64 end, the other by the plain one.
	build := func(crowdIn64 bool) []byte {
		b := append([]byte{}, crowd...)
		at64 := uint64(len(b))
		end64 := make([]byte, end64Len)
		binary.LittleEndian.PutUint32(end64, end64Sig)
		binary.LittleEndian.PutUint64(end64[4:], end64Len-12)
		loc := make([]byte, end64LocLen)
		binary.LittleEndian.PutUint32(loc, end64LocSig)
		binary.LittleEndian.PutUint64(loc[8:], at64)
		binary.LittleEndian.PutUint32(loc[16:], 1)
		end := make([]byte, endLen)
		binary.LittleEndian.PutUint32(end, endSig)
		binary.LittleEndian.PutUint32(end[12:], 0xffff)
		if crowdIn64 {
			binary.LittleEndian.PutUint64(end64[24:], many)
			binary.LittleEndian.PutUint64(end64[32:], 101)
			binary.LittleEndian.PutUint64(end64[40:], at64)
			binary.LittleEndian.PutUint32(end[16:], uint32(at64))
		} else {
			binary.LittleEndian.PutUint64(end64[48:], at64)
			binary.LittleEndian.PutUint16(end[8:], 101)
			binary.LittleEndian.PutUint16(end[10:], 101)
		}
		return bytes.Join([][]byte{b, end64, loc, end}, nil)
	}
	read := 0
	for _, crowdIn64 := range []bool{false, true} {
		b := build(crowdIn64)
		if zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b))); err == nil && len(zr.File) == many {
			read++
		}
		if _, err := small.NewReader(bytes.NewReader(b), int64(len(b))); !errors.Is(err, ErrTooMany) {
			t.Errorf("crowd in zip64 %v: err %v", crowdIn64, err)
		}
	}
	if read != 1 {
		t.Errorf("archive/zip read the crowd in %d of the two, want 1", read)
	}
}
