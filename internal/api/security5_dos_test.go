package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Regression tests for denial-of-service findings: unfinished uploads,
// archive extraction, WebDAV locks, slow bodies, Nextcloud search and
// anonymous login-flow slots.

// dosTreeBytes adds up the files below dir (staging records aside).
func dosTreeBytes(dir string) int64 {
	var n int64
	filepath.Walk(dir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && fi.Name() != ncDestFile {
			n += fi.Size()
		}
		return nil
	})
	return n
}

// dosQuotaUser makes ana with the given limits in a homes setup.
func dosQuotaUser(t *testing.T, limits map[string]any) (*env, *client) {
	t.Helper()
	e := newEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw", "limits": limits}, 200)
	ana := loginAs(e, "ana")
	ana.ok("GET", "/api/me", nil, 200) // makes her home folder
	return e, ana
}

// M4: an unfinished upload's declared size counts as used, so many open
// uploads can't store more than the space limit.
func TestDosOpenUploadsCountAgainstQuota(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 10000})
	var ids []string
	accepted := 0
	for i := 0; i < 20; i++ {
		code, out := ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": fmt.Sprintf("f%d.bin", i), "size": 4000})
		if code != 200 {
			if code != 507 {
				t.Fatalf("create %d = %d %s", i, code, out)
			}
			continue
		}
		accepted++
		var up struct{ ID string }
		json.Unmarshal(out, &up)
		ids = append(ids, up.ID)
		ana.do("PATCH", "/api/uploads/"+up.ID, []byte(strings.Repeat("z", 3999)), "Upload-Offset", "0")
	}
	if accepted != 2 {
		t.Fatalf("%d uploads of 4000 bytes started with a 10000-byte limit", accepted)
	}
	if n := dosTreeBytes(filepath.Join(e.disks, "private")); n > 10000 {
		t.Fatalf("%d bytes on disk with a 10000-byte limit", n)
	}
	// Finishing one is not counted twice.
	if code, out := ana.do("PATCH", "/api/uploads/"+ids[0], []byte("z"), "Upload-Offset", "3999"); code != 200 || !strings.Contains(string(out), `"done":true`) {
		t.Fatalf("finish = %d %s", code, out)
	}
	// Cancelling gives the space back.
	ana.ok("DELETE", "/api/uploads/"+ids[1], nil, 200)
	ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "again.bin", "size": 6000}, 200)
}

// M4: each person keeps only so many uploads open.
func TestDosOpenUploadsCap(t *testing.T) {
	_, ana := dosQuotaUser(t, map[string]any{})
	for i := 0; i < maxOpenUploads; i++ {
		ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": fmt.Sprintf("f%d.bin", i), "size": 10}, 200)
	}
	if code, _ := ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "one-more.bin", "size": 10}); code != 429 {
		t.Fatalf("upload past the cap = %d", code)
	}
}

// M4: idle uploads are removed after hours, not days, and stop counting.
func TestDosIdleUploadsExpire(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 10000})
	var up struct{ ID string }
	json.Unmarshal(ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "a.bin", "size": 9000}, 200), &up)
	if code, _ := ana.do("PATCH", "/api/uploads/"+up.ID, []byte("abc"), "Upload-Offset", "0"); code != 200 {
		t.Fatalf("chunk = %d", code)
	}
	srv := srvOf(e)
	// Still active: kept.
	srv.CleanupUploads()
	if _, err := os.Stat(filepath.Join(e.disks, "private", ".browsy-tmp", up.ID)); err != nil {
		t.Fatal("active upload removed")
	}
	srv.DB.Exec(`UPDATE uploads SET touched_at = ? WHERE id = ?`, time.Now().Add(-uploadIdle-time.Minute).Unix(), up.ID)
	ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "b.bin", "size": 9000}, 200)
	srv.CleanupUploads()
	if _, err := os.Stat(filepath.Join(e.disks, "private", ".browsy-tmp", up.ID)); !os.IsNotExist(err) {
		t.Fatal("idle upload kept")
	}
}

// M4: upload links: unfinished uploads count against the owner's space
// limit, empty files against the link's limit, and open uploads are capped.
func TestDosUploadLinkLimits(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 200})
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	guest := e.client()
	for i := 0; i < 20; i++ {
		code, out := guest.do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": fmt.Sprintf("f%d", i), "size": 190})
		if code != 200 {
			continue
		}
		var up struct{ ID string }
		json.Unmarshal(out, &up)
		guest.do("PATCH", "/api/u/"+rq.Token+"/files/"+up.ID, make([]byte, 189), "Upload-Offset", "0")
	}
	if n := dosTreeBytes(filepath.Join(e.disks, "private")); n > 200 {
		t.Fatalf("%d bytes staged against a 200-byte limit", n)
	}

	// Empty files are not free on a link with a size limit.
	os.MkdirAll(filepath.Join(e.disks, "private", "ana", "Drop"), 0o755)
	var small reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana/Drop", "maxBytes": 10, "maxFile": 10}, 201), &small)
	made := 0
	for i := 0; i < 30; i++ {
		if code, _ := putThrough(guest, small.Token, "e.txt", fmt.Sprintf("u%d", i), nil); code == 200 {
			made++
		}
	}
	if made > 0 {
		t.Fatalf("%d empty files taken by a 10-byte link", made)
	}

	// One address keeps only a few uploads open on a link.
	var open reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana/Drop"}, 201), &open)
	srvOf(e).DB.Exec(`DELETE FROM uploads`)
	for i := 0; i < maxOpenPerAddr; i++ {
		guest.ok("POST", "/api/u/"+open.Token+"/files", map[string]any{"name": fmt.Sprintf("o%d", i), "size": 1}, 200)
	}
	if code, _ := guest.do("POST", "/api/u/"+open.Token+"/files", map[string]any{"name": "more", "size": 1}); code != 429 {
		t.Fatalf("open uploads past the cap = %d", code)
	}
}

// M4: a link takes only so many files an hour.
func TestDosUploadLinkHourlyFiles(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{})
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	guest := e.client()
	for i := 0; i < linkFilesHourly; i++ {
		srvOf(e).takeLinkFile(context.Background(), rq.ID)
	}
	if code, _ := putThrough(guest, rq.Token, "x.txt", "", []byte("x")); code != 429 {
		t.Fatalf("file past the hourly cap = %d", code)
	}
}

// M4: Nextcloud chunks count against the space and largest-file limits as
// they arrive, and the declared total is checked when the upload starts.
func TestDosNextcloudChunksCountAgainstQuota(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 10000, "maxFile": 5000})
	var p struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &p)
	nc := func(method, path, body string, h ...string) int {
		code, _ := davReq(t, e, method, path, "ana", p.Password, body, h...)
		return code
	}
	dest := e.ts.URL + "/remote.php/dav/files/ana/x.bin"
	for i := 0; i < 5; i++ {
		up := fmt.Sprintf("/remote.php/dav/uploads/ana/u%d", i)
		if code := nc("MKCOL", up, "", "Destination", dest); code != 201 {
			t.Fatalf("MKCOL = %d", code)
		}
		for c := 1; c <= 4; c++ {
			nc("PUT", fmt.Sprintf("%s/%d", up, c), strings.Repeat("A", 2000), "Destination", dest)
		}
	}
	if n := dosTreeBytes(filepath.Join(e.disks, "private", ".browsy-tmp")); n > 10000 {
		t.Fatalf("%d bytes staged with a 10000-byte limit", n)
	}
	for i := 0; i < 5; i++ {
		nc("DELETE", fmt.Sprintf("/remote.php/dav/uploads/ana/u%d", i), "")
	}
	// Chunks past the largest-file limit.
	big := "/remote.php/dav/uploads/ana/big"
	if code := nc("MKCOL", big, "", "Destination", dest); code != 201 {
		t.Fatalf("MKCOL = %d", code)
	}
	if code := nc("PUT", big+"/1", strings.Repeat("A", 4000), "Destination", dest); code != 201 {
		t.Fatalf("chunk 1 = %d", code)
	}
	if code := nc("PUT", big+"/2", strings.Repeat("A", 2000), "Destination", dest); code != 413 {
		t.Fatalf("chunk past the largest-file limit = %d", code)
	}
	// The declared total is checked up front.
	if code := nc("MKCOL", "/remote.php/dav/uploads/ana/declared", "", "Destination", dest, "OC-Total-Length", "50000"); code != 413 && code != 507 {
		t.Fatalf("MKCOL over the limits = %d", code)
	}
}

// M4: a declared total binds the chunks, and the finished upload is not
// counted twice.
func TestDosNextcloudDeclaredTotal(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 10000})
	var p struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &p)
	nc := func(method, path, body string, h ...string) int {
		code, _ := davReq(t, e, method, path, "ana", p.Password, body, h...)
		return code
	}
	dest := e.ts.URL + "/remote.php/dav/files/ana/x.bin"
	up := "/remote.php/dav/uploads/ana/one"
	if code := nc("MKCOL", up, "", "Destination", dest, "OC-Total-Length", "6000"); code != 201 {
		t.Fatalf("MKCOL = %d", code)
	}
	// While it is open, its 6000 bytes count: 5000 more don't fit.
	if code := nc("MKCOL", "/remote.php/dav/uploads/ana/two", "", "Destination", dest, "OC-Total-Length", "5000"); code != 507 {
		t.Fatalf("second upload = %d", code)
	}
	if code := nc("PUT", up+"/1", strings.Repeat("A", 4000), "Destination", dest); code != 201 {
		t.Fatalf("chunk 1 = %d", code)
	}
	if code := nc("PUT", up+"/2", strings.Repeat("A", 2001), "Destination", dest); code != 400 {
		t.Fatalf("chunk past the declared total = %d", code)
	}
	if code := nc("PUT", up+"/2", strings.Repeat("A", 2000), "Destination", dest); code != 201 {
		t.Fatalf("chunk 2 = %d", code)
	}
	if code := nc("MOVE", up+"/.file", "", "Destination", dest, "OC-Total-Length", "6000"); code != 201 {
		t.Fatalf("assemble = %d", code)
	}
}

// M4: the sweep removes idle Nextcloud uploads but not ones still receiving
// chunks, whose record file is older than their chunks.
func TestDosNextcloudSweep(t *testing.T) {
	e, _, nc := ncEnv(t)
	srv := srvOf(e)
	dest := e.ts.URL + "/remote.php/dav/files/paulo/media/big.bin"
	nc("MKCOL", "/remote.php/dav/uploads/paulo/active", "", "Destination", dest)
	nc("MKCOL", "/remote.php/dav/uploads/paulo/idle", "", "Destination", dest)
	old := time.Now().Add(-uploadIdle - time.Minute)
	base := srv.ncStageBase()
	for _, k := range []string{"active", "idle"} {
		os.Chtimes(filepath.Join(base, "1-"+k+".where"), old, old)
	}
	os.Chtimes(filepath.Join(e.disks, "media", ".browsy-tmp", "nc-1-idle"), old, old)
	srv.ncSweep()
	if _, err := os.Stat(filepath.Join(e.disks, "media", ".browsy-tmp", "nc-1-active")); err != nil {
		t.Fatal("active upload swept")
	}
	if _, err := os.Stat(filepath.Join(e.disks, "media", ".browsy-tmp", "nc-1-idle")); !os.IsNotExist(err) {
		t.Fatal("idle upload kept")
	}
}

// M4: saving a new file reserves its space like other writes.
func TestDosSaveNewReserves(t *testing.T) {
	_, ana := dosQuotaUser(t, map[string]any{"quota": 10000})
	ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "big.bin", "size": 8000}, 200)
	if code, _ := ana.do("POST", "/api/fs/save-new?disk=private&dir=ana&name=x.pdf", []byte(strings.Repeat("x", 3000))); code != http.StatusInsufficientStorage {
		t.Fatalf("save over the limit = %d", code)
	}
}

// dosForgetSizes drops the measured home folder sizes (files were put
// there behind Browsy's back).
func dosForgetSizes(e *env) {
	s := srvOf(e)
	s.quota.mu.Lock()
	s.quota.use = map[string]*homeUse{}
	s.quota.mu.Unlock()
}

// dosJobError waits for the jobs to end and returns the first failure.
func dosJobError(c *client) string {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var jobs []struct{ Status, Error string }
		json.Unmarshal(c.ok("GET", "/api/jobs", nil, 200), &jobs)
		busy, failed := false, ""
		for _, j := range jobs {
			busy = busy || j.Status == "queued" || j.Status == "running"
			if j.Status == "failed" && failed == "" {
				failed = j.Error
			}
		}
		if !busy {
			return failed
		}
	}
	c.e.t.Fatal("jobs did not finish")
	return ""
}

func dosGzip(t *testing.T, b []byte) []byte {
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	zw.Write(b)
	zw.Close()
	return out.Bytes()
}

// M5: extracting an archive keeps to the space limit, also with no room
// left at all and when the archive doesn't say how big it is (.gz).
func TestDosExtractKeepsQuota(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 1000})
	home := filepath.Join(e.disks, "private", "ana")
	// Put there directly: already over the limit.
	writeFile(t, filepath.Join(home, "bomb.bin.gz"), dosGzip(t, make([]byte, 5<<20)))
	dosForgetSizes(e)
	if code, _ := ana.do("POST", "/api/archive/extract", map[string]any{"disk": "private", "path": "ana/bomb.bin.gz"}); code != 507 {
		t.Fatalf("extract with no room = %d", code)
	}
	ana.waitJobs()
	if _, err := os.Stat(filepath.Join(home, "bomb.bin", "bomb.bin")); err == nil {
		t.Fatal("extracted with no room")
	}

	// Some room, but far less than the archive holds.
	e2, kid := dosQuotaUser(t, map[string]any{"quota": 100000})
	home2 := filepath.Join(e2.disks, "private", "ana")
	writeFile(t, filepath.Join(home2, "bomb.bin.gz"), dosGzip(t, make([]byte, 5<<20)))
	dosForgetSizes(e2)
	kid.ok("POST", "/api/archive/extract", map[string]any{"disk": "private", "path": "ana/bomb.bin.gz"}, 202)
	if got := dosJobError(kid); !strings.Contains(got, "space") {
		t.Fatalf("job error = %q", got)
	}
	if n := dosTreeBytes(home2); n > 100000 {
		t.Fatalf("%d bytes in a home with a 100000-byte limit", n)
	}
}

const dosLockBody = `<?xml version="1.0"?><d:lockinfo xmlns:d="DAV:"><d:lockscope><d:exclusive/></d:lockscope><d:locktype><d:write/></d:locktype><d:owner>x</d:owner></d:lockinfo>`

// M8: WebDAV locks are kept by real path: one person's lock on their own
// "/Photos" doesn't block another person's "/Photos"; a lock on a shared
// file is seen by everyone writing it; locks don't last forever and one
// person holds only so many.
func TestDosDavLocksPerRealPath(t *testing.T) {
	e, admin, _ := ncEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	for _, d := range []string{"ana", "kid"} {
		os.MkdirAll(filepath.Join(e.disks, "private", d, "Photos"), 0o755)
	}
	writeFile(t, filepath.Join(e.disks, "private", "ana", "Trip", "a.txt"), []byte("trip"))
	anaPw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	kidPw := userWithAppPassword(t, e, admin, "kid", map[string]string{})
	ana := loginAs(e, "ana")
	ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": userID(t, e, "kid"), "access": "write"}, 200)

	code, out := davReq(t, e, "LOCK", "/remote.php/dav/files/kid/Photos", "kid", kidPw, dosLockBody, "Depth", "infinity", "Timeout", "Infinite")
	if code != 200 {
		t.Fatalf("kid LOCK = %d %s", code, out)
	}
	if !strings.Contains(out, "Second-3600") || !strings.Contains(out, "<D:href>/Photos</D:href>") {
		t.Fatalf("lock answer = %q", out)
	}
	if code, out := davReq(t, e, "PUT", "/remote.php/dav/files/ana/Photos/img.jpg", "ana", anaPw, "jpegdata"); code != 201 {
		t.Fatalf("ana PUT her own /Photos/img.jpg = %d %s", code, out)
	}
	if code, _ := davReq(t, e, "DELETE", "/remote.php/dav/files/ana/Photos", "ana", anaPw, ""); code != 204 {
		t.Fatalf("ana DELETE her own /Photos = %d", code)
	}
	// kid's lock still holds for kid's own folder.
	if code, _ := davReq(t, e, "PUT", "/remote.php/dav/files/kid/Photos/x.jpg", "kid", kidPw, "x"); code != 423 {
		t.Fatalf("PUT into the locked folder = %d", code)
	}
	// Only kid may refresh or remove it.
	token := regexp.MustCompile(`locktoken><D:href>([^<]+)<`).FindStringSubmatch(out)[1]
	if code, _ := davReq(t, e, "UNLOCK", "/remote.php/dav/files/ana/x", "ana", anaPw, "", "Lock-Token", "<"+token+">"); code < 400 {
		t.Fatalf("ana UNLOCK kid's lock = %d", code)
	}
	if code, out := davReq(t, e, "LOCK", "/remote.php/dav/files/kid/Photos", "kid", kidPw, "", "If", "(<"+token+">)", "Timeout", "Infinite"); code != 200 || !strings.Contains(out, "<D:href>/Photos</D:href>") || !strings.Contains(out, "Second-3600") {
		t.Fatalf("kid refresh = %d %s", code, out)
	}

	// A shared file: kid may lock it, but his lock never holds its owner
	// back (see security6_sharing_test.go for who else it binds).
	if code, out := davReq(t, e, "LOCK", "/dav/private/ana/Trip/a.txt", "kid", kidPw, dosLockBody, "Depth", "0", "Timeout", "Second-60"); code != 200 || !strings.Contains(out, "Second-60") {
		t.Fatalf("kid LOCK shared file = %d %s", code, out)
	}
	if code, _ := davReq(t, e, "PUT", "/remote.php/dav/files/ana/Trip/a.txt", "ana", anaPw, "changed"); code >= 300 {
		t.Fatalf("owner PUT on a file locked by kid = %d", code)
	}

	// Each person holds only so many.
	old := maxDavLocks
	maxDavLocks = 3
	t.Cleanup(func() { maxDavLocks = old })
	codes := []int{}
	for i := 0; i < 3; i++ {
		c, _ := davReq(t, e, "LOCK", fmt.Sprintf("/remote.php/dav/files/kid/l%d.txt", i), "kid", kidPw, dosLockBody, "Depth", "0")
		codes = append(codes, c)
	}
	if codes[0] >= 300 || codes[2] != 423 {
		t.Fatalf("locks past the cap = %v", codes)
	}
	// Someone else is not held back by kid's count.
	if code, _ := davReq(t, e, "LOCK", "/remote.php/dav/files/ana/mine.txt", "ana", anaPw, dosLockBody, "Depth", "0"); code >= 300 {
		t.Fatalf("ana LOCK = %d", code)
	}
}

// dosShortBodyTimes makes the body deadlines short for a test.
func dosShortBodyTimes(t *testing.T) {
	oldT, oldI := bodyTotal, bodyIdle
	bodyTotal, bodyIdle = 300*time.Millisecond, 400*time.Millisecond
	t.Cleanup(func() { bodyTotal, bodyIdle = oldT, oldI })
}

// dosClosedWithin reads until the server closes the connection, and fails
// if it is still open after d.
func dosClosedWithin(t *testing.T, conn net.Conn, d time.Duration) {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(d))
	buf := make([]byte, 512)
	for {
		_, err := conn.Read(buf)
		if err == nil {
			continue
		}
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatalf("connection still open after %v", d)
		}
		return
	}
}

func dosDial(t *testing.T, e *env) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(e.ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// M9: a body the handler never reads doesn't keep the connection open.
func TestDosUnreadBodyClosesConnection(t *testing.T) {
	e := newEnv(t)
	dosShortBodyTimes(t)
	conn := dosDial(t, e)
	// No X-Browsy header: answered 403 without reading the body.
	fmt.Fprintf(conn, "POST /api/auth/login HTTP/1.1\r\nHost: x\r\nTransfer-Encoding: chunked\r\n\r\n1\r\n{\r\n")
	dosClosedWithin(t, conn, 3*time.Second)

	// Nor does an upload refused before its body is read.
	conn = dosDial(t, e)
	fmt.Fprintf(conn, "PUT /remote.php/dav/files/x/a.bin HTTP/1.1\r\nHost: x\r\nContent-Length: 100000\r\n\r\nabc")
	dosClosedWithin(t, conn, 3*time.Second)
}

// M9: a chunked body sent a byte at a time to a small-body route is cut
// at the total deadline.
func TestDosChunkedTrickleIsCut(t *testing.T) {
	e := newEnv(t)
	dosShortBodyTimes(t)
	conn := dosDial(t, e)
	fmt.Fprintf(conn, "POST /api/auth/login HTTP/1.1\r\nHost: x\r\nX-Browsy: 1\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n")
	start := time.Now()
	for time.Since(start) < 3*time.Second {
		if _, err := fmt.Fprintf(conn, "1\r\n \r\n"); err != nil {
			return // cut
		}
		conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := conn.Read(make([]byte, 512)); err != nil {
			if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
				return // answered and closed
			}
		} else {
			return // answered
		}
	}
	t.Fatal("a trickled body kept the connection for 3s")
}

// M9: uploads may be slow as long as data keeps coming, and are cut when
// it stops.
func TestDosSlowUploadKeepsGoing(t *testing.T) {
	e, _, _ := ncEnv(t)
	var ap struct{ Password string }
	admin := dosLoginAdmin(t, e)
	json.Unmarshal(admin.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Slow"}, 201), &ap)
	dosShortBodyTimes(t)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("paulo:"+ap.Password))
	conn := dosDial(t, e)
	fmt.Fprintf(conn, "PUT /remote.php/dav/files/paulo/media/slow.bin HTTP/1.1\r\nHost: x\r\nAuthorization: %s\r\nContent-Length: 12\r\n\r\n", auth)
	// 1.2 s in all, well past bodyTotal and bodyIdle, never idle that long.
	for i := 0; i < 12; i++ {
		if _, err := conn.Write([]byte("x")); err != nil {
			t.Fatalf("cut after %d bytes: %v", i, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 512)
	n, _ := conn.Read(buf)
	if !strings.HasPrefix(string(buf[:n]), "HTTP/1.1 201") {
		t.Fatalf("slow upload answered %q", buf[:n])
	}

	// Stalled: cut after bodyIdle.
	conn = dosDial(t, e)
	fmt.Fprintf(conn, "PUT /remote.php/dav/files/paulo/media/stall.bin HTTP/1.1\r\nHost: x\r\nAuthorization: %s\r\nContent-Length: 12\r\n\r\nab", auth)
	dosClosedWithin(t, conn, 3*time.Second)
}

func dosLoginAdmin(t *testing.T, e *env) *client {
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	return c
}

// Nextcloud SEARCH conditions are tried on every file: huge LIKE patterns
// and deep or long condition trees are refused.
func TestDosSearchLimits(t *testing.T) {
	_, _, nc := ncEnv(t)
	search := func(where string) int {
		body := `<?xml version="1.0"?><d:searchrequest xmlns:d="DAV:"><d:basicsearch><d:select><d:prop><d:displayname/></d:prop></d:select><d:from><d:scope><d:href>/files/paulo</d:href><d:depth>infinity</d:depth></d:scope></d:from><d:where>` + where + `</d:where></d:basicsearch></d:searchrequest>`
		code, _ := nc("SEARCH", "/remote.php/dav/", body, "Content-Type", "text/xml")
		return code
	}
	like := func(lit string) string {
		return `<d:like><d:prop><d:displayname/></d:prop><d:literal>` + lit + `</d:literal></d:like>`
	}
	if code := search(like("%.jpg")); code != 207 {
		t.Fatalf("plain search = %d", code)
	}
	if code := search(like(strings.Repeat("%", 100000) + "zz")); code != 400 {
		t.Fatalf("huge pattern = %d", code)
	}
	if code := search(strings.Repeat("<d:not>", 20) + like("a%") + strings.Repeat("</d:not>", 20)); code != 400 {
		t.Fatalf("deep tree = %d", code)
	}
	if code := search("<d:or>" + strings.Repeat(like("a%"), 200) + "</d:or>"); code != 400 {
		t.Fatalf("long tree = %d", code)
	}
}

// Anonymous Nextcloud logins: many addresses can't take every slot, and
// one IPv6 /48 counts as one address.
func TestDosNCFlowSlots(t *testing.T) {
	e := newEnv(t)
	anon := e.client()
	for i := 0; i < 50; i++ {
		for j := 0; j < 5; j++ {
			anon.do("POST", "/index.php/login/v2", nil, "X-Forwarded-For", fmt.Sprintf("2001:db8:%x::1", i))
		}
	}
	if code, out := anon.do("POST", "/index.php/login/v2", nil, "X-Forwarded-For", "203.0.113.9"); code != 200 {
		t.Fatalf("login after a flood = %d %s", code, out)
	}
	if n := len(srvOf(e).ncFlows.byLogin); n > maxNCFlows {
		t.Fatalf("%d pending logins", n)
	}
	codes := []int{}
	for i := 0; i < 6; i++ {
		c, _ := anon.do("POST", "/index.php/login/v2", nil, "X-Forwarded-For", fmt.Sprintf("2001:db8:aaaa:%x::1", i))
		codes = append(codes, c)
	}
	if codes[4] != 200 || codes[5] != 429 {
		t.Fatalf("logins from one /48 = %v", codes)
	}
}

// Passkey sign-in ceremonies: when all slots are taken, the oldest
// anonymous one makes room.
func TestDosPasskeyCeremonySlots(t *testing.T) {
	var c ceremonies
	for i := 0; i < maxCeremonies; i++ {
		if _, ok := c.put(ceremony{}, fmt.Sprintf("10.0.%d.%d", i/250, i%250), "10.0.0.0/16"); !ok {
			t.Fatalf("ceremony %d refused", i)
		}
	}
	if _, ok := c.put(ceremony{}, "203.0.113.9", "203.0.0.0/16"); !ok {
		t.Fatal("refused once all slots were taken")
	}
	if len(c.m) > maxCeremonies {
		t.Fatalf("%d ceremonies kept", len(c.m))
	}
	// Registrations (signed in) are not pushed out (each account keeps
	// at most maxRegistrationsPerUser, see security8).
	var reg ceremonies
	for i := 0; i < maxCeremonies; i++ {
		reg.put(ceremony{userID: int64(i + 1)}, fmt.Sprintf("10.0.%d.%d", i/250, i%250), "10.0.0.0/16")
	}
	if _, ok := reg.put(ceremony{}, "203.0.113.9", "203.0.0.0/16"); ok {
		t.Fatal("a registration was pushed out")
	}
}
