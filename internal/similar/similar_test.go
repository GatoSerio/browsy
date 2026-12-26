package similar

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/index"
)

// scene draws a gradient with a few shapes; seed changes the picture.
func scene(w, h int, seed float64) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			v := 128 + 100*math.Sin(fx*6*seed+fy*3) + 20*math.Cos(fy*9*seed)
			img.Set(x, y, color.RGBA{uint8(max(0, min(255, v))), uint8(fx * 255), uint8(fy * 200), 255})
		}
	}
	return img
}

func writeJPEG(t *testing.T, p string, img image.Image, q int) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
}

// resize is a nearest-neighbour resize, enough to make a "smaller copy".
func resize(src image.Image, w, h int) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dst.Set(x, y, src.At(b.Min.X+x*b.Dx()/w, b.Min.Y+y*b.Dy()/h))
		}
	}
	return dst
}

func TestDHash(t *testing.T) {
	a := scene(400, 300, 1)
	small := resize(a, 200, 150)
	other := scene(400, 300, 2.7)
	if d := Distance(DHash(a), DHash(small)); d > 3 {
		t.Fatalf("resized copy differs by %d bits", d)
	}
	if d := Distance(DHash(a), DHash(other)); d < 10 {
		t.Fatalf("different picture only %d bits apart", d)
	}
}

// fileThumbs uses the image itself as its thumbnail (all test images are JPEG).
type fileThumbs struct{}

func (fileThumbs) Get(_ context.Context, abs string, _ fs.FileInfo, _ int) (string, string, error) {
	return abs, "", nil
}

type nopProgress struct{}

func (nopProgress) SetTotals(int64, int64) {}
func (nopProgress) Add(int64, bool)        {}

func TestScanAndGroups(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "disks")
	a := scene(400, 300, 1)
	writeJPEG(t, filepath.Join(root, "media", "a.jpg"), a, 95)
	writeJPEG(t, filepath.Join(root, "media", "a-small.jpg"), resize(a, 200, 150), 70)
	writeJPEG(t, filepath.Join(root, "backup", "a-copy.jpg"), a, 80)
	writeJPEG(t, filepath.Join(root, "backup", "other.jpg"), scene(400, 300, 2.7), 90)
	os.WriteFile(filepath.Join(root, "backup", "broken.jpg"), []byte("not an image"), 0o644)

	d, err := db.Open(filepath.Join(base, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	ix := index.New(d, root, false, time.Hour)
	for _, disk := range []string{"media", "backup"} {
		if err := ix.ScanDisk(ctx, disk); err != nil {
			t.Fatal(err)
		}
	}
	f := &Finder{DB: d, Root: root, Thumbs: fileThumbs{}}
	hashed, failed, err := f.Scan(ctx, []string{"media", "backup"}, nopProgress{})
	if err != nil || hashed != 4 || failed != 1 {
		t.Fatalf("scan: hashed %d failed %d err %v", hashed, failed, err)
	}
	// A second scan only retries the unreadable file.
	if hashed, failed, _ := f.Scan(ctx, []string{"media", "backup"}, nopProgress{}); hashed != 0 || failed != 1 {
		t.Fatalf("rescan hashed %d failed %d", hashed, failed)
	}

	res, err := f.Groups(ctx, Query{Disks: []string{"media", "backup"}, Threshold: 5})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || len(res.Groups[0].Images) != 3 || res.Images != 5 || res.Hashed != 4 || res.Unreadable != 1 {
		t.Fatalf("groups: %+v", res)
	}
	g := res.Groups[0]
	if g.Images[0].Path != "a.jpg" || g.Images[0].Distance != 0 {
		t.Fatalf("largest first: %+v", g.Images)
	}
	// Only the disks asked for.
	res, _ = f.Groups(ctx, Query{Disks: []string{"backup"}, Threshold: 5})
	if res.Total != 0 {
		t.Fatalf("backup only: %+v", res)
	}
	// A changed file's old hash is ignored until it is hashed again.
	writeJPEG(t, filepath.Join(root, "media", "a-small.jpg"), scene(200, 150, 2.7), 70)
	ix.ScanDisk(ctx, "media")
	res, _ = f.Groups(ctx, Query{Disks: []string{"media", "backup"}, Threshold: 5})
	if res.Total != 1 || len(res.Groups[0].Images) != 2 {
		t.Fatalf("after change: %+v", res.Groups)
	}
}
