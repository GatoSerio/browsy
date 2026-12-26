package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/auth"
)

// loginAs logs a user made by userWithAppPassword into the web app.
func loginAs(e *env, name string) *client {
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": name, "password": "another-long-pw"}, 200)
	return c
}

func userID(t *testing.T, e *env, name string) int64 {
	t.Helper()
	var id int64
	if err := srvOf(e).DB.QueryRow(`SELECT id FROM users WHERE username = ?`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func grantTo(admin *client, uid int64, disk, path, access string) {
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": uid, "disk": disk, "path": path, "access": access}, 200)
}

func hrefs(user, out string) map[string]bool {
	got := map[string]bool{}
	pfx := "<d:href>/remote.php/dav/files/" + user + "/"
	for _, part := range strings.Split(out, pfx)[1:] {
		h, _, _ := strings.Cut(part, "</d:href>")
		if h != "" {
			got[h] = true
		}
	}
	return got
}

// The apps' top level: own files, whole disks and shared folders by name;
// never the folder of home folders, nor disks only partly open.
func TestTopLevelSharedFolders(t *testing.T) {
	e, admin, ncAdmin := ncEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	for _, d := range []string{"kid", "ana", "paulo"} {
		os.MkdirAll(filepath.Join(e.disks, "private", d), 0o755)
	}
	writeFile(t, filepath.Join(e.disks, "private", "ana", "Photos", "a.jpg"), []byte("ana"))
	writeFile(t, filepath.Join(e.disks, "private", "kid", "Photos", "k.jpg"), []byte("kid"))
	writeFile(t, filepath.Join(e.disks, "backup", "docs", "d.txt"), []byte("doc"))
	writeFile(t, filepath.Join(e.disks, "backup", "other", "o.txt"), []byte("no"))
	pw := userWithAppPassword(t, e, admin, "kid", map[string]string{"media": "read"})
	userWithAppPassword(t, e, admin, "ana", map[string]string{})
	kid := userID(t, e, "kid")
	grantTo(admin, kid, "private", "ana/Photos", "write")
	grantTo(admin, kid, "backup", "docs", "read")
	nc := func(method, p, body string, headers ...string) (int, string) {
		return davReq(t, e, method, "/remote.php/dav/files/kid"+p, "kid", pw, body, headers...)
	}
	top := func() map[string]bool {
		t.Helper()
		code, out := nc("PROPFIND", "/", "", "Depth", "1")
		if code != 207 {
			t.Fatalf("PROPFIND / = %d %s", code, out)
		}
		return hrefs("kid", out)
	}

	got := top()
	for _, want := range []string{"media/", "Photos/", "Photos%20%28ana%29/", "docs/"} {
		if !got[want] {
			t.Fatalf("top level lacks %s: %v", want, got)
		}
	}
	for _, not := range []string{"private/", "backup/"} {
		if got[not] {
			t.Fatalf("top level shows %s: %v", not, got)
		}
	}
	if code, body := nc("GET", "/Photos (ana)/a.jpg", ""); code != 200 || body != "ana" {
		t.Fatalf("GET in the shared folder = %d %q", code, body)
	}
	if code, body := nc("GET", "/Photos/k.jpg", ""); code != 200 || body != "kid" {
		t.Fatalf("GET in own folder = %d %q", code, body)
	}
	if code, _ := nc("PUT", "/Photos (ana)/new.jpg", "x"); code != 201 {
		t.Fatalf("PUT in a shared folder with write access = %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "private", "ana", "Photos", "new.jpg")); err != nil {
		t.Fatal("not written to ana's folder")
	}
	code, out := nc("PROPFIND", "/Photos (ana)", "", "Depth", "0")
	if code != 207 || !strings.Contains(out, "<oc:permissions>S") || !strings.Contains(out, "<d:displayname>Photos (ana)</d:displayname>") {
		t.Fatalf("shared folder props: %d %s", code, out)
	}
	// Old paths keep working.
	if code, _ := nc("GET", "/backup/docs/d.txt", ""); code != 200 {
		t.Fatalf("GET through the disk = %d", code)
	}
	if code, _ := nc("GET", "/backup/other/o.txt", ""); code != 404 {
		t.Fatalf("GET a closed folder = %d", code)
	}

	// Renaming it at the top renames it for kid only.
	if code, _ := nc("MOVE", "/Photos (ana)", "", "Destination", e.ts.URL+"/remote.php/dav/files/kid/Ana"); code != 201 {
		t.Fatalf("MOVE (rename) = %d", code)
	}
	if got := top(); !got["Ana/"] || got["Photos%20%28ana%29/"] {
		t.Fatalf("after rename: %v", got)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "private", "ana", "Photos")); err != nil {
		t.Fatal("ana's folder was renamed")
	}
	// It can't go into a folder, nor take the name of kid's own folder.
	if code, _ := nc("MOVE", "/Ana", "", "Destination", e.ts.URL+"/remote.php/dav/files/kid/Photos/Ana"); code != 403 {
		t.Fatalf("MOVE into a folder = %d", code)
	}
	if code, _ := nc("MOVE", "/Ana", "", "Destination", e.ts.URL+"/remote.php/dav/files/kid/Photos"); code != 403 {
		t.Fatalf("MOVE over own folder = %d", code)
	}
	// Nothing goes over it.
	if code, _ := nc("MOVE", "/Photos", "", "Destination", e.ts.URL+"/remote.php/dav/files/kid/Ana"); code != 403 {
		t.Fatalf("MOVE over a shared folder = %d", code)
	}
	// Ana renaming her folder doesn't change kid's name for it.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "private", "dir": "ana", "from": "Photos", "to": "Pictures"}, 200)
	if code, body := nc("GET", "/Ana/a.jpg", ""); code != 200 || body != "ana" {
		t.Fatalf("after the owner renamed it: %d %q", code, body)
	}

	// Deleting it takes it off kid's top level, and leaves ana's files.
	if code, _ := nc("DELETE", "/Ana", ""); code != 204 {
		t.Fatalf("DELETE = %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "private", "ana", "Pictures", "a.jpg")); err != nil {
		t.Fatal("ana's files were deleted")
	}
	if got := top(); got["Ana/"] {
		t.Fatalf("still listed after DELETE: %v", got)
	}
	web := loginAs(e, "kid")
	var shared []sharedFolder
	json.Unmarshal(web.ok("GET", "/api/shared-with-me", nil, 200), &shared)
	if len(shared) != 2 || shared[0].Name != "Ana" || !shared[0].Hidden || shared[0].Owner != "ana" || shared[1].Name != "docs" {
		t.Fatalf("shared-with-me: %+v", shared)
	}
	web.ok("PATCH", "/api/shared-with-me", map[string]any{"disk": "private", "path": "ana/Pictures", "hidden": false}, 200)
	if got := top(); !got["Ana/"] {
		t.Fatalf("not back after showing it again: %v", got)
	}
	web.ok("PATCH", "/api/shared-with-me", map[string]any{"disk": "private", "path": "ana/Pictures", "name": "media"}, 409)
	web.ok("PATCH", "/api/shared-with-me", map[string]any{"disk": "private", "path": "ana/Pictures", "name": "Photos"}, 409)

	// Search answers with paths from the top level.
	if p := srvOf(e).appPath(&auth.User{ID: kid, Username: "kid", Role: "user"}, "private", "ana/Pictures/a.jpg"); p != "Ana/a.jpg" {
		t.Fatalf("appPath = %q", p)
	}

	// The web app lists the same disks.
	var dl []struct {
		Name string
		Top  bool
	}
	json.Unmarshal(web.ok("GET", "/api/disks", nil, 200), &dl)
	tops := map[string]bool{}
	for _, d := range dl {
		tops[d.Name] = d.Top
	}
	if !tops["media"] || tops["backup"] || tops["private"] {
		t.Fatalf("disks top: %v", tops)
	}

	// Admins don't see the home folders unless they ask to.
	if _, out := ncAdmin("PROPFIND", "/remote.php/dav/files/paulo/", "", "Depth", "1"); hrefs("paulo", out)["private/"] || !hrefs("paulo", out)["backup/"] {
		t.Fatalf("admin top level: %v", hrefs("paulo", out))
	}
	admin.ok("PATCH", "/api/me/settings", map[string]bool{"showHomes": true}, 200)
	if _, out := ncAdmin("PROPFIND", "/remote.php/dav/files/paulo/", "", "Depth", "1"); !hrefs("paulo", out)["private/"] {
		t.Fatalf("admin asked to see home folders: %v", hrefs("paulo", out))
	}
	web.ok("PATCH", "/api/me/settings", map[string]bool{"showHomes": true}, 403)
}
