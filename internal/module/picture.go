package module

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif" // what covers come as
	"image/jpeg"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const maxPixels = 40_000_000

// ErrPicture is why AsCover made nothing of a picture.
var ErrPicture = errors.New("not a picture that can be a cover")

// AsCover makes a picture from elsewhere into a JPEG of our own, not bigger
// than wide × high.
func AsCover(b []byte, wide, high int) ([]byte, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, ErrPicture
	}
	if c.Width < 20 || c.Height < 20 || c.Width*c.Height > maxPixels { // 1×1 stands for "none"
		return nil, ErrPicture
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, ErrPicture
	}
	scale := min(1, float64(wide)/float64(c.Width), float64(high)/float64(c.Height))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(c.Width)*scale)), max(1, int(float64(c.Height)*scale))))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85})
	return buf.Bytes(), err
}
