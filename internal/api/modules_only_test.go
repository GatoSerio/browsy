package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Someone who may use Movies and nothing else of Browsy.
func TestOnlyMovies(t *testing.T) {
	m := newMovies(t)
	var app struct{ Password string }
	if json.Unmarshal(m.ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Drive"}, 201), &app); app.Password == "" {
		t.Fatal("no app password")
	}
	dav := func() int {
		code, _ := davReq(t, m.env, "PROPFIND", "/dav/", "bia", app.Password, "", "Depth", "0")
		return code
	}
	if dav() != 207 {
		t.Fatal("the network drive works before")
	}
	bia := fmt.Sprintf("/api/admin/users/%d", userID(t, m.env, "bia"))
	m.admin.ok("PATCH", bia, map[string]string{"only": "books"}, 400)
	m.admin.ok("PATCH", bia, map[string]string{"only": "movies"}, 200)
	m.s.permsChanged()

	var me struct {
		Only    string
		Modules []string
		Home    any
	}
	if json.Unmarshal(m.ana.ok("GET", "/api/me", nil, 200), &me); me.Only != "movies" || len(me.Modules) != 1 || me.Home != nil {
		t.Fatalf("%+v", me)
	}
	m.ana.ok("GET", "/api/m/movies/all", nil, 200)
	m.ana.ok("POST", "/api/m/movies/apps", map[string]string{"name": "TV"}, 200)
	m.ana.ok("GET", "/api/m/movies/admin/folders", nil, 403)
	for _, p := range []string{"/api/disks", "/api/fs/list?" + q("media", "Films"), "/api/fs/raw?" + q("media", "Films/Barco (1999).mp4"), "/api/thumb?" + q("media", "Films/Barco (1999).mp4"),
		"/api/search?q=barco", "/api/shares", "/api/recent", "/api/events", "/api/people", "/api/calendars", "/api/sync/info", "/api/admin/users", "/api/trash"} {
		if code, _ := m.ana.do("GET", p, nil); code != 403 {
			t.Errorf("%s: %d", p, code)
		}
	}
	m.ana.ok("POST", "/api/shares", map[string]string{"disk": "media", "path": "Films"}, 403)
	m.ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 403)
	if dav() != 401 {
		t.Fatal("the network drive still works")
	}
	if m.bia.films("").TotalRecordCount != 2 {
		t.Fatal("the TV stopped")
	}
	// An admin is never held back.
	m.s.DB.Exec(`UPDATE users SET only_module = 'movies' WHERE username = 'rita'`)
	m.admin.ok("GET", "/api/disks", nil, 200)
	m.admin.ok("PATCH", bia, map[string]string{"only": ""}, 200)
	m.ana.ok("GET", "/api/disks", nil, 200)
	if dav() != 207 {
		t.Fatal("the network drive didn't come back")
	}
}

// Someone who may watch at some hours only.
func TestMoviesHours(t *testing.T) {
	m := newMovies(t)
	id := m.bia.films("limit=1").Items[0].ID
	stream := "/Videos/" + id + "/stream?static=true"
	why := func(a tv) string {
		var x struct {
			ErrorCode    string
			MediaSources []any
		}
		a.get("/Items/"+id+"/PlaybackInfo", &x)
		return fmt.Sprint(x.ErrorCode, len(x.MediaSources))
	}
	at := fmt.Sprintf("/api/m/movies/admin/people/%d/hours", userID(t, m.env, "bia"))
	set := func(from, to int, want int) {
		m.admin.ok("PUT", at, map[string]any{"zone": "UTC", "spans": []any{map[string]any{"days": []int{0, 1, 2, 3, 4, 5, 6}, "from": from, "to": to}}}, want)
	}
	keeps := func(want string) {
		t.Helper()
		if b := string(m.ana.ok("GET", "/api/m/movies/item/"+id, nil, 200)); !strings.Contains(b, want) {
			t.Fatal(b)
		}
	}
	m.bia.is(200, "GET", stream, nil)
	keeps(`"keeps":true`)
	m.ana.ok("PUT", at, map[string]any{}, 403)
	set(-1, 0, 400)
	now := time.Now().UTC()
	minute := now.Hour()*60 + now.Minute()
	set((minute+600)%1440, (minute+660)%1440, 200) // ten hours from now
	m.bia.is(403, "GET", stream, nil)
	keeps(`"keeps":false`) // on a device it would play at any hour
	if got := why(m.bia); got != "NotAllowed0" {
		t.Fatal(got)
	}
	if m.bia.films("").TotalRecordCount != 2 {
		t.Fatal("they still see what there is")
	}
	m.rita.is(200, "GET", stream, nil) // an admin always may
	set((minute+1380)%1440, (minute+60)%1440, 200)
	m.bia.is(200, "GET", stream, nil)
	set((minute+600)%1440, (minute+660)%1440, 200)
	m.bia.is(403, "GET", stream, nil)
	m.admin.ok("DELETE", at, nil, 200)
	m.bia.is(200, "GET", stream, nil)
	if got := why(m.bia); got != "1" {
		t.Fatal(got)
	}
}
