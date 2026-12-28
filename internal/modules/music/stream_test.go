package music

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSavedAs(t *testing.T) {
	for want, parts := range map[string][]string{
		"Bía Sol - Mar - Onda":     {"Bía Sol", "Mar", "Onda"},
		"AC DC - Who Made Who - A": {"AC/DC", "Who Made Who?", " A\t"},
		"Nova - Chegada":           {"Nova", unknownAlbum, "Chegada"},
		"Chegada":                  {unknownArtist, "", "Chegada"},
		"hidden":                   {"", "", "..hidden"},
	} {
		if got := savedAs(parts...); got != want {
			t.Errorf("%q: %q", want, got)
		}
	}
	long := strings.Repeat("ã", 200)
	if got := savedAs(long, long, long); len(got) > 250 || !utf8.ValidString(got) {
		t.Errorf("%d bytes: %q", len(got), got)
	}
}
