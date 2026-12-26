// Package archive lists, reads, extracts and creates zip and tar archives
// (tar optionally compressed with gzip, bzip2, xz or zstd), and single
// compressed files (.gz, .bz2, .xz, .zst).
//
// Extraction treats every archive as hostile: entry names are cleaned and must
// stay inside the destination, only regular files and folders are created
// (never links or devices), and the total size and number of files are
// capped so a small "zip bomb" cannot fill the disk.
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/ziplimit"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// Kind of archive.
type Kind string

const (
	Zip    Kind = "zip"
	Tar    Kind = "tar"
	Single Kind = "single" // one compressed file
)

// Format is what Detect makes of a file name.
type Format struct {
	Kind        Kind   `json:"kind"`
	Compression string `json:"compression,omitempty"` // gz, bz2, xz, zst or ""
	Name        string `json:"name"`                  // e.g. "tar.gz"
}

var (
	ErrUnsupported = errors.New("not an archive Browsy can open")
	ErrEncrypted   = errors.New("encrypted (password-protected) archives are not supported")
	ErrTooBig      = errors.New("the archive expands to more than there is room for")
	ErrTooMany     = errors.New("the archive holds too many files")
	ErrNotFound    = errors.New("no such entry in the archive")
)

// zipLimit bounds the central directory of a zip before it is read: an
// entry costs about 330 bytes of memory once opened, so a small file
// listing millions of them would cost far more than its size. Extraction
// takes at most 100,000 entries anyway.
var zipLimit = ziplimit.Limit{Entries: 100000, DirBytes: 48 << 20}

func openZip(file string) (*ziplimit.ReadCloser, error) {
	zr, err := zipLimit.OpenReader(file)
	if errors.Is(err, ziplimit.ErrTooMany) {
		return nil, ErrTooMany
	}
	return zr, err
}

// Detect tells the format from the file name.
func Detect(name string) (Format, bool) {
	n := strings.ToLower(name)
	for _, c := range []struct{ suffix, comp, label string }{
		{".tar.gz", "gz", "tar.gz"}, {".tgz", "gz", "tar.gz"},
		{".tar.bz2", "bz2", "tar.bz2"}, {".tbz2", "bz2", "tar.bz2"}, {".tbz", "bz2", "tar.bz2"},
		{".tar.xz", "xz", "tar.xz"}, {".txz", "xz", "tar.xz"},
		{".tar.zst", "zst", "tar.zst"}, {".tzst", "zst", "tar.zst"},
	} {
		if strings.HasSuffix(n, c.suffix) {
			return Format{Tar, c.comp, c.label}, true
		}
	}
	switch {
	case strings.HasSuffix(n, ".zip"):
		return Format{Zip, "", "zip"}, true
	case strings.HasSuffix(n, ".tar"):
		return Format{Tar, "", "tar"}, true
	}
	for _, c := range []string{"gz", "bz2", "xz", "zst"} {
		if strings.HasSuffix(n, "."+c) && len(n) > len(c)+1 {
			return Format{Single, c, c}, true
		}
	}
	return Format{}, false
}

// Entry is one file or folder inside an archive. Size is -1 when the
// archive doesn't say (a single compressed file).
type Entry struct {
	Name  string    `json:"name"` // cleaned, "/"-separated, no trailing slash
	Size  int64     `json:"size"`
	IsDir bool      `json:"isDir"`
	MTime time.Time `json:"mtime"`
}

// CleanName makes an entry name safe to use under a destination folder, or
// returns "" if it can't be (absolute, leaving the folder, reserved names).
func CleanName(name string) string {
	n := strings.ReplaceAll(name, "\\", "/")
	n = strings.TrimLeft(n, "/")
	if n == "" {
		return ""
	}
	n = path.Clean(n)
	if n == "." || n == ".." || strings.HasPrefix(n, "../") {
		return ""
	}
	for _, part := range strings.Split(n, "/") {
		if part == "" || part == "." || part == ".." || len(part) > 255 || strings.ContainsRune(part, 0) || strings.HasPrefix(part, ".browsy-") {
			return ""
		}
	}
	return n
}

func decompressor(r io.Reader, comp string) (io.ReadCloser, error) {
	switch comp {
	case "":
		return io.NopCloser(r), nil
	case "gz":
		return gzip.NewReader(r)
	case "bz2":
		return io.NopCloser(bzip2.NewReader(r)), nil
	case "xz":
		x, err := xz.NewReader(r)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(x), nil
	case "zst":
		z, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(256<<20))
		if err != nil {
			return nil, err
		}
		return z.IOReadCloser(), nil
	}
	return nil, ErrUnsupported
}

// singleName is the name of the file inside a single compressed file.
func singleName(archive string, f Format) string {
	base := filepath.Base(archive)
	return strings.TrimSuffix(base, base[len(base)-len(f.Compression)-1:])
}

func zipEntry(f *zip.File) (Entry, bool) {
	name := CleanName(f.Name)
	if name == "" {
		return Entry{}, false
	}
	mode := f.Mode()
	isDir := strings.HasSuffix(f.Name, "/") || mode.IsDir()
	if !isDir && !mode.IsRegular() {
		return Entry{}, false // symlinks and such
	}
	return Entry{Name: name, Size: int64(f.UncompressedSize64), IsDir: isDir, MTime: f.Modified.UTC()}, true
}

func tarEntry(h *tar.Header) (Entry, bool) {
	name := CleanName(h.Name)
	if name == "" {
		return Entry{}, false
	}
	switch h.Typeflag {
	case tar.TypeDir:
		return Entry{Name: name, IsDir: true, MTime: h.ModTime.UTC()}, true
	case tar.TypeReg, tar.TypeRegA:
		return Entry{Name: name, Size: h.Size, MTime: h.ModTime.UTC()}, true
	}
	return Entry{}, false // links, devices, fifos
}

// List returns up to max entries (folders implied by file paths are added),
// sorted by name, and whether the list was cut short.
func List(ctx context.Context, file string, max int) ([]Entry, bool, error) {
	f, ok := Detect(file)
	if !ok {
		return nil, false, ErrUnsupported
	}
	var out []Entry
	truncated := false
	add := func(e Entry) bool {
		if len(out) >= max {
			truncated = true
			return false
		}
		out = append(out, e)
		return true
	}
	switch f.Kind {
	case Zip:
		zr, err := openZip(file)
		if err != nil {
			return nil, false, err
		}
		defer zr.Close()
		for _, zf := range zr.File {
			if e, ok := zipEntry(zf); ok && !add(e) {
				break
			}
		}
	case Tar:
		err := walkTar(ctx, file, f.Compression, func(h *tar.Header, _ io.Reader) (bool, error) {
			if e, ok := tarEntry(h); ok && !add(e) {
				return false, nil
			}
			return true, nil
		})
		if err != nil {
			return nil, false, err
		}
	case Single:
		info, err := os.Stat(file)
		if err != nil {
			return nil, false, err
		}
		out = []Entry{{Name: singleName(file, f), Size: -1, MTime: info.ModTime().UTC()}}
	}
	out, cut := withFolders(out, max)
	return out, truncated || cut, nil
}

// withFolders adds the folders that only appear in file paths, drops
// duplicates and sorts, keeping at most max entries (deep paths imply many
// folders), and reports whether it stopped short.
func withFolders(list []Entry, max int) ([]Entry, bool) {
	seen := map[string]int{}
	var out []Entry
	cut := false
	for _, e := range list {
		if len(out) >= max {
			cut = true
			break
		}
		for d := path.Dir(e.Name); d != "." && len(out) < max; d = path.Dir(d) {
			if _, ok := seen[d]; !ok {
				seen[d] = len(out)
				out = append(out, Entry{Name: d, IsDir: true, MTime: e.MTime})
			}
		}
		if _, ok := seen[e.Name]; !ok && len(out) >= max {
			cut = true
			break
		}
		if i, ok := seen[e.Name]; ok {
			if !e.IsDir {
				out[i] = e // a file entry wins over an implied folder of the same name
			}
			continue
		}
		seen[e.Name] = len(out)
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, cut
}

// walkTar calls fn for each header until fn returns false.
func walkTar(ctx context.Context, file, comp string, fn func(*tar.Header, io.Reader) (bool, error)) error {
	fh, err := os.Open(file)
	if err != nil {
		return err
	}
	defer fh.Close()
	dr, err := decompressor(fh, comp)
	if err != nil {
		return fmt.Errorf("reading the archive: %w", err)
	}
	defer dr.Close()
	tr := tar.NewReader(dr)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the archive: %w", err)
		}
		more, err := fn(h, tr)
		if err != nil || !more {
			return err
		}
	}
}

// Open returns the contents of one file in the archive. The caller closes it.
func Open(ctx context.Context, file, name string) (io.ReadCloser, Entry, error) {
	f, ok := Detect(file)
	if !ok {
		return nil, Entry{}, ErrUnsupported
	}
	switch f.Kind {
	case Zip:
		zr, err := openZip(file)
		if err != nil {
			return nil, Entry{}, err
		}
		for _, zf := range zr.File {
			if e, ok := zipEntry(zf); ok && !e.IsDir && e.Name == name {
				if zf.Flags&0x1 != 0 {
					zr.Close()
					return nil, Entry{}, ErrEncrypted
				}
				rc, err := zf.Open()
				if err != nil {
					zr.Close()
					return nil, Entry{}, err
				}
				return closers{rc, []io.Closer{rc, zr}}, e, nil
			}
		}
		zr.Close()
	case Tar:
		// Tar has no index: read up to the entry, then hand over the stream.
		fh, err := os.Open(file)
		if err != nil {
			return nil, Entry{}, err
		}
		dr, err := decompressor(fh, f.Compression)
		if err != nil {
			fh.Close()
			return nil, Entry{}, err
		}
		tr := tar.NewReader(dr)
		for ctx.Err() == nil {
			h, err := tr.Next()
			if err != nil {
				break
			}
			if e, ok := tarEntry(h); ok && !e.IsDir && e.Name == name {
				return closers{tr, []io.Closer{dr, fh}}, e, nil
			}
		}
		dr.Close()
		fh.Close()
	case Single:
		if name != singleName(file, f) {
			break
		}
		fh, err := os.Open(file)
		if err != nil {
			return nil, Entry{}, err
		}
		dr, err := decompressor(fh, f.Compression)
		if err != nil {
			fh.Close()
			return nil, Entry{}, err
		}
		info, _ := fh.Stat()
		return closers{dr, []io.Closer{dr, fh}}, Entry{Name: name, Size: -1, MTime: info.ModTime().UTC()}, nil
	}
	return nil, Entry{}, ErrNotFound
}

// closers reads from r and closes every c in order.
type closers struct {
	r io.Reader
	c []io.Closer
}

func (c closers) Read(p []byte) (int, error) { return c.r.Read(p) }
func (c closers) Close() error {
	var first error
	for _, x := range c.c {
		if err := x.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// Limits caps an extraction.
type Limits struct {
	MaxBytes int64 // total bytes written; NoLimit for any (0 allows nothing)
	MaxFiles int   // 0 for any
	// Refuse, if set, is asked about every entry before it is written
	// (its clean name inside dest); an error ends the extraction.
	Refuse func(name string) error
}

// NoLimit is a MaxBytes without a limit.
const NoLimit = -1

// Progress is told about bytes written and each file finished.
type Progress func(bytes int64, fileDone bool)

// Extract writes the archive's entries (all, or those named in only: files,
// or folders with everything under them) into dest, which must be an empty
// folder Browsy just created. It returns the number of files written.
func Extract(ctx context.Context, file, dest string, only []string, lim Limits, prog Progress) (int, error) {
	f, ok := Detect(file)
	if !ok {
		return 0, ErrUnsupported
	}
	want := func(name string) bool {
		if len(only) == 0 {
			return true
		}
		for _, o := range only {
			if name == o || strings.HasPrefix(name, o+"/") {
				return true
			}
		}
		return false
	}
	x := &extractor{dest: dest, lim: lim, prog: prog}
	switch f.Kind {
	case Zip:
		zr, err := openZip(file)
		if err != nil {
			return 0, err
		}
		defer zr.Close()
		for _, zf := range zr.File {
			e, ok := zipEntry(zf)
			if !ok || !want(e.Name) {
				continue
			}
			if e.IsDir {
				if err := x.dir(e); err != nil {
					return x.files, err
				}
				continue
			}
			if zf.Flags&0x1 != 0 {
				return x.files, ErrEncrypted
			}
			rc, err := zf.Open()
			if err != nil {
				return x.files, fmt.Errorf("%s: %w", e.Name, err)
			}
			err = x.file(ctx, e, rc)
			rc.Close()
			if err != nil {
				return x.files, err
			}
		}
	case Tar:
		err := walkTar(ctx, file, f.Compression, func(h *tar.Header, r io.Reader) (bool, error) {
			e, ok := tarEntry(h)
			if !ok || !want(e.Name) {
				return true, nil
			}
			if e.IsDir {
				return true, x.dir(e)
			}
			return true, x.file(ctx, e, r)
		})
		if err != nil {
			return x.files, err
		}
	case Single:
		rc, e, err := Open(ctx, file, singleName(file, f))
		if err != nil {
			return 0, err
		}
		defer rc.Close()
		if err := x.file(ctx, e, rc); err != nil {
			return x.files, err
		}
	}
	return x.files, nil
}

type extractor struct {
	dest    string
	lim     Limits
	prog    Progress
	written int64
	files   int
	dirs    int
	buf     []byte
}

func (x *extractor) target(name string) string {
	return filepath.Join(x.dest, filepath.FromSlash(name)) // name is clean: stays inside dest
}

func (x *extractor) refuse(name string) error {
	if x.lim.Refuse == nil {
		return nil
	}
	return x.lim.Refuse(name)
}

// Folders count against MaxFiles too: each one is an inode.
func (x *extractor) dir(e Entry) error {
	if x.lim.MaxFiles > 0 && x.files+x.dirs >= x.lim.MaxFiles {
		return ErrTooMany
	}
	if err := x.refuse(e.Name); err != nil {
		return err
	}
	x.dirs++
	return os.MkdirAll(x.target(e.Name), 0o755)
}

func (x *extractor) file(ctx context.Context, e Entry, r io.Reader) error {
	if x.lim.MaxFiles > 0 && x.files+x.dirs >= x.lim.MaxFiles {
		return ErrTooMany
	}
	if err := x.refuse(e.Name); err != nil {
		return err
	}
	p := x.target(e.Name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	// O_EXCL: never follow or replace something already there (a duplicate
	// entry name keeps its first copy).
	out, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if x.buf == nil {
		x.buf = make([]byte, 256<<10)
	}
	buf := x.buf
	for {
		if err := ctx.Err(); err != nil {
			out.Close()
			return err
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			x.written += int64(n)
			if x.lim.MaxBytes >= 0 && x.written > x.lim.MaxBytes {
				out.Close()
				os.Remove(p)
				return ErrTooBig
			}
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				return err
			}
			if x.prog != nil {
				x.prog(int64(n), false)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			if errors.Is(rerr, zip.ErrAlgorithm) {
				return fmt.Errorf("%s: compression method not supported", e.Name)
			}
			return fmt.Errorf("%s: %w", e.Name, rerr)
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if !e.MTime.IsZero() {
		os.Chtimes(p, e.MTime, e.MTime)
	}
	x.files++
	if x.prog != nil {
		x.prog(0, true)
	}
	return nil
}
