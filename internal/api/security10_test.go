package api

import (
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

	"github.com/GatoSerio/browsy/internal/auth"
)

// r5pipeChunk starts a PATCH whose body is fed by the returned writer.
func r5pipeChunk(e *env, tok, id string, size int64, addr string, res chan<- string) *io.PipeWriter {
	pr, pw := io.Pipe()
	req, _ := http.NewRequest("PATCH", e.ts.URL+"/api/u/"+tok+"/files/"+id, pr)
	req.ContentLength = size
	req.Header.Set("X-Browsy", "1")
	req.Header.Set("Upload-Offset", "0")
	req.Header.Set("X-Forwarded-For", addr)
	go func() {
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			res <- "err " + err.Error()
			return
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		res <- fmt.Sprintf("%d %s", r.StatusCode, b)
	}()
	return pw
}

// R5: an address whose own 4 chunk slots are full makes, with every extra
// chunk request, stopSlowChunk kill someone else's slow chunk on the link,
// though the link itself has free slots (the kill frees nothing for it).
func TestSec10SlowStopWhenOnlyAddrFull(t *testing.T) {
	oldSlow := slowChunkAfter
	slowChunkAfter = 2 * time.Second
	defer func() { slowChunkAfter = oldSlow }()
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	srv := srvOf(e)
	key := "link:" + strconv.FormatInt(rq.ID, 10)

	// Victim: one slow mobile chunk (8 KB/s) from its own address.
	vres := make(chan string, 1)
	vid := s7LinkUpload(t, e.client(), rq.Token, "victim.bin", 4<<20, "192.0.2.10")
	vw := r5pipeChunk(e, rq.Token, vid, 4<<20, "192.0.2.10", vres)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	feed := func(w *io.PipeWriter, n int, every time.Duration) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tk := time.NewTicker(every)
			defer tk.Stop()
			buf := make([]byte, n)
			for {
				select {
				case <-stop:
					w.CloseWithError(io.ErrUnexpectedEOF)
					return
				case <-tk.C:
					if _, err := w.Write(buf); err != nil {
						return
					}
				}
			}
		}()
	}
	feed(vw, 800, 100*time.Millisecond) // 8 KB/s

	// Attacker: 4 fast chunks from one address (fills its addr slots only).
	ares := make(chan string, 8)
	for i := range maxChunksPerAddr {
		id := s7LinkUpload(t, e.client(), rq.Token, fmt.Sprintf("a%d", i), 30<<20, "203.0.113.1")
		feed(r5pipeChunk(e, rq.Token, id, 30<<20, "203.0.113.1", ares), 8<<10, 100*time.Millisecond) // 80 KB/s
	}
	if !s7Wait(func() bool { return s7Slots(srv, key) == maxChunksPerAddr+1 }) {
		t.Fatalf("slots = %d", s7Slots(srv, key))
	}
	time.Sleep(slowChunkAfter + 500*time.Millisecond)
	// One more request from the attacker: refused for its address, but...
	aid := s7LinkUpload(t, e.client(), rq.Token, "extra", 10, "203.0.113.1")
	code, out := e.client().do("PATCH", "/api/u/"+rq.Token+"/files/"+aid, []byte("0123456789"), "Upload-Offset", "0", "X-Forwarded-For", "203.0.113.1")
	t.Logf("attacker extra chunk: %d %s; link slots %d/%d", code, out, s7Slots(srv, key), maxChunksPerLink)
	select {
	case v := <-vres:
		t.Errorf("CONFIRMED: victim's chunk stopped though the link had free slots: %s", v)
	case <-time.After(time.Second):
		t.Logf("victim chunk still running")
	}
	close(stop)
	wg.Wait()
}

// R5: a slow stop that lands after the last bytes arrived (during f.Sync /
// the DB update) answers 503 with offset == size and does not finish the
// upload. PublicUpload.tsx then leaves its loop (offset < size false) and
// shows "done": the file never reaches the folder.
func TestSec10SlowStopAfterLastByte(t *testing.T) {
	oldSlow := slowChunkAfter
	slowChunkAfter = 0
	defer func() { slowChunkAfter = oldSlow; afterChunkCopy = nil }()
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	srv := srvOf(e)
	key := "link:" + strconv.FormatInt(rq.ID, 10)
	// Stand-in for "someone asks for a slot while the sync runs": the chunk
	// is slow overall and is the one picked.
	afterChunkCopy = func(a *activeChunk) {
		if a.group == key {
			a.started = time.Now().Add(-time.Hour) // slow on average
			srv.stopSlowChunk(key, time.Now())
		}
	}
	g := e.client()
	id := s7LinkUpload(t, g, rq.Token, "last.txt", 5, "192.0.2.10")
	code, out := g.do("PATCH", "/api/u/"+rq.Token+"/files/"+id, []byte("hello"), "Upload-Offset", "0", "X-Forwarded-For", "192.0.2.10")
	t.Logf("last chunk: %d %s", code, out)
	afterChunkCopy = nil
	code2, out2 := g.do("GET", "/api/u/"+rq.Token+"/files/"+id, nil, "X-Forwarded-For", "192.0.2.10")
	t.Logf("status: %d %s", code2, out2)
	ents, _ := os.ReadDir(filepath.Join(e.disks, "media", "Drop"))
	t.Logf("Drop has %d entries", len(ents))
	if code == 503 && len(ents) == 0 {
		t.Errorf("CONFIRMED: all bytes received, upload not finished, 503 offset=size (client then stops sending)")
	}
}

// R5: renameChecked puts a rename back when the tree lands on a closed
// name; if something appeared at the source meanwhile (the person can make
// a folder there: it's their name), the put-back fails and the content
// stays on the closed path (only logged). Here the first race (adding
// "inner" after the pre-check) is taken as won: renameChecked is called
// directly.
func TestSec10RenameBackFails(t *testing.T) {
	v := secSetup(t)
	grantTo(v.admin, v.kidID, "media", "family/sub/nd/inner", "none")
	srv := srvOf(v.e)
	var u *auth.User
	row := srv.DB.QueryRow(`SELECT `+auth.UserCols+` FROM users u WHERE u.id = ?`, v.kidID)
	u = &auth.User{}
	dest, done := auth.UserDest(u)
	if err := row.Scan(dest...); err != nil {
		t.Fatal(err)
	}
	done()
	src := filepath.Join(v.media, "family/sub/x")
	dst := filepath.Join(v.media, "family/sub/nd")
	hits := 0
	for try := 0; try < 300 && hits == 0; try++ {
		os.RemoveAll(src)
		os.RemoveAll(dst)
		os.MkdirAll(filepath.Join(src, "inner"), 0o755)
		os.WriteFile(filepath.Join(src, "inner/planted.txt"), []byte("p"), 0o644)
		stop := make(chan struct{})
		fin := make(chan struct{})
		go func() { // kid re-making "x" with something in it
			defer close(fin)
			for {
				select {
				case <-stop:
					return
				default:
				}
				if os.Mkdir(src, 0o755) == nil {
					os.WriteFile(filepath.Join(src, "f"), nil, 0o644)
				}
			}
		}()
		err := srv.renameChecked(u, v.media, src, dst, "media", "family/sub/nd")
		close(stop)
		<-fin
		if err != nil && s8Exists(filepath.Join(dst, "inner/planted.txt")) {
			hits++
			t.Errorf("CONFIRMED (try %d): renameChecked returned %v but planted file stays at closed family/sub/nd/inner", try, err)
		}
	}
}
