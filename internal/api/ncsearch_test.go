package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// userWithAppPassword creates a user with the given disk access and returns
// an app password for them.
func userWithAppPassword(t *testing.T, e *env, admin *client, name string, access map[string]string) string {
	t.Helper()
	var u struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": name, "password": "another-long-pw"}, 200), &u)
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", u.ID), access, 200)
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": name, "password": "another-long-pw"}, 200)
	var ap struct{ Password string }
	json.Unmarshal(c.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &ap)
	return ap.Password
}

// A gallery query like the Nextcloud Android app's (unix timestamps).
const androidGallery = `<?xml version="1.0" encoding="UTF-8"?>
<d:searchrequest xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns">
 <d:basicsearch>
  <d:select><d:prop><oc:fileid/><d:displayname/><d:getcontenttype/><d:getetag/><d:getlastmodified/><d:resourcetype/><d:getcontentlength/><oc:permissions/><nc:has-preview/><oc:favorite/><nc:metadata-blurhash/></d:prop></d:select>
  <d:from><d:scope><d:href>/files/paulo</d:href><d:depth>infinity</d:depth></d:scope></d:from>
  <d:where><d:and>
   <d:or>
    <d:like><d:prop><d:getcontenttype/></d:prop><d:literal>image/%</d:literal></d:like>
    <d:like><d:prop><d:getcontenttype/></d:prop><d:literal>video/%</d:literal></d:like>
   </d:or>
   <d:gt><d:prop><d:getlastmodified/></d:prop><d:literal>LO</d:literal></d:gt>
   <d:lt><d:prop><d:getlastmodified/></d:prop><d:literal>HI</d:literal></d:lt>
  </d:and></d:where>
  <d:orderby><d:order><d:prop><d:getlastmodified/></d:prop><d:descending/></d:order></d:orderby>
  <d:limit><d:nresults>LIMIT</d:nresults></d:limit>
 </d:basicsearch>
</d:searchrequest>`

// A media query like the iOS app's (dates, scope in a folder, no folders).
const iosMedia = `<?xml version="1.0"?>
<d:searchrequest xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns">
<d:basicsearch><d:select><d:prop><d:displayname/><oc:id/><nc:has-preview/></d:prop></d:select>
<d:from><d:scope><d:href>/files/paulo/media/Photos</d:href><d:depth>infinity</d:depth></d:scope></d:from>
<d:orderby><d:order><d:prop><d:getlastmodified/></d:prop><d:ascending/></d:order></d:orderby>
<d:where><d:and><d:or>
<d:eq><d:prop><d:getcontenttype/></d:prop><d:literal>image/jpeg</d:literal></d:eq>
<d:eq><d:prop><d:getcontenttype/></d:prop><d:literal>image/heic</d:literal></d:eq>
<d:like><d:prop><d:getcontenttype/></d:prop><d:literal>video/%</d:literal></d:like></d:or>
<d:not><d:is-collection/></d:not>
<d:gte><d:prop><d:getlastmodified/></d:prop><d:literal>2019-06-01T00:00:00Z</d:literal></d:gte>
</d:and></d:where></d:basicsearch></d:searchrequest>`

var nameRe = regexp.MustCompile(`<d:displayname>([^<]*)</d:displayname>`)

func names(out string) []string {
	var n []string
	for _, m := range nameRe.FindAllStringSubmatch(out, -1) {
		n = append(n, m[1])
	}
	return n
}

func TestNextcloudSearch(t *testing.T) {
	e, admin, nc := ncEnv(t)
	files := map[string]string{ // path → date
		"media/Photos/2018/old.jpg":   "2018-05-01",
		"media/Photos/2020/beach.jpg": "2020-07-01",
		"media/Photos/2020/clip.mov":  "2020-07-02",
		"media/Photos/2021/kid.heic":  "2021-01-01",
		"media/Photos/2021/notes.txt": "2021-01-02",
		"media/Other/screen.png":      "2022-03-01",
		"private/secret.jpg":          "2022-04-01",
	}
	for p, d := range files {
		abs := filepath.Join(e.disks, filepath.FromSlash(p))
		writeFile(t, abs, []byte("x"))
		tm, _ := time.Parse("2006-01-02", d)
		os.Chtimes(abs, tm, tm)
	}
	writeFile(t, filepath.Join(e.disks, "media", ".browsy-trash", "x", "gone.jpg"), []byte("x"))
	for _, d := range []string{"media", "private", "backup"} {
		srvOf(e).Index.ScanDisk(context.Background(), d)
	}

	q := func(body string) (int, string) {
		return nc("SEARCH", "/remote.php/dav/", body, "Content-Type", "text/xml")
	}
	gallery := strings.NewReplacer("LO", "0", "HI", "2000000000", "LIMIT", "100").Replace(androidGallery)
	code, out := q(gallery)
	if code != 207 {
		t.Fatalf("SEARCH = %d %s", code, out)
	}
	got := strings.Join(names(out), ",")
	if got != "secret.jpg,screen.png,kid.heic,clip.mov,beach.jpg,old.jpg" {
		t.Fatalf("gallery = %s", got)
	}
	if !strings.Contains(out, "<oc:fileid>") || !strings.Contains(out, "<nc:has-preview>") || !strings.Contains(out, "<d:getcontenttype>image/heic</d:getcontenttype>") ||
		!strings.Contains(out, "/remote.php/dav/files/paulo/media/Photos/2020/beach.jpg") || !strings.Contains(out, "404 Not Found") {
		t.Fatalf("result properties: %s", out)
	}

	// Time window and paging.
	window := strings.NewReplacer("LO", "1577836800", "HI", "1640995200", "LIMIT", "2").Replace(androidGallery) // 2020 to 2022
	if _, out := q(window); strings.Join(names(out), ",") != "kid.heic,clip.mov" {
		t.Fatalf("window = %v", names(out))
	}
	paged := strings.Replace(window, "<d:nresults>2</d:nresults>", "<d:nresults>2</d:nresults><nc:firstresult>2</nc:firstresult>", 1)
	if _, out := q(paged); strings.Join(names(out), ",") != "beach.jpg" {
		t.Fatalf("page 2 = %v", names(out))
	}

	// iOS style: folder scope, exact types, ISO dates, ascending.
	if _, out := q(iosMedia); strings.Join(names(out), ",") != "beach.jpg,clip.mov,kid.heic" {
		t.Fatalf("ios = %v", names(out))
	}

	// Permissions: another user sees only the disks they can read.
	pw := userWithAppPassword(t, e, admin, "ana", map[string]string{"media": "read"})
	_, out = davReq(t, e, "SEARCH", "/remote.php/dav/", "ana", pw, strings.Replace(gallery, "/files/paulo", "/files/ana", 1))
	if n := names(out); len(n) != 5 || strings.Contains(out, "secret.jpg") || !strings.Contains(out, "<oc:permissions>RG</oc:permissions>") {
		t.Fatalf("ana sees %v", n)
	}
	if code, _ := davReq(t, e, "SEARCH", "/remote.php/dav/", "ana", pw, gallery); code != 403 {
		t.Fatalf("searching another user's files = %d", code)
	}

	// Favorites: none, and no error.
	if code, out := nc("REPORT", "/remote.php/dav/files/paulo/", `<oc:filter-files xmlns:oc="http://owncloud.org/ns"/>`); code != 207 || strings.Contains(out, "<d:response>") {
		t.Fatalf("REPORT = %d %s", code, out)
	}

	// PROPFIND reports the content type and previews too.
	if _, out := nc("PROPFIND", "/remote.php/dav/files/paulo/media/Photos/2021/", "", "Depth", "1"); !strings.Contains(out, "image/heic") || !strings.Contains(out, "has-preview") {
		t.Fatalf("PROPFIND props: %s", out)
	}
}

func TestNextcloudPreview(t *testing.T) {
	e, _, nc := ncEnv(t)
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 0x49, 0x48, 0x44, 0x52, 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 0x1f, 0x15, 0xc4, 0x89, 0, 0, 0, 0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0xf0, 0x1f, 0, 0x05, 0x00, 0x01, 0xff, 0x89, 0x99, 0x3d, 0x1d, 0, 0, 0, 0, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82}
	writeFile(t, filepath.Join(e.disks, "media", "dot.png"), png)
	writeFile(t, filepath.Join(e.disks, "private", "p.png"), png)
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	srvOf(e).Index.ScanDisk(context.Background(), "private")
	e1, _ := srvOf(e).Index.Lookup(context.Background(), 0, "media", "dot.png")

	if code, _ := davReq(t, e, "GET", "/index.php/core/preview?fileId=1&x=64&y=64", "", "", ""); code != 401 {
		t.Fatalf("anonymous preview = %d", code)
	}
	if code, _ := nc("GET", "/index.php/core/preview?fileId=999999&x=64&y=64", ""); code != 404 {
		t.Fatalf("unknown file = %d", code)
	}
	if !srvOf(e).Thumbs.Supported("a.png") {
		t.Skip("no thumbnail tools installed")
	}
	for _, p := range []string{
		"/index.php/core/preview?fileId=" + itoa(e1.ID) + "&x=256&y=256&a=1&mode=cover",
		"/index.php/core/preview.png?file=/media/dot.png&x=1024&y=1024",
		"/index.php/apps/files/api/v1/thumbnail/96/96/media/dot.png",
	} {
		code, out := nc("GET", p, "")
		if code != 200 || len(out) < 100 || out[0] != 0xff {
			t.Fatalf("%s = %d (%d bytes)", p, code, len(out))
		}
	}
}
