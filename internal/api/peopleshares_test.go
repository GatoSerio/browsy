package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ocsCall(t *testing.T, e *env, user, pw, method, p, form string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, e.ts.URL+"/ocs/v2.php/apps/files_sharing/api/v1"+p, strings.NewReader(form))
	req.SetBasicAuth(user, pw)
	req.Header.Set("OCS-APIRequest", "true")
	req.Header.Set("Accept", "application/json")
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		OCS struct{ Data json.RawMessage }
	}
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out.OCS.Data
}

// People share what is in their home folder with other people and groups;
// it shows at the top level of whoever it is shared with.
func TestPeopleShares(t *testing.T) {
	e, admin, _ := ncEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	for _, d := range []string{"ana", "kid", "paulo"} {
		os.MkdirAll(filepath.Join(e.disks, "private", d), 0o755)
	}
	writeFile(t, filepath.Join(e.disks, "private", "ana", "Trip", "a.jpg"), []byte("trip"))
	writeFile(t, filepath.Join(e.disks, "private", "ana", "Music", "s.mp3"), []byte("song"))
	anaPw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	kidPw := userWithAppPassword(t, e, admin, "kid", map[string]string{})
	kidID := userID(t, e, "kid")
	admin.ok("POST", "/api/admin/groups", map[string]any{"name": "family", "members": []int64{kidID}}, 200)
	ana, kid := loginAs(e, "ana"), loginAs(e, "kid")
	kidTop := func() map[string]bool {
		t.Helper()
		_, out := davReq(t, e, "PROPFIND", "/remote.php/dav/files/kid/", "kid", kidPw, "", "Depth", "1")
		return hrefs("kid", out)
	}

	var info struct {
		CanShare  bool
		MaxAccess string
		Reason    string
		Shares    []peopleShare
	}
	json.Unmarshal(ana.ok("GET", "/api/people-shares?"+q("private", "ana/Trip"), nil, 200), &info)
	if !info.CanShare || info.MaxAccess != "write" || len(info.Shares) != 0 {
		t.Fatalf("can share: %+v", info)
	}
	var made struct{ ID int64 }
	json.Unmarshal(ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": kidID, "access": "read"}, 200), &made)
	if !kidTop()["Trip/"] {
		t.Fatalf("kid doesn't see Trip: %v", kidTop())
	}
	nc := func(method, p, body string, headers ...string) int {
		code, _ := davReq(t, e, method, "/remote.php/dav/files/kid"+p, "kid", kidPw, body, headers...)
		return code
	}
	if nc("GET", "/Trip/a.jpg", "") != 200 || nc("PUT", "/Trip/b.jpg", "x") != 403 {
		t.Fatal("read-only share")
	}
	ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": kidID, "access": "write"}, 200)
	if nc("PUT", "/Trip/b.jpg", "x") != 201 {
		t.Fatal("write share")
	}
	// Changing what is in it is not removing it: not even through the network drive.
	if code, _ := davReq(t, e, "DELETE", "/dav/private/ana/Trip", "kid", kidPw, ""); code < 400 {
		t.Fatalf("kid deleted ana's shared folder through /dav: %d", code)
	}
	if code, _ := davReq(t, e, "MOVE", "/dav/private/ana/Trip", "kid", kidPw, "", "Destination", e.ts.URL+"/dav/private/ana/Trip2"); code < 400 {
		t.Fatalf("kid moved ana's shared folder through /dav: %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "private", "ana", "Trip", "a.jpg")); err != nil {
		t.Fatal("ana's folder is gone")
	}

	// Only what is in your own home folder, not the folder itself, not other disks, not others' shares.
	for _, bad := range []struct {
		c          *client
		disk, path string
	}{{ana, "private", "ana"}, {ana, "media", ""}, {ana, "private", "kid"}, {kid, "private", "ana/Trip"}} {
		bad.c.ok("PUT", "/api/people-shares", map[string]any{"disk": bad.disk, "path": bad.path, "userId": userID(t, e, "paulo"), "access": "read"}, 400)
	}
	ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": userID(t, e, "ana"), "access": "read"}, 400)
	kid.ok("DELETE", fmt.Sprintf("/api/people-shares/%d", made.ID), nil, 404)
	json.Unmarshal(ana.ok("GET", "/api/people-shares", nil, 200), &info)
	if len(info.Shares) != 1 || info.Shares[0].Username != "kid" || info.Shares[0].SharedBy != "ana" {
		t.Fatalf("ana's shares: %+v", info.Shares)
	}
	var people struct{ Users, Groups []person }
	json.Unmarshal(ana.ok("GET", "/api/people?q=ki", nil, 200), &people)
	if len(people.Users) != 1 || people.Users[0].Name != "kid" {
		t.Fatalf("people: %+v", people)
	}

	// The apps: share with a group, list, find people, see what is shared with you.
	code, data := ocsCall(t, e, "ana", anaPw, "POST", "/shares", "path=%2FMusic&shareType=1&shareWith=family&permissions=1")
	if code != 200 || !strings.Contains(string(data), `"share_with":"family"`) {
		t.Fatalf("OCS share with a group = %d %s", code, data)
	}
	var g struct{ ID string }
	json.Unmarshal(data, &g)
	if !kidTop()["Music/"] {
		t.Fatalf("group share not at kid's top: %v", kidTop())
	}
	_, data = ocsCall(t, e, "ana", anaPw, "GET", "/shares", "")
	if !strings.Contains(string(data), `"path":"/Trip"`) || !strings.Contains(string(data), `"path":"/Music"`) {
		t.Fatalf("OCS list: %s", data)
	}
	_, data = ocsCall(t, e, "ana", anaPw, "GET", "/sharees?search=fam", "")
	if !strings.Contains(string(data), `"shareWith":"family"`) {
		t.Fatalf("sharees: %s", data)
	}
	_, data = ocsCall(t, e, "kid", kidPw, "GET", "/shares?shared_with_me=true", "")
	if !strings.Contains(string(data), `"file_target":"/Trip"`) || !strings.Contains(string(data), `"uid_owner":"ana"`) {
		t.Fatalf("shared with me: %s", data)
	}
	// Leaving a share takes it off the top; it stays shared.
	if code, _ := ocsCall(t, e, "kid", kidPw, "DELETE", "/shares/"+g.ID, ""); code != 200 {
		t.Fatalf("leave = %d", code)
	}
	if kidTop()["Music/"] {
		t.Fatal("still at the top after leaving")
	}
	// ana ends the share.
	if code, _ := ocsCall(t, e, "ana", anaPw, "DELETE", "/shares/"+g.ID, ""); code != 200 {
		t.Fatalf("end share = %d", code)
	}
	ana.ok("DELETE", fmt.Sprintf("/api/people-shares/%d", made.ID), nil, 200)
	if kidTop()["Trip/"] || nc("GET", "/private/ana/Trip/a.jpg", "") != 404 {
		t.Fatal("kid still reaches Trip")
	}
	// An admin's grant on the same folder is the admin's to change.
	grantTo(admin, kidID, "private", "ana/Trip", "read")
	ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": kidID, "access": "write"}, 400)
}
