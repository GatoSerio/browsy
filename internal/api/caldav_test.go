package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/ical"
)

func calEvent(uid, start, end string, extra ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nBEGIN:VEVENT\r\nUID:" + uid +
		"\r\nDTSTAMP:20261201T000000Z\r\nDTSTART:" + start + "\r\nDTEND:" + end + "\r\nSUMMARY:Test " + uid + "\r\n" +
		strings.Join(extra, "") + "END:VEVENT\r\nEND:VCALENDAR\r\n"
}

func headerOf(t *testing.T, e *env, method, path, user, pw, body string, name string, headers ...string) (int, string, string) {
	t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+path, strings.NewReader(body))
	req.SetBasicAuth(user, pw)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b := new(strings.Builder)
	fmt.Fprint(b, "")
	buf := make([]byte, 1<<16)
	for {
		n, err := res.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return res.StatusCode, res.Header.Get(name), b.String()
}

var syncTokenRe = regexp.MustCompile(`<d:sync-token>([^<]+)</d:sync-token>`)

// The steps a calendar app goes through: find the server, the calendars,
// add, change, sync and delete events, make and change calendars.
func TestCalDAVApp(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	pw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	dav := func(method, path, body string, headers ...string) (int, string) {
		return davReq(t, e, method, path, "ana", pw, body, headers...)
	}

	// Finding the server.
	code, loc, _ := headerOf(t, e, "PROPFIND", "/.well-known/caldav", "ana", pw, "", "Location")
	if code != http.StatusMovedPermanently || loc != "/caldav/" {
		t.Fatalf("well-known: %d %q", code, loc)
	}
	if code, _ := davReq(t, e, "PROPFIND", "/caldav/", "", "", ""); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	if code, _ := davReq(t, e, "PROPFIND", "/caldav/", "ana", "another-long-pw", ""); code != 401 {
		t.Fatalf("account password accepted: %d", code)
	}
	code, body := dav("PROPFIND", "/caldav/", `<d:propfind xmlns:d="DAV:"><d:prop><d:current-user-principal/></d:prop></d:propfind>`, "Depth", "0")
	if code != 207 || !strings.Contains(body, "/caldav/principals/ana/") {
		t.Fatalf("principal: %d %s", code, body)
	}
	code, body = dav("PROPFIND", "/caldav/principals/ana/", `<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><c:calendar-home-set/><d:displayname/><x:unknown xmlns:x="urn:x"/></d:prop></d:propfind>`, "Depth", "0")
	if code != 207 || !strings.Contains(body, "<c:calendar-home-set><d:href>/caldav/calendars/ana/</d:href>") || !strings.Contains(body, "404 Not Found") {
		t.Fatalf("home set: %d %s", code, body)
	}

	// The calendars: the first one is made for you.
	code, body = dav("PROPFIND", "/caldav/calendars/ana/", `<d:propfind xmlns:d="DAV:" xmlns:cs="http://calendarserver.org/ns/" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><d:resourcetype/><d:displayname/><cs:getctag/><d:sync-token/><c:supported-calendar-component-set/><d:current-user-privilege-set/></d:prop></d:propfind>`, "Depth", "1")
	if code != 207 || !strings.Contains(body, "/caldav/calendars/ana/calendar/") || !strings.Contains(body, "<c:calendar/>") ||
		!strings.Contains(body, `<c:comp name="VEVENT"/>`) || !strings.Contains(body, "<cs:getctag>") || !strings.Contains(body, "<d:write/>") {
		t.Fatalf("calendars: %d %s", code, body)
	}
	cal := "/caldav/calendars/ana/calendar/"

	// Add an event.
	ev := calEvent("e1", "20261214T100000Z", "20261214T110000Z")
	code, etag, _ := headerOf(t, e, "PUT", cal+"e1.ics", "ana", pw, ev, "ETag", "Content-Type", "text/calendar; charset=utf-8", "If-None-Match", "*")
	if code != 201 || etag == "" {
		t.Fatalf("put: %d %q", code, etag)
	}
	if code, _ := dav("PUT", cal+"e1.ics", ev, "Content-Type", "text/calendar", "If-None-Match", "*"); code != 412 {
		t.Fatalf("put over with If-None-Match: %d", code)
	}
	if code, _ := dav("PUT", cal+"e1.ics", ev, "Content-Type", "text/calendar", "If-Match", `"nope"`); code != 412 {
		t.Fatalf("put with a wrong If-Match: %d", code)
	}
	code, getTag, got := headerOf(t, e, "GET", cal+"e1.ics", "ana", pw, "", "ETag")
	if code != 200 || got != ev || getTag != etag {
		t.Fatalf("get: %d %q %q", code, getTag, got)
	}

	// Initial sync, then a change and a deletion.
	syncReq := func(tok string) string {
		return `<d:sync-collection xmlns:d="DAV:"><d:sync-token>` + tok + `</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`
	}
	code, body = dav("REPORT", cal, syncReq(""), "Depth", "1")
	m := syncTokenRe.FindStringSubmatch(body)
	if code != 207 || !strings.Contains(body, "e1.ics") || m == nil {
		t.Fatalf("first sync: %d %s", code, body)
	}
	tok1 := m[1]
	dav("PUT", cal+"e2.ics", calEvent("e2", "20270105T100000Z", "20270105T110000Z"), "Content-Type", "text/calendar")
	if code, _ := dav("DELETE", cal+"e1.ics", "", "If-Match", etag); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	code, body = dav("REPORT", cal, syncReq(tok1), "Depth", "1")
	if code != 207 || !strings.Contains(body, "e2.ics") || !strings.Contains(body, "e1.ics</d:href><d:status>HTTP/1.1 404") {
		t.Fatalf("sync after changes: %d %s", code, body)
	}
	if code, body := dav("REPORT", cal, syncReq("http://browsy.invalid/sync/999-1"), "Depth", "1"); code != 403 || !strings.Contains(body, "valid-sync-token") {
		t.Fatalf("someone else's token: %d %s", code, body)
	}

	// Asking a time range, and several events by address.
	query := func(start, end string) string {
		return `<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/></d:prop><c:filter><c:comp-filter name="VCALENDAR"><c:comp-filter name="VEVENT"><c:time-range start="` + start + `" end="` + end + `"/></c:comp-filter></c:comp-filter></c:filter></c:calendar-query>`
	}
	if code, body := dav("REPORT", cal, query("20270101T000000Z", "20270201T000000Z"), "Depth", "1"); code != 207 || !strings.Contains(body, "e2.ics") {
		t.Fatalf("query in range: %d %s", code, body)
	}
	if code, body := dav("REPORT", cal, query("20280101T000000Z", "20280201T000000Z"), "Depth", "1"); code != 207 || strings.Contains(body, "e2.ics") {
		t.Fatalf("query out of range: %d %s", code, body)
	}
	code, body = dav("REPORT", cal, `<c:calendar-multiget xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/><c:calendar-data/></d:prop><d:href>`+cal+`e2.ics</d:href><d:href>`+cal+`gone.ics</d:href></c:calendar-multiget>`, "Depth", "1")
	if code != 207 || !strings.Contains(body, "UID:e2") || !strings.Contains(body, "gone.ics</d:href><d:status>HTTP/1.1 404") {
		t.Fatalf("multiget: %d %s", code, body)
	}

	// What isn't a calendar object is refused.
	for name, c := range map[string]struct {
		body string
		want int
		cond string
	}{
		"not ical":   {"hello", 400, "valid-calendar-data"},
		"two events": {strings.Replace(calEvent("x1", "20260101T100000Z", "20260101T110000Z"), "END:VCALENDAR", "BEGIN:VEVENT\r\nUID:x2\r\nDTSTART:20260101T100000Z\r\nEND:VEVENT\r\nEND:VCALENDAR", 1), 403, "valid-calendar-object-resource"},
		"same uid":   {calEvent("e2", "20260101T100000Z", "20260101T110000Z"), 403, "no-uid-conflict"},
		"too big":    {calEvent("big", "20260101T100000Z", "20260101T110000Z", "DESCRIPTION:"+strings.Repeat("a", calMaxObjectSize)+"\r\n"), 413, ""},
	} {
		code, body := dav("PUT", cal+"other.ics", c.body, "Content-Type", "text/calendar")
		if code != c.want || !strings.Contains(body, c.cond) {
			t.Errorf("%s: %d %s", name, code, body)
		}
	}
	if code, _ := dav("PUT", cal+"..", ev, "Content-Type", "text/calendar"); code < 400 {
		t.Errorf("odd name: %d", code)
	}
	if code, _ := dav("PROPFIND", "/caldav/principals/ana/", `<!DOCTYPE x [<!ENTITY a "b">]><d:propfind xmlns:d="DAV:"/>`, "Depth", "0"); code != 400 {
		t.Errorf("a DOCTYPE: %d", code)
	}

	// Making, renaming and deleting a calendar.
	code, _ = dav("MKCALENDAR", "/caldav/calendars/ana/work/", `<c:mkcalendar xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/"><d:set><d:prop><d:displayname>Work</d:displayname><a:calendar-color>#FF0000FF</a:calendar-color></d:prop></d:set></c:mkcalendar>`)
	if code != 201 {
		t.Fatalf("mkcalendar: %d", code)
	}
	if code, _ := dav("MKCALENDAR", "/caldav/calendars/ana/work/", ""); code != 405 {
		t.Errorf("mkcalendar twice: %d", code)
	}
	code, body = dav("PROPPATCH", "/caldav/calendars/ana/work/", `<d:propertyupdate xmlns:d="DAV:" xmlns:a="http://apple.com/ns/ical/"><d:set><d:prop><d:displayname>Job</d:displayname><a:calendar-color>#00FF00</a:calendar-color></d:prop></d:set></d:propertyupdate>`)
	if code != 207 || !strings.Contains(body, "200 OK") || strings.Contains(body, "403") {
		t.Fatalf("proppatch: %d %s", code, body)
	}
	code, body = dav("PROPFIND", "/caldav/calendars/ana/work/", "", "Depth", "0")
	if !strings.Contains(body, "<d:displayname>Job</d:displayname>") || !strings.Contains(body, "#00FF00") {
		t.Fatalf("after proppatch: %s", body)
	}
	if code, _ := dav("DELETE", "/caldav/calendars/ana/work/", ""); code != 204 {
		t.Fatalf("delete calendar: %d", code)
	}

	// Someone else's calendars can't be reached, even by address.
	paulo := userWithAppPassword(t, e, admin, "carl", map[string]string{})
	for _, p := range []string{"/caldav/calendars/ana/", cal, cal + "e2.ics", "/caldav/principals/ana/"} {
		if code, _ := davReq(t, e, "PROPFIND", p, "carl", paulo, "", "Depth", "0"); code != 404 {
			t.Errorf("carl reads %s: %d", p, code)
		}
	}
	if code, _ := davReq(t, e, "PUT", cal+"x.ics", "carl", paulo, ev, "Content-Type", "text/calendar"); code != 404 {
		t.Errorf("carl writes into ana's calendar: %d", code)
	}
}

// Sharing a calendar: who sees it, who can change it, and when it stops.
func TestCalendarSharing(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	anaPw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	carlPw := userWithAppPassword(t, e, admin, "carl", map[string]string{})
	ana := loginAs(e, "ana")
	carl := loginAs(e, "carl")
	carlID := userID(t, e, "carl")

	var list struct {
		Calendars []calView
	}
	json.Unmarshal(ana.ok("GET", "/api/calendars", nil, 200), &list)
	if len(list.Calendars) != 1 || list.Calendars[0].Access != "owner" {
		t.Fatalf("ana's calendars: %+v", list)
	}
	id := list.Calendars[0].ID
	davReq(t, e, "PUT", "/caldav/calendars/ana/calendar/e1.ics", "ana", anaPw, calEvent("e1", "20261214T100000Z", "20261214T110000Z"), "Content-Type", "text/calendar")

	// Carl can't see it, or change it through the web app.
	carl.ok("PATCH", fmt.Sprintf("/api/calendars/%d", id), map[string]string{"name": "x"}, 404)
	carl.ok("PUT", fmt.Sprintf("/api/calendars/%d/shares", id), map[string]any{"userId": carlID, "access": "write"}, 404)

	// Shared to look at.
	ana.ok("PUT", fmt.Sprintf("/api/calendars/%d/shares", id), map[string]any{"userId": carlID, "access": "read"}, 200)
	shared := fmt.Sprintf("/caldav/calendars/carl/shared-%d/", id)
	code, body := davReq(t, e, "PROPFIND", "/caldav/calendars/carl/", "carl", carlPw, "", "Depth", "1")
	if code != 207 || !strings.Contains(body, shared) || !strings.Contains(body, "Calendar (ana)") {
		t.Fatalf("carl's home: %d %s", code, body)
	}
	if code, body := davReq(t, e, "GET", shared+"e1.ics", "carl", carlPw, ""); code != 200 || !strings.Contains(body, "UID:e1") {
		t.Fatalf("carl reads: %d", code)
	}
	if code, _ := davReq(t, e, "PUT", shared+"e2.ics", "carl", carlPw, calEvent("e2", "20261214T100000Z", "20261214T110000Z"), "Content-Type", "text/calendar"); code != 403 {
		t.Fatalf("carl writes to a read share: %d", code)
	}
	if code, _ := davReq(t, e, "DELETE", shared, "carl", carlPw, ""); code != 403 {
		t.Fatalf("carl deletes ana's calendar: %d", code)
	}
	carl.ok("DELETE", fmt.Sprintf("/api/calendars/%d", id), nil, 403)

	// Shared to change.
	ana.ok("PUT", fmt.Sprintf("/api/calendars/%d/shares", id), map[string]any{"userId": carlID, "access": "write"}, 200)
	if code, _ := davReq(t, e, "PUT", shared+"e2.ics", "carl", carlPw, calEvent("e2", "20261214T100000Z", "20261214T110000Z"), "Content-Type", "text/calendar"); code != 201 {
		t.Fatalf("carl writes to a write share: %d", code)
	}
	if code, body := davReq(t, e, "GET", "/caldav/calendars/ana/calendar/e2.ics", "ana", anaPw, ""); code != 200 || !strings.Contains(body, "UID:e2") {
		t.Fatalf("ana sees carl's event: %d", code)
	}

	// Sharing turned off for ana: the share stops.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", userID(t, e, "ana")), map[string]any{"limits": map[string]any{"set": map[string]any{"sharePeople": false}}}, 200)
	if code, _ := davReq(t, e, "GET", shared+"e1.ics", "carl", carlPw, ""); code != 404 {
		t.Fatalf("share still works with sharing off: %d", code)
	}
}

// The web app's events: made from the form, changed without losing what
// other apps put in them, and the subscription link.
func TestCalendarWebAndLink(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	anaPw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	ana := loginAs(e, "ana")
	var list struct{ Calendars []calView }
	json.Unmarshal(ana.ok("GET", "/api/calendars", nil, 200), &list)
	id := list.Calendars[0].ID

	var saved struct{ Name, ETag string }
	json.Unmarshal(ana.ok("PUT", fmt.Sprintf("/api/calendars/%d/events", id), map[string]any{
		"summary": "Swimming, kids", "start": "2026-12-14T18:00", "end": "2026-12-14T19:00", "tz": "Europe/Lisbon",
		"repeat": "WEEKLY", "until": "2027-06-30",
	}, 200), &saved)
	_, body := davReq(t, e, "GET", "/caldav/calendars/ana/calendar/"+saved.Name, "ana", anaPw, "")
	for _, want := range []string{"DTSTART;TZID=Europe/Lisbon:20261214T180000", "BEGIN:VTIMEZONE", "TZOFFSETTO:+0100", "RRULE:FREQ=WEEKLY;UNTIL=20270630T225959Z", `SUMMARY:Swimming\, kids`} {
		if !strings.Contains(body, want) {
			t.Errorf("event lacks %q:\n%s", want, body)
		}
	}
	// Another app adds an alarm; changing the title in Browsy keeps it.
	withAlarm := strings.Replace(body, "END:VEVENT", "BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT30M\r\nEND:VALARM\r\nX-OTHER:kept\r\nEND:VEVENT", 1)
	davReq(t, e, "PUT", "/caldav/calendars/ana/calendar/"+saved.Name, "ana", anaPw, withAlarm, "Content-Type", "text/calendar")
	ana.ok("PUT", fmt.Sprintf("/api/calendars/%d/events", id), map[string]any{
		"name": saved.Name, "summary": "Swimming", "start": "2026-12-14T18:30", "end": "2026-12-14T19:30", "tz": "Europe/Lisbon", "repeat": "KEEP",
	}, 200)
	_, body = davReq(t, e, "GET", "/caldav/calendars/ana/calendar/"+saved.Name, "ana", anaPw, "")
	if !strings.Contains(body, "TRIGGER:-PT30M") || !strings.Contains(body, "X-OTHER:kept") || !strings.Contains(body, "SUMMARY:Swimming\r\n") || !strings.Contains(body, "SEQUENCE:1") || !strings.Contains(body, "RRULE:FREQ=WEEKLY") {
		t.Fatalf("after editing: %s", body)
	}
	// An edit based on an old copy is refused.
	ana.ok("PUT", fmt.Sprintf("/api/calendars/%d/events", id), map[string]any{"name": saved.Name, "etag": saved.ETag, "summary": "x", "start": "2026-12-14T18:30", "end": "2026-12-14T19:30", "tz": "Europe/Lisbon", "repeat": "KEEP"}, 412)
	// Events in a range, for the calendar view.
	var evs []struct{ Name, Data string }
	json.Unmarshal(ana.ok("GET", "/api/calendars/events?from=2027-03-01T00:00:00Z&to=2027-04-01T00:00:00Z", nil, 200), &evs)
	if len(evs) != 1 {
		t.Fatalf("events in March 2027: %d", len(evs))
	}
	json.Unmarshal(ana.ok("GET", "/api/calendars/events?from=2027-08-01T00:00:00Z&to=2027-09-01T00:00:00Z", nil, 200), &evs)
	if len(evs) != 0 {
		t.Fatalf("events after it ended: %d", len(evs))
	}

	// The subscription link: anyone with it reads, nothing else.
	var link struct{ Link string }
	json.Unmarshal(ana.ok("POST", fmt.Sprintf("/api/calendars/%d/link", id), nil, 200), &link)
	path := link.Link[strings.Index(link.Link, "/cal/"):]
	res, err := http.Get(e.ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 1<<16)
	n, _ := res.Body.Read(b)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(b[:n]), "SUMMARY:Swimming") || strings.Count(string(b[:n]), "BEGIN:VCALENDAR") != 1 {
		t.Fatalf("link: %d %s", res.StatusCode, b[:n])
	}
	if res, _ := http.Get(e.ts.URL + "/cal/" + strings.Repeat("a", 43) + ".ics"); res.StatusCode != 404 {
		t.Fatalf("a made-up link: %d", res.StatusCode)
	}
	ana.ok("DELETE", fmt.Sprintf("/api/calendars/%d/link", id), nil, 200)
	if res, _ := http.Get(e.ts.URL + path); res.StatusCode != 404 {
		t.Fatalf("removed link: %d", res.StatusCode)
	}

	// Deleting an event.
	ana.ok("DELETE", fmt.Sprintf("/api/calendars/%d/events?name=%s", id, saved.Name), nil, 200)
	if code, _ := davReq(t, e, "GET", "/caldav/calendars/ana/calendar/"+saved.Name, "ana", anaPw, ""); code != 404 {
		t.Fatalf("deleted event: %d", code)
	}
}

// One of a repeating event can be changed or deleted alone, and stays so when
// the whole event moves to another hour.
func TestCalendarOneRepeat(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var list struct{ Calendars []calView }
	json.Unmarshal(admin.ok("GET", "/api/calendars", nil, 200), &list)
	path := fmt.Sprintf("/api/calendars/%d/events", list.Calendars[0].ID)
	data := func() string {
		var evs []struct{ Data string }
		json.Unmarshal(admin.ok("GET", "/api/calendars/events?from=2026-12-01T00:00:00Z&to=2027-02-01T00:00:00Z", nil, 200), &evs)
		if len(evs) != 1 {
			t.Fatalf("%d events", len(evs))
		}
		return evs[0].Data
	}
	has := func(body string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("lacks %q:\n%s", w, body)
			}
		}
	}
	form := func(m map[string]any) map[string]any {
		f := map[string]any{"summary": "Swimming", "start": "2026-12-14T18:00", "end": "2026-12-14T19:00", "tz": "Europe/Lisbon", "repeat": "WEEKLY"}
		for k, v := range m {
			f[k] = v
		}
		return f
	}
	var saved struct{ Name string }
	json.Unmarshal(admin.ok("PUT", path, form(nil), 200), &saved)

	admin.ok("DELETE", path+"?name="+saved.Name+"&only=2026-12-21T18:00:00Z&tz=Europe/Lisbon", nil, 200)
	admin.ok("PUT", path, form(map[string]any{"name": saved.Name, "only": "2026-12-28T18:00:00Z", "summary": "Swimming gala", "start": "2026-12-29T10:00", "end": "2026-12-29T12:00"}), 200)
	body := data()
	has(body, "EXDATE;TZID=Europe/Lisbon:20261221T180000", "RECURRENCE-ID;TZID=Europe/Lisbon:20261228T180000", "SUMMARY:Swimming gala", "SUMMARY:Swimming\r\n", "RRULE:FREQ=WEEKLY")
	if strings.Count(body, "RRULE:FREQ=WEEKLY") != 1 {
		t.Errorf("the changed one repeats too:\n%s", body)
	}
	// Changing the same one again doesn't add another.
	admin.ok("PUT", path, form(map[string]any{"name": saved.Name, "only": "2026-12-28T18:00:00Z", "summary": "Final", "start": "2026-12-29T10:00", "end": "2026-12-29T12:00"}), 200)
	if body = data(); strings.Count(body, "RECURRENCE-ID") != 1 || strings.Contains(body, "gala") {
		t.Errorf("changed twice:\n%s", body)
	}
	// The whole event an hour later, on Tuesdays: the exceptions go with it.
	admin.ok("PUT", path, form(map[string]any{"name": saved.Name, "start": "2026-12-15T19:00", "end": "2026-12-15T20:00"}), 200)
	has(data(), "EXDATE;TZID=Europe/Lisbon:20261222T190000", "RECURRENCE-ID;TZID=Europe/Lisbon:20261229T190000", "DTSTART;TZID=Europe/Lisbon:20261229T100000")
	// Only a title: nothing moves.
	admin.ok("PUT", path, form(map[string]any{"name": saved.Name, "summary": "Swim", "start": "2026-12-15T19:00", "end": "2026-12-15T20:00"}), 200)
	has(data(), "EXDATE;TZID=Europe/Lisbon:20261222T190000")
	// Deleting the changed one takes its change away too.
	admin.ok("DELETE", path+"?name="+saved.Name+"&only=2026-12-29T19:00:00Z&tz=Europe/Lisbon", nil, 200)
	if body = data(); strings.Contains(body, "RECURRENCE-ID") {
		t.Errorf("still there:\n%s", body)
	}
	has(body, "EXDATE;TZID=Europe/Lisbon:20261229T190000")
	admin.ok("DELETE", path+"?name="+saved.Name+"&only=rubbish", nil, 400)

	// All-day ones, and events that don't repeat.
	admin.ok("DELETE", path+"?name="+saved.Name, nil, 200)
	day := form(map[string]any{"allDay": true, "start": "2026-12-14", "end": "2026-12-14"})
	json.Unmarshal(admin.ok("PUT", path, day, 200), &saved)
	admin.ok("DELETE", path+"?name="+saved.Name+"&only=2026-12-21", nil, 200)
	has(data(), "EXDATE;VALUE=DATE:20261221")
	day["name"], day["repeat"] = saved.Name, ""
	admin.ok("PUT", path, day, 200)
	admin.ok("DELETE", path+"?name="+saved.Name+"&only=2026-12-14", nil, 400)
}

// Reminders are set from the form, and those it can't show are left alone.
func TestCalendarReminders(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var list struct{ Calendars []calView }
	json.Unmarshal(admin.ok("GET", "/api/calendars", nil, 200), &list)
	path := fmt.Sprintf("/api/calendars/%d/events", list.Calendars[0].ID)
	data := func() string {
		var evs []struct{ Data string }
		json.Unmarshal(admin.ok("GET", "/api/calendars/events?from=2026-12-01T00:00:00Z&to=2027-02-01T00:00:00Z", nil, 200), &evs)
		if len(evs) != 1 {
			t.Fatalf("%d events", len(evs))
		}
		return evs[0].Data
	}
	form := map[string]any{"summary": "Dentist, again", "start": "2026-12-14T18:00", "end": "2026-12-14T19:00", "tz": "Europe/Lisbon", "repeat": "WEEKLY", "reminders": []int{30, 1440, 30, 0}}
	var saved struct{ Name string }
	json.Unmarshal(admin.ok("PUT", path, form, 200), &saved)
	body := data()
	for _, want := range []string{"TRIGGER:-PT30M", "TRIGGER:-P1D", "TRIGGER:PT0M", "ACTION:DISPLAY", `DESCRIPTION:Dentist\, again`} {
		if !strings.Contains(body, want) {
			t.Errorf("lacks %q:\n%s", want, body)
		}
	}
	if n := strings.Count(body, "BEGIN:VALARM"); n != 3 {
		t.Errorf("%d alarms, want 3 (the same one twice counts once)", n)
	}

	// Left out, they stay; for one repeat, only that one changes.
	form["name"] = saved.Name
	delete(form, "reminders")
	admin.ok("PUT", path, form, 200)
	if n := strings.Count(data(), "BEGIN:VALARM"); n != 3 {
		t.Errorf("%d alarms after a save without them", n)
	}
	one := map[string]any{"name": saved.Name, "only": "2026-12-21T18:00:00Z", "summary": "Dentist", "start": "2026-12-21T18:00", "end": "2026-12-21T19:00", "tz": "Europe/Lisbon", "reminders": []int{}}
	admin.ok("PUT", path, one, 200)
	if n := strings.Count(data(), "BEGIN:VALARM"); n != 3 {
		t.Errorf("%d alarms: the other repeats keep theirs", n)
	}
	form["reminders"] = []int{99999999}
	admin.ok("PUT", path, form, 400)
	form["reminders"] = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	admin.ok("PUT", path, form, 400)

	// Alarms from another app: a known time keeps the app's own fields, and
	// one the form can't show is never dropped.
	cal, err := ical.Parse("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:x\r\n" +
		"BEGIN:VALARM\r\nACTION:AUDIO\r\nTRIGGER;RELATED=START:-PT15M\r\nX-APP:mine\r\nEND:VALARM\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT1H\r\nEND:VALARM\r\n" +
		"BEGIN:VALARM\r\nACTION:EMAIL\r\nTRIGGER:-PT2H\r\nEND:VALARM\r\n" +
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER;VALUE=DATE-TIME:20261214T120000Z\r\nEND:VALARM\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := setReminders(cal.Comps[0], []int{15}, "x"); err != nil {
		t.Fatal(err)
	}
	out := ical.Encode(cal)
	if !strings.Contains(out, "X-APP:mine") || strings.Contains(out, "PT1H") || !strings.Contains(out, "ACTION:EMAIL") || !strings.Contains(out, "20261214T120000Z") {
		t.Errorf("alarms of another app:\n%s", out)
	}
}

// Changing an event from another time zone keeps it in its own.
func TestCalendarKeepsZone(t *testing.T) {
	in := eventInput{Summary: "Call", Start: "2026-12-15T09:00", End: "2026-12-15T10:00", TZ: "America/New_York", Repeat: "WEEKLY"}
	data, name, err := buildEvent(nil, in, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	in.Start, in.End, in.TZ = "2026-12-15T15:00", "2026-12-15T16:30", "Europe/Lisbon"
	data, _, err = buildEvent(&calObject{Name: name, Data: data}, in, time.Now())
	if err != nil || !strings.Contains(data, "DTSTART;TZID=America/New_York:20261215T100000") || !strings.Contains(data, "DTEND;TZID=America/New_York:20261215T113000") {
		t.Fatalf("%v\n%s", err, data)
	}
}
