package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
)

// mp3File makes an MP3 of about seconds, silent, with tags.
func mp3File(t *testing.T, p string, seconds int, tags map[string]string) {
	t.Helper()
	var frames bytes.Buffer
	for _, id := range []string{"TALB", "TPE1", "TIT2", "TRCK", "TPOS", "TCOM"} {
		if v := tags[id]; v != "" {
			frames.WriteString(id)
			binary.Write(&frames, binary.BigEndian, uint32(len(v)+1))
			frames.Write([]byte{0, 0, 3})
			frames.WriteString(v)
		}
	}
	n := frames.Len()
	b := append([]byte("ID3\x03\x00\x00"), byte(n>>21&0x7f), byte(n>>14&0x7f), byte(n>>7&0x7f), byte(n&0x7f))
	b = append(b, frames.Bytes()...)
	frame := make([]byte, 417) // 128 kbit/s, 44.1 kHz
	copy(frame, "\xff\xfb\x90\x00")
	for range seconds * 16000 / 417 {
		b = append(b, frame...)
	}
	writeAt(t, p, b)
}

func writeAt(t *testing.T, p string, b []byte) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func jpegOf(t *testing.T, c color.Color) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 60, 90))
	for i := range 60 * 90 {
		img.Set(i%60, i/60, c)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// filesRead counts the files in the library: a book is there with its first.
func filesRead(s *Server) (n int) {
	s.DB.QueryRow(`SELECT count(*) FROM books_files`).Scan(&n)
	return n
}

type tFile struct{ name, data string }

func zipOf(files ...tFile) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range files {
		w, _ := z.Create(f.name)
		io.WriteString(w, f.data)
	}
	z.Close()
	return b.Bytes()
}

// rarOf makes a RAR (of version 4) of files that aren't compressed.
func rarOf(files ...tFile) []byte {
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
		h = append(h, 3)
		h = binary.LittleEndian.AppendUint32(h, crc32.ChecksumIEEE([]byte(f.data)))
		h = binary.LittleEndian.AppendUint32(h, 0x5a21_0000)
		h = append(h, 20, 0x30)
		h = binary.LittleEndian.AppendUint16(h, uint16(len(f.name)))
		h = binary.LittleEndian.AppendUint32(h, 0o100644)
		head(0x74, 0x8000, append(h, f.name...))
		b.WriteString(f.data)
	}
	head(0x7b, 0, nil)
	return b.Bytes()
}

type fBook struct {
	ID          int64
	Title       string
	Series      string
	SeriesIndex float64
	Authors     []struct{ Name string }
	Files       []struct {
		Path, Format, Narrator, Picture string
		Folder, Convert                 bool
		Duration                        float64
		Size                            int64
		Tracks                          []struct {
			Path, Title string
			Seconds     float64
		}
		Place *struct {
			At       int64
			Finished bool
		}
	}
}

func TestBooksFormats(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	at := func(p string) string { return filepath.Join(lib, p) }
	there := func(p string) bool { _, err := os.Lstat(at(p)); return err == nil }

	// One audiobook on two discs, whose files don't sort by their names.
	dune := map[string]string{"TPE1": "Frank Herbert", "TCOM": "Scott Brick"}
	part := func(p, disc, track, title string) {
		tags := map[string]string{"TALB": "Dune (Disc " + disc + ")", "TRCK": track + "/2", "TIT2": title}
		for k, v := range dune {
			tags[k] = v
		}
		mp3File(t, at(p), 10, tags)
	}
	part("Kid/Mr. Dune/CD1/b.mp3", "1", "1", "Arrakis")
	part("Kid/Mr. Dune/CD1/a.mp3", "1", "2", "The Box")
	part("Kid/Mr. Dune/CD2/x.mp3", "2", "1", "Muad'Dib")
	part("Kid/Mr. Dune/CD2/y.mp3", "2", "2", "The Prophet")
	writeAt(t, at("Kid/Mr. Dune/cover.jpg"), []byte(jpegOf(t, color.RGBA{200, 0, 0, 255})))
	bookFile(t, at("dune.epub"), "Dune", "Frank Herbert", "")
	// Without tags: the folder's name says what it is, the files' their order.
	for _, n := range []string{"Chapter 10", "Chapter 2", "Chapter 1"} {
		mp3File(t, at("Jane Austen - Emma/"+n+".mp3"), 5, nil)
	}
	// Each a book: of its own album, or directly in the library's folder.
	mp3File(t, at("Short/one.mp3"), 5, map[string]string{"TALB": "First Tale", "TPE1": "Ana Um"})
	mp3File(t, at("Short/two.mp3"), 5, map[string]string{"TALB": "Second Tale", "TPE1": "Ana Um"})
	mp3File(t, at("Loose - Talk A.mp3"), 5, nil)
	mp3File(t, at("Loose - Talk B.mp3"), 6, nil)

	info := `<ComicInfo><Series>Saga</Series><Number>%d</Number><Writer>Brian K. Vaughan</Writer></ComicInfo>`
	pages := []tFile{{"p10.jpg", jpegOf(t, color.Black)}, {"p2.jpg", jpegOf(t, color.RGBA{0, 0, 200, 255})}}
	writeAt(t, at("Kid/s1.cbz"), zipOf(append(pages, tFile{"ComicInfo.xml", fmt.Sprintf(info, 1)})...))
	writeAt(t, at("Kid/s2.cbr"), rarOf(append(pages, tFile{"ComicInfo.xml", fmt.Sprintf(info, 2)})...))
	writeAt(t, at("Really zip 003.cbr"), zipOf(pages...))
	writeAt(t, at("Really rar 004.cbz"), rarOf(pages...))
	writeAt(t, at("Broken 005.cbr"), []byte("Rar!\x1a\x07\x00 and nothing"))

	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "rita", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)

	list := func(c *client, query string) map[string]fBook {
		t.Helper()
		var out struct{ Books []fBook }
		json.Unmarshal(c.ok("GET", "/api/m/books/?"+query, nil, 200), &out)
		by := map[string]fBook{}
		for _, b := range out.Books {
			by[b.Title] = b
		}
		return by
	}
	one := func(c *client, id int64) (b fBook) {
		t.Helper()
		json.Unmarshal(c.ok("GET", fmt.Sprintf("/api/m/books/books/%d", id), nil, 200), &b)
		return b
	}
	soon(t, "books", func() bool { return filesRead(s) == 12 })
	// Only now: files that not the same people can open don't become one book.
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros/Kid", "access": "read"}, 200)
	all := list(admin, "")
	for _, title := range []string{"Dune", "Emma", "First Tale", "Second Tale", "Talk A", "Talk B", "Saga #1", "Saga #2", "Really zip 003", "Really rar 004", "Broken 005"} {
		if _, ok := all[title]; !ok {
			t.Fatalf("no %q in %+v", title, all)
		}
	}
	d := one(admin, all["Dune"].ID)
	if len(d.Files) != 2 || d.Files[0].Format != "epub" {
		t.Fatalf("%+v", d)
	}
	f := d.Files[1]
	var order []string
	for _, x := range f.Tracks {
		order = append(order, x.Path+" "+x.Title)
	}
	if f.Path != "Livros/Kid/Mr. Dune" || !f.Folder || f.Narrator != "Scott Brick" || f.Picture != "Livros/Kid/Mr. Dune/cover.jpg" || f.Duration < 38 || f.Duration > 42 ||
		strings.Join(order, "|") != "CD1/b.mp3 Arrakis|CD1/a.mp3 The Box|CD2/x.mp3 Muad'Dib|CD2/y.mp3 The Prophet" {
		t.Fatalf("%+v", f)
	}
	if f := one(admin, all["Emma"].ID).Files[0]; len(f.Tracks) != 3 || f.Tracks[2].Path != "Chapter 10.mp3" {
		t.Fatalf("%+v", f)
	}
	if b := all["Dune"]; len(b.Files) != 2 || b.Files[1].Tracks != nil {
		t.Fatal("a list has every track")
	}
	if b := all["Saga #2"]; b.Series != "Saga" || b.SeriesIndex != 2 || len(b.Authors) != 1 || !b.Files[0].Convert || all["Saga #1"].Files[0].Convert {
		t.Fatalf("%+v", b)
	}
	if b := all["Really rar 004"]; !b.Files[0].Convert || b.Series != "Really rar" {
		t.Fatalf("%+v", b)
	}
	if got := list(admin, "format=cbz,cbr"); len(got) != 5 {
		t.Fatal(got)
	}
	if got := list(admin, "format=m4b,mp3"); len(got) != 6 {
		t.Fatal(got)
	}

	// Ana sees and opens what is in her folder, and nothing else.
	if got := list(ana, ""); len(got) != 3 || len(got["Dune"].Files) != 1 {
		t.Fatalf("%+v", got)
	}
	q := func(p string) string { return url.Values{"disk": {"media"}, "path": {"Livros/" + p}}.Encode() }
	unzip := func(b []byte) map[string]string {
		t.Helper()
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range z.File {
			r, _ := f.Open()
			d, _ := io.ReadAll(r)
			out[f.Name] = string(d)
		}
		return out
	}
	got := unzip(ana.ok("GET", "/api/m/books/files/zip?"+q("Kid/Mr. Dune"), nil, 200))
	want, _ := os.ReadFile(at("Kid/Mr. Dune/CD2/y.mp3"))
	if len(got) != 5 || got["CD2/y.mp3"] != string(want) || got["cover.jpg"] == "" {
		t.Fatal(len(got))
	}
	for _, p := range []string{"zip", "cover", "pages"} {
		ana.ok("GET", "/api/m/books/files/"+p+"?"+q("Really zip 003.cbr"), nil, 404)
		ana.ok("GET", "/api/m/books/files/"+p+"?"+q("Jane Austen - Emma"), nil, 404)
	}
	admin.ok("GET", "/api/m/books/files/zip?"+q("Kid/s1.cbz"), nil, 400)
	admin.ok("GET", "/api/m/books/files/pages?"+q("dune.epub"), nil, 400)
	for _, p := range []string{"Kid/s1.cbz", "Kid/s2.cbr", "Really zip 003.cbr", "Really rar 004.cbz"} {
		if got := unzip(admin.ok("GET", "/api/m/books/files/pages?"+q(p), nil, 200)); got["p10.jpg"] != pages[0].data || got["p2.jpg"] != pages[1].data {
			t.Fatal(p, len(got))
		}
	}
	admin.ok("GET", "/api/m/books/files/pages?"+q("Broken 005.cbr"), nil, 422)
	admin.ok("GET", "/api/m/books/files/cover?"+q("Broken 005.cbr"), nil, 404)
	// The first page by number, also after its cache is gone.
	for range 2 {
		img, err := jpeg.Decode(bytes.NewReader(ana.ok("GET", "/api/m/books/files/cover?"+q("Kid/s2.cbr"), nil, 200)))
		if err != nil {
			t.Fatal(err)
		}
		if r, _, b, _ := img.At(30, 45).RGBA(); r > 0x3000 || b < 0x9000 {
			t.Fatal("not page 2")
		}
		os.RemoveAll(filepath.Join(s.Cfg.DataDir, "cache", "books"))
	}

	// A place in the folder, which goes along when it is renamed outside.
	place := func(p string, at int) {
		t.Helper()
		ana.ok("PUT", "/api/m/books/places", map[string]any{"disk": "media", "path": "Livros/" + p, "at": at, "progress": 0.5}, 204)
	}
	place("Kid/Mr. Dune", 25)
	ana.ok("POST", "/api/m/books/bookmarks", map[string]any{"disk": "media", "path": "Livros/Kid/Mr. Dune", "at": 12, "label": "here"}, 200)
	place("Kid/s2.cbr", 1)
	os.Rename(at("Kid/Mr. Dune"), at("Kid/D"))
	s.Index.ScanDisk(ctx, "media")
	soon(t, "the rename", func() bool {
		f := list(ana, "")["Dune"].Files // for a moment it is nowhere
		return len(f) == 1 && f[0].Path == "Livros/Kid/D" && f[0].Place != nil && f[0].Place.At == 25
	})
	// Another chapter comes: the same book, longer.
	part("Kid/D/CD2/z.mp3", "2", "3", "The End")
	s.Index.ScanDisk(ctx, "media")
	soon(t, "one more track", func() bool {
		if len(list(ana, "")["Dune"].Files) != 1 {
			return false
		}
		f := one(ana, all["Dune"].ID).Files
		return len(f) == 1 && len(f[0].Tracks) == 5 && f[0].Place != nil
	})
	if got := list(admin, ""); len(got) != 11 {
		t.Fatalf("%+v", got)
	}

	// Details beside it: in the folder, with its name.
	b := string(admin.ok("PATCH", fmt.Sprintf("/api/m/books/books/%d", all["Dune"].ID), map[string]any{"title": "Dune", "authors": []string{"Frank Herbert"}, "year": 1965}, 200))
	if !strings.Contains(b, `"year":1965`) {
		t.Fatal(b)
	}
	var plan struct {
		Files []struct {
			ID    int64
			To    string
			Stamp string
		}
		Others int
	}
	json.Unmarshal(admin.ok("GET", "/api/m/books/admin/details", nil, 200), &plan)
	i := slices.IndexFunc(plan.Files, func(f struct {
		ID    int64
		To    string
		Stamp string
	}) bool {
		return f.To == "Livros/Kid/D/D.opf"
	})
	if i < 0 {
		t.Fatalf("%+v", plan)
	}
	admin.ok("POST", "/api/m/books/admin/details", map[string]any{"files": []any{map[string]any{"id": plan.Files[i].ID, "stamp": plan.Files[i].Stamp}}}, 200)
	if o, _ := os.ReadFile(at("Kid/D/D.opf")); !bytes.Contains(o, []byte("1965")) {
		t.Fatalf("%s", o)
	}
	soon(t, "the .opf read", func() bool {
		var p struct{ Files []struct{ To string } }
		json.Unmarshal(admin.ok("GET", "/api/m/books/admin/details", nil, 200), &p)
		return !slices.ContainsFunc(p.Files, func(f struct{ To string }) bool { return f.To == "Livros/Kid/D/D.opf" })
	})

	// Put in order: the folder moves whole, with what is in it.
	old := time.Now().Add(-time.Hour)
	filepath.Walk(lib, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, old, old) })
	s.Index.ScanDisk(ctx, "media")
	var ask struct{ Moves []tMove }
	soon(t, "the new times", func() bool {
		ask.Moves = nil
		json.Unmarshal(admin.ok("GET", "/api/m/books/admin/tidy", nil, 200), &ask)
		return !slices.ContainsFunc(ask.Moves, func(m tMove) bool { return m.State == "arriving" })
	})
	by := map[string]tMove{}
	for _, m := range ask.Moves {
		by[strings.TrimPrefix(m.From, "Livros/")] = m
	}
	for from, to := range map[string]string{
		"Kid/D":              "Frank Herbert/Dune - Frank Herbert (1965)",
		"dune.epub":          "Frank Herbert/Dune - Frank Herbert (1965).epub",
		"Short/one.mp3":      "Ana Um/First Tale - Ana Um/First Tale - Ana Um.mp3",
		"Kid/s2.cbr":         "Brian K. Vaughan/Saga/02. Saga #2 - Brian K. Vaughan.cbr",
		"Jane Austen - Emma": "Jane Austen/Emma - Jane Austen",
	} {
		if by[from].To != "Livros/"+to {
			t.Errorf("%s: %+v", from, by[from])
		}
	}
	if m := by["Kid/D"]; m.Along != 2 || m.State != "audience" {
		t.Fatalf("%+v", m)
	}
	var moves []any
	for _, m := range ask.Moves {
		if m.State == "ready" || m.State == "audience" {
			moves = append(moves, map[string]any{"id": m.ID, "toDisk": m.ToDisk, "to": m.To})
		}
	}
	b = string(admin.ok("POST", "/api/m/books/admin/tidy", map[string]any{"moves": moves}, 200))
	if !strings.Contains(b, `"failed":[]`) {
		t.Fatal(b)
	}
	home := "Frank Herbert/Dune - Frank Herbert (1965)"
	for _, p := range []string{home + "/CD1/b.mp3", home + "/CD2/z.mp3", home + "/cover.jpg", home + "/Dune - Frank Herbert (1965).opf", home + ".epub", "Ana Um/First Tale - Ana Um/First Tale - Ana Um.mp3"} {
		if !there(p) {
			t.Error("missing " + p)
		}
	}
	for _, p := range []string{"Kid/D", "Short", "Jane Austen - Emma"} {
		if there(p) {
			t.Error("left behind " + p)
		}
	}
	soon(t, "all in place", func() bool {
		var p tPlan
		json.Unmarshal(admin.ok("GET", "/api/m/books/admin/tidy", nil, 200), &p)
		return len(p.Moves) == 0
	})
	if got := list(admin, ""); len(got) != 11 || got["Dune"].ID != all["Dune"].ID || len(got["Dune"].Files) != 2 {
		t.Fatalf("%+v", got)
	}
	var kept int
	s.DB.QueryRow(`SELECT count(*) FROM books_places p JOIN books_files f ON f.id = p.file_id JOIN books_bookmarks m ON m.file_id = f.id WHERE f.path = ? AND p.at = 25 AND f.missing_since IS NULL`, "Livros/"+home).Scan(&kept)
	if kept != 1 {
		t.Fatal("the place didn't go along")
	}

	// The same audiobook again: compared track by track, and trashed whole.
	if err := os.CopyFS(at("Again"), os.DirFS(at(home))); err != nil {
		t.Fatal(err)
	}
	os.Remove(at("Again/Dune - Frank Herbert (1965).opf"))
	writeAt(t, at("Again/mine.txt"), []byte("keep this"))
	s.Index.ScanDisk(ctx, "media")
	var dup struct{ Groups []tDouble }
	soon(t, "the double", func() bool {
		dup.Groups = nil
		json.Unmarshal(admin.ok("GET", "/api/m/books/admin/duplicates", nil, 200), &dup)
		return len(dup.Groups) == 1 && len(dup.Groups[0].Files) == 3
	})
	var keep, trash int64
	for _, f := range dup.Groups[0].Files {
		switch f.Path {
		case "Livros/Again":
			trash = f.ID
			if f.Same == 0 {
				t.Fatal("not known as identical")
			}
		case "Livros/" + home:
			keep = f.ID
		}
	}
	// One that only looks the same isn't touched.
	other := at("Again/CD2/x.mp3")
	was, _ := os.ReadFile(other)
	st, _ := os.Stat(other)
	bad := bytes.Clone(was)
	bad[len(bad)/2] ^= 0xff
	os.WriteFile(other, bad, 0o644)
	os.Chtimes(other, st.ModTime(), st.ModTime())
	if c, b := admin.do("POST", "/api/m/books/admin/duplicates/trash", map[string]any{"keep": []int64{keep}, "trash": []int64{trash}}); c != 409 || !there("Again/CD1/b.mp3") {
		t.Fatalf("%d %s", c, b)
	}
	os.WriteFile(other, was, 0o644)
	os.Chtimes(other, st.ModTime(), st.ModTime())
	admin.ok("POST", "/api/m/books/admin/duplicates/trash", map[string]any{"keep": []int64{keep}, "trash": []int64{trash}}, 204)
	if there("Again/CD1") || there("Again/CD2") || there("Again/cover.jpg") || !there("Again/mine.txt") || !there(home+"/CD1/b.mp3") {
		t.Fatal("the wrong files went")
	}
	soon(t, "one Dune", func() bool { got := list(admin, ""); return len(got) == 11 && len(got["Dune"].Files) == 2 })
}

func TestBooksFormatsOnDevices(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	mp3File(t, filepath.Join(lib, "Emma", "1.mp3"), 3, map[string]string{"TALB": "Emma", "TPE1": "Jane Austen"})
	mp3File(t, filepath.Join(lib, "Emma", "2.mp3"), 3, map[string]string{"TALB": "Emma", "TPE1": "Jane Austen"})
	comic := rarOf(tFile{"1.jpg", jpegOf(t, color.White)})
	writeAt(t, filepath.Join(lib, "Saga 001.cbr"), comic)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "rita", "password": "a-long-password"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("")) == 2 })
	var pw struct{ Username, Password string }
	json.Unmarshal(admin.ok("POST", "/api/m/books/devices/password", map[string]string{"name": "Reader"}, 200), &pw)
	get := func(p string) []byte {
		t.Helper()
		c, b := e.client().do("GET", p, nil, "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(pw.Username+":"+pw.Password)))
		if c != 200 {
			t.Fatalf("%s: %d %s", p, c, b)
		}
		return b
	}
	home := string(get("/m/books/"))
	if !strings.Contains(home, "Saga 001") || strings.Contains(home, "Emma") {
		t.Fatal(home)
	}
	id := map[string]int64{}
	for _, b := range admin.books("") {
		id[b.Title] = b.ID
	}
	page := string(get(fmt.Sprintf("/m/books/book/%d", id["Saga 001"])))
	link := fmt.Sprintf("/m/books/get/%d/cbr/Saga%%20001.cbr", id["Saga 001"])
	if !strings.Contains(page, `class="button main" href="`+link+`">Download CBR<`) || strings.Contains(page, "only here as an audiobook") {
		t.Fatal(page)
	}
	if !bytes.Equal(get(link), comic) {
		t.Fatal("not the file")
	}
	if _, err := jpeg.Decode(bytes.NewReader(get(fmt.Sprintf("/m/books/cover/%d", id["Saga 001"])))); err != nil {
		t.Fatal(err)
	}
	if p := string(get(fmt.Sprintf("/m/books/book/%d", id["Emma"]))); !strings.Contains(p, "only here as an audiobook") {
		t.Fatal(p)
	}
	feed := string(get("/m/books/opds/books"))
	link = fmt.Sprintf("/m/books/get/%d/mp3/Emma%%20-%%20Jane%%20Austen.zip", id["Emma"])
	if !strings.Contains(feed, link) || !strings.Contains(feed, `type="application/zip"`) || !strings.Contains(feed, "comicbook-rar") {
		t.Fatal(feed)
	}
	b := get(link)
	if z, err := zip.NewReader(bytes.NewReader(b), int64(len(b))); err != nil || len(z.File) != 2 {
		t.Fatal(err)
	}
}

func TestBooksKindle(t *testing.T) {
	limit, refuse := 0, false
	port, got := mailServer(t, &limit, &refuse)
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	sample := func(name string) []byte {
		b, err := os.ReadFile("../modules/books/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	azw3 := sample("farol.azw3")
	writeAt(t, filepath.Join(lib, "farol.azw3"), azw3)
	writeAt(t, filepath.Join(lib, "old", "farol.mobi"), sample("farol.mobi"))
	// Another, bought: its header says it is encrypted.
	locked := bytes.ReplaceAll(bytes.Clone(azw3), []byte("O Farol & a Ilha"), []byte("O Fardo & a Ilha"))
	locked[binary.BigEndian.Uint32(locked[78:])+13] = 2
	writeAt(t, filepath.Join(lib, "bought.azw3"), locked)
	writeAt(t, filepath.Join(lib, "Broken.mobi"), []byte("not a book"))
	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "rita", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return filesRead(s) == 4 })
	id := map[string]int64{}
	for _, b := range admin.books("") {
		id[b.Title] = b.ID
	}
	farol, fardo := id["O Farol & a Ilha"], id["O Fardo & a Ilha"]
	if farol == 0 || fardo == 0 || id["Broken"] == 0 {
		t.Fatal(id)
	}
	var b struct {
		Files []struct {
			Path, Format       string
			Convert, Protected bool
		}
	}
	json.Unmarshal(admin.ok("GET", fmt.Sprintf("/api/m/books/books/%d", farol), nil, 200), &b)
	if len(b.Files) != 2 || b.Files[0].Format != "azw3" || !b.Files[0].Convert || b.Files[0].Protected {
		t.Fatalf("%+v", b)
	}
	json.Unmarshal(admin.ok("GET", fmt.Sprintf("/api/m/books/books/%d", fardo), nil, 200), &b)
	if len(b.Files) != 1 || !b.Files[0].Protected {
		t.Fatalf("%+v", b)
	}

	// Read as an EPUB, and its cover.
	q := func(p string) string { return url.Values{"disk": {"media"}, "path": {"Livros/" + p}}.Encode() }
	text := func(b []byte) string {
		t.Helper()
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, f := range z.File {
			if strings.HasSuffix(f.Name, "html") || strings.HasSuffix(f.Name, ".opf") {
				r, _ := f.Open()
				d, _ := io.ReadAll(r)
				out += string(d)
			}
		}
		return out
	}
	for _, p := range []string{"farol.azw3", "old/farol.mobi"} {
		if s := text(admin.ok("GET", "/api/m/books/files/pages?"+q(p), nil, 200)); strings.Count(s, "a maré subia") != 90 {
			t.Fatal(p)
		}
		ana.ok("GET", "/api/m/books/files/pages?"+q(p), nil, 404)
	}
	if b := string(admin.ok("GET", "/api/m/books/files/pages?"+q("bought.azw3"), nil, 422)); !strings.Contains(b, "copy-protected") {
		t.Fatal(b)
	}
	admin.ok("GET", "/api/m/books/files/pages?"+q("Broken.mobi"), nil, 422)
	for range 2 { // also after its cache is gone
		if _, err := jpeg.Decode(bytes.NewReader(admin.ok("GET", "/api/m/books/files/cover?"+q("farol.azw3"), nil, 200))); err != nil {
			t.Fatal(err)
		}
		os.RemoveAll(filepath.Join(s.Cfg.DataDir, "cache", "books"))
	}

	// On an e-reader: an EPUB made of it, with the details typed here.
	admin.ok("PATCH", fmt.Sprintf("/api/m/books/books/%d", farol), map[string]any{"title": "O Farol Novo", "authors": []string{"Rita Exemplo"}}, 200)
	var pw struct{ Username, Password string }
	json.Unmarshal(admin.ok("POST", "/api/m/books/devices/password", map[string]string{"name": "Reader"}, 200), &pw)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(pw.Username+":"+pw.Password))
	get := func(want int, p string) []byte {
		t.Helper()
		c, b := e.client().do("GET", p, nil, "Authorization", auth)
		if c != want {
			t.Fatalf("%s: %d %s", p, c, b)
		}
		return b
	}
	at := fmt.Sprintf("/m/books/get/%d/", farol)
	page := string(get(200, fmt.Sprintf("/m/books/book/%d", farol)))
	for _, x := range []string{"epub/", "kepub/", "azw3/", "mobi/"} {
		if !strings.Contains(page, `href="`+at+x) {
			t.Fatal(x, page)
		}
	}
	if s := text(get(200, at+"epub/x.epub")); !strings.Contains(s, "O Farol Novo") || strings.Count(s, "a maré subia") != 90 {
		t.Fatal(s[:min(len(s), 2000)])
	}
	if s := text(get(200, at+"kepub/x.kepub.epub")); !strings.Contains(s, "koboSpan") {
		t.Fatal("not for Kobo")
	}
	if !bytes.Equal(get(200, at+"azw3/x.azw3"), azw3) {
		t.Fatal("not the file")
	}
	if p := string(get(200, fmt.Sprintf("/m/books/book/%d", fardo))); strings.Contains(p, "/epub/") || !strings.Contains(p, "Download AZW3") {
		t.Fatal(p)
	}
	get(404, fmt.Sprintf("/m/books/get/%d/epub/x.epub", fardo))
	if f := string(get(200, "/m/books/opds/books")); strings.Count(f, at+"epub/") != 1 || strings.Count(f, at+"kepub/") != 1 || strings.Contains(f, fmt.Sprintf("/get/%d/epub/", fardo)) {
		t.Fatal(f)
	}

	// Amazon takes EPUBs only.
	admin.ok("PUT", "/api/admin/alerts", map[string]any{"smtpHost": "127.0.0.1", "smtpPort": port, "mailFrom": "browsy@example.org"}, 200)
	admin.ok("PUT", "/api/m/books/mail", map[string]string{"address": "rita@kindle.com"}, 200)
	send := func(p string, want int) {
		t.Helper()
		admin.ok("POST", "/api/m/books/mail/send", map[string]string{"disk": "media", "path": "Livros/" + p}, want)
	}
	send("bought.azw3", 400)
	send("old/farol.mobi", 200)
	if m := <-got; !strings.Contains(m[1], "O Farol Novo - Rita Exemplo.epub") || !strings.Contains(m[1], "application/epub+zip") {
		t.Fatal(m[1][:min(len(m[1]), 1000)])
	}
}
