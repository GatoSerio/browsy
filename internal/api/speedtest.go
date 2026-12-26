package api

import (
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The network test measures the way from someone's browser to Browsy, as
// they use it (home network, Tailscale, a Cloudflare tunnel): latency,
// download and upload, and what each side can tell about the connection.
// Results are kept only when the person saves them (the last 50 each).
//
// Test data is random, so nothing on the way can compress or cache it. Each
// person may run a few streams at once and move a limited amount of data in
// a while, so the test can't be used to use up the server's connection.

const (
	speedMaxStreams = 8                // streams at once, per person
	speedWindow     = 10 * time.Minute // data budget period
	speedBudget     = 16 << 30         // bytes per person per period, both ways (a test moves at most 4 GB)
	speedDownMax    = 256 << 20        // one download request
	speedUpMax      = 64 << 20         // one upload request (Cloudflare refuses bodies over 100 MB)
	speedKeep       = 50
)

type speedUse struct {
	streams int
	since   time.Time
	bytes   int64
}

type speedLimits struct {
	mu   sync.Mutex
	used map[int64]*speedUse
}

// begin takes a stream for the user, or says why not.
func (l *speedLimits) begin(uid int64) (end func(n int64), msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used == nil {
		l.used = map[int64]*speedUse{}
	}
	u := l.used[uid]
	if u == nil {
		u = &speedUse{since: time.Now()}
		l.used[uid] = u
	}
	if time.Since(u.since) > speedWindow {
		u.since, u.bytes = time.Now(), 0
	}
	switch {
	case u.streams >= speedMaxStreams:
		return nil, "a test is already running"
	case u.bytes >= speedBudget:
		return nil, "that's enough tests for now: try again in a few minutes"
	}
	u.streams++
	return func(n int64) {
		l.mu.Lock()
		u.streams--
		u.bytes += n
		l.mu.Unlock()
	}, ""
}

// left is how many bytes the user may still move in this period.
func (l *speedLimits) left(uid int64) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u := l.used[uid]; u != nil && time.Since(u.since) <= speedWindow {
		return max(0, speedBudget-u.bytes)
	}
	return speedBudget
}

func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store, no-transform")
}

func (s *Server) speedPing(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	w.WriteHeader(http.StatusNoContent)
}

// speedDown sends ?bytes= random bytes (at most speedDownMax).
func (s *Server) speedDown(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	n, _ := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
	if n <= 0 {
		n = 25 << 20
	}
	n = min(n, speedDownMax, s.speed.left(u.ID))
	end, msg := s.speed.begin(u.ID)
	if msg != "" {
		fail(w, http.StatusTooManyRequests, msg)
		return
	}
	var sent int64
	defer func() { end(sent) }()
	noStore(w)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Encoding", "identity")
	w.Header().Set("Content-Length", strconv.FormatInt(n, 10))
	var seed [32]byte
	for i := range seed {
		seed[i] = byte(rand.Uint32())
	}
	src := rand.NewChaCha8(seed)
	buf := make([]byte, 64<<10)
	for sent < n {
		b := buf[:min(int64(len(buf)), n-sent)]
		src.Read(b)
		k, err := w.Write(b)
		sent += int64(k)
		if err != nil {
			return // the browser stopped reading: the test's time is up
		}
	}
}

// speedUp reads and drops an upload, and says how much arrived.
func (s *Server) speedUp(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	end, msg := s.speed.begin(u.ID)
	if msg != "" {
		fail(w, http.StatusTooManyRequests, msg)
		return
	}
	start := time.Now()
	n, _ := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, speedUpMax))
	end(n)
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"bytes": n, "ms": time.Since(start).Milliseconds()})
}

type speedInfo struct {
	ClientIP   string            `json:"clientIp"`
	Route      string            `json:"route"` // cloudflare | tailscale | home | local | internet
	Proto      string            `json:"proto"`
	Secure     bool              `json:"secure"`
	Host       string            `json:"host"`
	Proxied    bool              `json:"proxied"` // a proxy or tunnel passed the request on
	Cloudflare map[string]string `json:"cloudflare,omitempty"`
	Tailscale  map[string]string `json:"tailscale,omitempty"`
	Server     map[string]string `json:"server"`
}

var tailnetNets = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

// speedRoute says how the request reached Browsy.
func speedRoute(r *http.Request) string {
	a, _ := parseIP(r.RemoteAddr)
	switch {
	case r.Header.Get("CF-Ray") != "":
		return "cloudflare"
	case r.Header.Get("Tailscale-User-Login") != "" || inNets(a, tailnetNets):
		return "tailscale"
	case inNets(a, loopbackNets):
		return "local"
	case inNets(a, homeNets):
		return "home"
	}
	return "internet"
}

func (s *Server) speedInfoFor(r *http.Request) speedInfo {
	u := userFrom(r)
	in := speedInfo{
		ClientIP: clientIP(r), Route: speedRoute(r), Proto: r.Proto, Host: r.Host,
		Secure:  s.secureCookie(r),
		Proxied: r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("CF-Ray") != "",
		Server:  map[string]string{"version": s.Version, "time": time.Now().Format(time.RFC3339)},
	}
	if ray := r.Header.Get("CF-Ray"); ray != "" {
		in.Cloudflare = map[string]string{"ray": ray, "country": r.Header.Get("CF-IPCountry")}
		if _, colo, ok := strings.Cut(ray, "-"); ok {
			in.Cloudflare["colo"] = colo // the Cloudflare data centre, by airport code
		}
	}
	if login := r.Header.Get("Tailscale-User-Login"); login != "" {
		in.Tailscale = map[string]string{"login": login, "name": r.Header.Get("Tailscale-User-Name")}
	}
	if u.IsAdmin() {
		if h, err := os.Hostname(); err == nil {
			in.Server["hostname"] = h
		}
	}
	return in
}

func (s *Server) speedInfo(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	writeJSON(w, http.StatusOK, s.speedInfoFor(r))
}

type speedResult struct {
	ID        int64           `json:"id"`
	User      string          `json:"user,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
	Label     string          `json:"label"`
	DownMbps  float64         `json:"downMbps"`
	UpMbps    float64         `json:"upMbps"`
	PingMs    float64         `json:"pingMs"`
	JitterMs  float64         `json:"jitterMs"`
	ClientIP  string          `json:"clientIp"`
	Route     string          `json:"route"`
	Location  string          `json:"location"`
	Details   json.RawMessage `json:"details"`
}

func (s *Server) speedResults(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	where, args := `t.user_id = ?`, []any{u.ID}
	if r.URL.Query().Get("all") == "1" && u.IsAdmin() {
		where, args = `1`, nil
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT t.id, u.username, t.created_at, t.label, t.down_mbps, t.up_mbps, t.ping_ms, t.jitter_ms,
		t.client_ip, t.route, t.location, t.details FROM speedtests t JOIN users u ON u.id = t.user_id
		WHERE `+where+` ORDER BY t.created_at DESC, t.id DESC LIMIT 500`, args...)
	if err != nil {
		failErr(w, err)
		return
	}
	defer rows.Close()
	out := []speedResult{}
	for rows.Next() {
		var t speedResult
		var at int64
		var details string
		if err := rows.Scan(&t.ID, &t.User, &at, &t.Label, &t.DownMbps, &t.UpMbps, &t.PingMs, &t.JitterMs, &t.ClientIP, &t.Route, &t.Location, &details); err != nil {
			failErr(w, err)
			return
		}
		t.CreatedAt = time.Unix(at, 0)
		t.Details = json.RawMessage(details)
		out = append(out, t)
	}
	writeJSON(w, http.StatusOK, out)
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	for utf8.RuneCountInString(s) > n {
		s = string([]rune(s)[:n])
	}
	return s
}

// speedSave keeps a test the person ran. The address and route are the
// server's own view of this request, not what the browser says.
func (s *Server) speedSave(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	var req struct {
		Label    string          `json:"label"`
		DownMbps float64         `json:"downMbps"`
		UpMbps   float64         `json:"upMbps"`
		PingMs   float64         `json:"pingMs"`
		JitterMs float64         `json:"jitterMs"`
		Location string          `json:"location"`
		Details  json.RawMessage `json:"details"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	for _, v := range []float64{req.DownMbps, req.UpMbps, req.PingMs, req.JitterMs} {
		if v < 0 || v > 1e6 || v != v {
			fail(w, http.StatusBadRequest, "invalid result")
			return
		}
	}
	details := "{}"
	if len(req.Details) > 0 {
		if len(req.Details) > 16<<10 || !json.Valid(req.Details) || req.Details[0] != '{' {
			fail(w, http.StatusBadRequest, "details must be a JSON object under 16 KB")
			return
		}
		details = string(req.Details)
	}
	res, err := s.DB.ExecContext(r.Context(), `INSERT INTO speedtests(user_id, created_at, label, down_mbps, up_mbps, ping_ms, jitter_ms, client_ip, route, location, details)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, u.ID, time.Now().Unix(), clip(req.Label, 80), req.DownMbps, req.UpMbps, req.PingMs, req.JitterMs,
		clientIP(r), speedRoute(r), clip(req.Location, 200), details)
	if err != nil {
		failErr(w, err)
		return
	}
	id, _ := res.LastInsertId()
	s.DB.Exec(`DELETE FROM speedtests WHERE user_id = ? AND id NOT IN
		(SELECT id FROM speedtests WHERE user_id = ? ORDER BY created_at DESC, id DESC LIMIT ?)`, u.ID, u.ID, speedKeep)
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) speedDelete(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	id, ok := pathID(r)
	if !ok {
		fail(w, http.StatusBadRequest, "bad id")
		return
	}
	q, args := `DELETE FROM speedtests WHERE id = ? AND user_id = ?`, []any{id, u.ID}
	if u.IsAdmin() {
		q, args = `DELETE FROM speedtests WHERE id = ?`, []any{id}
	}
	res, err := s.DB.ExecContext(r.Context(), q, args...)
	if err != nil {
		failErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, http.StatusNotFound, "no such result")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
