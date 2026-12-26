package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression tests for access bypasses found in the security review. A kid
// can write in family but must not reach family/sub/finance.

type secEnv struct {
	e          *env
	admin, kid *client
	kidID      int64
	media      string
}

const secretTax = "SECRETTAX!"

func secSetup(t *testing.T) *secEnv {
	t.Helper()
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	os.MkdirAll(filepath.Join(media, "family/sub/finance"), 0o755)
	os.MkdirAll(filepath.Join(media, "family/kid"), 0o755)
	writeFile(t, filepath.Join(media, "family/sub/finance/tax.pdf"), []byte(secretTax))
	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password"}, 200), &kid)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "family", "access": "write"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "family/sub/finance", "access": "none"}, 200)
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)
	return &secEnv{e, admin, c, kid.ID, media}
}

func (v *secEnv) taxIntact(t *testing.T) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(v.media, "family/sub/finance/tax.pdf")); err != nil || string(b) != secretTax {
		t.Fatalf("tax.pdf changed: %q %v", b, err)
	}
	if code, out := v.kid.do("GET", "/api/fs/raw?"+q("media", "family/kid/sub/finance/tax.pdf"), nil); code == 200 {
		t.Fatalf("kid reads the moved secret: %s", out)
	}
}

func TestSecSyncMoveNeedsTree(t *testing.T) {
	v := secSetup(t)
	code, _ := v.kid.do("POST", "/api/sync/move", map[string]string{"Disk": "media", "Path": "family/sub", "ToPath": "family/kid/sub"})
	if code < 400 {
		t.Fatalf("sync move of a folder with a closed subfolder = %d", code)
	}
	v.taxIntact(t)
}

func TestSecSyncMoveKeepsGrants(t *testing.T) {
	v := secSetup(t)
	os.MkdirAll(filepath.Join(v.media, "family/open/closed"), 0o755)
	writeFile(t, filepath.Join(v.media, "family/open/closed/x.txt"), []byte("x"))
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/open/closed", "access": "read"}, 200)
	// The admin moves it; the narrower grant goes with it.
	v.admin.ok("POST", "/api/sync/move", map[string]string{"Disk": "media", "Path": "family/open", "ToPath": "family/moved"}, 200)
	if code, _ := v.kid.do("DELETE", "/api/sync/file?"+q("media", "family/moved/closed/x.txt"), nil); code < 400 {
		t.Fatalf("read-only grant lost on move: delete = %d", code)
	}
}

func TestSecSyncDeleteNeedsTree(t *testing.T) {
	v := secSetup(t)
	if code, _ := v.kid.do("DELETE", "/api/sync/file?"+q("media", "family/sub"), nil); code < 400 {
		t.Fatalf("sync delete = %d", code)
	}
	v.taxIntact(t)
}

func TestSecOverwriteNeedsTree(t *testing.T) {
	v := secSetup(t)
	os.MkdirAll(filepath.Join(v.media, "family/kid/finance"), 0o755)
	code, _ := v.kid.do("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "destDisk": "media", "destDir": "family/sub", "names": []string{"finance"}, "conflict": "overwrite"})
	if code < 400 {
		t.Fatalf("overwrite of a closed folder = %d", code)
	}
	v.kid.waitJobs()
	v.taxIntact(t)
}

func TestSecUploadThroughSymlink(t *testing.T) {
	v := secSetup(t)
	os.Symlink("..", filepath.Join(v.media, "family/kid/parent"))
	code, out := v.kid.do("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "family/kid", "name": "parent/sub/finance/tax.pdf", "size": 5, "conflict": "overwrite"})
	if code < 400 {
		var up struct{ ID string }
		json.Unmarshal(out, &up)
		v.kid.do("PATCH", "/api/uploads/"+up.ID, []byte("PWNED"), "Upload-Offset", "0")
	}
	v.taxIntact(t)
}

func TestSecPrefixIsCaseExact(t *testing.T) {
	v := secSetup(t)
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "family", "name": "Sub"}, 200)
	v.kid.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "family", "from": "Sub", "to": "Sub2"}, 200)
	// Renaming "Sub" must not carry the grant on "sub/finance" away.
	if code, _ := v.kid.do("GET", "/api/fs/raw?"+q("media", "family/sub/finance/tax.pdf"), nil); code == 200 {
		t.Fatal("closed grant lost after renaming a folder that differs in case")
	}
}

func TestSecDAVServesActiveFilesSafely(t *testing.T) {
	e, _, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "x.html"), []byte("<script>alert(1)</script>"))
	writeFile(t, filepath.Join(e.disks, "media", "a.txt"), []byte("hi"))
	var ap struct{ Password string }
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	json.Unmarshal(c.ok("POST", "/api/me/app-passwords", map[string]string{"name": "t"}, 201), &ap)
	get := func(p string) *http.Response {
		req, _ := http.NewRequest("GET", e.ts.URL+"/remote.php/dav/files/paulo/media/"+p, nil)
		req.SetBasicAuth("paulo", ap.Password)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res
	}
	res := get("x.html")
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("html over DAV: %d %v", res.StatusCode, res.Header)
	}
	if res := get("a.txt"); res.Header.Get("Content-Security-Policy") == "" || strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("text over DAV: %v", res.Header)
	}
}
