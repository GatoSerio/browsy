package api

// Regression tests for the December 2026 audit: first-admin setup (H1),
// emailed links built from the Host header (M1), the per-account login
// limit race (M2), forwarded-address spoofing (M10), and smaller login
// fixes from the Low list.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
)

// H1: a fresh install can't be claimed from outside the home network
// without the setup code printed in the log.
func TestSetupNeedsCodeFromOutside(t *testing.T) {
	e := newEnv(t)
	code := srvOf(e).setupCode
	if len(normSetupCode(code)) != 16 {
		t.Fatalf("setup code %q", code)
	}
	status := func(hdr ...string) (st struct{ Needed, CodeNeeded bool }) {
		_, out := e.client().do("GET", "/api/setup", nil, hdr...)
		json.Unmarshal(out, &st)
		return
	}
	if st := status("X-Forwarded-For", "203.0.113.66"); !st.Needed || !st.CodeNeeded {
		t.Fatalf("status from outside: %+v", st)
	}
	// The code is needed from home too (security6_auth_test.go).
	if st := status(); !st.Needed || !st.CodeNeeded {
		t.Fatalf("status from home: %+v", st)
	}
	setup := func(c *client, ip, code string) int {
		n, _ := c.do("POST", "/api/setup", map[string]string{"username": "evil", "password": "attacker-pass", "code": code}, "X-Forwarded-For", ip)
		return n
	}
	attacker := e.client()
	if n := setup(attacker, "203.0.113.66", ""); n != 403 {
		t.Fatalf("setup from outside without code = %d", n)
	}
	// A private address that only X-Forwarded-For vouches for isn't home.
	if n := setup(attacker, "192.168.1.5", ""); n != 403 {
		t.Fatalf("setup with a forwarded private address = %d", n)
	}
	for i := 0; i < 4; i++ {
		if n := setup(attacker, "203.0.113.66", "AAAA-AAAA-AAAA-AAAA"); n != 403 {
			t.Fatalf("wrong code %d = %d", i, n)
		}
	}
	if n := setup(attacker, "203.0.113.66", code); n != 429 {
		t.Fatalf("after 5 wrong codes = %d, want 429", n)
	}
	var count int
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	if count != 0 {
		t.Fatal("an account was made")
	}
	// The owner, outside, with the code (any case, without dashes).
	owner := e.client()
	if n := setup(owner, "198.51.100.8", strings.ToLower(strings.ReplaceAll(code, "-", ""))); n != 200 {
		t.Fatalf("setup with the code = %d", n)
	}
	var me struct{ Role string }
	json.Unmarshal(owner.ok("GET", "/api/me", nil, 200), &me)
	if me.Role != "admin" {
		t.Fatalf("role %q", me.Role)
	}
}

// H1: BROWSY_SETUP_TOKEN replaces the random code.
func TestSetupTokenFromConfig(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.SetupToken = "my-own-setup-token-2026" })
	c := e.client()
	if n, _ := c.do("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password", "code": "not-it"}, "X-Forwarded-For", "203.0.113.1"); n != 403 {
		t.Fatalf("wrong token = %d", n)
	}
	if n, out := c.do("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password", "code": "my-own-setup-token-2026"}, "X-Forwarded-For", "203.0.113.1"); n != 200 {
		t.Fatalf("right token = %d %s", n, out)
	}
	// Once there are users, no code is made at startup.
	s2 := &Server{DB: srvOf(e).DB}
	s2.prepareSetup()
	if s2.setupCode != "" {
		t.Fatal("setup code with users")
	}
}

// fakeSMTP5 accepts messages on loopback and sends their bodies on ch.
func fakeSMTP5(t *testing.T) (port int, ch chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ch = make(chan string, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := bufio.NewReader(c)
				fmt.Fprint(c, "220 fake\r\n")
				var data strings.Builder
				inData := false
				for {
					line, err := rd.ReadString('\n')
					if err != nil {
						return
					}
					if inData {
						if line == ".\r\n" {
							inData = false
							ch <- data.String()
							fmt.Fprint(c, "250 ok\r\n")
							continue
						}
						data.WriteString(line)
						continue
					}
					cmd := strings.ToUpper(strings.TrimSpace(line))
					switch {
					case strings.HasPrefix(cmd, "DATA"):
						inData = true
						fmt.Fprint(c, "354 go\r\n")
					case strings.HasPrefix(cmd, "QUIT"):
						fmt.Fprint(c, "221 bye\r\n")
						return
					default:
						fmt.Fprint(c, "250 ok\r\n")
					}
				}
			}(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ch
}

func forgotWithHost(t *testing.T, e *env, host, user string) int {
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/auth/forgot", strings.NewReader(`{"username":"`+user+`"}`))
	req.Host = host
	req.Header.Set("X-Browsy", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}

// M1: without a configured public address "Forgot password?" is off, so
// a made-up Host header can't end up in a reset email.
func TestForgotPasswordNeedsPublicURL(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw", "email": "ana@example.org"}, 200)
	port, mails := fakeSMTP5(t)
	admin.ok("PUT", "/api/admin/alerts", map[string]any{"smtpHost": "127.0.0.1", "smtpPort": port, "mailFrom": "browsy@example.org"}, 200)
	var st struct{ CanReset, CanMail bool }
	json.Unmarshal(e.client().ok("GET", "/api/setup", nil, 200), &st)
	if st.CanReset || !st.CanMail {
		t.Fatalf("status without a public address: %+v", st)
	}
	if n := forgotWithHost(t, e, "evil.example", "ana"); n != 404 {
		t.Fatalf("forgot without a public address = %d", n)
	}
	var links int
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM account_links`).Scan(&links)
	if links != 0 {
		t.Fatal("a reset link was made")
	}
	select {
	case m := <-mails:
		t.Fatalf("mail sent: %s", m)
	case <-time.After(200 * time.Millisecond):
	}
	// An admin's link may still use the address the admin is on.
	var l struct{ URL string }
	var id int64
	srvOf(e).DB.QueryRow(`SELECT id FROM users WHERE username = 'ana'`).Scan(&id)
	json.Unmarshal(admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", id), map[string]any{"kind": "reset"}, 200), &l)
	if !strings.HasPrefix(l.URL, e.ts.URL+"/reset#") {
		t.Fatalf("admin link %q", l.URL)
	}

	// With BROWSY_SHARE_URL set, the email uses it whatever the Host says.
	srvOf(e).Cfg.ShareURL = "https://files.example.org"
	json.Unmarshal(e.client().ok("GET", "/api/setup", nil, 200), &st)
	if !st.CanReset {
		t.Fatal("canReset with a public address")
	}
	if n := forgotWithHost(t, e, "evil.example", "ana"); n != 200 {
		t.Fatalf("forgot = %d", n)
	}
	select {
	case m := <-mails:
		if strings.Contains(m, "evil.example") || !strings.Contains(m, "https://files.example.org/reset#") {
			t.Fatalf("mail:\n%s", m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no mail")
	}
}

// M2: guesses sent at once from many addresses can't get more real
// password checks than the per-account limit allows.
func TestLoginAccountLimitRace(t *testing.T) {
	e := newEnv(t)
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	const n = 80
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			code, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": fmt.Sprint("guess-", i)},
				"X-Forwarded-For", fmt.Sprintf("2001:db8:%x::1", i))
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if codes[401] > 20 || codes[401]+codes[429] != n {
		t.Fatalf("answers %v: more password checks than the account limit (20)", codes)
	}
}

// M2 / Low: once the per-account limit trips, unknown names answer the
// same as real ones, so the limit can't be used to find accounts.
func TestLoginAccountLimitNoEnumeration(t *testing.T) {
	e := newEnv(t)
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	try := func(user string, i int) (int, string) {
		code, out := e.client().do("POST", "/api/auth/login", map[string]string{"username": user, "password": "x"},
			"X-Forwarded-For", fmt.Sprintf("198.18.%d.%d", i/200, i%200+1))
		return code, string(out)
	}
	for i := 0; i < 21; i++ {
		try("paulo", i)
		try("nobody", 100+i)
	}
	a, outA := try("paulo", 300)
	b, outB := try("nobody", 301)
	if a != 429 || b != 429 || outA != outB {
		t.Fatalf("existing %d %s, unknown %d %s", a, outA, b, outB)
	}
}

// M10a: BROWSY_CLIENT_IP_HEADER is believed only from its own peers.
func TestClientIPHeaderOnlyFromItsPeers(t *testing.T) {
	cases := []struct {
		name, from, trusted, homeProxies, peer, xff, hval, want string
		home                                                    bool
	}{
		{name: "default: nobody's", peer: "127.0.0.1:1", xff: "203.0.113.50", hval: "198.51.100.9", want: "203.0.113.50"},
		{name: "listed peer", from: "loopback", peer: "127.0.0.1:1", xff: "203.0.113.50", hval: "198.51.100.9", want: "198.51.100.9"},
		{name: "peer not allowed", from: "10.9.9.9", peer: "127.0.0.1:1", xff: "203.0.113.50", hval: "198.51.100.9", want: "203.0.113.50"},
		{name: "allowed peer", from: "10.9.9.9", peer: "10.9.9.9:1", xff: "6.6.6.6", hval: "198.51.100.9", want: "198.51.100.9"},
		{name: "private address in the header is not home", from: "loopback", peer: "127.0.0.1:1", xff: "203.0.113.50", hval: "192.168.1.20", want: "192.168.1.20"},
		{name: "tailnet address from a home proxy is home", homeProxies: "loopback", peer: "127.0.0.1:1", xff: "100.101.102.103", want: "100.101.102.103", home: true},
		{name: "tailnet address from another proxy is not", peer: "127.0.0.1:1", xff: "100.101.102.103", want: "100.101.102.103"},
		{name: "forwarded private address is not home", peer: "172.17.0.1:1", xff: "192.168.1.20", want: "192.168.1.20"},
		{name: "forwarded private address from a home proxy is home", homeProxies: "private", peer: "172.17.0.1:1", xff: "192.168.1.20", want: "192.168.1.20", home: true},
		{name: "spoofed private address before a real one", peer: "127.0.0.1:1", xff: "192.168.1.20, 203.0.113.9", want: "203.0.113.9"},
		{name: "direct from home", trusted: "loopback", peer: "192.168.1.20:1", want: "192.168.1.20", home: true},
		{name: "a trusted proxy without a header is not home", peer: "192.168.1.20:1", want: "192.168.1.20"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Server{}
			s.Cfg.ClientIPHeader = "CF-Connecting-IP"
			s.Cfg.ClientIPHeaderFrom = c.from
			s.Cfg.TrustedProxies = c.trusted
			s.Cfg.HomeProxies = c.homeProxies
			var got string
			var home bool
			h := s.realClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got, home = r.RemoteAddr, fromHome(r) }))
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.peer
			if c.xff != "" {
				r.Header.Set("X-Forwarded-For", c.xff)
			}
			if c.hval != "" {
				r.Header.Set("CF-Connecting-IP", c.hval)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if got != c.want || home != c.home {
				t.Fatalf("client %q home %v, want %q %v", got, home, c.want, c.home)
			}
		})
	}
}

// M10: a visitor can't skip REQUIRE_2FA=outside by claiming a home address
// in a forwarding header.
func TestForwardedHomeAddressNeeds2FA(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) {
		c.Require2FA = "outside"
		c.ClientIPHeader = "CF-Connecting-IP"
		c.ClientIPHeaderFrom = "loopback"
	})
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	login := func(hdr ...string) int {
		code, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, hdr...)
		return code
	}
	if n := login("X-Forwarded-For", "203.0.113.50", "CF-Connecting-IP", "192.168.1.20"); n != 403 {
		t.Fatalf("spoofed client header = %d", n)
	}
	if n := login("X-Forwarded-For", "192.168.1.20"); n != 403 {
		t.Fatalf("spoofed X-Forwarded-For = %d", n)
	}
	// A proxy that sends no forwarding header: the visitor is unknown.
	if n := login(); n != 403 {
		t.Fatalf("proxy without a header = %d", n)
	}
	if n := login("X-Forwarded-For", "100.101.102.103"); n != 403 {
		t.Fatalf("tailnet through a proxy not in BROWSY_HOME_PROXIES = %d", n)
	}
}

// Low: the app-login approval page names the configured address and warns
// when the login was started elsewhere.
func TestNCFlowApprovalWarns(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.ShareURL = "https://files.example.org" })
	victim := e.client()
	victim.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	req, _ := http.NewRequest("POST", e.ts.URL+"/index.php/login/v2", nil)
	req.Host = "browsy-login.evil.example"
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh) mirall/3.14.1")
	req.Header.Set("X-Forwarded-For", "203.0.113.77")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var start struct{ Login string }
	json.NewDecoder(res.Body).Decode(&start)
	res.Body.Close()
	u, _ := url.Parse(start.Login)
	tok := u.Path[strings.LastIndex(u.Path, "/")+1:]
	var info struct {
		Server      string
		Outside     bool
		SameAddress bool
	}
	json.Unmarshal(victim.ok("GET", "/api/client-login/"+tok, nil, 200), &info)
	if info.Server != "https://files.example.org" || !info.Outside || info.SameAddress {
		t.Fatalf("info %+v", info)
	}
}

// Low: passkeys end with an admin's password reset, and on request with a
// reset link or a password change; a password change ends pending links.
func TestPasswordResetsEndPasskeys(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw"}, 200)
	db := srvOf(e).DB
	var id int64
	db.QueryRow(`SELECT id FROM users WHERE username='ana'`).Scan(&id)
	addKey := func(name string) {
		db.Exec(`INSERT INTO passkeys(id, user_id, name, data, created_at) VALUES (?,?,?,?,?)`, []byte(name), id, name, "{}", time.Now().Unix())
	}
	keys := func() (n int) {
		db.QueryRow(`SELECT COUNT(*) FROM passkeys WHERE user_id = ?`, id).Scan(&n)
		return
	}
	addKey("thief")
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", id), map[string]any{"password": "fresh-password-1"}, 200)
	if keys() != 0 {
		t.Fatal("passkey survived an admin reset")
	}

	// A reset link, with and without removing passkeys.
	addKey("k1")
	var l struct{ URL string }
	json.Unmarshal(admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", id), map[string]any{"kind": "reset"}, 200), &l)
	tok := linkToken(t, l.URL)
	var info struct{ Passkeys int }
	json.Unmarshal(e.client().ok("POST", "/api/account-link/info", map[string]string{"token": tok}, 200), &info)
	if info.Passkeys != 1 {
		t.Fatalf("link info passkeys = %d", info.Passkeys)
	}
	e.client().ok("POST", "/api/account-link", map[string]any{"token": tok, "password": "fresh-password-2"}, 200)
	if keys() != 1 {
		t.Fatal("passkey removed without asking")
	}
	json.Unmarshal(admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", id), map[string]any{"kind": "reset"}, 200), &l)
	tok = linkToken(t, l.URL)
	e.client().ok("POST", "/api/account-link", map[string]any{"token": tok, "password": "fresh-password-3", "removePasskeys": true}, 200)
	if keys() != 0 {
		t.Fatal("passkey kept when asked to remove")
	}

	// Changing the password: ends a pending link; removes passkeys if asked.
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "fresh-password-3"}, 200)
	addKey("k2")
	admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", id), map[string]any{"kind": "reset"}, 200)
	ana.ok("POST", "/api/me/password", map[string]any{"current": "fresh-password-3", "new": "fresh-password-4"}, 200)
	var links int
	db.QueryRow(`SELECT COUNT(*) FROM account_links WHERE user_id = ?`, id).Scan(&links)
	if links != 0 || keys() != 1 {
		t.Fatalf("after change: links %d, passkeys %d", links, keys())
	}
	ana.ok("POST", "/api/me/password", map[string]any{"current": "fresh-password-4", "new": "fresh-password-5", "removePasskeys": true}, 200)
	if keys() != 0 {
		t.Fatal("passkey kept when asked to remove")
	}
}

// Low: the mount helper's password re-check has an attempt limit.
func TestMountPasswordThrottled(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	for i := 0; i < 5; i++ {
		if n, out := admin.do("POST", "/api/admin/mounts/media", map[string]string{"action": "ro", "password": "guess"}); n != 400 {
			t.Fatalf("guess %d = %d %s", i, n, out)
		}
	}
	if n, _ := admin.do("POST", "/api/admin/mounts/media", map[string]string{"action": "ro", "password": "a-long-password"}); n != 429 {
		t.Fatalf("after 5 wrong passwords = %d, want 429", n)
	}
}

// Info: with an https public address the login cookies are HTTPS-only for
// requests to that address, even when the proxy doesn't say the request was
// HTTPS. (Plain http to another address: security6_auth_test.go.)
func TestCookiesSecureWithHTTPSAddress(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.BaseURL = "https://files.example.org" })
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	req, _ := http.NewRequest("POST", e.ts.URL+"/api/auth/login", strings.NewReader(`{"username":"paulo","password":"a-long-password"}`))
	req.Host = "files.example.org"
	req.Header.Set("X-Browsy", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 || len(res.Cookies()) < 2 {
		t.Fatalf("login = %d, cookies %v", res.StatusCode, res.Cookies())
	}
	for _, c := range res.Cookies() {
		if !c.Secure {
			t.Fatalf("cookie %s not Secure", c.Name)
		}
	}
}

func TestRequire2FAMode(t *testing.T) {
	for v, want := range map[string]string{"": "off", "off": "off", "outside": "outside", "public": "outside", "all": "all", "on": "all", "bogus": "off"} {
		if got := Require2FAMode(v); got != want {
			t.Fatalf("%q = %q, want %q", v, got, want)
		}
	}
}
