package books

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"testing"
)

type inRar struct{ name, data string }

// rarOf makes a RAR (of version 4) of files that aren't compressed.
func rarOf(files ...inRar) []byte {
	b := bytes.NewBuffer([]byte("Rar!\x1a\x07\x00"))
	head := func(kind byte, flags uint16, rest []byte) {
		h := []byte{kind}
		h = binary.LittleEndian.AppendUint16(h, flags)
		h = binary.LittleEndian.AppendUint16(h, uint16(7+len(rest)))
		h = append(h, rest...)
		b.Write(binary.LittleEndian.AppendUint16(nil, uint16(crc32.ChecksumIEEE(h))))
		b.Write(h)
	}
	head(0x73, 0, make([]byte, 6))
	for _, f := range files {
		h := binary.LittleEndian.AppendUint32(nil, uint32(len(f.data)))
		h = binary.LittleEndian.AppendUint32(h, uint32(len(f.data)))
		h = append(h, 3) // Unix
		h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE([]byte(f.data)))
		h = binary.LittleEndian.AppendUint32(h, 0x5a21_0000) // a day
		h = append(h, 20, 0x30)                              // stored
		h = binary.LittleEndian.AppendUint16(h, uint16(len(f.name)))
		h = binary.LittleEndian.AppendUint32(h, 0o100644)
		head(0x74, 0x8000, append(h, f.name...))
		b.WriteString(f.data)
	}
	head(0x7b, 0, nil)
	return b.Bytes()
}

func TestUnrar(t *testing.T) {
	const info = `<ComicInfo><Series>Saga</Series><Number>1</Number><Writer>Brian K. Vaughan, Fiona Staples</Writer><Year>2012</Year></ComicInfo>`
	src := rarOf(inRar{"Saga/p10.jpg", "ten"}, inRar{"Saga/p2.jpg", "two"}, inRar{"notes.txt", "x"}, inRar{"Saga/.p1.jpg", "hidden"}, inRar{"ComicInfo.xml", info})
	list := func(src []byte, first bool) (map[string]string, *zip.Reader, error) {
		var b bytes.Buffer
		if err := unrar(bytes.NewReader(src), &b, first); err != nil {
			return nil, nil, err
		}
		z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			d, _ := io.ReadAll(r)
			out[f.Name] = string(d)
		}
		return out, z, nil
	}
	all, z, err := list(src, false)
	if err != nil || len(all) != 3 || all["Saga/p10.jpg"] != "ten" || all["Saga/p2.jpg"] != "two" {
		t.Fatal(all, err)
	}
	m, err := readComic(z)
	m.tidy()
	if err != nil || m.Title != "Saga #1" || m.Series != "Saga" || m.SeriesIndex != 1 || m.Year != 2012 || len(m.Authors) != 2 || m.Authors[1].Name != "Fiona Staples" {
		t.Fatalf("%+v %v", m, err)
	}
	one, _, err := list(src, true)
	if err != nil || len(one) != 2 || one["Saga/p2.jpg"] != "two" || one["ComicInfo.xml"] == "" {
		t.Fatal(one, err)
	}
	// Of a file cut short, the pages that are whole.
	if got, _, err := list(src[:len(src)-len(info)-20], false); err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	for _, bad := range [][]byte{nil, []byte("Rar!"), []byte("Rar!\x1a\x07\x00"), []byte("Rar!\x1a\x07\x01\x00"), bytes.Repeat([]byte("Rar!\x1a\x07\x00"), 500)} {
		if got, _, err := list(bad, false); err == nil && len(got) != 0 {
			t.Fatalf("%q: %v", bad, got)
		}
	}
	// Every byte changed in turn: an error or fewer pages, no crash.
	for i := range src {
		b := bytes.Clone(src)
		b[i] ^= 0xff
		list(b, i%2 == 0)
	}
	locked := rarOf(inRar{"p1.jpg", "one"})
	locked[7+13+3] |= 4 // the file's flags
	if _, _, err := list(locked, false); err == nil {
		t.Fatal("a locked comic was read")
	} else if !errors.Is(err, errLocked) {
		t.Log("locked:", err)
	}
}

func TestComicName(t *testing.T) {
	for _, c := range []struct {
		path, title, series string
		index               float64
		year                int
		author              string
	}{
		{"Comics/Saga 001 (2012) (Digital) (Zone).cbz", "Saga 001", "Saga", 1, 2012, ""},
		{"Comics/Batman - Year One 02.cbr", "Batman - Year One 02", "Batman - Year One", 2, 0, ""},
		{"BD/Astérix - Tome 7.cbz", "Astérix - Tome 7", "Astérix", 7, 0, ""},
		{"Manga/Akira v03 [scan].cbz", "Akira v03", "Akira", 3, 0, ""},
		{"Comics/Watchmen.cbz", "Watchmen", "", 0, 0, ""},
		{"Comics/Maus 2.cbz", "Maus 2", "", 0, 0, ""},
		{"Comics/001.cbz", "001", "", 0, 0, ""},
		{"Alan Moore/From Hell - Alan Moore (1999).cbz", "From Hell", "", 0, 1999, "Alan Moore"},
		{"Brian K. Vaughan/Saga/01. Saga #1 - Brian K. Vaughan (2012).cbz", "Saga #1", "Saga", 1, 2012, "Brian K. Vaughan"},
	} {
		m := comicName(c.path)
		m.tidy()
		who := ""
		if len(m.Authors) > 0 {
			who = m.Authors[0].Name
		}
		if m.Title != c.title || m.Series != c.series || m.SeriesIndex != c.index || m.Year != c.year || who != c.author {
			t.Errorf("%s: %+v", c.path, m)
		}
	}
}

func TestNatural(t *testing.T) {
	for _, c := range [][2]string{{"p2", "p10"}, {"CD1/9", "CD2/1"}, {"a", "b"}, {"1", "1a"}, {"Track 02", "track 3"}} {
		if natural(c[0], c[1]) >= 0 || natural(c[1], c[0]) <= 0 {
			t.Error(c)
		}
	}
	if natural("p01", "P1") != 0 {
		t.Error("p01")
	}
}

func TestDiscNames(t *testing.T) {
	for in, want := range map[string]string{"Dune (Disc 2)": "Dune", "Dune - CD 2 of 9": "Dune", "Dune [CD3]": "Dune", "Dune, Part 2": "Dune, Part 2", "Disc 1": "Disc 1", "Harry Potter 2": "Harry Potter 2"} {
		if got := discAtEnd.ReplaceAllString(in, ""); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for in, want := range map[string]bool{"CD1": true, "cd 02": true, "Disc_3": true, "Disk 1": true, "Parte 2": true, "Dune CD1": false, "CDs": false} {
		if discFolder.MatchString(in) != want {
			t.Error(in)
		}
	}
}
