package books

import (
	"strings"
	"testing"
)

// What a package file says already stays as it is written.
func TestEditOPFKeeps(t *testing.T) {
	src := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:identifier id="uid">urn:isbn:9780316572132</dc:identifier><dc:title>Old</dc:title><dc:creator id="a">Ana Um</dc:creator><meta refines="#a" property="file-as">Um, Ana</meta>
<dc:language>pt</dc:language><dc:description>&lt;p&gt;Uma &lt;b&gt;família&lt;/b&gt;&lt;/p&gt;</dc:description><dc:rights>mine</dc:rights></metadata></package>`
	want := Meta{Title: "New & better", Authors: []Author{{Name: "Ana Um"}}, Language: "pt", Description: "Uma família", ISBN: "9789722377492", Series: "S", SeriesIndex: 1.5}
	b, err := editOPF([]byte(src), want, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{"Um, Ana", "&lt;b&gt;", "mine", "9780316572132"} {
		if !strings.Contains(string(b), keep) {
			t.Errorf("lost %q in %s", keep, b)
		}
	}
	got, err := readOPF(strings.NewReader(string(b)))
	got.tidy()
	if d := differences(got, want, true); err != nil || len(d) > 0 {
		t.Fatal(d, err)
	}
	// From nothing.
	b, err = editOPF([]byte(emptyOPF), want, false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = readOPF(strings.NewReader(string(b)))
	got.tidy()
	if d := differences(got, want, true); len(d) > 0 {
		t.Fatalf("%v %s", d, b)
	}
}

func TestSuggest(t *testing.T) {
	b := Meta{Title: "Os Maias", Authors: []Author{{Name: "Eça de Queirós"}}, Language: "pt", Year: 1888}
	all := []found{
		{Source: "A", Title: "The Maias", Authors: []string{"Eça de Queirós"}, Language: "en", Description: "A family"},
		{Source: "B", Title: "Os Maias", Authors: []string{"Someone Else"}, Description: "Wrong"},
		{Source: "C", Title: "Os Maias: Episódios da Vida Romântica", Authors: []string{"Eca de Queiros"}, Language: "por", Publisher: "Livros do Brasil", Year: 2010, ISBN: "9789722377492", Cover: "ol:1"},
		{Source: "D", Title: "Os Maias", Authors: []string{"Eça de Queirós"}, Publisher: "Porto Editora", Description: "Uma família"},
	}
	say := func(b Meta, byHand bool) string {
		var s []string
		for _, x := range suggest(b, byHand, false, surely(b, all)) {
			f := x.Field + "=" + x.Source
			if !x.Missing {
				f += "!"
			}
			s = append(s, f)
		}
		return strings.Join(s, " ")
	}
	if s := say(b, false); s != "publisher=C year=C! isbn=C description=D cover=C!" {
		t.Error(s)
	}
	if s := say(b, true); s != "publisher=C isbn=C description=D cover=C!" {
		t.Error("by hand:", s)
	}
	b.ISBN = "9780316572132" // another edition: nothing of C's
	if s := say(b, false); s != "description=D" {
		t.Error("another edition:", s)
	}
}
