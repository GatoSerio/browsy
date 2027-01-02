package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/GatoSerio/browsy/internal/config"
)

// linkToken is the secret of a link: what is behind its #.
func linkToken(t *testing.T, link string) string {
	t.Helper()
	_, tok, ok := strings.Cut(link, "#")
	if !ok || len(tok) < 40 {
		t.Fatalf("no token behind a # in %q", link)
	}
	return tok
}

func require2FA(mode string) func(*config.Config) {
	return func(c *config.Config) { c.Require2FA = mode }
}

// invited makes the first admin and an invited account, and returns the
// admin's browser, the account's id and the invite's token.
func invited(t *testing.T, e *env, name string) (*client, int64, string) {
	t.Helper()
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct {
		ID   int64
		Link accountLink
	}
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": name, "invite": true}, 200), &made)
	return admin, made.ID, linkToken(t, made.Link.URL)
}

func newUserLink(t *testing.T, admin *client, id int64, kind string) string {
	t.Helper()
	var l accountLink
	json.Unmarshal(admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", id), map[string]any{"kind": kind}, 200), &l)
	return linkToken(t, l.URL)
}

// chooseTOTP adds an authenticator app and returns its secret.
func (c *client) chooseTOTP() string {
	c.e.t.Helper()
	var setup struct{ Secret string }
	json.Unmarshal(c.ok("POST", "/api/activate/totp/setup", nil, 200), &setup)
	code, err := totp.GenerateCode(setup.Secret, time.Now())
	if err != nil {
		c.e.t.Fatal(err)
	}
	c.ok("POST", "/api/activate/totp", map[string]string{"code": code}, 200)
	return setup.Secret
}

func (c *client) recoveryCodes(path string) []string {
	c.e.t.Helper()
	var out struct{ Codes []string }
	json.Unmarshal(c.ok("POST", path, nil, 200), &out)
	if len(out.Codes) != recoveryCodes {
		c.e.t.Fatalf("recovery codes: %v", out.Codes)
	}
	return out.Codes
}

// activate goes all the way with a link, with an authenticator app.
func (c *client) activate(tok, password string) []string {
	c.e.t.Helper()
	c.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
	c.ok("POST", "/api/activate/password", map[string]string{"password": password}, 200)
	c.chooseTOTP()
	codes := c.recoveryCodes("/api/activate/codes")
	c.ok("POST", "/api/activate/finish", nil, 200)
	return codes
}

// The bug this is for: where two-step login is required, a new account could
// not log in to add its second factor.
func TestActivationWithTwoStepRequired(t *testing.T) {
	for _, mode := range []string{"outside", "all"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnvWith(t, require2FA(mode))
			// The first admin is at home and has a session from the setup.
			_, id, tok := invited(t, e, "ana")
			ana := e.client()

			// Looking at the link doesn't spend it.
			var info struct{ Kind, Username string }
			for range 3 {
				json.Unmarshal(ana.ok("POST", "/api/account-link/info", map[string]string{"token": tok}, 200), &info)
			}
			if info.Kind != "invite" || info.Username != "ana" {
				t.Fatalf("link info: %+v", info)
			}
			// Nor does it set a password the old way, without a second factor.
			ana.ok("POST", "/api/account-link", map[string]string{"token": tok, "password": "anas-own-password"}, 404)

			var st activationView
			json.Unmarshal(ana.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200), &st)
			if !st.FactorNeeded || st.Username != "ana" || st.Kind != "invite" {
				t.Fatalf("start: %+v", st)
			}
			ana.ok("POST", "/api/activate/finish", nil, 400) // nothing chosen
			ana.ok("POST", "/api/activate/password", map[string]string{"password": "short"}, 400)
			ana.ok("POST", "/api/activate/password", map[string]string{"password": "anas-own-password"}, 200)
			ana.ok("POST", "/api/activate/finish", nil, 400) // no second factor, also at home
			ana.ok("POST", "/api/activate/codes", nil, 400)
			ana.ok("POST", "/api/activate/totp", map[string]string{"code": "000000"}, 400) // none offered yet
			ana.ok("POST", "/api/activate/totp/setup", nil, 200)
			ana.ok("POST", "/api/activate/totp", map[string]string{"code": "12345"}, 400)
			ana.ok("POST", "/api/activate/finish", nil, 400) // shown, not proven
			secret := ana.chooseTOTP()
			ana.ok("POST", "/api/activate/finish", nil, 400) // no recovery codes yet

			// Until the end the account has nothing.
			var hash, sec string
			var n int
			db := srvOf(e).DB
			db.QueryRow(`SELECT pw_hash, COALESCE(totp_secret, '') FROM users WHERE id = ?`, id).Scan(&hash, &sec)
			db.QueryRow(`SELECT COUNT(*) FROM recovery_codes`).Scan(&n)
			if hash != "" || sec != "" || n != 0 {
				t.Fatalf("written before the end: %q %q %d", hash, sec, n)
			}
			codes := ana.recoveryCodes("/api/activate/codes")
			ana.ok("GET", "/api/me", nil, 401) // not logged in yet
			ana.ok("POST", "/api/activate/finish", nil, 200)
			ana.ok("GET", "/api/me", nil, 200)
			ana.ok("GET", "/api/activate", nil, 401)
			ana.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 404)

			// Kept as hashes.
			var kept string
			db.QueryRow(`SELECT group_concat(code_hash) FROM recovery_codes WHERE user_id = ?`, id).Scan(&kept)
			if strings.Count(kept, ",") != recoveryCodes-1 || strings.Contains(kept, codes[0]) || strings.Contains(kept, normSetupCode(codes[0])) {
				t.Fatalf("codes kept as %q", kept)
			}
			// The code that proved the app can't be used again to log in.
			code, _ := totp.GenerateCode(secret, time.Now().Add(-30*time.Second))
			if c, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-own-password", "code": code}); c != 401 {
				t.Fatalf("old code = %d", c)
			}
			e.client().ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-own-password", "code": codes[0]}, 200)
		})
	}
}

// Without the setting the second factor is offered, not demanded.
func TestActivationWithoutTwoStep(t *testing.T) {
	e := newEnvWith(t, require2FA("off"))
	admin, id, tok := invited(t, e, "ana")
	ana := e.client()
	ana.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
	ana.ok("POST", "/api/activate/password", map[string]string{"password": "anas-own-password"}, 200)
	ana.ok("POST", "/api/activate/finish", nil, 200)
	ana.ok("GET", "/api/me", nil, 200)

	// For an account in use the link is there for the second factor.
	tok = newUserLink(t, admin, id, "enroll")
	ana.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
	ana.ok("POST", "/api/activate/password", map[string]string{"password": "anas-new-password"}, 200)
	ana.ok("POST", "/api/activate/finish", nil, 400)
}

// An activation opens nothing but its own routes.
func TestActivationIsNotASession(t *testing.T) {
	e := newEnvWith(t, require2FA("outside"))
	admin, id, tok := invited(t, e, "ana")
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", id), map[string]string{"media": "write"}, 200)
	ana := e.client()
	ana.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
	ana.ok("POST", "/api/activate/password", map[string]string{"password": "anas-own-password"}, 200)
	ana.chooseTOTP()

	u, _ := url.Parse(e.ts.URL)
	var secret string
	for _, c := range ana.c.Jar.Cookies(u) {
		if c.Name != activationCookie {
			t.Fatalf("a cookie besides its own: %s", c.Name)
		}
		secret = c.Value
	}
	// Also when its token is put where a session's, an app password or an
	// agent's key goes.
	forged := e.client()
	forged.c.Jar.SetCookies(u, []*http.Cookie{{Name: "browsy_session", Value: secret}, {Name: "__Host-browsy_session", Value: secret}})
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("ana:"+secret))
	withPw := "Basic " + base64.StdEncoding.EncodeToString([]byte("ana:anas-own-password"))

	for _, x := range []struct{ method, path string }{
		{"GET", "/api/me"}, {"GET", "/api/disks"}, {"GET", "/api/fs/list?" + q("media", "")}, {"GET", "/api/search?q=a"},
		{"GET", "/api/fs/raw?" + q("media", "a.txt")}, {"GET", "/api/thumb?" + q("media", "a.jpg")},
		{"POST", "/api/me/app-passwords"}, {"POST", "/api/me/agents"}, {"POST", "/api/me/passkeys/begin"}, {"POST", "/api/me/recovery-codes"},
		{"GET", "/api/calendars"}, {"GET", "/api/contacts"}, {"GET", "/api/admin/users"}, {"GET", "/api/admin/two-factor"},
		{"GET", "/api/m/music/home"}, {"GET", "/api/m/books/home"}, {"GET", "/api/m/movies/home"}, {"GET", "/api/sync/list"},
		{"PROPFIND", "/dav/"}, {"PROPFIND", "/remote.php/dav/files/ana/"}, {"PROPFIND", "/caldav/"}, {"POST", "/mcp"},
	} {
		for who, try := range map[string]func() int{
			"activation": func() int { c, _ := ana.do(x.method, x.path, nil); return c },
			"as session": func() int { c, _ := forged.do(x.method, x.path, nil); return c },
			"as app password": func() int {
				c, _ := e.client().do(x.method, x.path, nil, "Authorization", basic)
				return c
			},
			"as key": func() int {
				c, _ := e.client().do(x.method, x.path, nil, "Authorization", "Bearer "+secret)
				return c
			},
			"chosen password": func() int { c, _ := ana.do(x.method, x.path, nil, "Authorization", withPw); return c },
		} {
			// 403 and 404: refused before (the agents are off, the modules not built in).
			if c := try(); c != 401 && c != 403 && c != 404 {
				t.Errorf("%s %s with the %s = %d", x.method, x.path, who, c)
			}
		}
	}
	// Files and WebDAV are there, and answer that a login is needed.
	ana.ok("GET", "/api/fs/list?"+q("media", ""), nil, 401)
	if c, _ := ana.do("PROPFIND", "/dav/", nil); c != 401 {
		t.Errorf("WebDAV = %d", c)
	}
	// With the agents let in, /mcp asks for a key too.
	admin.ok("PUT", "/api/admin/agents", map[string]bool{"on": true}, 200)
	for who, c := range map[string]*client{"activation": ana, "as key": e.client()} {
		if code, out := c.do("POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, "Authorization", "Bearer "+secret); code != 401 {
			t.Errorf("/mcp with the %s = %d %s", who, code, out)
		}
	}
}

func TestActivationOnlyOnce(t *testing.T) {
	e := newEnvWith(t, require2FA("outside"))
	_, id, tok := invited(t, e, "ana")
	// Both go up to the last step, and then finish at the same time.
	both := []*client{e.client(), e.client()}
	for i, c := range both {
		c.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
		c.ok("POST", "/api/activate/password", map[string]string{"password": fmt.Sprintf("the-password-of-%d", i)}, 200)
		c.chooseTOTP()
		c.recoveryCodes("/api/activate/codes")
	}
	got := make([]int, len(both))
	var wg sync.WaitGroup
	for i, c := range both {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _ = c.do("POST", "/api/activate/finish", nil)
		}()
	}
	wg.Wait()
	won := -1
	for i, c := range got {
		if c == 200 && won < 0 {
			won = i
		} else if c != 404 && c != 401 {
			t.Fatalf("finished: %v", got)
		}
	}
	if won < 0 {
		t.Fatalf("nobody finished: %v", got)
	}
	both[won].ok("GET", "/api/me", nil, 200)
	both[1-won].ok("GET", "/api/me", nil, 401)
	both[1-won].ok("GET", "/api/activate", nil, 401)
	var n int
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM recovery_codes WHERE user_id = ?`, id).Scan(&n)
	if n != recoveryCodes {
		t.Fatalf("%d recovery codes", n)
	}
	if c, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": fmt.Sprintf("the-password-of-%d", 1-won)}); c != 401 {
		t.Fatalf("the other's password = %d", c)
	}
}

// A link that expired, was used, was revoked, is for something else or never
// was: the same answer.
func TestActivationLinkGone(t *testing.T) {
	e := newEnvWith(t, require2FA("outside"))
	admin, id, used := invited(t, e, "ana")
	e.client().activate(used, "anas-own-password")
	db := srvOf(e).DB

	dead := map[string]string{"used": used, "made up": strings.Repeat("x", 43), "not a token": "x", "empty": ""}
	dead["revoked"] = newUserLink(t, admin, id, "enroll")
	admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d/link", id), nil, 200)
	dead["replaced"] = newUserLink(t, admin, id, "enroll")
	dead["expired"] = newUserLink(t, admin, id, "enroll")
	db.Exec(`UPDATE account_links SET expires_at = ?`, time.Now().Unix()-1)
	type answer struct {
		code int
		body string
	}
	want := answer{404, `{"error":"` + linkGone + `"}`}
	for what, tok := range dead {
		for _, path := range []string{"/api/activate/start", "/api/account-link/info", "/api/account-link"} {
			body := map[string]string{"token": tok}
			if path == "/api/account-link" {
				body["password"] = "some-long-password"
			}
			c, out := e.client().do("POST", path, body)
			if got := (answer{c, strings.TrimSpace(string(out))}); got != want {
				t.Errorf("%s, %s: %+v", path, what, got)
			}
		}
	}
	// A reset link doesn't open an activation.
	reset := newUserLink(t, admin, id, "reset")
	c, out := e.client().do("POST", "/api/activate/start", map[string]string{"token": reset})
	if got := (answer{c, strings.TrimSpace(string(out))}); got != want {
		t.Errorf("reset link: %+v", got)
	}

	// Revoking or disabling ends one under way, and so does the time.
	for what, stop := range map[string]func(){
		"revoked": func() { admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d/link", id), nil, 200) },
		"disabled": func() {
			admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", id), map[string]any{"disabled": true}, 200)
		},
		"expired": func() {
			s := srvOf(e)
			s.activations.mu.Lock()
			for _, a := range s.activations.m {
				a.created = a.created.Add(-activationTTL - time.Second)
			}
			s.activations.mu.Unlock()
		},
	} {
		admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", id), map[string]any{"disabled": false}, 200)
		ana := e.client()
		ana.ok("POST", "/api/activate/start", map[string]string{"token": newUserLink(t, admin, id, "enroll")}, 200)
		ana.ok("GET", "/api/activate", nil, 200)
		stop()
		ana.ok("POST", "/api/activate/password", map[string]string{"password": "anas-own-password"}, 401)
		if c, _ := ana.do("POST", "/api/activate/finish", nil); c != 401 {
			t.Errorf("%s: finish = %d", what, c)
		}
	}
}

// Stopping halfway changes nothing, and the link still works.
func TestActivationLeftHalfway(t *testing.T) {
	e := newEnvWith(t, require2FA("outside"))
	_, _, tok := invited(t, e, "ana")
	first := e.client()
	first.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
	first.ok("POST", "/api/activate/password", map[string]string{"password": "first-long-password"}, 200)
	first.chooseTOTP()
	first.recoveryCodes("/api/activate/codes")
	second := e.client()
	second.activate(tok, "second-long-password")
	second.ok("GET", "/api/me", nil, 200)
}

// The link for a lost phone: what was there before ends.
func TestEnrollLinkReplacesTheOldFactor(t *testing.T) {
	e := newEnvWith(t, require2FA("outside"))
	admin, id, tok := invited(t, e, "ana")
	phone := e.client()
	old := phone.activate(tok, "anas-own-password")
	db := srvOf(e).DB
	db.Exec(`INSERT INTO passkeys(id, user_id, name, data, created_at) VALUES (?,?,?,?,?)`, []byte("lost"), id, "lost phone", "{}", 1)

	laptop := e.client()
	tok = newUserLink(t, admin, id, "enroll")
	laptop.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
	phone.ok("GET", "/api/me", nil, 200) // nothing ends until it is done
	laptop.activate(tok, "anas-new-password")
	phone.ok("GET", "/api/me", nil, 401)
	var keys int
	db.QueryRow(`SELECT COUNT(*) FROM passkeys WHERE user_id = ?`, id).Scan(&keys)
	if keys != 0 {
		t.Fatal("the lost phone's passkey still logs in")
	}
	if c, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-new-password", "code": old[0]}); c != 401 {
		t.Fatalf("an old recovery code = %d", c)
	}

	// The admins see when and from where.
	var users []adminUser
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	if u := users[0]; u.Username != "ana" || time.Since(time.Unix(u.ActivatedAt, 0)) > time.Minute || u.ActivatedIP == "" {
		t.Fatalf("admin list: %+v", u)
	}
}

// A reset link, an admin's or one asked for on the login page, leaves the
// second factor as it is.
func TestResetLeavesTheSecondFactor(t *testing.T) {
	e := newEnvWith(t, require2FA("outside"))
	admin, id, tok := invited(t, e, "ana")
	codes := e.client().activate(tok, "anas-own-password")
	s := srvOf(e)
	s.DB.Exec(`INSERT INTO passkeys(id, user_id, name, data, created_at) VALUES (?,?,?,?,?)`, []byte("key"), id, "phone", "{}", 1)
	factors := func() (out string) {
		s.DB.QueryRow(`SELECT totp_secret || '|' || (SELECT COUNT(*) FROM passkeys WHERE user_id = u.id) || '|' || (SELECT COUNT(*) FROM recovery_codes WHERE user_id = u.id) FROM users u WHERE id = ?`, id).Scan(&out)
		return
	}
	before := factors()
	if !strings.HasSuffix(before, "|1|10") {
		t.Fatal(before)
	}
	forgot, _, err := s.newLink(t.Context(), id, "reset", forgotLinkTTL, 0)
	if err != nil {
		t.Fatal(err)
	}
	e.client().ok("POST", "/api/account-link", map[string]any{"token": forgot, "password": "a-stranger-was-here", "removePasskeys": true}, 400)
	for i, tok := range []string{forgot, ""} {
		if tok == "" {
			tok = newUserLink(t, admin, id, "reset")
		}
		pw := fmt.Sprintf("anas-password-%d", i)
		anon := e.client()
		anon.ok("POST", "/api/account-link", map[string]string{"token": tok, "password": pw}, 200)
		anon.ok("GET", "/api/me", nil, 401)
		if factors() != before {
			t.Fatalf("the reset changed the second factor: %s, was %s", factors(), before)
		}
		// So the new password alone doesn't log in.
		if c, out := anon.do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": pw}); c != 401 || !strings.Contains(string(out), "totpRequired") {
			t.Fatalf("login after the reset = %d %s", c, out)
		}
	}
	e.client().ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-password-1", "code": codes[3]}, 200)
}

func TestRecoveryCodes(t *testing.T) {
	e := newEnvWith(t, require2FA("all"))
	admin, id, tok := invited(t, e, "ana")
	ana := e.client()
	codes := ana.activate(tok, "anas-own-password")
	login := func(code string) (int, string) {
		c, out := e.client().do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-own-password", "code": code})
		return c, string(out)
	}
	// However it is typed, and once.
	if c, out := login(" " + strings.ToLower(strings.ReplaceAll(codes[0], "-", " "))); c != 200 || !strings.Contains(out, `"recoveryLeft":9`) {
		t.Fatalf("recovery code = %d %s", c, out)
	}
	if c, _ := login(codes[0]); c != 401 {
		t.Fatalf("the same code again = %d", c)
	}
	// Another's codes aren't theirs, and a code doesn't stand for the password.
	if srvOf(e).useRecoveryCode(id+1, codes[1]) {
		t.Fatal("a code worked for someone else")
	}
	if c, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "wrong-password", "code": codes[1]}); c != 401 {
		t.Fatalf("code with a wrong password = %d", c)
	}

	// With a passkey and no app, the login asks for one.
	db := srvOf(e).DB
	db.Exec(`UPDATE users SET totp_secret = NULL WHERE id = ?`, id)
	db.Exec(`INSERT INTO passkeys(id, user_id, name, data, created_at) VALUES (?,?,?,?,?)`, []byte("key"), id, "phone", "{}", 1)
	if c, out := login(""); c != 401 || !strings.Contains(out, `"recoveryOnly":true`) {
		t.Fatalf("login with a passkey only = %d %s", c, out)
	}
	if c, _ := login(codes[1]); c != 200 {
		t.Fatalf("recovery code without an app = %d", c)
	}

	// New ones end the old. They need the password given lately.
	db.Exec(`UPDATE sessions SET confirmed_at = ? WHERE user_id = ?`, time.Now().Add(-time.Hour).UTC(), id)
	ana.ok("POST", "/api/me/recovery-codes", nil, 403)
	ana.ok("POST", "/api/me/confirm", map[string]string{"password": "anas-own-password"}, 200)
	fresh := ana.recoveryCodes("/api/me/recovery-codes")
	if c, _ := login(codes[2]); c != 401 {
		t.Fatalf("replaced code = %d", c)
	}
	if c, _ := login(fresh[0]); c != 200 {
		t.Fatalf("new code = %d", c)
	}
	// Someone with no second factor has nothing to recover.
	admin.ok("POST", "/api/me/recovery-codes", nil, 400)

	// An admin's reset for a stolen account ends them.
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", id), map[string]any{"password": "set-by-the-admin"}, 200)
	if n, _ := srvOf(e).recoveryLeft(t.Context(), id); n != 0 {
		t.Fatalf("%d codes after an admin's reset", n)
	}
}

// Wrong recovery codes count like wrong passwords.
func TestRecoveryCodesAreLimited(t *testing.T) {
	e := newEnvWith(t, require2FA("all"))
	_, _, tok := invited(t, e, "ana")
	codes := e.client().activate(tok, "anas-own-password")
	thief := e.client()
	last := 0
	for range 6 {
		last, _ = thief.do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-own-password", "code": newSetupCode()})
	}
	if last != 429 {
		t.Fatalf("after six wrong codes = %d", last)
	}
	if c, _ := thief.do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-own-password", "code": codes[0]}); c != 429 {
		t.Fatalf("a right one then = %d", c)
	}
}

func TestAdminSeesWhoHasNoSecondFactor(t *testing.T) {
	e := newEnvWith(t, require2FA("outside"))
	admin, id, tok := invited(t, e, "ana")
	without := func() string {
		var out struct {
			Mode    string
			Without []struct{ Username string }
		}
		json.Unmarshal(admin.ok("GET", "/api/admin/two-factor", nil, 200), &out)
		names := []string{out.Mode}
		for _, p := range out.Without {
			names = append(names, p.Username)
		}
		return strings.Join(names, " ")
	}
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "rui", "password": "another-long-pw"}, 200)
	if got := without(); got != "outside paulo rui" { // ana is only invited
		t.Fatal(got)
	}
	ana := e.client()
	ana.activate(tok, "anas-own-password")
	if got := without(); got != "outside paulo rui" {
		t.Fatal(got)
	}
	ana.ok("GET", "/api/admin/two-factor", nil, 403)
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", id), map[string]any{"resetTotp": true}, 200)
	if got := without(); got != "outside ana paulo rui" {
		t.Fatal(got)
	}
	srvOf(e).DB.Exec(`INSERT INTO passkeys(id, user_id, name, data, created_at) VALUES (?,?,?,?,?)`, []byte("key"), id, "phone", "{}", 1)
	if got := without(); got != "outside paulo rui" {
		t.Fatal(got)
	}
	// The link for an account already in use gets them in.
	tok = newUserLink(t, admin, userID(t, e, "rui"), "enroll")
	e.client().activate(tok, "ruis-own-password")
	if got := without(); got != "outside paulo" {
		t.Fatal(got)
	}
}

func TestActivationLinkLife(t *testing.T) {
	e := newEnv(t)
	admin, id, tok := invited(t, e, "ana")
	left := func() time.Duration {
		var exp int64
		srvOf(e).DB.QueryRow(`SELECT expires_at FROM account_links WHERE user_id = ?`, id).Scan(&exp)
		return time.Until(time.Unix(exp, 0)).Round(time.Minute)
	}
	if left() != 48*time.Hour {
		t.Fatalf("an invite lasts %s", left())
	}
	e.client().activate(tok, "anas-own-password")
	newUserLink(t, admin, id, "enroll")
	if left() != 48*time.Hour {
		t.Fatalf("an enroll link lasts %s", left())
	}
}

// ---- passkeys ----

// softKey is a passkey in software, enough to add one and log in with it.
type softKey struct {
	key    *ecdsa.PrivateKey
	id     []byte
	handle string
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func cborBytes(b []byte) []byte {
	if len(b) < 256 {
		return append([]byte{0x58, byte(len(b))}, b...)
	}
	return append([]byte{0x59, byte(len(b) >> 8), byte(len(b))}, b...)
}

func authData(rpID string, flags byte, more []byte) []byte {
	h := sha256.Sum256([]byte(rpID))
	return append(binary.BigEndian.AppendUint32(append(h[:], flags), 0), more...)
}

func (k *softKey) make(t *testing.T, options json.RawMessage, origin string) map[string]any {
	t.Helper()
	var o struct {
		PublicKey struct {
			Challenge string
			RP        struct{ ID string }
			User      struct{ ID string }
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &o); err != nil || o.PublicKey.Challenge == "" {
		t.Fatalf("options: %v %s", err, options)
	}
	k.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	k.id = make([]byte, 32)
	rand.Read(k.id)
	k.handle = o.PublicKey.User.ID
	pub, _ := k.key.PublicKey.ECDH()
	xy := pub.Bytes()[1:]
	// COSE: {1: 2 (EC2), 3: -7 (ES256), -1: 1 (P-256), -2: x, -3: y}
	cose := append([]byte{0xa5, 1, 2, 3, 0x26, 0x20, 1, 0x21}, cborBytes(xy[:32])...)
	cose = append(append(cose, 0x22), cborBytes(xy[32:])...)
	cred := append(make([]byte, 16), 0, byte(len(k.id)))
	cred = append(append(cred, k.id...), cose...)
	ad := authData(o.PublicKey.RP.ID, 0x45, cred) // present, verified, with a credential
	att := append([]byte{0xa3, 0x63}, "fmt"...)
	att = append(append(att, 0x64), "none"...)
	att = append(append(append(att, 0x67), "attStmt"...), 0xa0)
	att = append(append(append(att, 0x68), "authData"...), cborBytes(ad)...)
	client, _ := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": o.PublicKey.Challenge, "origin": origin})
	return map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64(client), "attestationObject": b64(att)}}
}

func (k *softKey) use(t *testing.T, options json.RawMessage, origin string) map[string]any {
	t.Helper()
	var o struct {
		PublicKey struct{ Challenge, RPID string } `json:"publicKey"`
	}
	json.Unmarshal(options, &o)
	ad := authData(o.PublicKey.RPID, 0x05, nil)
	client, _ := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": o.PublicKey.Challenge, "origin": origin})
	ch := sha256.Sum256(client)
	sum := sha256.Sum256(append(bytes.Clone(ad), ch[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64(client), "authenticatorData": b64(ad), "signature": b64(sig), "userHandle": k.handle}}
}

// at is a browser that reaches Browsy by a name.
type at struct {
	t    *testing.T
	base string
	host string
	c    *http.Client
}

func (e *env) at(host string) *at {
	jar, _ := cookiejar.New(nil)
	return &at{e.t, e.ts.URL, host, &http.Client{Jar: jar}}
}

func (a *at) post(path string, body any, want int) []byte {
	a.t.Helper()
	j, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", a.base+path, bytes.NewReader(j))
	req.Host = a.host
	req.Header.Set("X-Browsy", "1")
	res, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		a.t.Fatalf("%s = %d %s, want %d", path, res.StatusCode, out, want)
	}
	return out
}

func TestActivationWithPasskey(t *testing.T) {
	e := newEnvWith(t, require2FA("all"))
	admin, id, tok := invited(t, e, "ana")
	const host, origin = "browsy.test", "http://browsy.test"
	type begun struct {
		ID      string
		Options json.RawMessage
	}
	ana, other := e.at(host), e.at(host)
	for _, a := range []*at{ana, other} {
		var st activationView
		json.Unmarshal(a.post("/api/activate/start", map[string]string{"token": tok}, 200), &st)
		if !st.PasskeyHere {
			t.Fatal("no passkey at the address of the link")
		}
	}
	ana.post("/api/activate/password", map[string]string{"password": "anas-own-password"}, 200)
	var b begun
	json.Unmarshal(ana.post("/api/activate/passkey/begin", nil, 200), &b)
	// What one activation began isn't for another, nor for the next try.
	k := &softKey{}
	other.post("/api/activate/passkey/finish", map[string]any{"id": b.ID, "credential": k.make(t, b.Options, origin)}, 400)
	ana.post("/api/activate/passkey/finish", map[string]any{"id": b.ID, "credential": k.make(t, b.Options, origin)}, 400)
	// Made for another site: refused.
	json.Unmarshal(ana.post("/api/activate/passkey/begin", nil, 200), &b)
	ana.post("/api/activate/passkey/finish", map[string]any{"id": b.ID, "credential": k.make(t, b.Options, "https://evil.test")}, 400)
	ana.post("/api/activate/codes", nil, 400)

	json.Unmarshal(ana.post("/api/activate/passkey/begin", nil, 200), &b)
	ana.post("/api/activate/passkey/finish", map[string]any{"id": b.ID, "name": "phone", "credential": k.make(t, b.Options, origin)}, 200)
	var n int
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM passkeys`).Scan(&n)
	if n != 0 {
		t.Fatal("the passkey was kept before the end")
	}
	ana.post("/api/activate/codes", nil, 200)
	ana.post("/api/activate/finish", nil, 200)

	// It logs in.
	again := e.at(host)
	json.Unmarshal(again.post("/api/auth/passkey/begin", nil, 200), &b)
	again.post("/api/auth/passkey/finish", map[string]any{"id": b.ID, "credential": k.use(t, b.Options, origin)}, 200)

	// And no more once the phone is lost.
	enroll := newUserLink(t, admin, id, "enroll")
	e.client().activate(enroll, "anas-new-password")
	json.Unmarshal(again.post("/api/auth/passkey/begin", nil, 200), &b)
	again.post("/api/auth/passkey/finish", map[string]any{"id": b.ID, "credential": k.use(t, b.Options, origin)}, 401)
}

// With BROWSY_BASE_URL at another address than the link's, a passkey made
// there wouldn't log in.
func TestActivationOffersPasskeysWhereTheyWork(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) {
		c.Require2FA, c.BaseURL, c.ShareURL = "outside", "http://home.test", "http://public.test"
	})
	_, _, tok := invited(t, e, "ana")
	for host, want := range map[string]bool{"home.test": true, "HOME.test": true, "public.test": false, "192.168.1.10:8080": false, "home.test:8443": false} {
		a := e.at(host)
		var st activationView
		json.Unmarshal(a.post("/api/activate/start", map[string]string{"token": tok}, 200), &st)
		if st.PasskeyHere != want {
			t.Errorf("%s: passkey offered = %v", host, st.PasskeyHere)
		}
		code := 200
		if !want {
			code = 400
		}
		a.post("/api/activate/passkey/begin", nil, code)
	}
}
