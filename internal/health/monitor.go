package health

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/mounter"
	"github.com/GatoSerio/browsy/internal/notify"
)

// SmartHelper runs smartctl on the host for Browsy: browsy-mounter's client.
type SmartHelper interface {
	Smart(ctx context.Context, disk, op, devType string) (*mounter.SmartResult, error)
}

// Monitor checks every disk periodically, keeps the history and alerts.
type Monitor struct {
	DB           *sql.DB
	Root         string
	RequireMount bool
	Every        time.Duration
	Notify       *notify.Notifier
	BaseURL      string // for links in alerts, optional

	// Helper, when set, reads SMART data through browsy-mounter on the
	// host for the disks it manages, so the container needs no access to
	// the disk devices. Other disks are read directly, as before.
	Helper SmartHelper

	// smartctl runs smartctl with the given arguments; tests replace it.
	smartctl func(ctx context.Context, args ...string) ([]byte, error)
	// blockFor finds a disk's device; tests replace it.
	blockFor func(dir string) (*Block, error)

	mu      sync.Mutex
	latest  map[string]*Report
	devType map[string]string // disk → smartctl -d type that works
	checkMu sync.Mutex        // one full check at a time
}

func NewMonitor(db *sql.DB, root string, requireMount bool, every time.Duration, n *notify.Notifier) *Monitor {
	m := &Monitor{DB: db, Root: root, RequireMount: requireMount, Every: every, Notify: n,
		latest: map[string]*Report{}, devType: map[string]string{}, blockFor: BlockFor}
	m.smartctl = func(ctx context.Context, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, "smartctl", args...).Output()
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			err = nil // smartctl uses exit bits for disk status; the JSON says it all
		}
		return out, err
	}
	m.load()
	return m
}

// load restores the last reports saved before a restart.
func (m *Monitor) load() {
	rows, err := m.DB.Query(`SELECT disk, report FROM health_latest`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var disk, raw string
		if rows.Scan(&disk, &raw) != nil {
			continue
		}
		var r Report
		if json.Unmarshal([]byte(raw), &r) == nil {
			m.latest[disk] = &r
		}
	}
}

func (m *Monitor) Run(ctx context.Context) {
	if m.Every <= 0 {
		return
	}
	// Let the index start first; then check right away and every interval.
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second):
	}
	t := time.NewTicker(m.Every)
	defer t.Stop()
	for {
		m.CheckAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Latest returns the most recent report per disk.
func (m *Monitor) Latest() map[string]Report {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]Report, len(m.latest))
	for k, v := range m.latest {
		out[k] = *v
	}
	return out
}

// CheckAll checks every disk folder and records usage, health and alerts.
func (m *Monitor) CheckAll(ctx context.Context) {
	m.checkMu.Lock()
	defer m.checkMu.Unlock()
	list, err := disks.List(m.Root, m.RequireMount)
	if err != nil {
		slog.Error("health: list disks", "err", err)
		return
	}
	settings := m.Notify.Load(ctx)
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		m.checkDisk(ctx, d, settings)
	}
}

func (m *Monitor) checkDisk(ctx context.Context, d disks.Disk, s notify.Settings) {
	m.alert(ctx, d.Name, "mount", boolLevel(!d.Mounted), "", false, func() notify.Message {
		if d.Mounted {
			return notify.Message{Title: d.Name + " is connected again", Body: "The disk " + d.Name + " is mounted again."}
		}
		return notify.Message{Title: d.Name + " disconnected", Level: 1,
			Body: "The disk " + d.Name + " is no longer mounted. Check its USB cable and power supply."}
	})
	if !d.Mounted {
		m.mu.Lock()
		prev := m.latest[d.Name]
		m.mu.Unlock()
		r := &Report{Disk: d.Name, CheckedAt: time.Now().UTC(), Status: Offline, Problems: []string{}, Note: "Not mounted."}
		if prev != nil {
			keepData(r, prev)
			r.Status = Offline
		}
		m.store(ctx, r, false)
		return
	}

	// Folders from another filesystem: their space is that filesystem's and
	// there is no drive of their own to check.
	if d.Type == disks.TypeFolder && !d.HasDevice() {
		m.mu.Lock()
		delete(m.latest, d.Name)
		m.mu.Unlock()
		m.DB.ExecContext(ctx, `DELETE FROM health_latest WHERE disk = ?`, d.Name)
		return
	}

	// Usage.
	if d.TotalBytes > 0 {
		day := time.Now().UTC().Format("2006-01-02")
		m.DB.ExecContext(ctx, `INSERT INTO usage_samples(disk, day, used, total) VALUES (?,?,?,?)
			ON CONFLICT(disk, day) DO UPDATE SET used = excluded.used, total = excluded.total`, d.Name, day, d.UsedBytes, d.TotalBytes)
		pct := int(d.UsedBytes * 100 / d.TotalBytes)
		level := 0
		if pct >= s.UsageCrit {
			level = 2
		} else if pct >= s.UsageWarn {
			level = 1
		}
		m.alert(ctx, d.Name, "usage", level, "", true, func() notify.Message {
			if level == 0 {
				return notify.Message{Title: d.Name + " has free space again", Body: fmt.Sprintf("%s is now %d%% full.", d.Name, pct)}
			}
			return notify.Message{Title: fmt.Sprintf("%s is %d%% full", d.Name, pct), Level: level,
				Body: fmt.Sprintf("%s has %s free of %s.", d.Name, humanBytes(d.FreeBytes), humanBytes(d.TotalBytes))}
		})
	}

	if !d.HasDevice() {
		m.mu.Lock()
		delete(m.latest, d.Name) // network share: space and connection only
		m.mu.Unlock()
		m.DB.ExecContext(ctx, `DELETE FROM health_latest WHERE disk = ?`, d.Name)
		return
	}
	r := m.Check(ctx, d.Name, s.TempWarn)
	if r.Asleep || r.Status == Unsupported || r.Status == NoAccess || r.Status == Unknown {
		return // nothing new to judge
	}
	healthProblems := r.Problems
	if r.Hot {
		healthProblems = healthProblems[:len(healthProblems)-1] // the temperature line is always last
	}
	// Rising sector counts have their own alert (below), so that a trend
	// window moving on does not resend the health alert.
	healthProblems = without(healthProblems, r.trend)
	level := 0
	if r.Status == Failing {
		level = 2
	} else if len(healthProblems) > 0 {
		level = 1
	}
	m.alert(ctx, d.Name, "health", level, strings.Join(healthProblems, "\n"), true, func() notify.Message {
		if level == 0 {
			return notify.Message{Title: d.Name + " health is OK again", Body: "No more SMART problems on " + d.Name + "."}
		}
		title := d.Name + ": disk health warning"
		if level == 2 {
			title = d.Name + ": DISK IS FAILING"
		}
		return notify.Message{Title: title, Level: level, Body: strings.Join(healthProblems, "\n") + m.link(d.Name)}
	})
	m.alert(ctx, d.Name, "trend", boolLevel(len(r.trend) > 0), trendDetail(r), true, func() notify.Message {
		if len(r.trend) == 0 {
			return notify.Message{Title: d.Name + ": bad sectors stopped growing", Body: "No new bad sectors on " + d.Name + " lately."}
		}
		return notify.Message{Title: d.Name + ": the disk is wearing out", Level: 1, Body: strings.Join(r.trend, "\n") + m.link(d.Name)}
	})
	if r.TempC != nil {
		m.alert(ctx, d.Name, "temp", boolLevel(r.Hot), "", true, func() notify.Message {
			if !r.Hot {
				return notify.Message{Title: d.Name + " has cooled down", Body: fmt.Sprintf("%s is at %d °C.", d.Name, *r.TempC)}
			}
			return notify.Message{Title: fmt.Sprintf("%s is hot: %d °C", d.Name, *r.TempC), Level: 1,
				Body: "Check the airflow around the disk or its enclosure." + m.link(d.Name)}
		})
	}
}

// Check reads SMART data for one mounted disk now and stores the report.
func (m *Monitor) Check(ctx context.Context, disk string, tempWarn int) *Report {
	r := m.read(ctx, disk, tempWarn)
	m.mu.Lock()
	prev := m.latest[disk]
	m.mu.Unlock()

	if r.Status == Asleep && prev != nil && (prev.Passed != nil || len(prev.Attrs) > 0 || prev.NVMe != nil) {
		keepData(r, prev)
		r.Asleep = true
		r.Note = "The disk is spun down; showing data from the last check. It is not woken just to check it."
		m.store(ctx, r, false)
		return r
	}
	if r.Status == Asleep {
		r.Asleep = true
	}
	real := r.Status == OK || r.Status == Warning || r.Status == Failing
	if real {
		// Transfer errors that grew during the last 7 days.
		if crc := r.Counter(attrCRC); crc > 0 {
			var before sql.NullInt64
			m.DB.QueryRowContext(ctx, `SELECT crc_errors FROM health_samples WHERE disk = ? AND at >= ? AND crc_errors IS NOT NULL
				ORDER BY at LIMIT 1`, disk, time.Now().Add(-7*24*time.Hour).Unix()).Scan(&before)
			if before.Valid && crc > before.Int64 {
				addProblem(r, fmt.Sprintf("%d new transfer (CRC) errors this week: often a loose cable or a bad USB enclosure.", crc-before.Int64))
			}
		}
		// Bad sectors that keep growing: an early sign of a wearing disk.
		for _, line := range m.rising(ctx, r) {
			addProblem(r, line)
			r.trend = append(r.trend, line)
		}
	}
	m.store(ctx, r, real)
	return r
}

// keepData copies SMART fields from an earlier report into r.
func keepData(r, prev *Report) {
	status, note, checked, asleep, device := r.Status, r.Note, r.CheckedAt, r.Asleep, r.Device
	from := prev.CheckedAt
	if prev.DataFrom != nil {
		from = *prev.DataFrom
	}
	*r = *prev
	r.Status, r.Note, r.CheckedAt, r.Asleep, r.DataFrom = status, note, checked, asleep, &from
	if device != "" {
		r.Device = device
	}
	if status == Asleep {
		r.Status = prev.Status // the disk's health is what we last saw
		if prev.Status == Offline || prev.Status == Asleep {
			r.Status = Unknown
		}
	}
}

// noDevice: smartctl can't be run for the disk from here.
type noDevice struct {
	status, note string
}

func (e *noDevice) Error() string { return e.note }

// runSmart runs one smartctl operation ("info", "short" or "long") on a
// disk: through the mount helper when it manages the disk, else directly
// on the device node. It returns smartctl's JSON and the device read.
func (m *Monitor) runSmart(ctx context.Context, disk, op, devType string) ([]byte, string, error) {
	if m.Helper != nil {
		res, err := m.Helper.Smart(ctx, disk, op, devType)
		switch {
		case err == nil:
			return []byte(res.Output), res.Device, nil
		case !errors.Is(err, mounter.ErrUnknownDisk) && !errors.Is(err, mounter.ErrNoHelper):
			return nil, "", fmt.Errorf("through the mount helper: %w", err)
		}
		// Not one of the helper's disks (or no helper): read it directly.
	}
	b, err := m.blockFor(disks.Dir(m.Root, disk))
	if err != nil {
		return nil, "", &noDevice{Unknown, "Could not find the disk device: " + err.Error()}
	}
	if b.Node == "" {
		return nil, "", &noDevice{NoAccess, fmt.Sprintf("The device /dev/%s is not available inside the container. See deploy/host-setup.md, \"Disk health\".", b.Name)}
	}
	args := []string{"--json"}
	switch op {
	case "info":
		args = append(args, "-a", "-n", "standby")
	case "short", "long":
		args = append(args, "-t", op)
	default:
		return nil, "", fmt.Errorf("unknown SMART operation %q", op)
	}
	if devType != "" {
		args = append(args, "-d", devType)
	}
	out, err := m.smartctl(ctx, append(args, b.Node)...)
	return out, b.Node, err
}

func (m *Monitor) read(ctx context.Context, disk string, tempWarn int) *Report {
	now := time.Now().UTC()
	fail := func(status, note string) *Report {
		return &Report{Disk: disk, CheckedAt: now, Status: status, Problems: []string{}, Note: note}
	}
	m.mu.Lock()
	known, haveKnown := m.devType[disk]
	m.mu.Unlock()
	types := []string{"", "sat"} // auto, then SCSI-to-ATA translation (most USB bridges)
	if haveKnown {
		types = []string{known}
	}
	var r *Report
	device := ""
	for _, t := range types {
		out, dev, err := m.runSmart(ctx, disk, "info", t)
		var nd *noDevice
		if errors.As(err, &nd) {
			return fail(nd.status, nd.note)
		}
		if err != nil {
			return fail(Unknown, "smartctl: "+err.Error())
		}
		device = dev
		r, err = Parse(out, tempWarn)
		if err != nil {
			return fail(Unknown, err.Error())
		}
		if r.Status != Unsupported {
			if r.Status != Asleep && r.Status != NoAccess {
				m.mu.Lock()
				m.devType[disk] = t
				m.mu.Unlock()
			}
			break
		}
	}
	r.Disk, r.CheckedAt, r.Device = disk, now, device
	// What sysfs says about the disk (visible in the container even when
	// its device is not) fills the gaps.
	if b, err := m.blockFor(disks.Dir(m.Root, disk)); err == nil {
		if r.Model == "" {
			r.Model = b.Model
		}
		if r.Protocol == "" || r.Status == Unsupported {
			r.Rotational = b.Rotational
		}
	}
	return r
}

func (m *Monitor) store(ctx context.Context, r *Report, sample bool) {
	m.mu.Lock()
	m.latest[r.Disk] = r
	m.mu.Unlock()
	b, _ := json.Marshal(r)
	m.DB.ExecContext(ctx, `INSERT INTO health_latest(disk, checked_at, report) VALUES (?,?,?)
		ON CONFLICT(disk) DO UPDATE SET checked_at = excluded.checked_at, report = excluded.report`, r.Disk, r.CheckedAt, string(b))
	if !sample {
		return
	}
	nullable := func(v int64) any {
		if v < 0 {
			return nil
		}
		return v
	}
	var temp, poh any
	if r.TempC != nil {
		temp = *r.TempC
	}
	if r.PowerOnHours != nil {
		poh = *r.PowerOnHours
	}
	realloc, pending, uncor := r.Counter(attrReallocated), r.Counter(attrPending), r.Counter(attrOfflineUncor)
	if r.NVMe != nil {
		uncor = r.NVMe.MediaErrors
	}
	m.DB.ExecContext(ctx, `INSERT OR REPLACE INTO health_samples(disk, at, status, temp, power_on_hours, reallocated, pending, uncorrectable, crc_errors)
		VALUES (?,?,?,?,?,?,?,?,?)`, r.Disk, r.CheckedAt.Unix(), r.Status, temp, poh,
		nullable(realloc), nullable(pending), nullable(uncor), nullable(r.Counter(attrCRC)))
	m.DB.ExecContext(ctx, `DELETE FROM health_samples WHERE at < ?`, time.Now().AddDate(-1, 0, 0).Unix())
}

// alert sends a message when a disk's level for key changes: up (a new or
// worse problem, or a different problem at the same level) or back to zero.
// With alertFirst false, the first value seen is recorded silently.
// Expect records a mount or unmount done on purpose from Browsy, so the
// next check sends neither "disconnected" nor "connected again".
func (m *Monitor) Expect(ctx context.Context, disk string, mounted bool) {
	m.DB.ExecContext(ctx, `INSERT INTO alert_state(disk, key, level, detail, updated_at) VALUES (?, 'mount', ?, '', ?)
		ON CONFLICT(disk, key) DO UPDATE SET level = excluded.level, detail = '', updated_at = excluded.updated_at`,
		disk, boolLevel(!mounted), time.Now().UTC())
}

func (m *Monitor) alert(ctx context.Context, disk, key string, level int, detail string, alertFirst bool, msg func() notify.Message) {
	var prevLevel int
	var prevDetail string
	err := m.DB.QueryRowContext(ctx, `SELECT level, detail FROM alert_state WHERE disk = ? AND key = ?`, disk, key).Scan(&prevLevel, &prevDetail)
	first := errors.Is(err, sql.ErrNoRows)
	if err != nil && !first {
		return
	}
	if !first && level == prevLevel && detail == prevDetail {
		return
	}
	m.DB.ExecContext(ctx, `INSERT INTO alert_state(disk, key, level, detail, updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(disk, key) DO UPDATE SET level = excluded.level, detail = excluded.detail, updated_at = excluded.updated_at`,
		disk, key, level, detail, time.Now().UTC())
	send := false
	switch {
	case first:
		send = alertFirst && level > 0
	case level > prevLevel:
		send = true
	case level > 0 && level == prevLevel && detail != prevDetail:
		send = true // e.g. more reallocated sectors than before
	case level == 0 && prevLevel > 0:
		send = true // recovered
	}
	if !send || m.Notify == nil {
		return
	}
	message := msg()
	slog.Info("health: alert", "disk", disk, "key", key, "level", level, "title", message.Title)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := m.Notify.Send(ctx, message); err != nil {
			slog.Warn("health: sending alert failed", "err", err)
		}
	}()
}

func (m *Monitor) link(disk string) string {
	if m.BaseURL == "" {
		return ""
	}
	return "\n\n" + strings.TrimRight(m.BaseURL, "/") + "/disks/" + disk
}

// SelfTest starts a short or long SMART self-test on a disk.
func (m *Monitor) SelfTest(ctx context.Context, disk, kind string) (string, error) {
	if kind != "short" && kind != "long" {
		return "", errors.New("kind must be short or long")
	}
	m.mu.Lock()
	t := m.devType[disk]
	m.mu.Unlock()
	out, _, err := m.runSmart(ctx, disk, kind, t)
	if err != nil {
		return "", err
	}
	var j struct {
		Smartctl struct {
			ExitStatus int `json:"exit_status"`
			Messages   []struct {
				String string `json:"string"`
			} `json:"messages"`
		} `json:"smartctl"`
		ATASmartData struct {
			SelfTest struct {
				PollingMinutes map[string]int `json:"polling_minutes"`
			} `json:"self_test"`
		} `json:"ata_smart_data"`
	}
	json.Unmarshal(out, &j)
	if j.Smartctl.ExitStatus&(exitCmdLine|exitOpenFailed|exitSmartCmd) != 0 {
		var msgs []string
		for _, m := range j.Smartctl.Messages {
			msgs = append(msgs, m.String)
		}
		return "", fmt.Errorf("smartctl: %s", strings.Join(msgs, "; "))
	}
	mins := j.ATASmartData.SelfTest.PollingMinutes[kind]
	if mins > 0 {
		return fmt.Sprintf("Started a %s self-test. It takes about %d minutes; the result appears after the next check.", kind, mins), nil
	}
	return fmt.Sprintf("Started a %s self-test. The result appears after the next check.", kind), nil
}

// ---- history ----

type HealthPoint struct {
	At            int64  `json:"at"`
	Status        string `json:"status"`
	Temp          *int64 `json:"temp"`
	Reallocated   *int64 `json:"reallocated"`
	Pending       *int64 `json:"pending"`
	Uncorrectable *int64 `json:"uncorrectable"`
	CRC           *int64 `json:"crc"`
}

type UsagePoint struct {
	Day   string `json:"day"`
	Used  int64  `json:"used"`
	Total int64  `json:"total"`
}

func (m *Monitor) History(ctx context.Context, disk string, days int) ([]HealthPoint, []UsagePoint, error) {
	since := time.Now().AddDate(0, 0, -days)
	hp := []HealthPoint{}
	rows, err := m.DB.QueryContext(ctx, `SELECT at, status, temp, reallocated, pending, uncorrectable, crc_errors
		FROM health_samples WHERE disk = ? AND at >= ? ORDER BY at`, disk, since.Unix())
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var p HealthPoint
		var t, r, pe, u, c sql.NullInt64
		if err := rows.Scan(&p.At, &p.Status, &t, &r, &pe, &u, &c); err != nil {
			rows.Close()
			return nil, nil, err
		}
		p.Temp, p.Reallocated, p.Pending, p.Uncorrectable, p.CRC = ptr(t), ptr(r), ptr(pe), ptr(u), ptr(c)
		hp = append(hp, p)
	}
	rows.Close()
	up := []UsagePoint{}
	rows, err = m.DB.QueryContext(ctx, `SELECT day, used, total FROM usage_samples WHERE disk = ? AND day >= ? ORDER BY day`,
		disk, since.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p UsagePoint
		if err := rows.Scan(&p.Day, &p.Used, &p.Total); err != nil {
			return nil, nil, err
		}
		up = append(up, p)
	}
	return hp, up, rows.Err()
}

func ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}

func boolLevel(b bool) int {
	if b {
		return 1
	}
	return 0
}

// humanBytes matches the web app's formatBytes (1024-based, "GB").
func humanBytes(n uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 || f >= 100 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
