package books

import (
	"archive/zip"
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func epub(t testing.TB, opf string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, s := range map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OEBPS/book.opf"/></rootfiles></container>`,
		"OEBPS/book.opf":         opf,
	} {
		w, _ := z.Create(name)
		w.Write([]byte(s))
	}
	z.Close()
	return b.Bytes()
}

func TestEPUB2(t *testing.T) {
	b := epub(t, `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
		<dc:title>Os  Maias</dc:title>
		<dc:creator opf:role="aut" opf:file-as="Queirós, Eça de">Eça de Queirós</dc:creator>
		<dc:creator opf:role="ill">Someone Else</dc:creator>
		<dc:language>pt</dc:language><dc:publisher>Livros do Brasil</dc:publisher>
		<dc:date opf:event="modification">2020-01-01</dc:date><dc:date opf:event="publication">1888-05-01</dc:date>
		<dc:identifier opf:scheme="uuid">urn:uuid:1234</dc:identifier><dc:identifier opf:scheme="ISBN">0-306-40615-2</dc:identifier>
		<dc:description>&lt;p&gt;Uma fam&amp;iacute;lia.&lt;/p&gt;&lt;p&gt;&lt;b&gt;Lisboa&lt;/b&gt;&lt;/p&gt;</dc:description>
		<meta name="calibre:series" content="Obras"/><meta name="calibre:series_index" content="2.5"/>
	</metadata></package>`)
	m, err := readEPUB(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	m.tidy()
	want := Meta{Title: "Os Maias", Authors: []Author{{"Eça de Queirós", "Queirós, Eça de"}}, Language: "pt", Publisher: "Livros do Brasil",
		Year: 1888, ISBN: "9780306406157", Description: "Uma família.\nLisboa", Series: "Obras", SeriesIndex: 2.5}
	if !reflect.DeepEqual(m, want) {
		t.Fatalf("got  %+v\nwant %+v", m, want)
	}
}

func TestEPUB3(t *testing.T) {
	b := epub(t, `<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
		<dc:title>Good Omens</dc:title><dc:creator id="a">Neil Gaiman</dc:creator><dc:creator id="b">Pratchett, Terry</dc:creator><dc:creator id="c">An Editor</dc:creator>
		<meta refines="#a" property="file-as">Gaiman, Neil</meta><meta refines="#c" property="role">edt</meta>
		<meta property="belongs-to-collection" id="s">Omens</meta><meta refines="#s" property="collection-type">series</meta><meta refines="#s" property="group-position">1</meta>
	</metadata></package>`)
	m, err := readEPUB(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	if want := []Author{{"Neil Gaiman", "Gaiman, Neil"}, {"Terry Pratchett", "Pratchett, Terry"}}; m.Series != "Omens" || m.SeriesIndex != 1 || len(m.Authors) != 2 || m.Authors[0] != want[0] || m.Authors[1].Name != want[1].Name {
		t.Fatalf("%+v", m)
	}
}

func TestBadEPUB(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("no zip"), epub(t, "<package><metadata>"), epub(t, `<!DOCTYPE x [<!ENTITY a "b">]><package/>`),
		epub(t, "<package>"+strings.Repeat("<a>", 5000))} {
		if _, err := readEPUB(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Fatalf("accepted %.40q", b)
		}
	}
}

func FuzzOPF(f *testing.F) {
	f.Add([]byte(`<package><metadata><title>x</title><creator>A, B</creator><identifier>ISBN 97</identifier></metadata></package>`))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, _ := readOPF(bytes.NewReader(b))
		m.tidy()
		sortTitle(m.Title, m.Language)
	})
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{
		"Queirós, Eça de":               "Eça de Queirós",
		"Neil Gaiman, Terry Pratchett":  "Neil Gaiman|Terry Pratchett",
		"Neil Gaiman & Terry Pratchett": "Neil Gaiman|Terry Pratchett",
		"A One; Two, B":                 "A One|B Two",
		"Homer":                         "Homer",
		"":                              "",
	} {
		var got []string
		for _, a := range splitAuthors(in, false) {
			got = append(got, a.Name)
		}
		if strings.Join(got, "|") != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"Livros/Eça de Queirós - Os Maias.pdf":                             "Os Maias/Eça de Queirós",
		"Livros/Eça de Queirós/Os Maias (3)/Os Maias - Eça de Queirós.pdf": "Os Maias/Eça de Queirós",
		"Eça de Queirós/Eça de Queirós - Os Maias.pdf":                     "Os Maias/Eça de Queirós",
		"a_plain_name.pdf": "a plain name/",
		"Just a title.pdf": "Just a title/",
	} {
		m := fromName(in)
		got := m.Title + "/"
		for _, a := range m.Authors {
			got += a.Name
		}
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if key("J.R.R. Tolkien") != key("J. R. R. Tolkien") || key("Eça") != key("ec\u0327a") {
		t.Error("key")
	}
	if a := sortName(Author{Name: "Eça de Queirós"}); a != "queiros, eca de" {
		t.Error(a)
	}
	for _, c := range [][3]string{{"O Crime do Padre Amaro", "pt", "crime do padre amaro"}, {"O Crime", "por", "crime"}, {"The Hobbit", "", "hobbit"},
		{"A Room", "", "a room"}, {"«Ética»", "", "etica»"}, {"The", "en", "the"}} {
		if got := sortTitle(c[0], c[1]); got != c[2] {
			t.Errorf("%v: %q", c, got)
		}
	}
}

func TestISBN(t *testing.T) {
	for in, want := range map[string]string{
		"978-0-306-40615-7": "9780306406157", "urn:isbn:0306406152": "9780306406157", "080442957X": "9780804429573", "ISBN 0-8044-2957-X": "9780804429573",
		"9780306406158": "", "0306406153": "", "X234567890": "", "é123": "", "": "", "1234567890123": "",
	} {
		if got := isbn13(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestTidy(t *testing.T) {
	m := Meta{Title: " a\x00\n b \xff", Description: strings.Repeat("é", maxAbout), Year: 101, SeriesIndex: 3, Authors: []Author{{Name: "Unknown"}, {Name: "X Y"}, {Name: "x  y"}}}
	m.tidy()
	if m.Title != "a b" || m.Year != 0 || m.SeriesIndex != 0 || len(m.Authors) != 1 || len(m.Description) > maxAbout || !strings.HasSuffix(m.Description, "é") {
		t.Fatalf("%q %d %v %v", m.Title, m.Year, m.SeriesIndex, m.Authors)
	}
}
