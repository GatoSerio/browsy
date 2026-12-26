package books

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The books in testdata are an invented one, made by Calibre.

func sampleBook(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func toEPUB(b []byte) (map[string]string, []byte, error) {
	var out bytes.Buffer
	if err := mobiToEPUB(bytes.NewReader(b), int64(len(b)), &out); err != nil {
		return nil, nil, err
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		return nil, nil, err
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			return nil, nil, err
		}
		d, err := io.ReadAll(r)
		if err != nil {
			return nil, nil, err
		}
		files[strings.TrimPrefix(f.Name, "OEBPS/")] = string(d)
	}
	return files, out.Bytes(), nil
}

func TestKindleBooks(t *testing.T) {
	for name, kf8 := range map[string]bool{"farol.azw3": true, "farol.mobi": false, "farol-both.mobi": true} {
		t.Run(name, func(t *testing.T) {
			b := sampleBook(t, name)
			m, err := openMobi(bytes.NewReader(b), int64(len(b)))
			if err != nil || m.kf8 != kf8 || m.locked() {
				t.Fatal(m, err)
			}
			d := m.meta()
			d.tidy()
			if d.Title != "O Farol & a Ilha" || len(d.Authors) != 2 || d.Authors[1].Name != "Zé Modelo" || d.Publisher != "Editora Teste" || d.Year != 2019 || d.Language != "pt" || d.ISBN != "9789720000019" || d.Description != "Um farol, uma ilha." {
				t.Fatalf("%+v", d)
			}
			if c, err := m.coverPicture(); err != nil || !bytes.HasPrefix(c, []byte("\xff\xd8")) {
				t.Fatal("cover", err)
			}
			files, epub, err := toEPUB(b)
			if err != nil {
				t.Fatal(err)
			}
			if _, again, _ := toEPUB(b); !bytes.Equal(epub, again) {
				t.Fatal("not the same twice: places in it would move")
			}
			if e, err := readEPUB(bytes.NewReader(epub), int64(len(epub))); err != nil || e.Title != d.Title || len(e.Authors) != 2 {
				t.Fatalf("%v %+v", err, e)
			}
			all := ""
			for i := range files {
				if s := files[i]; strings.HasSuffix(i, ".xhtml") {
					all += s
					if asXHTML(s) != s {
						t.Errorf("%s isn't XHTML", i)
					}
				}
			}
			if n := strings.Count(all, "a maré subia, e o farol acendeu-se às nove."); n != 90 {
				t.Fatalf("%d paragraphs", n)
			}
			if strings.Contains(all, "kindle:") || strings.Contains(all, "filepos") || strings.Contains(all, "recindex") {
				t.Fatal("Kindle links left")
			}
			// at says what a link leads to.
			at := func(href string) string {
				t.Helper()
				p, id, _ := strings.Cut(href, "#")
				i := strings.Index(files[p], `id="`+id+`"`)
				if i < 0 {
					t.Fatalf("nothing at %s", href)
				}
				s := files[p][i:]
				return strings.TrimSpace(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(s[strings.Index(s, ">")+1:], ""))
			}
			note := regexp.MustCompile(`<a[^>]*href="([^"]+)"[^>]*>nota</a>`).FindStringSubmatch(all)
			if note == nil || !strings.HasPrefix(at(note[1]), "Uma nota sobre") {
				t.Fatal(note)
			}
			toc := regexp.MustCompile(`<text>([^<]*)</text></navLabel><content src="([^"]*)"/>(</navPoint>)?`).FindAllStringSubmatch(files["toc.ncx"], -1)
			if len(toc) != 3 { // in the old format, one level
				t.Fatal(files["toc.ncx"])
			}
			for _, x := range toc {
				if !strings.HasPrefix(at(x[2]), x[1]) || (kf8 && x[1] == "A Ilha") != (x[3] == "") {
					t.Errorf("%q: %.60q", x, at(x[2]))
				}
			}
			img := regexp.MustCompile(`<img[^>]*src="([^"]+)"`).FindStringSubmatch(all)
			if img == nil || files[img[1]] == "" {
				t.Fatal("no picture", img)
			}

			// Copy-protected: what it is, but not what it says.
			locked := bytes.Clone(b)
			for _, i := range []int{0, m.start} {
				locked[m.offs[i]+13] = 2
			}
			if m, err = openMobi(bytes.NewReader(locked), int64(len(b))); err != nil || !m.locked() || m.meta().Title != d.Title {
				t.Fatal(err)
			}
			if _, _, err := toEPUB(locked); !errors.Is(err, errDRM) {
				t.Fatal(err)
			}
			// Damaged anywhere: no crash.
			for i := 0; i < len(b); i += 97 {
				bad := bytes.Clone(b)
				bad[i] ^= 0xff
				toEPUB(bad)
				toEPUB(b[:i])
			}
		})
	}
}

func TestHuffman(t *testing.T) {
	// Codes of 8 bits for the phrases from 255 down; after a zero byte, of 16.
	h := &huff{}
	for i := range h.quick {
		h.quick[i] = 255<<8 | 0x80 | 8
	}
	h.quick[0] = 9
	for n := 9; n < 16; n++ {
		h.min[n] = 1 << 32
	}
	h.max[16] = 256<<16 - 1
	for i := range 256 {
		h.phrases = append(h.phrases, phrase{b: []byte{byte(i)}, plain: true})
	}
	code := func(s string) (b []byte) {
		for _, c := range []byte(s) {
			b = append(b, 255-c)
		}
		return b
	}
	h.phrases[1] = phrase{b: code("the \x02")}
	h.phrases[2] = phrase{b: code("sea")}
	in := append(code("See \x01, and "), 0, 255-'x', 255-'!')
	for range 2 { // the second time phrases are known
		if out, err := h.unpack(in); err != nil || string(out) != "See the sea, and x!" {
			t.Fatalf("%q %v", out, err)
		}
	}
	h.phrases[3] = phrase{b: code("\x03")}
	if _, err := h.unpack(code("\x03")); err == nil {
		t.Fatal("a phrase made of itself")
	}
}

func TestPalmDoc(t *testing.T) {
	// "ab", 6 more from 2 back, a space and a letter in one, 2 bytes as they are.
	in := []byte{'a', 'b'}
	in = binary.BigEndian.AppendUint16(in, 0x8000|2<<3|3)
	in = append(in, 'c'^0x80, 2, 0xc3, 0xa9)
	if out, err := palmDoc(in); err != nil || string(out) != "abababab cé" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := palmDoc([]byte{'a', 0x80, 0x18}); err == nil {
		t.Fatal("from before its start")
	}
	if got := withoutTail([]byte{'a', 0xc3, 1, 'x', 'x', 0x83}, 3); string(got) != "a" {
		t.Fatalf("%q", got)
	}
}

func TestOldPages(t *testing.T) {
	got := oldXHTML(`<p height="1em" width="0pt" align="center">A<br>B &amp; <a filepos=012>x</a><img recindex="00003"><mbp:nu>c</mbp:nu><script>no</script>`,
		func(s string) string { return "p#" + s }, func(s string) string { return "pic" + s })
	if !strings.Contains(got, `<p style="margin-top:1em;text-indent:0pt;text-align:center;">A<br/>B &amp; <a href="p#012">x</a><img src="pic00003"/>c</p>`) {
		t.Fatal(got)
	}
	if got := asXHTML("<html><body><p>a&nbsp;b<br></p></body></html>"); !strings.Contains(got, "<p>a\u00a0b<br/></p>") {
		t.Fatal(got)
	}
}
