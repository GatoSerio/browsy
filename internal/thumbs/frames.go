package thumbs

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/GatoSerio/browsy/internal/index"
)

// FrameCount is how many frames a video's strip holds: moving the mouse
// across a video's thumbnail shows them in turn.
const FrameCount = 10

// frameWidth is each frame's width in the strip, in pixels.
const frameWidth = 192

// HasFFmpeg reports whether video frames can be made at all.
func (t *Thumbs) HasFFmpeg() bool { return t.ffmpeg != "" }

// Frames returns the path of a cached JPEG strip of FrameCount frames
// taken evenly through a video, side by side, making it first if needed.
func (t *Thumbs) Frames(ctx context.Context, abs string, info fs.FileInfo) (string, string, error) {
	if t.ffmpeg == "" || index.Kind(info.Name(), false) != "video" {
		return "", "", ErrNoThumb
	}
	k := key(abs, info, -FrameCount)
	out := filepath.Join(t.dir, k[:2], k+"-frames.jpg")
	if err := t.cached(ctx, k, out, func(gctx context.Context, tmp string) error {
		return t.frames(gctx, abs, tmp)
	}); err != nil {
		return "", "", err
	}
	return out, k, nil
}

var durationRE = regexp.MustCompile(`Duration:\s*(\d+):(\d\d):(\d\d(?:\.\d+)?)`)

// duration asks ffmpeg how long a video is (it says so while failing for
// want of an output file).
func (t *Thumbs) duration(ctx context.Context, abs string) (float64, error) {
	in := ffmpegIn(abs)
	if in == nil {
		return 0, errors.New("unsupported format")
	}
	args := append([]string{"-hide_banner"}, in...)
	out, _ := exec.CommandContext(ctx, t.ffmpeg, args...).CombinedOutput()
	m := durationRE.FindSubmatch(out)
	if m == nil {
		return 0, errors.New("unknown duration")
	}
	h, _ := strconv.Atoi(string(m[1]))
	mi, _ := strconv.Atoi(string(m[2]))
	s, _ := strconv.ParseFloat(string(m[3]), 64)
	d := float64(h*3600+mi*60) + s
	if d <= 0 {
		return 0, errors.New("unknown duration")
	}
	return d, nil
}

func (t *Thumbs) frames(ctx context.Context, abs, out string) error {
	in := ffmpegIn(abs)
	if in == nil || looksLikePlaylist(abs) {
		return ErrNoThumb
	}
	d, err := t.duration(ctx, abs)
	if err != nil {
		return err
	}
	dir := filepath.Dir(out)
	var strip *image.RGBA
	var last image.Image
	for i := 0; i < FrameCount; i++ {
		at := d * (float64(i) + 0.5) / FrameCount
		tmp := filepath.Join(dir, fmt.Sprintf("tmp-frame-%d-%s", i, filepath.Base(out)))
		args := append([]string{"-v", "error", "-ss", strconv.FormatFloat(at, 'f', 2, 64)}, in...)
		args = append(args, "-frames:v", "1", "-vf", fmt.Sprintf("scale=%d:-2", frameWidth), "-y", tmp)
		var img image.Image
		if err := run(ctx, t.ffmpeg, args...); err == nil {
			img = decodeJPEG(tmp)
		}
		os.Remove(tmp)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if img == nil {
			img = last // a frame that can't be had: the one before again
		}
		if img == nil {
			continue
		}
		if strip == nil {
			b := img.Bounds()
			if b.Dx() <= 0 || b.Dy() <= 0 || b.Dy() > 4*frameWidth {
				return errors.New("odd frame size")
			}
			strip = image.NewRGBA(image.Rect(0, 0, b.Dx()*FrameCount, b.Dy()))
			// Frames before the first good one repeat it.
			for j := 0; j < i; j++ {
				draw.Draw(strip, image.Rect(j*b.Dx(), 0, (j+1)*b.Dx(), b.Dy()), img, b.Min, draw.Src)
			}
		}
		w := strip.Bounds().Dx() / FrameCount
		draw.Draw(strip, image.Rect(i*w, 0, (i+1)*w, strip.Bounds().Dy()), img, img.Bounds().Min, draw.Src)
		last = img
	}
	if strip == nil {
		return ErrNoThumb
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	err = jpeg.Encode(f, strip, &jpeg.Options{Quality: 78})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

const (
	longVideo = 10 * 60 // seconds
	tooDark   = 40      // of 255
)

// telling makes the picture of a film or an episode from well inside it: they
// begin with logos on black. The first frame that isn't dark will do.
func (t *Thumbs) telling(ctx context.Context, abs string, d float64, scale, out string) bool {
	tmp := filepath.Join(filepath.Dir(out), "tmp-telling-"+filepath.Base(out))
	defer os.Remove(tmp)
	best := -1.0
	for _, part := range []float64{0.1, 0.25, 0.45} {
		args := append([]string{"-v", "error", "-ss", strconv.FormatFloat(d*part, 'f', 2, 64)}, ffmpegIn(abs)...)
		if run(ctx, t.ffmpeg, append(args, "-frames:v", "1", "-vf", scale, "-y", tmp)...) != nil {
			continue
		}
		img := decodeJPEG(tmp)
		if img == nil {
			continue
		}
		if light := brightness(img); light > best && os.Rename(tmp, out) == nil {
			best = light
		}
		if best >= tooDark {
			break
		}
	}
	return best >= 0
}

// brightness is how light a picture is on average, 0 to 255.
func brightness(img image.Image) float64 {
	b := img.Bounds()
	sum, n := 0.0, 0.0
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			sum += float64(color.GrayModel.Convert(img.At(x, y)).(color.Gray).Y)
			n++
		}
	}
	return sum / max(n, 1)
}

func decodeJPEG(p string) image.Image {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		return nil
	}
	return img
}
