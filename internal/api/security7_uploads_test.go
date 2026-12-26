package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Third re-audit, uploads: room for a chunk is taken as it arrives, a
// dropped upload ends its chunk in flight, chunk requests are capped per
// link and address, and the folders cookie is sealed and bound to its link.

// s7Trickle starts a PATCH of an upload-link chunk that sends one byte and
// then stalls. Close the returned writer to hang up; code is filled in
// once the server answers.
func s7Trickle(e *env, tok, id string, declared int64, addr string) (pw *io.PipeWriter, code chan int) {
	pr, pw := io.Pipe()
	req, _ := http.NewRequest("PATCH", e.ts.URL+"/api/u/"+tok+"/files/"+id, pr)
	req.Header.Set("X-Browsy", "1")
	req.Header.Set("Upload-Offset", "0")
	if addr != "" {
		req.Header.Set("X-Forwarded-For", addr)
	}
	if declared > 0 {
		req.ContentLength = declared
	}
	code = make(chan int, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			code <- -1
			return
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		code <- res.StatusCode
	}()
	go pw.Write([]byte("x"))
	return pw, code
}

// s7Slots is how many chunk requests run now under key.
func s7Slots(s *Server, key string) int {
	s.chunkSlots.mu.Lock()
	defer s.chunkSlots.mu.Unlock()
	return s.chunkSlots.n[key]
}

// s7Held is the room chunks hold now: on the disk, and of ana's space.
func s7Held(s *Server, disk string) (diskHeld, quotaHeld int64) {
	s.quota.mu.Lock()
	quotaHeld = s.quota.pending["ana"]
	s.quota.mu.Unlock()
	return s.writing.get("disk:" + disk), quotaHeld
}

// s7Wait polls cond for up to 5 s.
func s7Wait(cond func() bool) bool {
	for range 100 {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

func s7LinkUpload(t *testing.T, g *client, tok, name string, size int64, addr string) string {
	t.Helper()
	code, out := g.do("POST", "/api/u/"+tok+"/files", map[string]any{"name": name, "size": size}, "X-Forwarded-For", addr)
	if code != 200 {
		t.Fatalf("create %s = %d %s", name, code, out)
	}
	var up struct{ ID string }
	json.Unmarshal(out, &up)
	return up.ID
}

// M4 still holds under a race: 50 link uploads each declaring 90 KB send
// their data at the same moment into a 100 KB space limit.
func TestSec7RaceLinkChunksQuota(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 100_000})
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	var ids []string
	for i := range 50 {
		ids = append(ids, s7LinkUpload(t, e.client(), rq.Token, fmt.Sprintf("f%d", i), 90_000, fmt.Sprintf("198.51.100.%d", i/4+1)))
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			req, _ := http.NewRequest("PATCH", e.ts.URL+"/api/u/"+rq.Token+"/files/"+id, bytes.NewReader(make([]byte, 90_000)))
			req.Header.Set("X-Browsy", "1")
			req.Header.Set("Upload-Offset", "0")
			req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i/4+1))
			if res, err := http.DefaultClient.Do(req); err == nil {
				io.Copy(io.Discard, res.Body)
				res.Body.Close()
			}
		}()
	}
	close(start)
	wg.Wait()
	if n := dosTreeBytes(filepath.Join(e.disks, "private")); n > 100_000 {
		t.Fatalf("%d bytes stored with a 100000 limit", n)
	}
	if d, q := s7Held(srvOf(e), "private"); d != 0 || q != 0 {
		t.Fatalf("room still held after all chunks ended: disk %d, quota %d", d, q)
	}
}

// N1: a stalled chunk holds one step of room, not its declared length,
// and one address can run only a few chunks at once.
func TestSec7StalledChunkHoldsOneStep(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 64 << 20})
	srv := srvOf(e)
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	const addr = "198.51.100.1"
	var pws []*io.PipeWriter
	defer func() {
		for _, pw := range pws {
			pw.Close()
		}
	}()
	for i := range maxChunksPerAddr {
		id := s7LinkUpload(t, e.client(), rq.Token, fmt.Sprintf("big%d.iso", i), 32<<20, addr)
		declared := int64(0)
		if i%2 == 0 {
			declared = 32 << 20
		}
		pw, _ := s7Trickle(e, rq.Token, id, declared, addr)
		pws = append(pws, pw)
	}
	if !s7Wait(func() bool { return s7Slots(srv, "addr:"+addr) == maxChunksPerAddr }) {
		t.Fatalf("%d chunks running, want %d", s7Slots(srv, "addr:"+addr), maxChunksPerAddr)
	}
	// One more from the address waits its turn.
	g := e.client()
	id := s7LinkUpload(t, g, rq.Token, "more.iso", 32<<20, addr)
	if code, out := g.do("PATCH", "/api/u/"+rq.Token+"/files/"+id, []byte("x"), "Upload-Offset", "0", "X-Forwarded-For", addr); code != http.StatusServiceUnavailable {
		t.Fatalf("chunk past the address's cap = %d %s", code, out)
	}
	s7Wait(func() bool { d, _ := s7Held(srv, "private"); return d >= maxChunksPerAddr*chunkStep-maxChunksPerAddr })
	d, q := s7Held(srv, "private")
	if d > maxChunksPerAddr*chunkStep || q > maxChunksPerAddr*chunkStep {
		t.Fatalf("stalled chunks hold %d bytes of disk and %d of the owner's space", d, q)
	}
	// The owner, with 64 MB and nothing stored, can still start 50 MB.
	if code, out := ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "mine.mov", "size": 50 << 20}); code != 200 {
		t.Fatalf("owner's upload while guests' chunks stall = %d %s", code, out)
	}
}

// N1: cancelling uploads (the owner, the guest, or the idle sweep) ends
// their chunks in flight and gives back what those held.
func TestSec7DroppedUploadEndsChunk(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 1 << 30})
	srv := srvOf(e)
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	released := func() bool { d, q := s7Held(srv, "private"); return d == 0 && q == 0 }
	ended := func(c chan int) int {
		select {
		case code := <-c:
			return code
		case <-time.After(5 * time.Second):
			t.Fatal("the chunk of a dropped upload is still running")
			return 0
		}
	}
	hold := func(name, addr string) (string, *io.PipeWriter, chan int) {
		g := e.client()
		id := s7LinkUpload(t, g, rq.Token, name, 32<<20, addr)
		pw, code := s7Trickle(e, rq.Token, id, 32<<20, addr)
		if !s7Wait(func() bool { d, _ := s7Held(srv, "private"); return d > 0 }) {
			t.Fatal("the chunk took no room")
		}
		return id, pw, code
	}

	// The owner cancels all of the link's uploads.
	_, pw, code := hold("a.iso", "198.51.100.1")
	defer pw.Close()
	ana.ok("DELETE", fmt.Sprintf("/api/upload-requests/%d/uploads/all", rq.ID), nil, 200)
	ended(code)
	if !s7Wait(released) {
		t.Fatal("room still held after the owner cancelled the upload")
	}

	// The guest cancels their own.
	g := e.client()
	id := s7LinkUpload(t, g, rq.Token, "b.iso", 32<<20, "198.51.100.2")
	pw2, code := s7Trickle(e, rq.Token, id, 32<<20, "198.51.100.2")
	defer pw2.Close()
	s7Wait(func() bool { d, _ := s7Held(srv, "private"); return d > 0 })
	g.ok("DELETE", "/api/u/"+rq.Token+"/files/"+id, nil, 200)
	ended(code)
	if !s7Wait(released) {
		t.Fatal("room still held after the guest cancelled the upload")
	}
	if _, ok := srv.uploadLocks.Load(id); ok {
		t.Fatal("the cancelled upload's lock was kept")
	}

	// The idle sweep.
	_, pw3, code := hold("c.iso", "198.51.100.3")
	defer pw3.Close()
	srv.DB.Exec(`UPDATE uploads SET touched_at = 1`)
	srv.CleanupUploads()
	ended(code)
	if !s7Wait(released) {
		t.Fatal("room still held after the sweep removed the upload")
	}

	// Deleting the link.
	_, pw4, code := hold("d.iso", "198.51.100.4")
	defer pw4.Close()
	ana.ok("DELETE", fmt.Sprintf("/api/upload-requests/%d", rq.ID), nil, 200)
	ended(code)
	if !s7Wait(released) {
		t.Fatal("room still held after the link was deleted")
	}
}

// N1: one link runs at most maxChunksPerLink chunks at once, from any
// number of addresses.
func TestSec7LinkChunkCap(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 1 << 30})
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	srv := srvOf(e)
	var pws []*io.PipeWriter
	defer func() {
		for _, pw := range pws {
			pw.Close()
		}
	}()
	key := fmt.Sprintf("link:%d", rq.ID)
	for i := range maxChunksPerLink {
		addr := fmt.Sprintf("203.0.113.%d", i+1)
		id := s7LinkUpload(t, e.client(), rq.Token, fmt.Sprintf("f%d", i), 1<<20, addr)
		pw, _ := s7Trickle(e, rq.Token, id, 1<<20, addr)
		pws = append(pws, pw)
	}
	if !s7Wait(func() bool { return s7Slots(srv, key) == maxChunksPerLink }) {
		t.Fatalf("%d chunks running, want %d", s7Slots(srv, key), maxChunksPerLink)
	}
	g := e.client()
	id := s7LinkUpload(t, g, rq.Token, "more", 1<<20, "203.0.113.200")
	if code, out := g.do("PATCH", "/api/u/"+rq.Token+"/files/"+id, []byte("x"), "Upload-Offset", "0", "X-Forwarded-For", "203.0.113.200"); code != http.StatusServiceUnavailable {
		t.Fatalf("chunk past the link's cap = %d %s", code, out)
	}
	// The cap is on chunks running, not on uploads: once one ends, the
	// next goes through.
	pws[0].Close()
	if !s7Wait(func() bool { return s7Slots(srv, key) < maxChunksPerLink }) {
		t.Fatal("a chunk that ended kept its turn")
	}
	if code, out := g.do("PATCH", "/api/u/"+rq.Token+"/files/"+id, []byte("x"), "Upload-Offset", "0", "X-Forwarded-For", "203.0.113.200"); code != 200 {
		t.Fatalf("chunk after a turn freed = %d %s", code, out)
	}
}

// N1: a disk too small for many stalled chunks stays usable, even when
// one address keeps cancelling its uploads to start new ones. Needs root
// to mount a small tmpfs.
func TestSec7SelfCancelDoesNotStackDiskHold(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to mount a tmpfs")
	}
	e, admin, _ := ncEnv(t)
	media := filepath.Join(e.disks, "media")
	if out, err := exec.Command("mount", "-t", "tmpfs", "-o", "size=300m", "tmpfs", media).CombinedOutput(); err != nil {
		t.Skip("no tmpfs: ", strings.TrimSpace(string(out)))
	}
	defer exec.Command("umount", "-l", media).Run()
	os.MkdirAll(filepath.Join(media, "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	g := e.client()
	var pws []*io.PipeWriter
	defer func() {
		for _, pw := range pws {
			pw.Close()
		}
	}()
	for i := range 12 {
		id := s7LinkUpload(t, g, rq.Token, fmt.Sprintf("f%d", i), 32<<20, "198.51.100.1")
		pw, _ := s7Trickle(e, rq.Token, id, 32<<20, "198.51.100.1")
		pws = append(pws, pw)
		time.Sleep(50 * time.Millisecond)
		g.do("DELETE", "/api/u/"+rq.Token+"/files/"+id, nil, "X-Forwarded-For", "198.51.100.1")
	}
	code, out := admin.do("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "", "name": "legit.jpg", "size": 200 << 20})
	if code != 200 {
		t.Fatalf("200 MB upload to the 300 MB disk = %d %s", code, out)
	}
	var up struct{ ID string }
	json.Unmarshal(out, &up)
	if c, o := admin.do("PATCH", "/api/uploads/"+up.ID, make([]byte, 20<<20), "Upload-Offset", "0"); c != 200 {
		t.Fatalf("20 MB chunk = %d %s", c, o)
	}
}

// N2: a Nextcloud chunk PUT with no length holds one step of room, not
// all the room it could get.
func TestSec7NCChunkedPutHoldsOneStep(t *testing.T) {
	e, _, pw := s6NCUser(t, map[string]any{})
	srv := srvOf(e)
	dest := e.ts.URL + "/remote.php/dav/files/ana/x.bin"
	up := "/remote.php/dav/uploads/ana/hold1"
	if code, out := davReq(t, e, "MKCOL", up, "ana", pw, "", "Destination", dest); code != 201 {
		t.Fatalf("MKCOL = %d %s", code, out)
	}
	pr, pw2 := io.Pipe()
	defer pw2.Close()
	req, _ := http.NewRequest("PUT", e.ts.URL+up+"/1", pr)
	req.SetBasicAuth("ana", pw)
	req.Header.Set("Destination", dest)
	done := make(chan int, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- -1
			return
		}
		res.Body.Close()
		done <- res.StatusCode
	}()
	go pw2.Write([]byte("x"))
	if !s7Wait(func() bool { return srv.writing.get("disk:private") > 0 }) {
		t.Fatal("the chunk took no room")
	}
	if n := srv.writing.get("disk:private"); n > chunkStep {
		t.Fatalf("a length-less chunk that sent a byte holds %d bytes of the disk", n)
	}
	// It still arrives whole, past a step.
	go func() {
		pw2.Write(make([]byte, 3*chunkStep))
		pw2.Close()
	}()
	if code := <-done; code != 201 {
		t.Fatalf("chunk PUT = %d", code)
	}
	if n := srv.writing.get("disk:private"); n != 0 {
		t.Fatalf("%d bytes still held after the chunk", n)
	}
}

// N2 with a real small disk: while a length-less chunk trickles, the rest
// of the disk stays usable. Needs root to mount a tmpfs.
func TestSec7NCChunkedPutLeavesDisk(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to mount a tmpfs")
	}
	e, _, pw := s6NCUser(t, map[string]any{})
	priv := filepath.Join(e.disks, "private")
	if out, err := exec.Command("mount", "-t", "tmpfs", "-o", "size=1200m", "tmpfs", priv).CombinedOutput(); err != nil {
		t.Skip("no tmpfs: ", strings.TrimSpace(string(out)))
	}
	defer exec.Command("umount", "-l", priv).Run()
	os.MkdirAll(filepath.Join(priv, "ana"), 0o755)
	os.MkdirAll(filepath.Join(priv, "paulo"), 0o755)
	dest := e.ts.URL + "/remote.php/dav/files/ana/x.bin"
	up := "/remote.php/dav/uploads/ana/hold1"
	if code, out := davReq(t, e, "MKCOL", up, "ana", pw, "", "Destination", dest); code != 201 {
		t.Fatalf("MKCOL = %d %s", code, out)
	}
	pr, pw2 := io.Pipe()
	defer pw2.Close()
	req, _ := http.NewRequest("PUT", e.ts.URL+up+"/1", pr)
	req.SetBasicAuth("ana", pw)
	req.Header.Set("Destination", dest)
	go func() {
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	go pw2.Write([]byte("x"))
	s7Wait(func() bool { return srvOf(e).writing.get("disk:private") > 0 })
	admin := e.client()
	admin.ok("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	if code, out := admin.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "paulo", "name": "legit.jpg", "size": 600 << 20}); code != 200 {
		t.Fatalf("600 MB upload to the 1200 MB disk while a chunk trickles = %d %s", code, out)
	}
}

func s7Cookie(c *client, path, prefix string) string {
	u, _ := http.NewRequest("GET", c.e.ts.URL+path, nil)
	for _, ck := range c.c.Jar.Cookies(u.URL) {
		if strings.HasPrefix(ck.Name, prefix) {
			return ck.Value
		}
	}
	return ""
}

// N3: the folders cookie doesn't say which folder the uploader got (so
// which names are taken), and still brings them back to it.
func TestSec7FolderCookieSealed(t *testing.T) {
	e, admin, _ := ncEnv(t)
	drop := filepath.Join(e.disks, "media", "Drop")
	os.MkdirAll(filepath.Join(drop, "finance"), 0o755)
	os.MkdirAll(filepath.Join(drop, "finance (1)"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	g := e.client()
	if code, out := putThrough(g, rq.Token, "a.txt", "finance", []byte("1")); code != 200 {
		t.Fatal(code, out)
	}
	v := s7Cookie(g, "/api/u/"+rq.Token+"/files", "browsy_upfolders_")
	if v == "" {
		t.Fatal("no folders cookie")
	}
	for _, part := range strings.Split(v, ".") {
		b, _ := base64.RawURLEncoding.DecodeString(part)
		if bytes.Contains(b, []byte("finance")) || strings.Contains(part, "finance") {
			t.Fatalf("the cookie shows the folder name: %q", b)
		}
	}
	if code, out := putThrough(g, rq.Token, "b.txt", "finance", []byte("2")); code != 200 {
		t.Fatal(code, out)
	}
	for _, f := range []string{"a.txt", "b.txt"} {
		if _, err := os.Stat(filepath.Join(drop, "finance (2)", f)); err != nil {
			t.Fatalf("%s is not in the uploader's own folder: %v", f, err)
		}
	}
}

// N4: a deleted link's folders cookie and unfinished uploads don't carry
// over to a link made later with the same id.
func TestSec7LinkIDReuse(t *testing.T) {
	e, admin, _ := ncEnv(t)
	srv := srvOf(e)
	os.MkdirAll(filepath.Join(e.disks, "media", "Mine"), 0o755)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop", "Public"), 0o755)
	var x reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Mine"}, 201), &x)
	att := e.client()
	if code, out := putThrough(att, x.Token, "a.txt", "Public", []byte("1")); code != 200 {
		t.Fatal(code, out)
	}
	ck := s7Cookie(att, "/api/u/"+x.Token+"/files", "browsy_upfolders_")
	var tmps []string
	for i := range 5 {
		id := s7LinkUpload(t, att, x.Token, fmt.Sprintf("junk%d", i), 100, "198.51.100.9")
		tmps = append(tmps, filepath.Join(e.disks, "media", ".browsy-tmp", id))
	}
	admin.ok("DELETE", fmt.Sprintf("/api/upload-requests/%d", x.ID), nil, 200)
	for _, p := range tmps {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("a deleted link's unfinished upload kept its file %s", p)
		}
	}
	var y reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &y)
	var list []map[string]any
	json.Unmarshal(admin.ok("GET", fmt.Sprintf("/api/upload-requests/%d/uploads", y.ID), nil, 200), &list)
	if len(list) != 0 {
		t.Fatalf("the new link (id %d, old %d) shows %d unfinished uploads of the deleted one", y.ID, x.ID, len(list))
	}
	g := e.client()
	code, out := g.do("POST", "/api/u/"+y.Token+"/files", map[string]any{"name": "evil.html", "size": 3, "from": "Public"},
		"Cookie", fmt.Sprintf("browsy_upfolders_%d=%s", y.ID, ck))
	if code != 200 {
		t.Fatal(code, string(out))
	}
	var up struct{ ID string }
	json.Unmarshal(out, &up)
	g.do("PATCH", "/api/u/"+y.Token+"/files/"+up.ID, []byte("<b>"), "Upload-Offset", "0")
	if _, err := os.Stat(filepath.Join(e.disks, "media", "Drop", "Public", "evil.html")); err == nil {
		t.Fatal("an old link's cookie put a file into an existing folder of the new link")
	}

	// Rows left by a link that is gone (an older version deleted links
	// without them) are swept.
	srv.DB.Exec(`INSERT INTO uploads(id, user_id, disk, dir, name, size, conflict, request_id, touched_at, ip) VALUES ('orphan', 1, 'media', 'Drop', 'o', 10, 'rename', 9999, ?, '')`, time.Now().Unix())
	srv.CleanupUploads()
	var n int
	srv.DB.QueryRow(`SELECT COUNT(*) FROM uploads WHERE id = 'orphan'`).Scan(&n)
	if n != 0 {
		t.Fatal("an upload of a link that is gone was kept")
	}
}
