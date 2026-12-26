package api

// Regression tests for the re-audit of 1.12.0: "home" faked through a
// proxy (R3), weak setup tokens and setup-code guessing (R17), app-login
// and passkey slots churned from many addresses (R18), and Secure cookies
// over plain http at home (R23).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
)

// homeOf runs a request from peer, with headers, through realClient.
func homeOf(s *Server, peer string, hdr ...string) (client string, home bool) {
	h := s.realClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { client, home = r.RemoteAddr, fromHome(r) }))
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = peer
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Add(hdr[i], hdr[i+1])
	}
	h.ServeHTTP(httptest.NewRecorder(), r)
	return
}

// R3/H1: setup always needs the setup code, from home too, and whatever
// address a proxy forwards (or doesn't).
func TestSetupAlwaysNeedsCode(t *testing.T) {
	for _, hv := range []string{"100.64.0.1", "100.127.255.254", "169.254.1.1", "fe80::1", "::ffff:100.64.0.1", "192.168.1.5", "127.0.0.1", "not-an-ip", ""} {
		t.Run("xff="+hv, func(t *testing.T) {
			e := newEnvWith(t, func(c *config.Config) { c.Require2FA = "outside"; c.HomeProxies = "loopback,private" })
			var hdr []string
			if hv != "" {
				hdr = []string{"X-Forwarded-For", hv}
			}
			if code, out := e.client().do("POST", "/api/setup", map[string]string{"username": "evil", "password": "attacker-pass", "code": ""}, hdr...); code != 403 {
				t.Fatalf("setup without the code = %d %s", code, out)
			}
			// No oracle: the status is the same for everyone.
			var st struct{ Needed, CodeNeeded bool }
			_, out := e.client().do("GET", "/api/setup", nil, hdr...)
			json.Unmarshal(out, &st)
			if !st.Needed || !st.CodeNeeded {
				t.Fatalf("status %+v", st)
			}
		})
	}
	// A direct connection from the home network needs it too.
	e := newEnvWith(t, func(c *config.Config) { c.TrustedProxies = "none" })
	if code, _ := e.client().do("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password", "code": ""}); code != 403 {
		t.Fatalf("direct setup from 127.0.0.1 without the code = %d", code)
	}
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
}

// R3: with the default settings no address that comes from a forwarding
// header counts as home, nor does a proxy's request without one.
func TestForwardedAddressesNeverHomeByDefault(t *testing.T) {
	s := &Server{}
	for i, hdr := range [][]string{
		{"X-Forwarded-For", "100.64.0.1"},
		{"X-Forwarded-For", "::ffff:100.64.0.1"},
		{"X-Real-IP", "100.64.0.1"},
		{"X-Forwarded-For", "203.0.113.9, 169.254.0.1"},
		{"X-Forwarded-For", "fe80::1"},
		{"X-Forwarded-For", "192.168.1.5"},
		{"X-Forwarded-For", "203.0.113.9, junk"},
		{"X-Forwarded-For", "junk"},
		{"X-Forwarded-For", "junk, 127.0.0.1"},
		{"X-Real-IP", "junk"},
		nil,
	} {
		for _, peer := range []string{"127.0.0.1:5555", "172.17.0.1:5555", "192.168.1.1:5555"} {
			if got, home := homeOf(s, peer, hdr...); home {
				t.Fatalf("case %d %v from %s: %s counts as home", i, hdr, peer, got)
			}
		}
	}
	// A direct connection (peer not a trusted proxy) is judged by its own
	// address.
	s = &Server{}
	s.Cfg.TrustedProxies = "loopback"
	for peer, want := range map[string]bool{"192.168.1.5:1": true, "100.100.1.2:1": true, "[fd7a:115c:a1e0::5]:1": true, "203.0.113.9:1": false} {
		if _, home := homeOf(s, peer, "X-Forwarded-For", "203.0.113.50"); home != want {
			t.Fatalf("direct from %s: home %v, want %v", peer, home, want)
		}
	}
}

// R3: BROWSY_HOME_PROXIES lets one proxy (tailscale serve) vouch for home
// addresses; junk or a missing header still isn't home, and other proxies
// can't.
func TestHomeProxies(t *testing.T) {
	s := &Server{}
	s.Cfg.HomeProxies = "172.17.0.1"
	cases := []struct {
		peer string
		hdr  []string
		home bool
	}{
		{"172.17.0.1:1", []string{"X-Forwarded-For", "100.101.102.103"}, true},
		{"172.17.0.1:1", []string{"X-Forwarded-For", "fd7a:115c:a1e0::9"}, true},
		{"172.17.0.1:1", []string{"X-Forwarded-For", "203.0.113.9"}, false},
		{"172.17.0.1:1", []string{"X-Forwarded-For", "100.101.102.103, 203.0.113.9"}, false},
		{"172.17.0.1:1", []string{"X-Forwarded-For", "192.168.1.5"}, true}, // it vouches for a LAN address too
		{"172.17.0.1:1", []string{"X-Real-IP", "100.101.102.103"}, true},
		{"172.17.0.1:1", []string{"X-Forwarded-For", "100.101.102.103, junk"}, false},
		{"172.17.0.1:1", []string{"X-Forwarded-For", "junk"}, false},
		{"172.17.0.1:1", nil, false},
		{"172.17.0.1:1", []string{"X-Forwarded-For", "100.101.102.103", "Tailscale-Funnel-Request", "?1"}, false}, // Funnel
		{"172.17.0.2:1", []string{"X-Forwarded-For", "100.101.102.103"}, false},                                   // another proxy
		{"127.0.0.1:1", []string{"X-Forwarded-For", "100.101.102.103"}, false},
	}
	for i, c := range cases {
		if got, home := homeOf(s, c.peer, c.hdr...); home != c.home {
			t.Fatalf("case %d %s %v: %s home %v, want %v", i, c.peer, c.hdr, got, home, c.home)
		}
	}
}

// R3: BROWSY_CLIENT_IP_HEADER is never believed until
// BROWSY_CLIENT_IP_HEADER_FROM is set, so a tailnet address in it from
// anyone else doesn't skip REQUIRE_2FA=outside.
func TestClientIPHeaderTailnetNeeds2FA(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) {
		c.Require2FA = "outside"
		c.ClientIPHeader = "CF-Connecting-IP"
	})
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	for _, v := range []string{"100.100.100.100", "192.168.1.20", "fe80::1"} {
		code, out := e.client().do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"},
			"X-Forwarded-For", "203.0.113.50", "CF-Connecting-IP", v)
		if code != 403 {
			t.Fatalf("CF-Connecting-IP %s = %d %s", v, code, out)
		}
	}
	s := &Server{}
	s.Cfg.ClientIPHeader = "CF-Connecting-IP"
	if got, _ := homeOf(s, "127.0.0.1:1", "X-Forwarded-For", "203.0.113.50", "CF-Connecting-IP", "198.51.100.9"); got != "203.0.113.50" {
		t.Fatalf("client header believed by default: %s", got)
	}
}

// R17: a short BROWSY_SETUP_TOKEN is refused (a random code is used).
func TestShortSetupTokenRefused(t *testing.T) {
	for _, tok := range []string{"0042", "my-own-token", "ABCD-EFGH-JKLM-NPQ"} {
		e := newEnvWith(t, func(c *config.Config) { c.SetupToken = tok })
		s := srvOf(e)
		if s.setupCode == tok || len(normSetupCode(s.setupCode)) != 16 {
			t.Fatalf("token %q: setup code %q", tok, s.setupCode)
		}
		if code, _ := e.client().do("POST", "/api/setup", map[string]string{"username": "evil", "password": "attacker-pass", "code": tok}); code != 403 {
			t.Fatalf("short token %q accepted: %d", tok, code)
		}
	}
	e := newEnvWith(t, func(c *config.Config) { c.SetupToken = "correct-horse-battery" })
	if srvOf(e).setupCode != "correct-horse-battery" {
		t.Fatal("long token ignored")
	}
}

// R17: wrong setup codes count per IPv6 /48 (not /64), and at most 50 from
// everyone in an hour.
func TestSetupCodeGuessingLimits(t *testing.T) {
	e := newEnv(t)
	try := func(xff, code string) int {
		n, _ := e.client().do("POST", "/api/setup", map[string]string{"username": "evil", "password": "attacker-pass", "code": code}, "X-Forwarded-For", xff)
		return n
	}
	for i := 0; i < 5; i++ {
		if n := try(fmt.Sprintf("2001:db8:1:%x::1", i), "AAAA-AAAA-AAAA-AAAA"); n != 403 {
			t.Fatalf("guess %d = %d", i, n)
		}
	}
	if n := try("2001:db8:1:ff::1", "AAAA-AAAA-AAAA-AAAA"); n != 429 {
		t.Fatalf("sixth guess from the same /48 = %d, want 429", n)
	}
	// 45 more from other addresses reach the global cap of 50.
	for i := 0; i < 45; i++ {
		if n := try(fmt.Sprintf("198.51.%d.%d", i/5, i%5+1), "AAAA-AAAA-AAAA-AAAA"); n != 403 {
			t.Fatalf("guess %d = %d", i, n)
		}
	}
	// Past the global cap, wrong codes are slowed down but answered as
	// usual, and no account is made; the right code still works (round 3:
	// others' guesses must not lock the owner out, see security8).
	if n := try("203.0.113.200", "AAAA-AAAA-AAAA-AAAB"); n != 403 {
		t.Fatalf("wrong code after 50 = %d, want 403", n)
	}
	var count int
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	if count != 0 {
		t.Fatal("an account was made")
	}
}

// ncStart starts an app login as ip, straight to the handler.
func ncStart(s *Server, ip string) (int, string) {
	req := httptest.NewRequest("POST", "/index.php/login/v2", nil)
	req.RemoteAddr = ip + ":1234"
	w := httptest.NewRecorder()
	s.ncFlowStart(w, req)
	var st struct{ Login string }
	json.Unmarshal(w.Body.Bytes(), &st)
	if u, err := url.Parse(st.Login); err == nil && st.Login != "" {
		return w.Code, u.Path[strings.LastIndex(u.Path, "/")+1:]
	}
	return w.Code, ""
}

// R18: addresses in one IPv4 /24 share the cap on pending app logins.
func TestNCFlowCapPerSlash24(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	ok := 0
	for a := 1; a <= 40; a++ {
		if n, _ := ncStart(s, fmt.Sprintf("203.0.113.%d", a)); n == 200 {
			ok++
		}
	}
	if ok != 5 {
		t.Fatalf("40 addresses in one /24 started %d logins, want 5", ok)
	}
}

// R18: starts are limited per network per minute, even when the pending
// ones go away.
func TestNCFlowStartRate(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	ok := 0
	for i := 0; i < 20; i++ {
		if n, _ := ncStart(s, "203.0.113.7"); n == 200 {
			ok++
		}
		s.ncFlows.mu.Lock()
		clear(s.ncFlows.byLogin) // as if each were collected or refused
		s.ncFlows.mu.Unlock()
	}
	if ok != maxStartsPerMinute {
		t.Fatalf("%d starts in a minute, want %d", ok, maxStartsPerMinute)
	}
}

// R18 (TestReNewNCFlowEvictionChurn, TestRA_LoginFlowEviction): many
// networks churning app logins can't push out someone else's.
func TestNCFlowChurnKeepsOthers(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	n, victim := ncStart(s, "198.51.100.7")
	if n != 200 {
		t.Fatalf("victim start = %d", n)
	}
	// 40 /24s fill all 200 slots, 5 each, and keep starting.
	for round := 0; round < 3; round++ {
		for a := 0; a < 40; a++ {
			for k := 0; k < 5; k++ {
				ncStart(s, fmt.Sprintf("203.0.%d.%d", a, k+1))
			}
		}
	}
	if s.ncFlows.get(victim) == nil {
		t.Fatal("the victim's pending login was pushed out")
	}
	// Through HTTP, as in the re-audit.
	e2 := newEnv(t)
	start := func(ip string) string {
		req, _ := http.NewRequest("POST", e2.ts.URL+"/index.php/login/v2", nil)
		req.Header.Set("X-Forwarded-For", ip)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var st struct{ Login string }
		json.NewDecoder(res.Body).Decode(&st)
		return st.Login
	}
	legit := start("198.51.100.200")
	for i := 0; i < 40; i++ {
		for j := 0; j < 5; j++ {
			start(fmt.Sprintf("203.0.%d.%d", i, j+1))
		}
	}
	owner := e2.client()
	owner.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	u, _ := url.Parse(legit)
	owner.ok("GET", "/api/client-login/"+u.Path[strings.LastIndex(u.Path, "/")+1:], nil, 200)
}

// R18: a login someone has opened to approve is never pushed out, even by
// one start from each of hundreds of networks.
func TestNCFlowViewedNeverEvicted(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	owner := e.client()
	owner.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	_, tok := ncStart(s, "198.51.100.7")
	owner.ok("GET", "/api/client-login/"+tok, nil, 200)
	for a := 0; a < 600; a++ {
		ncStart(s, fmt.Sprintf("10.%d.%d.1", a/256, a%256))
	}
	owner.ok("GET", "/api/client-login/"+tok, nil, 200)
}

// R18: passkey login ceremonies: one network can't hold more than its
// share, and many networks churning can't push out another's.
func TestPasskeyCeremonyChurn(t *testing.T) {
	var c ceremonies
	req := func(ip string) *http.Request {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = ip + ":1"
		return r
	}
	key := func(ip string) string { return slotKey(req(ip)) }
	put := func(ip string) (string, bool) { return c.put(ceremony{}, key(ip), wideKey(req(ip))) }
	if key("203.0.113.9") != key("203.0.113.200") || key("2001:db8:1:2::1") != key("2001:db8:1:ffff::1") || key("203.0.113.9") == key("203.0.114.9") {
		t.Fatal("slotKey")
	}
	ok := 0
	for a := 1; a <= 40; a++ {
		if _, done := put(fmt.Sprintf("203.0.113.%d", a)); done {
			ok++
		}
	}
	if ok != maxCeremoniesPerIP {
		t.Fatalf("one /24 holds %d ceremonies", ok)
	}
	victim, done := put("198.51.100.7")
	if !done {
		t.Fatal("victim refused")
	}
	for a := 0; a < 300; a++ { // 3000 starts from 300 /24s
		for k := 0; k < maxCeremoniesPerIP; k++ {
			put(fmt.Sprintf("10.%d.%d.1", a/256, a%256))
		}
	}
	if _, ok := c.take(victim); !ok {
		t.Fatal("the victim's ceremony was pushed out")
	}
}

// R23: with an https public address, a login over plain http to another
// address (http://192.168.1.10:8080 at home) gets cookies the browser
// keeps; HTTPS, a trusted proxy's X-Forwarded-Proto, or the public host
// get Secure ones.
func TestCookieSecureFollowsRequest(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.BaseURL = "https://files.example.org" })
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	login := func(host, proto string) (secure map[string]bool, hsts bool) {
		req, _ := http.NewRequest("POST", e.ts.URL+"/api/auth/login", strings.NewReader(`{"username":"paulo","password":"a-long-password"}`))
		req.Header.Set("X-Browsy", "1")
		if host != "" {
			req.Host = host
		}
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("login = %d", res.StatusCode)
		}
		secure = map[string]bool{}
		for _, c := range res.Cookies() {
			secure[c.Name] = c.Secure
		}
		if len(secure) < 2 {
			t.Fatalf("cookies %v", res.Cookies())
		}
		return secure, res.Header.Get("Strict-Transport-Security") != ""
	}
	for _, host := range []string{"", "192.168.1.10:8080", "100.101.102.103:8080"} {
		sec, hsts := login(host, "")
		for name, s := range sec {
			if s {
				t.Fatalf("plain http to %q: cookie %s is Secure", host, name)
			}
		}
		if hsts {
			t.Fatalf("HSTS over plain http to %q", host)
		}
	}
	for _, c := range []struct{ host, proto string }{{"files.example.org", ""}, {"FILES.example.org:80", ""}, {"", "https"}} {
		sec, _ := login(c.host, c.proto)
		for name, s := range sec {
			if !s {
				t.Fatalf("%+v: cookie %s not Secure", c, name)
			}
		}
	}
}
