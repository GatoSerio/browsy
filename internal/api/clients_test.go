package api

import (
	"encoding/json"
	"fmt"
	"testing"
)

// An admin chooses per person: the web app and the apps, the web app only,
// or the apps only. Admins can always use both.
func TestClientsPerUser(t *testing.T) {
	e, admin, nc := ncEnv(t)
	pw := userWithAppPassword(t, e, admin, "kid", map[string]string{"media": "read"})
	kidID := userID(t, e, "kid")
	kid := loginAs(e, "kid")
	dav := func() int {
		code, _ := davReq(t, e, "PROPFIND", "/remote.php/dav/files/kid/", "kid", pw, "", "Depth", "0")
		return code
	}
	if dav() != 207 {
		t.Fatal("the apps work by default")
	}

	// Web only: app passwords stop working and no new ones are made.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", kidID), map[string]string{"clients": "web"}, 200)
	srvOf(e).permsChanged()
	if dav() != 401 {
		t.Fatal("app password still works for a web-only account")
	}
	if code, _ := davReq(t, e, "PROPFIND", "/dav/", "kid", pw, "", "Depth", "0"); code != 401 {
		t.Fatal("network drive still works for a web-only account")
	}
	kid.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 403)
	kid.ok("GET", "/api/disks", nil, 200)

	// Apps only: the apps work; the web app only offers the account and app logins.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", kidID), map[string]string{"clients": "apps"}, 200)
	if dav() != 207 {
		t.Fatal("app password refused for an apps-only account")
	}
	kid.ok("GET", "/api/disks", nil, 403)
	kid.ok("GET", "/api/fs/list?"+q("media", ""), nil, 403)
	var me struct{ Clients string }
	json.Unmarshal(kid.ok("GET", "/api/me", nil, 200), &me)
	if me.Clients != "apps" {
		t.Fatalf("me.clients = %q", me.Clients)
	}
	kid.ok("GET", "/api/me/app-passwords", nil, 200)
	kid.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Tablet"}, 201)

	var users []adminUser
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "kid" && u.Clients != "apps" {
			t.Fatalf("admin list: %+v", u)
		}
	}
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", kidID), map[string]string{"clients": "phone"}, 400)

	// Admins keep both whatever is stored.
	srvOf(e).DB.Exec(`UPDATE users SET clients = 'apps' WHERE username = 'paulo'`)
	admin.ok("GET", "/api/disks", nil, 200)
	if code, _ := nc("PROPFIND", "/remote.php/dav/files/paulo/", "", "Depth", "0"); code != 207 {
		t.Fatal("admin lost the apps")
	}
}
