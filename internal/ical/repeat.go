package ical

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// When a repeating event happens, as web/src/lib/ical.ts works it out for the
// calendar page. Keep the two in step.

const (
	mostRepeats = 5000
	mostRounds  = 50000 // days, weeks, months or years looked at
	day         = 24 * time.Hour
)

var weekdays = map[string]time.Weekday{"SU": 0, "MO": 1, "TU": 2, "WE": 3, "TH": 4, "FR": 5, "SA": 6}

type byDay struct {
	day time.Weekday
	nth int // 2: the second in the month, -1: the last, 0: every one
}

type rule struct {
	freq      string
	interval  int
	count     int
	until     time.Time // no end if zero
	untilDay  bool      // until is a day, that one included
	days      []byDay
	monthDays []int
	months    []int
	setPos    []int
	weekStart time.Weekday
}

func parseRule(v string, loc *time.Location) rule {
	r := rule{interval: 1, weekStart: time.Monday}
	numbers := func(s string) (out []int) {
		for _, n := range strings.Split(s, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(n)); err == nil && n != 0 {
				out = append(out, n)
			}
		}
		return out
	}
	for _, part := range strings.Split(strings.ToUpper(v), ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "FREQ":
			r.freq = v
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				r.interval = min(n, 100000)
			}
		case "COUNT":
			r.count, _ = strconv.Atoi(v)
		case "UNTIL":
			if t, err := time.Parse("20060102", v); err == nil {
				r.until, r.untilDay = t, true
			} else if t, err := time.Parse("20060102T150405Z", v); err == nil {
				r.until = t
			} else if t, err := time.ParseInLocation("20060102T150405", v, loc); err == nil {
				r.until = t
			}
		case "BYDAY":
			for _, d := range strings.Split(v, ",") {
				d = strings.TrimSpace(d)
				if len(d) < 2 {
					continue
				}
				on, ok := weekdays[d[len(d)-2:]]
				nth, err := strconv.Atoi(d[:len(d)-2])
				if ok && (err == nil || len(d) == 2) {
					r.days = append(r.days, byDay{on, nth})
				}
			}
		case "BYMONTHDAY":
			r.monthDays = numbers(v)
		case "BYMONTH":
			r.months = numbers(v)
		case "BYSETPOS":
			r.setPos = numbers(v)
		case "WKST":
			if d, ok := weekdays[v]; ok {
				r.weekStart = d
			}
		}
	}
	return r
}

// onClock is what the clock on the wall shows at t, kept as if it were UTC:
// adding days to that never meets a clock change.
func onClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

// Repeats gives the starts, in order, of an event that starts at start and
// repeats by an RRULE, from from to to. It repeats on the clock of start's own
// time zone. A rule Browsy doesn't know gives start alone.
func Repeats(start time.Time, rrule string, from, to time.Time) (out []time.Time) {
	loc := start.Location()
	r := parseRule(rrule, loc)
	wall := onClock(start)
	first := wall.Truncate(day)
	clock := wall.Sub(first)
	end := to
	if !r.until.IsZero() && !r.untilDay && r.until.Before(end) {
		end = r.until
	}
	n := 0
	// add answers whether to go on. The clock is within a day or so of the
	// moment: that is worked out only near the ends.
	add := func(d time.Time) bool {
		w := d.Add(clock)
		switch {
		case w.Before(wall):
			return true
		case r.untilDay && d.After(r.until), w.After(end.Add(2 * day)):
			return false
		}
		if !w.Before(from.Add(-2 * day)) {
			at := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), 0, loc)
			if at.After(end) {
				return false
			}
			if !at.Before(from) {
				out = append(out, at)
			}
		}
		n++
		return (r.count <= 0 || n < r.count) && len(out) < mostRepeats
	}
	onDay := func(d time.Time) bool {
		return len(r.days) == 0 || slices.ContainsFunc(r.days, func(b byDay) bool { return b.day == d.Weekday() })
	}
	inMonth := func(d time.Time) bool { return len(r.months) == 0 || slices.Contains(r.months, int(d.Month())) }

	for i := range mostRounds {
		var days []time.Time
		var round time.Time // when it begins
		switch by := i * r.interval; r.freq {
		case "DAILY":
			round = first.AddDate(0, 0, by)
			if inMonth(round) && onDay(round) {
				days = []time.Time{round}
			}
		case "WEEKLY":
			round = first.AddDate(0, 0, 7*by-int(first.Weekday()-r.weekStart+7)%7)
			for k := range 7 {
				d := round.AddDate(0, 0, k)
				if inMonth(d) && (len(r.days) == 0 && d.Weekday() == first.Weekday() || len(r.days) > 0 && onDay(d)) {
					days = append(days, d)
				}
			}
		case "MONTHLY":
			round = time.Date(first.Year(), first.Month()+time.Month(by), 1, 0, 0, 0, 0, time.UTC)
			if inMonth(round) {
				days = r.inMonthOf(round, first.Day())
			}
		case "YEARLY":
			round = time.Date(first.Year()+by, 1, 1, 0, 0, 0, 0, time.UTC)
			months := slices.Sorted(slices.Values(r.months))
			if len(months) == 0 {
				months = []int{int(first.Month())}
			}
			for _, m := range months {
				if m >= 1 && m <= 12 {
					days = append(days, r.inMonthOf(time.Date(round.Year(), time.Month(m), 1, 0, 0, 0, 0, time.UTC), first.Day())...)
				}
			}
		default:
			if !start.Before(from) && !start.After(to) {
				out = append(out, start)
			}
			return out
		}
		for k, d := range days {
			if len(r.setPos) > 0 && !slices.Contains(r.setPos, k+1) && !slices.Contains(r.setPos, k-len(days)) {
				continue
			}
			if !add(d) {
				return out
			}
		}
		if round.After(end.Add(2 * day)) {
			break
		}
	}
	return out
}

// inMonthOf are the days the rule picks in a month: startDay if it names none,
// in the months that have it.
func (r rule) inMonthOf(first time.Time, startDay int) (out []time.Time) {
	last := first.AddDate(0, 1, -1).Day()
	for d := 1; d <= last; d++ {
		at := first.AddDate(0, 0, d-1)
		on := slices.ContainsFunc(r.days, func(b byDay) bool {
			if b.day != at.Weekday() {
				return false
			}
			return len(r.monthDays) > 0 || b.nth == 0 || b.nth == (d+6)/7 || b.nth == -((last-d+7)/7)
		})
		ok := d == startDay
		if len(r.monthDays) > 0 {
			ok = (slices.Contains(r.monthDays, d) || slices.Contains(r.monthDays, d-last-1)) && (len(r.days) == 0 || on)
		} else if len(r.days) > 0 {
			ok = on
		}
		if ok {
			out = append(out, at)
		}
	}
	return out
}
