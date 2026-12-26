package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// Fourth round, uploads: link ids never reused, a cap on Nextcloud chunk
// PUTs, the hourly link count kept across restarts, empty uploader folders
// removed, link size limits counting what arrived, and upload files of
// deleted accounts removed.

// Upload-link ids are not given again after a link is deleted.
func TestSec8LinkIDsNotReused(t *testing.T) {
	_, ana := dosQuotaUser(t, map[string]any{})
	var a, b reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &a)
	ana.ok("DELETE", fmt.Sprintf("/api/upload-requests/%d", a.ID), nil, 200)
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &b)
	if b.ID == a.ID {
		t.Fatalf("a deleted link's id %d was given to a new link", a.ID)
	}
}

// Nextcloud chunk PUTs: at most maxChunksPerUser at once per person; past
// that 503 with Retry-After; every slot is given back.
func TestSec8NCChunkPutCap(t *testing.T) {
	e, _, pw := s6NCUser(t, map[string]any{})
	srv := srvOf(e)
	key := "nc:" + strconv.FormatInt(userID(t, e, "ana"), 10)
	dest := e.ts.URL + "/remote.php/dav/files/ana/x.bin"
	up := "/remote.php/dav/uploads/ana/cap1"
	if code, out := davReq(t, e, "MKCOL", up, "ana", pw, "", "Destination", dest); code != 201 {
		t.Fatalf("MKCOL = %d %s", code, out)
	}
	var pipes []*io.PipeWriter
	var codes []chan int
	for i := range maxChunksPerUser {
		pr, w := io.Pipe()
		req, _ := http.NewRequest("PUT", e.ts.URL+up+fmt.Sprintf("/%d", i+1), pr)
		req.SetBasicAuth("ana", pw)
		c := make(chan int, 1)
		go func() {
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				c <- -1
				return
			}
			res.Body.Close()
			c <- res.StatusCode
		}()
		go w.Write([]byte("x"))
		pipes, codes = append(pipes, w), append(codes, c)
	}
	if !s7Wait(func() bool { return s7Slots(srv, key) == maxChunksPerUser }) {
		t.Fatalf("slots held = %d", s7Slots(srv, key))
	}
	req, _ := http.NewRequest("PUT", e.ts.URL+up+"/99", nil)
	req.SetBasicAuth("ana", pw)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 503 || res.Header.Get("Retry-After") == "" {
		t.Fatalf("chunk PUT past the cap = %d (Retry-After %q)", res.StatusCode, res.Header.Get("Retry-After"))
	}
	// Half end normally, half hang up.
	for i, w := range pipes {
		if i%2 == 0 {
			w.Close()
		} else {
			w.CloseWithError(io.ErrUnexpectedEOF)
		}
	}
	for _, c := range codes {
		<-c
	}
	if !s7Wait(func() bool { return s7Slots(srv, key) == 0 }) {
		t.Fatalf("slots still held after the chunks ended: %d", s7Slots(srv, key))
	}
	if code, out := davReq(t, e, "PUT", up+"/100", "ana", pw, "y"); code != 201 {
		t.Fatalf("chunk PUT after the others ended = %d %s", code, out)
	}
}

// The hourly file count of a link survives a restart (a new Server on the
// same database), and starts again after an hour.
func TestSec8LinkHourlyCountSurvivesRestart(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{})
	srv := srvOf(e)
	var rq reqView
	json.Unmarshal(ana.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana"}, 201), &rq)
	ctx := context.Background()
	for i := range linkFilesHourly {
		if !srv.takeLinkFile(ctx, rq.ID) {
			t.Fatalf("file %d refused under the cap", i)
		}
	}
	if srv.takeLinkFile(ctx, rq.ID) {
		t.Fatal("file past the hourly cap taken")
	}
	restarted := New(srv.Cfg, srv.DB, nil, "test")
	if restarted.takeLinkFile(ctx, rq.ID) {
		t.Fatal("a restart reset the hourly count")
	}
	srv.DB.Exec(`UPDATE upload_requests SET hour_start = ? WHERE id = ?`, time.Now().Add(-61*time.Minute).Unix(), rq.ID)
	if !restarted.takeLinkFile(ctx, rq.ID) {
		t.Fatal("still refused an hour later")
	}
	var n int
	srv.DB.QueryRow(`SELECT hour_files FROM upload_requests WHERE id = ?`, rq.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("new hour counts %d files", n)
	}
}

// An uploader folder a link made is removed when its upload is cancelled,
// swept or its link deleted, if it is left empty; a folder that was there
// before, or that has files, stays.
func TestSec8EmptyUploaderFolderRemoved(t *testing.T) {
	e, admin, _ := ncEnv(t)
	srv := srvOf(e)
	drop := filepath.Join(e.disks, "media", "Drop")
	os.MkdirAll(filepath.Join(drop, "Bea"), 0o755) // there before
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop"}, 201), &rq)
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(drop, name)); return err == nil }
	create := func(g *client, from string) string {
		t.Helper()
		var up struct{ ID string }
		json.Unmarshal(s6ok(g, "POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "a.bin", "size": 10, "from": from}, 200), &up)
		return up.ID
	}

	// Cancelled by the uploader: the folder it made goes, the old one stays.
	g := e.client()
	id := create(g, "Bea")
	if !exists("Bea (1)") {
		t.Fatal("no uploader folder made")
	}
	s6ok(g, "DELETE", "/api/u/"+rq.Token+"/files/"+id, nil, 200)
	if exists("Bea (1)") {
		t.Fatal("empty uploader folder left after cancel")
	}
	if !exists("Bea") {
		t.Fatal("a folder that was there before was removed")
	}

	// Two uploads into one folder: it stays while the other is open, and
	// once it has a file.
	g2 := e.client()
	id1 := create(g2, "Cid")
	id2 := create(g2, "Cid")
	s6ok(g2, "DELETE", "/api/u/"+rq.Token+"/files/"+id1, nil, 200)
	if !exists("Cid") {
		t.Fatal("folder removed while another upload goes into it")
	}
	s6ok(g2, "PATCH", "/api/u/"+rq.Token+"/files/"+id2, []byte("0123456789"), 200, "Upload-Offset", "0")
	id3 := create(g2, "Cid")
	s6ok(g2, "DELETE", "/api/u/"+rq.Token+"/files/"+id3, nil, 200)
	if _, err := os.Stat(filepath.Join(drop, "Cid", "a.bin")); err != nil {
		t.Fatal("a finished file's folder was touched:", err)
	}

	// Swept when idle.
	g3 := e.client()
	create(g3, "Dee")
	srv.DB.Exec(`UPDATE uploads SET touched_at = 1`)
	srv.CleanupUploads()
	if exists("Dee") {
		t.Fatal("empty uploader folder left after the sweep")
	}

	// Replaced by the owner with a folder of the same name: not the link's.
	g4 := e.client()
	os.Mkdir(filepath.Join(drop, "Owner's"), 0o755)
	create(g4, "Eve")
	os.Remove(filepath.Join(drop, "Eve"))
	os.Rename(filepath.Join(drop, "Owner's"), filepath.Join(drop, "Eve"))
	admin.ok("DELETE", fmt.Sprintf("/api/upload-requests/%d", rq.ID), nil, 200)
	if !exists("Eve") {
		t.Fatal("a folder made again by the owner was removed")
	}
}

// A link's size limit counts unfinished uploads by what arrived: a guest
// announcing a big file doesn't block others, an announcement over the
// limit alone is refused, and what is stored never passes the limit.
func TestSec8LinkMaxBytesCountsReceived(t *testing.T) {
	e, admin, _ := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "Drop"), 0o755)
	var rq reqView
	json.Unmarshal(admin.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Drop", "maxBytes": 10000}, 201), &rq)
	if code, _ := e.client().do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "huge", "size": 20000}); code != 413 {
		t.Fatalf("announcement over the limit = %d", code)
	}
	a := e.client()
	var upA struct{ ID string }
	json.Unmarshal(s6ok(a, "POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "a.bin", "size": 9000}, 200, "X-Forwarded-For", "198.51.100.1"), &upA)
	s6ok(a, "PATCH", "/api/u/"+rq.Token+"/files/"+upA.ID, []byte("x"), 200, "Upload-Offset", "0", "X-Forwarded-For", "198.51.100.1")
	b := e.client()
	code, out := b.do("POST", "/api/u/"+rq.Token+"/files", map[string]any{"name": "b.bin", "size": 5000}, "X-Forwarded-For", "198.51.100.2")
	if code != 200 {
		t.Fatalf("another guest blocked by an announcement: %d %s", code, out)
	}
	var upB struct{ ID string }
	json.Unmarshal(out, &upB)
	s6ok(b, "PATCH", "/api/u/"+rq.Token+"/files/"+upB.ID, make([]byte, 5000), 200, "Upload-Offset", "0", "X-Forwarded-For", "198.51.100.2")
	// A's announcement no longer fits: the rest of it is refused.
	if code, out := a.do("PATCH", "/api/u/"+rq.Token+"/files/"+upA.ID, make([]byte, 8999), "Upload-Offset", "1", "X-Forwarded-For", "198.51.100.1"); code != 507 {
		t.Fatalf("chunk past the link's limit = %d %s", code, out)
	}
	if n := dosTreeBytes(filepath.Join(e.disks, "media", "Drop")); n > 10000 {
		t.Fatalf("%d bytes stored through a 10000-byte link", n)
	}
	if n := srvOf(e).writing.get("linkroom:" + strconv.FormatInt(rq.ID, 10)); n != 0 {
		t.Fatalf("%d bytes of the link's room still held", n)
	}
}

// Upload files whose rows the database removed (with their account) are
// removed: at account deletion, and by the sweep for any left over.
func TestSec8DeletedUsersUploadFilesRemoved(t *testing.T) {
	e := newEnv(t)
	srv := srvOf(e)
	srv.Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	ana := loginAs(e, "ana")
	ana.ok("GET", "/api/me", nil, 200)
	var up struct{ ID string }
	json.Unmarshal(ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "f.bin", "size": 100}, 200), &up)
	tmp := filepath.Join(e.disks, "private", ".browsy-tmp", up.ID)
	if _, err := os.Stat(tmp); err != nil {
		t.Fatal(err)
	}
	admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d", userID(t, e, "ana")), nil, 200)
	if _, err := os.Stat(tmp); err == nil {
		t.Fatal("a deleted account's upload file was kept")
	}

	// Left over (rows removed by the database alone): swept once old.
	tmpDir := filepath.Join(e.disks, "media", ".browsy-tmp")
	os.MkdirAll(tmpDir, 0o700)
	old, recent, other := filepath.Join(tmpDir, "0123456789abcdef"), filepath.Join(tmpDir, "fedcba9876543210"), filepath.Join(tmpDir, "dav-123")
	for _, p := range []string{old, recent, other} {
		os.WriteFile(p, []byte("x"), 0o600)
	}
	past := time.Now().Add(-2 * strayGrace)
	os.Chtimes(old, past, past)
	os.Chtimes(other, past, past)
	srv.CleanupUploads()
	if _, err := os.Stat(old); err == nil {
		t.Fatal("an old upload file with no row was kept")
	}
	for _, p := range []string{recent, other} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s removed: %v", p, err)
		}
	}
}
