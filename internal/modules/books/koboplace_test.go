package books

import (
	"fmt"
	"strings"
	"testing"
)

func TestKoboPlaceIn(t *testing.T) {
	cs := []chapter{{"OEBPS/cover.xhtml", 100}, {"OEBPS/Text/Um dois.xhtml", 300}, {"OEBPS/Text/c2.xhtml", 600}}
	for _, c := range []struct {
		source       string
		in, progress float64
		at           int64
		frac         float64
	}{
		{"OEBPS/Text/c2.xhtml", .25, .9, 2, .25},
		{"OEBPS/Text/c2.xhtml#kobo.1.2", .25, .9, 2, .25},
		{"abc!OEBPS!Text/c2.xhtml", .25, .9, 2, .25},
		{"text/Um%20dois.xhtml", .5, .9, 1, .5},
		{"Text/xc2.xhtml", .5, .7, 2, .5}, // unknown: by the whole
		{"", 0, .25, 1, .5},
		{"", 0, 1, 2, 1},
	} {
		at, frac, _ := placeIn(cs, c.source, c.in, c.progress)
		if at != c.at || frac < c.frac-1e-9 || frac > c.frac+1e-9 {
			t.Errorf("%+v: %d %v", c, at, frac)
		}
	}
	if at, frac, _ := placeIn(nil, "x", 1, 1); at != 0 || frac != 0 {
		t.Error(at, frac)
	}
}

func TestKoboMarks(t *testing.T) {
	m, err := marksOf(strings.NewReader(`<?xml version="1.0"?>
<html xmlns="http://www.w3.org/1999/xhtml"><head><title>Not this</title><style>p { x: y }</style></head><body>
<img src="a.jpg"/><h1>Um</h1>
<p>Era 😀. Uma <i>vez.</i> Fim!</p><script>no</script><p> </p><p>Depois.</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	// Um | Era 😀._ | Uma_ | vez. | _Fim! | Depois.
	if got := fmt.Sprint(*m); got != "{30 [{kobo.1.1 0} {kobo.2.1 0} {kobo.3.1 2} {kobo.3.2 10} {kobo.3.3 14} {kobo.3.4 18} {kobo.5.1 23}]}" {
		t.Fatal(got)
	}
	for frac, want := range map[float64]string{0: "kobo.1.1", .04: "kobo.2.1", .2: "kobo.3.1", .5: "kobo.3.3", 1: m.Marks[len(m.Marks)-1].ID} {
		if x := m.at(frac); x.ID != want {
			t.Error(frac, x)
		}
	}
	for _, x := range m.Marks[1:] { // there and back
		if frac, ok := m.frac(x.ID); !ok || frac > 0 && m.at(frac).ID != x.ID {
			t.Error(x, frac)
		}
	}
	if _, ok := m.frac("kobo.9.9"); ok || (&koboMarks{}).at(1) != nil {
		t.Error("found")
	}
}
