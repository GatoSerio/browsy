package books

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const olAnswer = `{"docs":[
 {"key":"/works/OL9W","title":"Something else","author_name":["X"],"language":["eng"]},
 {"key":"/works/OL1W","title":"The Maias","author_name":["Eça de Queirós"],"first_publish_year":1888,"cover_i":5,"series_name":["Cenas"],"series_position":["2"],
  "editions":{"docs":[{"key":"/books/OL1M","title":"Os Maias","language":["por"],"publisher":["Livros do Brasil"],"publish_date":["Maio 2001"],"cover_i":7,"isbn":["bad","9780306406157"]}]}}]}`

const gbAnswer = `{"items":[{"id":"abc_1","volumeInfo":{"title":"Os Maias","subtitle":"Episódios","authors":["Eça de Queirós"],"publisher":"Porto","publishedDate":"2010-05",
 "description":"<b>A</b> família","industryIdentifiers":[{"type":"OTHER","identifier":"X:1"},{"type":"ISBN_10","identifier":"0306406152"}],"language":"pt-PT","imageLinks":{"thumbnail":"http://x"}}}]}`

func fakeSources(t *testing.T, h http.HandlerFunc) {
	ts := httptest.NewServer(h)
	old := Sources
	Sources.OpenLibrary, Sources.OpenLibraryCovers, Sources.Google, Sources.GoogleCovers = ts.URL, ts.URL, ts.URL, ts.URL
	Sources.Apple, Sources.Audible, Sources.Goodreads, Sources.Images = ts.URL+"/apple", ts.URL+"/audible.{region}", ts.URL+"/gr", ts.URL+"/img"
	t.Cleanup(func() { Sources = old; ts.Close() })
}

func asked2(ids ...string) (out []chosen) {
	for _, s := range sources {
		if slices.Contains(ids, s.ID) {
			out = append(out, chosen{source: s, On: true, Region: s.Region, Key: "k"})
		}
	}
	return out
}

const grPage = `<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"apolloState":{
 "Book:kca://1":{"legacyId":99,"title":"Mentioned only"},
 "Book:kca://2":{"legacyId":3423,"title":"Os Maias","description":"<b>A</b> casa<br />ali","imageUrl":"IMG/books/1l/3423._SY475_.jpg",
  "primaryContributorEdge":{"role":"Author","node":{"__ref":"C:1"}},"secondaryContributorEdges":[{"role":"Translator","node":{"__ref":"C:2"}},{"role":"Author","node":{"__ref":"C:3"}}],
  "bookSeries":[{"userPosition":"2","series":{"__ref":"S:1"}}],
  "details":{"publicationTime":-86400000,"publisher":"Porto","isbn":"0306406152","isbn13":null,"language":{"name":"Portuguese"}}},
 "C:1":{"name":"Eça de Queirós"},"C:2":{"name":"T"},"C:3":{"name":"Outro"},"S:1":{"title":"Cenas"}}}}}</script></html>`

func TestOtherSources(t *testing.T) {
	var mu sync.Mutex // the sources are asked at once
	var got []string
	var host string
	fakeSources(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.URL.Path+"?"+r.URL.Query().Get("title")+r.URL.Query().Get("term")+r.URL.Query().Get("q")+r.URL.Query().Get("isbn")+"/"+r.URL.Query().Get("country")+r.URL.Query().Get("media"))
		mu.Unlock()
		switch r.URL.Path {
		case "/apple/search", "/apple/lookup":
			io.WriteString(w, `{"results":[{"trackName":"Os Maias","artistName":"Eça & Outro","releaseDate":"1888-01-01T08:00:00Z","description":"<i>x</i> &amp;quot;","artworkUrl100":"`+host+`/img/a/100x100bb.jpg"}]}`)
		case "/audible.com/1.0/catalog/products":
			io.WriteString(w, `{"products":[{"title":"Os Maias","authors":[{"name":"Eça"},{"name":"Ana Silva - translator"}],"narrators":[{"name":"N1"},{"name":"N2"}],"publisher_name":"P","publisher_summary":"<p>s</p>","release_date":"2019-02-03","language":"portuguese","series":[{"title":"Cenas","sequence":"2"}],"product_images":{"500":"https://evil.com/x.jpg"}}]}`)
		case "/gr/book/auto_complete":
			io.WriteString(w, `[{"bookId":"3423","title":"Os Maias (Cenas, #2)","imageUrl":"`+host+`/img/books/1l/3423._SX50_.jpg","author":{"name":"Eça de Queirós"}}]`)
		case "/gr/book/show/3423":
			io.WriteString(w, strings.Replace(grPage, "IMG", host+"/img", 1))
		case "/gr/book/show/1":
			io.WriteString(w, "<html>Are you a person?</html>")
		}
	})
	host = Sources.OpenLibrary
	ctx := context.Background()
	q := question{Title: "Os Maias", Author: "Eça", ISBN: "9780306406157"}
	all, failed := lookup(ctx, q, "pt", true, asked2("apple", "audible", "goodreads"))
	if len(all) != 3 || len(failed) != 0 {
		t.Fatal(all, failed, got)
	}
	by := map[string]found{}
	for _, f := range all {
		by[f.Source] = f
	}
	for _, want := range []found{
		{Source: "Apple Books", Title: "Os Maias", Authors: []string{"Eça", "Outro"}, Year: 1888, Description: `x "`, ISBN: q.ISBN, Cover: "at:" + host + "/img/a/1200x1200bb.jpg"},
		{Source: "Audible", Title: "Os Maias", Authors: []string{"Eça"}, Narrator: "N1, N2", Publisher: "P", Description: "s", Year: 2019, Language: "pt", Series: "Cenas", SeriesIndex: 2},
		{Source: "Goodreads", Title: "Os Maias", Authors: []string{"Eça de Queirós"}, Series: "Cenas", SeriesIndex: 2, ISBN: q.ISBN, Cover: "at:" + host + "/img/books/1l/3423.jpg", More: "goodreads:3423"},
	} {
		if !reflect.DeepEqual(by[want.Source], want) {
			t.Errorf("%+v", by[want.Source])
		}
	}
	slices.Sort(got)
	if s := strings.Join(got, " "); s != "/apple/lookup?9780306406157/us /audible.com/1.0/catalog/products?Os Maias/ /gr/book/auto_complete?9780306406157/" {
		t.Error(s)
	}
	f, err := more(ctx, "goodreads:3423")
	if want := (found{Source: "Goodreads", Title: "Os Maias", Authors: []string{"Eça de Queirós", "Outro"}, Series: "Cenas", SeriesIndex: 2, Year: 1969, Language: "pt",
		Publisher: "Porto", Description: "A casa\nali", ISBN: "9780306406157", Cover: "at:" + host + "/img/books/1l/3423.jpg"}); err != nil || !reflect.DeepEqual(f, want) {
		t.Errorf("%+v %v", f, err)
	}
	if _, err := more(ctx, "goodreads:1"); err == nil {
		t.Error("a page without the book")
	}
	for _, id := range []string{"", "goodreads:../x", "goodreads:", "openlibrary:/x", "google:1"} {
		if _, err := more(ctx, id); err != errMore {
			t.Error(id, err)
		}
	}
}

func TestLookup(t *testing.T) {
	var asked []string
	busy := false
	fakeSources(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search.json":
			asked = append(asked, r.URL.Query().Get("q")+"/"+r.URL.Query().Get("lang"))
			io.WriteString(w, olAnswer)
		case busy:
			w.WriteHeader(429)
		case r.Header.Get("X-Goog-Api-Key") != "k" || strings.Contains(r.URL.String(), "key="):
			w.WriteHeader(400)
		default:
			io.WriteString(w, gbAnswer)
		}
	})
	all, failed := lookup(context.Background(), question{Title: "Os Maias", Author: "Eca de Queiros"}, "pt", false, asked2("openlibrary", "google"))
	if len(all) != 3 || len(failed) != 0 || asked[0] != "Os Maias Eca de Queiros/pt" {
		t.Fatalf("%+v %v %v", all, failed, asked)
	}
	if want := (found{Source: "Google Books", Title: "Os Maias: Episódios", Authors: []string{"Eça de Queirós"}, Year: 2010, Language: "pt-pt", Publisher: "Porto",
		Description: "A família", ISBN: "9780306406157", Cover: "gb:abc_1"}); !reflect.DeepEqual(all[1], want) {
		t.Errorf("%+v", all[1])
	}
	if want := (found{Source: "Open Library", Title: "Os Maias", Authors: []string{"Eça de Queirós"}, Series: "Cenas", SeriesIndex: 2, Year: 2001, Language: "pt",
		Publisher: "Livros do Brasil", ISBN: "9780306406157", Cover: "ol:7", More: "openlibrary:/works/OL1W"}); !reflect.DeepEqual(all[0], want) {
		t.Errorf("%+v", all[0])
	}
	busy = true
	all, failed = lookup(context.Background(), question{ISBN: "9780306406157"}, "", false, asked2("openlibrary", "google"))
	if len(all) != 2 || len(failed) != 1 || !failed[0].Busy || asked[1] != "isbn:9780306406157/" {
		t.Fatalf("%+v %v %v", all, failed, asked)
	}
}

func TestOnlineHosts(t *testing.T) {
	for u, want := range map[string]bool{
		"https://ia800.us.archive.org/x.jpg": true, "https://openlibrary.org": true, "http://openlibrary.org": false,
		"https://evilarchive.org": false, "https://127.0.0.1": false, "https://archive.org.evil.com": false,
		"https://m.media-amazon.com/images/I/x.jpg": true, "https://is1-ssl.mzstatic.com/x": true, "https://m.media-amazon.com:8443/x": false, "https://a@m.media-amazon.com/x": false,
	} {
		x, _ := url.Parse(u)
		if onlineHost(x) != want {
			t.Error(u)
		}
	}
	// A source that sends us somewhere else is not followed.
	fakeSources(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://127.0.0.1:1/secret", 302) })
	if _, err := fetchCover(context.Background(), "ol:1", true); err == nil || !strings.Contains(err.Error(), "refused a redirect") {
		t.Fatal(err)
	}
	for _, id := range []string{"", "ol:", "ol:../x", "gb:a/b", "http://x", "gb:a&b", "at:http://127.0.0.1/", "at:https://evil.com/m.media-amazon.com", "at:https://openlibrary.org/x"} {
		if _, err := fetchCover(context.Background(), id, true); err != errCover {
			t.Error(id, err)
		}
	}
}

func TestLanguage(t *testing.T) {
	for in, want := range map[string]string{"Portuguese": "pt", "por": "pt", "pt-PT": "pt-pt", "en": "en", "Klingon": "klingon", "Spanish; Castilian": "es", "": ""} {
		m := Meta{Language: in}
		if m.tidy(); m.Language != want {
			t.Errorf("%q: %q", in, m.Language)
		}
	}
}

func TestUnmark(t *testing.T) {
	in := "***A Game*** is [the first](https://x/y) of **many**.\r\n([source][1])\r\n\r\n----------\r\nSee also [other][2]\r\n\r\n  [1]: https://x\r\n  [2]: https://y"
	if got := plain(unmark(in)); got != "A Game is the first of many.\nSee also other" {
		t.Fatalf("%q", got)
	}
}

func TestAskAgain(t *testing.T) {
	var n atomic.Int32
	fakeSources(t, func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			panic(http.ErrAbortHandler) // hangs up without an answer
		}
		io.WriteString(w, `{"description":"x"}`)
	})
	if s, err := workDescription(context.Background(), "/works/OL1W"); err != nil || s != "x" || n.Load() != 2 {
		t.Fatal(s, err, n.Load())
	}
}

func pngOf(w, h int) []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

func TestAsCover(t *testing.T) {
	b, err := asCover(pngOf(3000, 3000))
	if err != nil {
		t.Fatal(err)
	}
	if c, f, _ := image.DecodeConfig(bytes.NewReader(b)); f != "jpeg" || c.Width != 800 || c.Height != 800 {
		t.Fatal(f, c)
	}
	for _, bad := range [][]byte{pngOf(1, 1), pngOf(10000, 10000), []byte("<html>")} {
		if _, err := asCover(bad); err == nil {
			t.Error("accepted")
		}
	}
}

const opf3 = `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:identifier id="id">9780140449112</dc:identifier><dc:title id="t">Old</dc:title><dc:title id="t2">Sub</dc:title><meta refines="#t2" property="title-type">subtitle</meta>
<dc:creator id="a">Wrong Person</dc:creator><meta refines="#a" property="role">aut</meta><meta refines="#a" property="file-as">Person, Wrong</meta>
<dc:creator id="b">Ana Tradutora</dc:creator><meta refines="#b" property="role">trl</meta><dc:language>en</dc:language><dc:date>1999-02-03</dc:date>
<meta property="belongs-to-collection" id="c">Old series</meta><meta refines="#c" property="group-position">9</meta><meta property="dcterms:modified">2020-01-01T00:00:00Z</meta></metadata>
<manifest><item id="x" href="x.xhtml" media-type="application/xhtml+xml"/><item id="oc" href="o.jpg" media-type="image/jpeg" properties="cover-image"/></manifest><spine><itemref idref="x"/></spine></package>`

const opf2 = `<package xmlns="http://www.idpf.org/2007/opf" xmlns:opf="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="u"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Old</dc:title><dc:creator opf:role="aut" opf:file-as="P, W">Wrong Person</dc:creator><dc:identifier id="u">uuid:1</dc:identifier><dc:identifier opf:scheme="ISBN">9780140449112</dc:identifier>
<meta name="calibre:series" content="Old series"/><meta name="calibre:series_index" content="9"/><meta name="cover" content="oc"/></metadata><manifest><item id="oc" href="o.jpg" media-type="image/jpeg"/></manifest></package>`

func TestEditOPF(t *testing.T) {
	m := Meta{Title: "Os Maias & <mais>", Authors: []Author{{Name: "Eça de Queirós"}, {Name: "Outro"}}, Series: "Cenas", SeriesIndex: 2.5, Year: 1888,
		Language: "pt", Publisher: "Porto", Description: "Um\nDois", ISBN: "9780306406157"}
	for name, opf := range map[string]string{"3": opf3, "2": opf2} {
		out, err := editOPF([]byte(opf), m, true)
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := readOPF(bytes.NewReader(out))
		if err != nil {
			t.Fatal(name, err)
		}
		if !reflect.DeepEqual(got, m) {
			t.Errorf("%s: %+v\n%s", name, got, out)
		}
		s := string(out)
		if name == "3" && !strings.Contains(s, `<dc:identifier id="id">9780140449112</dc:identifier>`) {
			t.Error("what names the book to its reader is gone") // ours goes before it
		}
		for _, gone := range []string{"Wrong", "Old", "#a", "#t2", `content="oc"`} {
			if strings.Contains(s, gone) {
				t.Errorf("%s: %s is left\n%s", name, gone, s)
			}
		}
		if !strings.Contains(s, "9780306406157") || !strings.Contains(s, `href="browsy-cover.jpg"`) || strings.Count(s, "cover-image") != strings.Count(name, "3") {
			t.Errorf("%s: %s", name, s)
		}
		// The same again changes nothing more.
		if again, err := editOPF(out, m, true); err != nil || len(again) != len(out) { // only their order may change
			t.Errorf("%s: not steady: %v\n%s\n%s", name, err, out, again)
		}
	}
	if out, _ := editOPF([]byte(opf3), m, false); !bytes.Contains(out, []byte("Ana Tradutora")) || !bytes.Contains(out, []byte("dcterms:modified")) || !bytes.Contains(out, []byte("cover-image")) {
		t.Error("something else was lost")
	}
	if _, err := editOPF([]byte(`<?xml version="1.0" encoding="iso-8859-1"?>`+opf2), m, false); err == nil {
		t.Error("another encoding would be garbled")
	}
	// Emptied fields go.
	out, err := editOPF([]byte(opf2), Meta{Title: "T"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := readOPF(bytes.NewReader(out)); !reflect.DeepEqual(got, Meta{Title: "T"}) {
		t.Errorf("%+v", got)
	}
}

func TestRewriteEPUB(t *testing.T) {
	src := epub(t, opf2)
	var out bytes.Buffer
	if err := rewriteEPUB(context.Background(), &out, bytes.NewReader(src), int64(len(src)), Meta{Title: "New"}, []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
	got, err := readEPUB(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil || got.Title != "New" {
		t.Fatal(got, err)
	}
	before, _ := zip.NewReader(bytes.NewReader(src), int64(len(src)))
	after, _ := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if len(after.File) != len(before.File)+1 || after.File[0].Name != before.File[0].Name {
		t.Fatal("files lost or moved")
	}
}

// BookLore lists folders as if they were compressed files.
func TestRewriteFolders(t *testing.T) {
	var src bytes.Buffer
	w := zip.NewWriter(&src)
	old, _ := zip.NewReader(bytes.NewReader(epub(t, opf2)), int64(len(epub(t, opf2))))
	for _, f := range old.File {
		w.Copy(f)
	}
	raw, _ := w.CreateRaw(&zip.FileHeader{Name: "META-INF/", Method: zip.Deflate, CompressedSize64: 2, Flags: 8})
	raw.Write([]byte{3, 0})
	w.Close()
	var out bytes.Buffer
	if err := rewriteEPUB(context.Background(), &out, bytes.NewReader(src.Bytes()), int64(src.Len()), Meta{Title: "New"}, nil); err != nil {
		t.Fatal(err)
	}
	if m, err := readEPUB(bytes.NewReader(out.Bytes()), int64(out.Len())); err != nil || m.Title != "New" {
		t.Fatal(m, err)
	}
}

func FuzzEditOPF(f *testing.F) {
	f.Add([]byte(opf2))
	f.Add([]byte(opf3))
	f.Fuzz(func(t *testing.T, b []byte) {
		editOPF(b, Meta{Title: "x", Series: "y", Authors: []Author{{Name: "z"}}}, true)
	})
}
