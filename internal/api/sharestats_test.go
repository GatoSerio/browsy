package api

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/notify"
)

func TestSavedSearches(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	ana := loginAs(e, "ana")

	var s savedSearch
	json.Unmarshal(admin.ok("POST", "/api/saved-searches", map[string]any{"name": "  Photos   from 2025 ", "params": map[string]string{"kind": "image", "year": "2025", "q": ""}}, 201), &s)
	if s.Name != "Photos from 2025" || len(s.Params) != 2 || s.Params["year"] != "2025" {
		t.Fatalf("created = %+v", s)
	}
	admin.ok("POST", "/api/saved-searches", map[string]any{"name": "PDFs over 10 MB", "params": map[string]string{"kind": "pdf", "min": "10485760"}}, 201)
	admin.ok("POST", "/api/saved-searches", map[string]any{"name": "", "params": map[string]string{"kind": "pdf"}}, 400)
	admin.ok("POST", "/api/saved-searches", map[string]any{"name": "Nothing", "params": map[string]string{}}, 400)
	admin.ok("POST", "/api/saved-searches", map[string]any{"name": "Bad", "params": map[string]string{"evil": "1"}}, 400)
	admin.ok("POST", "/api/saved-searches", map[string]any{"name": "Long", "params": map[string]string{"q": strings.Repeat("x", 600)}}, 400)

	list := func(c *client) []savedSearch {
		var l []savedSearch
		json.Unmarshal(c.ok("GET", "/api/saved-searches", nil, 200), &l)
		return l
	}
	if l := list(admin); len(l) != 2 || l[0].Name != "PDFs over 10 MB" {
		t.Fatalf("list = %+v", l)
	}
	// Each person has their own.
	if l := list(ana); len(l) != 0 {
		t.Fatalf("ana sees = %+v", l)
	}
	ana.ok("PATCH", fmt.Sprintf("/api/saved-searches/%d", s.ID), map[string]any{"name": "Mine now"}, 404)
	ana.ok("DELETE", fmt.Sprintf("/api/saved-searches/%d", s.ID), nil, 404)
	ana.ok("POST", "/api/saved-searches", map[string]any{"name": "Ana's", "params": map[string]string{"tag": "holidays"}}, 201)
	if l := list(admin); len(l) != 2 {
		t.Fatalf("admin list changed = %+v", l)
	}

	admin.ok("PATCH", fmt.Sprintf("/api/saved-searches/%d", s.ID), map[string]any{"name": "Photos 2025", "params": map[string]string{"kind": "image", "year": "2025", "label": "red"}}, 200)
	admin.ok("PATCH", fmt.Sprintf("/api/saved-searches/%d", s.ID), map[string]any{"name": " "}, 400)
	if l := list(admin); l[1].Name != "Photos 2025" || l[1].Params["label"] != "red" {
		t.Fatalf("after update = %+v", l)
	}
	admin.ok("DELETE", fmt.Sprintf("/api/saved-searches/%d", s.ID), nil, 204)
	if l := list(admin); len(l) != 1 {
		t.Fatalf("after delete = %+v", l)
	}
	if l := list(ana); len(l) != 1 {
		t.Fatalf("ana's after admin's delete = %+v", l)
	}
}

func TestLinkMailAt(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	if got := linkMailAt(now, time.Time{}); !got.Equal(now.Add(linkMailWait)) {
		t.Fatalf("first email at %v", got)
	}
	if got := linkMailAt(now, now.Add(-10*time.Minute)); !got.Equal(now.Add(50 * time.Minute)) {
		t.Fatalf("10 minutes after the last at %v", got)
	}
	if got := linkMailAt(now, now.Add(-3*time.Hour)); !got.Equal(now.Add(linkMailWait)) {
		t.Fatalf("hours after the last at %v", got)
	}
}

type sentMail struct{ to, subject, body string }

// fakeMail catches link emails and makes them go quickly.
func fakeMail(t *testing.T) func() []sentMail {
	var mu sync.Mutex
	var sent []sentMail
	oldSend, oldWait := sendLinkMail, linkMailWait
	sendLinkMail = func(_ context.Context, _ *Server, to, subject, body string) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, sentMail{to, subject, body})
		return nil
	}
	linkMailWait = 300 * time.Millisecond
	t.Cleanup(func() {
		linkMails.Range(func(k, v any) bool {
			v.(*time.Timer).Stop()
			linkMails.Delete(k)
			return true
		})
		sendLinkMail, linkMailWait = oldSend, oldWait
	})
	return func() []sentMail {
		mu.Lock()
		defer mu.Unlock()
		return append([]sentMail(nil), sent...)
	}
}

func TestShareCountsAndEmails(t *testing.T) {
	sent := fakeMail(t)
	e := newEnv(t)
	srv := srvOf(e)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "a.jpg"), testPNG(t, 20, 20))
	writeFile(t, filepath.Join(e.disks, "media", "report.pdf"), []byte("%PDF"))

	// Counting: opens once per browser, downloads of files and zips, not thumbnails.
	var sh struct {
		ID, Views, Downloads int64
		Token                string
		LastDownloadAt       *time.Time
		LastViewAt           *time.Time
		Notify               bool
	}
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Trip"}, 201), &sh)
	g1, g2 := e.client(), e.client()
	g1.ok("GET", "/api/s/"+sh.Token, nil, 200)
	g1.ok("GET", "/api/s/"+sh.Token, nil, 200)
	g2.ok("GET", "/api/s/"+sh.Token, nil, 200)
	g1.do("GET", "/api/s/"+sh.Token+"/thumb?path=a.jpg", nil)
	g1.ok("GET", "/api/s/"+sh.Token+"/raw?path=a.jpg", nil, 200)
	g1.ok("GET", "/api/s/"+sh.Token+"/raw?path=a.jpg&download=1", nil, 200)
	g2.ok("GET", "/api/s/"+sh.Token+"/zip", nil, 200)
	shares := func() []struct {
		ID, Views, Downloads int64
		LastDownloadAt       *time.Time
		LastViewAt           *time.Time
		Notify               bool
	} {
		var l []struct {
			ID, Views, Downloads int64
			LastDownloadAt       *time.Time
			LastViewAt           *time.Time
			Notify               bool
		}
		json.Unmarshal(admin.ok("GET", "/api/shares", nil, 200), &l)
		return l
	}
	if l := shares(); l[0].Views != 2 || l[0].Downloads != 2 || l[0].LastDownloadAt == nil || l[0].LastViewAt == nil {
		t.Fatalf("counts = %+v", l[0])
	}

	// Emails need email set up and an address.
	if code, out := admin.do("PATCH", fmt.Sprintf("/api/shares/%d", sh.ID), map[string]any{"notify": true}); code != 400 || !strings.Contains(string(out), "set up") {
		t.Fatalf("notify without email = %d %s", code, out)
	}
	srv.Notify.Save(context.Background(), notify.Settings{SMTPHost: "mail.example.org", SMTPPort: 587, MailFrom: "browsy@example.org"})
	if code, out := admin.do("PATCH", fmt.Sprintf("/api/shares/%d", sh.ID), map[string]any{"notify": true}); code != 400 || !strings.Contains(string(out), "address") {
		t.Fatalf("notify without an address = %d %s", code, out)
	}
	var info struct{ CanEmail bool }
	json.Unmarshal(admin.ok("GET", "/api/link-email", nil, 200), &info)
	if info.CanEmail {
		t.Fatal("canEmail without an address")
	}
	srv.DB.Exec(`UPDATE users SET email = 'paulo@example.org' WHERE username = 'paulo'`)
	json.Unmarshal(admin.ok("GET", "/api/link-email", nil, 200), &info)
	if !info.CanEmail {
		t.Fatal("canEmail")
	}
	admin.ok("PATCH", fmt.Sprintf("/api/shares/%d", sh.ID), map[string]any{"notify": true}, 200)

	// Opened by two people at once: one email.
	e.client().ok("GET", "/api/s/"+sh.Token, nil, 200)
	e.client().ok("GET", "/api/s/"+sh.Token, nil, 200)
	eventually(t, "the email", func() bool { return len(sent()) == 1 })
	m := sent()[0]
	if m.to != "paulo@example.org" || !strings.Contains(m.subject, "“Trip” was opened") || !strings.Contains(m.body, "opened twice") {
		t.Fatalf("email = %+v", m)
	}
	// Within the hour: no more emails.
	e.client().ok("GET", "/api/s/"+sh.Token, nil, 200)
	time.Sleep(500 * time.Millisecond)
	if len(sent()) != 1 {
		t.Fatalf("emails within the hour = %d", len(sent()))
	}
	// An hour later the next use is told, with what happened meanwhile.
	linkMails.Range(func(k, v any) bool { v.(*time.Timer).Stop(); linkMails.Delete(k); return true })
	srv.DB.Exec(`UPDATE shares SET notified_at = ? WHERE id = ?`, time.Now().Add(-2*time.Hour).Unix(), sh.ID)
	e.client().ok("GET", "/api/s/"+sh.Token, nil, 200)
	eventually(t, "the second email", func() bool { return len(sent()) == 2 })
	if !strings.Contains(sent()[1].body, "opened twice since the last email") {
		t.Fatalf("second email = %+v", sent()[1])
	}

	// No email for a link without it.
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "report.pdf"}, 201), &sh)
	e.client().ok("GET", "/api/s/"+sh.Token, nil, 200)
	time.Sleep(500 * time.Millisecond)
	if len(sent()) != 2 {
		t.Fatal("email for a link that didn't ask")
	}

	// Upload requests: "N files were uploaded".
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Trip", "notify": true}, 201), &rq)
	g := e.client()
	for _, n := range []string{"1.txt", "2.txt", "3.txt"} {
		putThrough(g, rq.Token, n, "", []byte("x"))
	}
	eventually(t, "the upload email", func() bool { return len(sent()) == 3 })
	if m := sent()[2]; !strings.Contains(m.subject, "3 files were uploaded to “Trip”") {
		t.Fatalf("upload email = %+v", m)
	}

	// Email turned off on the server: nothing goes.
	srv.Notify.Save(context.Background(), notify.Settings{})
	srv.DB.Exec(`UPDATE upload_requests SET notified_at = NULL`)
	putThrough(g, rq.Token, "4.txt", "", []byte("x"))
	time.Sleep(500 * time.Millisecond)
	if len(sent()) != 3 {
		t.Fatal("email sent without email set up")
	}
}
