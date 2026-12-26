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

// putThrough uploads data through the upload request link tok, in one chunk.
func putThrough(c *client, tok, name, from string, data []byte) (int, string) {
	c.e.t.Helper()
	code, out := c.do("POST", "/api/u/"+tok+"/files", map[string]any{"name": name, "size": len(data), "from": from})
	if code != 200 || len(data) == 0 {
		return code, string(out)
	}
	var up struct{ ID string }
	json.Unmarshal(out, &up)
	code, out = c.do("PATCH", "/api/u/"+tok+"/files/"+up.ID, data, "Upload-Offset", "0")
	return code, string(out)
}

type reqView struct {
	ID          int64
	Token       string
	Files       int64
	Bytes       int64
	HasPassword bool
	ExpiresAt   *time.Time
	Revoked     bool
}

func TestUploadRequests(t *testing.T) {
	e := newEnv(t)
	srv := srvOf(e)
	srv.Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	anaID := userID(t, e, "ana")
	ana := loginAs(e, "ana")
	ana.ok("GET", "/api/me", nil, 200) // makes her home folder
	ana.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "ana", "name": "Inbox"}, 200)
	inbox := filepath.Join(e.disks, "private", "ana", "Inbox")
	writeFile(t, filepath.Join(inbox, "secret-plan.txt"), []byte("not for guests"))

	// Only folders she may change; only folders.
	if code, _ := ana.do("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": ""}); code != 404 && code != 403 {
		t.Fatalf("request on a disk she can't open = %d", code)
	}
	if code, _ := ana.do("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana/Inbox/secret-plan.txt"}); code != 400 {
		t.Fatalf("request on a file = %d", code)
	}
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana/Inbox", "label": "Wedding photos"}, 201), &rq)
	tok := rq.Token

	// A guest sees what the link is for, not what the folder holds.
	guest := e.client()
	info := string(guest.ok("GET", "/api/u/"+tok, nil, 200))
	if !strings.Contains(info, `"title":"Wedding photos"`) || strings.Contains(info, "secret-plan") || strings.Contains(info, "private") {
		t.Fatalf("info = %s", info)
	}
	for _, p := range []string{"/api/u/" + tok + "/list", "/api/s/" + tok, "/api/s/" + tok + "/list", "/api/u/" + tok + "/files"} {
		if code, out := guest.do("GET", p, nil); code == 200 || strings.Contains(string(out), "secret-plan") {
			t.Fatalf("GET %s = %d %s", p, code, out)
		}
	}
	if code, _ := guest.do("GET", "/api/u/not-a-real-token-at-all", nil); code != 404 {
		t.Fatalf("made-up token = %d", code)
	}

	// Uploads land in the folder, never over anything, and say nothing of where.
	code, out := putThrough(guest, tok, "a.txt", "", []byte("first"))
	if code != 200 || !strings.Contains(out, `"done":true`) || strings.Contains(out, "path") || strings.Contains(out, "Inbox") {
		t.Fatalf("upload = %d %s", code, out)
	}
	if code, out := putThrough(guest, tok, "a.txt", "", []byte("second")); code != 200 {
		t.Fatalf("second upload = %d %s", code, out)
	}
	if code, out := putThrough(guest, tok, "secret-plan.txt", "", []byte("overwrite?")); code != 200 {
		t.Fatalf("upload over an existing name = %d %s", code, out)
	}
	if readText(filepath.Join(inbox, "a.txt")) != "first" || readText(filepath.Join(inbox, "a (1).txt")) != "second" ||
		readText(filepath.Join(inbox, "secret-plan.txt")) != "not for guests" || readText(filepath.Join(inbox, "secret-plan (1).txt")) != "overwrite?" {
		t.Fatal("uploads replaced files or went elsewhere")
	}
	// Empty files too.
	if code, out := putThrough(guest, tok, "empty.txt", "", nil); code != 200 || !strings.Contains(out, `"done":true`) {
		t.Fatalf("empty file = %d %s", code, out)
	}

	// The uploader's name: a folder of theirs, or in front of the name.
	if code, out := putThrough(guest, tok, "b.txt", "  Rui   Costa ", []byte("from rui")); code != 200 {
		t.Fatalf("named upload = %d %s", code, out)
	}
	if readText(filepath.Join(inbox, "Rui Costa", "b.txt")) != "from rui" {
		t.Fatal("named upload not in the uploader's folder")
	}
	ana.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", rq.ID), map[string]any{"nameMode": "prefix"}, 200)
	putThrough(guest, tok, "c.txt", "Rui", []byte("x"))
	if _, err := os.Stat(filepath.Join(inbox, "Rui - c.txt")); err != nil {
		t.Fatal("prefixed name missing")
	}
	ana.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", rq.ID), map[string]any{"nameMode": "folder"}, 200)

	// Path escapes.
	os.Symlink(filepath.Join(e.disks, "media"), filepath.Join(inbox, "jump"))
	for _, c := range []struct{ name, from string }{
		{"../x.txt", ""}, {"..", ""}, {"a/b.txt", ""}, {"/etc/passwd", ""}, {".browsy-trash", ""}, {"a\x00b", ""}, {`..\..\x`, ""},
		{"x.txt", ".."}, {"x.txt", "../../escape"}, {"x.txt", ".browsy-tmp"},
	} {
		if code, out := putThrough(guest, tok, c.name, c.from, []byte("evil")); code == 200 {
			t.Fatalf("escape %q from %q = %d %s", c.name, c.from, code, out)
		}
	}
	// An uploader's name that is taken (here by a symlink) gets a new
	// folder of its own, never the one there.
	if code, out := putThrough(guest, tok, "x.txt", "jump", []byte("evil")); code != 200 {
		t.Fatalf("name of a symlink = %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "media", "x.txt")); err == nil {
		t.Fatal("upload went through a symlink")
	}
	if readText(filepath.Join(inbox, "jump (1)", "x.txt")) != "evil" {
		t.Fatal("upload not in a new folder")
	}
	// Someone else's uploads can't be reached through the link.
	var own struct{ ID string }
	json.Unmarshal(ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "mine.bin", "size": 10}, 200), &own)
	if code, _ := guest.do("PATCH", "/api/u/"+tok+"/files/"+own.ID, []byte("0123456789"), "Upload-Offset", "0"); code != 404 {
		t.Fatalf("other upload through the link = %d", code)
	}

	// Counted on the link, and in the activity log under the owner.
	var list []reqView
	json.Unmarshal(ana.ok("GET", "/api/upload-requests", nil, 200), &list)
	if len(list) != 1 || list[0].Files != 7 || list[0].Bytes != int64(len("firstsecondoverwrite?from ruixevil")) {
		t.Fatalf("counts = %+v", list)
	}
	var n int
	srv.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'upload' AND user_id = ? AND detail_json LIKE '%uploadRequest%'`, anaID).Scan(&n)
	if n != 7 {
		t.Fatalf("audit entries = %d", n)
	}

	// Size limits: one file, and all of them together. Each file counts as
	// at least 4 KB.
	ana.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", rq.ID), map[string]any{"maxFile": 10, "maxBytes": 7*linkMinCharge + linkMinCharge + 5}, 200)
	if code, _ := putThrough(guest, tok, "big.bin", "", make([]byte, 11)); code != 413 {
		t.Fatalf("file over the link's limit = %d", code)
	}
	if code, _ := putThrough(guest, tok, "ok.bin", "", make([]byte, 10)); code != 200 {
		t.Fatalf("file within the limit = %d", code)
	}
	if code, out := putThrough(guest, tok, "more.bin", "", make([]byte, 10)); code != 413 || !strings.Contains(out, "more") {
		t.Fatalf("over the total = %d %s", code, out)
	}
	if !strings.Contains(string(guest.ok("GET", "/api/u/"+tok, nil, 200)), `"left":5`) {
		t.Fatal("room left not told")
	}
	ana.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", rq.ID), map[string]any{"maxFile": 0, "maxBytes": 0}, 200)

	// The owner's space limit applies.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"set": map[string]any{"quota": 200}}}, 200)
	if code, out := putThrough(guest, tok, "huge.bin", "", make([]byte, 500)); code != 507 || strings.Contains(out, "ana") {
		t.Fatalf("over her space limit = %d %s", code, out)
	}
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"clear": []string{"quota"}}}, 200)

	// A password: nothing is said or taken until it is given.
	var pq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana/Inbox", "password": "letmein-please"}, 201), &pq)
	locked := string(guest.ok("GET", "/api/u/"+pq.Token, nil, 200))
	if !strings.Contains(locked, `"needsPassword":true`) || strings.Contains(locked, "title") {
		t.Fatalf("locked info = %s", locked)
	}
	if code, _ := putThrough(guest, pq.Token, "p.txt", "", []byte("x")); code != 401 {
		t.Fatalf("upload without the password = %d", code)
	}
	guest.ok("POST", "/api/u/"+pq.Token+"/unlock", map[string]string{"password": "wrong-password"}, 401)
	guest.ok("POST", "/api/u/"+pq.Token+"/unlock", map[string]string{"password": "letmein-please"}, 200)
	if code, out := putThrough(guest, pq.Token, "p.txt", "", []byte("x")); code != 200 {
		t.Fatalf("upload with the password = %d %s", code, out)
	}

	// Expired, turned off and deleted links stop.
	srv.DB.Exec(`UPDATE upload_requests SET expires_at = ? WHERE token = ?`, time.Now().Add(-time.Minute).Unix(), tok)
	if code, _ := guest.do("GET", "/api/u/"+tok, nil); code != 404 {
		t.Fatalf("expired = %d", code)
	}
	if code, _ := putThrough(guest, tok, "late.txt", "", []byte("x")); code != 404 {
		t.Fatalf("upload to an expired link = %d", code)
	}
	ana.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", list[0].ID), map[string]any{"expiresDays": 0}, 200)
	guest.ok("GET", "/api/u/"+tok, nil, 200)
	ana.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", list[0].ID), map[string]any{"revoked": true}, 200)
	if code, _ := guest.do("GET", "/api/u/"+tok, nil); code != 404 {
		t.Fatalf("turned off = %d", code)
	}
	ana.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", list[0].ID), map[string]any{"revoked": false}, 200)

	// Others can't manage her links.
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "rui", "password": "another-long-pw"}, 200)
	rui := loginAs(e, "rui")
	rui.ok("PATCH", fmt.Sprintf("/api/upload-requests/%d", list[0].ID), map[string]any{"revoked": true}, 404)
	rui.ok("DELETE", fmt.Sprintf("/api/upload-requests/%d", list[0].ID), nil, 404)
	if out := rui.ok("GET", "/api/upload-requests", nil, 200); strings.TrimSpace(string(out)) != "[]" {
		t.Fatalf("rui sees %s", out)
	}

	// Renaming the folder keeps the link pointing at it.
	ana.ok("POST", "/api/fs/rename", map[string]string{"disk": "private", "dir": "ana", "from": "Inbox", "to": "Drop"}, 200)
	if code, out := putThrough(guest, tok, "after-rename.txt", "", []byte("x")); code != 200 {
		t.Fatalf("after rename = %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "private", "ana", "Drop", "after-rename.txt")); err != nil {
		t.Fatal("upload after rename went elsewhere")
	}

	// Links follow the owner's rights: links turned off, then write access lost.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"set": map[string]any{"shareLinks": false}}}, 200)
	if code, _ := guest.do("GET", "/api/u/"+tok, nil); code != 404 {
		t.Fatalf("links off = %d", code)
	}
	if code, _ := ana.do("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana/Drop"}); code != 403 {
		t.Fatalf("new request with links off = %d", code)
	}
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"clear": []string{"shareLinks"}}}, 200)
	os.MkdirAll(filepath.Join(e.disks, "media", "Shared"), 0o755)
	grantTo(admin, anaID, "media", "Shared", "write")
	var mr reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Shared"}, 201), &mr)
	if code, out := putThrough(guest, mr.Token, "s.txt", "", []byte("x")); code != 200 {
		t.Fatalf("upload to shared folder = %d %s", code, out)
	}
	grantTo(admin, anaID, "media", "Shared", "read")
	if code, _ := guest.do("GET", "/api/u/"+mr.Token, nil); code != 404 {
		t.Fatalf("owner lost write access = %d", code)
	}
	if code, _ := putThrough(guest, mr.Token, "s2.txt", "", []byte("x")); code != 404 {
		t.Fatalf("upload after the owner lost access = %d", code)
	}
	// Disabled owner.
	grantTo(admin, anaID, "media", "Shared", "write")
	guest.ok("GET", "/api/u/"+mr.Token, nil, 200)
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"disabled": true}, 200)
	if code, _ := guest.do("GET", "/api/u/"+mr.Token, nil); code != 404 {
		t.Fatalf("disabled owner = %d", code)
	}
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"disabled": false}, 200)

	// Deleting the folder ends its links.
	ana = loginAs(e, "ana")
	ana.ok("POST", "/api/fs/delete", map[string]any{"disk": "private", "dir": "ana", "names": []string{"Drop"}}, 200)
	if code, _ := guest.do("GET", "/api/u/"+tok, nil); code != 404 {
		t.Fatalf("deleted folder = %d", code)
	}

	// Wrong passwords are throttled (last: it also slows logins from here).
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Shared", "password": "letmein-please"}, 201), &pq)
	other := e.client()
	for range 6 {
		other.do("POST", "/api/u/"+pq.Token+"/unlock", map[string]string{"password": "guess-guess"})
	}
	if code, _ := other.do("POST", "/api/u/"+pq.Token+"/unlock", map[string]string{"password": "letmein-please"}); code != 429 {
		t.Fatalf("throttled unlock = %d", code)
	}
}

func TestUploadRequestLinkRules(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	anaID := userID(t, e, "ana")
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"set": map[string]any{"linkPassword": true, "linkMaxDays": 7}}}, 200)
	grantTo(admin, anaID, "media", "", "write")
	ana := loginAs(e, "ana")
	if code, out := ana.do("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": ""}); code != 400 || !strings.Contains(string(out), "password") {
		t.Fatalf("without password = %d %s", code, out)
	}
	if code, _ := ana.do("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "", "password": "long-enough-pw", "expiresDays": 30}); code != 400 {
		t.Fatalf("30 days = %d", code)
	}
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "", "password": "long-enough-pw"}, 201), &rq)
	if rq.ExpiresAt == nil || time.Until(*rq.ExpiresAt) > 7*24*time.Hour+time.Minute || !rq.HasPassword {
		t.Fatalf("rules not applied: %+v", rq)
	}
	// Read-only access is not enough.
	grantTo(admin, anaID, "media", "", "read")
	if code, _ := ana.do("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "", "password": "long-enough-pw"}); code != 403 {
		t.Fatalf("read-only = %d", code)
	}
}
