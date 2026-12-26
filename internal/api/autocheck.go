package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// Automatic re-checks keep the duplicate and similar-image results current.
//
// After someone scans, the same disks are scanned again in the background
// whenever the index reports changes on them, once things have been quiet
// for a while (a big copy is checked once, at the end, not after every
// file). Both scans only read files that are new or changed since their hash
// was made, and the duplicate finder only reads files that share their size
// with another, so a re-check after a few edits costs almost nothing.

const (
	autoKindDupes   = "dupes"
	autoKindSimilar = "similar"

	autoEvery   = 30 * time.Second // how often changes are looked for
	autoQuiet   = 3 * time.Minute  // no changes for this long → check
	autoMaxWait = time.Hour        // checks happen at least this often while changes keep coming
)

type autoConfig struct {
	Kind      string     `json:"kind"`
	Disks     []string   `json:"disks"`
	MinSize   int64      `json:"minSize"`
	Enabled   bool       `json:"enabled"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	Running   bool       `json:"running"`
	Pending   bool       `json:"pending"` // files changed since the last check
}

type autoRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type autoState struct {
	sum          int64     // index version sum seen at the last tick
	changedAt    time.Time // when sum last changed
	checked      int64     // version sum when the last check started
	pendingSince time.Time // first change not yet checked
}

type autoChecks struct {
	mu      sync.Mutex
	running map[string]*autoRun
	state   map[string]*autoState
	quiet   time.Duration // autoQuiet, shorter in tests
	maxWait time.Duration
}

func (a *autoChecks) init() {
	if a.running == nil {
		a.running = map[string]*autoRun{}
		a.state = map[string]*autoState{}
		a.quiet, a.maxWait = autoQuiet, autoMaxWait
	}
}

func (s *Server) loadAuto(ctx context.Context, kind string) *autoConfig {
	var c autoConfig
	var disksJSON string
	var checked sql.NullTime
	err := s.DB.QueryRowContext(ctx, `SELECT kind, disks, min_size, enabled, checked_at FROM auto_checks WHERE kind = ?`, kind).
		Scan(&c.Kind, &disksJSON, &c.MinSize, &c.Enabled, &checked)
	if err != nil {
		return nil
	}
	json.Unmarshal([]byte(disksJSON), &c.Disks)
	if checked.Valid {
		c.CheckedAt = &checked.Time
	}
	return &c
}

// autoInfo is what the pages show: the settings plus whether a check is
// running or waiting.
func (s *Server) autoInfo(ctx context.Context, kind string) *autoConfig {
	c := s.loadAuto(ctx, kind)
	if c == nil {
		return nil
	}
	s.auto.mu.Lock()
	defer s.auto.mu.Unlock()
	s.auto.init()
	c.Running = s.auto.running[kind] != nil
	if st := s.auto.state[kind]; st != nil {
		c.Pending = c.Enabled && s.versionSum(c.Disks) != st.checked
	}
	return c
}

// autoScanned records a finished manual scan: from now on its disks are
// kept up to date. Similar-image scans add their disks to the ones already
// kept (a scan of one disk does not drop the others); a duplicate scan
// replaces them, as its results only cover the disks it was given.
func (s *Server) autoScanned(kind string, diskNames []string, minSize int64, versions int64) {
	list := diskNames
	if kind == autoKindSimilar {
		if prev := s.loadAuto(s.bg, kind); prev != nil {
			list = mergeNames(prev.Disks, diskNames)
			if len(list) > len(mergeNames(nil, diskNames)) {
				versions = -1 // the other disks were not checked now: do that soon
			}
		}
	}
	disksJSON, _ := json.Marshal(list)
	if minSize < 1 {
		minSize = 1
	}
	s.DB.Exec(`INSERT INTO auto_checks(kind, disks, min_size, checked_at) VALUES (?,?,?,?)
		ON CONFLICT(kind) DO UPDATE SET disks = excluded.disks, min_size = excluded.min_size, checked_at = excluded.checked_at`,
		kind, string(disksJSON), minSize, time.Now().UTC())
	s.auto.mu.Lock()
	defer s.auto.mu.Unlock()
	s.auto.init()
	if st := s.auto.state[kind]; st != nil {
		st.checked, st.pendingSince = versions, time.Time{}
	} else {
		now := time.Now()
		st := &autoState{sum: s.versionSum(list), changedAt: now, checked: versions}
		if st.sum != versions {
			st.pendingSince = now
		}
		s.auto.state[kind] = st
	}
}

func mergeNames(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range [][]string{a, b} {
		for _, n := range l {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) versionSum(diskNames []string) int64 {
	var n int64
	for _, d := range diskNames {
		n += s.Index.Version(d)
	}
	return n
}

// stopAuto cancels a running automatic check of this kind and waits briefly
// for it to end, so a manual scan does not read the same files twice.
func (s *Server) stopAuto(kind string) {
	s.auto.mu.Lock()
	s.auto.init()
	run := s.auto.running[kind]
	s.auto.mu.Unlock()
	if run == nil {
		return
	}
	run.cancel()
	select {
	case <-run.done:
	case <-time.After(10 * time.Second):
	}
}

func (s *Server) runAutoChecks(ctx context.Context) {
	t := time.NewTicker(autoEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.autoTick(ctx, now)
		}
	}
}

// autoTick starts the checks that are due. It returns the kinds it started.
func (s *Server) autoTick(ctx context.Context, now time.Time) []string {
	var started []string
	for _, kind := range []string{autoKindDupes, autoKindSimilar} {
		c := s.loadAuto(ctx, kind)
		if c == nil || !c.Enabled || len(c.Disks) == 0 {
			continue
		}
		if s.manualScanRunning(ctx, kind) {
			continue
		}
		sum := s.versionSum(c.Disks)
		s.auto.mu.Lock()
		s.auto.init()
		st := s.auto.state[kind]
		if st == nil {
			// First look since start: changes made while Browsy was down are
			// unknown, so check once (cheap when nothing changed).
			st = &autoState{sum: sum, changedAt: now, checked: -1, pendingSince: now}
			s.auto.state[kind] = st
		}
		if sum != st.sum {
			st.sum, st.changedAt = sum, now
		}
		if sum != st.checked && st.pendingSince.IsZero() {
			st.pendingSince = now
		}
		due := sum != st.checked && s.auto.running[kind] == nil &&
			(now.Sub(st.changedAt) >= s.auto.quiet || now.Sub(st.pendingSince) >= s.auto.maxWait)
		if !due {
			s.auto.mu.Unlock()
			continue
		}
		st.checked, st.pendingSince = sum, time.Time{} // changes during the check start a new wait
		runCtx, cancel := context.WithCancel(ctx)
		run := &autoRun{cancel: cancel, done: make(chan struct{})}
		s.auto.running[kind] = run
		s.auto.mu.Unlock()
		started = append(started, kind)
		go runSafe("auto check", func() { s.autoCheck(runCtx, kind, c, run) })
	}
	return started
}

func (s *Server) autoCheck(ctx context.Context, kind string, c *autoConfig, run *autoRun) {
	defer func() {
		run.cancel()
		s.auto.mu.Lock()
		if s.auto.running[kind] == run {
			delete(s.auto.running, kind)
		}
		s.auto.mu.Unlock()
		close(run.done)
	}()
	var hashed, errs int
	var err error
	switch kind {
	case autoKindDupes:
		hashed, errs, err = s.Dupes.Scan(ctx, c.Disks, c.MinSize, nopProgress{})
	case autoKindSimilar:
		hashed, errs, err = s.Similar.Scan(ctx, c.Disks, nopProgress{})
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Warn("auto check failed", "kind", kind, "err", err)
		}
		// Try again after the next quiet period.
		s.auto.mu.Lock()
		if st := s.auto.state[kind]; st != nil {
			st.checked, st.changedAt, st.pendingSince = -1, time.Now(), time.Now()
		}
		s.auto.mu.Unlock()
		return
	}
	s.DB.Exec(`UPDATE auto_checks SET checked_at = ? WHERE kind = ?`, time.Now().UTC(), kind)
	if hashed > 0 || errs > 0 {
		slog.Info("auto check", "kind", kind, "read", hashed, "unreadable", errs)
	}
}

// manualScanRunning reports whether someone's scan of this kind is running.
func (s *Server) manualScanRunning(ctx context.Context, kind string) bool {
	if kind == autoKindDupes {
		last := s.lastDupeScan(ctx)
		return last != nil && last.Status == "running"
	}
	for _, j := range s.Jobs.List(0, true) {
		if j.Type == kind && (j.Status == "queued" || j.Status == "running") {
			return true
		}
	}
	return false
}

type nopProgress struct{}

func (nopProgress) SetTotals(int64, int64) {}
func (nopProgress) Add(int64, bool)        {}

// autoSet turns the automatic checks of one kind on or off.
func (s *Server) autoSet(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	if kind != autoKindDupes && kind != autoKindSimilar {
		fail(w, http.StatusNotFound, "unknown check")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	res, err := s.DB.ExecContext(r.Context(), `UPDATE auto_checks SET enabled = ? WHERE kind = ?`, req.Enabled, kind)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusConflict, "scan once first; then later changes can be checked automatically")
		return
	}
	if !req.Enabled {
		s.stopAuto(kind)
	}
	s.audit(r, "autocheck.set", "", "", map[string]any{"kind": kind, "enabled": req.Enabled})
	s.writeAutoInfo(w, r, kind)
}

// autoGet tells a page whether its results are kept up to date.
func (s *Server) autoGet(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	if kind != autoKindDupes && kind != autoKindSimilar {
		fail(w, http.StatusNotFound, "unknown check")
		return
	}
	s.writeAutoInfo(w, r, kind)
}

// writeAutoInfo sends the state of one kind, naming only the disks this user
// can see.
func (s *Server) writeAutoInfo(w http.ResponseWriter, r *http.Request, kind string) {
	info := s.autoInfo(r.Context(), kind)
	if info == nil {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	readable, err := s.readableDisks(r)
	if err != nil {
		failErr(w, err)
		return
	}
	visible := []string{}
	for _, d := range info.Disks {
		if slices.Contains(readable, d) {
			visible = append(visible, d)
		}
	}
	info.Disks = visible
	writeJSON(w, http.StatusOK, info)
}
