package health

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Sector counters that only grow on a disk that is wearing out. A few
// reallocated sectors on an old disk can stay the same for years; the same
// number growing week after week is the early warning.
var risingCounters = []struct {
	attr    int
	column  string
	name    string
	meaning string
}{
	{attrReallocated, "reallocated", "Reallocated sectors", "the disk is wearing out; keep your backups current"},
	{attrPending, "pending", "Unreadable (pending) sectors", "some data on the disk may already be unreadable; keep your backups current and think about replacing the disk"},
}

// rising compares the counters in r with the samples of the last 30 and
// 7 days and returns a plain-language line for each one that grew.
func (m *Monitor) rising(ctx context.Context, r *Report) []string {
	var out []string
	now := time.Now()
	for _, c := range risingCounters {
		cur := r.Counter(c.attr)
		if cur < 0 {
			continue
		}
		base := func(days int) (int64, bool) {
			var v sql.NullInt64
			m.DB.QueryRowContext(ctx, `SELECT `+c.column+` FROM health_samples WHERE disk = ? AND at >= ? AND `+c.column+` IS NOT NULL
				ORDER BY at LIMIT 1`, r.Disk, now.AddDate(0, 0, -days).Unix()).Scan(&v)
			return v.Int64, v.Valid
		}
		b30, ok30 := base(30)
		if !ok30 || cur <= b30 {
			continue
		}
		line := fmt.Sprintf("%s rose from %d to %d in the last 30 days", c.name, b30, cur)
		if b7, ok7 := base(7); ok7 && b7 > b30 && cur > b7 {
			line += fmt.Sprintf(" (%d of them in the last 7 days)", cur-b7)
		}
		out = append(out, line+": "+c.meaning+".")
	}
	return out
}

// addProblem adds a line to the report's problems, keeping the temperature
// line last, and raises an OK status to a warning.
func addProblem(r *Report, msg string) {
	if r.Hot && len(r.Problems) > 0 {
		r.Problems = append(r.Problems[:len(r.Problems)-1], msg, r.Problems[len(r.Problems)-1])
	} else {
		r.Problems = append(r.Problems, msg)
	}
	if r.Status == OK {
		r.Status = Warning
	}
}

func without(list, drop []string) []string {
	if len(drop) == 0 {
		return list
	}
	out := []string{}
	for _, s := range list {
		if !slices.Contains(drop, s) {
			out = append(out, s)
		}
	}
	return out
}

// trendDetail is what the trend alert remembers: the counters that are
// rising and their values now, so a new alert goes out when they grow
// further, not each time the 30-day window moves on.
func trendDetail(r *Report) string {
	if len(r.trend) == 0 {
		return ""
	}
	var parts []string
	for _, c := range risingCounters {
		for _, line := range r.trend {
			if strings.HasPrefix(line, c.name+" ") {
				parts = append(parts, fmt.Sprintf("%s=%d", c.column, r.Counter(c.attr)))
			}
		}
	}
	return strings.Join(parts, " ")
}

// Trend is how a counter changed over a period of the history.
type Trend struct {
	Counter  string  `json:"counter"` // reallocated, pending, uncorrectable, crc
	First    int64   `json:"first"`
	Last     int64   `json:"last"`
	Change   int64   `json:"change"`   // last - first
	PerMonth float64 `json:"perMonth"` // change per 30 days, from the first and last readings
	Days     float64 `json:"days"`     // days between the first and last readings
}

// Trends sums up each counter over the history points (oldest first).
// Counters without readings are left out.
func Trends(points []HealthPoint) []Trend {
	get := map[string]func(HealthPoint) *int64{
		"reallocated":   func(p HealthPoint) *int64 { return p.Reallocated },
		"pending":       func(p HealthPoint) *int64 { return p.Pending },
		"uncorrectable": func(p HealthPoint) *int64 { return p.Uncorrectable },
		"crc":           func(p HealthPoint) *int64 { return p.CRC },
	}
	out := []Trend{}
	for _, name := range []string{"reallocated", "pending", "uncorrectable", "crc"} {
		var first, last *HealthPoint
		for i := range points {
			if get[name](points[i]) == nil {
				continue
			}
			if first == nil {
				first = &points[i]
			}
			last = &points[i]
		}
		if first == nil {
			continue
		}
		t := Trend{Counter: name, First: *get[name](*first), Last: *get[name](*last)}
		t.Change = t.Last - t.First
		t.Days = float64(last.At-first.At) / 86400
		if t.Days >= 1 {
			t.PerMonth = math.Round(float64(t.Change)/t.Days*30*10) / 10
		} else {
			t.PerMonth = float64(t.Change)
		}
		out = append(out, t)
	}
	return out
}
