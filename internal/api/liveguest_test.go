package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEditLinks(t *testing.T) {
	e := newEnv(t)
	srvOf(e).live.times = liveTimes{
		tick: 10 * time.Millisecond, saveDelay: 50 * time.Millisecond, saveMax: time.Second, clientTTL: 5 * time.Second,
		pollWait: 300 * time.Millisecond, outsideCheck: 30 * time.Millisecond, versionEvery: time.Hour, giveUp: time.Second,
	}
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	for _, n := range []string{"ana", "bo"} {
		admin.ok("POST", "/api/admin/users", map[string]string{"username": n, "password": "another-long-pw"}, 200)
	}
	grantTo(admin, userID(t, e, "ana"), "media", "notes", "write")
	grantTo(admin, userID(t, e, "bo"), "media", "notes", "read")
	file := filepath.Join(e.disks, "media", "notes", "plan.md")
	writeFile(t, file, []byte("plan\n"))
	writeFile(t, filepath.Join(e.disks, "media", "notes", "photo.jpg"), []byte("\xff\xd8\xff\x00binary"))
	ana, bo := loginAs(e, "ana"), loginAs(e, "bo")

	// Only a text file someone may change gets an edit link.
	bo.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "notes/plan.md", "canEdit": true}, 403)
	ana.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "notes", "canEdit": true}, 400)
	ana.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "notes/photo.jpg", "canEdit": true}, 400)
	var link struct {
		ID      int64
		Token   string
		CanEdit bool
	}
	json.Unmarshal(ana.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "notes/plan.md", "canEdit": true}, 201), &link)
	if !link.CanEdit {
		t.Fatalf("link: %+v", link)
	}
	base := "/api/s/" + link.Token

	// The page tells the guest they may edit.
	guest := e.client() // no account
	var info struct{ CanEdit bool }
	json.Unmarshal(guest.ok("GET", base+"/", nil, 200), &info)
	if !info.CanEdit {
		t.Fatal("info: can't edit")
	}

	// The guest joins with a name, beside ana.
	a := liveCall(ana, "POST", "/api/live/open", map[string]string{"disk": "media", "path": "notes/plan.md", "client": "a1"}, 200)
	var g struct {
		liveState
		GuestToken string
		Name       string
	}
	json.Unmarshal(guest.ok("POST", base+"/live/open", map[string]string{"client": "g1", "name": "  Zé \n Visitor  "}, 200), &g)
	if g.Session != a.Session || !g.CanWrite || g.Name != "Zé Visitor" || g.GuestToken == "" || len(g.People) != 2 {
		t.Fatalf("guest open: %+v", g)
	}
	gpush := func(token, changes string, version int) (int, string) {
		body := map[string]any{"session": g.Session, "client": "g1", "version": version,
			"updates": []map[string]any{{"clientID": "g1", "changes": json.RawMessage(changes)}}}
		code, out := guest.do("POST", base+"/live/push", body, guestHeader, token)
		return code, string(out)
	}
	// Without the token, or with someone else's name in it, they're nobody.
	if code, _ := gpush("", `[5,[0,"x"]]`, 0); code != 401 {
		t.Fatalf("push without token = %d", code)
	}
	parts := strings.Split(g.GuestToken, ".")
	if code, _ := gpush(parts[0]+".YW5h."+parts[2], `[5,[0,"x"]]`, 0); code != 401 {
		t.Fatalf("push with a forged name = %d", code)
	}
	if code, out := gpush(g.GuestToken, `[5,[0,"- by a guest",""]]`, 0); code != 200 || !strings.Contains(out, `"ok":true`) {
		t.Fatalf("guest push = %d %s", code, out)
	}
	// ana sees it, and who did it.
	p := livePullOf(ana, a.Session, "a1", 0, -1)
	var guestHere bool
	for _, pp := range p.People {
		guestHere = guestHere || pp.Name == "Zé Visitor"
	}
	if len(p.Updates) != 1 || !guestHere {
		t.Fatalf("ana's pull: %+v", p)
	}
	eventually(t, "the guest's save", func() bool { return strings.HasSuffix(readText(file), "- by a guest\n") })
	var detail string
	var uid int64
	srvOf(e).DB.QueryRow(`SELECT user_id, detail_json FROM audit_log WHERE action = 'edit' AND path = 'notes/plan.md'`).Scan(&uid, &detail)
	if uid != userID(t, e, "ana") || !strings.Contains(detail, "Zé Visitor") {
		t.Fatalf("activity log: user %d, %s", uid, detail)
	}

	// Editing turned off: the guest may still watch, not change.
	ana.ok("PATCH", fmt.Sprintf("/api/shares/%d", link.ID), map[string]any{"canEdit": false}, 200)
	if code, _ := gpush(g.GuestToken, `[18,[0,"x"]]`, 1); code != 403 {
		t.Fatalf("push after editing was turned off = %d", code)
	}
	code, out := guest.do("GET", fmt.Sprintf("%s/live/pull?session=%s&client=g1&version=1&rev=-1", base, g.Session), nil, guestHeader, g.GuestToken)
	if code != 200 || !strings.Contains(string(out), `"canWrite":false`) {
		t.Fatalf("pull after editing was turned off = %d %s", code, out)
	}

	// A link with a password needs it first, for editing too.
	var locked struct{ Token string }
	json.Unmarshal(ana.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "notes/plan.md", "canEdit": true, "password": "a-link-password"}, 201), &locked)
	guest.ok("POST", "/api/s/"+locked.Token+"/live/open", map[string]string{"client": "g2", "name": "x"}, 401)
	guest.ok("POST", "/api/s/"+locked.Token+"/unlock", map[string]string{"password": "a-link-password"}, 200)
	guest.ok("POST", "/api/s/"+locked.Token+"/live/open", map[string]string{"client": "g2", "name": "x"}, 200)

	// A guest's token is for its own link only.
	if code, _ := guest.do("POST", "/api/s/"+locked.Token+"/live/leave", map[string]string{"session": g.Session, "client": "g1"}, guestHeader, g.GuestToken); code != 401 {
		t.Fatalf("token on another link = %d", code)
	}
}

func readText(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}
