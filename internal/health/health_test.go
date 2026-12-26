package health

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/notify"
)

func parseFile(t *testing.T, name string) *Report {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(b, 55)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestParse(t *testing.T) {
	r := parseFile(t, "ata_ok.json")
	if r.Status != OK || len(r.Problems) != 0 {
		t.Fatalf("ok disk: %s %v", r.Status, r.Problems)
	}
	if r.Model != "WDC WD40EDAZ-11SLVB0" || *r.TempC != 36 || *r.PowerOnHours != 11234 || !r.Rotational || r.Capacity != 4000787030016 {
		t.Fatalf("fields: %+v", r)
	}
	if r.Counter(attrCRC) != 3 || r.Counter(42) != -1 {
		t.Fatal("counters")
	}
	if !strings.Contains(r.LastSelfTest, "Completed without error") {
		t.Fatal(r.LastSelfTest)
	}

	r = parseFile(t, "ata_warn.json")
	if r.Status != Warning || len(r.Problems) != 3 || !r.Hot {
		t.Fatalf("warn disk: %s %v", r.Status, r.Problems)
	}
	if !strings.Contains(r.Problems[len(r.Problems)-1], "hot") {
		t.Fatal("temperature line must be last")
	}

	r = parseFile(t, "ata_fail.json")
	if r.Status != Failing {
		t.Fatalf("failing disk: %s %v", r.Status, r.Problems)
	}

	r = parseFile(t, "nvme.json")
	if r.Status != OK || r.NVMe == nil || r.NVMe.PercentUsed != 3 || *r.PowerOnHours != 2100 || r.Rotational {
		t.Fatalf("nvme: %+v", r)
	}

	if r := parseFile(t, "standby.json"); r.Status != Asleep {
		t.Fatalf("standby: %s", r.Status)
	}
	if r := parseFile(t, "unsupported.json"); r.Status != Unsupported || !strings.Contains(r.Note, "USB bridge") {
		t.Fatalf("unsupported: %s %q", r.Status, r.Note)
	}
}

func TestBlockFromSysfs(t *testing.T) {
	// A fake sysfs: sdb with partition sdb1, and dm-0 on top of sdc.
	root := t.TempDir()
	sysRoot, devRoot = root, filepath.Join(root, "dev-none")
	t.Cleanup(func() { sysRoot, devRoot = "/sys", "/dev" })
	mk := func(p, content string) {
		full := filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(content), 0o644)
	}
	mk("devices/usb/block/sdb/dev", "8:16\n")
	mk("devices/usb/block/sdb/device/model", "Elements 25A3  \n")
	mk("devices/usb/block/sdb/queue/rotational", "1\n")
	mk("devices/usb/block/sdb/sdb1/dev", "8:17\n")
	mk("devices/usb/block/sdb/sdb1/partition", "1\n")
	mk("devices/usb/block/sdc/dev", "8:32\n")
	mk("devices/virtual/block/dm-0/dev", "253:0\n")
	os.MkdirAll(filepath.Join(root, "dev", "block"), 0o755)
	os.MkdirAll(filepath.Join(root, "devices/virtual/block/dm-0/slaves"), 0o755)
	os.Symlink("../../../../usb/block/sdc", filepath.Join(root, "devices/virtual/block/dm-0/slaves/sdc"))
	os.Symlink("../../devices/usb/block/sdb/sdb1", filepath.Join(root, "dev/block/8:17"))
	os.Symlink("../../devices/usb/block/sdc", filepath.Join(root, "dev/block/8:32"))
	os.Symlink("../../devices/virtual/block/dm-0", filepath.Join(root, "dev/block/253:0"))

	b, err := blockFromNumber(8, 17, 0)
	if err != nil {
		t.Fatal(err)
	}
	if b.Name != "sdb" || b.Major != 8 || b.Minor != 16 || b.Model != "Elements 25A3" || !b.Rotational || b.Node != "" {
		t.Fatalf("partition → disk: %+v", b)
	}
	b, err = blockFromNumber(253, 0, 0)
	if err != nil || b.Name != "sdc" {
		t.Fatalf("dm → disk: %+v %v", b, err)
	}
	if _, err := blockFromNumber(9, 9, 0); err == nil {
		t.Fatal("unknown device should fail")
	}
}

// fakeDisk serves a SMART fixture for each call; tests swap the fixture.
type fakeDisk struct {
	mu      sync.Mutex
	fixture string
	calls   [][]string
}

func (f *fakeDisk) run(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	return os.ReadFile(filepath.Join("testdata", f.fixture))
}

type ntfyServer struct {
	mu   sync.Mutex
	msgs []string
}

func (n *ntfyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	n.mu.Lock()
	n.msgs = append(n.msgs, r.Header.Get("Title")+"|"+string(b))
	n.mu.Unlock()
}

func (n *ntfyServer) wait(t *testing.T, count int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		n.mu.Lock()
		got := append([]string(nil), n.msgs...)
		n.mu.Unlock()
		if len(got) >= count || time.Now().After(deadline) {
			if len(got) != count {
				t.Fatalf("want %d alerts, got %d: %q", count, len(got), got)
			}
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func setup(t *testing.T) (*Monitor, *fakeDisk, *ntfyServer, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	database, err := db.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	disksRoot := filepath.Join(dir, "disks")
	os.MkdirAll(filepath.Join(disksRoot, "media"), 0o755)

	ns := &ntfyServer{}
	srv := httptest.NewServer(ns)
	t.Cleanup(srv.Close)
	n := notify.New(database)
	s := notify.Defaults()
	s.NtfyURL = srv.URL + "/topic"
	n.Save(context.Background(), s)

	m := NewMonitor(database, disksRoot, false, time.Hour, n)
	fd := &fakeDisk{fixture: "ata_ok.json"}
	m.smartctl = fd.run
	m.blockFor = func(string) (*Block, error) { return &Block{Name: "sdb", Node: "/dev/sdb"}, nil }
	return m, fd, ns, database
}

func TestMonitorAlerts(t *testing.T) {
	m, fd, ns, database := setup(t)
	ctx := context.Background()

	m.CheckAll(ctx)
	if r := m.Latest()["media"]; r.Status != OK {
		t.Fatalf("status %s", r.Status)
	}
	ns.wait(t, 0) // healthy at first sight: nothing to say

	// The disk sleeps: no smartctl data, the last report is kept.
	fd.fixture = "standby.json"
	m.CheckAll(ctx)
	r := m.Latest()["media"]
	if !r.Asleep || r.Status != OK || r.Model == "" || r.DataFrom == nil {
		t.Fatalf("asleep: %+v", r)
	}

	// Sectors start failing → one warning, one about the rising counts
	// (none yesterday), and one hot-disk alert.
	database.Exec(`INSERT INTO health_samples(disk, at, status, reallocated, pending) VALUES ('media', ?, 'ok', 0, 0)`, time.Now().Add(-24*time.Hour).Unix())
	fd.fixture = "ata_warn.json"
	m.CheckAll(ctx)
	msgs := ns.wait(t, 3)
	if !strings.Contains(strings.Join(msgs, "\n"), "health warning") || !strings.Contains(strings.Join(msgs, "\n"), "hot") {
		t.Fatalf("alerts: %q", msgs)
	}
	m.CheckAll(ctx) // same problems: no repeat
	ns.wait(t, 3)

	fd.fixture = "ata_fail.json"
	m.CheckAll(ctx)
	msgs = ns.wait(t, 6) // failing + cooled down + sectors rose further
	if !strings.Contains(strings.Join(msgs, "\n"), "FAILING") {
		t.Fatalf("alerts: %q", msgs)
	}

	// History has samples from real checks (one per second at most, so
	// this fast test may have fewer than the four checks).
	var n int
	database.QueryRow(`SELECT COUNT(*) FROM health_samples WHERE disk = 'media'`).Scan(&n)
	if n < 1 {
		t.Fatalf("samples: %d", n)
	}
	hp, up, err := m.History(ctx, "media", 30)
	if err != nil || len(hp) != n || len(up) != 1 || len(Trends(hp)) != 4 {
		t.Fatalf("history: %d %d %v", len(hp), len(up), err)
	}

	// The device type that worked is remembered; standby checks use -n standby.
	last := fd.calls[len(fd.calls)-1]
	if !strings.Contains(strings.Join(last, " "), "-n standby") {
		t.Fatalf("args: %v", last)
	}

	// Reports survive a restart.
	m2 := NewMonitor(database, m.Root, false, time.Hour, m.Notify)
	if m2.Latest()["media"].Status != Failing {
		t.Fatal("report not restored")
	}
}

func TestCRCGrowth(t *testing.T) {
	m, fd, _, database := setup(t)
	ctx := context.Background()
	// A sample from yesterday with fewer CRC errors than now (3).
	database.Exec(`INSERT INTO health_samples(disk, at, status, crc_errors) VALUES ('media', ?, 'ok', 1)`, time.Now().Add(-24*time.Hour).Unix())
	fd.fixture = "ata_ok.json"
	r := m.Check(ctx, "media", 55)
	if r.Status != Warning || !strings.Contains(strings.Join(r.Problems, " "), "2 new transfer") {
		t.Fatalf("crc growth: %s %v", r.Status, r.Problems)
	}
	// No growth since the last sample → fine again.
	database.Exec(`DELETE FROM health_samples`)
	database.Exec(`INSERT INTO health_samples(disk, at, status, crc_errors) VALUES ('media', ?, 'ok', 3)`, time.Now().Add(-time.Hour).Unix())
	if r := m.Check(ctx, "media", 55); r.Status != OK {
		t.Fatalf("no growth: %s %v", r.Status, r.Problems)
	}
}

func TestUnsupportedFallsBackToSAT(t *testing.T) {
	m, fd, _, _ := setup(t)
	calls := 0
	m.smartctl = func(ctx context.Context, args ...string) ([]byte, error) {
		calls++
		fd.calls = append(fd.calls, args)
		if !strings.Contains(strings.Join(args, " "), "-d sat") {
			return os.ReadFile("testdata/unsupported.json")
		}
		return os.ReadFile("testdata/ata_ok.json")
	}
	r := m.Check(context.Background(), "media", 55)
	if r.Status != OK || calls != 2 {
		t.Fatalf("status %s after %d calls", r.Status, calls)
	}
	m.Check(context.Background(), "media", 55)
	if calls != 3 {
		t.Fatalf("sat should be remembered, calls=%d", calls)
	}
}

func TestReportJSON(t *testing.T) {
	r := parseFile(t, "ata_warn.json")
	b, _ := json.Marshal(r)
	for _, k := range []string{`"status":"warning"`, `"tempC":58`, `"attrs":[`, `"hot":true`} {
		if !strings.Contains(string(b), k) {
			t.Fatalf("missing %s in %s", k, b)
		}
	}
}
