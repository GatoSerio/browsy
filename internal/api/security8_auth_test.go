package api

// Round 3 leftovers (auth side): app-login and passkey slot churn, the
// setup lockout, LAN devices treated as proxies, cookie Secure flags, home
// folder name case, and the __Host- session cookie. Ported from the round-3
// proofs of concept, inverted: these pass when the weakness is gone.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/config"
)

// ageFlows moves every pending app login's start back by d.
func ageFlows(s *Server, d time.Duration) {
	s.ncFlows.mu.Lock()
	for _, f := range s.ncFlows.byLogin {
		f.created = f.created.Add(-d)
	}
	s.ncFlows.mu.Unlock()
}

// Was TestR3FindingFlowChurnManyNetworks: ~256 /48s (one IPv6 /40) no
// longer push out a waiting app login, in its grace period or after.
func TestS8FlowChurnOneSlash40KeepsLegit(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	noWideLimit(s)
	code, legit := ncStart(s, "198.51.100.7")
	if code != 200 || legit == "" {
		t.Fatalf("legit start = %d", code)
	}
	churn := func() int {
		n := 0
		for i := 0; i < 256; i++ {
			if c, _ := ncStart(s, fmt.Sprintf("2001:db8:%x::1", i)); c == 200 {
				n++
			}
		}
		return n
	}
	if n := churn(); n < maxNCFlows-1 {
		t.Fatalf("attacker got only %d starts", n)
	}
	if s.ncFlows.get(legit) == nil {
		t.Fatal("legit flow pushed out during its grace period")
	}
	ageFlows(s, 5*time.Minute) // past the grace period: still the attacker's /40 goes first
	// (a minute later, so the per-network start limit lets them go on)
	for i := 0; i < 256; i++ {
		s.ncFlows.starts.Reset(fmt.Sprintf("2001:db8:%x::/48", i))
	}
	churn()
	if s.ncFlows.get(legit) == nil {
		t.Fatal("legit flow pushed out after its grace period by one /40")
	}
	if n := len(s.ncFlows.byLogin); n > maxNCFlows {
		t.Fatalf("%d flows kept", n)
	}
}

// A person starting an app login while one network holds every slot (all
// just started) still gets one: the network holding the most makes room.
func TestS8FlowLegitStartsDuringChurn(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	noWideLimit(s)
	for i := 0; i < 256 && len(s.ncFlows.byLogin) < maxNCFlows; i++ {
		ncStart(s, fmt.Sprintf("2001:db8:%x::1", i))
	}
	if len(s.ncFlows.byLogin) != maxNCFlows {
		t.Fatalf("filled %d", len(s.ncFlows.byLogin))
	}
	if code, _ := ncStart(s, "198.51.100.7"); code != 200 {
		t.Fatalf("legit start while full = %d", code)
	}
	// Same with IPv4 /24s inside one /16.
	e = newEnv(t)
	s = srvOf(e)
	noWideLimit(s)
	for i := 0; i < 250 && len(s.ncFlows.byLogin) < maxNCFlows; i++ {
		ncStart(s, fmt.Sprintf("203.0.%d.1", i))
	}
	if code, _ := ncStart(s, "198.51.100.7"); code != 200 {
		t.Fatalf("legit start while full (v4) = %d", code)
	}
}

// Residual bound: with one login in each of 200 different /16s (or /40s),
// nothing in its grace period is pushed out: newcomers get 429 instead.
func TestS8FlowManyWideNetworksRespectGrace(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	_, legit := ncStart(s, "198.51.100.7")
	for i := 0; len(s.ncFlows.byLogin) < maxNCFlows; i++ {
		if c, _ := ncStart(s, fmt.Sprintf("%d.%d.0.1", 11+i/200, i%200)); c != 200 {
			t.Fatalf("start %d = %d", i, c)
		}
	}
	if code, _ := ncStart(s, "45.1.0.1"); code != 429 {
		t.Fatalf("start with every slot in its grace period = %d, want 429", code)
	}
	if s.ncFlows.get(legit) == nil {
		t.Fatal("legit flow pushed out in its grace period")
	}
	if n := len(s.ncFlows.byLogin); n != maxNCFlows {
		t.Fatalf("%d flows", n)
	}
	// Past the grace period, starting again from the same networks
	// replaces their own logins, not the legit one.
	ageFlows(s, 5*time.Minute)
	for i := 0; i < maxNCFlows-1; i++ {
		s.ncFlows.starts.Reset(fmt.Sprintf("%d.%d.0.0/24", 11+i/200, i%200))
		if c, _ := ncStart(s, fmt.Sprintf("%d.%d.0.1", 11+i/200, i%200)); c != 200 {
			t.Fatalf("restart %d = %d", i, c)
		}
	}
	if s.ncFlows.get(legit) == nil {
		t.Fatal("legit flow pushed out by networks replacing their own")
	}
	// Residual: a network that holds none yet pushes out the oldest past
	// its grace period (here the legit one): it takes ~200 different /16s
	// (or IPv6 /40s) to keep doing that.
	if c, _ := ncStart(s, "45.1.0.1"); c != 200 || s.ncFlows.get(legit) != nil {
		t.Fatalf("residual changed: %d", c)
	}
}

// Opened (being approved) flows are still never pushed out.
func TestS8FlowViewedKept(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	owner := e.client()
	owner.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	_, tok := ncStart(s, "198.51.100.7")
	owner.ok("GET", "/api/client-login/"+tok, nil, 200)
	ageFlows(s, 10*time.Minute)
	for i := 0; i < 600; i++ {
		ncStart(s, fmt.Sprintf("%d.%d.0.1", 11+i/200, i%200))
	}
	owner.ok("GET", "/api/client-login/"+tok, nil, 200)
}

func TestS8PickEvictee(t *testing.T) {
	now := time.Now()
	old, young := now.Add(-time.Hour), now.Add(-time.Second)
	cases := []struct {
		name      string
		entries   []slotEntry
		key, wide string
		want      string
	}{
		{"all singletons in grace", []slotEntry{{"a", "k1", "w1", young}, {"b", "k2", "w2", young}}, "k9", "w9", ""},
		{"oldest singleton past grace", []slotEntry{{"a", "k1", "w1", young}, {"b", "k2", "w2", old}}, "k9", "w9", "b"},
		{"bigger network first, even in grace", []slotEntry{{"a", "k1", "w1", old}, {"b", "k2", "w2", young}, {"c", "k2", "w2", young}}, "k9", "w9", "b"},
		{"own /24's in grace, oldest first", []slotEntry{{"b", "k2", "w2", young}, {"c", "k2", "w2", young.Add(-time.Millisecond)}}, "k2", "w2", "c"},
		{"own /24 first among equals", []slotEntry{{"a", "k1", "w1", old}, {"b", "k2", "w2", young}}, "k2", "w2", "b"},
		{"lone login in its /16, other /24: kept in grace", []slotEntry{{"b", "k2", "w2", young}}, "k3", "w2", ""},
		{"own /16 holding several: replaces its own", []slotEntry{{"b", "k2", "w2", young}, {"c", "k3", "w2", young.Add(-time.Millisecond)}}, "k4", "w2", "c"},
		{"others' past grace when own holds none", []slotEntry{{"a", "k1", "w1", old}, {"b", "k2", "w2", young}}, "k3", "w3", "a"},
	}
	for _, c := range cases {
		if got := pickEvictee(c.entries, c.key, c.wide, now); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

// Passkeys: registrations are capped per account (a new one replaces the
// account's oldest), so one account can't fill the table; login
// ceremonies follow the same rules as app logins.
func TestS8PasskeyRegistrationsPerUser(t *testing.T) {
	var c ceremonies
	var ids []string
	for i := 0; i < 5; i++ {
		id, ok := c.put(ceremony{userID: 7}, fmt.Sprintf("10.0.%d.0/24", i), "10.0.0.0/16")
		if !ok {
			t.Fatalf("registration %d refused", i)
		}
		ids = append(ids, id)
		time.Sleep(time.Millisecond)
	}
	n := 0
	for _, v := range c.m {
		if v.userID == 7 {
			n++
		}
	}
	if n != maxRegistrationsPerUser {
		t.Fatalf("account holds %d registrations", n)
	}
	if _, ok := c.m[ids[0]]; ok {
		t.Fatal("the oldest registration was kept")
	}
	if _, ok := c.take(ids[4]); !ok {
		t.Fatal("the newest registration is gone")
	}
	// Another account's are untouched.
	other, _ := c.put(ceremony{userID: 8}, "10.1.0.0/24", "10.1.0.0/16")
	for i := 0; i < 5; i++ {
		c.put(ceremony{userID: 7}, fmt.Sprintf("10.2.%d.0/24", i), "10.2.0.0/16")
	}
	if _, ok := c.take(other); !ok {
		t.Fatal("another account's registration was pushed out")
	}
}

func TestS8PasskeyLoginGrace(t *testing.T) {
	var c ceremonies
	legit, ok := c.put(ceremony{}, "198.51.100.0/24", "198.51.0.0/16")
	if !ok {
		t.Fatal("legit refused")
	}
	// One login ceremony in each of many different /16s, all just started.
	for i := 0; len(c.m) < maxCeremonies; i++ {
		c.put(ceremony{}, fmt.Sprintf("x%d/24", i), fmt.Sprintf("w%d", i))
	}
	if _, ok := c.put(ceremony{}, "203.0.113.0/24", "203.0.0.0/16"); ok {
		t.Fatal("a ceremony in its grace period was pushed out by a lone newcomer")
	}
	if _, ok := c.m[legit]; !ok {
		t.Fatal("legit pushed out")
	}
	// A network holding many is pushed out first, even in the grace period.
	var big ceremonies
	for i := 0; len(big.m) < maxCeremonies; i++ {
		big.put(ceremony{}, fmt.Sprintf("2001:db8:%x::/48", i), "2001:d00::/40")
	}
	if _, ok := big.put(ceremony{}, "198.51.100.0/24", "198.51.0.0/16"); !ok {
		t.Fatal("legit refused while one /40 holds every slot")
	}
}

// Was TestR3FindingSetupGlobalLockout: after 50 wrong codes from many
// addresses, the owner's right code still works; wrong ones get the usual
// answer (slowed), and the per-network limit still applies.
func TestS8SetupRightCodeAfterGlobalCap(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 10; i++ {
		for k := 0; k < 5; k++ {
			e.client().do("POST", "/api/setup", map[string]string{"username": "x", "password": "attacker-pass", "code": "WRONG"}, "X-Forwarded-For", fmt.Sprintf("203.0.113.%d", i+1))
		}
	}
	// Per network: the 6th try from the same address is refused.
	if code, _ := e.client().do("POST", "/api/setup", map[string]string{"username": "x", "password": "attacker-pass", "code": "WRONG"}, "X-Forwarded-For", "203.0.113.1"); code != 429 {
		t.Fatalf("6th wrong code from one address = %d", code)
	}
	start := time.Now()
	code, out := e.client().do("POST", "/api/setup", map[string]string{"username": "x", "password": "attacker-pass", "code": "STILL-WRONG"}, "X-Forwarded-For", "198.51.100.9")
	if code != 403 || !strings.Contains(string(out), "codeNeeded") {
		t.Fatalf("wrong code over the global cap = %d %s, want the usual 403", code, out)
	}
	if time.Since(start) < setupSlowDelay {
		t.Fatal("not slowed down over the global cap")
	}
	code, out = e.client().do("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, "X-Forwarded-For", "198.51.100.1")
	if code != 200 {
		t.Fatalf("owner with the right code after 50 wrong ones = %d %s", code, out)
	}
}

// The setup code has enough entropy for the global cap to be only a
// slowdown: 16 characters of a 32-letter alphabet.
func TestS8SetupCodeEntropy(t *testing.T) {
	if len(setupAlphabet) != 32 || 256%len(setupAlphabet) != 0 {
		t.Fatal("alphabet size changed: check the bias and the bits")
	}
	if c := normSetupCode(newSetupCode()); len(c) != 16 {
		t.Fatalf("code %q", c)
	}
	if minSetupToken < 16 {
		t.Fatal("BROWSY_SETUP_TOKEN minimum lowered")
	}
}

// Was TestR3FindingDefaultLANPeerIsTrustedProxy: the behaviour stays (it
// can't be told apart from a LAN proxy), but a direct LAN browser is
// detected and logged.
func TestS8LANBrowserAsProxyWarning(t *testing.T) {
	req := func(h ...string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		for i := 0; i+1 < len(h); i += 2 {
			r.Header.Set(h[i], h[i+1])
		}
		return r
	}
	a := netip.MustParseAddr
	cases := []struct {
		peer string
		r    *http.Request
		want bool
	}{
		{"192.168.1.50", req(), true},
		{"10.0.0.8", req(), true},
		{"192.168.1.50", req("X-Forwarded-For", "203.0.113.7"), false}, // a proxy
		{"172.18.0.1", req(), false},                                   // Docker gateway
		{"127.0.0.1", req(), false},
		{"192.168.1.2", req(), false}, // named in BROWSY_HOME_PROXIES
	}
	home := parseNets("", "192.168.1.2")
	for _, c := range cases {
		if got := lanBrowserAsProxy(a(c.peer), c.r, "", home); got != c.want {
			t.Errorf("%s %v: got %v", c.peer, c.r.Header, got)
		}
	}

	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	s := &Server{Cfg: config.Config{}}
	h := s.realClient(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for i := 0; i < 5; i++ {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "192.168.1.50:5555"
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.18.0.1:5555"
	h.ServeHTTP(httptest.NewRecorder(), r)
	if n := strings.Count(buf.String(), "BROWSY_TRUSTED_PROXIES=none"); n != 1 {
		t.Fatalf("warning logged %d times:\n%s", n, buf.String())
	}
	// With BROWSY_TRUSTED_PROXIES=none there is nothing to warn about.
	buf.Reset()
	s = &Server{Cfg: config.Config{TrustedProxies: "none"}}
	h = s.realClient(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	r = httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.168.1.50:5555"
	h.ServeHTTP(httptest.NewRecorder(), r)
	if buf.Len() != 0 {
		t.Fatalf("warned with TRUSTED_PROXIES=none: %s", buf.String())
	}
}

// rawReq sends a request with the given Host and headers and returns the
// response's cookies by name.
func rawReq(t *testing.T, e *env, method, path, host string, body any, h ...string) (int, map[string]*http.Cookie) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	req.Header.Set("X-Browsy", "1")
	if host != "" {
		req.Host = host
	}
	for i := 0; i+1 < len(h); i += 2 {
		req.Header.Set(h[i], h[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	out := map[string]*http.Cookie{}
	for _, c := range res.Cookies() {
		out[c.Name] = c
	}
	return res.StatusCode, out
}

// Share-unlock, view-count and upload-link cookies follow secureCookie
// (the public https host gets Secure ones even when the proxy says
// nothing; a home address over plain http doesn't).
func TestS8ShareCookiesSecure(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.BaseURL = "https://files.example.org" })
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	os.WriteFile(filepath.Join(e.disks, "media", "f.txt"), []byte("x"), 0o644)
	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "f.txt", "password": "open sesame", "expiresDays": 7}, 201), &sh)
	base := "/api/s/" + sh.Token
	_, ck := rawReq(t, e, "POST", base+"/unlock", "files.example.org", map[string]string{"password": "open sesame"})
	c := ck[shareCookieName(t, ck)]
	if c == nil || !c.Secure {
		t.Fatalf("unlock cookie on the public host: %+v", ck)
	}
	_, ck = rawReq(t, e, "POST", base+"/unlock", "192.168.1.10:8080", map[string]string{"password": "open sesame"})
	if c := ck[shareCookieName(t, ck)]; c == nil || c.Secure {
		t.Fatalf("unlock cookie at home over http: %+v", ck)
	}
	_, ck = rawReq(t, e, "GET", base, "files.example.org", nil)
	for name, c := range ck {
		if strings.HasPrefix(name, "browsy_seen_") && !c.Secure {
			t.Fatalf("view cookie not Secure on the public host")
		}
	}
}

func shareCookieName(t *testing.T, ck map[string]*http.Cookie) string {
	for n := range ck {
		if strings.HasPrefix(n, "browsy_share_") {
			return n
		}
	}
	return ""
}

// R24: on a case-sensitive disk a folder "ana" is not Ana's home ("Ana"):
// not her limit, not her links, not her trash; moving from it into her
// home is not "the same owner".
func TestS8HomeOwnerCaseSensitiveDisk(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	s.Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "Ana", "password": "another-long-pw", "limits": map[string]any{"quota": 100}}, 200)
	anaID := userID(t, e, "Ana")
	os.MkdirAll(filepath.Join(e.disks, "private", "Ana"), 0o755)
	os.MkdirAll(filepath.Join(e.disks, "private", "ana"), 0o755)
	if _, err := os.Stat(filepath.Join(e.disks, "private", "ANA")); err == nil {
		t.Skip("test disk is case-insensitive")
	}
	ctx := context.Background()
	if name, id, ok := s.homeOwner(ctx, "private", "Ana/x"); !ok || id != anaID || name != "Ana" {
		t.Fatalf("Ana/x: %q %d %v", name, id, ok)
	}
	if _, _, ok := s.homeOwner(ctx, "private", "ana/x"); ok {
		t.Fatal(`"ana" counted as Ana's home`)
	}
	ana := &auth.User{ID: anaID, Username: "Ana"}
	if !s.inHome(ana, "private", "Ana/x") || s.inHome(ana, "private", "ana/x") || s.inHome(ana, "private", "Anna/x") {
		t.Fatal("inHome")
	}
	if s.sameOwner("private", "ana/x", "private", "Ana/y") {
		t.Fatal(`moving from "ana" into "Ana" counted as the same owner`)
	}
	if !s.sameOwner("private", "Ana/x", "private", "Ana/y") {
		t.Fatal("within Ana's home not the same owner")
	}
	s.wroteQuota("private", "ana/x", 1000)
	s.quota.mu.Lock()
	added := s.quota.added["ana"]
	s.quota.mu.Unlock()
	if added != 0 {
		t.Fatalf(`writes into "ana" counted for Ana: %d`, added)
	}
	s.wroteQuota("private", "Ana/x", 10)
	s.quota.mu.Lock()
	added = s.quota.added["ana"]
	s.quota.mu.Unlock()
	if added != 10 {
		t.Fatalf("writes into Ana's home: %d", added)
	}

	// End to end: Ana's limit doesn't apply in "ana", and it does in "Ana".
	if _, _, _, ok := s.quotaOwner(ctx, "private", "ana/big.bin"); ok {
		t.Fatal(`Ana's limit applied in "ana"`)
	}
	if _, _, _, ok := s.quotaOwner(ctx, "private", "Ana/big.bin"); !ok {
		t.Fatal("Ana's limit not applied in her home")
	}
}

// __Host- session cookie over HTTPS; the old name over plain http at home,
// and still read (sessions from before keep working). A cookie under the
// old name doesn't override the __Host- one.
func TestS8HostPrefixedSessionCookie(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.BaseURL = "https://files.example.org" })
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	creds := map[string]string{"username": "paulo", "password": "a-long-password"}
	code, ck := rawReq(t, e, "POST", "/api/auth/login", "files.example.org", creds)
	hc := ck[auth.HostCookieName]
	if code != 200 || hc == nil || !hc.Secure || hc.Path != "/" || hc.Domain != "" || ck[auth.CookieName] != nil {
		t.Fatalf("https login: %d %+v", code, ck)
	}
	code, ck = rawReq(t, e, "POST", "/api/auth/login", "192.168.1.10:8080", creds)
	lc := ck[auth.CookieName]
	if code != 200 || lc == nil || lc.Secure || ck[auth.HostCookieName] != nil {
		t.Fatalf("http login at home: %d %+v", code, ck)
	}
	me := func(cookies ...*http.Cookie) int {
		req, _ := http.NewRequest("GET", e.ts.URL+"/api/me", nil)
		for _, c := range cookies {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if me(hc) != 200 || me(lc) != 200 {
		t.Fatal("session cookies not accepted")
	}
	// A tossed old-name cookie (someone else's valid session) next to a
	// stale __Host- one: the __Host- one decides.
	if me(&http.Cookie{Name: auth.HostCookieName, Value: "stale"}, lc) != 401 {
		t.Fatal("old-name cookie overrode the __Host- one")
	}
	// Over https only the __Host- cookie counts: an old-name one may have
	// been planted from a sibling subdomain or a plain-http page to log the
	// visitor into someone else's account.
	if code, _ := rawReq(t, e, "GET", "/api/me", "files.example.org", nil, "Cookie", auth.CookieName+"="+lc.Value); code != 401 {
		t.Fatalf("old-name cookie accepted over https: %d", code)
	}
	if code, _ := rawReq(t, e, "GET", "/api/me", "files.example.org", nil, "Cookie", auth.HostCookieName+"="+hc.Value); code != 200 {
		t.Fatalf("__Host- cookie over https: %d", code)
	}
	// Logging in again over https replaces an old-name cookie.
	code, ck = rawReq(t, e, "POST", "/api/auth/login", "files.example.org", creds, "Cookie", auth.CookieName+"="+lc.Value)
	if old := ck[auth.CookieName]; code != 200 || old == nil || old.MaxAge >= 0 {
		t.Fatalf("old-name cookie not cleared: %+v", ck)
	}
	// Logging out ends the session and clears both.
	code, ck = rawReq(t, e, "POST", "/api/auth/logout", "files.example.org", nil, "Cookie", auth.HostCookieName+"="+hc.Value)
	if c := ck[auth.HostCookieName]; code != 200 || c == nil || c.MaxAge >= 0 || !c.Secure {
		t.Fatalf("logout: %d %+v", code, ck)
	}
	if me(hc) != 401 {
		t.Fatal("session still valid after logout")
	}
}

// noWideLimit lifts the per-/16 (/40) start limit, for tests of eviction
// with many starts from one wide network.
func noWideLimit(s *Server) {
	s.ncFlows.starts, s.ncFlows.wides = newStartLimit(), auth.NewThrottle(1<<20, time.Minute)
}

// One wide network can't keep restarting logins to keep them in their
// grace period forever: it gets maxWideStarts per wideStartWindow, while
// another network still starts.
func TestSec9FlowWideStartLimit(t *testing.T) {
	e := newEnv(t)
	s := srvOf(e)
	ok := 0
	for i := 0; i < 40; i++ {
		if c, _ := ncStart(s, fmt.Sprintf("203.0.%d.1", i)); c == 200 {
			ok++
		}
	}
	if ok != maxWideStarts {
		t.Fatalf("one /16 started %d in a window, want %d", ok, maxWideStarts)
	}
	if c, _ := ncStart(s, "198.51.100.7"); c != 200 {
		t.Fatalf("another network: %d", c)
	}
}
