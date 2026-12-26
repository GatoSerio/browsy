package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var fileIDRe = regexp.MustCompile(`<oc:fileid>(\d+)</oc:fileid>`)
var versionHrefRe = regexp.MustCompile(`<d:href>(/remote\.php/dav/versions/paulo/versions/\d+/[^<]+)</d:href>`)

// The apps' Versions list: list, open and restore.
func TestNextcloudVersions(t *testing.T) {
	e, _, nc := ncEnv(t)
	file := filepath.Join(e.disks, "media", "docs", "notes.txt")
	writeFile(t, file, []byte("one"))
	for _, body := range []string{"two!", "three"} {
		if code, _ := nc("PUT", "/remote.php/dav/files/paulo/media/docs/notes.txt", body); code >= 300 {
			t.Fatalf("PUT = %d", code)
		}
	}
	_, caps := nc("GET", "/ocs/v2.php/cloud/capabilities", "")
	if !strings.Contains(caps, `"versioning":true`) {
		t.Fatalf("capabilities: %s", caps)
	}
	_, out := nc("PROPFIND", "/remote.php/dav/files/paulo/media/docs/notes.txt", "", "Depth", "0")
	m := fileIDRe.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no file id: %s", out)
	}
	code, out := nc("PROPFIND", "/remote.php/dav/versions/paulo/versions/"+m[1], "", "Depth", "1")
	hrefs := versionHrefRe.FindAllStringSubmatch(out, -1)
	if code != 207 || len(hrefs) != 2 || !strings.Contains(out, "<d:getcontentlength>4</d:getcontentlength>") || !strings.Contains(out, "<nc:version-author>paulo</nc:version-author>") {
		t.Fatalf("versions = %d %s", code, out)
	}
	oldest := hrefs[1][1] // newest first: "one"
	if code, body := nc("GET", oldest, ""); code != 200 || body != "one" {
		t.Fatalf("GET version = %d %q", code, body)
	}
	if code, _ := nc("MOVE", oldest, "", "Destination", e.ts.URL+"/remote.php/dav/versions/paulo/restore/target"); code != 201 {
		t.Fatalf("restore = %d", code)
	}
	if b, _ := os.ReadFile(file); string(b) != "one" {
		t.Fatalf("restored = %q", b)
	}
	// A file ID this user can't open is not found.
	if code, _ := nc("PROPFIND", "/remote.php/dav/versions/paulo/versions/999999", "", "Depth", "1"); code != 404 {
		t.Fatalf("unknown id = %d", code)
	}
}
