package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/ical"
	"github.com/GatoSerio/browsy/internal/push"
)

type tTasks struct {
	Lists []struct {
		ID         int64
		Name       string
		Components []string
	}
	Tasks []struct {
		List                                            int64
		Name, ETag, Title, Notes, Due, Priority, Repeat string
		Done                                            bool
		Reminders                                       []int
	}
}

func (c *client) tasks() (l tTasks) {
	c.e.t.Helper()
	json.Unmarshal(c.ok("GET", "/api/tasks?tz=Europe/Lisbon", nil, 200), &l)
	return l
}

func (l tTasks) String() string {
	out := []string{}
	for _, t := range l.Tasks {
		s := t.Title
		if t.Due != "" {
			s += " " + t.Due
		}
		if t.Done {
			s += " done"
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func TestTasksPage(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-long-pw"}, 200)

	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/calendars", map[string]any{"name": "Compras", "tasks": true}, 200), &made)
	at := "/api/tasks/" + itoa(made.ID)
	l := admin.tasks()
	if len(l.Lists) != 2 || l.Lists[0].Name != "Compras" || len(l.Lists[0].Components) != 1 {
		t.Fatalf("%+v", l)
	}
	add := func(want int, tasks ...map[string]any) {
		t.Helper()
		admin.ok("POST", at, map[string]any{"tasks": tasks}, want)
	}
	add(200, map[string]any{"title": "Leite"}, map[string]any{"title": "Pão", "notes": "do escuro"}, map[string]any{"title": "Dentista", "due": "2027-03-05T10:00", "tz": "Europe/Lisbon", "priority": "high", "reminders": []int{60}},
		map[string]any{"title": "Regar", "due": "2027-03-05", "tz": "Europe/Lisbon", "repeat": "weekly"})
	add(400, map[string]any{"title": "ok"}, map[string]any{"title": " "})
	add(400, map[string]any{"title": "x", "repeat": "daily"})
	add(400, map[string]any{"title": "x", "due": "amanhã"})
	add(400)
	l = admin.tasks()
	if l.String() != "Regar 2027-03-05, Dentista 2027-03-05T10:00, Leite, Pão" || l.Tasks[1].Priority != "high" || l.Tasks[1].Reminders[0] != 60 || l.Tasks[0].Repeat != "weekly" {
		t.Fatalf("%s %+v", l, l)
	}

	// An event goes in no list of only tasks.
	admin.ok("PUT", "/api/calendars/"+itoa(made.ID)+"/events", map[string]any{"summary": "x", "start": "2027-03-05", "end": "2027-03-05", "allDay": true}, 403)

	dentist := l.Tasks[1]
	in := map[string]any{"name": dentist.Name, "etag": dentist.ETag, "title": "Dentista", "due": "2027-03-08T11:30", "tz": "Europe/Lisbon"}
	admin.ok("PUT", at, in, 200)
	admin.ok("PUT", at, in, 412)
	l = admin.tasks()
	if d := l.Tasks[1]; d.Due != "2027-03-08T11:30" || d.Priority != "" || len(d.Reminders) != 1 {
		t.Fatalf("%+v", d)
	}
	tick := func(c *client, name string, done bool, want int) {
		t.Helper()
		c.ok("POST", at+"/done", map[string]any{"name": name, "done": done, "tz": "Europe/Lisbon"}, want)
	}
	milk := l.Tasks[2].Name
	tick(ana, milk, true, 404)
	tick(admin, milk, true, 200)
	if l = admin.tasks(); !strings.HasSuffix(l.String(), "Pão, Leite done") {
		t.Fatal(l)
	}
	tick(admin, milk, false, 200)
	tick(admin, milk, true, 200)

	// Shared, as a shopping list is.
	admin.ok("PUT", "/api/calendars/"+itoa(made.ID)+"/shares", map[string]any{"userId": userID(t, e, "ana"), "access": "write"}, 200)
	tick(ana, l.Tasks[2].Name, true, 200)
	admin.ok("DELETE", at+"/done", nil, 200)
	if l = ana.tasks(); l.String() != "Regar 2027-03-05, Dentista 2027-03-08T11:30" {
		t.Fatal(l)
	}
	own := l.Lists[1].ID
	if own == made.ID {
		own = l.Lists[0].ID
	}
	ana.ok("PUT", at, map[string]any{"name": l.Tasks[1].Name, "list": own, "title": "Dentista da Ana"}, 200)
	if s := admin.tasks().String(); s != "Regar 2027-03-05" {
		t.Fatal(s)
	}
	if s := ana.tasks().String(); s != "Regar 2027-03-05, Dentista da Ana" {
		t.Fatal(s)
	}
	admin.ok("DELETE", at+"?name="+l.Tasks[0].Name, nil, 200)
	if s := admin.tasks().String(); s != "" {
		t.Fatal(s)
	}
}

func todo(lines ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VTODO\r\nUID:t\r\nSUMMARY:T\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"
}

// A task that repeats goes on to its next time, by the clock.
func TestTaskNext(t *testing.T) {
	lisbon, _ := time.LoadLocation("Europe/Lisbon")
	for _, x := range []struct{ rule, due, now, want string }{
		{"FREQ=DAILY", ";VALUE=DATE:20270301", "2027-03-01T20:00", "2027-03-02"},
		{"FREQ=DAILY", ";VALUE=DATE:20270301", "2027-03-09T20:00", "2027-03-09"},
		{"FREQ=DAILY", ";VALUE=DATE:20270301", "2027-02-01T20:00", "2027-03-02"},
		{"FREQ=WEEKLY", ";TZID=Europe/Lisbon:20270322T090000", "2027-03-22T10:00", "2027-03-29T09:00"}, // the clocks change between
		{"FREQ=MONTHLY;COUNT=3", ";VALUE=DATE:20270131", "2027-02-01T10:00", "2027-03-31"},
		{"FREQ=DAILY;COUNT=1", ";VALUE=DATE:20270301", "2027-03-01T10:00", "done"},
		{"FREQ=DAILY;UNTIL=20270302", ";VALUE=DATE:20270302", "2027-03-02T10:00", "done"},
		{"FREQ=YEARLY;INTERVAL=2", ";VALUE=DATE:20270301", "2027-03-01T10:00", "2029-03-01"},
	} {
		now, _ := time.ParseInLocation("2006-01-02T15:04", x.now, lisbon)
		out, err := tickTask(todo("DTSTART"+x.due, "DUE"+x.due, "RRULE:"+x.rule), true, lisbon, now)
		if err != nil {
			t.Fatal(err)
		}
		cal, _ := ical.Parse(out)
		got, _ := readTask(cal, lisbon)
		if got.Done {
			got.Due = "done"
		}
		if got.Due != x.want {
			t.Errorf("%+v: %s\n%s", x, got.Due, out)
		}
	}
	// What an app put there stays, and an iPhone's alarm moves along.
	out, _, err := buildTask(&calObject{Name: "t.ics", Data: todo("DUE;TZID=Europe/Lisbon:20270301T090000", "X-APPLE-SORT-ORDER:5", "BEGIN:VALARM", "ACTION:DISPLAY", "TRIGGER;VALUE=DATE-TIME:20270301T080000Z", "END:VALARM")},
		taskInput{Title: "T", Due: "2027-03-02T09:00", TZ: "Europe/Lisbon"}, time.Now())
	if err != nil || !strings.Contains(out, "X-APPLE-SORT-ORDER:5") || !strings.Contains(out, "TRIGGER;VALUE=DATE-TIME:20270302T080000Z") {
		t.Fatal(err, out)
	}
}

// Which alarms ring when.
func TestRings(t *testing.T) {
	lisbon, _ := time.LoadLocation("Europe/Lisbon")
	alarm := func(trigger string, more ...string) string {
		return "BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER" + trigger + "\r\n" + strings.Join(more, "") + "END:VALARM\r\n"
	}
	for _, x := range []struct{ what, kind, data, want string }{
		{"an hour before", "VEVENT", calEvent("a", "20270305T100000Z", "20270305T110000Z", alarm(":-PT1H")), "2027-03-05T09:00"},
		{"two days before, by the clock", "VEVENT", calEvent("a", "20270329", "20270330", alarm(":-P1DT15H")), "2027-03-27T09:00"},
		{"from the end", "VEVENT", calEvent("a", "20270305T100000Z", "20270305T110000Z", alarm(";RELATED=END:PT0S")), "2027-03-05T11:00"},
		{"each week", "VEVENT", calEvent("a", "20270301T100000Z", "20270301T110000Z", "RRULE:FREQ=WEEKLY;COUNT=3\r\n", alarm(":-PT10M")), "2027-03-01T09:50 2027-03-08T09:50 2027-03-15T09:50"},
		{"seen on the phone", "VEVENT", calEvent("a", "20270305T100000Z", "20270305T110000Z", alarm(":-PT1H", "ACKNOWLEDGED:20270305T090000Z\r\n")), ""},
		{"called off", "VEVENT", calEvent("a", "20270305T100000Z", "20270305T110000Z", "STATUS:CANCELLED\r\n", alarm(":-PT1H")), ""},
		{"by mail", "VEVENT", calEvent("a", "20270305T100000Z", "20270305T110000Z", strings.Replace(alarm(":-PT1H"), "DISPLAY", "EMAIL", 1)), ""},
		{"a task", "VTODO", todo("DUE;TZID=Europe/Lisbon:20270305T100000", strings.TrimSpace(alarm(":-PT15M"))), "2027-03-05T09:45"},
		{"a task at a moment", "VTODO", todo(strings.TrimSpace(alarm(";VALUE=DATE-TIME:20270305T100000Z"))), "2027-03-05T10:00"},
		{"a task that is done", "VTODO", todo("STATUS:COMPLETED", strings.TrimSpace(alarm(";VALUE=DATE-TIME:20270305T100000Z"))), ""},
	} {
		data := x.data
		if x.what == "two days before, by the clock" {
			data = strings.NewReplacer("DTSTART:", "DTSTART;VALUE=DATE:", "DTEND:", "DTEND;VALUE=DATE:").Replace(data)
		}
		cal, err := ical.Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for h := time.Date(2027, 2, 25, 0, 0, 0, 0, lisbon); h.Before(time.Date(2027, 4, 1, 0, 0, 0, 0, lisbon)); h = h.Add(time.Hour) {
			for _, g := range ringsOf(cal, x.kind, 1, lisbon, h, h.Add(time.Hour-time.Second)) {
				got = append(got, g.at.In(lisbon).Format("2006-01-02T15:04"))
			}
		}
		if s := strings.Join(got, " "); s != x.want {
			t.Errorf("%s: %q, want %q", x.what, s, x.want)
		}
	}
	at := time.Date(2027, 3, 5, 10, 0, 0, 0, lisbon)
	for _, x := range []struct {
		lang string
		now  time.Time
		all  bool
		want string
	}{{"pt-PT", at, false, "Hoje, 10:00"}, {"en", at.AddDate(0, 0, -1), true, "Tomorrow"}, {"pt", at.AddDate(0, 0, -9), false, "sexta-feira, 5 de março, 10:00"}, {"en", at.AddDate(0, 0, -9), false, "Friday 5 March, 10:00"}} {
		if s := sayWhen(x.lang, at, x.all, x.now); s != x.want {
			t.Errorf("%q, want %q", s, x.want)
		}
	}
}

func TestRemindersOnDevices(t *testing.T) {
	var knocks atomic.Int32
	var gone atomic.Bool
	maker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if knocks.Add(1); gone.Load() {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer maker.Close()
	allowed := push.Allowed
	push.Allowed = func(at string) bool { return strings.HasPrefix(at, maker.URL) }
	t.Cleanup(func() { push.Allowed = allowed })

	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	s := srvOf(e)
	s.planned = map[string]*remindPlan{}
	device := func(more map[string]any) {
		t.Helper()
		d := map[string]any{"endpoint": maker.URL + "/paulo", "zone": "Europe/Lisbon", "lang": "pt", "keys": map[string]string{"p256dh": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "auth": "BTBZMqHH6r4Tts7J_aSIgg"}}
		for k, v := range more {
			d[k] = v
		}
		admin.ok("PUT", "/api/me/push", d, 200)
	}
	var cals struct{ Calendars []struct{ ID int64 } }
	json.Unmarshal(admin.ok("GET", "/api/calendars", nil, 200), &cals)
	cal := cals.Calendars[0].ID
	lisbon, _ := time.LoadLocation("Europe/Lisbon")
	day := time.Now().In(lisbon).AddDate(0, 0, 3)
	at := func(h, m int) time.Time { return time.Date(day.Year(), day.Month(), day.Day(), h, m, 5, 0, lisbon) }
	event := func(title string, h int) {
		t.Helper()
		admin.ok("PUT", fmt.Sprintf("/api/calendars/%d/events", cal), map[string]any{"summary": title, "start": at(h, 0).Format("2006-01-02T15:04"), "end": at(h+1, 0).Format("2006-01-02T15:04"), "tz": "Europe/Lisbon", "reminders": []int{10}}, 200)
	}
	rings := func(now time.Time, want int32) {
		t.Helper()
		knocks.Store(0)
		for range 2 { // never twice
			if err := s.remind(context.Background(), now); err != nil {
				t.Fatal(err)
			}
		}
		if n := knocks.Load(); n != want {
			t.Fatalf("at %s: %d, want %d", now, n, want)
		}
	}
	event("Um", 10)
	device(nil)
	rings(at(9, 50), 0) // not asked for
	var is struct {
		On, Notices, Remind bool
	}
	device(map[string]any{"remind": true, "notices": false})
	json.Unmarshal(admin.ok("GET", "/api/me/push", nil, 200), &is)
	if !is.On || is.Notices || !is.Remind {
		t.Fatalf("%+v", is)
	}
	device(nil) // as it was
	json.Unmarshal(admin.ok("GET", "/api/me/push", nil, 200), &is)
	if is.Notices || !is.Remind {
		t.Fatalf("%+v", is)
	}
	if n, err := s.tell(context.Background(), 1, noticeOf("x")); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	rings(at(9, 49), 0)
	rings(at(9, 50), 1)
	rings(at(9, 55), 0)
	event("Dois", 11) // the plan is made again
	rings(at(10, 51), 1)
	event("Três", 12)
	rings(at(12, 15), 0) // too late for it
	event("Quatro", 13)
	device(map[string]any{"hidden": []int64{cal}})
	rings(at(12, 50), 0)
	device(nil)
	rings(at(12, 51), 1)

	// Birthdays, in the morning.
	admin.ok("POST", "/api/contacts", map[string]any{"name": "Ana Silva", "birthday": "1985-" + day.Format("01-02")}, 200)
	rings(at(8, 59), 0)
	rings(at(9, 0), 1)
	gone.Store(true)
	event("Cinco", 15)
	rings(at(14, 50), 1)
	var left int
	s.DB.QueryRow(`SELECT count(*) FROM push_devices`).Scan(&left)
	if left != 0 {
		t.Fatal(left)
	}
}
