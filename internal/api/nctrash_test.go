package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var trashHrefRe = regexp.MustCompile(`<d:href>(/remote\.php/dav/trashbin/paulo/trash/[^<]+)</d:href>`)

// The apps' Deleted files: list, restore, delete, empty.
func TestNextcloudTrash(t *testing.T) {
	e, _, nc := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "a.jpg"), []byte("a"))
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "b.txt"), []byte("bb"))
	writeFile(t, filepath.Join(e.disks, "media", "c.txt"), []byte("ccc"))
	for _, p := range []string{"/media/Trip/a.jpg", "/media/Trip/b.txt", "/media/c.txt"} {
		if code, _ := nc("DELETE", "/remote.php/dav/files/paulo"+p, ""); code != 204 {
			t.Fatalf("DELETE %s = %d", p, code)
		}
	}
	_, caps := nc("GET", "/ocs/v2.php/cloud/capabilities", "")
	if !strings.Contains(caps, `"undelete":true`) {
		t.Fatalf("capabilities: %s", caps)
	}
	code, out := nc("PROPFIND", "/remote.php/dav/trashbin/paulo/trash", "", "Depth", "1")
	if code != 207 || !strings.Contains(out, "<nc:trashbin-filename>a.jpg</nc:trashbin-filename>") ||
		!strings.Contains(out, "<nc:trashbin-original-location>media/Trip/a.jpg</nc:trashbin-original-location>") ||
		!strings.Contains(out, "<d:getcontentlength>3</d:getcontentlength>") || !strings.Contains(out, "<nc:trashbin-deletion-time>") {
		t.Fatalf("trash listing = %d %s", code, out)
	}
	hrefs := map[string]string{}
	for _, m := range trashHrefRe.FindAllStringSubmatch(out, -1) {
		name := m[1][strings.LastIndex(m[1], "/")+1:]
		hrefs[name[:strings.Index(name, ".d")]] = m[1]
	}
	if len(hrefs) != 3 {
		t.Fatalf("items = %v", hrefs)
	}
	// Restore.
	if code, _ := nc("MOVE", hrefs["a.jpg"], "", "Destination", e.ts.URL+"/remote.php/dav/trashbin/paulo/restore/x"); code != 201 {
		t.Fatalf("restore = %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(e.disks, "media", "Trip", "a.jpg")); string(b) != "a" {
		t.Fatal("not restored")
	}
	// Moving anywhere but restore is refused.
	if code, _ := nc("MOVE", hrefs["b.txt"], "", "Destination", e.ts.URL+"/remote.php/dav/files/paulo/media/b.txt"); code != 403 {
		t.Fatalf("move out of the trash = %d", code)
	}
	// Delete one for good, then empty the rest.
	if code, _ := nc("DELETE", hrefs["b.txt"], ""); code != 204 {
		t.Fatalf("delete = %d", code)
	}
	if _, out := nc("PROPFIND", "/remote.php/dav/trashbin/paulo/trash", "", "Depth", "1"); strings.Contains(out, ">b.txt<") || !strings.Contains(out, ">c.txt<") {
		t.Fatalf("after delete: %s", out)
	}
	if code, _ := nc("DELETE", "/remote.php/dav/trashbin/paulo/trash", ""); code != 204 {
		t.Fatalf("empty = %d", code)
	}
	if _, out := nc("PROPFIND", "/remote.php/dav/trashbin/paulo/trash", "", "Depth", "1"); strings.Contains(out, "trashbin-filename") {
		t.Fatalf("not emptied: %s", out)
	}
	// Someone else's trash bin is not reachable.
	if code, _ := nc("PROPFIND", "/remote.php/dav/trashbin/kid/trash", "", "Depth", "1"); code != 403 {
		t.Fatalf("other user's trash = %d", code)
	}
}

// Unknown Nextcloud addresses answer "not found", and the profile has the space.
func TestNextcloudUnknownAndProfile(t *testing.T) {
	e, _, nc := ncEnv(t)
	srvOf(e).Cfg.HomesDisk = "media"
	os.MkdirAll(filepath.Join(e.disks, "media", "paulo"), 0o755)
	for _, p := range []string{"/ocs/v2.php/apps/notifications/api/v2/push", "/ocs/v1.php/apps/activity/api/v2/activity"} {
		code, out := nc("GET", p, "")
		if code != 404 || !strings.Contains(out, `"statuscode":998`) {
			t.Errorf("%s = %d %s", p, code, out)
		}
	}
	if code, out := nc("GET", "/index.php/avatar/paulo/128", ""); code != 404 || strings.Contains(out, "<html") {
		t.Errorf("avatar = %d %s", code, out)
	}
	code, out := nc("GET", "/ocs/v2.php/cloud/users/paulo?format=json", "")
	if code != 200 || !strings.Contains(out, `"id":"paulo"`) || !strings.Contains(out, `"quota":-3`) || strings.Contains(out, `"total":-3`) {
		t.Fatalf("profile = %d %s", code, out)
	}
	if code, _ := nc("GET", "/ocs/v2.php/cloud/users/kid", ""); code != 404 {
		t.Fatalf("someone else's profile = %d", code)
	}
	// The login pages still work.
	if code, _ := nc("POST", "/index.php/login/v2", ""); code != 200 {
		t.Fatalf("login start = %d", code)
	}
}
