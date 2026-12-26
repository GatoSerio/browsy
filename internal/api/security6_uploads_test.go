package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Regression tests for the upload findings of the 1.12.0 re-audit (R1, R5,
// R6, R11, R13, R14, R15).

// s6ok is client.ok with request headers.
func s6ok(c *client, method, path string, body any, want int, headers ...string) []byte {
	c.e.t.Helper()
	code, out := c.do(method, path, body, headers...)
	if code != want {
		c.e.t.Fatalf("%s %s = %d %s (want %d)", method, path, code, out, want)
	}
	return out
}

// s6NCUser is dosQuotaUser with an app password for the Nextcloud API.
func s6NCUser(t *testing.T, limits map[string]any) (*env, *client, string) {
	t.Helper()
	e, ana := dosQuotaUser(t, limits)
	var p struct{ Password string }
	json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &p)
	return e, ana, p.Password
}

// R1: a guest announcing the disk's free space and sending one byte no
// longer blocks every other upload to that disk.
func TestSec6LinkAnnouncementDoesNotFillDisk(t *testing.T) {
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	var st unix.Statfs_t
	unix.Statfs(filepath.Join(e.disks, "media"), &st)
	free := int64(st.Bavail) * int64(st.Bsize)
	guest := e.client()
	var up struct{ ID string }
	// Other tests write to the same file system meanwhile: leave a margin.
	json.Unmarshal(guest.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "big.iso", "size": free - 64<<20}, 200), &up)
	s6ok(guest, "PATCH", "/api/u/"+rq.Token+"/files/"+up.ID, []byte("x"), 200, "Upload-Offset", "0")
	if code, out := admin.do("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "", "name": "legit.jpg", "size": 128 << 20}); code != 200 {
		t.Fatalf("upload to the disk after a guest's announcement = %d %s", code, out)
	}
}

// R1: a guest's announcement doesn't fill the owner's space limit either,
// but what guests send still can't go over it.
func TestSec6LinkAnnouncementDoesNotFillQuota(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 1 << 30})
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	g := e.client()
	g.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "x", "size": (1 << 30) - 10}, 200)
	if code, out := ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "mine.jpg", "size": 100}); code != 200 {
		t.Fatalf("owner's own upload = %d %s", code, out)
	}
	ana.ok("POST", "/api/fs/newfile", map[string]any{"disk": "private", "dir": "ana", "name": "n.txt"}, 200)

	// The original M4 case: many unfinished link uploads, each nearly
	// filling the limit, still store no more than the limit.
	e, ana = dosQuotaUser(t, map[string]any{"quota": 200})
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	g = e.client()
	var ids []string
	for i := 0; i < 5; i++ {
		var up struct{ ID string }
		json.Unmarshal(g.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": fmt.Sprintf("f%d", i), "size": 190}, 200), &up)
		ids = append(ids, up.ID)
	}
	refused := 0
	for _, id := range ids {
		if code, _ := g.do("PATCH", "/api/u/"+rq.Token+"/files/"+id, make([]byte, 190), "Upload-Offset", "0"); code == 507 {
			refused++
		}
	}
	if n := dosTreeBytes(filepath.Join(e.disks, "private")); n > 200 || refused != 4 {
		t.Fatalf("%d bytes stored with a 200-byte limit (%d chunks refused)", n, refused)
	}
	// The one that fit was put in place: its chunk's room is not counted twice.
	if _, err := os.Stat(filepath.Join(e.disks, "private", "ana", "f0")); err != nil {
		t.Fatal("upload within the limit not finished")
	}
}

// R1: someone writing into another person's home folder counts by what
// arrives too, so their announcement can't lock the owner out.
func TestSec6RecipientAnnouncementCountsReceived(t *testing.T) {
	v := s5Setup(t)
	anaID := userID(t, v.e, "ana")
	v.admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", anaID), map[string]any{"limits": map[string]any{"set": map[string]any{"quota": 1 << 20}}}, 200)
	os.MkdirAll(filepath.Join(v.homes, "ana", "docs"), 0o755)
	v.shareWithKid(t, "docs", "write")
	v.kid.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana/docs", "name": "big.bin", "size": 1<<20 - 100}, 200)
	if code, out := v.ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "mine.bin", "size": 1000}); code != 200 {
		t.Fatalf("owner after a recipient's announcement = %d %s", code, out)
	}
	// Her own announcement still counts against her own limit.
	if code, _ := v.ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "more.bin", "size": 1<<20 - 500}); code != 507 {
		t.Fatalf("her own uploads over her limit = %d", code)
	}
}

// R1: a tiny chunk doesn't keep an upload alive; real progress does.
func TestSec6TrickleDoesNotKeepUploadAlive(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{})
	srv := srvOf(e)
	var up struct{ ID string }
	json.Unmarshal(ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "a.bin", "size": 1 << 20}, 200), &up)
	old := time.Now().Add(-time.Hour).Unix()
	touched := func() int64 {
		var n int64
		srv.DB.QueryRow(`SELECT touched_at FROM uploads WHERE id = ?`, up.ID).Scan(&n)
		return n
	}
	srv.DB.Exec(`UPDATE uploads SET touched_at = ? WHERE id = ?`, old, up.ID)
	s6ok(ana, "PATCH", "/api/uploads/"+up.ID, []byte("x"), 200, "Upload-Offset", "0")
	if touched() != old {
		t.Fatal("a one-byte chunk kept the upload alive")
	}
	s6ok(ana, "PATCH", "/api/uploads/"+up.ID, make([]byte, uploadKeepalive), 200, "Upload-Offset", "1")
	if touched() == old {
		t.Fatal("real progress didn't keep the upload alive")
	}
}

// R1: a link's owner sees its unfinished uploads and can end them.
func TestSec6OwnerCancelsLinkUploads(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{})
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	g := e.client()
	var up struct{ ID string }
	json.Unmarshal(g.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "big.iso", "size": 5000}, 200), &up)
	g.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "other.iso", "size": 5000}, 200)
	var list []struct{ Open int }
	json.Unmarshal(ana.ok("GET", "/api/upload-requests", nil, 200), &list)
	if len(list) != 1 || list[0].Open != 2 {
		t.Fatalf("links = %+v", list)
	}
	base := fmt.Sprintf("/api/upload-requests/%d/uploads", rq.ID)
	if out := string(ana.ok("GET", base, nil, 200)); !strings.Contains(out, "big.iso") || !strings.Contains(out, up.ID) {
		t.Fatalf("open uploads = %s", out)
	}
	// Not someone else's to see or end.
	admin := e.client()
	admin.ok("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "rui", "password": "another-long-pw"}, 200)
	rui := loginAs(e, "rui")
	rui.ok("GET", base, nil, 404)
	rui.ok("DELETE", base+"/"+up.ID, nil, 404)
	// Her own uploads API can't reach them either.
	ana.ok("DELETE", "/api/uploads/"+up.ID, nil, 404)

	ana.ok("DELETE", base+"/"+up.ID, nil, 200)
	if code, _ := g.do("PATCH", "/api/u/"+rq.Token+"/files/"+up.ID, []byte("x"), "Upload-Offset", "0"); code != 404 {
		t.Fatalf("chunk after the owner cancelled = %d", code)
	}
	ana.ok("DELETE", base+"/all", nil, 200)
	if out := strings.TrimSpace(string(ana.ok("GET", base, nil, 200))); out != "[]" {
		t.Fatalf("after cancelling all: %s", out)
	}
	if n := dosTreeBytes(filepath.Join(e.disks, "private", ".browsy-tmp")); n != 0 {
		t.Fatalf("%d bytes left in staging", n)
	}
}

// R13: an upload idle past uploadIdle is gone at once, not when the sweep
// runs: it can't be resumed to hold space it no longer counts.
func TestSec6ExpiredUploadsAreGone(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 10000})
	srv := srvOf(e)
	var ids []string
	for round := 0; round < 5; round++ {
		var up struct{ ID string }
		json.Unmarshal(ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": fmt.Sprintf("f%d.bin", round), "size": 9999}, 200), &up)
		ids = append(ids, up.ID)
		srv.DB.Exec(`UPDATE uploads SET touched_at = touched_at - ?`, int64(uploadIdle/time.Second)+3600)
	}
	for _, id := range ids {
		if code, _ := ana.do("PATCH", "/api/uploads/"+id, []byte(strings.Repeat("z", 9998)), "Upload-Offset", "0"); code != 404 {
			t.Fatalf("chunk to an expired upload = %d", code)
		}
		ana.ok("GET", "/api/uploads/"+id, nil, 404)
	}
	if n := dosTreeBytes(filepath.Join(e.disks, "private")); n > 10000 {
		t.Fatalf("%d bytes held with a 10000-byte limit", n)
	}

	// The same through an upload link.
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	g := e.client()
	var up struct{ ID string }
	json.Unmarshal(g.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "x", "size": 10}, 200), &up)
	srv.DB.Exec(`UPDATE uploads SET touched_at = touched_at - ?`, int64(uploadIdle/time.Second)+60)
	g.ok("GET", "/api/u/"+rq.Token+"/files/"+up.ID, nil, 404)
	s6ok(g, "PATCH", "/api/u/"+rq.Token+"/files/"+up.ID, []byte("0123456789"), 404, "Upload-Offset", "0")
	if _, err := os.Stat(filepath.Join(e.disks, "private", ".browsy-tmp", up.ID)); !os.IsNotExist(err) {
		t.Fatal("expired upload's file kept")
	}
}

// R14: the per-address cap on a link counts an IPv6 /48 as one address.
func TestSec6LinkCapPer48(t *testing.T) {
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	g := e.client()
	opened := 0
	for i := 0; i < 60; i++ {
		ip := fmt.Sprintf("2001:db8:1:%x::1", i) // all in one /48
		if code, _ := g.do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": fmt.Sprintf("f%d", i), "size": 10}, "X-Forwarded-For", ip); code == 200 {
			opened++
		}
	}
	if opened != maxOpenPerAddr {
		t.Fatalf("%d uploads open from one /48", opened)
	}
	s6ok(g, "POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "legit", "size": 10}, 200, "X-Forwarded-For", "203.0.113.7")
}

// R14: a failed upload can be cancelled (only through its own link) or
// resumed, so a retry isn't refused for hours.
func TestSec6LinkUploadCancelAndResume(t *testing.T) {
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	os.MkdirAll(filepath.Join(e.disks, "media", "Other"), 0o755)
	var rq, other reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop", "maxBytes": 10 << 20}, 201), &rq)
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Other"}, 201), &other)
	g := e.client()
	var up struct{ ID string }
	json.Unmarshal(g.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "video.mp4", "size": 6 << 20}, 200), &up)
	s6ok(g, "PATCH", "/api/u/"+rq.Token+"/files/"+up.ID, make([]byte, 1<<20), 200, "Upload-Offset", "0")
	// Resumed by its id.
	var st struct{ Offset int64 }
	json.Unmarshal(g.ok("GET", "/api/u/"+rq.Token+"/files/"+up.ID, nil, 200), &st)
	if st.Offset != 1<<20 {
		t.Fatalf("offset = %d", st.Offset)
	}
	// Another link can't end it; its own can.
	g.ok("DELETE", "/api/u/"+other.Token+"/files/"+up.ID, nil, 404)
	g.ok("DELETE", "/api/u/"+rq.Token+"/files/"+up.ID, nil, 200)
	g.ok("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "video.mp4", "size": 6 << 20}, 200)
}

// R5: Nextcloud chunks sent side by side can't all count on the same room.
func TestSec6NCChunkRaceOverQuota(t *testing.T) {
	e, _, pw := s6NCUser(t, map[string]any{"quota": 100000})
	dest := e.ts.URL + "/remote.php/dav/files/ana/x.bin"
	up := "/remote.php/dav/uploads/ana/race1"
	if code, out := davReq(t, e, "MKCOL", up, "ana", pw, "", "Destination", dest); code != 201 {
		t.Fatalf("MKCOL = %d %s", code, out)
	}
	var wg sync.WaitGroup
	for c := 1; c <= 20; c++ {
		wg.Add(1)
		go func(c int) {
			defer wg.Done()
			pr, pw2 := io.Pipe()
			go func() {
				time.Sleep(300 * time.Millisecond) // every check runs before any body arrives
				pw2.Write([]byte(strings.Repeat("A", 90000)))
				pw2.Close()
			}()
			req, _ := http.NewRequest("PUT", e.ts.URL+fmt.Sprintf("%s/%d", up, c), pr)
			req.ContentLength = 90000
			req.SetBasicAuth("ana", pw)
			req.Header.Set("Destination", dest)
			if res, err := http.DefaultClient.Do(req); err == nil {
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
			}
		}(c)
	}
	wg.Wait()
	if n := dosTreeBytes(filepath.Join(e.disks, "private", ".browsy-tmp")); n > 100000 || n == 0 {
		t.Fatalf("%d bytes staged with a 100000-byte limit", n)
	}
}

// R6: chunks staged in the data folder (no destination yet) count against
// the sender's own space limit.
func TestSec6NCDataStageCountsQuota(t *testing.T) {
	e, ana, pw := s6NCUser(t, map[string]any{"quota": 10000})
	up := "/remote.php/dav/uploads/ana/nodest"
	if code, out := davReq(t, e, "MKCOL", up, "ana", pw, ""); code != 201 {
		t.Fatalf("MKCOL = %d %s", code, out)
	}
	if code, _ := davReq(t, e, "PUT", up+"/1", "ana", pw, strings.Repeat("B", 6000)); code != 201 {
		t.Fatalf("chunk within the limit = %d", code)
	}
	for c := 2; c <= 5; c++ {
		davReq(t, e, "PUT", fmt.Sprintf("%s/%d", up, c), "ana", pw, strings.Repeat("B", 200000))
	}
	if n := dosTreeBytes(srvOf(e).ncStageBase()); n > 10000 {
		t.Fatalf("%d bytes staged in the data folder with a 10000-byte limit", n)
	}
	// And they count while staged.
	if code, _ := ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "a.bin", "size": 5000}); code != 507 {
		t.Fatalf("upload past what is staged = %d", code)
	}
}

// R15a: an uploader's name never puts files into a folder that is already
// there, and the answer is the same whether the name is taken or not. The
// same browser keeps using the folder it made.
func TestSec6UploaderFolderIsTheirs(t *testing.T) {
	e, admin, _ := ncEnv(t)
	drop := filepath.Join(e.disks, "media", "Drop")
	os.MkdirAll(filepath.Join(drop, "Public"), 0o755)
	writeFile(t, filepath.Join(drop, "secret-plan.txt"), []byte("x"))
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	guest := e.client()
	if code, out := putThrough(guest, rq.Token, "evil.html", "Public", []byte("<b>x</b>")); code != 200 {
		t.Fatalf("upload = %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(drop, "Public", "evil.html")); err == nil {
		t.Fatal("upload went into the folder already there")
	}
	if readText(filepath.Join(drop, "Public (1)", "evil.html")) != "<b>x</b>" {
		t.Fatal("upload not in a new folder")
	}
	// The same browser goes on in its folder; another one gets its own.
	putThrough(guest, rq.Token, "second.txt", "Public", []byte("2"))
	if readText(filepath.Join(drop, "Public (1)", "second.txt")) != "2" {
		t.Fatal("same browser got another folder")
	}
	putThrough(e.client(), rq.Token, "third.txt", "Public", []byte("3"))
	if readText(filepath.Join(drop, "Public (2)", "third.txt")) != "3" {
		t.Fatal("another browser used someone's folder")
	}
	// No oracle: a taken name answers like a free one.
	c1, o1 := putThrough(e.client(), rq.Token, "a.txt", "secret-plan.txt", []byte("1"))
	c2, o2 := putThrough(e.client(), rq.Token, "a.txt", "no-such-thing.txt", []byte("1"))
	if c1 != 200 || c1 != c2 || o1 != o2 {
		t.Fatalf("taken name: %d %s; free name: %d %s", c1, o1, c2, o2)
	}
	c1, o1 = putThrough(e.client(), rq.Token, "e.txt", "secret-plan.txt", nil)
	c2, o2 = putThrough(e.client(), rq.Token, "e.txt", "nothing-here.txt", nil)
	if c1 != 200 || c1 != c2 || o1 != o2 {
		t.Fatalf("empty file, taken name: %d %s; free name: %d %s", c1, o1, c2, o2)
	}
	if readText(filepath.Join(drop, "secret-plan.txt")) != "x" {
		t.Fatal("existing file changed")
	}
}

// R15b: wrong passwords from many addresses slow down tries at a link but
// don't lock out the person with the right one; one address is still
// limited.
func TestSec6LinkPasswordNoLockout(t *testing.T) {
	old := linkSlowTry
	linkSlowTry = 50 * time.Millisecond
	defer func() { linkSlowTry = old }()
	e, admin, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "doc.txt"), []byte("x"))
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "doc.txt", "password": "right-password"}, 201), &sh)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop", "password": "right-password"}, 201), &rq)
	for i, base := range []string{"/api/s/" + sh.Token, "/api/u/" + rq.Token} {
		att := e.client()
		for j := 0; j < 8; j++ {
			att.do("POST", base+"/unlock", map[string]string{"password": "nope-nope"}, "X-Forwarded-For", fmt.Sprintf("2001:db8:%x::1", 100*i+j))
		}
		real := e.client()
		if code, out := real.do("POST", base+"/unlock", map[string]string{"password": "right-password"}, "X-Forwarded-For", fmt.Sprintf("203.0.113.%d", 50+i)); code != 200 {
			t.Fatalf("%s: right password after wrong ones elsewhere = %d %s", base, code, out)
		}
		// Each address (/48) still gets only a few tries.
		one := e.client()
		code := 0
		for j := 0; j < 8; j++ {
			code, _ = one.do("POST", base+"/unlock", map[string]string{"password": "nope-nope"}, "X-Forwarded-For", fmt.Sprintf("2001:db8:ff%d:%x::1", i, j))
		}
		if code != 429 {
			t.Fatalf("%s: many tries from one /48 = %d", base, code)
		}
	}
}

// R11: an upload that gets a number skips names closed to the uploader,
// whether something has them or not.
func TestSec6UploadSkipsClosedNames(t *testing.T) {
	v := secSetup(t)
	writeFile(t, filepath.Join(v.media, "family/sub/report.txt"), []byte("old"))
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/report (1).txt", "access": "none"}, 200)
	upload := func() string {
		var up struct{ ID string }
		json.Unmarshal(v.kid.ok("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "family/sub", "name": "report.txt", "size": 3}, 200), &up)
		var done struct{ Path string }
		json.Unmarshal(s6ok(v.kid, "PATCH", "/api/uploads/"+up.ID, []byte("new"), 200, "Upload-Offset", "0"), &done)
		return done.Path
	}
	if p := upload(); p != "family/sub/report (2).txt" {
		t.Fatalf("upload went to %q", p)
	}
	if _, err := os.Stat(filepath.Join(v.media, "family/sub/report (1).txt")); err == nil {
		t.Fatal("wrote a closed name")
	}
	// Uploading straight to a closed name is refused the same way whether
	// something has it or not.
	c1, o1 := v.kid.do("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "family/sub", "name": "report (1).txt", "size": 3})
	c2, o2 := v.kid.do("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "family/sub", "name": "finance", "size": 3})
	if c1 == 200 || c1 != c2 || string(o1) != string(o2) {
		t.Fatalf("closed, missing: %d %s; closed, there: %d %s", c1, o1, c2, o2)
	}
}
