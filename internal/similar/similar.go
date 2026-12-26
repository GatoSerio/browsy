// Package similar finds images that look alike: resized, re-saved or lightly
// edited copies that are not byte-for-byte duplicates.
//
// Each image gets a 64-bit difference hash (dHash) computed from its 256 px
// thumbnail, so every format the thumbnailer reads (HEIC, RAW, ...) works.
// Two images are similar when their hashes differ in only a few bits.
package similar

import (
	"context"
	"database/sql"
	"errors"
	"image"
	_ "image/jpeg"
	"io/fs"
	"math/bits"
	"os"
	"sort"
	"strings"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
)

// Thumbnailer makes a JPEG thumbnail and returns its path.
type Thumbnailer interface {
	Get(ctx context.Context, abs string, info fs.FileInfo, size int) (string, string, error)
}

type Progress interface {
	SetTotals(files, bytes int64)
	Add(bytes int64, fileDone bool)
}

type Finder struct {
	DB           *sql.DB
	Root         string
	RequireMount bool
	Thumbs       Thumbnailer
}

// MaxDistance is the largest threshold Groups accepts. The bucket search
// below finds every pair within 7 bits.
const MaxDistance = 7

func diskArgs(list []string) (string, []any) {
	args := make([]any, len(list))
	for i, d := range list {
		args[i] = d
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(list)), ","), args
}

// Scan hashes the images on the given disks that have no current hash.
// Images that could not be read before are tried again (the thumbnailer
// remembers its own failures, so that is cheap).
func (f *Finder) Scan(ctx context.Context, diskNames []string, prog Progress) (hashed, failed int, err error) {
	if len(diskNames) == 0 {
		return 0, 0, nil
	}
	ph, args := diskArgs(diskNames)
	rows, err := f.DB.QueryContext(ctx, `SELECT fl.disk, fl.path, fl.size, fl.mtime FROM files fl
		LEFT JOIN image_hashes h ON h.disk = fl.disk AND h.path = fl.path
		WHERE fl.kind = 'image' AND fl.size > 0 AND fl.disk IN (`+ph+`)
		  AND (h.path IS NULL OR h.size != fl.size OR h.mtime != fl.mtime OR h.dhash IS NULL)
		ORDER BY fl.disk, fl.path`, args...)
	if err != nil {
		return 0, 0, err
	}
	type item struct {
		disk, path  string
		size, mtime int64
	}
	var todo []item
	var total int64
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.disk, &it.path, &it.size, &it.mtime); err != nil {
			rows.Close()
			return 0, 0, err
		}
		todo = append(todo, it)
		total += it.size
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	prog.SetTotals(int64(len(todo)), total)
	f.prune(ctx, ph, args)

	mounted := map[string]bool{}
	for _, it := range todo {
		if err := ctx.Err(); err != nil {
			return hashed, failed, err
		}
		root := disks.Dir(f.Root, it.disk)
		ok, seen := mounted[it.disk]
		if !seen {
			ok = !f.RequireMount || disks.IsMountPoint(root)
			mounted[it.disk] = ok
		}
		var hash sql.NullInt64
		if ok {
			if h, err := f.hashFile(ctx, root, it.path, it.size, it.mtime); err == nil {
				hash = sql.NullInt64{Int64: int64(h), Valid: true}
				hashed++
			} else if ctx.Err() != nil {
				return hashed, failed, ctx.Err()
			} else {
				failed++
			}
			if _, err := f.DB.ExecContext(ctx, `INSERT INTO image_hashes(disk, path, size, mtime, dhash) VALUES (?,?,?,?,?)
				ON CONFLICT(disk, path) DO UPDATE SET size = excluded.size, mtime = excluded.mtime, dhash = excluded.dhash`,
				it.disk, it.path, it.size, it.mtime, hash); err != nil {
				return hashed, failed, err
			}
		}
		prog.Add(it.size, true)
	}
	return hashed, failed, nil
}

// prune drops hashes of images that are no longer in the index.
func (f *Finder) prune(ctx context.Context, ph string, args []any) {
	f.DB.ExecContext(ctx, `DELETE FROM image_hashes WHERE disk IN (`+ph+`)
		AND NOT EXISTS (SELECT 1 FROM files fl WHERE fl.disk = image_hashes.disk AND fl.path = image_hashes.path)`, args...)
}

var errChanged = errors.New("file changed since it was indexed")

func (f *Finder) hashFile(ctx context.Context, root, rel string, size, mtime int64) (uint64, error) {
	abs, err := fsx.Resolve(root, rel)
	if err != nil {
		return 0, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return 0, err
	}
	if info.Size() != size || info.ModTime().Unix() != mtime {
		return 0, errChanged
	}
	thumb, _, err := f.Thumbs.Get(ctx, abs, info, 256)
	if err != nil {
		return 0, err
	}
	fh, err := os.Open(thumb)
	if err != nil {
		return 0, err
	}
	defer fh.Close()
	img, _, err := image.Decode(fh)
	if err != nil {
		return 0, err
	}
	return DHash(img), nil
}

// DHash computes a difference hash: the image is shrunk to 9×8 gray cells
// and each bit says whether a cell is brighter than its right neighbour.
func DHash(img image.Image) uint64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return 0
	}
	var cells [8][9]float64
	var counts [8][9]float64
	// Average every pixel into its cell (box filter), sampling large images.
	step := max(1, min(w, h)/64)
	for y := b.Min.Y; y < b.Max.Y; y += step {
		cy := (y - b.Min.Y) * 8 / h
		for x := b.Min.X; x < b.Max.X; x += step {
			cx := (x - b.Min.X) * 9 / w
			r, g, bl, _ := img.At(x, y).RGBA()
			cells[cy][cx] += 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(bl)
			counts[cy][cx]++
		}
	}
	var hash uint64
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			a := cells[y][x] / max(counts[y][x], 1)
			c := cells[y][x+1] / max(counts[y][x+1], 1)
			hash <<= 1
			if a > c {
				hash |= 1
			}
		}
	}
	return hash
}

func Distance(a, b uint64) int { return bits.OnesCount64(a ^ b) }

// ---- groups ----

type Image struct {
	Disk  string `json:"disk"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	// Distance from the group's first image, in bits (0 = looks identical).
	Distance int `json:"distance"`
}

type Group struct {
	Images      []Image `json:"images"`
	MaxDistance int     `json:"maxDistance"`
	Bytes       int64   `json:"bytes"` // total size of the group
}

type Result struct {
	Groups     []Group `json:"groups"`
	Total      int     `json:"total"`
	Images     int64   `json:"images"`     // images on these disks
	Hashed     int64   `json:"hashed"`     // with a current hash
	Unreadable int64   `json:"unreadable"` // could not be decoded
}

type Query struct {
	Disks     []string
	Threshold int // bits, 0..MaxDistance
	Limit     int
	Offset    int
}

// Groups clusters similar images. Images with equal hashes are merged
// first, then distinct hashes are compared within buckets: split into eight
// bytes, two hashes at most 7 bits apart share at least one byte exactly.
func (f *Finder) Groups(ctx context.Context, q Query) (*Result, error) {
	res := &Result{Groups: []Group{}}
	if len(q.Disks) == 0 {
		return res, nil
	}
	q.Threshold = min(max(q.Threshold, 0), MaxDistance)
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	ph, args := diskArgs(q.Disks)
	if err := f.DB.QueryRowContext(ctx, `SELECT COUNT(*),
			COALESCE(SUM(h.path IS NOT NULL AND h.size = fl.size AND h.mtime = fl.mtime AND h.dhash IS NOT NULL), 0),
			COALESCE(SUM(h.path IS NOT NULL AND h.size = fl.size AND h.mtime = fl.mtime AND h.dhash IS NULL), 0)
		FROM files fl LEFT JOIN image_hashes h ON h.disk = fl.disk AND h.path = fl.path
		WHERE fl.kind = 'image' AND fl.size > 0 AND fl.disk IN (`+ph+`)`, args...).Scan(&res.Images, &res.Hashed, &res.Unreadable); err != nil {
		return nil, err
	}

	// Only hashes of the indexed version of each file.
	rows, err := f.DB.QueryContext(ctx, `SELECT h.disk, h.path, h.size, h.mtime, h.dhash FROM image_hashes h
		JOIN files fl ON fl.disk = h.disk AND fl.path = h.path AND fl.size = h.size AND fl.mtime = h.mtime
		WHERE h.dhash IS NOT NULL AND h.disk IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	byHash := map[uint64][]Image{}
	for rows.Next() {
		var im Image
		var h int64
		if err := rows.Scan(&im.Disk, &im.Path, &im.Size, &im.Mtime, &h); err != nil {
			rows.Close()
			return nil, err
		}
		byHash[uint64(h)] = append(byHash[uint64(h)], im)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	hashes := make([]uint64, 0, len(byHash))
	for h := range byHash {
		hashes = append(hashes, h)
	}
	sort.Slice(hashes, func(i, j int) bool { return hashes[i] < hashes[j] })
	parent := make([]int, len(hashes))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	if q.Threshold > 0 {
		for part := 0; part < 8; part++ {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			shift := uint(part * 8)
			buckets := map[uint8][]int{}
			for i, h := range hashes {
				k := uint8(h >> shift)
				buckets[k] = append(buckets[k], i)
			}
			for _, b := range buckets {
				// A huge bucket means a degenerate hash (flat images); cap the
				// work rather than compare every pair.
				if len(b) > 4000 {
					b = b[:4000]
				}
				for x := 0; x < len(b); x++ {
					for y := x + 1; y < len(b); y++ {
						if Distance(hashes[b[x]], hashes[b[y]]) <= q.Threshold {
							if a, c := find(b[x]), find(b[y]); a != c {
								parent[a] = c
							}
						}
					}
				}
			}
		}
	}
	clusters := map[int][]int{}
	for i := range hashes {
		r := find(i)
		clusters[r] = append(clusters[r], i)
	}
	for _, members := range clusters {
		var n int
		for _, m := range members {
			n += len(byHash[hashes[m]])
		}
		if n < 2 {
			continue
		}
		type withHash struct {
			im Image
			h  uint64
		}
		var all []withHash
		var g Group
		for _, m := range members {
			for _, im := range byHash[hashes[m]] {
				all = append(all, withHash{im, hashes[m]})
				g.Bytes += im.Size
			}
		}
		// The first image is the largest file (usually the original).
		sort.Slice(all, func(i, j int) bool {
			a, b := all[i].im, all[j].im
			if a.Size != b.Size {
				return a.Size > b.Size
			}
			return a.Disk+"/"+a.Path < b.Disk+"/"+b.Path
		})
		for _, x := range all {
			x.im.Distance = Distance(all[0].h, x.h)
			g.MaxDistance = max(g.MaxDistance, x.im.Distance)
			g.Images = append(g.Images, x.im)
		}
		if len(g.Images) > 50 {
			g.Images = g.Images[:50]
		}
		res.Groups = append(res.Groups, g)
	}
	// Biggest groups (by bytes) first.
	sort.Slice(res.Groups, func(i, j int) bool {
		if res.Groups[i].Bytes != res.Groups[j].Bytes {
			return res.Groups[i].Bytes > res.Groups[j].Bytes
		}
		return res.Groups[i].Images[0].Path < res.Groups[j].Images[0].Path
	})
	res.Total = len(res.Groups)
	if q.Offset >= len(res.Groups) {
		res.Groups = []Group{}
	} else {
		res.Groups = res.Groups[q.Offset:min(len(res.Groups), q.Offset+q.Limit)]
	}
	return res, nil
}
