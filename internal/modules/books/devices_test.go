package books

import (
	"strings"
	"testing"
)

func TestDownloadName(t *testing.T) {
	for _, c := range [][3]string{
		{"Os Maias", "Eça de Queirós", "Os Maias - Eca de Queiros.kepub.epub"},
		{"ÁGUA: a \"história\"/fim", "Ángel Ñ.", "AGUA a historia fim - Angel N.kepub.epub"},
		{"Война и мир", "Толстой", "Book 7.kepub.epub"},
		{"Æon", "", "Aeon.kepub.epub"},
		{"..", "x\r\ny", "Book 7.kepub.epub"},
	} {
		b := &bookInfo{ID: 7, Title: c[0]}
		if c[1] != "" {
			b.Authors = []authorRef{{Name: c[1]}}
		}
		if got := downloadName(b, "kepub"); got != c[2] {
			t.Errorf("%q: %q, want %q", c[0], got, c[2])
		}
	}
}

func TestPairs(t *testing.T) {
	var p pairs
	a := p.start("Kobo", "192.0.2.1", "192.0.2.0/24", false)
	other := p.start("Kobo", "198.51.100.1", "198.51.100.0/24", false)
	if p.byCode(strings.ToLower(a.code[:3])+" - "+a.code[3:]) != a || p.byCode("") != nil {
		t.Fatal("not found by its code")
	}
	// One network asking for many codes only loses its own.
	for range 20 {
		p.start("x", "192.0.2.2", "192.0.2.0/24", false)
	}
	if p.byCode(a.code) != nil || p.byCode(other.code) != other || len(p.all) != 1+maxNetworkPair {
		t.Fatalf("%d waiting", len(p.all))
	}
	// The password is handed out once, to who has the secret.
	other.password = "pw"
	if p.byCode(other.code) != nil {
		t.Fatal("a used code still works")
	}
	if c, pw := p.ask(""); c != "" || pw != "" {
		t.Fatal("no secret, yet an answer")
	}
	if _, pw := p.ask(other.secret); pw != "pw" {
		t.Fatal(pw)
	}
	if c, pw := p.ask(other.secret); c != "" || pw != "" {
		t.Fatal("handed out twice")
	}
}
