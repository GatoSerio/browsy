package xmlsafe

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func read(s string) error {
	_, err := io.ReadAll(iotest.OneByteReader(NewReader(strings.NewReader(s))))
	return err
}

func TestWithinLimits(t *testing.T) {
	for _, s := range []string{
		`<?xml version="1.0" encoding="UTF-8"?><a b="1" c='>' d="<x>"><e/><f></f></a>`,
		// Markup inside comments, CDATA and processing instructions is not nesting.
		`<a><!-- <b><b><b> --><![CDATA[<c><c><c> ]] > ]]><?pi <d><d> ?></a>`,
		strings.Repeat("<a>", MaxDepth) + strings.Repeat("</a>", MaxDepth),
		strings.Repeat("<a/>", 10*MaxDepth),
		strings.Repeat("<a></a>", 10*MaxDepth),
		"<a" + strings.Repeat(` x="1"`, MaxAttrs) + "/>",
	} {
		if err := read(s); err != nil {
			t.Errorf("%.60q: %v", s, err)
		}
	}
}

func TestOverLimits(t *testing.T) {
	for _, s := range []string{
		strings.Repeat("<a>", MaxDepth+1),
		strings.Repeat(`<a xmlns:x="y">`, MaxDepth+1),
		"<a" + strings.Repeat(` x="1"`, MaxAttrs+1) + "/>",
		"<a" + strings.Repeat(` x`, MaxAttrs+1) + ">",      // attributes without values
		"<a" + strings.Repeat(` x=">"`, MaxAttrs+1) + "/>", // ">" in values does not end the tag
	} {
		if err := read(s); !errors.Is(err, ErrLimit) {
			t.Errorf("%.60q: err %v, want ErrLimit", s, err)
		}
	}
}

func TestTotalAttrs(t *testing.T) {
	old := MaxTotalAttrs
	MaxTotalAttrs = 1000
	t.Cleanup(func() { MaxTotalAttrs = old })
	if err := read(strings.Repeat(`<a b="1"/>`, 1000)); err != nil {
		t.Fatal(err)
	}
	if err := read(strings.Repeat(`<a b="1"/>`, 1001)); !errors.Is(err, ErrLimit) {
		t.Fatalf("err %v", err)
	}
}

// The decoder sees the error, and reads nothing past it.
func TestDecoderStops(t *testing.T) {
	dec := xml.NewDecoder(NewReader(strings.NewReader(strings.Repeat("<a>", 1<<20))))
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			if !errors.Is(err, ErrLimit) {
				t.Fatalf("err %v", err)
			}
			break
		}
		if _, ok := tok.(xml.StartElement); ok {
			depth++
		}
	}
	if depth > MaxDepth {
		t.Fatalf("decoder saw %d levels", depth)
	}
}

// Through a Reader, the decoder either stops with ErrLimit or sees exactly
// what it sees without one; and it never gets past the limits.
func FuzzReader(f *testing.F) {
	f.Add(`<a b="1"><c/><!-- <d> --><![CDATA[<e>]]><?p <f>?></a>`)
	f.Add(strings.Repeat("<a>", 300))
	f.Add("<a" + strings.Repeat(" b", 300) + ">")
	f.Fuzz(func(t *testing.T, s string) {
		plain := xml.NewDecoder(strings.NewReader(s))
		plain.Strict = false
		safe := xml.NewDecoder(NewReader(strings.NewReader(s)))
		safe.Strict = false
		depth := 0
		for {
			want, werr := plain.Token()
			got, gerr := safe.Token()
			if errors.Is(gerr, ErrLimit) {
				return
			}
			if werr != nil || gerr != nil {
				if (werr == nil) != (gerr == nil) {
					t.Fatalf("errors differ: %v / %v", werr, gerr)
				}
				return
			}
			switch w := want.(type) {
			case xml.StartElement:
				depth++
				if depth > MaxDepth || len(w.Attr) > MaxAttrs {
					t.Fatalf("decoder got past the limits: depth %d, %d attributes", depth, len(w.Attr))
				}
			case xml.EndElement:
				depth--
			}
			if fmt.Sprint(want) != fmt.Sprint(got) {
				t.Fatalf("tokens differ: %v / %v", want, got)
			}
		}
	})
}

// A quoted ">" in a declaration made the scan leave it early and read the
// "<!--" after it as a real comment, blind to everything that followed,
// while the decoder parsed the nesting. Declarations are refused.
func TestDeclarationRefused(t *testing.T) {
	deep := strings.Repeat("<a>", 1000)
	for _, doc := range []string{
		`<!DOCTYPE r SYSTEM "x> <!--">` + deep,
		`<!DOCTYPE x [<!ENTITY e "x> <!--">]>` + deep,
		`<?xml version="1.0"?><!DOCTYPE r><r/>`,
		`<!ENTITY e "x">`,
	} {
		if _, err := io.Copy(io.Discard, NewReader(strings.NewReader(doc))); err != ErrLimit {
			t.Errorf("%.40q: %v", doc, err)
		}
	}
	for _, doc := range []string{`<r><!-- c --><![CDATA[<a><a>]]></r>`, `<?xml version="1.0"?><r a="<!DOCTYPE"/>`} {
		if _, err := io.Copy(io.Discard, NewReader(strings.NewReader(doc))); err != nil {
			t.Errorf("%q: %v", doc, err)
		}
	}
}
