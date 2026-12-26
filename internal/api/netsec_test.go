package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
)

func TestRealClient(t *testing.T) {
	cases := []struct {
		name, trusted, header, from, peer, xff, hval, want string
		keepProto                                          bool
	}{
		{name: "untrusted peer ignores headers", peer: "203.0.113.5:4000", xff: "1.2.3.4", want: "203.0.113.5"},
		{name: "trusted proxy, single hop", peer: "127.0.0.1:4000", xff: "198.51.100.7", want: "198.51.100.7", keepProto: true},
		{name: "spoofed first hop is skipped", peer: "172.17.0.1:4000", xff: "6.6.6.6, 198.51.100.7", want: "198.51.100.7", keepProto: true},
		{name: "trusted hops are skipped", peer: "127.0.0.1:1", xff: "6.6.6.6, 198.51.100.7, 10.0.0.2", want: "198.51.100.7", keepProto: true},
		{name: "no header", peer: "127.0.0.1:1", want: "127.0.0.1", keepProto: true},
		{name: "client header", header: "CF-Connecting-IP", from: "loopback", peer: "127.0.0.1:1", xff: "6.6.6.6", hval: "2001:db8::1", want: "2001:db8::1", keepProto: true},
		{name: "client header needs its peers set", header: "CF-Connecting-IP", peer: "127.0.0.1:1", xff: "6.6.6.6", hval: "2001:db8::1", want: "6.6.6.6", keepProto: true},
		{name: "trust none", trusted: "none", peer: "127.0.0.1:1", xff: "6.6.6.6", want: "127.0.0.1"},
		{name: "explicit CIDR", trusted: "100.100.0.0/16", peer: "100.100.3.4:1", xff: "9.9.9.9", want: "9.9.9.9", keepProto: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Server{}
			s.Cfg.TrustedProxies = c.trusted
			s.Cfg.ClientIPHeader = c.header
			s.Cfg.ClientIPHeaderFrom = c.from
			var got, proto string
			h := s.realClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, proto = r.RemoteAddr, r.Header.Get("X-Forwarded-Proto")
			}))
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.peer
			r.Header.Set("X-Forwarded-Proto", "https")
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if c.header != "" {
				r.Header.Set(c.header, c.hval)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if got != c.want {
				t.Fatalf("client = %q, want %q", got, c.want)
			}
			if (proto == "https") != c.keepProto {
				t.Fatalf("X-Forwarded-Proto kept = %v, want %v", proto == "https", c.keepProto)
			}
		})
	}
}

func TestLoginThrottleAndKnownDevices(t *testing.T) {
	e := newEnv(t)
	owner := e.client()
	owner.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	owner.ok("POST", "/api/auth/logout", nil, 200)
	from := func(c *client, ip, pw string) int {
		code, _ := c.do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": pw}, "X-Forwarded-For", ip)
		return code
	}
	// The owner logs in once from home: this browser becomes a known device.
	if code := from(owner, "192.168.1.10", "a-long-password"); code != 200 {
		t.Fatalf("owner login = %d", code)
	}

	// An attacker at one address is stopped after 5 tries...
	attacker := e.client()
	for i := 0; i < 5; i++ {
		if code := from(attacker, "203.0.113.9", "guess"); code != 401 {
			t.Fatalf("guess %d = %d", i, code)
		}
	}
	if code := from(attacker, "203.0.113.9", "a-long-password"); code != 429 {
		t.Fatalf("blocked attacker = %d, want 429", code)
	}
	// ...but the owner, elsewhere, is not locked out.
	if code := from(e.client(), "198.51.100.1", "a-long-password"); code != 200 {
		t.Fatalf("owner from another address = %d", code)
	}

	// Guessing from many addresses trips the per-account limit: new devices
	// are refused even with the right password, known devices still get in.
	for i := 0; i < 20; i++ {
		from(attacker, fmt.Sprintf("203.0.114.%d", i), "guess")
	}
	if code := from(e.client(), "198.51.100.2", "a-long-password"); code != 429 {
		t.Fatalf("new device during attack = %d, want 429", code)
	}
	if code := from(owner, "198.51.100.3", "a-long-password"); code != 200 {
		t.Fatalf("known device during attack = %d, want 200", code)
	}
}

func TestRequire2FAOutside(t *testing.T) {
	for _, homeProxies := range []string{"", "loopback"} {
		e := newEnvWith(t, func(c *config.Config) { c.HomeProxies = homeProxies })
		admin := e.client()
		admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
		srvOf(e).Cfg.Require2FA = "outside"
		login := func(ip string) (int, string) {
			var hdr []string
			if ip != "" {
				hdr = []string{"X-Forwarded-For", ip}
			}
			code, out := e.client().do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, hdr...)
			return code, string(out)
		}
		if code, out := login("198.51.100.4"); code != 403 || !strings.Contains(out, "twoFactorRequired") {
			t.Fatalf("outside without 2FA = %d %s", code, out)
		}
		// The test server's peer, 127.0.0.1, is a trusted proxy. Through it
		// the tailnet counts as home only when it is in BROWSY_HOME_PROXIES,
		// and a request it sends without a forwarding header never does.
		// Direct connections: security6_auth_test.go.
		want := 403
		if homeProxies != "" {
			want = 200
		}
		if code, out := login("100.101.102.103"); code != want {
			t.Fatalf("home proxies %q: tailnet = %d %s, want %d", homeProxies, code, out, want)
		}
		if code, _ := login(""); code != 403 {
			t.Fatalf("home proxies %q: no header = %d, want 403", homeProxies, code)
		}
		srvOf(e).Cfg.Require2FA = "all"
		if code, _ := login("192.168.1.5"); code != 403 {
			t.Fatalf("all mode at home = %d, want 403", code)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	get := func(proto string) http.Header {
		req, _ := http.NewRequest("GET", e.ts.URL+"/", nil)
		if proto != "" {
			req.Header.Set("X-Forwarded-Proto", proto)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.Header
	}
	h := get("")
	if !strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self'") || h.Get("Strict-Transport-Security") != "" {
		t.Fatalf("plain http headers: %v", h)
	}
	if get("https").Get("Strict-Transport-Security") == "" {
		t.Fatal("no HSTS behind an HTTPS proxy")
	}
}

func TestShareLinkUsesPublicAddress(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, e.disks+"/media/a.txt", []byte("hi"))
	var sh struct{ Token, URL string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "a.txt"}, 201), &sh)
	if sh.URL != "" {
		t.Fatalf("url without a public address = %q", sh.URL)
	}
	srvOf(e).Cfg.ShareURL = "https://files.example.org"
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "a.txt"}, 201), &sh)
	if sh.URL != "https://files.example.org/s/"+sh.Token {
		t.Fatalf("url = %q", sh.URL)
	}
	var list []struct{ URL string }
	json.Unmarshal(admin.ok("GET", "/api/shares", nil, 200), &list)
	if len(list) != 2 || !strings.HasPrefix(list[0].URL, "https://files.example.org/s/") {
		t.Fatalf("list = %+v", list)
	}
}
