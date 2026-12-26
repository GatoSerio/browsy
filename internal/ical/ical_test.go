package ical

import (
	"strings"
	"testing"
	"time"
)

const sample = "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\n" +
	"BEGIN:VTIMEZONE\r\nTZID:Europe/Lisbon\r\nEND:VTIMEZONE\r\n" +
	"BEGIN:VEVENT\r\nUID:abc-1\r\nDTSTART;TZID=Europe/Lisbon:20261214T100000\r\nDTEND;TZID=Europe/Lisbon:20261214T113000\r\n" +
	"SUMMARY:Dentist\\, with Ana\r\nDESCRIPTION:A long line that goes on and on and on and on and on and on and on and o\r\n n and folds\r\n" +
	"X-OTHER-APP;X-PARAM=\"a:b\":kept\r\nBEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT15M\r\nEND:VALARM\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"

func TestParseAndEncode(t *testing.T) {
	c, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	ev := c.Comps[1]
	if ev.Name != "VEVENT" || ev.Value("UID") != "abc-1" || UnescapeText(ev.Value("SUMMARY")) != "Dentist, with Ana" {
		t.Fatalf("event: %+v", ev)
	}
	if !strings.HasSuffix(ev.Value("DESCRIPTION"), "on and folds") {
		t.Fatalf("unfolding: %q", ev.Value("DESCRIPTION"))
	}
	if p := ev.Prop("X-OTHER-APP"); p == nil || p.Param("X-PARAM") != "a:b" || p.Value != "kept" {
		t.Fatalf("other app's property: %+v", p)
	}
	out := Encode(c)
	for _, line := range strings.Split(out, "\r\n") {
		if len(line) > 75 {
			t.Fatalf("line not folded: %q", line)
		}
	}
	again, err := Parse(out)
	if err != nil || Encode(again) != out {
		t.Fatalf("round trip: %v\n%s", err, out)
	}
	if len(ev.Comps) != 1 || ev.Comps[0].Name != "VALARM" {
		t.Fatalf("alarm lost")
	}
}

func TestParseRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"empty":      "",
		"not a cal":  "BEGIN:VEVENT\r\nEND:VEVENT\r\n",
		"unbalanced": "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VCALENDAR\r\n",
		"two roots":  "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\nBEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n",
		"no colon":   "BEGIN:VCALENDAR\r\nSUMMARY\r\nEND:VCALENDAR\r\n",
		"bad name":   "BEGIN:VCALENDAR\r\nSUM MARY:x\r\nEND:VCALENDAR\r\n",
		"open quote": "BEGIN:VCALENDAR\r\nX;A=\"b:c\r\nEND:VCALENDAR\r\n",
		"too deep":   "BEGIN:VCALENDAR\r\n" + strings.Repeat("BEGIN:X\r\n", 10) + strings.Repeat("END:X\r\n", 10) + "END:VCALENDAR\r\n",
		"outside":    "SUMMARY:x\r\nBEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n",
	} {
		if _, err := Parse(text); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	many := "BEGIN:VCALENDAR\r\n" + strings.Repeat("BEGIN:VEVENT\r\nEND:VEVENT\r\n", MaxComps+1) + "END:VCALENDAR\r\n"
	if _, err := Parse(many); err != ErrLimit {
		t.Errorf("too many components: %v", err)
	}
}

func TestInspect(t *testing.T) {
	c, _ := Parse(sample)
	o, err := Inspect(c, []string{"VEVENT"})
	if err != nil || o.UID != "abc-1" || o.Component != "VEVENT" {
		t.Fatalf("%+v %v", o, err)
	}
	// 10:00 Lisbon in December is 10:00 UTC; the range is a day wider.
	if o.Start == nil || !o.Start.Equal(time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("start %v", o.Start)
	}
	if o.End == nil || !o.End.Equal(time.Date(2026, 12, 15, 11, 30, 0, 0, time.UTC)) {
		t.Errorf("end %v", o.End)
	}
	if _, err := Inspect(c, []string{"VTODO"}); err == nil {
		t.Error("an event in a tasks-only calendar")
	}
	two, _ := Parse("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTART:20260101T100000Z\r\nEND:VEVENT\r\nBEGIN:VEVENT\r\nUID:b\r\nDTSTART:20260101T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if _, err := Inspect(two, []string{"VEVENT"}); err == nil {
		t.Error("two events in one object")
	}
	noUID, _ := Parse("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART:20260101T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if _, err := Inspect(noUID, []string{"VEVENT"}); err == nil {
		t.Error("no UID")
	}
	// Repeating forever: no end. Repeating until a date: ends then.
	forever, _ := Parse("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTART:20260101T100000Z\r\nRRULE:FREQ=WEEKLY\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if o, _ := Inspect(forever, []string{"VEVENT"}); o.End != nil {
		t.Errorf("forever has an end: %v", o.End)
	}
	until, _ := Parse("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:a\r\nDTSTART;VALUE=DATE:20260101\r\nRRULE:FREQ=WEEKLY;UNTIL=20260301\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if o, _ := Inspect(until, []string{"VEVENT"}); o.End == nil || o.End.Before(time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("until: %v", o.End)
	}
	// A task without dates is always in range.
	todo, _ := Parse("BEGIN:VCALENDAR\r\nBEGIN:VTODO\r\nUID:t\r\nSUMMARY:Milk\r\nEND:VTODO\r\nEND:VCALENDAR\r\n")
	if o, err := Inspect(todo, []string{"VEVENT", "VTODO"}); err != nil || o.Start != nil || o.End != nil {
		t.Errorf("task: %+v %v", o, err)
	}
}

func TestDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"PT1H30M": 90 * time.Minute, "-PT15M": -15 * time.Minute, "P1D": 24 * time.Hour, "P2W": 14 * 24 * time.Hour, "P1DT2H": 26 * time.Hour,
	} {
		if d, err := Duration(in); err != nil || d != want {
			t.Errorf("%s: %v %v", in, d, err)
		}
	}
	for _, bad := range []string{"", "1H", "PT", "PTH", "P1H", "PT1D", "P99999999999D"} {
		if _, err := Duration(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestEscape(t *testing.T) {
	s := "a, b; c\\d\nnew line"
	if UnescapeText(EscapeText(s)) != s {
		t.Fatalf("%q", EscapeText(s))
	}
}
