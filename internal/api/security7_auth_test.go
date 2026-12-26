package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
)

// With BROWSY_CLIENT_IP_HEADER_FROM and BROWSY_HOME_PROXIES on one address
// (the Docker gateway shared by cloudflared, Caddy and tailscale serve), a
// visitor through Caddy could send CF-Connecting-IP with a home address and
// skip two-step login. That header never makes anyone home now.
func TestSec7ClientIPHeaderNeverHome(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) {
		c.Require2FA = "outside"
		c.ClientIPHeader = "CF-Connecting-IP"
		c.ClientIPHeaderFrom = "127.0.0.1"
		c.HomeProxies = "127.0.0.1"
	})
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	for _, h := range [][]string{
		{"X-Forwarded-For", "203.0.113.9"},
		{"X-Forwarded-For", "203.0.113.9", "CF-Connecting-IP", "192.168.1.20"},
		{"CF-Connecting-IP", "100.64.0.5"},
	} {
		if code, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, h...); code != 403 {
			t.Errorf("%v: password-only login %d", h, code)
		}
	}
	// A tailnet device through tailscale serve is still home.
	if code, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": "a-long-password"}, "X-Forwarded-For", "100.64.0.5"); code != 200 {
		t.Errorf("tailnet login %d", code)
	}
}

// One account opening app logins kept them all from being pushed out, so it
// could hold every slot from 40 networks. Only a few per person are kept.
func TestSec7ViewedFlowsCapped(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "mallory", "password": "another-long-pw"}, 200)
	mal := loginAs(e, "mallory")
	start := func(ip string) (int, string) {
		req, _ := http.NewRequest("POST", e.ts.URL+"/index.php/login/v2", nil)
		req.Header.Set("X-Forwarded-For", ip)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var st struct{ Login string }
		json.NewDecoder(res.Body).Decode(&st)
		return res.StatusCode, st.Login
	}
	for n := 0; n < 40; n++ {
		for k := 0; k < 5; k++ {
			code, login := start(fmt.Sprintf("198.18.%d.%d", n, k+1))
			if code != 200 {
				continue
			}
			u, _ := url.Parse(login)
			mal.ok("GET", "/api/client-login/"+u.Path[strings.LastIndex(u.Path, "/")+1:], nil, 200)
		}
	}
	if code, _ := start("203.0.113.10"); code != 200 {
		t.Fatalf("a new app login after one account opened 200: %d", code)
	}
}

// After setup the endpoint answers 409 before looking at the code, so
// guesses neither count nor tell anything.
func TestSec7SetupDoneFirst(t *testing.T) {
	e := newEnv(t)
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	for i := 0; i < 60; i++ {
		if code, _ := e.client().do("POST", "/api/setup", map[string]string{"username": "x", "password": "a-long-password", "code": "WRONG"}); code != 409 {
			t.Fatalf("try %d: %d", i, code)
		}
	}
}
