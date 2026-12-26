package books

import "testing"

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
		at, frac := placeIn(cs, c.source, c.in, c.progress)
		if at != c.at || frac < c.frac-1e-9 || frac > c.frac+1e-9 {
			t.Errorf("%+v: %d %v", c, at, frac)
		}
	}
	if at, frac := placeIn(nil, "x", 1, 1); at != 0 || frac != 0 {
		t.Error(at, frac)
	}
}
