// Package dupes finds files with identical content across disks.
//
// Only files that share their exact size with another file can be
// duplicates, so a scan narrows the field in three steps: same size (from the
// index, free), same partial hash (first and last 64 KB, cheap), and finally
// a SHA-256 of the whole file. Hashes are kept and reused while a file's size
// and mtime do not change, so later scans only read new or changed files.
package dupes

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/cespare/xxhash/v2"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

const edge = 64 << 10 // bytes read from each end for the partial hash

type Finder struct {
	DB           *sql.DB
	Root         string
	RequireMount bool
}

// Progress receives work totals and progress (the jobs package implements it).
type Progress interface {
	SetTotals(files, bytes int64)
	Add(bytes int64, fileDone bool)
}

// Ref names one file. Size and Mtime are the index's values when it was found.
type Ref struct {
	Disk  string `json:"disk"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

type cand struct {
	Ref
	partial, full string
}

// Scan hashes every possible duplicate on the given disks. It returns the
// number of files read and the number that could not be read.
func (f *Finder) Scan(ctx context.Context, diskNames []string, minSize int64, prog Progress) (hashed, errs int, err error) {
	if len(diskNames) == 0 {
		return 0, 0, errors.New("no disks selected")
	}
	if minSize < 1 {
		minSize = 1
	}
	f.prune(ctx)
	ph := placeholders(len(diskNames))
	args := []any{}
	for _, d := range diskNames {
		args = append(args, d)
	}
	args = append(args, minSize)
	args = append(args, args...) // the subquery repeats the filter
	rows, err := f.DB.QueryContext(ctx, `
		SELECT f.disk, f.path, f.size, f.mtime, COALESCE(h.partial, ''), COALESCE(h.full, '')
		FROM files f
		LEFT JOIN hashes h ON h.disk = f.disk AND h.path = f.path AND h.size = f.size AND h.mtime = f.mtime
		WHERE f.is_dir = 0 AND f.disk IN (`+ph+`) AND f.size >= ? AND f.size IN (
			SELECT size FROM files WHERE is_dir = 0 AND disk IN (`+ph+`) AND size >= ? GROUP BY size HAVING COUNT(*) > 1)
		ORDER BY f.size DESC`, args...)
	if err != nil {
		return 0, 0, err
	}
	var all []*cand
	for rows.Next() {
		c := &cand{}
		if err := rows.Scan(&c.Disk, &c.Path, &c.Size, &c.Mtime, &c.partial, &c.full); err != nil {
			rows.Close()
			return 0, 0, err
		}
		all = append(all, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}

	// Step 2: partial hashes where missing.
	var need []*cand
	var needBytes int64
	for _, c := range all {
		if c.partial == "" {
			need = append(need, c)
			needBytes += min(c.Size, 2*edge)
		}
	}
	prog.SetTotals(int64(len(need)), needBytes)
	read := map[*cand]bool{} // files read in this scan, counted once
	for _, c := range need {
		if ctx.Err() != nil {
			return hashed, errs, ctx.Err()
		}
		read[c] = true
		p, full, err := f.partialHash(c.Ref)
		prog.Add(min(c.Size, 2*edge), true)
		if err != nil {
			errs++
			c.partial = "unreadable:" + c.Path // unique: matches no other file, never saved
			continue
		}
		hashed++
		c.partial = p
		if full != "" {
			c.full = full // small file: the partial hash read all of it
		}
		f.save(ctx, c)
	}

	// Step 3: full hashes for files that still have a twin.
	groups := map[string][]*cand{}
	for _, c := range all {
		k := fmt.Sprintf("%d/%s", c.Size, c.partial)
		groups[k] = append(groups[k], c)
	}
	need, needBytes = nil, 0
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		for _, c := range g {
			if c.full == "" {
				need = append(need, c)
				needBytes += c.Size
			}
		}
	}
	prog.SetTotals(int64(len(need)), needBytes)
	for _, c := range need {
		if ctx.Err() != nil {
			return hashed, errs, ctx.Err()
		}
		full, err := f.fullHash(ctx, c.Ref, prog)
		if err != nil {
			if ctx.Err() != nil {
				return hashed, errs, ctx.Err()
			}
			errs++
			continue
		}
		if !read[c] {
			hashed++
		}
		c.full = full
		f.save(ctx, c)
	}
	return hashed, errs, nil
}

// HashFiles makes sure each file has a full hash (used by folder compare).
func (f *Finder) HashFiles(ctx context.Context, refs []Ref, prog Progress) (int, error) {
	var need []Ref
	var bytes int64
	for _, r := range refs {
		if h, _ := f.ValidHash(ctx, r); h == "" {
			need = append(need, r)
			bytes += r.Size
		}
	}
	prog.SetTotals(int64(len(need)), bytes)
	errs := 0
	for _, r := range need {
		if ctx.Err() != nil {
			return errs, ctx.Err()
		}
		full, err := f.fullHash(ctx, r, prog)
		if err != nil {
			if ctx.Err() != nil {
				return errs, ctx.Err()
			}
			errs++
			continue
		}
		f.save(ctx, &cand{Ref: r, full: full})
	}
	return errs, nil
}

// ValidHash returns a file's full hash if one is stored for its current size
// and mtime (as the index knows them).
func (f *Finder) ValidHash(ctx context.Context, r Ref) (string, error) {
	var h string
	err := f.DB.QueryRowContext(ctx, `SELECT COALESCE(h.full, '') FROM hashes h JOIN files fi
		ON fi.disk = h.disk AND fi.path = h.path AND fi.size = h.size AND fi.mtime = h.mtime
		WHERE h.disk = ? AND h.path = ?`, r.Disk, r.Path).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return h, err
}

func (f *Finder) save(ctx context.Context, c *cand) {
	f.DB.ExecContext(ctx, `INSERT INTO hashes(disk, path, size, mtime, partial, full) VALUES (?,?,?,?,NULLIF(?, ''),NULLIF(?, ''))
		ON CONFLICT(disk, path) DO UPDATE SET size = excluded.size, mtime = excluded.mtime,
			partial = COALESCE(excluded.partial, CASE WHEN hashes.size = excluded.size AND hashes.mtime = excluded.mtime THEN hashes.partial END),
			full = excluded.full`,
		c.Disk, c.Path, c.Size, c.Mtime, c.partial, c.full)
}

// prune drops hashes of files that are gone or changed.
func (f *Finder) prune(ctx context.Context) {
	f.DB.ExecContext(ctx, `DELETE FROM hashes WHERE NOT EXISTS (SELECT 1 FROM files fi
		WHERE fi.disk = hashes.disk AND fi.path = hashes.path AND fi.size = hashes.size AND fi.mtime = hashes.mtime)`)
}

// open opens a file for hashing after the usual safety checks, and makes
// sure it still has the size and mtime the index recorded.
func (f *Finder) open(r Ref) (*os.File, error) {
	root := disks.Dir(f.Root, r.Disk)
	if fsx.ValidName(r.Disk) != nil || fsx.IsInternal(r.Path) {
		return nil, errors.New("invalid path")
	}
	if f.RequireMount && !disks.IsMountPoint(root) {
		return nil, errors.New("disk not mounted")
	}
	abs, err := fsx.Resolve(root, r.Path)
	if err != nil {
		return nil, err
	}
	fh, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	info, err := fh.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != r.Size || info.ModTime().Unix() != r.Mtime {
		fh.Close()
		return nil, errors.New("changed since it was indexed")
	}
	return fh, nil
}

// partialHash hashes the size plus the first and last 64 KB. For a file of
// up to 128 KB that is the whole file, so the full hash comes for free.
func (f *Finder) partialHash(r Ref) (partial, full string, err error) {
	fh, err := f.open(r)
	if err != nil {
		return "", "", err
	}
	defer fh.Close()
	if r.Size <= 2*edge {
		b, err := io.ReadAll(fh)
		if err != nil {
			return "", "", err
		}
		sum := sha256.Sum256(b)
		full = hex.EncodeToString(sum[:])
		return "s" + full[:16], full, nil
	}
	x := xxhash.New()
	fmt.Fprintf(x, "%d:", r.Size)
	buf := make([]byte, edge)
	if _, err := io.ReadFull(fh, buf); err != nil {
		return "", "", err
	}
	x.Write(buf)
	if _, err := fh.ReadAt(buf, r.Size-edge); err != nil && err != io.EOF {
		return "", "", err
	}
	x.Write(buf)
	return fmt.Sprintf("x%016x", x.Sum64()), "", nil
}

type progressWriter struct {
	ctx  context.Context
	prog Progress
}

func (p progressWriter) Write(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	p.prog.Add(int64(len(b)), false)
	return len(b), nil
}

func (f *Finder) fullHash(ctx context.Context, r Ref, prog Progress) (string, error) {
	fh, err := f.open(r)
	if err != nil {
		prog.Add(r.Size, true) // count it as done so the bar still reaches the end
		return "", err
	}
	defer fh.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, progressWriter{ctx, prog}), fh)
	prog.Add(r.Size-n, true)
	if err != nil {
		return "", err
	}
	if n != r.Size {
		return "", errors.New("size changed while reading")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- results ----

type Copy struct {
	Disk  string `json:"disk"`
	Path  string `json:"path"`
	Mtime int64  `json:"mtime"`
}

type Group struct {
	Hash   string `json:"hash"`
	Size   int64  `json:"size"`
	Name   string `json:"name"` // of the first copy
	Copies []Copy `json:"copies"`
}

type FolderPair struct {
	A     string `json:"a"` // "disk/folder"
	B     string `json:"b"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
}

type Result struct {
	Groups   []Group      `json:"groups"`
	Total    int          `json:"total"`   // groups
	Wasted   int64        `json:"wasted"`  // bytes that extra copies take
	Files    int          `json:"files"`   // files in all groups
	Folders  []FolderPair `json:"folders"` // folder pairs sharing the most duplicates
	Offset   int          `json:"offset"`
	SortedBy string       `json:"sortedBy"`
}

type Query struct {
	Disks  []string // only copies on these disks count
	Filter string   // disk name that every group must have a copy on (optional)
	Sort   string   // wasted (default) | size | copies | name
	Limit  int
	Offset int
}

// Groups lists the duplicate groups, largest waste first.
func (f *Finder) Groups(ctx context.Context, q Query) (*Result, error) {
	res := &Result{Groups: []Group{}, Folders: []FolderPair{}, Offset: q.Offset, SortedBy: q.Sort}
	if len(q.Disks) == 0 {
		return res, nil
	}
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	args := []any{}
	for _, d := range q.Disks {
		args = append(args, d)
	}
	rows, err := f.DB.QueryContext(ctx, `SELECT h.full, h.disk, h.path, h.size, fi.mtime FROM hashes h
		JOIN files fi ON fi.disk = h.disk AND fi.path = h.path AND fi.size = h.size AND fi.mtime = h.mtime
		WHERE h.full IS NOT NULL AND h.disk IN (`+placeholders(len(q.Disks))+`)
		AND h.full IN (SELECT full FROM hashes WHERE full IS NOT NULL GROUP BY full HAVING COUNT(*) > 1)
		ORDER BY h.full, h.disk, h.path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []Group
	for rows.Next() {
		var hash string
		var c Copy
		var size int64
		if err := rows.Scan(&hash, &c.Disk, &c.Path, &size, &c.Mtime); err != nil {
			return nil, err
		}
		if n := len(all); n == 0 || all[n-1].Hash != hash {
			all = append(all, Group{Hash: hash, Size: size, Name: filepath.Base(c.Path)})
		}
		all[len(all)-1].Copies = append(all[len(all)-1].Copies, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	pairs := map[[2]string]*FolderPair{}
	kept := all[:0]
	for _, g := range all {
		if len(g.Copies) < 2 {
			continue // the other copies are on disks this user cannot see
		}
		if q.Filter != "" && !hasDisk(g, q.Filter) {
			continue
		}
		kept = append(kept, g)
		res.Wasted += g.Size * int64(len(g.Copies)-1)
		res.Files += len(g.Copies)
		// Folder pairs: which folders hold copies of each other's files.
		cs := g.Copies
		if len(cs) > 12 {
			cs = cs[:12] // a file copied hundreds of times would make this quadratic
		}
		seen := map[[2]string]bool{}
		for i := 0; i < len(cs); i++ {
			for j := i + 1; j < len(cs); j++ {
				a, b := cs[i].Disk+"/"+parent(cs[i].Path), cs[j].Disk+"/"+parent(cs[j].Path)
				if a == b {
					continue
				}
				if a > b {
					a, b = b, a
				}
				k := [2]string{a, b}
				if seen[k] {
					continue // count each file once per folder pair
				}
				seen[k] = true
				p := pairs[k]
				if p == nil {
					p = &FolderPair{A: a, B: b}
					pairs[k] = p
				}
				p.Files++
				p.Bytes += g.Size
			}
		}
	}
	all = kept
	res.Total = len(all)
	switch q.Sort {
	case "size":
		sort.SliceStable(all, func(i, j int) bool { return all[i].Size > all[j].Size })
	case "copies":
		sort.SliceStable(all, func(i, j int) bool { return len(all[i].Copies) > len(all[j].Copies) })
	case "name":
		sort.SliceStable(all, func(i, j int) bool { return strings.ToLower(all[i].Name) < strings.ToLower(all[j].Name) })
	default:
		res.SortedBy = "wasted"
		sort.SliceStable(all, func(i, j int) bool {
			return all[i].Size*int64(len(all[i].Copies)-1) > all[j].Size*int64(len(all[j].Copies)-1)
		})
	}
	if q.Offset < len(all) {
		res.Groups = all[q.Offset:min(len(all), q.Offset+q.Limit)]
	}
	for _, p := range pairs {
		if p.Files >= 2 {
			res.Folders = append(res.Folders, *p)
		}
	}
	sort.Slice(res.Folders, func(i, j int) bool { return res.Folders[i].Bytes > res.Folders[j].Bytes })
	if len(res.Folders) > 30 {
		res.Folders = res.Folders[:30]
	}
	return res, nil
}

// CopiesOf returns every current copy with the given hash, on any disk.
func (f *Finder) CopiesOf(ctx context.Context, hash string) ([]Ref, error) {
	rows, err := f.DB.QueryContext(ctx, `SELECT h.disk, h.path, h.size, h.mtime FROM hashes h
		JOIN files fi ON fi.disk = h.disk AND fi.path = h.path AND fi.size = h.size AND fi.mtime = h.mtime
		WHERE h.full = ?`, hash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Ref
	for rows.Next() {
		var r Ref
		if err := rows.Scan(&r.Disk, &r.Path, &r.Size, &r.Mtime); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Forget removes a file's hash (after it was moved to the trash).
func (f *Finder) Forget(ctx context.Context, disk, path string) {
	f.DB.ExecContext(ctx, `DELETE FROM hashes WHERE disk = ? AND path = ?`, disk, path)
}

func hasDisk(g Group, disk string) bool {
	for _, c := range g.Copies {
		if c.Disk == disk {
			return true
		}
	}
	return false
}

func parent(p string) string {
	d := filepath.ToSlash(filepath.Dir(p))
	if d == "." {
		return ""
	}
	return d
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
