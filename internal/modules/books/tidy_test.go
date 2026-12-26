package books

import (
	"strings"
	"testing"
)

func TestPattern(t *testing.T) {
	full := Meta{Title: "The Hound of the Baskervilles", Authors: []Author{{Name: "Arthur Conan Doyle"}}, Series: "Sherlock Holmes", SeriesIndex: 5, Year: 1902}
	for _, c := range []struct {
		pattern string
		m       Meta
		want    string
	}{
		{tidyDefault, full, "Arthur Conan Doyle/Sherlock Holmes/05. The Hound of the Baskervilles - Arthur Conan Doyle (1902)"},
		{tidyDefault, Meta{Title: "Sem mais"}, "Sem mais"},
		{tidyDefault, Meta{Title: "../../etc/passwd", Authors: []Author{{Name: ".."}}}, "-..-etc-passwd"},
		{tidyDefault, Meta{Title: "Dune: Part <One>?", Authors: []Author{{Name: "J.R."}}}, "J.R/Dune - Part One - J.R"},
		{"{author}/{title}", Meta{Title: "X"}, "Unknown/X"},
		{"{title}", Meta{Title: ".hidden."}, "hidden"},
		{"/../{title}/", Meta{Title: "X"}, "X"},
		{"<{series} {seriesIndex} - >{title}", Meta{Title: "X", Series: "S"}, "X"},
		{"<{seriesIndex} >{title}", Meta{Title: "X", Series: "S", SeriesIndex: 1.5}, "01.5 X"},
		{"{authors} - {title}", Meta{Title: "X", Authors: []Author{{Name: "A"}, {Name: "B"}}}, "A, B - X"},
		{"{title}", Meta{Title: strings.Repeat("é", 300)}, strings.Repeat("é", 90)},
		{"{title}", Meta{Title: "Cafe\u0301"}, "Café"},
	} {
		ps, err := parsePattern(c.pattern)
		if err != nil {
			t.Fatal(c.pattern, err)
		}
		if got := fillPattern(ps, c.m); got != c.want {
			t.Errorf("%s: %q, want %q", c.pattern, got, c.want)
		}
	}
	for _, bad := range []string{"", "x", "<{title}>", "{title", "{title}}", "<{title}<x>>", "{title}>", "<{title}", "{title}{nope}", "{title}" + strings.Repeat("x", 300)} {
		if _, err := parsePattern(bad); err == nil {
			t.Errorf("%q is allowed", bad)
		}
	}
}

func FuzzPattern(f *testing.F) {
	f.Add(tidyDefault, "Dune", "Frank Herbert", "Dune")
	f.Fuzz(func(t *testing.T, pattern, title, author, series string) {
		ps, err := parsePattern(pattern)
		if err != nil {
			return
		}
		m := Meta{Title: title, Authors: []Author{{Name: author}}, Series: series, SeriesIndex: 2}
		m.tidy()
		out := fillPattern(ps, m)
		if strings.ContainsAny(out, "\\:*?\"<>|\x00\n") {
			t.Fatalf("%q", out)
		}
		for _, seg := range strings.Split(out, "/") {
			if out != "" && (seg == "" || seg[0] == '.' || seg[len(seg)-1] == '.' || len(seg) > 180) {
				t.Fatalf("%q", out)
			}
		}
	})
}

// A PDF says nothing of itself: its name, once tidied, still tells all.
func TestNameAfterTidy(t *testing.T) {
	ps, _ := parsePattern(tidyDefault)
	for _, m := range []Meta{
		{Title: "The Hound of the Baskervilles", Authors: []Author{{Name: "Arthur Conan Doyle"}}, Series: "Sherlock Holmes", SeriesIndex: 5, Year: 1902},
		{Title: "Os Maias", Authors: []Author{{Name: "Eça de Queirós"}}, Year: 1888},
		{Title: "Sozinho"},
		{Title: "1984", Authors: []Author{{Name: "George Orwell"}}},
	} {
		got := fromName("Livros/" + fillPattern(ps, m) + ".pdf")
		if got.Title != m.Title || got.Year != m.Year || got.Series != m.Series || got.SeriesIndex != m.SeriesIndex || len(got.Authors) != len(m.Authors) || len(m.Authors) > 0 && got.Authors[0].Name != m.Authors[0].Name {
			t.Errorf("%+v, want %+v", got, m)
		}
	}
}
