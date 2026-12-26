package health

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRisingSectors(t *testing.T) {
	m, fd, ns, database := setup(t)
	ctx := context.Background()
	sample := func(ago time.Duration, realloc, pending int) {
		database.Exec(`INSERT INTO health_samples(disk, at, status, reallocated, pending) VALUES ('media', ?, 'ok', ?, ?)`,
			time.Now().Add(-ago).Unix(), realloc, pending)
	}
	// Steady at 24 for a month: an old scar, no trend.
	sample(40*24*time.Hour, 8, 0) // too old to count
	sample(20*24*time.Hour, 24, 0)
	sample(2*24*time.Hour, 24, 0)
	fd.fixture = "ata_wearing.json" // 24 reallocated sectors now
	m.CheckAll(ctx)
	r := m.Latest()["media"]
	if strings.Contains(strings.Join(r.Problems, " "), "rose") {
		t.Fatalf("steady counter reported as rising: %v", r.Problems)
	}
	ns.wait(t, 1) // the health warning for 24 reallocated sectors (first sight)

	// Rising: 8 three weeks ago, 16 five days ago, 24 now.
	database.Exec(`DELETE FROM health_samples`)
	sample(21*24*time.Hour, 8, 0)
	sample(5*24*time.Hour, 16, 0)
	m.CheckAll(ctx)
	r = m.Latest()["media"]
	line := "Reallocated sectors rose from 8 to 24 in the last 30 days (8 of them in the last 7 days): the disk is wearing out; keep your backups current."
	if r.Status != Warning || !strings.Contains(strings.Join(r.Problems, "\n"), line) {
		t.Fatalf("rising: %s %q", r.Status, r.Problems)
	}
	msgs := ns.wait(t, 2) // the trend alert only: the health alert is unchanged
	if !strings.Contains(msgs[1], "wearing out") || !strings.Contains(msgs[1], "rose from 8 to 24") {
		t.Fatalf("alert: %q", msgs)
	}
	// The window moves on (another baseline), the count stays: no new alert.
	database.Exec(`DELETE FROM health_samples`)
	sample(10*24*time.Hour, 12, 0)
	m.CheckAll(ctx)
	ns.wait(t, 2)

	// No growth any more: one "stopped growing" message.
	database.Exec(`DELETE FROM health_samples`)
	sample(3*24*time.Hour, 24, 0)
	m.CheckAll(ctx)
	msgs = ns.wait(t, 3)
	if !strings.Contains(msgs[2], "stopped growing") {
		t.Fatalf("recovery: %q", msgs)
	}

	// An OK disk whose pending count rose becomes a warning, with the
	// temperature line still last on a hot disk.
	database.Exec(`DELETE FROM health_samples`)
	sample(6*24*time.Hour, 8, 0)
	fd.fixture = "ata_warn.json" // 8 reallocated, 2 pending, hot
	rp := m.Check(ctx, "media", 55)
	r = *rp
	joined := strings.Join(r.Problems, "\n")
	if !strings.Contains(joined, "Unreadable (pending) sectors rose from 0 to 2") || strings.Contains(joined, "Reallocated sectors rose") {
		t.Fatalf("pending: %q", r.Problems)
	}
	if !strings.Contains(r.Problems[len(r.Problems)-1], "hot") {
		t.Fatalf("temperature line must stay last: %q", r.Problems)
	}
	fd.fixture = "ata_ok.json"
	database.Exec(`DELETE FROM health_samples`)
	sample(6*24*time.Hour, 0, 0)
	if r := m.Check(ctx, "media", 55); r.Status != OK {
		t.Fatalf("ok disk: %s %v", r.Status, r.Problems)
	}
}

func TestTrends(t *testing.T) {
	v := func(n int64) *int64 { return &n }
	day := int64(86400)
	pts := []HealthPoint{
		{At: 0, Reallocated: v(8), Pending: nil, CRC: v(3)},
		{At: 15 * day, Reallocated: v(16), Pending: v(1), CRC: v(3)},
		{At: 60 * day, Reallocated: v(24), Pending: v(1), CRC: v(3)},
	}
	tr := Trends(pts)
	if len(tr) != 3 {
		t.Fatalf("trends: %+v", tr)
	}
	if tr[0].Counter != "reallocated" || tr[0].Change != 16 || tr[0].PerMonth != 8 || tr[0].Days != 60 {
		t.Fatalf("reallocated: %+v", tr[0])
	}
	if tr[1].Counter != "pending" || tr[1].Change != 0 || tr[1].First != 1 {
		t.Fatalf("pending: %+v", tr[1])
	}
	if tr[2].Counter != "crc" || tr[2].PerMonth != 0 {
		t.Fatalf("crc: %+v", tr[2])
	}
	if len(Trends(nil)) != 0 {
		t.Fatal("empty")
	}
}
