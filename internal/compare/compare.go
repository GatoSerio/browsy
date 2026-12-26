// Package compare compares two files or two folders, on the same disk or
// on different ones.
package compare

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

// ---- files ----

type FileInfo struct {
	Size   int64 `json:"size"`
	Mtime  int64 `json:"mtime"`
	IsText bool  `json:"isText"`
}

type FileResult struct {
	A, B FileInfo
	Same bool `json:"same"`
	// FirstDiff is the offset of the first differing byte, or -1 when the
	// files are the same (or one is a prefix of the other: then it is the
	// shorter length).
	FirstDiff int64 `json:"firstDiff"`
}

// Files compares two open files byte by byte, stopping at the first
// difference. Known equal hashes (hashA == hashB, non-empty) skip the read.
func Files(ctx context.Context, a, b *os.File, hashA, hashB string) (*FileResult, error) {
	ia, err := a.Stat()
	if err != nil {
		return nil, err
	}
	ib, err := b.Stat()
	if err != nil {
		return nil, err
	}
	res := &FileResult{
		A:         FileInfo{Size: ia.Size(), Mtime: ia.ModTime().Unix(), IsText: isText(a)},
		B:         FileInfo{Size: ib.Size(), Mtime: ib.ModTime().Unix(), IsText: isText(b)},
		FirstDiff: -1,
	}
	if hashA != "" && hashA == hashB && ia.Size() == ib.Size() {
		res.Same = true
		return res, nil
	}
	if _, err := a.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := b.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	ra, rb := bufio.NewReaderSize(a, 1<<20), bufio.NewReaderSize(b, 1<<20)
	bufA, bufB := make([]byte, 256<<10), make([]byte, 256<<10)
	var off int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		na, errA := io.ReadFull(ra, bufA)
		nb, errB := io.ReadFull(rb, bufB)
		n := min(na, nb)
		if i := firstMismatch(bufA[:n], bufB[:n]); i >= 0 {
			res.FirstDiff = off + int64(i)
			return res, nil
		}
		off += int64(n)
		if na != nb {
			res.FirstDiff = off // one file ends here
			return res, nil
		}
		endA := errors.Is(errA, io.EOF) || errors.Is(errA, io.ErrUnexpectedEOF)
		endB := errors.Is(errB, io.EOF) || errors.Is(errB, io.ErrUnexpectedEOF)
		if errA != nil && !endA {
			return nil, errA
		}
		if errB != nil && !endB {
			return nil, errB
		}
		if endA || endB {
			res.Same = endA && endB
			if !res.Same {
				res.FirstDiff = off
			}
			return res, nil
		}
	}
}

func firstMismatch(a, b []byte) int {
	if bytes.Equal(a, b) {
		return -1
	}
	for i := range a {
		if a[i] != b[i] {
			return i
		}
	}
	return -1
}

// isText looks at the start of a file: no NUL bytes and valid UTF-8.
func isText(f *os.File) bool {
	buf := make([]byte, 8192)
	n, _ := f.ReadAt(buf, 0)
	buf = buf[:n]
	if bytes.IndexByte(buf, 0) >= 0 {
		return false
	}
	// A multi-byte character may be cut at the end of the sample.
	for i := 0; i < 3 && len(buf) > 0 && !utf8.Valid(buf); i++ {
		buf = buf[:len(buf)-1]
	}
	return utf8.Valid(buf)
}

// ---- folders ----

type Side struct {
	Disk string `json:"disk"`
	Path string `json:"path"`
}

type Item struct {
	Path   string `json:"path"` // relative to the compared folders
	IsDir  bool   `json:"isDir"`
	Size   int64  `json:"size"`  // for a folder: total size of its files
	Files  int64  `json:"files"` // for a folder: number of files in it
	Mtime  int64  `json:"mtime"`
	SizeB  int64  `json:"sizeB,omitempty"`
	MtimeB int64  `json:"mtimeB,omitempty"`
	Newer  string `json:"newer,omitempty"` // "a" or "b" for changed files
	Reason string `json:"reason,omitempty"`
}

type DirResult struct {
	OnlyA      []Item `json:"onlyA"`
	OnlyB      []Item `json:"onlyB"`
	Changed    []Item `json:"changed"`
	Same       int    `json:"same"`
	SameBytes  int64  `json:"sameBytes"`
	Verified   int    `json:"verified"`   // same, with matching content hashes
	Unverified int    `json:"unverified"` // same size and date, content not checked
	Truncated  bool   `json:"truncated"`
}

type entry struct {
	isDir       bool
	size, mtime int64
}

// MtimeSlack absorbs FAT/exFAT's 2-second timestamps.
const MtimeSlack = 2

const maxItems = 5000

// Dirs compares two folders using the index (fast, no disk access). Files
// count as the same when size and mtime match, or when both have the same
// stored content hash; hashFor returns a file's stored hash or "".
func Dirs(ctx context.Context, db *sql.DB, a, b Side, hashFor func(disk, path string) string) (*DirResult, error) {
	ea, err := load(ctx, db, a)
	if err != nil {
		return nil, err
	}
	eb, err := load(ctx, db, b)
	if err != nil {
		return nil, err
	}
	res := &DirResult{OnlyA: []Item{}, OnlyB: []Item{}, Changed: []Item{}}
	only := func(m, other map[string]entry, out *[]Item) {
		for p, e := range m {
			if _, ok := other[p]; ok {
				continue
			}
			// Report a missing folder once, not everything inside it.
			if par := parent(p); par != "" {
				if _, ok := other[par]; !ok {
					continue
				}
			}
			it := Item{Path: p, IsDir: e.isDir, Size: e.size, Mtime: e.mtime}
			if e.isDir {
				it.Size = 0
			}
			*out = append(*out, it)
		}
		// Sizes of the missing folders, in one pass over their contents.
		at := map[string]int{}
		for i, it := range *out {
			if it.IsDir {
				at[it.Path] = i
			}
		}
		if len(at) == 0 {
			return
		}
		for p, e := range m {
			if e.isDir {
				continue
			}
			for d := parent(p); d != ""; d = parent(d) {
				if i, ok := at[d]; ok {
					(*out)[i].Size += e.size
					(*out)[i].Files++
					break
				}
			}
		}
	}
	only(ea, eb, &res.OnlyA)
	only(eb, ea, &res.OnlyB)
	for p, x := range ea {
		y, ok := eb[p]
		if !ok {
			continue
		}
		if x.isDir != y.isDir {
			res.Changed = append(res.Changed, Item{Path: p, IsDir: x.isDir, Size: x.size, Mtime: x.mtime, SizeB: y.size, MtimeB: y.mtime, Reason: "file on one side, folder on the other"})
			continue
		}
		if x.isDir {
			continue
		}
		ha, hb := hashFor(a.Disk, join(a.Path, p)), hashFor(b.Disk, join(b.Path, p))
		sameTime := abs(x.mtime-y.mtime) <= MtimeSlack
		switch {
		case ha != "" && hb != "" && ha == hb:
			res.Same++
			res.Verified++
			res.SameBytes += x.size
		case ha != "" && hb != "" || x.size != y.size:
			it := Item{Path: p, Size: x.size, Mtime: x.mtime, SizeB: y.size, MtimeB: y.mtime, Reason: "different content"}
			if x.size != y.size {
				it.Reason = "different size"
			}
			it.Newer = newer(x.mtime, y.mtime)
			res.Changed = append(res.Changed, it)
		case sameTime:
			res.Same++
			res.Unverified++
			res.SameBytes += x.size
		default:
			// Same size, different dates: probably the same file copied
			// without keeping dates, but it needs a content check.
			res.Changed = append(res.Changed, Item{Path: p, Size: x.size, Mtime: x.mtime, SizeB: y.size, MtimeB: y.mtime,
				Reason: "same size, different date", Newer: newer(x.mtime, y.mtime)})
		}
	}
	for _, l := range []*[]Item{&res.OnlyA, &res.OnlyB, &res.Changed} {
		sort.Slice(*l, func(i, j int) bool { return (*l)[i].Path < (*l)[j].Path })
		if len(*l) > maxItems {
			*l = (*l)[:maxItems]
			res.Truncated = true
		}
	}
	return res, nil
}

// SameSizePairs lists the files present on both sides with equal sizes, the
// ones whose content a "verify" pass should hash.
func SameSizePairs(ctx context.Context, db *sql.DB, a, b Side) ([][2]Ref, error) {
	ea, err := load(ctx, db, a)
	if err != nil {
		return nil, err
	}
	eb, err := load(ctx, db, b)
	if err != nil {
		return nil, err
	}
	var out [][2]Ref
	for p, x := range ea {
		if y, ok := eb[p]; ok && !x.isDir && !y.isDir && x.size == y.size && x.size > 0 {
			out = append(out, [2]Ref{{a.Disk, join(a.Path, p), x.size, x.mtime}, {b.Disk, join(b.Path, p), y.size, y.mtime}})
		}
	}
	return out, nil
}

type Ref struct {
	Disk, Path  string
	Size, Mtime int64
}

func load(ctx context.Context, db *sql.DB, s Side) (map[string]entry, error) {
	base := strings.Trim(s.Path, "/")
	q := `SELECT path, is_dir, size, mtime FROM files WHERE disk = ?`
	args := []any{s.Disk}
	if base != "" {
		q += ` AND path >= ? AND path < ?`
		args = append(args, base+"/", base+"0")
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]entry{}
	for rows.Next() {
		var p string
		var e entry
		if err := rows.Scan(&p, &e.isDir, &e.size, &e.mtime); err != nil {
			return nil, err
		}
		if base != "" {
			p = strings.TrimPrefix(p, base+"/")
		}
		m[p] = e
	}
	return m, rows.Err()
}

func parent(p string) string {
	d := path.Dir(p)
	if d == "." {
		return ""
	}
	return d
}

func join(base, rel string) string { return strings.Trim(path.Join(base, rel), "/") }

func newer(a, b int64) string {
	switch {
	case a > b+MtimeSlack:
		return "a"
	case b > a+MtimeSlack:
		return "b"
	}
	return ""
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}
