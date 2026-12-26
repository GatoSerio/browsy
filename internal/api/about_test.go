package api

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestAboutAndSystem(t *testing.T) {
	e, admin, nc := ncEnv(t)
	s := srvOf(e)

	var about aboutInfo
	json.Unmarshal(admin.ok("GET", "/api/about", nil, 200), &about)
	if about.Version != "test" || about.GoVersion == "" || about.Platform == "" {
		t.Fatalf("about = %+v", about)
	}
	if code, _ := e.client().do("GET", "/api/about", nil); code != 401 {
		t.Fatalf("about without login = %d", code)
	}

	// A download and an upload big enough to count as speed records. The
	// download also checks that counting keeps the response intact.
	big := bytes.Repeat([]byte("0123456789abcdef"), 6<<16) // 6 MiB
	writeFile(t, filepath.Join(e.disks, "media", "big.bin"), big)
	if got := admin.ok("GET", "/api/fs/raw?"+q("media", "big.bin"), nil, 200); !bytes.Equal(got, big) {
		t.Fatalf("download: %d bytes, want %d", len(got), len(big))
	}
	if code, out := nc("PUT", "/remote.php/dav/files/paulo/media/up.bin", string(big)); code != 201 && code != 204 {
		t.Fatalf("PUT = %d %s", code, out)
	}

	var sys systemInfo
	json.Unmarshal(admin.ok("GET", "/api/admin/system", nil, 200), &sys)
	tr := sys.Traffic
	if tr.Since.Requests < 3 || tr.Since.Sent < int64(len(big)) || tr.Since.Received < int64(len(big)) {
		t.Fatalf("totals = %+v", tr.Since)
	}
	if r := tr.SinceRecords; r.Download.Size != int64(len(big)) || r.Download.Value <= 0 || r.Upload.Size != int64(len(big)) || r.PerSecond.Value < 1 || r.Concurrent.Value < 1 {
		t.Fatalf("records = %+v", r)
	}
	if tr.All.Totals.Requests != tr.Since.Requests || tr.All.Records.Download != tr.SinceRecords.Download {
		t.Fatalf("all time = %+v, since start = %+v", tr.All, tr.Since)
	}
	if sys.Process.PID == 0 || sys.Process.Goroutines == 0 {
		t.Fatalf("process = %+v", sys.Process)
	}
	if sys.Data.Counts["users"] != 1 || sys.Data.Database == 0 {
		t.Fatalf("data = %+v", sys.Data)
	}

	// Saved, and loaded again by the next run.
	s.SaveStats()
	var raw string
	s.DB.QueryRow(`SELECT value FROM settings WHERE key = ?`, statsKey).Scan(&raw)
	var saved savedStats
	json.Unmarshal([]byte(raw), &saved)
	if saved.Totals.Requests < tr.Since.Requests || saved.Records.Upload.Size != int64(len(big)) || saved.Since == 0 {
		t.Fatalf("saved = %s", raw)
	}
	next := &Server{DB: s.DB}
	_, _, all := next.statsNow()
	if all.Totals.Requests != saved.Totals.Requests || all.Records.Download != saved.Records.Download || all.Since != saved.Since {
		t.Fatalf("reloaded = %+v, saved %+v", all, saved)
	}
}
