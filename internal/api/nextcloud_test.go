package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// ncEnv sets up an admin with an app password and returns a request helper
// for the Nextcloud endpoints.
func ncEnv(t *testing.T) (*env, *client, func(method, path, body string, headers ...string) (int, string)) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var ap struct{ Password string }
	json.Unmarshal(admin.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Laptop"}, 201), &ap)
	return e, admin, func(method, path, body string, headers ...string) (int, string) {
		return davReq(t, e, method, path, "paulo", ap.Password, body, headers...)
	}
}

var etagRe = regexp.MustCompile(`getetag[^>]*>([^<]+)<`)

func folderETag(t *testing.T, nc func(string, string, string, ...string) (int, string), path string) string {
	t.Helper()
	code, out := nc("PROPFIND", path, "", "Depth", "0")
	m := etagRe.FindStringSubmatch(out)
	if code != 207 || m == nil {
		t.Fatalf("PROPFIND %s = %d %s", path, code, out)
	}
	return m[1]
}

func TestNextcloudBasics(t *testing.T) {
	e, _, nc := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "a", "b", "c.txt"), []byte("hello"))
	srvOf(e).Index.ScanDisk(context.Background(), "media")

	if code, out := davReq(t, e, "GET", "/status.php", "", "", ""); code != 200 || !strings.Contains(out, `"installed":true`) {
		t.Fatalf("status.php = %d %s", code, out)
	}
	if code, out := nc("GET", "/ocs/v2.php/cloud/capabilities?format=json", ""); code != 200 || !strings.Contains(out, `"chunking":"1.0"`) {
		t.Fatalf("capabilities = %d %s", code, out)
	}
	if code, out := nc("GET", "/ocs/v1.php/cloud/user?format=json", ""); code != 200 || !strings.Contains(out, `"id":"paulo"`) {
		t.Fatalf("user = %d %s", code, out)
	}
	if code, _ := davReq(t, e, "PROPFIND", "/remote.php/dav/files/paulo/", "paulo", "a-long-password", ""); code != 401 {
		t.Fatalf("account password accepted: %d", code)
	}
	if code, _ := nc("PROPFIND", "/remote.php/dav/files/someone/", "", "Depth", "0"); code != 403 {
		t.Fatalf("another user's folder: %d", code)
	}

	// IDs and permissions.
	code, out := nc("PROPFIND", "/remote.php/dav/files/paulo/media/a/b/", "", "Depth", "1")
	if code != 207 || !strings.Contains(out, "ocbrowsy") || !strings.Contains(out, "GDNVW") || !strings.Contains(out, "GDNVCK") {
		t.Fatalf("listing = %d %s", code, out)
	}

	// A change deep down changes every folder ETag above it, and only those.
	root := folderETag(t, nc, "/remote.php/dav/files/paulo/")
	disk := folderETag(t, nc, "/remote.php/dav/files/paulo/media/")
	a := folderETag(t, nc, "/remote.php/dav/files/paulo/media/a/")
	backup := folderETag(t, nc, "/remote.php/dav/files/paulo/backup/")
	if code, _ := nc("PUT", "/remote.php/dav/files/paulo/media/a/b/new.txt", "x", "X-OC-MTime", "1577934245"); code != 201 {
		t.Fatalf("PUT = %d", code)
	}
	if folderETag(t, nc, "/remote.php/dav/files/paulo/") == root || folderETag(t, nc, "/remote.php/dav/files/paulo/media/") == disk ||
		folderETag(t, nc, "/remote.php/dav/files/paulo/media/a/") == a {
		t.Fatal("folder ETags did not change after a change below them")
	}
	if folderETag(t, nc, "/remote.php/dav/files/paulo/backup/") != backup {
		t.Fatal("an unrelated folder's ETag changed")
	}
	if fi, err := os.Stat(filepath.Join(e.disks, "media", "a", "b", "new.txt")); err != nil || fi.ModTime().Unix() != 1577934245 {
		t.Fatalf("X-OC-MTime not applied: %v %v", fi, err)
	}

	// Conditional upload: a stale ETag is refused.
	if code, _ := nc("PUT", "/remote.php/dav/files/paulo/media/a/b/c.txt", "changed", "If-Match", `"1-1"`); code != 412 {
		t.Fatalf("stale If-Match = %d", code)
	}
}

func TestNextcloudChunkedUpload(t *testing.T) {
	e, _, nc := ncEnv(t)
	up := "/remote.php/dav/uploads/paulo/web-file-upload-123"
	dest := e.ts.URL + "/remote.php/dav/files/paulo/media/big.bin"
	if code, _ := nc("MKCOL", up, "", "Destination", dest); code != 201 {
		t.Fatalf("MKCOL = %d", code)
	}
	// Chunks arrive out of order; names are numbers.
	for _, c := range [][2]string{{"2", "world"}, {"1", "hello "}} {
		if code, _ := nc("PUT", up+"/"+c[0], c[1], "Destination", dest); code != 201 {
			t.Fatalf("chunk %s = %d", c[0], code)
		}
	}
	if code, out := nc("PROPFIND", up, "", "Depth", "1"); code != 207 || !strings.Contains(out, "getcontentlength>6<") {
		t.Fatalf("chunk listing = %d %s", code, out)
	}
	code, _ := nc("MOVE", up+"/.file", "", "Destination", dest, "OC-Total-Length", "11", "X-OC-MTime", "1577934245")
	if code != 201 {
		t.Fatalf("assemble = %d", code)
	}
	b, err := os.ReadFile(filepath.Join(e.disks, "media", "big.bin"))
	if err != nil || string(b) != "hello world" {
		t.Fatalf("assembled %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(e.disks, "media", ".browsy-tmp", "nc-1-web-file-upload-123")); !os.IsNotExist(err) {
		t.Fatal("chunks left behind")
	}
	// A wrong total keeps the file unchanged.
	nc("MKCOL", up, "", "Destination", dest)
	nc("PUT", up+"/1", "short", "Destination", dest)
	if code, _ := nc("MOVE", up+"/.file", "", "Destination", dest, "OC-Total-Length", "99"); code != 400 {
		t.Fatalf("short upload = %d", code)
	}
	// Uploads can't escape the user's files.
	if code, _ := nc("MOVE", up+"/.file", "", "Destination", e.ts.URL+"/remote.php/dav/files/paulo/media/../../x"); code == 201 {
		t.Fatal("escaped the disk")
	}
}

func TestNextcloudLoginFlow(t *testing.T) {
	e, admin, _ := ncEnv(t)
	req, _ := http.NewRequest("POST", e.ts.URL+"/index.php/login/v2", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) mirall/3.14.1 (Nextcloud)")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var start struct {
		Poll  struct{ Token, Endpoint string }
		Login string
	}
	json.NewDecoder(res.Body).Decode(&start)
	res.Body.Close()
	poll := func() (int, map[string]string) {
		res, err := http.PostForm(start.Poll.Endpoint, url.Values{"token": {start.Poll.Token}})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out map[string]string
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	if code, _ := poll(); code != 404 {
		t.Fatalf("poll before approval = %d", code)
	}
	login := start.Login[strings.LastIndex(start.Login, "/")+1:]
	if code, _ := e.client().do("GET", "/api/client-login/"+login, nil); code != 401 {
		t.Fatalf("info without a session = %d", code)
	}
	if out := admin.ok("GET", "/api/client-login/"+login, nil, 200); !strings.Contains(string(out), "Nextcloud desktop (Macintosh)") {
		t.Fatalf("info = %s", out)
	}
	if out := admin.ok("POST", "/api/client-login/"+login, map[string]string{"name": "My Mac"}, 200); strings.Contains(string(out), "appLink") {
		t.Fatalf("desktop app got an Android link: %s", out)
	}
	code, creds := poll()
	if code != 200 || creds["loginName"] != "paulo" || creds["appPassword"] == "" {
		t.Fatalf("poll = %d %v", code, creds)
	}
	if code, _ := poll(); code != 404 {
		t.Fatal("the password was handed out twice")
	}
	if code, _ := davReq(t, e, "PROPFIND", "/remote.php/dav/files/paulo/", "paulo", creds["appPassword"], "", "Depth", "0"); code != 207 {
		t.Fatalf("new app password = %d", code)
	}
	// Removing the account in the app revokes its password.
	if code, _ := davReq(t, e, "DELETE", "/ocs/v2.php/core/apppassword", "paulo", creds["appPassword"], ""); code != 200 {
		t.Fatalf("revoke = %d", code)
	}
	if code, _ := davReq(t, e, "PROPFIND", "/remote.php/dav/files/paulo/", "paulo", creds["appPassword"], "", "Depth", "0"); code != 401 {
		t.Fatalf("revoked password still works: %d", code)
	}
}

// Changing who can use a folder changes the ETags above it, so the app lists
// those folders again and drops (or adds) what changed.
func TestNextcloudGrantChangeETags(t *testing.T) {
	e, admin, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "Family", "Finance", "tax.pdf"), []byte("tax"))
	writeFile(t, filepath.Join(e.disks, "media", "Family", "Photos", "a.jpg"), []byte("jpg"))
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	pw := userWithAppPassword(t, e, admin, "kid", map[string]string{"media": "write"})
	var users []struct {
		ID       int64
		Username string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	var kid int64
	for _, u := range users {
		if u.Username == "kid" {
			kid = u.ID
		}
	}
	nc := func(method, path, body string, headers ...string) (int, string) {
		return davReq(t, e, method, path, "kid", pw, body, headers...)
	}
	base := "/remote.php/dav/files/kid/"
	before := map[string]string{}
	for _, p := range []string{"", "media/", "media/Family/", "media/Family/Photos/"} {
		before[p] = folderETag(t, nc, base+p)
	}
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid, "disk": "media", "path": "Family/Finance", "access": "none"}, 200)
	for _, p := range []string{"", "media/", "media/Family/"} {
		if folderETag(t, nc, base+p) == before[p] {
			t.Errorf("ETag of %q didn't change when Finance was taken away", p)
		}
	}
	if folderETag(t, nc, base+"media/Family/Photos/") != before["media/Family/Photos/"] {
		t.Error("an unrelated folder's ETag changed")
	}
	if _, out := nc("PROPFIND", base+"media/Family/", "", "Depth", "1"); strings.Contains(out, "Finance") {
		t.Fatalf("Finance still listed: %s", out)
	}
}

// "Share → link" in the Nextcloud apps makes a Browsy share link.
func TestNextcloudShareLinks(t *testing.T) {
	e, admin, nc := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "a.jpg"), []byte("jpg"))
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "b.jpg"), []byte("jpg2"))
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	const api = "/ocs/v2.php/apps/files_sharing/api/v1/shares"
	form := "Content-Type"
	type ocsShare struct {
		ID         string
		ShareType  int `json:"share_type"`
		Path       string
		URL        string
		Token      string
		Expiration *string
		ShareWith  *string `json:"share_with"`
		Label      string
		ItemType   string `json:"item_type"`
	}
	type ocsResp struct {
		OCS struct {
			Meta struct {
				StatusCode int
				Message    string
			}
			Data json.RawMessage
		}
	}
	call := func(method, path, body string, want int) json.RawMessage {
		t.Helper()
		code, out := nc(method, path, body, form, "application/x-www-form-urlencoded", "OCS-APIRequest", "true")
		if code != want {
			t.Fatalf("%s %s = %d %s", method, path, code, out)
		}
		var r ocsResp
		json.Unmarshal([]byte(out), &r)
		return r.OCS.Data
	}

	// The capabilities announce links only.
	_, caps := nc("GET", "/ocs/v2.php/cloud/capabilities", "")
	if !strings.Contains(caps, `"api_enabled":true`) || !strings.Contains(caps, `"upload":false`) {
		t.Fatalf("capabilities: %s", caps)
	}
	// Items the user can read are shareable (R).
	if _, out := nc("PROPFIND", "/remote.php/dav/files/paulo/media/Trip/", "", "Depth", "0"); !strings.Contains(out, ">RGDNVCK</oc:permissions>") {
		t.Fatalf("permissions: %s", out)
	}

	var sh ocsShare
	json.Unmarshal(call("POST", api, "path=%2Fmedia%2FTrip&shareType=3&permissions=1&label=Trip+photos", 200), &sh)
	if sh.ShareType != 3 || sh.Path != "/media/Trip" || sh.ItemType != "folder" || sh.Label != "Trip photos" || !strings.HasSuffix(sh.URL, "/s/"+sh.Token) {
		t.Fatalf("created %+v", sh)
	}
	// It is a normal Browsy share link: it opens, and the web app lists it.
	if code, _ := davReq(t, e, "GET", "/api/s/"+sh.Token, "", "", ""); code != 200 {
		t.Fatalf("public link = %d", code)
	}
	if out := admin.ok("GET", "/api/shares", nil, 200); !strings.Contains(string(out), sh.Token) {
		t.Fatal("not under Share links")
	}
	// Marked as shared in listings.
	if _, out := nc("PROPFIND", "/remote.php/dav/files/paulo/media/", `<d:propfind xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:prop><oc:share-types/></d:prop></d:propfind>`, "Depth", "1"); !strings.Contains(out, ">3</oc:share-type>") || strings.Contains(out, "Internal Server Error") || strings.Contains(out, "escape") {
		t.Fatalf("share-types: %s", out)
	}

	// Password and expiry.
	day := time.Now().AddDate(0, 0, 7).Format("2006-01-02")
	json.Unmarshal(call("PUT", api+"/"+sh.ID, "password=short", 400), &sh)
	json.Unmarshal(call("PUT", api+"/"+sh.ID, "password=a-long-secret", 200), &sh)
	json.Unmarshal(call("PUT", api+"/"+sh.ID, "expireDate="+day, 200), &sh)
	if sh.ShareWith == nil || sh.Expiration == nil || !strings.HasPrefix(*sh.Expiration, day) {
		t.Fatalf("updated %+v", sh)
	}
	call("PUT", api+"/"+sh.ID, "expireDate=2001-01-01", 400)

	// Listing for an item, and for the items in a folder.
	call("POST", api, "path=%2Fmedia%2FTrip%2Fa.jpg&shareType=3", 200)
	var list []ocsShare
	json.Unmarshal(call("GET", api+"?path=%2Fmedia%2FTrip&reshares=true", "", 200), &list)
	if len(list) != 1 || list[0].Path != "/media/Trip" {
		t.Fatalf("item shares = %+v", list)
	}
	json.Unmarshal(call("GET", api+"?path=%2Fmedia%2FTrip&subfiles=true", "", 200), &list)
	if len(list) != 1 || list[0].Path != "/media/Trip/a.jpg" {
		t.Fatalf("subfile shares = %+v", list)
	}
	json.Unmarshal(call("GET", api+"?shared_with_me=true", "", 200), &list)
	if len(list) != 0 {
		t.Fatal("shared with me should be empty")
	}

	// Links are read-only; only what is in My files is shared with people; not other people's shares.
	call("POST", api, "path=%2Fmedia%2FTrip&shareType=0&shareWith=ana", 403)
	call("POST", api, "path=%2Fmedia%2FTrip&shareType=3&publicUpload=true", 403)
	call("POST", api, "path=%2Fmedia%2Fnope&shareType=3", 404)
	pw := userWithAppPassword(t, e, admin, "ana", map[string]string{"media": "read"})
	if code, _ := davReq(t, e, "DELETE", api+"/"+sh.ID, "ana", pw, ""); code != 404 {
		t.Fatalf("ana deleting paulo's share = %d", code)
	}

	call("DELETE", api+"/"+sh.ID, "", 200)
	if code, _ := davReq(t, e, "GET", "/api/s/"+sh.Token, "", "", ""); code == 200 {
		t.Fatal("deleted link still opens")
	}
}

// The Android app gets its nc://login/ address, which closes the popup.
func TestNextcloudAndroidLink(t *testing.T) {
	e, admin, _ := ncEnv(t)
	req, _ := http.NewRequest("POST", e.ts.URL+"/index.php/login/v2", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Android) Nextcloud-android/33.0.0")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var start struct{ Login string }
	json.NewDecoder(res.Body).Decode(&start)
	res.Body.Close()
	login := start.Login[strings.LastIndex(start.Login, "/")+1:]
	var out struct{ AppLink string }
	json.Unmarshal(admin.ok("POST", "/api/client-login/"+login, map[string]string{"name": "Phone"}, 200), &out)
	prefix := "nc://login/server:" + url.QueryEscape(e.ts.URL) + "&user:paulo&password:"
	if !strings.HasPrefix(out.AppLink, prefix) || len(out.AppLink) == len(prefix) {
		t.Fatalf("appLink = %q", out.AppLink)
	}
}

// Behind a proxy that doesn't say it uses HTTPS, a *.ts.net address is still
// given to the app as https://, or its polling goes nowhere.
func TestNextcloudFlowTSNetIsHTTPS(t *testing.T) {
	e, _, _ := ncEnv(t)
	req, _ := http.NewRequest("POST", e.ts.URL+"/index.php/login/v2", nil)
	req.Host = "nuc.tail1234.ts.net"
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var start struct {
		Poll  struct{ Endpoint string }
		Login string
	}
	json.NewDecoder(res.Body).Decode(&start)
	res.Body.Close()
	if start.Poll.Endpoint != "https://nuc.tail1234.ts.net/index.php/login/v2/poll" || !strings.HasPrefix(start.Login, "https://nuc.tail1234.ts.net/") {
		t.Fatalf("start = %+v", start)
	}
}

// The Android app checks the top folder with HEAD while logging in and
// stays on its waiting screen unless the answer is 200.
func TestNextcloudHeadFolder(t *testing.T) {
	e, admin, _ := ncEnv(t)
	pw := userWithAppPassword(t, e, admin, "kid", map[string]string{"media": "write"})
	for _, p := range []string{"/remote.php/dav/files/kid/", "/remote.php/webdav/", "/remote.php/dav/files/kid/media/"} {
		for _, m := range []string{"HEAD", "GET"} {
			if code, _ := davReq(t, e, m, p, "kid", pw, ""); code != 200 {
				t.Errorf("%s %s = %d", m, p, code)
			}
		}
	}
	if code, _ := davReq(t, e, "HEAD", "/remote.php/dav/files/kid/", "kid", "wrong", ""); code != 401 {
		t.Errorf("HEAD with a wrong password = %d", code)
	}
}

// Listings use Nextcloud's own prefixes (d:, oc:, nc:), declared on the
// root: the iOS app looks properties up by those literal names.
func TestNextcloudPropfindPrefixes(t *testing.T) {
	e, admin, _ := ncEnv(t)
	pw := userWithAppPassword(t, e, admin, "kid", map[string]string{"media": "write"})
	body := `<?xml version="1.0"?><d:propfind xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns"><d:prop><d:resourcetype/><oc:id/><oc:permissions/><nc:has-preview/></d:prop></d:propfind>`
	code, out := davReq(t, e, "PROPFIND", "/remote.php/dav/files/kid", "kid", pw, body, "Depth", "1")
	if code != 207 {
		t.Fatalf("PROPFIND = %d", code)
	}
	for _, want := range []string{
		`<d:multistatus xmlns:d="DAV:"`, `xmlns:oc="http://owncloud.org/ns"`,
		`<d:response><d:href>/remote.php/dav/files/kid/</d:href>`, `<d:href>/remote.php/dav/files/kid/media/</d:href>`,
		`<d:resourcetype><d:collection/></d:resourcetype>`, `<oc:id>`, `<oc:permissions>`, `<nc:has-preview>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	if strings.Contains(out, "<D:") || strings.Contains(out, `xmlns="`) {
		t.Errorf("webdav package prefixes left: %s", out)
	}
	// The /dav network drive is unchanged.
	if _, out := davReq(t, e, "PROPFIND", "/dav/", "kid", pw, "", "Depth", "0"); !strings.Contains(out, "<D:multistatus") {
		t.Errorf("/dav changed: %s", out)
	}
}
