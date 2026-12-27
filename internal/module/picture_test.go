package module

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func pngOf(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// clear16 is a picture a PNG needs 16 bits a colour, and alpha, for.
type clear16 struct{ image.Rectangle }

func (clear16) ColorModel() color.Model { return color.NRGBA64Model }
func (c clear16) Bounds() image.Rectangle {
	return c.Rectangle
}
func (clear16) At(x, y int) color.Color { return color.NRGBA64{A: 1} }

func TestAsCoverMemory(t *testing.T) {
	// 40 million pixels of 8 bytes: 320 MB for one.
	if _, err := AsCover(pngOf(t, clear16{image.Rect(0, 0, 5000, 5000)}), 600, 600); err != ErrPicture {
		t.Fatal("a picture that needs 200 MB:", err)
	}
	if _, err := AsCover(pngOf(t, clear16{image.Rect(0, 0, 500, 500)}), 600, 600); err != nil {
		t.Fatal(err)
	}
	b := pngOf(t, image.NewNRGBA(image.Rect(0, 0, 6000, 5000))) // 120 MB
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	var top atomic.Uint64
	stop := make(chan struct{})
	var watch, wg sync.WaitGroup
	watch.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				top.Store(max(top.Load(), m.HeapAlloc))
			}
		}
	})
	for range 6 {
		wg.Go(func() {
			if _, err := AsCover(b, 600, 600); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	close(stop)
	watch.Wait()
	// All at once would be 720 MB. What is no longer used can still count.
	if used := int64(top.Load()-min(top.Load(), before.HeapAlloc)) >> 20; used > 450 {
		t.Fatalf("%d MB for six covers", used)
	}
}
