// Package thumbs makes and caches JPEG thumbnails with external tools:
// libvips for images (including HEIC and camera RAW), ffmpeg for video frames
// and audio cover art, and poppler for the first page of PDFs.
package thumbs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/GatoSerio/browsy/internal/index"
)

// Sizes clients may ask for: grid thumbnails and a large fallback preview
// for formats browsers cannot show (HEIC, TIFF, RAW).
var Sizes = map[int]bool{256: true, 600: true, 1600: true}

var ErrNoThumb = errors.New("no thumbnail for this file")

type Thumbs struct {
	dir    string
	sem    chan struct{}
	group  singleflight.Group
	vips   string
	ffmpeg string
	pdf    string
}

func New(cacheDir string, workers int) *Thumbs {
	// vipsthumbnail resolves a relative output path against the input
	// image's folder, so the cache path must be absolute.
	if abs, err := filepath.Abs(cacheDir); err == nil {
		cacheDir = abs
	}
	t := &Thumbs{dir: cacheDir, sem: make(chan struct{}, workers)}
	t.vips, _ = exec.LookPath("vipsthumbnail")
	t.ffmpeg, _ = exec.LookPath("ffmpeg")
	t.pdf, _ = exec.LookPath("pdftoppm")
	slog.Info("thumbnails", "vips", t.vips != "", "ffmpeg", t.ffmpeg != "", "pdftoppm", t.pdf != "")
	return t
}

// Supported reports whether a thumbnail can be made for this kind of file.
func (t *Thumbs) Supported(name string) bool {
	if isBook(name) {
		return t.vips != "" || t.ffmpeg != ""
	}
	switch index.Kind(name, false) {
	case "image":
		return t.vips != "" || t.ffmpeg != ""
	case "video", "audio":
		return t.ffmpeg != ""
	case "pdf":
		return t.pdf != ""
	}
	return false
}

// key changes whenever the file changes, so stale thumbnails are never served.
func key(abs string, info fs.FileInfo, size int) string {
	id := fmt.Sprintf("%s\x00%d\x00%d\x00%d", abs, info.Size(), info.ModTime().UnixNano(), size)
	// A music tagger can change a song's cover and put its date back, with
	// the size the same too: only this date tells.
	if st, ok := info.Sys().(*syscall.Stat_t); ok && index.Kind(info.Name(), false) == "audio" {
		id += fmt.Sprintf("\x00%d", st.Ctim.Nano())
	}
	if size > 0 && index.Kind(info.Name(), false) == "video" {
		id += "\x00telling" // the ones made before were of the first seconds
	}
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:16])
}

// Get returns the path of a cached thumbnail, making it first if needed.
func (t *Thumbs) Get(ctx context.Context, abs string, info fs.FileInfo, size int) (string, string, error) {
	if !Sizes[size] || !t.Supported(info.Name()) {
		return "", "", ErrNoThumb
	}
	k := key(abs, info, size)
	out := filepath.Join(t.dir, k[:2], k+".jpg")
	if err := t.cached(ctx, k, out, func(gctx context.Context, tmp string) error {
		return t.generate(gctx, abs, info.Name(), size, tmp)
	}); err != nil {
		return "", "", err
	}
	return out, k, nil
}

// pageSize is how large a page of a PDF is made, in pixels: enough to read.
const pageSize = 1200

// Page returns the path of a cached picture of one page of a PDF, from 1.
func (t *Thumbs) Page(ctx context.Context, abs string, info fs.FileInfo, page int) (string, error) {
	if t.pdf == "" || page < 1 || index.Kind(info.Name(), false) != "pdf" {
		return "", ErrNoThumb
	}
	k := key(abs, info, -100-page)
	out := filepath.Join(t.dir, k[:2], k+"-page.jpg")
	err := t.cached(ctx, k, out, func(gctx context.Context, tmp string) error {
		return t.pdfPage(gctx, abs, tmp, page, pageSize)
	})
	return out, err
}

func (t *Thumbs) pdfPage(ctx context.Context, abs, out string, page, size int) error {
	n := strconv.Itoa(page)
	return run(ctx, t.pdf, "-jpeg", "-jpegopt", "quality=82", "-f", n, "-l", n, "-scale-to", strconv.Itoa(size), "-singlefile", abs, strings.TrimSuffix(out, ".jpg"))
}

// cached makes out with gen once (concurrent asks wait for the same work),
// remembering failures for this exact file version.
func (t *Thumbs) cached(ctx context.Context, k, out string, gen func(ctx context.Context, tmp string) error) error {
	fail := out + ".fail"
	if _, err := os.Stat(out); err == nil {
		return nil
	}
	if _, err := os.Stat(fail); err == nil {
		return ErrNoThumb // failed before for this exact file version
	}
	work := func() (any, error) {
		select {
		case t.sem <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		defer func() { <-t.sem }()
		if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
			return nil, err
		}
		// A detached context: another request may be waiting for this result.
		gctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		tmp := filepath.Join(filepath.Dir(out), "tmp-"+filepath.Base(out))
		err := gen(gctx, tmp)
		if err == nil {
			if st, serr := os.Stat(tmp); serr != nil || st.Size() == 0 {
				err = errors.New("tool produced no image")
			}
		}
		if err != nil {
			os.Remove(tmp)
			slog.Debug("thumbnail failed", "file", out, "err", err)
			os.WriteFile(fail, nil, 0o640)
			return nil, ErrNoThumb
		}
		return nil, os.Rename(tmp, out)
	}
	for {
		_, err, _ := t.group.Do(k, work)
		// The request whose work this one waited for was cancelled (scrolled
		// past, say) before its turn came: this one still wants the picture.
		if errors.Is(err, context.Canceled) && ctx.Err() == nil {
			continue
		}
		return err
	}
}

// demuxers is the one ffmpeg input format each extension may be read as.
// ffmpeg is never left to guess a format from a file's content: some
// formats (DASH, HLS, concat, ...) make it open other files, and their
// marks can hide anywhere in the first bytes. Other extensions get no
// thumbnail from ffmpeg.
var demuxers = map[string]string{
	// Video
	".mp4": "mov", ".m4v": "mov", ".mov": "mov", ".3gp": "mov",
	".mkv": "matroska", ".webm": "matroska",
	".avi": "avi",
	".mpg": "mpeg", ".mpeg": "mpeg",
	".ts": "mpegts", ".m2ts": "mpegts", ".mts": "mpegts",
	".ogv": "ogg",
	".wmv": "asf", ".asf": "asf",
	".flv": "flv",
	// Audio (for cover art)
	".m4a": "mov", ".m4b": "mov",
	".mka": "matroska",
	".mp3": "mp3", ".flac": "flac", ".wav": "wav", ".aac": "aac",
	".ogg": "ogg", ".oga": "ogg", ".opus": "ogg",
	".wma": "asf",
	// Pictures, when libvips is missing
	".jpg": "jpeg_pipe", ".jpeg": "jpeg_pipe", ".png": "png_pipe", ".gif": "gif",
	".webp": "webp_pipe", ".bmp": "bmp_pipe", ".tif": "tiff_pipe", ".tiff": "tiff_pipe",
	".avif": "mov",
}

// ffmpegIn is how a file is given to ffmpeg: only as a local file, never
// through another protocol (http, data, ...), and read only as the format
// its extension names. It returns nil for extensions without one.
func ffmpegIn(abs string) []string {
	f, ok := demuxers[strings.ToLower(filepath.Ext(abs))]
	if !ok {
		return nil
	}
	return []string{"-protocol_whitelist", "file", "-f", f, "-i", "file:" + abs}
}

// playlistMarks are signs of files that make ffmpeg read other files or
// addresses: playlists (HLS, concat, DASH, ...) whatever their name.
var playlistMarks = [][]byte{
	[]byte("#extm3u"), []byte("ffconcat"), []byte("<mpd"), []byte("[playlist]"),
	[]byte("<smil"), []byte("#ext-x-"),
}

// looksLikePlaylist looks for playlistMarks anywhere in a file's first
// 4 KB. ffmpegIn already stops ffmpeg from guessing; this is a second
// guard.
func looksLikePlaylist(abs string) bool {
	f, err := os.Open(abs)
	if err != nil {
		return true
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, _ := io.ReadFull(f, head)
	head = bytes.ToLower(head[:n])
	if bytes.HasPrefix(bytes.TrimLeft(head, "\xef\xbb\xbf \t\r\n"), []byte("<?xml")) {
		return true
	}
	for _, m := range playlistMarks {
		if bytes.Contains(head, m) {
			return true
		}
	}
	return false
}

func (t *Thumbs) generate(ctx context.Context, abs, name string, size int, out string) error {
	s := strconv.Itoa(size)
	scale := fmt.Sprintf("scale='min(%d,iw)':'min(%d,ih)':force_original_aspect_ratio=decrease", size, size)
	kind := index.Kind(name, false)
	if isBook(name) {
		// The cover, taken out of the zip, is then made smaller as a picture.
		cover, err := coverFile(abs, name, filepath.Dir(out))
		if err != nil {
			return err
		}
		defer os.Remove(cover)
		abs, kind = cover, "image"
	}
	if (kind == "video" || kind == "audio" || (kind == "image" && t.vips == "")) && looksLikePlaylist(abs) {
		return ErrNoThumb
	}
	in := ffmpegIn(abs)
	if in == nil && (kind == "video" || kind == "audio" || (kind == "image" && t.vips == "")) {
		return ErrNoThumb
	}
	ff := func(pre []string, post ...string) error {
		args := append(append([]string{"-v", "error"}, pre...), in...)
		return run(ctx, t.ffmpeg, append(args, post...)...)
	}
	switch kind {
	case "image":
		if t.vips != "" {
			// "[0]" reads the first page/frame; shrink-on-load keeps huge photos fast.
			return run(ctx, t.vips, abs+"[0]", "--size", s+"x"+s+">", "-o", out+"[Q=82,strip]")
		}
		return ff(nil, "-frames:v", "1", "-vf", scale, "-y", out)
	case "video":
		if d, err := t.duration(ctx, abs); err == nil && d >= longVideo && t.telling(ctx, abs, d, scale, out) {
			return nil
		}
		// A frame a few seconds in is usually more telling than the first one.
		if err := ff([]string{"-ss", "3"}, "-frames:v", "1", "-vf", scale, "-y", out); err == nil {
			if st, err := os.Stat(out); err == nil && st.Size() > 0 {
				return nil
			}
		}
		return ff(nil, "-frames:v", "1", "-vf", scale, "-y", out)
	case "audio":
		return ff(nil, "-an", "-frames:v", "1", "-vf", scale, "-y", out)
	case "pdf":
		return t.pdfPage(ctx, abs, out, 1, size)
	}
	return ErrNoThumb
}

func run(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = nil
	// libvips: refuse loaders not meant for untrusted files (ImageMagick and
	// others), whatever the file claims to be.
	cmd.Env = append(os.Environ(), "VIPS_BLOCK_UNTRUSTED=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(bin), err, truncate(string(out), 300))
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Prune deletes cached thumbnails not used for maxAge, keeping the cache small.
// Serving a thumbnail refreshes its modification time.
func (t *Thumbs) Prune(maxAge time.Duration) {
	cutoff := time.Now().Add(-maxAge)
	var removed int
	filepath.WalkDir(t.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cutoff) {
			if os.Remove(p) == nil {
				removed++
			}
		}
		return nil
	})
	if removed > 0 {
		slog.Info("thumbnails pruned", "removed", removed)
	}
}

// Touch marks a thumbnail as recently used (at most once a day per file).
func Touch(p string) {
	if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) > 24*time.Hour {
		now := time.Now()
		os.Chtimes(p, now, now)
	}
}
