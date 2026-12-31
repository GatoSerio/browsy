package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAgentsCare(t *testing.T) {
	e, admin, ana := filesEnv(t)
	var c struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/copies", map[string]any{"name": "Bills", "srcDisk": "media", "srcPath": "Bills",
		"dstDisk": "backup", "dstPath": "copies", "mode": "copy", "atMinute": 185, "days": 3, "enabled": true}, 200), &c)
	admin.ok("POST", "/api/admin/copies/"+itoa(c.ID)+"/run", nil, 202)
	admin.waitJobs()
	db := srvOf(e).DB
	for day, used := range map[int]int64{-60: 1000, -30: 4000, 0: 7000} {
		if _, err := db.Exec(`INSERT OR REPLACE INTO usage_samples(disk, day, used, total) VALUES ('media', ?, ?, 90000)`, time.Now().AddDate(0, 0, day).Format(time.DateOnly), used); err != nil {
			t.Fatal(err)
		}
	}

	a, _, _ := admin.agent("Claude", "care")
	var d struct {
		Disks []struct {
			Disk, Status       string
			Problems           []string
			FillsPerMonthBytes *int64
		}
	}
	a.gets("care_disks", nil, &d)
	i := slices.IndexFunc(d.Disks, func(x struct {
		Disk, Status       string
		Problems           []string
		FillsPerMonthBytes *int64
	}) bool {
		return x.Disk == "media"
	})
	if i < 0 || d.Disks[i].FillsPerMonthBytes == nil || *d.Disks[i].FillsPerMonthBytes != 3000 || d.Disks[i].Status == "" {
		t.Fatalf("%+v", d)
	}
	var l struct {
		Copies []struct {
			Name, From, To, At string
			Days               []string
			Last               struct {
				Status string
				Found  struct{ Copied int }
			}
		}
		NothingCopiedFrom []string
	}
	a.gets("care_copies", nil, &l)
	if len(l.Copies) != 1 || l.Copies[0].From != "media/Bills" || l.Copies[0].To != "backup/copies" || l.Copies[0].At != "03:05" || strings.Join(l.Copies[0].Days, " ") != "Sunday Monday" ||
		l.Copies[0].Last.Status != "ok" || l.Copies[0].Last.Found.Copied != 1 || slices.Contains(l.NothingCopiedFrom, "media") || !slices.Contains(l.NothingCopiedFrom, "backup") {
		t.Fatalf("%+v", l)
	}

	// For admins only, also once a key is made.
	if code, _ := ana.do("POST", "/api/me/agents", map[string]any{"name": "x", "areas": []string{"care"}}); code != 400 {
		t.Fatal(code)
	}
	if s := string(ana.ok("GET", "/api/me/agents", nil, 200)); strings.Contains(s, `"care"`) || !strings.Contains(s, `"shares"`) {
		t.Fatal(s)
	}
	b, _, _ := ana.agent("Muse", "shares")
	if _, err := db.Exec(`UPDATE agents SET areas = 'care,shares' WHERE name = 'Muse'`); err != nil {
		t.Fatal(err)
	}
	if s := strings.Join(b.tools(), " "); strings.Contains(s, "care_") || !strings.Contains(s, "shares_list") {
		t.Fatal(s)
	}
}

func TestAgentsShares(t *testing.T) {
	e, admin, ana := filesEnv(t)
	link := func(c *client, p string, more map[string]any) (token string) {
		t.Helper()
		m := map[string]any{"disk": "media", "path": p}
		for k, v := range more {
			m[k] = v
		}
		var l struct{ Token string }
		json.Unmarshal(c.ok("POST", "/api/shares", m, 201), &l)
		return l.Token
	}
	open := link(admin, "Trips/Rome", nil)
	shut := link(admin, "Bills/old.pdf", map[string]any{"password": "secret-pw", "expiresDays": 30})
	hers := link(ana, "Scans/scan1.pdf", nil)
	old := time.Now().AddDate(-1, 0, 0).Unix()
	if _, err := srvOf(e).DB.Exec(`UPDATE shares SET created_at = ? WHERE token = ?`, old, open); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(e.disks, "media/Trips/Rome"))
	var cals struct{ Calendars []struct{ ID int64 } }
	json.Unmarshal(admin.ok("GET", "/api/calendars", nil, 200), &cals)
	admin.ok("PUT", "/api/calendars/"+itoa(cals.Calendars[0].ID)+"/shares", map[string]any{"userId": userID(t, e, "ana"), "access": "read"}, 200)

	a, _, _ := admin.agent("Claude", "shares")
	b, _, _ := ana.agent("Muse", "shares")
	type told struct {
		Links []struct {
			What, By        string
			Password, Works bool
			LookAt          []string
		}
		People    []struct{ What, With, By string }
		Calendars []struct {
			Calendar string
			CanSee   []string
		}
	}
	var l told
	a.gets("shares_list", nil, &l)
	if len(l.Links) != 2 || len(l.Calendars) != 1 || l.Calendars[0].CanSee[0] != "ana" {
		t.Fatalf("%+v", l)
	}
	for _, x := range l.Links {
		if want := map[string]int{"media/Trips/Rome": 3, "media/Bills/old.pdf": 0}[x.What]; !x.Works || len(x.LookAt) != want {
			t.Fatalf("%+v", x)
		}
	}
	l = told{}
	if a.gets("shares_list", map[string]any{"everyone": true}, &l); len(l.Links) != 3 || len(l.People) != 2 || l.People[0].With != "ana" || l.People[0].By != "an admin" {
		t.Fatalf("%+v", l)
	}
	l = told{}
	if b.gets("shares_list", nil, &l); len(l.Links) != 1 || l.Links[0].What != "media/Scans/scan1.pdf" || len(l.Calendars) != 0 {
		t.Fatalf("%+v", l)
	}
	b.no("shares_list", map[string]any{"everyone": true}, "only an admin")
	// What opens a link isn't told.
	s, _ := a.use("shares_list", map[string]any{"everyone": true})
	for _, token := range []string{open, shut, hers} {
		if token == "" || strings.Contains(s, token) {
			t.Fatal(s)
		}
	}
}
