package api

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func i64(n int64) *int64 { return &n }
func bp(b bool) *bool    { return &b }

func TestResolveLimits(t *testing.T) {
	groups := []namedLimits{
		{"Family", Limits{Quota: i64(5 << 30), MaxFile: i64(0), SharePeople: bp(false), LinkPassword: bp(true), LinkMaxDays: i64(7)}},
		{"Kids", Limits{Quota: i64(10 << 30), RateDown: i64(1 << 20), SharePeople: bp(true), ShareLinks: bp(false), LinkPassword: bp(true), LinkMaxDays: i64(30)}},
	}
	e := resolve(Limits{}, false, groups)
	if e.Quota != 10<<30 || e.From["quota"] != "Kids" {
		t.Fatalf("the roomier group space wins: %+v", e)
	}
	if e.MaxFile != 0 || e.From["maxFile"] != "Family" || e.RateDown != 1<<20 {
		t.Fatalf("0 is no limit, and wins: %+v", e)
	}
	if !e.SharePeople || e.ShareLinks || !e.LinkPassword || e.LinkMaxDays != 30 {
		t.Fatalf("flags: %+v", e)
	}
	// Their own value wins, even a stricter one.
	e = resolve(Limits{Quota: i64(1 << 30), ShareLinks: bp(true)}, false, groups)
	if e.Quota != 1<<30 || e.From["quota"] != "" || !e.ShareLinks {
		t.Fatalf("own: %+v", e)
	}
	// Nothing set: no limits, sharing allowed.
	if e := resolve(Limits{}, false, nil); e.Quota != 0 || !e.SharePeople || !e.ShareLinks || e.LinkPassword || len(e.From) != 0 {
		t.Fatalf("defaults: %+v", e)
	}
	// Admins: only their own sizes and speeds; never group defaults or share rules.
	e = resolve(Limits{MaxFile: i64(100), SharePeople: bp(false)}, true, groups)
	if e.MaxFile != 100 || e.Quota != 0 || e.RateDown != 0 || !e.SharePeople || !e.ShareLinks || e.LinkPassword {
		t.Fatalf("admin: %+v", e)
	}
}

func TestLimits(t *testing.T) {
	e := newEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	anaID := userID(t, e, "ana")
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "rui", "password": "another-long-pw"}, 200)
	ruiID := userID(t, e, "rui")
	var g struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/groups", map[string]any{"name": "Kids", "members": []int64{anaID},
		"limits": map[string]any{"set": map[string]any{"maxFile": 1000, "sharePeople": false, "linkPassword": true, "linkMaxDays": 7}}}, 200), &g)
	ana := loginAs(e, "ana")

	var me struct{ Limits Effective }
	json.Unmarshal(ana.ok("GET", "/api/me", nil, 200), &me)
	if me.Limits.MaxFile != 1000 || me.Limits.SharePeople || !me.Limits.LinkPassword || me.Limits.From["maxFile"] != "Kids" {
		t.Fatalf("group defaults: %+v", me.Limits)
	}

	// The largest file: web uploads, new files, the network drive.
	code, out := ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "big.bin", "size": 2000})
	if code != 413 || !strings.Contains(string(out), "at most") {
		t.Fatalf("big upload = %d %s", code, out)
	}
	ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "ok.bin", "size": 900}, 200)
	if code, _ := ana.do("POST", "/api/fs/newfile", map[string]any{"disk": "private", "dir": "ana", "name": "n.txt", "content": strings.Repeat("x", 1500)}); code != 413 {
		t.Fatalf("new file = %d", code)
	}
	var p struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &p)
	if code, out := davReq(t, e, "PUT", "/dav/private/ana/big.bin", "ana", p.Password, strings.Repeat("y", 1500)); code != 413 {
		t.Fatalf("dav PUT = %d %s", code, out)
	}

	// Sharing with people is off for her.
	writeFile(t, filepath.Join(e.disks, "private", "ana", "Trip", "a.jpg"), []byte("x"))
	code, out = ana.do("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": ruiID, "access": "read"})
	if code != 403 || !strings.Contains(string(out), "turned off") {
		t.Fatalf("people share = %d %s", code, out)
	}

	// Share links: a password is needed, and they last at most 7 days.
	if code, out := ana.do("POST", "/api/shares", map[string]any{"disk": "private", "path": "ana/Trip"}); code != 400 || !strings.Contains(string(out), "password") {
		t.Fatalf("link without password = %d %s", code, out)
	}
	if code, _ := ana.do("POST", "/api/shares", map[string]any{"disk": "private", "path": "ana/Trip", "password": "secret-pw", "expiresDays": 30}); code != 400 {
		t.Fatalf("link for 30 days = %d", code)
	}
	var sh struct {
		Token     string
		ExpiresAt *time.Time
	}
	json.Unmarshal(ana.ok("POST", "/api/shares", map[string]any{"disk": "private", "path": "ana/Trip", "password": "secret-pw"}, 201), &sh)
	if sh.ExpiresAt == nil || time.Until(*sh.ExpiresAt) > 7*24*time.Hour+time.Minute || time.Until(*sh.ExpiresAt) < 6*24*time.Hour {
		t.Fatalf("link expiry set to the longest allowed: %+v", sh)
	}
	if code, _ := ana.do("GET", "/api/s/"+sh.Token, nil); code != 200 {
		t.Fatalf("link works = %d", code)
	}

	// The Nextcloud apps are told her rules, so they ask for them up front.
	_, caps := davReq(t, e, "GET", "/ocs/v1.php/cloud/capabilities?format=json", "ana", p.Password, "")
	if !strings.Contains(caps, `"password":{"askForOptionalPassword":false,"enforced":true}`) || !strings.Contains(caps, `"days":7,"enabled":true,"enforced":true`) ||
		!strings.Contains(caps, `"group":{"enabled":false}`) {
		t.Fatalf("capabilities: %s", caps)
	}
	if _, anon := davReq(t, e, "GET", "/ocs/v1.php/cloud/capabilities?format=json", "", "", ""); !strings.Contains(anon, `"enforced":false`) {
		t.Fatalf("anonymous capabilities: %s", anon)
	}
	if _, sharees := davReq(t, e, "GET", "/ocs/v2.php/apps/files_sharing/api/v1/sharees?format=json&search=rui", "ana", p.Password, ""); strings.Contains(sharees, "rui") {
		t.Fatalf("sharees with sharing off: %s", sharees)
	}

	// Her own setting wins over the group's; then links are turned off,
	// and her live link stops.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"set": map[string]any{"sharePeople": true, "shareLinks": false}}}, 200)
	ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": ruiID, "access": "read"}, 200)
	if code, _ := ana.do("POST", "/api/shares", map[string]any{"disk": "private", "path": "ana/Trip", "password": "secret-pw"}); code != 403 {
		t.Fatalf("links off = %d", code)
	}
	if code, _ := e.client().do("GET", "/api/s/"+sh.Token, nil); code == 200 {
		t.Fatal("a link of someone whose links are off still works")
	}
	// Back to the group's value.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"clear": []string{"sharePeople", "shareLinks"}}}, 200)
	json.Unmarshal(ana.ok("GET", "/api/me", nil, 200), &me)
	if me.Limits.SharePeople || !me.Limits.ShareLinks {
		t.Fatalf("cleared: %+v", me.Limits)
	}

	// Group limits are listed for admins; negative values are refused.
	if code, _ := admin.do("PATCH", fmt.Sprintf("/api/admin/groups/%d", g.ID), map[string]any{"limits": map[string]any{"set": map[string]any{"rateUp": -1}}}); code != 400 {
		t.Fatalf("negative group limit = %d", code)
	}
	var groups []groupView
	json.Unmarshal(admin.ok("GET", "/api/admin/groups", nil, 200), &groups)
	if len(groups) != 1 || groups[0].Limits.MaxFile == nil || *groups[0].Limits.MaxFile != 1000 {
		t.Fatalf("groups: %+v", groups)
	}

	// Admins are not bound by group defaults.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/groups/%d", g.ID), map[string]any{"members": []int64{anaID, userID(t, e, "paulo")}}, 200)
	var am struct{ Limits Effective }
	json.Unmarshal(admin.ok("GET", "/api/me", nil, 200), &am)
	if am.Limits.MaxFile != 0 || !am.Limits.SharePeople {
		t.Fatalf("admin limits: %+v", am.Limits)
	}
}

func TestAccountEnd(t *testing.T) {
	e := newEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw", "expiresAt": time.Now().Add(time.Hour).Unix()}, 200)
	anaID := userID(t, e, "ana")
	ana := loginAs(e, "ana")
	var p struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &p)
	if code, _ := davReq(t, e, "PROPFIND", "/dav/", "ana", p.Password, "", "Depth", "0"); code != 207 {
		t.Fatalf("dav before the end = %d", code)
	}

	// The end date passes: her session, app passwords and login stop.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"expiresAt": time.Now().Add(-time.Minute).Unix()}, 200)
	if code, _ := ana.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("session after the end = %d", code)
	}
	if code, _ := davReq(t, e, "PROPFIND", "/dav/", "ana", p.Password, "", "Depth", "0"); code != 401 {
		t.Fatalf("dav after the end = %d", code)
	}
	if code, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-long-pw"}); code == 200 {
		t.Fatal("login after the end")
	}
	// Extended: she's back.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"expiresAt": 0}, 200)
	loginAs(e, "ana").ok("GET", "/api/me", nil, 200)

	// An admin's account never ends (no one locks themselves out).
	srvOf(e).DB.Exec(`UPDATE users SET expires_at = 1 WHERE username = 'paulo'`)
	admin.ok("GET", "/api/me", nil, 200)
}

func TestSpeedLimit(t *testing.T) {
	var p pacer
	ctx := context.Background()
	start := time.Now()
	// 300 KB at 200 KB/s: the first second's worth passes at once, the rest waits.
	for i := 0; i < 10; i++ {
		if err := p.wait(ctx, 30000, 200000); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 400*time.Millisecond || d > 2*time.Second {
		t.Fatalf("took %v, want about 0.5s", d)
	}

	// Through the server: a download at 100 KB/s.
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "f.bin"), make([]byte, 160000))
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", userID(t, e, "paulo")), map[string]any{"limits": map[string]any{"set": map[string]any{"rateDown": 100000}}}, 200)
	start = time.Now()
	code, out := admin.do("GET", "/api/fs/raw?disk=media&path=f.bin", nil)
	if code != 200 || len(out) != 160000 {
		t.Fatalf("download = %d, %d bytes", code, len(out))
	}
	if d := time.Since(start); d < 400*time.Millisecond {
		t.Fatalf("160 KB at 100 KB/s took %v", d)
	}
}

// Uploads running side by side (as the sync apps send them) can't together
// go past the space limit.
func TestSpaceLimitParallel(t *testing.T) {
	e := newEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw", "limits": map[string]any{"quota": 10000}}, 200)
	ana := loginAs(e, "ana")
	ana.ok("GET", "/api/me", nil, 200)
	var p struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &p)
	codes := make(chan int, 6)
	for i := 0; i < 6; i++ {
		go func(i int) {
			code, _ := davReq(t, e, "PUT", fmt.Sprintf("/dav/private/ana/f%d.bin", i), "ana", p.Password, strings.Repeat("z", 3000))
			codes <- code
		}(i)
	}
	ok := 0
	for i := 0; i < 6; i++ {
		switch c := <-codes; c {
		case 201:
			ok++
		case 507:
		default:
			t.Fatalf("PUT = %d", c)
		}
	}
	if ok != 3 {
		t.Fatalf("%d of 6 uploads of 3000 bytes fit in 10000", ok)
	}
}
