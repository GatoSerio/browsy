package movies

import (
	"testing"
	"time"
)

func TestHours(t *testing.T) {
	zone, _ := time.LoadLocation("Europe/Lisbon")
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 6, day, hour, minute, 0, 0, zone) } // the 1st is a Monday
	h := hours{Zone: "Europe/Lisbon", Spans: []span{
		{Days: []int{1, 2, 3, 4, 5}, From: 18 * 60, To: 20*60 + 30},
		{Days: []int{5, 6}, From: 20 * 60, To: 60},   // Friday and Saturday, past midnight
		{Days: []int{0}, From: 10 * 60, To: 10 * 60}, // Sunday at ten, for a day
	}}
	if !h.valid() {
		t.Fatal("not valid")
	}
	for _, x := range []struct {
		now, then time.Time
		ok        bool
	}{
		{at(1, 17, 59), at(1, 18, 0), false},
		{at(1, 18, 0), at(1, 20, 30), true},
		{at(1, 20, 30), at(2, 18, 0), false},
		{at(5, 18, 30), at(6, 1, 0), true}, // the two meet
		{at(6, 0, 59), at(6, 1, 0), true},
		{at(6, 1, 0), at(6, 20, 0), false},
		{at(7, 0, 30), at(7, 1, 0), true},
		{at(8, 9, 0), at(8, 10, 0), true},
		{at(1, 18, 0).UTC(), at(1, 20, 30), true},
	} {
		if then, ok := h.open(x.now); ok != x.ok || !then.Equal(x.then) {
			t.Errorf("%s: %s %v, want %s %v", x.now, then, ok, x.then, x.ok)
		}
	}
	for _, bad := range []hours{{}, {Zone: "Europe/Lisbon"}, {Zone: "Nowhere", Spans: h.Spans}, {Zone: "Local", Spans: h.Spans}, {Zone: "UTC", Spans: []span{{Days: []int{7}, To: 1}}},
		{Zone: "UTC", Spans: []span{{Days: []int{1}, From: 1440}}}, {Zone: "UTC", Spans: []span{{From: 1}}}} {
		if bad.valid() {
			t.Errorf("valid: %+v", bad)
		}
	}
}
