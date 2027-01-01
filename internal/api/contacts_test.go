package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func aCard(uid, name string, more ...string) string {
	return "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:" + uid + "\r\nFN:" + name + "\r\nN:;" + name + ";;;\r\n" + strings.Join(more, "") + "END:VCARD\r\n"
}

// What an app for contacts does, from finding the server to syncing.
func TestCardDAVApp(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	pw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	dav := func(method, path, body string, headers ...string) (int, string) {
		return davReq(t, e, method, path, "ana", pw, body, headers...)
	}
	has := func(what string, code, want int, body string, words ...string) {
		t.Helper()
		if code != want {
			t.Fatalf("%s: %d %s", what, code, body)
		}
		for _, w := range words {
			if no, ok := strings.CutPrefix(w, "!"); ok == strings.Contains(body, strings.TrimPrefix(w, "!")) {
				t.Fatalf("%s: %q (%v) in %s", what, no, !ok, body)
			}
		}
	}
	const ns = ` xmlns:d="DAV:" xmlns:card="urn:ietf:params:xml:ns:carddav"`

	code, loc, _ := headerOf(t, e, "PROPFIND", "/.well-known/carddav", "ana", pw, "", "Location")
	if code != http.StatusMovedPermanently || loc != "/carddav/" {
		t.Fatalf("well-known: %d %q", code, loc)
	}
	if _, allow, _ := headerOf(t, e, "OPTIONS", "/carddav/", "ana", pw, "", "DAV"); !strings.Contains(allow, "addressbook") || !strings.Contains(allow, "calendar-access") {
		t.Fatal(allow)
	}
	if code, _ := davReq(t, e, "PROPFIND", "/carddav/", "", "", ""); code != 401 {
		t.Fatal(code)
	}
	code, body := dav("PROPFIND", "/carddav/", `<d:propfind`+ns+`><d:prop><d:current-user-principal/></d:prop></d:propfind>`, "Depth", "0")
	has("root", code, 207, body, "<d:href>/carddav/</d:href>", "/caldav/principals/ana/")
	code, body = dav("PROPFIND", "/caldav/principals/ana/", `<d:propfind`+ns+`><d:prop><card:addressbook-home-set/></d:prop></d:propfind>`, "Depth", "0")
	has("home set", code, 207, body, "<card:addressbook-home-set><d:href>/caldav/addressbooks/ana/</d:href>")
	code, body = dav("PROPFIND", "/caldav/addressbooks/ana/", `<d:propfind`+ns+`><d:prop><d:resourcetype/><d:displayname/><card:supported-address-data/></d:prop></d:propfind>`, "Depth", "1")
	has("books", code, 207, body, "/caldav/addressbooks/ana/contacts/", "<card:addressbook/>", `version="3.0"`, "!<c:calendar/>")
	code, body = dav("PROPFIND", "/caldav/calendars/ana/", `<d:propfind`+ns+`><d:prop><d:resourcetype/></d:prop></d:propfind>`, "Depth", "1")
	has("calendars", code, 207, body, "!addressbook")
	book := "/caldav/addressbooks/ana/contacts/"

	one := aCard("u1", "Rui Alves", "TEL;TYPE=CELL:+351 912 345 678\r\n", "X-OTHER:kept\r\n")
	code, etag, _ := headerOf(t, e, "PUT", book+"u1.vcf", "ana", pw, one, "ETag", "Content-Type", "text/vcard; charset=utf-8", "If-None-Match", "*")
	if code != 201 || etag == "" {
		t.Fatal(code, etag)
	}
	if code, tag, got := headerOf(t, e, "GET", "/carddav/addressbooks/ana/contacts/u1.vcf", "ana", pw, "", "ETag"); code != 200 || got != one || tag != etag {
		t.Fatal(code, tag, got)
	}
	code, body = dav("PUT", book+"u2.vcf", aCard("u1", "Other"), "Content-Type", "text/vcard")
	has("same UID", code, 403, body, "no-uid-conflict", "urn:ietf:params:xml:ns:carddav")
	code, body = dav("PUT", book+"u2.vcf", "hello", "Content-Type", "text/vcard")
	has("not a contact", code, 400, body, "valid-address-data")
	code, body = dav("PUT", book+"u2.vcf", strings.Replace(one, "3.0", "2.1", 1), "Content-Type", "text/vcard")
	has("old", code, 415, body, "supported-address-data")
	code, body = dav("PUT", book+"e.ics", calEvent("e1", "20261214T100000Z", "20261214T110000Z"), "Content-Type", "text/calendar")
	has("an event", code, 415, body)
	code, body = dav("PUT", "/caldav/calendars/ana/calendar/u1.vcf", one, "Content-Type", "text/vcard")
	has("in a calendar", code, 415, body)
	dav("PUT", book+"u2.vcf", aCard("u2", "Zé Costa", "EMAIL;TYPE=WORK:ze@example.com\r\n"), "Content-Type", "text/vcard")

	sync := func(tok string) string {
		return `<d:sync-collection` + ns + `><d:sync-token>` + tok + `</d:sync-token><d:sync-level>1</d:sync-level><d:prop><d:getetag/></d:prop></d:sync-collection>`
	}
	code, body = dav("REPORT", book, sync(""), "Depth", "1")
	has("sync", code, 207, body, "u1.vcf", "u2.vcf")
	tok := syncTokenRe.FindStringSubmatch(body)[1]
	code, body = dav("DELETE", book+"u2.vcf", "")
	has("delete", code, 204, body)
	code, body = dav("REPORT", book, sync(tok), "Depth", "1")
	has("sync again", code, 207, body, "u2.vcf", "404", "!u1.vcf")
	dav("PUT", book+"u2.vcf", aCard("u2", "Zé Costa", "EMAIL;TYPE=WORK:ze@example.com\r\n"), "Content-Type", "text/vcard")

	query := func(filter string) string {
		_, body := dav("REPORT", book, `<card:addressbook-query`+ns+`><d:prop><d:getetag/><card:address-data/></d:prop>`+filter+`</card:addressbook-query>`, "Depth", "1")
		return body
	}
	text := func(prop, how, s string) string {
		return `<card:prop-filter name="` + prop + `"><card:text-match match-type="` + how + `">` + s + `</card:text-match></card:prop-filter>`
	}
	for f, want := range map[string]string{
		"": "u1 u2",
		`<card:filter>` + text("FN", "contains", "RUI") + `</card:filter>`:                                                                                                        "u1",
		`<card:filter>` + text("FN", "starts-with", "z") + text("FN", "equals", "rui") + `</card:filter>`:                                                                         "u2",
		`<card:filter test="allof">` + text("FN", "contains", "rui") + text("EMAIL", "contains", "ze") + `</card:filter>`:                                                         "",
		`<card:filter><card:prop-filter name="EMAIL"><card:is-not-defined/></card:prop-filter></card:filter>`:                                                                     "u1",
		`<card:filter><card:prop-filter name="TEL"/></card:filter>`:                                                                                                               "u1",
		`<card:filter><card:prop-filter name="EMAIL"><card:param-filter name="TYPE"><card:text-match>work</card:text-match></card:param-filter></card:prop-filter></card:filter>`: "u2",
	} {
		body, got := query(f), []string{}
		for _, u := range []string{"u1", "u2"} {
			if strings.Contains(body, "UID:"+u) {
				got = append(got, u)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %q", f, got, want)
		}
	}
	code, body = dav("REPORT", book, `<card:addressbook-multiget`+ns+`><d:prop><card:address-data/></d:prop><d:href>`+book+`u1.vcf</d:href><d:href>`+book+`none.vcf</d:href></card:addressbook-multiget>`)
	has("multiget", code, 207, body, "X-OTHER:kept", "none.vcf", "404")

	// Books of one's own; and lists of tasks, as an iPhone makes them.
	code, body = dav("MKCOL", "/caldav/addressbooks/ana/work/", `<d:mkcol`+ns+`><d:set><d:prop><d:resourcetype><d:collection/><card:addressbook/></d:resourcetype><d:displayname>Work</d:displayname></d:prop></d:set></d:mkcol>`)
	has("new book", code, 201, body)
	code, body = dav("MKCOL", "/caldav/calendars/ana/work/", `<d:mkcol`+ns+`><d:set><d:prop><d:resourcetype><d:collection/><card:addressbook/></d:resourcetype></d:prop></d:set></d:mkcol>`)
	has("a book among calendars", code, 403, body)
	code, body = dav("MKCALENDAR", "/caldav/calendars/ana/todo/", `<c:mkcalendar xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:set><d:prop><d:displayname>Todo</d:displayname><c:supported-calendar-component-set><c:comp name="VTODO"/></c:supported-calendar-component-set></d:prop></d:set></c:mkcalendar>`)
	has("a list", code, 201, body)
	code, body = dav("PROPFIND", "/caldav/calendars/ana/todo/", `<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><c:supported-calendar-component-set/></d:prop></d:propfind>`, "Depth", "0")
	has("holds", code, 207, body, `name="VTODO"`, `!name="VEVENT"`)
	code, body = dav("PUT", "/caldav/calendars/ana/todo/e.ics", calEvent("e1", "20261214T100000Z", "20261214T110000Z"), "Content-Type", "text/calendar")
	has("an event in it", code, 403, body)
	code, body = dav("PROPPATCH", "/caldav/addressbooks/ana/work/", `<d:propertyupdate`+ns+`><d:set><d:prop><d:displayname>Office</d:displayname></d:prop></d:set></d:propertyupdate>`)
	has("rename", code, 207, body)
	code, body = dav("GET", "/caldav/addressbooks/ana/contacts/", "")
	has("all", code, 200, body, "FN:Rui Alves", "FN:Zé Costa")
	code, body = dav("DELETE", "/caldav/addressbooks/ana/work/", "")
	has("delete book", code, 204, body)
	// Not someone else's.
	code, _ = dav("PROPFIND", "/caldav/addressbooks/paulo/", "", "Depth", "1")
	if code != 403 && code != 404 {
		t.Fatal(code)
	}
}

type tContact struct {
	ID, Book int64
	ETag     string
	File     string
	Info     struct {
		Name, First, Last, Org, Birthday, Note string
		Photo                                  bool
		Phones, Emails                         []struct {
			N           int
			Type, Value string
		}
	}
	Groups []string
}

type tContacts struct {
	Books []struct {
		ID     int64
		Name   string
		Access string
		Shares []struct{ ID int64 }
	}
	Contacts []tContact
	Groups   []string
}

func (c *client) contacts() (l tContacts) {
	c.e.t.Helper()
	json.Unmarshal(c.ok("GET", "/api/contacts", nil, 200), &l)
	slices.SortFunc(l.Contacts, func(a, b tContact) int {
		return strings.Compare(a.Info.Name, b.Info.Name)
	})
	return l
}

func (l tContacts) names() string {
	out := []string{}
	for _, c := range l.Contacts {
		out = append(out, c.Info.Name)
	}
	return strings.Join(out, ", ")
}

func TestContactsPage(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-long-pw"}, 200)

	book := admin.contacts().Books[0].ID
	at := "/api/contacts/books/" + itoa(book)
	file := aCard("g", "Família", "X-ADDRESSBOOKSERVER-KIND:group\r\n", "X-ADDRESSBOOKSERVER-MEMBER:urn:uuid:u1\r\n") +
		aCard("u1", "Rui Alves", "TEL;TYPE=CELL:+351 912 345 678\r\n", "X-OTHER:kept\r\n", "CATEGORIES:Bola\r\n") +
		aCard("u2", "Rui Alves", "TEL:912345678\r\n", "EMAIL:rui@example.com\r\n") +
		aCard("u3", "Eva Alves", "TEL:912345678\r\n") + "BEGIN:VCARD\r\nbroken\r\nEND:VCARD\r\n"
	post := func(c *client, path, body string, want int) string {
		t.Helper()
		req, _ := http.NewRequest("POST", e.ts.URL+path, strings.NewReader(body))
		req.Header.Set("X-Browsy", "1")
		res, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(res.Body)
		if res.StatusCode != want {
			t.Fatal(res.StatusCode, b.String())
		}
		return strings.TrimSpace(b.String())
	}
	if s := post(admin, at+"/import", file, 200); s != `{"added":4,"bad":1,"there":0}` {
		t.Fatal(s)
	}
	if s := post(admin, at+"/import", file, 200); s != `{"added":0,"bad":1,"there":4}` {
		t.Fatal(s)
	}
	post(admin, at+"/import", "nothing", 400)
	l := admin.contacts()
	if l.names() != "Eva Alves, Rui Alves, Rui Alves" || len(l.Groups) != 1 {
		t.Fatalf("%+v", l)
	}
	i := slices.IndexFunc(l.Contacts, func(c tContact) bool {
		return len(c.Groups) == 2
	})
	rui := l.Contacts[i]
	if strings.Join(rui.Groups, " ") != "Bola Família" {
		t.Fatalf("%+v", rui)
	}

	// Changing keeps what Browsy doesn't know, and both kinds of groups.
	one := "/api/contacts/" + itoa(rui.ID)
	edit := map[string]any{"etag": rui.ETag, "name": "Rui M. Alves", "first": "Rui M.", "last": "Alves", "phones": []map[string]any{{"n": 1, "type": "work", "value": "+351 912 345 678"}}, "birthday": "1980-02-29", "groups": []string{"Trabalho"}}
	admin.ok("PUT", one, edit, 200)
	admin.ok("PUT", one, edit, 412) // from before
	text := string(admin.ok("GET", one+"/vcf", nil, 200))
	for _, w := range []string{"X-OTHER:kept", "CATEGORIES:Trabalho", "TEL;TYPE=WORK:+351 912 345 678", "FN:Rui M. Alves", "BDAY:1980-02-29"} {
		if !strings.Contains(text, w) {
			t.Fatalf("no %s in %s", w, text)
		}
	}
	admin.ok("POST", "/api/contacts/groups", map[string]any{"ids": []int64{rui.ID}, "group": "Família", "in": true}, 200)
	admin.ok("POST", "/api/contacts/groups", map[string]any{"ids": []int64{rui.ID}, "group": "Trabalho", "in": false}, 200)
	l = admin.contacts()
	if c := l.Contacts[2]; c.ID != rui.ID || strings.Join(c.Groups, " ") != "Família" || strings.Contains(string(admin.ok("GET", one+"/vcf", nil, 200)), "CATEGORIES") {
		t.Fatalf("%+v", c)
	}

	// The picture.
	var pic bytes.Buffer
	jpeg.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 40, 40)), nil)
	put := func(c *client, body []byte, want int) {
		t.Helper()
		req, _ := http.NewRequest("PUT", e.ts.URL+one+"/photo", bytes.NewReader(body))
		req.Header.Set("X-Browsy", "1")
		res, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatal(res.StatusCode)
		}
	}
	put(admin, []byte("<svg/>"), 400)
	put(ana, pic.Bytes(), 404)
	put(admin, pic.Bytes(), 200)
	if !bytes.Equal(admin.ok("GET", one+"/photo", nil, 200), pic.Bytes()) || !admin.contacts().Contacts[2].Info.Photo {
		t.Fatal("not the picture")
	}

	// The two Ruis are one; Eva, with the same phone, isn't.
	var same [][]int64
	json.Unmarshal(admin.ok("GET", "/api/contacts/duplicates", nil, 200), &same)
	if len(same) != 1 || len(same[0]) != 2 {
		t.Fatal(same)
	}
	admin.ok("POST", "/api/contacts/apart", map[string]any{"ids": same[0]}, 200)
	if s := strings.TrimSpace(string(admin.ok("GET", "/api/contacts/duplicates", nil, 200))); s != "[]" {
		t.Fatal(s)
	}
	admin.ok("POST", "/api/contacts/merge", map[string]any{"ids": same[0][:1]}, 400)
	ana.ok("POST", "/api/contacts/merge", map[string]any{"ids": same[0]}, 404)
	admin.ok("POST", "/api/contacts/merge", map[string]any{"ids": same[0]}, 200)
	l = admin.contacts()
	if c := l.Contacts[1]; len(l.Contacts) != 2 || c.Info.Name != "Rui M. Alves" || len(c.Info.Phones) != 1 || len(c.Info.Emails) != 1 || !c.Info.Photo || strings.Join(c.Groups, " ") != "Família" {
		t.Fatalf("%+v", l)
	}

	// Shared to look at, then to change; and moved to a book of one's own.
	rui.ID = l.Contacts[1].ID
	one = "/api/contacts/" + itoa(rui.ID)
	ana.ok("GET", one+"/vcf", nil, 404)
	share := map[string]any{"userId": userID(t, e, "ana"), "access": "read"}
	admin.ok("PUT", at+"/shares", share, 200)
	hers := ana.contacts()
	if len(hers.Books) != 2 || hers.Books[1].Access != "read" || hers.names() != "Eva Alves, Rui M. Alves" {
		t.Fatalf("%+v", hers)
	}
	ana.ok("GET", one+"/vcf", nil, 200)
	ana.ok("PUT", one, map[string]any{"name": "x"}, 403)
	ana.ok("DELETE", one, nil, 403)
	ana.ok("PUT", at+"/shares", share, 403)
	ana.ok("DELETE", at, nil, 403)
	post(ana, at+"/import", file, 403)
	share["access"] = "write"
	admin.ok("PUT", at+"/shares", share, 200)
	ana.ok("PUT", one, map[string]any{"name": "Rui", "book": hers.Books[0].ID}, 200)
	if l := admin.contacts(); l.names() != "Eva Alves" {
		t.Fatal(l.names())
	}
	ana.ok("POST", "/api/contacts", map[string]any{"org": "Padaria", "book": book}, 200)
	ana.ok("POST", "/api/contacts", map[string]any{"note": "nobody"}, 400)
	l = admin.contacts()
	if l.names() != "Eva Alves, Padaria" {
		t.Fatal(l.names())
	}
	admin.ok("DELETE", at+"/shares/"+itoa(l.Books[0].Shares[0].ID), nil, 200)
	if l := ana.contacts(); len(l.Books) != 1 || l.names() != "Rui" {
		t.Fatalf("%+v", l)
	}
	admin.ok("DELETE", "/api/contacts/"+itoa(l.Contacts[1].ID), nil, 200)
	admin.ok("DELETE", at, nil, 200)
	if l := admin.contacts(); len(l.Contacts) != 0 || len(l.Books) != 1 {
		t.Fatalf("%+v", l)
	}
}
