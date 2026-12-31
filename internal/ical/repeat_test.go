package ical

import (
	"strings"
	"testing"
	"time"
)

func TestRepeats(t *testing.T) {
	lisbon := Location("Europe/Lisbon")
	from, to := time.Date(2026, 1, 1, 0, 0, 0, 0, lisbon), time.Date(2027, 1, 1, 0, 0, 0, 0, lisbon)
	for _, x := range []struct{ start, rule, want string }{
		{"2026-03-27 09:00", "FREQ=DAILY;COUNT=4", "03-27 09:00 03-28 09:00 03-29 09:00 03-30 09:00"}, // the clock changes on the 29th
		{"2026-03-27 09:00", "FREQ=WEEKLY;BYDAY=MO,FR;UNTIL=20260406", "03-27 09:00 03-30 09:00 04-03 09:00 04-06 09:00"},
		{"2025-01-31 08:00", "FREQ=MONTHLY;COUNT=9", "01-31 08:00 03-31 08:00"},
		{"2025-11-01 08:00", "FREQ=MONTHLY;INTERVAL=5;BYDAY=-1FR", "04-24 08:00 09-25 08:00"},
		{"2020-02-29 08:00", "FREQ=YEARLY;INTERVAL=2", ""},
		{"2020-05-10 08:00", "FREQ=YEARLY;BYMONTH=5;BYDAY=1SU", "05-03 08:00"},
		{"2026-01-05 08:00", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1;COUNT=2", "01-30 08:00 02-27 08:00"},
		{"2026-01-05 08:00", "FREQ=HOURLY", "01-05 08:00"},
		{"2026-01-05 08:00", "FREQ=DAILY;UNTIL=20260106T075959Z", "01-05 08:00"},
	} {
		start, _ := time.ParseInLocation("2006-01-02 15:04", x.start, lisbon)
		var got []string
		for _, at := range Repeats(start, x.rule, from, to) {
			got = append(got, at.Format("01-02 15:04"))
		}
		if s := strings.Join(got, " "); s != x.want {
			t.Errorf("%s %s: %s, want %s", x.start, x.rule, s, x.want)
		}
	}
	if n := len(Repeats(time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC), "FREQ=DAILY", time.Time{}, to)); n != mostRepeats {
		t.Error(n)
	}
}
