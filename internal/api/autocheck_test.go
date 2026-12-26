package api

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAutoChecks(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	write := func(p string, b []byte) {
		full := filepath.Join(e.disks, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	content := bytes.Repeat([]byte("photo"), 1000)
	write("media/a.jpg", content)
	write("backup/a.jpg", content)
	srv := srvOf(e)
	ctx := context.Background()
	for _, d := range []string{"media", "backup"} {
		srv.Index.ScanDisk(ctx, d)
	}

	// Nothing is kept up to date before the first scan.
	if got := srv.autoTick(ctx, time.Now()); len(got) != 0 {
		t.Fatalf("checks before any scan: %v", got)
	}
	admin.ok("PUT", "/api/autocheck/dupes", map[string]any{"enabled": true}, 409)

	admin.ok("POST", "/api/dupes/scan", map[string]any{"disks": []string{"media", "backup"}}, 202)
	admin.waitJobs()
	var info autoConfig
	json.Unmarshal(admin.ok("GET", "/api/autocheck/dupes", nil, 200), &info)
	if !info.Enabled || info.CheckedAt == nil || len(info.Disks) != 2 || info.Pending {
		t.Fatalf("after the scan: %+v", info)
	}
	total := func() int {
		var res struct{ Result struct{ Total int } }
		json.Unmarshal(admin.ok("GET", "/api/dupes", nil, 200), &res)
		return res.Result.Total
	}
	if total() != 1 {
		t.Fatal("first scan found no duplicates")
	}

	// No changes: nothing to do.
	srv.auto.mu.Lock()
	srv.auto.quiet = 0
	srv.auto.mu.Unlock()
	if got := srv.autoTick(ctx, time.Now()); len(got) != 0 {
		t.Fatalf("checked without changes: %v", got)
	}

	// New copies arrive: once things are quiet they are found on their own.
	other := bytes.Repeat([]byte("video"), 2000)
	write("media/clip.mp4", other)
	write("backup/old/clip.mp4", other)
	srv.Index.RefreshDir(ctx, "media", "")
	srv.Index.RefreshDir(ctx, "backup", "")
	json.Unmarshal(admin.ok("GET", "/api/autocheck/dupes", nil, 200), &info)
	if !info.Pending {
		t.Fatalf("changes not pending: %+v", info)
	}
	srv.auto.mu.Lock()
	srv.auto.quiet = time.Hour
	srv.auto.mu.Unlock()
	if got := srv.autoTick(ctx, time.Now()); len(got) != 0 {
		t.Fatalf("checked before things were quiet: %v", got)
	}
	if got := srv.autoTick(ctx, time.Now().Add(2*time.Hour)); len(got) != 1 || got[0] != autoKindDupes {
		t.Fatalf("not checked after a quiet hour: %v", got)
	}
	waitAuto(t, srv, autoKindDupes)
	if n := total(); n != 2 {
		t.Fatalf("new copies not found automatically: %d groups", n)
	}

	// A rename keeps the file's hash: it is still listed, nothing is read.
	os.Rename(filepath.Join(e.disks, "media", "clip.mp4"), filepath.Join(e.disks, "media", "holiday.mp4"))
	srv.Index.RefreshDir(ctx, "media", "")
	var full string
	srv.DB.QueryRow(`SELECT COALESCE(full, '') FROM hashes WHERE disk = 'media' AND path = 'holiday.mp4'`).Scan(&full)
	if full == "" {
		t.Fatal("hash lost on rename")
	}
	if n := total(); n != 2 {
		t.Fatalf("renamed copy dropped from the results: %d groups", n)
	}
	// So does a folder move, for everything inside.
	os.Rename(filepath.Join(e.disks, "backup", "old"), filepath.Join(e.disks, "backup", "archive"))
	srv.Index.RefreshDir(ctx, "backup", "")
	srv.DB.QueryRow(`SELECT COALESCE(full, '') FROM hashes WHERE disk = 'backup' AND path = 'archive/clip.mp4'`).Scan(&full)
	if full == "" {
		t.Fatal("hash lost on folder move")
	}

	// Someone who sees only one of the disks is not told about the other.
	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "kid", "password": "kid-password-1"}, 200), &kid)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "", "access": "read"}, 200)
	k := e.client()
	k.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "kid-password-1"}, 200)
	var seen autoConfig
	json.Unmarshal(k.ok("GET", "/api/autocheck/dupes", nil, 200), &seen)
	if len(seen.Disks) != 1 || seen.Disks[0] != "media" {
		t.Fatalf("disks shown to kid: %v", seen.Disks)
	}

	// Turned off: changes wait for a manual scan.
	admin.ok("PUT", "/api/autocheck/dupes", map[string]any{"enabled": false}, 200)
	write("media/late.bin", content)
	srv.Index.RefreshDir(ctx, "media", "")
	if got := srv.autoTick(ctx, time.Now().Add(4*time.Hour)); len(got) != 0 {
		t.Fatalf("checked while turned off: %v", got)
	}
	admin.ok("PUT", "/api/autocheck/nope", map[string]any{"enabled": true}, 404)

	// Similar images: a scan of one disk adds it to the disks kept current.
	admin.ok("POST", "/api/similar/scan", map[string]any{"disks": []string{"media"}}, 202)
	admin.waitJobs()
	admin.ok("POST", "/api/similar/scan", map[string]any{"disks": []string{"backup"}}, 202)
	admin.waitJobs()
	json.Unmarshal(admin.ok("GET", "/api/autocheck/similar", nil, 200), &info)
	if !info.Enabled || len(info.Disks) != 2 || !info.Pending {
		t.Fatalf("similar: %+v", info)
	}
}

func waitAuto(t *testing.T, srv *Server, kind string) {
	t.Helper()
	srv.auto.mu.Lock()
	run := srv.auto.running[kind]
	srv.auto.mu.Unlock()
	if run == nil {
		return
	}
	select {
	case <-run.done:
	case <-time.After(10 * time.Second):
		t.Fatal("automatic check did not finish")
	}
}
