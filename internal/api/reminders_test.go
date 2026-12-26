package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestReminders(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	userWithAppPassword(t, e, admin, "kid", map[string]string{})
	kid := loginAs(e, "kid")

	type listing struct {
		Allowed   bool
		Channels  []string
		Reminders []reminder
	}
	var l listing
	// No alert channel yet: nobody can set reminders.
	json.Unmarshal(admin.ok("GET", "/api/reminders", nil, 200), &l)
	if l.Allowed || len(l.Reminders) != 0 {
		t.Fatalf("no channels: %+v", l)
	}
	soon := time.Now().Add(time.Hour).Unix()
	one := map[string]any{"group": "Bread.cook", "items": []map[string]any{{"at": soon, "title": "Shape the loaves", "body": "Bread, step 3"}}}
	admin.ok("POST", "/api/reminders", one, 403)

	var mu sync.Mutex
	var got []string
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Header.Get("Title")+"|"+string(b))
		mu.Unlock()
	}))
	defer ntfy.Close()
	admin.ok("PUT", "/api/admin/alerts", map[string]any{"ntfyUrl": ntfy.URL, "tempWarn": 55, "usageWarn": 90, "usageCrit": 97}, 200)

	json.Unmarshal(admin.ok("GET", "/api/reminders", nil, 200), &l)
	if !l.Allowed || len(l.Channels) != 1 || l.Channels[0] != "ntfy" {
		t.Fatalf("with ntfy: %+v", l)
	}
	// Only admins: the channels are the owner's.
	json.Unmarshal(kid.ok("GET", "/api/reminders", nil, 200), &l)
	if l.Allowed || len(l.Channels) != 0 {
		t.Fatalf("kid: %+v", l)
	}
	kid.ok("POST", "/api/reminders", one, 403)

	// Checked: in the past, too far ahead, too many, no title.
	bad := func(at int64, title string) map[string]any {
		return map[string]any{"group": "Bread.cook", "items": []map[string]any{{"at": at, "title": title}}}
	}
	admin.ok("POST", "/api/reminders", bad(time.Now().Add(-time.Hour).Unix(), "x"), 400)
	admin.ok("POST", "/api/reminders", bad(time.Now().Add(15*24*time.Hour).Unix(), "x"), 400)
	admin.ok("POST", "/api/reminders", bad(soon, " "), 400)
	many := make([]map[string]any, 51)
	for i := range many {
		many[i] = map[string]any{"at": soon, "title": "x"}
	}
	admin.ok("POST", "/api/reminders", map[string]any{"group": "g", "items": many}, 400)
	admin.ok("POST", "/api/reminders", map[string]any{"group": "", "items": []any{}}, 400)

	// Set, then set again: the group's reminders are replaced.
	admin.ok("POST", "/api/reminders", map[string]any{"group": "Bread.cook", "items": []map[string]any{{"at": soon, "title": "a"}, {"at": soon + 60, "title": "b"}}}, 200)
	admin.ok("POST", "/api/reminders", one, 200)
	admin.ok("POST", "/api/reminders", map[string]any{"group": "Other.cook", "items": []map[string]any{{"at": soon + 120, "title": "Other"}}}, 200)
	json.Unmarshal(admin.ok("GET", "/api/reminders", nil, 200), &l)
	if len(l.Reminders) != 2 || l.Reminders[0].Title != "Shape the loaves" || l.Reminders[1].Group != "Other.cook" {
		t.Fatalf("after replace: %+v", l.Reminders)
	}
	// Each person sees only their own.
	json.Unmarshal(kid.ok("GET", "/api/reminders", nil, 200), &l)
	if len(l.Reminders) != 0 {
		t.Fatalf("kid sees: %+v", l.Reminders)
	}
	admin.ok("DELETE", "/api/reminders?group=Other.cook", nil, 204)

	// Sent when due, once; nothing before.
	s := srvOf(e)
	if n := s.sendDueReminders(context.Background(), time.Now()); n != 0 {
		t.Fatalf("sent early: %d", n)
	}
	if n := s.sendDueReminders(context.Background(), time.Unix(soon+1, 0)); n != 1 {
		t.Fatalf("sent %d, want 1", n)
	}
	if n := s.sendDueReminders(context.Background(), time.Unix(soon+2, 0)); n != 0 {
		t.Fatalf("sent twice: %d", n)
	}
	mu.Lock()
	if len(got) != 1 || got[0] != "Shape the loaves|Bread, step 3" {
		t.Fatalf("ntfy got %q", got)
	}
	mu.Unlock()
	json.Unmarshal(admin.ok("GET", "/api/reminders", nil, 200), &l)
	if len(l.Reminders) != 0 {
		t.Fatalf("left: %+v", l.Reminders)
	}

	// Long overdue (the server was off): dropped, not sent.
	admin.ok("POST", "/api/reminders", one, 200)
	if n := s.sendDueReminders(context.Background(), time.Unix(soon, 0).Add(2*time.Hour)); n != 0 {
		t.Fatalf("stale one sent")
	}
	json.Unmarshal(admin.ok("GET", "/api/reminders", nil, 200), &l)
	if len(l.Reminders) != 0 {
		t.Fatalf("stale one kept: %+v", l.Reminders)
	}
}
