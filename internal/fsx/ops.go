package fsx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/cespare/xxhash/v2"
)

// InternalPrefix marks Browsy's own folders at a disk root (trash, upload
// temp files). They are hidden from listings and unreachable through the API.
const InternalPrefix = ".browsy-"

const (
	TrashDir = ".browsy-trash"
	TmpDir   = ".browsy-tmp"
	// Older versions of files replaced by a save (see api/versions.go).
	VersionsDir = ".browsy-versions"
)

// IsInternal reports whether a disk-relative path is inside an internal folder.
func IsInternal(rel string) bool {
	first := strings.SplitN(strings.TrimLeft(filepath.ToSlash(filepath.Clean("/"+rel)), "/"), "/", 2)[0]
	return hasInternalPrefix(first)
}

// hasInternalPrefix ignores case: on FAT and exFAT disks ".BROWSY-TRASH"
// is the trash folder.
func hasInternalPrefix(name string) bool {
	return len(name) >= len(InternalPrefix) && strings.EqualFold(name[:len(InternalPrefix)], InternalPrefix)
}

// ValidName checks a single file or folder name given by a user.
func ValidName(name string) error {
	switch {
	case name == "" || name == "." || name == "..":
		return errors.New("invalid name")
	case strings.ContainsAny(name, "/\x00"):
		return errors.New("name cannot contain / ")
	case len(name) > 255:
		return errors.New("name too long")
	case hasInternalPrefix(name):
		return errors.New("names starting with " + InternalPrefix + " are reserved")
	}
	return nil
}

// UniqueName returns name, or "name (1).ext", "name (2).ext"... whichever does
// not exist yet in dir.
func UniqueName(dir, name string) string {
	n, _ := uniqueName(dir, name, nil, -1)
	return n
}

// ErrNoFreeName is UniqueNameSkip giving up.
var ErrNoFreeName = errors.New("no free name: too many numbered copies of this name")

// maxNumbered is how many numbered names UniqueNameSkip tries: when skip
// passes over every name (a folder closed to the person), it would never
// end.
const maxNumbered = 10000

// UniqueNameSkip is UniqueName, also passing over the names skip reports
// (as if they were taken), such as names closed to the person. It gives up
// with ErrNoFreeName after maxNumbered tries.
func UniqueNameSkip(dir, name string, skip func(string) bool) (string, error) {
	return uniqueName(dir, name, skip, maxNumbered)
}

func uniqueName(dir, name string, skip func(string) bool, limit int) (string, error) {
	free := func(cand string) bool {
		if skip != nil && skip(cand) {
			return false
		}
		_, err := os.Lstat(filepath.Join(dir, cand))
		return errors.Is(err, fs.ErrNotExist)
	}
	if free(name) {
		return name, nil
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if ext == name { // ".bashrc"
		base, ext = name, ""
	}
	for i := 1; limit < 0 || i <= limit; i++ {
		cand := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if free(cand) {
			return cand, nil
		}
	}
	return "", ErrNoFreeName
}

// SameDevice reports whether two existing paths are on the same filesystem,
// meaning a rename between them is possible.
func SameDevice(a, b string) bool {
	var sa, sb syscall.Stat_t
	if syscall.Stat(a, &sa) != nil || syscall.Stat(b, &sb) != nil {
		return false
	}
	return sa.Dev == sb.Dev
}

// Totals counts the regular files and bytes under p (or p itself).
func Totals(ctx context.Context, p string) (files, bytes int64, err error) {
	err = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			files++
			bytes += info.Size()
		}
		return nil
	})
	return
}

// Progress receives the number of bytes just copied and whether a file finished.
type Progress func(bytes int64, fileDone bool)

// CopyTree copies src (file or folder) to dst, which must not exist (folders
// are merged when merge is true). When verify is set, every copied file is
// read back and its hash compared with the source's.
func CopyTree(ctx context.Context, src, dst string, merge, verify bool, prog Progress) error {
	return CopyTreeChecked(ctx, src, dst, merge, verify, prog, nil)
}

// CopyTreeChecked is CopyTree, asking refuse (when not nil) about every
// entry below src, by its slash-separated path relative to src, just before
// copying it: an error stops the copy. Checking as it goes covers entries
// added to src while the copy runs.
func CopyTreeChecked(ctx context.Context, src, dst string, merge, verify bool, prog Progress, refuse func(rel string) error) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return copyEntry(ctx, src, dst, info, verify, prog)
	}
	if rel, err := filepath.Rel(src, dst); err == nil && !strings.HasPrefix(rel, "..") {
		return errors.New("cannot copy a folder into itself")
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(src, p)
		if refuse != nil && rel != "." {
			if err := refuse(filepath.ToSlash(rel)); err != nil {
				return err
			}
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			err := os.Mkdir(target, info.Mode().Perm()|0o700)
			if err != nil && !(merge && errors.Is(err, fs.ErrExist)) {
				return err
			}
			return nil
		}
		return copyEntry(ctx, p, target, info, verify, prog)
	})
}

// CopyEntry copies one file or symlink to dst (written to a temporary file
// and renamed into place, with src's modification time).
func CopyEntry(ctx context.Context, src, dst string, info fs.FileInfo, verify bool, prog Progress) error {
	return copyEntry(ctx, src, dst, info, verify, prog)
}

func copyEntry(ctx context.Context, src, dst string, info fs.FileInfo, verify bool, prog Progress) error {
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		_ = os.Remove(dst)
		return os.Symlink(target, dst)
	case info.Mode().IsRegular():
		return copyFile(ctx, src, dst, info, verify, prog)
	default:
		return nil // devices, sockets, fifos: skip
	}
}

// copyFile writes into a temporary file next to dst and renames it into place
// only when complete, so an interrupted copy never leaves a truncated file.
func copyFile(ctx context.Context, src, dst string, info fs.FileInfo, verify bool, prog Progress) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	// A leftover part file is removed (not followed: it may be a link
	// someone planted), and the new one must be created fresh.
	tmp := filepath.Join(filepath.Dir(dst), ".browsy-part-"+filepath.Base(dst))
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, info.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(tmp)
		}
	}()

	h := xxhash.New()
	var r io.Reader = in
	if verify {
		r = io.TeeReader(in, h)
	}
	buf := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, rerr := r.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
			if prog != nil {
				prog(int64(n), false)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if verify {
		got, err := hashFile(ctx, tmp)
		if err != nil {
			return err
		}
		if got != h.Sum64() {
			return fmt.Errorf("verification failed for %s: copy does not match the original", filepath.Base(src))
		}
	}
	_ = os.Chtimes(tmp, info.ModTime(), info.ModTime())
	if err = os.Rename(tmp, dst); err != nil {
		return err
	}
	if prog != nil {
		prog(0, true)
	}
	return nil
}

func hashFile(ctx context.Context, p string) (uint64, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	h := xxhash.New()
	if _, err := io.Copy(h, ctxReader{ctx, f}); err != nil {
		return 0, err
	}
	return h.Sum64(), nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// FixInternal makes sure Browsy's folders at a disk's root are real
// folders. One that is a link (planted on the disk, or left by an older
// tool) would send temporary files, the trash or old versions elsewhere: it
// is removed (the link only, not what it points to), and Browsy makes the
// folder again when it needs it.
func FixInternal(root string) {
	for _, name := range []string{TrashDir, TmpDir, VersionsDir} {
		p := filepath.Join(root, name)
		if fi, err := os.Lstat(p); err == nil && !fi.IsDir() {
			os.Remove(p)
		}
	}
}
