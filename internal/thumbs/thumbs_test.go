package thumbs

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestLooksLikePlaylist(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"hls.mp4":    "#EXTM3U\n#EXT-X-VERSION:3\nfile:///data/browsy.db\n",
		"concat.mkv": "ffconcat version 1.0\nfile /etc/passwd\n",
		"bom.mp3":    "\xef\xbb\xbf  #extm3u\nhttp://example.org/x\n",
		"dash.mp4":   "<?xml version=\"1.0\"?><MPD></MPD>",
	} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o644)
		if !looksLikePlaylist(p) {
			t.Errorf("%s not caught", name)
		}
	}
	p := filepath.Join(dir, "real.mp4")
	os.WriteFile(p, []byte("\x00\x00\x00\x18ftypmp42"), 0o644)
	if looksLikePlaylist(p) {
		t.Error("a real video refused")
	}
}

func TestNaturalOrder(t *testing.T) {
	names := []string{"p10.jpg", "p2.jpg", "P1.jpg", "p02b.jpg", "cover.jpg"}
	sort.Slice(names, func(i, j int) bool { return naturalLess(names[i], names[j]) })
	if got := strings.Join(names, " "); got != "cover.jpg P1.jpg p2.jpg p02b.jpg p10.jpg" {
		t.Fatal(got)
	}
}

func TestBookCovers(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, files map[string]string) string {
		p := filepath.Join(dir, name)
		f, _ := os.Create(p)
		z := zip.NewWriter(f)
		for n, body := range files {
			w, _ := z.Create(n)
			w.Write([]byte(body))
		}
		z.Close()
		f.Close()
		return p
	}
	cbz := write("c.cbz", map[string]string{"x/p10.jpg": "ten", "x/p2.jpg": "two", "__MACOSX/._p1.jpg": "junk", "info.txt": "no"})
	got, err := coverFile(cbz, "c.cbz", dir)
	if b, _ := os.ReadFile(got); err != nil || string(b) != "two" {
		t.Fatalf("comic: %q %v", b, err)
	}
	epub := write("b.epub", map[string]string{
		"META-INF/container.xml":   `<container><rootfiles><rootfile full-path="OEBPS/c.opf"/></rootfiles></container>`,
		"OEBPS/c.opf":              `<package><metadata><meta name="cover" content="cv"/></metadata><manifest><item id="x" href="img/a.png" media-type="image/png"/><item id="cv" href="img/front%20page.jpg" media-type="image/jpeg"/></manifest></package>`,
		"OEBPS/img/front page.jpg": "front",
		"OEBPS/img/a.png":          "a",
	})
	got, err = coverFile(epub, "b.epub", dir)
	if b, _ := os.ReadFile(got); err != nil || string(b) != "front" {
		t.Fatalf("book: %q %v", b, err)
	}
	if _, err := coverFile(write("e.epub", map[string]string{"a.txt": "x"}), "e.epub", dir); err == nil {
		t.Fatal("a book without a cover has none")
	}
}

// Someone scrolls past a picture before its turn comes: others waiting for
// the same one still get it.
func TestCancelledRequestDoesNotFailOthers(t *testing.T) {
	th := &Thumbs{dir: t.TempDir(), sem: make(chan struct{}, 1)}
	th.sem <- struct{}{} // busy with something else
	out := filepath.Join(th.dir, "aa", "x.jpg")
	gen := func(_ context.Context, tmp string) error { return os.WriteFile(tmp, []byte("jpeg"), 0o644) }
	ctx, cancel := context.WithCancel(context.Background())
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- th.cached(ctx, "x", out, gen) }()
	time.Sleep(50 * time.Millisecond)
	go func() { second <- th.cached(context.Background(), "x", out, gen) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-first; err != context.Canceled {
		t.Fatalf("cancelled request: %v", err)
	}
	<-th.sem
	if err := <-second; err != nil {
		t.Fatalf("the other request: %v", err)
	}
}
