package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestSpeedTest(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	userWithAppPassword(t, e, admin, "kid", map[string]string{})
	kid := loginAs(e, "kid")

	// Info: the server's view of the connection.
	var info speedInfo
	json.Unmarshal(kid.ok("GET", "/api/speedtest/info", nil, 200), &info)
	if info.ClientIP != "127.0.0.1" || info.Route != "local" || info.Server["version"] != "test" || info.Server["hostname"] != "" {
		t.Fatalf("info: %+v", info)
	}
	json.Unmarshal(admin.ok("GET", "/api/speedtest/info", nil, 200), &info)
	if info.Server["hostname"] == "" {
		t.Fatal("admins see the server's name")
	}
	// Cloudflare's headers count when a trusted proxy (here, this machine) sent them.
	code, out := kid.do("GET", "/api/speedtest/info", nil, "CF-Ray", "8abc123-LIS", "CF-IPCountry", "PT", "X-Forwarded-For", "203.0.113.9")
	json.Unmarshal(out, &info)
	if code != 200 || info.Route != "cloudflare" || info.Cloudflare["colo"] != "LIS" || info.Cloudflare["country"] != "PT" || info.ClientIP != "203.0.113.9" {
		t.Fatalf("behind Cloudflare: %+v", info)
	}

	kid.ok("GET", "/api/speedtest/ping", nil, 204)
	// Download: exactly the bytes asked for, random (doesn't compress), never cached.
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/speedtest/down?bytes=1048576", nil)
	res, err := kid.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	body.ReadFrom(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || body.Len() != 1<<20 || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("down: %d %d %v", res.StatusCode, body.Len(), res.Header)
	}
	var z bytes.Buffer
	gw := gzip.NewWriter(&z)
	gw.Write(body.Bytes())
	gw.Close()
	if z.Len() < body.Len()*99/100 {
		t.Fatalf("test data compresses: %d → %d", body.Len(), z.Len())
	}
	// Upload.
	var up struct{ Bytes int64 }
	json.Unmarshal(kid.ok("POST", "/api/speedtest/up", bytes.Repeat([]byte("x"), 300000), 200), &up)
	if up.Bytes != 300000 {
		t.Fatalf("up: %+v", up)
	}
	// Speed tests don't count in the About page's traffic.
	if srvOf(e).traffic.sent.Load() > 1<<20 {
		t.Fatalf("speed test counted as traffic: %d", srvOf(e).traffic.sent.Load())
	}

	// Limits: the data budget runs out.
	srv := srvOf(e)
	uid := userID(t, e, "kid")
	end, _ := srv.speed.begin(uid)
	end(speedBudget)
	kid.ok("GET", "/api/speedtest/down?bytes=1000", nil, 429)

	// Saving: the server records the address and route itself.
	var saved struct{ ID int64 }
	json.Unmarshal(kid.ok("POST", "/api/speedtest/results", map[string]any{"label": "Office", "downMbps": 93.5, "upMbps": 20.1, "pingMs": 12, "jitterMs": 2,
		"location": "38.72, -9.14", "details": map[string]any{"effectiveType": "4g"}}, 200), &saved)
	kid.ok("POST", "/api/speedtest/results", map[string]any{"downMbps": -1}, 400)
	kid.ok("POST", "/api/speedtest/results", map[string]any{"downMbps": 1, "details": []int{1}}, 400)
	var list []speedResult
	json.Unmarshal(kid.ok("GET", "/api/speedtest/results", nil, 200), &list)
	if len(list) != 1 || list[0].Label != "Office" || list[0].Route != "local" || list[0].ClientIP != "127.0.0.1" || !strings.Contains(string(list[0].Details), "4g") {
		t.Fatalf("results: %+v", list)
	}
	// Kept: the last 50.
	for i := 0; i < 55; i++ {
		kid.ok("POST", "/api/speedtest/results", map[string]any{"downMbps": i}, 200)
	}
	json.Unmarshal(kid.ok("GET", "/api/speedtest/results", nil, 200), &list)
	if len(list) != speedKeep {
		t.Fatalf("kept %d", len(list))
	}
	// Admins see everyone's; people delete only their own.
	json.Unmarshal(admin.ok("GET", "/api/speedtest/results", nil, 200), &list)
	if len(list) != 0 {
		t.Fatal("admin's own list should be empty")
	}
	json.Unmarshal(admin.ok("GET", "/api/speedtest/results?all=1", nil, 200), &list)
	if len(list) != speedKeep || list[0].User != "kid" {
		t.Fatalf("all: %d", len(list))
	}
	admin.ok("POST", "/api/speedtest/results", map[string]any{"downMbps": 1}, 200)
	var mine []speedResult
	json.Unmarshal(admin.ok("GET", "/api/speedtest/results", nil, 200), &mine)
	kid.ok("DELETE", fmt.Sprintf("/api/speedtest/results/%d", mine[0].ID), nil, 404)
	kid.ok("DELETE", fmt.Sprintf("/api/speedtest/results/%d", list[0].ID), nil, 200)
	admin.ok("DELETE", fmt.Sprintf("/api/speedtest/results/%d", list[1].ID), nil, 200)
}
