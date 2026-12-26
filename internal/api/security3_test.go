package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Regression tests for leaks from closed folders found in the security
// review. As in security_test.go, the kid can write in family but not see
// family/sub/finance.

func TestSecSyncListHidesClosedFolders(t *testing.T) {
	v := secSetup(t)
	srvOf(v.e).Index.ScanDisk(context.Background(), "media")
	out := v.kid.ok("GET", "/api/sync/list?disk=media&under=family", nil, 200)
	if strings.Contains(string(out), "finance") || !strings.Contains(string(out), "family/kid") {
		t.Fatalf("sync list = %s", out)
	}
	if code, _ := v.kid.do("GET", "/api/sync/list?disk=media", nil); code < 400 {
		t.Fatalf("listing a disk the kid can't read = %d", code)
	}
}

func TestSecCompareAndPropertiesHideClosedFolders(t *testing.T) {
	v := secSetup(t)
	srvOf(v.e).Index.ScanDisk(context.Background(), "media")
	if code, out := v.kid.do("GET", "/api/compare/dir?adisk=media&apath=family/sub&bdisk=media&bpath=family/kid", nil); code < 400 {
		t.Fatalf("compare = %d %s", code, out)
	}
	var st FileStatJSON
	json.Unmarshal(v.kid.ok("GET", "/api/fs/stat?"+q("media", "family/sub"), nil, 200), &st)
	if st.Counted == nil || *st.Counted || st.Files != 0 {
		t.Fatalf("stat = %+v", st)
	}
	var open FileStatJSON
	json.Unmarshal(v.kid.ok("GET", "/api/fs/stat?"+q("media", "family/kid"), nil, 200), &open)
	if open.Counted != nil {
		t.Fatalf("an open folder was not counted: %+v", open)
	}
}

type FileStatJSON struct {
	Files   int64
	Counted *bool
}

func TestSecRestoreAndCopyKeepDenials(t *testing.T) {
	v := secSetup(t)
	// Deleted, a new folder made with the same name, then restored: it
	// comes back as "sub (1)" and must stay closed.
	v.admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "family", "names": []string{"sub"}}, 200)
	os.MkdirAll(filepath.Join(v.media, "family/sub"), 0o755)
	var trash []struct{ ID string }
	json.Unmarshal(v.admin.ok("GET", "/api/trash", nil, 200), &trash)
	v.admin.ok("POST", "/api/trash/restore", map[string]any{"ids": []string{trash[0].ID}}, 200)
	if code, _ := v.kid.do("GET", "/api/fs/raw?"+q("media", "family/sub (1)/finance/tax.pdf"), nil); code == 200 {
		t.Fatal("restored under a new name, the closed folder opened")
	}
	// A copy stays closed to the kid too.
	v.admin.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family", "destDisk": "media", "destDir": "family/kid", "names": []string{"sub (1)"}}, 202)
	v.admin.waitJobs()
	if _, err := os.Stat(filepath.Join(v.media, "family/kid/sub (1)/finance/tax.pdf")); err != nil {
		t.Fatal("not copied")
	}
	if code, _ := v.kid.do("GET", "/api/fs/raw?"+q("media", "family/kid/sub (1)/finance/tax.pdf"), nil); code == 200 {
		t.Fatal("the copy of a closed folder is open")
	}
}

func TestSecEventsSkipClosedFolders(t *testing.T) {
	v := secSetup(t)
	req, _ := http.NewRequest("GET", v.e.ts.URL+"/api/events", nil)
	res, err := v.kid.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data:") {
				lines <- sc.Text()
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	s := srvOf(v.e)
	s.changed("media", "family/sub/finance")
	s.changed("media", "family/kid")
	select {
	case l := <-lines:
		if strings.Contains(l, "finance") || !strings.Contains(l, "family/kid") {
			t.Fatalf("event = %s", l)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event for an open folder")
	}
}

func TestSecShareLinksFollowAndEnd(t *testing.T) {
	e, admin, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "a.txt"), []byte("hi"))
	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "a.txt", "password": "share-pass"}, 201), &sh)
	anon := e.client()
	// Behind a password: nothing about the item or who shared it.
	if out := string(anon.ok("GET", "/api/s/"+sh.Token+"/", nil, 200)); strings.Contains(out, "a.txt") || strings.Contains(out, "paulo") {
		t.Fatalf("locked share info = %s", out)
	}
	anon.ok("POST", "/api/s/"+sh.Token+"/unlock", map[string]string{"password": "share-pass"}, 200)
	// Renamed: the link follows.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "", "from": "a.txt", "to": "b.txt"}, 200)
	if out := string(anon.ok("GET", "/api/s/"+sh.Token+"/", nil, 200)); !strings.Contains(out, "b.txt") {
		t.Fatalf("after rename = %s", out)
	}
	// Deleted, and something new put at the same path: the link has ended.
	admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "", "names": []string{"b.txt"}}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "b.txt"), []byte("something else"))
	if code, out := anon.do("GET", "/api/s/"+sh.Token+"/raw", nil); code == 200 {
		t.Fatalf("a deleted item's link shows its replacement: %s", out)
	}
}

func TestSecFavoritesFollowLinksSafely(t *testing.T) {
	v := secSetup(t)
	os.Symlink("..", filepath.Join(v.media, "family/kid/parent"))
	var ap struct{ Password string }
	json.Unmarshal(v.kid.ok("POST", "/api/me/app-passwords", map[string]string{"name": "L"}, 201), &ap)
	body := `<?xml version="1.0"?><d:propertyupdate xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:set><d:prop><oc:favorite>1</oc:favorite></d:prop></d:set></d:propertyupdate>`
	code, _ := davReq(t, v.e, "PROPPATCH", "/remote.php/dav/files/kid/media/family/kid/parent/sub/finance/tax.pdf", "kid", ap.Password, body)
	if code != 404 {
		t.Fatalf("starring a closed file through a link = %d", code)
	}
	if out := string(v.kid.ok("GET", "/api/favorites", nil, 200)); strings.Contains(out, "tax.pdf") {
		t.Fatalf("favorites = %s", out)
	}
}
