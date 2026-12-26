package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
)

func TestDetectAndClean(t *testing.T) {
	for name, want := range map[string]string{
		"a.zip": "zip", "a.ZIP": "zip", "a.tar": "tar", "a.tar.gz": "tar.gz", "a.tgz": "tar.gz",
		"a.tar.bz2": "tar.bz2", "a.txz": "tar.xz", "a.tar.zst": "tar.zst", "notes.txt.gz": "gz", "x.xz": "xz",
	} {
		if f, ok := Detect(name); !ok || f.Name != want {
			t.Errorf("Detect(%q) = %+v, want %s", name, f, want)
		}
	}
	for _, name := range []string{"a.txt", "a.rar", ".gz", "a.7z"} {
		if _, ok := Detect(name); ok {
			t.Errorf("Detect(%q) should fail", name)
		}
	}
	for in, want := range map[string]string{
		"a/b.txt": "a/b.txt", "/etc/passwd": "etc/passwd", "a\\b.txt": "a/b.txt", "./a/./b": "a/b",
		"../x": "", "a/../../x": "", "..": "", "": "", ".browsy-trash/x": "", "a/.browsy-tmp": "",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func makeTree(t *testing.T) string {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "docs", "empty"), 0o755)
	os.WriteFile(filepath.Join(dir, "docs", "a.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(dir, "docs", "b.jpg"), bytes.Repeat([]byte{1}, 1000), 0o644)
	os.Symlink("/etc/passwd", filepath.Join(dir, "docs", "link"))
	return dir
}

func TestCreateListExtract(t *testing.T) {
	ctx := context.Background()
	src := makeTree(t)
	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "docs"+CreateFormats[format])
			f, _ := os.Create(out)
			if err := Create(ctx, f, format, []string{filepath.Join(src, "docs")}, []string{"docs"}, nil); err != nil {
				t.Fatal(err)
			}
			f.Close()

			list, truncated, err := List(ctx, out, 100)
			if err != nil || truncated {
				t.Fatal(err, truncated)
			}
			var names []string
			for _, e := range list {
				names = append(names, e.Name)
			}
			if got := strings.Join(names, ","); got != "docs,docs/a.txt,docs/b.jpg,docs/empty" {
				t.Fatalf("entries = %s (the symlink must be left out)", got)
			}

			rc, e, err := Open(ctx, out, "docs/a.txt")
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			rc.Close()
			if string(b) != "hello" || e.Size != 5 {
				t.Fatalf("open = %q %+v", b, e)
			}
			if _, _, err := Open(ctx, out, "docs/nope"); err != ErrNotFound {
				t.Fatalf("missing entry: %v", err)
			}

			dest := t.TempDir()
			n, err := Extract(ctx, out, dest, nil, Limits{MaxBytes: 1 << 20, MaxFiles: 10}, nil)
			if err != nil || n != 2 {
				t.Fatal(n, err)
			}
			if b, _ := os.ReadFile(filepath.Join(dest, "docs", "a.txt")); string(b) != "hello" {
				t.Fatalf("extracted %q", b)
			}
			if fi, err := os.Stat(filepath.Join(dest, "docs", "empty")); err != nil || !fi.IsDir() {
				t.Fatal("empty folder not extracted")
			}

			// Only some entries.
			dest = t.TempDir()
			if n, err := Extract(ctx, out, dest, []string{"docs/b.jpg"}, Limits{MaxBytes: NoLimit}, nil); err != nil || n != 1 {
				t.Fatal(n, err)
			}
			if _, err := os.Stat(filepath.Join(dest, "docs", "a.txt")); err == nil {
				t.Fatal("extracted an entry that wasn't asked for")
			}

			// Limits.
			if _, err := Extract(ctx, out, t.TempDir(), nil, Limits{MaxBytes: 100}, nil); err != ErrTooBig {
				t.Fatalf("size limit: %v", err)
			}
			if _, err := Extract(ctx, out, t.TempDir(), nil, Limits{MaxBytes: NoLimit, MaxFiles: 1}, nil); err != ErrTooMany {
				t.Fatalf("file limit: %v", err)
			}
		})
	}
}

// Archives made to escape the destination or plant links get nothing out.
func TestHostileArchives(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	zp := filepath.Join(dir, "evil.zip")
	zf, _ := os.Create(zp)
	zw := zip.NewWriter(zf)
	for _, n := range []string{"../escape.txt", "/abs.txt", "ok/../../up.txt", ".browsy-trash/x", "good.txt"} {
		w, _ := zw.Create(n)
		w.Write([]byte("x"))
	}
	link := &zip.FileHeader{Name: "link"}
	link.SetMode(os.ModeSymlink | 0o777)
	w, _ := zw.CreateHeader(link)
	w.Write([]byte("/etc/passwd"))
	zw.Close()
	zf.Close()

	tp := filepath.Join(dir, "evil.tar.zst")
	tf, _ := os.Create(tp)
	zs, _ := zstd.NewWriter(tf)
	tw := tar.NewWriter(zs)
	tw.WriteHeader(&tar.Header{Name: "../../escape", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644})
	tw.Write([]byte("x"))
	tw.WriteHeader(&tar.Header{Name: "sym", Typeflag: tar.TypeSymlink, Linkname: "/etc"})
	tw.WriteHeader(&tar.Header{Name: "hard", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"})
	tw.WriteHeader(&tar.Header{Name: "dev", Typeflag: tar.TypeChar})
	tw.WriteHeader(&tar.Header{Name: "fine.txt", Typeflag: tar.TypeReg, Size: 2, Mode: 0o644, ModTime: time.Now()})
	tw.Write([]byte("ok"))
	tw.Close()
	zs.Close()
	tf.Close()

	for file, want := range map[string]string{zp: "abs.txt,good.txt", tp: "fine.txt"} {
		dest := filepath.Join(dir, "out-"+filepath.Base(file))
		os.Mkdir(dest, 0o755)
		if _, err := Extract(ctx, file, dest, nil, Limits{MaxBytes: NoLimit}, nil); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		var got []string
		filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
			if p != dest {
				if d.Type()&os.ModeSymlink != 0 {
					t.Errorf("%s: a symlink was created: %s", file, p)
				}
				if !d.IsDir() {
					rel, _ := filepath.Rel(dest, p)
					got = append(got, filepath.ToSlash(rel))
				}
			}
			return nil
		})
		if strings.Join(got, ",") != want {
			t.Errorf("%s: extracted %v, want %s", filepath.Base(file), got, want)
		}
	}
	// "../escape.txt" was cleaned into nothing, not written next to dest.
	for _, p := range []string{filepath.Join(dir, "escape.txt"), filepath.Join(dir, "up.txt"), filepath.Join(filepath.Dir(dir), "escape")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("escaped to %s", p)
		}
	}
}

// A small archive that expands hugely stops at the limit.
func TestBomb(t *testing.T) {
	p := filepath.Join(t.TempDir(), "zeros.txt.gz")
	f, _ := os.Create(p)
	gz := gzip.NewWriter(f)
	gz.Write(make([]byte, 50<<20))
	gz.Close()
	f.Close()
	if fi, _ := os.Stat(p); fi.Size() > 1<<20 {
		t.Fatal("test archive should be small")
	}
	dest := t.TempDir()
	if _, err := Extract(context.Background(), p, dest, nil, Limits{MaxBytes: 1 << 20}, nil); err != ErrTooBig {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "zeros.txt")); err == nil {
		t.Fatal("partial file left behind")
	}
	// No room at all is a limit too, not "no limit".
	if _, err := Extract(context.Background(), p, t.TempDir(), nil, Limits{MaxBytes: 0}, nil); err != ErrTooBig {
		t.Fatalf("with no room: %v", err)
	}
}

func TestFolderEntriesCount(t *testing.T) {
	dir := t.TempDir()
	tp := filepath.Join(dir, "dirs.tar")
	tf, _ := os.Create(tp)
	tw := tar.NewWriter(tf)
	for i := 0; i < 50; i++ {
		tw.WriteHeader(&tar.Header{Name: fmt.Sprintf("d%d/", i), Typeflag: tar.TypeDir, Mode: 0o755})
	}
	// One file whose path implies a thousand folders.
	tw.WriteHeader(&tar.Header{Name: strings.Repeat("a/", 1000) + "f", Typeflag: tar.TypeReg, Mode: 0o644})
	tw.Close()
	tf.Close()
	dest := filepath.Join(dir, "out")
	os.Mkdir(dest, 0o755)
	if _, err := Extract(context.Background(), tp, dest, nil, Limits{MaxBytes: NoLimit, MaxFiles: 20}, nil); err != ErrTooMany {
		t.Fatalf("extracting 50 folders with a cap of 20: %v", err)
	}
	list, cut, err := List(context.Background(), tp, 100)
	if err != nil || !cut || len(list) > 100 {
		t.Fatalf("list: %d entries, cut=%v, %v", len(list), cut, err)
	}
}

// A zip listing millions of entries is refused before archive/zip reads
// them all into memory (~330 bytes each).
func TestZipManyEntries(t *testing.T) {
	p := filepath.Join(t.TempDir(), "many.zip")
	f, _ := os.Create(p)
	zw := zip.NewWriter(f)
	for i := 0; i < 1000000; i++ {
		zw.CreateRaw(&zip.FileHeader{Name: fmt.Sprint(i), Method: zip.Store})
	}
	zw.Close()
	f.Close()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, _, err := List(context.Background(), p, 100)
	runtime.ReadMemStats(&after)
	if err != ErrTooMany {
		t.Fatalf("list: %v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 64<<20 {
		t.Fatalf("allocated %d MB", n>>20)
	}
	if _, _, err := Open(context.Background(), p, "1"); err != ErrTooMany {
		t.Fatalf("open: %v", err)
	}
	if _, err := Extract(context.Background(), p, t.TempDir(), nil, Limits{MaxBytes: NoLimit, MaxFiles: 1 << 30}, nil); err != ErrTooMany {
		t.Fatalf("extract: %v", err)
	}
}
