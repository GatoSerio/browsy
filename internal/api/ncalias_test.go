package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Auto upload makes /Photos at the apps' top level: it lands in My files.
func TestNextcloudTopLevelGoesHome(t *testing.T) {
	e, admin, _ := ncEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	os.MkdirAll(filepath.Join(e.disks, "private", "kid"), 0o755)
	pw := userWithAppPassword(t, e, admin, "kid", map[string]string{"media": "read"})
	nc := func(method, p, body string, headers ...string) (int, string) {
		return davReq(t, e, method, "/remote.php/dav/files/kid"+p, "kid", pw, body, headers...)
	}
	home := filepath.Join(e.disks, "private", "kid")

	if code, _ := nc("MKCOL", "/Photos", ""); code != 201 {
		t.Fatalf("MKCOL /Photos = %d", code)
	}
	if code, _ := nc("PUT", "/Photos/a.jpg", "jpg"); code != 201 {
		t.Fatalf("PUT = %d", code)
	}
	if b, err := os.ReadFile(filepath.Join(home, "Photos", "a.jpg")); err != nil || string(b) != "jpg" {
		t.Fatalf("not in the home folder: %q %v", b, err)
	}
	// Listed at the top, beside the disks, and the top level takes new items.
	code, out := nc("PROPFIND", "/", "", "Depth", "1")
	for _, want := range []string{"<d:href>/remote.php/dav/files/kid/Photos/</d:href>", "<d:href>/remote.php/dav/files/kid/media/</d:href>", "<oc:permissions>GCK</oc:permissions>"} {
		if code != 207 || !strings.Contains(out, want) {
			t.Fatalf("top level lacks %s: %d %s", want, code, out)
		}
	}
	if code, out := nc("PROPFIND", "/Photos", "", "Depth", "1"); code != 207 || !strings.Contains(out, "/remote.php/dav/files/kid/Photos/a.jpg</d:href>") || !strings.Contains(out, "<oc:id>") {
		t.Fatalf("PROPFIND /Photos = %d %s", code, out)
	}
	if code, _ := nc("GET", "/Photos/a.jpg", ""); code != 200 {
		t.Fatalf("GET = %d", code)
	}
	// Chunked uploads (big videos) too.
	up := "/remote.php/dav/uploads/kid/auto-1"
	dest := e.ts.URL + "/remote.php/dav/files/kid/Photos/v.mp4"
	if code, _ := davReq(t, e, "MKCOL", up, "kid", pw, "", "Destination", dest); code != 201 {
		t.Fatalf("upload MKCOL = %d", code)
	}
	davReq(t, e, "PUT", up+"/1", "kid", pw, "video", "Destination", dest)
	if code, _ := davReq(t, e, "MOVE", up+"/.file", "kid", pw, "", "Destination", dest, "OC-Total-Length", "5"); code != 201 {
		t.Fatalf("assemble = %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "Photos", "v.mp4")); string(b) != "video" {
		t.Fatalf("chunked upload not home: %q", b)
	}
	// Moves and deletes act on the home folder.
	if code, _ := nc("MOVE", "/Photos/a.jpg", "", "Destination", e.ts.URL+"/remote.php/dav/files/kid/Photos/b.jpg"); code != 201 {
		t.Fatalf("MOVE = %d", code)
	}
	if code, _ := nc("DELETE", "/Photos/b.jpg", ""); code != 204 {
		t.Fatalf("DELETE = %d", code)
	}
	if _, err := os.Stat(filepath.Join(home, "Photos", "b.jpg")); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}
	// Disks keep their names: no home folder called media, and read-only stays read-only.
	if code, _ := nc("MKCOL", "/media/x", ""); code != 403 {
		t.Fatalf("MKCOL on a read-only disk = %d", code)
	}
	if code, _ := nc("MKCOL", "/private", ""); code < 400 {
		t.Fatalf("MKCOL over the homes disk = %d", code)
	}
	// The /dav network drive is unchanged.
	if code, _ := davReq(t, e, "MKCOL", "/dav/Other", "kid", pw, ""); code < 400 {
		t.Fatalf("/dav top-level MKCOL = %d", code)
	}
}

// Without home folders the top level stays read-only.
func TestNextcloudTopLevelWithoutHomes(t *testing.T) {
	e, admin, _ := ncEnv(t)
	pw := userWithAppPassword(t, e, admin, "kid", map[string]string{"media": "write"})
	if code, _ := davReq(t, e, "MKCOL", "/remote.php/dav/files/kid/Photos", "kid", pw, ""); code != 403 {
		t.Fatalf("MKCOL /Photos = %d", code)
	}
}
