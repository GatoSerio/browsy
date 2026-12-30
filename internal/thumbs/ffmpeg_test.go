package thumbs

import (
	"context"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func needFFmpeg(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not on PATH")
	}
}

func makeSample(t *testing.T, out string, args ...string) {
	t.Helper()
	all := append([]string{"-v", "error"}, args...)
	if b, err := exec.Command("ffmpeg", append(all, "-y", out)...).CombinedOutput(); err != nil {
		t.Fatalf("making %s: %v %s", out, err, b)
	}
}

// A DASH manifest hidden behind a comment, named .mp4, pointing at a video
// on another disk: its frames must never become the thumbnail or strip.
func TestFFmpegDoesNotFollowHiddenManifest(t *testing.T) {
	needFFmpeg(t)
	tmp := t.TempDir()
	other := filepath.Join(tmp, "otherdisk")
	mine := filepath.Join(tmp, "mydisk")
	os.MkdirAll(other, 0o755)
	os.MkdirAll(mine, 0o755)
	secret := filepath.Join(other, "private.mp4")
	makeSample(t, secret, "-f", "lavfi", "-i", "color=c=red:s=320x240:d=10", "-pix_fmt", "yuv420p", "-c:v", "mpeg4")
	manifest := fmt.Sprintf(`<!-- x -->
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" profiles="urn:mpeg:dash:profile:isoff-on-demand:2011" type="static" mediaPresentationDuration="PT10S" minBufferTime="PT1S">
<Period><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1000" width="320" height="240">
<BaseURL>file:%s</BaseURL></Representation></AdaptationSet></Period></MPD>
`, secret)
	// Also padded past the old 1 KB look-ahead, and under other names.
	pad := "<!-- " + strings.Repeat("x", 2000) + " -->\n"
	for _, name := range []string{"holiday.mp4", "holiday.mkv", "song.mp3", "padded.mp4", "noext"} {
		body := manifest
		if name == "padded.mp4" {
			body = pad + manifest
		}
		evil := filepath.Join(mine, name)
		os.WriteFile(evil, []byte(body), 0o644)
		th := New(filepath.Join(tmp, "cache-"+name), 2)
		info, _ := os.Stat(evil)
		if p, _, err := th.Get(context.Background(), evil, info, 256); err == nil {
			t.Errorf("%s: thumbnail made from a manifest: %s", name, p)
		}
		if p, _, err := th.Frames(context.Background(), evil, info); err == nil {
			t.Errorf("%s: frame strip made from a manifest: %s", name, p)
		}
		// Even without the playlist check, the format is never guessed.
		if in := ffmpegIn(evil); in != nil {
			out := filepath.Join(tmp, "direct-"+name+".jpg")
			args := append([]string{"-v", "error"}, in...)
			if exec.Command("ffmpeg", append(args, "-frames:v", "1", "-y", out)...).Run() == nil {
				t.Errorf("%s: ffmpeg read the manifest as %v", name, in)
			}
		}
	}
}

func TestLooksLikePlaylistAnywhere(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"comment.mp4": "<!-- hi -->\n<mpd></mpd>",
		"late.mkv":    strings.Repeat("0", 3000) + "#EXTM3U\n",
		"smil.mp3":    "junk <SMIL>",
		"pls.mp3":     "x\n[Playlist]\n",
		"concat.mp4":  "\x00\x00ffconcat version 1.0",
	} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o644)
		if !looksLikePlaylist(p) {
			t.Errorf("%s not caught", name)
		}
	}
}

// Ordinary videos, songs with cover art and pictures still get thumbnails
// and frame strips.
func TestFFmpegThumbnailsStillWork(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	src := []string{"-f", "lavfi", "-i", "testsrc=s=320x240:d=4:r=10"}
	makeSample(t, filepath.Join(dir, "clip.mp4"), append(src, "-pix_fmt", "yuv420p", "-c:v", "mpeg4")...)
	makeSample(t, filepath.Join(dir, "clip.mkv"), append(src, "-pix_fmt", "yuv420p", "-c:v", "mpeg4")...)
	makeSample(t, filepath.Join(dir, "clip.avi"), append(src, "-c:v", "mpeg4")...)
	makeSample(t, filepath.Join(dir, "cover.png"), "-f", "lavfi", "-i", "testsrc=s=200x200:d=1", "-frames:v", "1")
	makeSample(t, filepath.Join(dir, "photo.jpg"), "-f", "lavfi", "-i", "testsrc=s=200x200:d=1", "-frames:v", "1")
	makeSample(t, filepath.Join(dir, "song.mp3"), "-f", "lavfi", "-i", "sine=d=2", "-i", filepath.Join(dir, "cover.png"),
		"-map", "0", "-map", "1", "-c:a", "libmp3lame", "-c:v", "png", "-id3v2_version", "3", "-disposition:v", "attached_pic")

	th := New(filepath.Join(dir, "cache"), 2)
	th.vips = "" // exercise ffmpeg for pictures too
	for _, name := range []string{"clip.mp4", "clip.mkv", "clip.avi", "song.mp3", "cover.png", "photo.jpg"} {
		abs := filepath.Join(dir, name)
		info, _ := os.Stat(abs)
		p, _, err := th.Get(context.Background(), abs, info, 256)
		if err != nil {
			t.Errorf("%s: no thumbnail: %v", name, err)
			continue
		}
		f, _ := os.Open(p)
		if _, err := jpeg.Decode(f); err != nil {
			t.Errorf("%s: bad thumbnail: %v", name, err)
		}
		f.Close()
	}
	for _, name := range []string{"clip.mp4", "clip.mkv"} {
		abs := filepath.Join(dir, name)
		info, _ := os.Stat(abs)
		if _, _, err := th.Frames(context.Background(), abs, info); err != nil {
			t.Errorf("%s: no frame strip: %v", name, err)
		}
	}
}

// A film begins with logos on black: its picture comes from further in.
func TestFilmPicture(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	abs := filepath.Join(dir, "film.mkv")
	// 1000 seconds: black for the first 200, then white.
	makeSample(t, abs, "-f", "lavfi", "-i", "color=black:s=64x36:d=200:r=1", "-f", "lavfi", "-i", "color=white:s=64x36:d=800:r=1",
		"-filter_complex", "[0][1]concat=n=2", "-pix_fmt", "yuv420p", "-c:v", "mpeg4", "-g", "10")
	info, _ := os.Stat(abs)
	p, _, err := New(filepath.Join(dir, "cache"), 2).Get(context.Background(), abs, info, 256)
	if err != nil {
		t.Fatal(err)
	}
	if light := brightness(decodeJPEG(p)); light < 200 {
		t.Fatal("dark:", light)
	}
}
