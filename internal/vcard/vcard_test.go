package vcard

import (
	"strings"
	"testing"
	"time"
)

var now = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

const iphone = "BEGIN:VCARD\r\nVERSION:3.0\r\nPRODID:-//Apple Inc.//iPhone OS 18.0//EN\r\nN:Silva;Ana;Maria;Dra.;\r\nFN:Dra. Ana Maria Silva\r\nORG:Escola\\, Lda;Artes;Sala 3\r\n" +
	"item1.EMAIL;type=INTERNET;type=pref:ana@example.com\r\nitem1.X-ABLabel:Escola\r\nTEL;type=CELL;type=VOICE;type=pref:+351 912 345 678\r\nTEL;type=HOME;type=FAX:212 000 111\r\n" +
	"item2.ADR;type=HOME:;;Rua Nova 3;Lisboa;;1000-001;Portugal\r\nitem2.X-ABADR:pt\r\nBDAY;X-APPLE-OMIT-YEAR=1604:1604-04-12\r\nX-CUSTOM;X-P=\"a;b\":kept\\, as is\r\nUID:ABC-1\r\nEND:VCARD\r\n"

func parse(t *testing.T, s string) *Card {
	t.Helper()
	c, err := Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestReadAndChange(t *testing.T) {
	c := parse(t, iphone)
	in := c.Info()
	if in.Name != "Dra. Ana Maria Silva" || in.First != "Ana" || in.Org != "Escola, Lda" || in.Dept != "Artes" || in.Birthday != "--04-12" ||
		in.Emails[0].Type != "Escola" || in.Phones[0].Type != "mobile" || in.Phones[1].Type != "fax" || in.Addresses[0].Code != "1000-001" {
		t.Fatalf("%+v", in)
	}
	// Saved as it is, only the date of the change is new.
	if err := c.Apply(in, now); err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(strings.Replace(iphone, "END:", "REV:20270101T120000Z\r\nEND:", 1), "type=", "TYPE=")
	want = strings.ReplaceAll(want, "X-ABLabel", "X-ABLABEL")
	if got := c.Encode(); got != want {
		t.Fatalf("\n%s\n%s", got, want)
	}

	in = c.Info()
	in.Last, in.Dept = "Costa", ""
	in.Phones[0].Value = "+351 961 111 222"
	in.Phones = append(in.Phones, Value{Type: "Praia", Value: "289 1"}, Value{Type: "work", Value: "210 000 000"})
	in.Emails[0].Type = "work"
	in.Addresses = nil
	in.Birthday = "1985-04-12"
	in.Tags = []string{"Amigos", "A, B"}
	if err := c.Apply(in, now); err != nil {
		t.Fatal(err)
	}
	text := c.Encode()
	for _, l := range []string{"FN:Dra. Ana Maria Costa\r\n", "N:Costa;Ana;Maria;Dra.;\r\n", "ORG:Escola\\, Lda;;Sala 3\r\n", "TEL;TYPE=CELL;TYPE=VOICE;TYPE=pref:+351 961 111 222\r\n",
		"item1.EMAIL;TYPE=INTERNET;TYPE=pref;TYPE=WORK:ana@example.com\r\n", "item3.TEL:289 1\r\n", "item3.X-ABLABEL:Praia\r\n", "TEL;TYPE=WORK:210 000 000\r\n", "BDAY:1985-04-12\r\n", "CATEGORIES:Amigos,A\\, B\r\n", "X-CUSTOM;X-P=\"a;b\":kept\\, as is\r\n"} {
		if !strings.Contains(text, l) {
			t.Errorf("no %q in\n%s", l, text)
		}
	}
	for _, l := range []string{"ADR", "X-ABADR", "Escola\r\n"} {
		if strings.Contains(text, l) {
			t.Errorf("%q in\n%s", l, text)
		}
	}
	in = parse(t, text).Info()
	if in.Phones[2].Type != "Praia" || in.Emails[0].Type != "work" || len(in.Tags) != 2 || in.Tags[1] != "A, B" {
		t.Fatalf("%+v", in)
	}
	// One of several goes, and the others stay what they were.
	in.Phones = in.Phones[1:]
	c = parse(t, text)
	if err := c.Apply(in, now); err != nil {
		t.Fatal(err)
	}
	if p := c.Info().Phones; len(p) != 3 || p[0].Type != "fax" || p[1].Type != "Praia" || p[2].Value != "210 000 000" {
		t.Fatalf("%+v", p)
	}
}

func TestNames(t *testing.T) {
	for _, x := range []struct {
		in            Info
		name, n, fail string
	}{
		{Info{Name: "Rui Pedro Alves"}, "Rui Pedro Alves", "Alves;Rui Pedro;;;", ""},
		{Info{Name: "Cher"}, "Cher", ";Cher;;;", ""},
		{Info{Org: "Padaria"}, "Padaria", ";;;;", ""},
		{Info{Emails: []Value{{Value: "a@b.pt"}}}, "a@b.pt", ";;;;", ""},
		{Info{Note: "x"}, "", "", "name"},
		{Info{Name: "A", Birthday: "31/12"}, "", "", "birthday"},
	} {
		c := New("1")
		err := c.Apply(x.in, now)
		if x.fail != "" {
			if err == nil || !strings.Contains(err.Error(), x.fail) {
				t.Errorf("%+v: %v", x.in, err)
			}
			continue
		}
		if err != nil || c.Info().Name != x.name || c.value("N") != x.n {
			t.Errorf("%+v: %v %q %q", x.in, err, c.Info().Name, c.value("N"))
		}
	}
	for in, out := range map[string]string{"19850412": "1985-04-12", "1985-04-12T00:00:00Z": "1985-04-12", "--0412": "--04-12", "--04-12": "--04-12", "1985": "", "--0229": "--02-29", "soon": ""} {
		c := parse(t, "BEGIN:VCARD\nVERSION:4.0\nFN:x\nBDAY:"+in+"\nEND:VCARD")
		if got := c.Info().Birthday; got != out {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestOldFiles(t *testing.T) {
	cards, bad := ParseAll("BEGIN:VCARD\r\nVERSION:2.1\r\nN;CHARSET=ISO-8859-1;ENCODING=QUOTED-PRINTABLE:Gon=E7alves;Jo=E3o=\r\n;;;\r\nFN;CHARSET=UTF-8;ENCODING=QUOTED-PRINTABLE:Jo=C3=A3o Gon=C3=A7alves\r\n" +
		"TEL;CELL;VOICE:912345678\r\nNOTE;QUOTED-PRINTABLE:um, dois=0D=0Atr=C3=AAs\r\nPHOTO;JPEG;ENCODING=BASE64:/9j/4AAQ\r\n SkZJRgAB\r\n\r\nEND:VCARD\r\nBEGIN:VCARD\r\nVERSION:3.0\r\nFN:Ok\r\nEND:VCARD\r\nBEGIN:VCARD\r\nno\r\nEND:VCARD\r\n")
	if len(cards) != 2 || bad != 1 {
		t.Fatal(len(cards), bad)
	}
	in := parse(t, cards[0].Encode()).Info()
	if cards[0].Version() != "3.0" || in.Name != "João Gonçalves" || in.Last != "Gonçalves" || in.First != "João" || in.Phones[0].Type != "mobile" || in.Note != "um, dois\ntrês" {
		t.Fatalf("%+v\n%s", in, cards[0].Encode())
	}
	if kind, img := cards[0].Photo(); kind != "image/jpeg" || len(img) != 12 {
		t.Fatal(kind, len(img))
	}
	if c, _ := ParseAll("BEGIN:VCARD\nVERSION:3.0\nFN:Jo\xe3o\nEND:VCARD"); len(c) != 1 || c[0].Info().Name != "João" {
		t.Fatal(c)
	}
}

func TestMergeAndGroups(t *testing.T) {
	a := parse(t, iphone)
	b := parse(t, "BEGIN:VCARD\nVERSION:4.0\nUID:2\nFN:Ana Silva\nTEL:912345678\nitem1.TEL:213 333 333\nitem1.X-ABLabel:Casa\nEMAIL:ANA@example.com\nEMAIL:outra@example.com\nBDAY:19850412\nTITLE:Professora\nNOTE:Gosta de chá\nCATEGORIES:Amigos\nX-OWN:1\nEND:VCARD")
	a.Merge(b, now)
	in := a.Info()
	if len(in.Phones) != 3 || in.Phones[2].Type != "Casa" || len(in.Emails) != 2 || in.Emails[0].Type != "Escola" || in.Birthday != "1985-04-12" || in.Title != "Professora" ||
		in.Note != "Gosta de chá" || in.Tags[0] != "Amigos" || in.Name != "Dra. Ana Maria Silva" || a.UID() != "ABC-1" || a.value("X-OWN") != "1" {
		t.Fatalf("%+v", in)
	}
	g := parse(t, "BEGIN:VCARD\nVERSION:3.0\nUID:g\nFN:Família\nX-ADDRESSBOOKSERVER-KIND:group\nX-ADDRESSBOOKSERVER-MEMBER:urn:uuid:abc-1\nEND:VCARD")
	if i := g.Info(); !i.IsGroup || len(i.Members) != 1 {
		t.Fatalf("%+v", i)
	}
	if g.SetMember("ABC-1", true, now) || !g.SetMember("ABC-1", false, now) || !g.SetMember("N2", true, now) || g.Info().Members[0] != "n2" {
		t.Fatal(g.Encode())
	}
}

func TestBadCards(t *testing.T) {
	for _, s := range []string{"", "BEGIN:VCARD", "BEGIN:VCALENDAR\nEND:VCALENDAR", "BEGIN:VCARD\nFN\nEND:VCARD", "FN:x\nBEGIN:VCARD\nEND:VCARD", "BEGIN:VCARD\nEND:VCARD\nFN:x", "BEGIN:VCARD\nBEGIN:VCARD\nEND:VCARD\nEND:VCARD"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("%q was read", s)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(iphone)
	f.Fuzz(func(t *testing.T, s string) {
		for _, c := range func() []*Card { c, _ := ParseAll(s); return c }() {
			in := c.Info()
			if c.Apply(in, now) == nil {
				if _, err := Parse(c.Encode()); err != nil {
					t.Fatalf("%q: %v", c.Encode(), err)
				}
			}
			c.Merge(c, now)
			c.Photo()
		}
	})
}
