package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// Traffic counters and records for the About page: requests and bytes since
// start and in all, and the best seen (fastest download and upload, most
// requests in a second, most at once, highest memory). Counting is a few
// atomic adds per request; the all-time numbers are saved in settings
// every few minutes and at shutdown.

const (
	statsKey      = "stats"
	statsSaveEach = 5 * time.Minute
	// Transfers smaller than this say more about latency than speed.
	speedMinBytes = 4 << 20
)

type statRecord struct {
	Value float64 `json:"value"`          // bytes/s, requests, or bytes
	At    int64   `json:"at,omitempty"`   // unix seconds
	Size  int64   `json:"size,omitempty"` // the transfer's size, for speeds
}

type statRecords struct {
	Download   statRecord `json:"download"`   // bytes/s
	Upload     statRecord `json:"upload"`     // bytes/s
	PerSecond  statRecord `json:"perSecond"`  // requests in one second
	Concurrent statRecord `json:"concurrent"` // requests open at once
	Memory     statRecord `json:"memory"`     // process resident memory, bytes
}

type statTotals struct {
	Requests int64 `json:"requests"`
	Sent     int64 `json:"sent"`
	Received int64 `json:"received"`
}

type savedStats struct {
	Since   int64       `json:"since"` // when counting began
	Totals  statTotals  `json:"totals"`
	Records statRecords `json:"records"`
}

type traffic struct {
	requests, sent, received atomic.Int64 // since start
	inflight                 atomic.Int64
	peakInflight             atomic.Int64 // since start, for a cheap check

	mu      sync.Mutex
	loaded  bool
	base    savedStats  // as loaded at start
	session statRecords // since start
	all     statRecords // all time
	sec     int64       // the current second, and its requests
	secN    int64
}

// record keeps v in r if it beats it.
func (r *statRecord) offer(v float64, size int64, now time.Time) bool {
	if v <= r.Value {
		return false
	}
	*r = statRecord{Value: v, At: now.Unix(), Size: size}
	return true
}

func (t *traffic) offer(pick func(*statRecords) *statRecord, v float64, size int64, now time.Time) {
	t.mu.Lock()
	if pick(&t.session).offer(v, size, now) {
		pick(&t.all).offer(v, size, now)
	}
	t.mu.Unlock()
}

func (t *traffic) begin(now time.Time) {
	n := t.inflight.Add(1)
	t.mu.Lock()
	if s := now.Unix(); s != t.sec {
		t.sec, t.secN = s, 0
	}
	t.secN++
	if float64(t.secN) > t.session.PerSecond.Value {
		t.session.PerSecond.offer(float64(t.secN), 0, now)
		t.all.PerSecond.offer(float64(t.secN), 0, now)
	}
	t.mu.Unlock()
	if n > t.peakInflight.Load() {
		t.peakInflight.Store(n)
		t.offer(func(r *statRecords) *statRecord { return &r.Concurrent }, float64(n), 0, now)
	}
}

func (t *traffic) end(start time.Time, sent, received int64) {
	now := time.Now()
	t.inflight.Add(-1)
	t.requests.Add(1)
	t.sent.Add(sent)
	t.received.Add(received)
	d := now.Sub(start).Seconds()
	if d <= 0 {
		return
	}
	if sent >= speedMinBytes {
		t.offer(func(r *statRecords) *statRecord { return &r.Download }, float64(sent)/d, sent, now)
	}
	if received >= speedMinBytes {
		t.offer(func(r *statRecords) *statRecord { return &r.Upload }, float64(received)/d, received, now)
	}
}

type countingBody struct {
	io.ReadCloser
	n int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	return n, err
}

// countTraffic counts every request: the web app, the API, WebDAV and the
// Nextcloud apps. chi's wrapper keeps Flush, Hijack and ReadFrom (sendfile),
// so downloads and live updates work as before.
func (s *Server) countTraffic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/speedtest/") {
			next.ServeHTTP(w, r) // network tests would swamp the traffic numbers
			return
		}
		start := time.Now()
		s.traffic.begin(start)
		var body *countingBody
		if r.Body != nil && r.Body != http.NoBody {
			body = &countingBody{ReadCloser: r.Body}
			r.Body = body
		}
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		defer func() {
			var received int64
			if body != nil {
				received = body.n
			}
			s.traffic.end(start, int64(ww.BytesWritten()), received)
		}()
		next.ServeHTTP(ww, r)
	})
}

func (s *Server) loadStats() {
	t := &s.traffic
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.loaded {
		return
	}
	t.loaded = true
	var raw string
	if s.DB.QueryRow(`SELECT value FROM settings WHERE key = ?`, statsKey).Scan(&raw) == nil {
		json.Unmarshal([]byte(raw), &t.base)
	}
	if t.base.Since == 0 {
		t.base.Since = time.Now().Unix()
	}
	// Records from before keep counting; this run's are merged in as they come.
	for _, p := range recordFields {
		if v := *p(&t.base.Records); v.Value > p(&t.all).Value {
			*p(&t.all) = v
		}
	}
}

var recordFields = []func(*statRecords) *statRecord{
	func(r *statRecords) *statRecord { return &r.Download },
	func(r *statRecords) *statRecord { return &r.Upload },
	func(r *statRecords) *statRecord { return &r.PerSecond },
	func(r *statRecords) *statRecord { return &r.Concurrent },
	func(r *statRecords) *statRecord { return &r.Memory },
}

// sampleMemory offers the process's peak resident memory as a record.
func (s *Server) sampleMemory() {
	if p := readProcStatus(); p.peakRSS > 0 {
		s.traffic.offer(func(r *statRecords) *statRecord { return &r.Memory }, float64(p.peakRSS), 0, time.Now())
	}
}

// statsNow is what has been counted: since start, and in all.
func (s *Server) statsNow() (since statTotals, sinceRec statRecords, all savedStats) {
	s.loadStats()
	s.sampleMemory()
	t := &s.traffic
	since = statTotals{Requests: t.requests.Load(), Sent: t.sent.Load(), Received: t.received.Load()}
	t.mu.Lock()
	defer t.mu.Unlock()
	all = savedStats{
		Since: t.base.Since,
		Totals: statTotals{
			Requests: t.base.Totals.Requests + since.Requests,
			Sent:     t.base.Totals.Sent + since.Sent,
			Received: t.base.Totals.Received + since.Received,
		},
		Records: t.all,
	}
	return since, t.session, all
}

// SaveStats writes the all-time totals and records. Called every few
// minutes and at shutdown.
func (s *Server) SaveStats() {
	_, _, all := s.statsNow()
	b, _ := json.Marshal(all)
	if _, err := s.DB.Exec(`INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, statsKey, string(b)); err != nil {
		slog.Warn("stats: save", "err", err)
	}
}

func (s *Server) runStatsSaver(ctx context.Context) {
	s.loadStats()
	t := time.NewTicker(statsSaveEach)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.SaveStats()
		}
	}
}
