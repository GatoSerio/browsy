package api

import (
	"fmt"
	"time"

	"github.com/GatoSerio/browsy/internal/ical"
)

// vtimezone describes a time zone for an event made in the web app, so a
// repeating event stays at its local time across summer time changes in
// every app. It gives the zone's rules as they are now, from the time zone
// database: the yearly change to and from summer time, or one fixed offset.
func vtimezone(loc *time.Location) *ical.Comp {
	tz := &ical.Comp{Name: "VTIMEZONE", Props: []ical.Prop{{Name: "TZID", Value: loc.String()}}}
	year := time.Now().Year()
	type change struct {
		at       time.Time // the instant, UTC
		from, to int       // offsets, seconds
		name     string
	}
	var changes []change
	day := time.Date(year, 1, 1, 12, 0, 0, 0, time.UTC)
	_, prev := day.In(loc).Zone()
	for d := 1; d <= 366; d++ {
		next := day.AddDate(0, 0, 1)
		_, off := next.In(loc).Zone()
		if off != prev {
			// The change happened in the day before: find the hour.
			t := day
			for t.Before(next) {
				h := t.Add(time.Hour)
				if _, o := h.In(loc).Zone(); o != prev {
					name, _ := h.In(loc).Zone()
					changes = append(changes, change{at: h.Truncate(time.Hour), from: prev, to: off, name: name})
					break
				}
				t = h
			}
			prev = off
		}
		day = next
	}
	if len(changes) == 0 || len(changes) > 2 {
		// No summer time (or rules too odd to describe yearly): one offset.
		name, off := time.Now().In(loc).Zone()
		tz.Comps = append(tz.Comps, &ical.Comp{Name: "STANDARD", Props: []ical.Prop{
			{Name: "DTSTART", Value: "19700101T000000"},
			{Name: "TZOFFSETFROM", Value: tzOffset(off)},
			{Name: "TZOFFSETTO", Value: tzOffset(off)},
			{Name: "TZNAME", Value: name},
		}})
		return tz
	}
	for _, c := range changes {
		kind := "STANDARD"
		if c.to > c.from {
			kind = "DAYLIGHT"
		}
		// The change's local time before it, and its rule: the nth (or
		// last) such weekday of the month.
		local := c.at.Add(time.Duration(c.from) * time.Second).UTC()
		n := (local.Day()-1)/7 + 1
		if local.Day()+7 > daysIn(local.Month(), local.Year()) {
			n = -1
		}
		wd := [...]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}[local.Weekday()]
		first := nthWeekday(1970, local.Month(), local.Weekday(), n)
		start := time.Date(1970, local.Month(), first, local.Hour(), local.Minute(), 0, 0, time.UTC)
		tz.Comps = append(tz.Comps, &ical.Comp{Name: kind, Props: []ical.Prop{
			{Name: "DTSTART", Value: start.Format("20060102T150405")},
			{Name: "RRULE", Value: fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(local.Month()), n, wd)},
			{Name: "TZOFFSETFROM", Value: tzOffset(c.from)},
			{Name: "TZOFFSETTO", Value: tzOffset(c.to)},
			{Name: "TZNAME", Value: c.name},
		}})
	}
	return tz
}

func tzOffset(sec int) string {
	sign := "+"
	if sec < 0 {
		sign, sec = "-", -sec
	}
	s := fmt.Sprintf("%s%02d%02d", sign, sec/3600, sec%3600/60)
	if sec%60 != 0 {
		s += fmt.Sprintf("%02d", sec%60)
	}
	return s
}

func daysIn(m time.Month, y int) int {
	return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// nthWeekday is the day of the month of its nth weekday (n -1: the last).
func nthWeekday(y int, m time.Month, wd time.Weekday, n int) int {
	if n > 0 {
		first := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).Weekday()
		return 1 + (int(wd)-int(first)+7)%7 + (n-1)*7
	}
	last := daysIn(m, y)
	lw := time.Date(y, m, last, 0, 0, 0, 0, time.UTC).Weekday()
	return last - (int(lw)-int(wd)+7)%7
}
