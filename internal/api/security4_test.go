package api

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

// Regression tests for the account hardening of the security review.

// age makes every session of the server look older than it is.
func age(t *testing.T, e *env, created time.Duration, confirmed bool) {
	t.Helper()
	q := `UPDATE sessions SET created_at = ?, confirmed_at = NULL`
	if confirmed {
		q = `UPDATE sessions SET created_at = ?, confirmed_at = created_at`
	}
	if _, err := srvOf(e).DB.Exec(q, time.Now().Add(-created).UTC()); err != nil {
		t.Fatal(err)
	}
}

func TestSecAddingLoginsNeedsThePassword(t *testing.T) {
	e, admin, _ := ncEnv(t)
	age(t, e, time.Hour, false)
	code, out := admin.do("POST", "/api/me/app-passwords", map[string]string{"name": "laptop"})
	var res struct{ Reauth bool }
	json.Unmarshal(out, &res)
	if code != 403 || !res.Reauth {
		t.Fatalf("app password an hour after login = %d %s", code, out)
	}
	for _, p := range []string{"/api/me/passkeys/begin", "/api/me/totp/enable"} {
		if code, _ := admin.do("POST", p, map[string]string{}); code != 403 {
			t.Fatalf("%s = %d", p, code)
		}
	}
	admin.ok("POST", "/api/me/confirm", map[string]string{"password": "wrong-password"}, 400)
	admin.ok("POST", "/api/me/confirm", map[string]string{"password": "a-long-password"}, 200)
	admin.ok("POST", "/api/me/app-passwords", map[string]string{"name": "laptop"}, 201)
}

func TestSecPasswordChecksAreThrottled(t *testing.T) {
	_, admin, _ := ncEnv(t)
	codes := map[int]int{}
	for i := 0; i < 8; i++ {
		code, _ := admin.do("POST", "/api/me/confirm", map[string]string{"password": fmt.Sprint("guess-", i)})
		codes[code]++
	}
	if codes[400] > 5 || codes[429] == 0 {
		t.Fatalf("answers = %v", codes)
	}
}

func TestSecSessionsEndAndCanBeListed(t *testing.T) {
	e, admin, _ := ncEnv(t)
	other := e.client()
	other.ok("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var list []struct {
		ID      int64
		Current bool
	}
	json.Unmarshal(admin.ok("GET", "/api/me/sessions", nil, 200), &list)
	if len(list) < 2 {
		t.Fatalf("sessions = %+v", list)
	}
	for _, s := range list {
		if !s.Current {
			admin.ok("DELETE", fmt.Sprint("/api/me/sessions/", s.ID), nil, 200)
		}
	}
	if code, _ := other.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("logged-out browser = %d", code)
	}
	admin.ok("GET", "/api/me", nil, 200)
	// However much it is used, a login ends after 90 days.
	age(t, e, 91*24*time.Hour, true)
	if code, _ := admin.do("GET", "/api/me", nil); code != 401 {
		t.Fatalf("91-day-old session = %d", code)
	}
}

func TestSecTOTPCodesWorkOnce(t *testing.T) {
	e, admin, _ := ncEnv(t)
	var setup struct{ Secret string }
	json.Unmarshal(admin.ok("POST", "/api/me/totp/setup", nil, 200), &setup)
	code, _ := totp.GenerateCode(setup.Secret, time.Now())
	admin.ok("POST", "/api/me/totp/enable", map[string]string{"secret": setup.Secret, "code": code}, 200)
	// The same code again (seen over a shoulder, or in a phished page).
	c := e.client()
	if st, out := c.do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password", "code": code}); st != 401 {
		t.Fatalf("reused code = %d %s", st, out)
	}
}

func TestSecAdminResetEndsAppPasswords(t *testing.T) {
	v := secSetup(t)
	var ap struct{ Password string }
	json.Unmarshal(v.kid.ok("POST", "/api/me/app-passwords", map[string]string{"name": "phone"}, 201), &ap)
	if code, _ := davReq(t, v.e, "PROPFIND", "/remote.php/dav/files/kid/", "kid", ap.Password, "", "Depth", "0"); code != 207 {
		t.Fatalf("app password before reset = %d", code)
	}
	v.admin.ok("PATCH", fmt.Sprint("/api/admin/users/", v.kidID), map[string]any{"password": "a-brand-new-password"}, 200)
	if code, _ := davReq(t, v.e, "PROPFIND", "/remote.php/dav/files/kid/", "kid", ap.Password, "", "Depth", "0"); code != 401 {
		t.Fatalf("app password after reset = %d", code)
	}
}

func TestBrowserName(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36":            "Linux · Chrome",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 14.1; rv:133.0) Gecko/20100101 Firefox/133.0":                          "Mac · Firefox",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 Version/18.1 Mobile Safari/604.1": "iPhone · Safari",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/131.0 Safari/537.36 Edg/131.0":                               "Windows · Edge",
		"curl/8.0": "Unknown device",
	} {
		if got := browserName(ua); got != want {
			t.Errorf("%q: got %q, want %q", ua, got, want)
		}
	}
}
