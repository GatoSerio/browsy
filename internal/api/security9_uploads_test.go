package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// R4-1: four addresses trickling one byte per (bodyIdle - margin) hold all
// 16 per-link chunk slots for far longer than bodyIdle: legit guests get 503.
func TestSec9UpLinkSlotsHeldByTrickle(t *testing.T) {
	old, oldSlow := bodyIdle, slowChunkAfter
	bodyIdle, slowChunkAfter = 1500*time.Millisecond, 2*time.Second
	defer func() { bodyIdle, slowChunkAfter = old, oldSlow }()
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	srv := srvOf(e)
	key := "link:" + strconv.FormatInt(rq.ID, 10)
	var writers []*io.PipeWriter
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := range maxChunksPerLink {
		addr := fmt.Sprintf("203.0.113.%d", i/maxChunksPerAddr+1)
		id := s7LinkUpload(t, e.client(), rq.Token, fmt.Sprintf("big%d", i), 30<<20, addr)
		pr, pw := io.Pipe()
		writers = append(writers, pw)
		req, _ := http.NewRequest("PATCH", e.ts.URL+"/api/u/"+rq.Token+"/files/"+id, pr)
		req.ContentLength = 30 << 20
		req.Header.Set("X-Browsy", "1")
		req.Header.Set("Upload-Offset", "0")
		req.Header.Set("X-Forwarded-For", addr)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res, err := http.DefaultClient.Do(req); err == nil {
				res.Body.Close()
			}
		}()
		go func() {
			tk := time.NewTicker(time.Second)
			defer tk.Stop()
			for {
				select {
				case <-stop:
					pw.CloseWithError(io.ErrUnexpectedEOF)
					return
				case <-tk.C:
					pw.Write([]byte("x"))
				}
			}
		}()
	}
	if !s7Wait(func() bool { return s7Slots(srv, key) == maxChunksPerLink }) {
		t.Fatalf("slots = %d", s7Slots(srv, key))
	}
	// Wait 4x bodyIdle: still all held.
	time.Sleep(4 * bodyIdle)
	g := e.client()
	id := s7LinkUpload(t, g, rq.Token, "legit.txt", 5, "192.0.2.77")
	code, out := g.do("PATCH", "/api/u/"+rq.Token+"/files/"+id, []byte("hello"), "Upload-Offset", "0", "X-Forwarded-For", "192.0.2.77")
	t.Logf("legit guest chunk after %v of trickle (bodyIdle %v): %d %s; slots %d; linkroom held %d",
		4*bodyIdle, bodyIdle, code, out, s7Slots(srv, key), srv.writing.get("linkroom:"+strconv.FormatInt(rq.ID, 10)))
	close(stop)
	wg.Wait()
	if code == 503 {
		t.Errorf("CONFIRMED: link blocked by trickling chunks beyond bodyIdle")
	}
}

// R4-2: the link's MaxBytes under heavy parallel finishing + chunks.
func TestSec9UpLinkMaxBytesRace(t *testing.T) {
	for round := range 5 {
		e, admin, _ := ncEnv(t)
		os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
		const max = 1_000_000
		var rq reqView
		json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop", "maxBytes": max}, 201), &rq)
		type up struct {
			id, addr string
			size     int
		}
		var ups []up
		for i := range 24 {
			addr := fmt.Sprintf("198.51.100.%d", i/4+1)
			size := 60_000 + (i%5)*10_000
			code, out := e.client().do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": fmt.Sprintf("f%d", i), "size": size}, "X-Forwarded-For", addr)
			if code != 200 {
				continue
			}
			var u struct{ ID string }
			json.Unmarshal(out, &u)
			ups = append(ups, up{u.ID, addr, size})
		}
		var wg sync.WaitGroup
		var codesMu sync.Mutex
		codes := map[int]int{}
		defer func() { t.Logf("codes %v", codes) }()
		start := make(chan struct{})
		for _, u := range ups {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for try := 0; try < 400; try++ {
					req, _ := http.NewRequest("PATCH", e.ts.URL+"/api/u/"+rq.Token+"/files/"+u.id, bytes.NewReader(make([]byte, u.size)))
					req.Header.Set("X-Browsy", "1")
					req.Header.Set("Upload-Offset", "0")
					req.Header.Set("X-Forwarded-For", u.addr)
					res, err := http.DefaultClient.Do(req)
					if err != nil {
						return
					}
					io.Copy(io.Discard, res.Body)
					res.Body.Close()
					if res.StatusCode != 503 {
						if res.StatusCode != 200 {
							codesMu.Lock()
							codes[res.StatusCode]++
							codesMu.Unlock()
						}
						return
					}
					time.Sleep(time.Millisecond)
				}
			}()
		}
		close(start)
		wg.Wait()
		var charged, bytesN int64
		srvOf(e).DB.QueryRow(`SELECT charged, bytes FROM upload_requests WHERE id = ?`, rq.ID).Scan(&charged, &bytesN)
		var pend int64
		srvOf(e).DB.QueryRow(`SELECT COALESCE(SUM(received),0) FROM uploads WHERE request_id = ?`, rq.ID).Scan(&pend)
		stored := dosTreeBytes(filepath.Join(e.disks, "media", "Drop"))
		t.Logf("round %d: %d uploads, charged %d, bytes %d, pending received %d, stored %d (max %d)", round, len(ups), charged, bytesN, pend, stored, max)
		if charged+pend > max || stored > max {
			t.Errorf("CONFIRMED: link over MaxBytes")
		}
	}
}

// R4-3: owner's space limit under the same parallel link load.
func TestSec9UpLinkQuotaRace(t *testing.T) {
	for round := range 5 {
		const quota = 1_000_000
		e, ana := dosQuotaUser(t, map[string]any{"quota": quota})
		var rq reqView
		json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
		type up struct {
			id, addr string
			size     int
		}
		var ups []up
		for i := range 24 {
			addr := fmt.Sprintf("198.51.100.%d", i/4+1)
			size := 60_000 + (i%5)*10_000
			code, out := e.client().do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": fmt.Sprintf("f%d", i), "size": size}, "X-Forwarded-For", addr)
			if code != 200 {
				continue
			}
			var u struct{ ID string }
			json.Unmarshal(out, &u)
			ups = append(ups, up{u.ID, addr, size})
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, u := range ups {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for try := 0; try < 400; try++ {
					req, _ := http.NewRequest("PATCH", e.ts.URL+"/api/u/"+rq.Token+"/files/"+u.id, bytes.NewReader(make([]byte, u.size)))
					req.Header.Set("X-Browsy", "1")
					req.Header.Set("Upload-Offset", "0")
					req.Header.Set("X-Forwarded-For", u.addr)
					res, err := http.DefaultClient.Do(req)
					if err != nil {
						return
					}
					io.Copy(io.Discard, res.Body)
					res.Body.Close()
					if res.StatusCode != 503 {
						return
					}
					time.Sleep(time.Millisecond)
				}
			}()
		}
		close(start)
		wg.Wait()
		stored := dosTreeBytes(filepath.Join(e.disks, "private", "ana"))
		var pend int64
		srvOf(e).DB.QueryRow(`SELECT COALESCE(SUM(received),0) FROM uploads`).Scan(&pend)
		t.Logf("round %d: stored %d + pending %d (quota %d)", round, stored, pend, quota)
		if stored+pend > quota {
			t.Errorf("CONFIRMED: over quota")
		}
	}
}

// R4-4: inode reuse (ext4): a folder guest 1 made, removed, then made again
// by guest 2 with the same name gets the same inode; guest 1's cookie then
// matches guest 2's folder.
func TestSec9UpMadeFolderInodeReuse(t *testing.T) {
	e, admin, _ := ncEnv(t)
	drop := filepath.Join(e.disks, "media", "Drop")
	os.MkdirAll(drop, 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	create := func(g *client, name, from string) string {
		var up struct{ ID string }
		json.Unmarshal(s6ok(g, "POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": name, "size": 3, "from": from}, 200), &up)
		return up.ID
	}
	g1, g2 := e.client(), e.client()
	id := create(g1, "one.txt", "Alice")
	st1, _ := os.Stat(filepath.Join(drop, "Alice"))
	s6ok(g1, "DELETE", "/api/u/"+rq.Token+"/files/"+id, nil, 200) // folder removed (empty)
	id2 := create(g2, "two.txt", "Alice")
	st2, _ := os.Stat(filepath.Join(drop, "Alice"))
	s6ok(g2, "PATCH", "/api/u/"+rq.Token+"/files/"+id2, []byte("two"), 200, "Upload-Offset", "0")
	id3 := create(g1, "one.txt", "Alice")
	s6ok(g1, "PATCH", "/api/u/"+rq.Token+"/files/"+id3, []byte("one"), 200, "Upload-Offset", "0")
	ents, _ := os.ReadDir(drop)
	var names []string
	for _, de := range ents {
		sub, _ := os.ReadDir(filepath.Join(drop, de.Name()))
		for _, s := range sub {
			names = append(names, de.Name()+"/"+s.Name())
		}
	}
	_, _ = st1, st2
	t.Logf("tree %v", names)
	if _, err := os.Stat(filepath.Join(drop, "Alice", "one.txt")); err == nil {
		t.Errorf("CONFIRMED: guest 1's upload went into guest 2's folder (inode reused)")
	}
}

// R4-5: owner's own unfinished upload into a link-made folder when the
// guest's upload is cancelled.
func TestSec9UpOwnerUploadIntoMadeFolder(t *testing.T) {
	e, admin, _ := ncEnv(t)
	drop := filepath.Join(e.disks, "media", "Drop")
	os.MkdirAll(drop, 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	g := e.client()
	var up struct{ ID string }
	json.Unmarshal(s6ok(g, "POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "a", "size": 3, "from": "Bob"}, 200), &up)
	var own struct{ ID string }
	json.Unmarshal(admin.ok("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "Drop/Bob", "name": "mine.bin", "size": 4}, 200), &own)
	s6ok(admin, "PATCH", "/api/uploads/"+own.ID, []byte("ab"), 200, "Upload-Offset", "0")
	s6ok(g, "DELETE", "/api/u/"+rq.Token+"/files/"+up.ID, nil, 200)
	_, err := os.Stat(filepath.Join(drop, "Bob"))
	t.Logf("folder after guest cancel: %v", err)
	code, out := admin.do("PATCH", "/api/uploads/"+own.ID, []byte("cd"), "Upload-Offset", "2")
	t.Logf("owner's last chunk: %d %s", code, out)
	if _, err := os.Stat(filepath.Join(drop, "Bob", "mine.bin")); err != nil {
		t.Errorf("CONFIRMED: owner's upload lost: %v", err)
	}
}

// R4-6: one address burns a link's hourly file budget with create+cancel
// cycles; a legit guest is refused for the rest of the hour (and a restart
// no longer clears it).
func TestSec9UpLinkHourlyBudgetBurn(t *testing.T) {
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	g := e.client()
	start := time.Now()
	n := 0
	for i := range linkFilesHourly + 5 {
		code, out := g.do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "x", "size": 1}, "X-Forwarded-For", "203.0.113.9")
		if code != 200 {
			t.Logf("attacker create %d refused: %d %s", i, code, out)
			break
		}
		var up struct{ ID string }
		json.Unmarshal(out, &up)
		g.do("DELETE", "/api/u/"+rq.Token+"/files/"+up.ID, nil, "X-Forwarded-For", "203.0.113.9")
		n++
	}
	code, out := e.client().do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "legit.pdf", "size": 1000}, "X-Forwarded-For", "192.0.2.50")
	t.Logf("attacker made %d create+cancel cycles in %v from one address; legit guest: %d %s", n, time.Since(start), code, out)
	if code == 429 {
		t.Errorf("CONFIRMED: link's hourly budget burned by one address")
	}
}
