package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type tEvents struct {
	Events []struct{ Event, Only, Title, Calendar, Start, End, Place, Notes, Repeats string }
	More   bool
}

func (l tEvents) String() string {
	out := []string{}
	for _, e := range l.Events {
		out = append(out, e.Title+" "+e.Start)
	}
	return strings.Join(out, ", ")
}

func TestAgentsCalendar(t *testing.T) {
	e, admin, ana := filesEnv(t)
	srvOf(e).clock, _ = time.LoadLocation("Europe/Lisbon")
	a, _, _ := admin.agent("Claude", "calendar")
	b, _, _ := ana.agent("Muse", "calendar")
	f, _, _ := admin.agent("Files", "files")
	if s := strings.Join(f.tools(), " "); strings.Contains(s, "calendar_") || strings.Contains(s, "notes_") || strings.Contains(s, "recipes_") {
		t.Fatal(s)
	}
	events := func(who tAgent, args map[string]any) (l tEvents) {
		t.Helper()
		who.gets("calendar_events", args, &l)
		return l
	}

	var added struct {
		Added  int
		Events []struct{ Event, NotAdded string }
	}
	a.gets("calendar_add", map[string]any{"events": []map[string]any{
		{"title": "Dentist", "start": "2027-03-05T10:00", "place": "Rua Nova 3", "notes": "Bring the X-ray; and, the card", "reminders": []int{60}},
		{"title": "Holiday", "start": "2027-03-26", "end": "2027-03-28"},
		{"title": "Swimming", "start": "2027-03-22T18:00", "end": "2027-03-22T18:45", "repeat": "weekly", "until": "2027-04-12"},
		{"title": "Wrong", "start": "Friday"},
	}}, &added)
	if added.Added != 3 || added.Events[3].NotAdded == "" {
		t.Fatalf("%+v", added)
	}
	dentist, holiday, swim := added.Events[0].Event, added.Events[1].Event, added.Events[2].Event
	march := map[string]any{"from": "2027-03-01", "to": "2027-04-30"}
	const all = "Dentist 2027-03-05T10:00, Swimming 2027-03-22T18:00, Holiday 2027-03-26, Swimming 2027-03-29T18:00, Swimming 2027-04-05T18:00, Swimming 2027-04-12T18:00"
	l := events(a, march)
	if l.String() != all || l.Events[0].End != "2027-03-05T11:00" || l.Events[2].End != "2027-03-28" || l.Events[0].Notes != "Bring the X-ray; and, the card" || l.Events[1].Only == "" || l.Events[0].Only != "" {
		t.Fatalf("%+v", l)
	}
	if l := events(a, map[string]any{"from": "2027-03-28", "to": "2027-03-28"}); l.String() != "Holiday 2027-03-26" {
		t.Fatal(l)
	}
	if l := events(a, map[string]any{"text": "swimming"}); len(l.Events) != 1 {
		t.Fatal(l)
	}
	if l := events(a, map[string]any{"text": "x-ray nova"}); l.String() != "Dentist 2027-03-05T10:00" {
		t.Fatal(l)
	}
	if l := events(b, march); len(l.Events) != 0 {
		t.Fatal(l)
	}
	var found struct{ Found map[string]tEvents }
	if a.gets("search", map[string]any{"text": "dentist"}, &found); len(found.Found["calendar_events"].Events) != 1 {
		t.Fatalf("%+v", found)
	}
	a.no("calendar_add", map[string]any{"events": []map[string]any{{"title": "x", "start": "2027-01-01", "calendar": 99}}}, "no such calendar")
	b.no("calendar_add", map[string]any{"events": []map[string]any{{"title": "x", "start": "2027-01-01", "calendar": 1}}}, "no such calendar")
	a.no("calendar_events", map[string]any{"from": "2027-01-01", "to": "2029-01-01"}, "a year apart")

	// Changes wait for a yes, and can be undone.
	var out tOut
	a.gets("calendar_suggest_changes", map[string]any{"title": "Tidy", "why": "sure", "events": []map[string]any{
		{"event": dentist, "start": "2027-03-05T11:30", "title": "Dentist, Ana"},
		{"event": holiday, "remove": true},
		{"event": swim, "only": l.Events[3].Only, "place": "The other pool"},
		{"event": swim, "only": l.Events[4].Only, "remove": true},
		{"event": swim, "title": "Swimming class"},
		{"event": swim, "start": "2027-03-22T19:00"},
		{"event": dentist, "title": "Dentist"},
		{"event": "1/none.ics", "remove": true},
	}}, &out)
	if out.Suggested != 5 || len(out.LeftOut) != 3 {
		t.Fatalf("%+v", out)
	}
	if l := events(a, march); l.String() != all {
		t.Fatal(l)
	}
	id := admin.suggestions()[0].ID
	items := admin.suggestion(id)
	ids := []int64{}
	for _, x := range items {
		ids = append(ids, x.ID)
	}
	if c := items[0].Changes; len(ids) != 5 || len(c) != 3 || c[1].From != "2027-03-05 10:00" || c[2].To != "2027-03-05 12:30" {
		t.Fatalf("%+v", items)
	}
	if w := admin.answers("yes", ids...); len(w) != 0 {
		t.Fatal(w)
	}
	l = events(a, march)
	if s := l.String(); s != "Dentist, Ana 2027-03-05T11:30, Swimming class 2027-03-22T18:00, Swimming 2027-03-29T18:00, Swimming class 2027-04-12T18:00" || l.Events[2].Place != "The other pool" || l.Events[2].End != "2027-03-29T18:45" {
		t.Fatalf("%+v", l)
	}
	if w := admin.answers("undo", ids...); len(w) != 0 {
		t.Fatal(w)
	}
	if l := events(a, march); l.String() != all {
		t.Fatal(l)
	}

	// What changed since stays.
	admin.answers("wait", ids...)
	admin.answers("yes", ids[0])
	var web []struct {
		Calendar   int64
		Name, UID  string
		ETag, Data string
	}
	json.Unmarshal(admin.ok("GET", "/api/calendars/events?from=2027-03-05T00:00:00Z&to=2027-03-06T00:00:00Z", nil, 200), &web)
	if len(web) != 1 || !strings.Contains(web[0].Data, "TZID=Europe/Lisbon:20270305T113000") || !strings.Contains(web[0].Data, "VALARM") {
		t.Fatalf("%+v", web)
	}
	admin.ok("PUT", "/api/calendars/"+itoa(web[0].Calendar)+"/events", map[string]any{"name": web[0].Name, "summary": "Mine", "start": "2027-03-05T12:00", "end": "2027-03-05T13:00", "tz": "Europe/Lisbon"}, 200)
	if w := admin.answers("undo", ids[0]); len(w) != 1 {
		t.Fatal(w)
	}
	if l := events(a, map[string]any{"from": "2027-03-05", "to": "2027-03-05"}); l.String() != "Mine 2027-03-05T12:00" {
		t.Fatal(l)
	}

	// Shared to look at: seen, and no more.
	admin.ok("PUT", "/api/calendars/"+itoa(web[0].Calendar)+"/shares", map[string]any{"userId": userID(t, e, "ana"), "access": "read"}, 200)
	if l := events(b, march); len(l.Events) != 6 {
		t.Fatal(l)
	}
	b.no("calendar_add", map[string]any{"events": []map[string]any{{"title": "x", "start": "2027-01-01", "calendar": web[0].Calendar}}}, "look at only")
	b.gets("calendar_suggest_changes", map[string]any{"title": "t", "why": "w", "events": []map[string]any{{"event": swim, "remove": true}}}, &out)
	if out.Suggested != 0 {
		t.Fatal(out)
	}

	// Nobody told Browsy where it is: the person's events do.
	srvOf(e).clock = time.UTC
	if l := events(a, map[string]any{"from": "2027-04-05", "to": "2027-04-05"}); l.String() != "Swimming 2027-04-05T18:00" {
		t.Fatal(l)
	}
}
