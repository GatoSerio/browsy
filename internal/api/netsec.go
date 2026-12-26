package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
)

// ---- client address behind reverse proxies ----

var (
	loopbackNets = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	privateNets  = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"), netip.MustParsePrefix("fc00::/7"),
	}
	// Home network: loopback, private ranges, link-local and Tailscale's
	// 100.64.0.0/10 (CGNAT) and fd7a:115c:a1e0::/48 ranges.
	homeNets = append(append(append([]netip.Prefix{}, loopbackNets...), privateNets...),
		netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48"))
)

// proxyInfoHeaders: what Cloudflare and `tailscale serve` say about a visitor.
var proxyInfoHeaders = []string{"CF-IPCountry", "CF-Ray", "CF-Connecting-IP", "CF-Visitor", "Tailscale-User-Login", "Tailscale-User-Name", "Tailscale-Funnel-Request"}

// parseTrusted turns BROWSY_TRUSTED_PROXIES into a list of networks
// (default: loopback and private networks).
func parseTrusted(spec string) []netip.Prefix {
	if strings.TrimSpace(spec) == "" {
		spec = "loopback,private"
	}
	return parseNets("BROWSY_TRUSTED_PROXIES", spec)
}

// parseNets reads a list of CIDRs, addresses, "loopback", "private" or
// "none". An empty list is empty.
func parseNets(setting, spec string) []netip.Prefix {
	var out []netip.Prefix
	for _, f := range strings.Split(spec, ",") {
		f = strings.TrimSpace(f)
		switch strings.ToLower(f) {
		case "", "none":
		case "loopback":
			out = append(out, loopbackNets...)
		case "private":
			out = append(out, privateNets...)
		default:
			if p, err := netip.ParsePrefix(f); err == nil {
				out = append(out, p.Masked())
			} else if a, err := netip.ParseAddr(f); err == nil {
				out = append(out, netip.PrefixFrom(a, a.BitLen()))
			} else {
				slog.Warn(setting+": ignoring entry", "entry", f)
			}
		}
	}
	return out
}

func inNets(a netip.Addr, nets []netip.Prefix) bool {
	a = a.Unmap()
	for _, p := range nets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func parseIP(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	return a.Unmap(), err == nil
}

// realClient replaces the chi RealIP middleware, which believes forwarding
// headers from anyone. Forwarding headers are used only when the connection
// comes from a trusted proxy (BROWSY_TRUSTED_PROXIES); X-Forwarded-For is
// read right to left, skipping trusted hops, so a visitor can't prepend a
// fake address. Untrusted forwarding headers are removed, so later code
// (HTTPS detection) can't be fooled either.
//
// The client-IP header (BROWSY_CLIENT_IP_HEADER) is believed only from the
// peers in BROWSY_CLIENT_IP_HEADER_FROM (default: none, so setting the
// header alone does nothing).
//
// Who counts as home (fromHome): a direct connection, from a peer that is
// not a trusted proxy, by its own address. Behind a trusted proxy the real
// visitor is known only from headers, and a proxy that passes the visitor's
// header through (or sends none) would let anyone claim a home address. So
// a request through a proxy counts as home only when the proxy is listed in
// BROWSY_HOME_PROXIES (default: none) and its header names a home address.
// Everything else through a proxy, including no header or a header that
// can't be read, is outside.
func (s *Server) realClient(next http.Handler) http.Handler {
	trusted := parseTrusted(s.Cfg.TrustedProxies)
	homeProxies := parseNets("BROWSY_HOME_PROXIES", s.Cfg.HomeProxies)
	hdr := s.Cfg.ClientIPHeader
	hdrFrom := parseNets("BROWSY_CLIENT_IP_HEADER_FROM", s.Cfg.ClientIPHeaderFrom)
	if hdr != "" && len(hdrFrom) == 0 {
		slog.Warn("BROWSY_CLIENT_IP_HEADER is ignored until BROWSY_CLIENT_IP_HEADER_FROM names the proxy that sets it", "header", hdr)
	}
	if hdr != "" && netsOverlap(hdrFrom, homeProxies) {
		// Other proxies there (Caddy, tailscale serve) pass the header
		// through as the visitor sent it, so anyone could pick the
		// address throttles and the activity log see.
		slog.Warn("BROWSY_CLIENT_IP_HEADER_FROM overlaps BROWSY_HOME_PROXIES: every proxy at that address can pass a made-up client address through; give cloudflared an address of its own", "header", hdr)
	}
	var lastLANWarn atomic.Int64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, ok := parseIP(r.RemoteAddr)
		if ok && inNets(peer, trusted) && lanBrowserAsProxy(peer, r, hdr, homeProxies, hdrFrom) {
			now := time.Now().Unix()
			if last := lastLANWarn.Load(); now-last > int64(lanWarnEvery/time.Second) && lastLANWarn.CompareAndSwap(last, now) {
				slog.Warn("a device on your network reaches Browsy directly but is treated as a proxy (BROWSY_TRUSTED_PROXIES): "+
					"it counts as outside, and could name any address it likes in X-Forwarded-For (throttles, activity log). "+
					"If Browsy is reached directly on your network, set BROWSY_TRUSTED_PROXIES=none (or list only your proxy's address)", "peer", peer.String())
			}
		}
		if !ok || !inNets(peer, trusted) {
			r.Header.Del("X-Forwarded-For")
			r.Header.Del("X-Forwarded-Proto")
			r.Header.Del("X-Real-IP")
			// Headers a tunnel or proxy adds about the visitor count only
			// when it sent the request (the network test shows them).
			for _, h := range proxyInfoHeaders {
				r.Header.Del(h)
			}
			if hdr != "" {
				r.Header.Del(hdr)
			}
			if ok {
				r.RemoteAddr = peer.String()
			}
			next.ServeHTTP(w, r)
			return
		}
		client := peer
		found := false
		viaHdr := false // the address is the one BROWSY_CLIENT_IP_HEADER names
		if hdr != "" {
			if !inNets(peer, hdrFrom) {
				r.Header.Del(hdr)
			} else if a, ok := parseIP(r.Header.Get(hdr)); ok {
				client, found, viaHdr = a, true, true
			}
		}
		if !found {
			var hops []string
			for _, v := range r.Header.Values("X-Forwarded-For") {
				hops = append(hops, strings.Split(v, ",")...)
			}
			for i := len(hops) - 1; i >= 0; i-- {
				a, ok := parseIP(hops[i])
				if !ok {
					break // garbage: stop at the last address we can vouch for
				}
				client, found = a, true
				if !inNets(a, trusted) {
					break
				}
			}
		}
		if !found {
			if a, ok := parseIP(r.Header.Get("X-Real-IP")); ok {
				client, found = a, true
			}
		}
		r.RemoteAddr = client.String()
		// Only a home proxy's headers may vouch for a home address. It
		// writes them itself, so the address it names counts even when it
		// is a private or Tailscale IPv6 one (which looks like another
		// trusted hop).
		// Tailscale Funnel comes through the same `tailscale serve` as the
		// tailnet: its visitors are on the internet whatever it forwards.
		// BROWSY_CLIENT_IP_HEADER is for telling internet visitors apart
		// (a tunnel's): an address it names never counts as home, since
		// another proxy at the same address may pass it through unchecked.
		home := found && !viaHdr && inNets(peer, homeProxies) && inNets(client, homeNets) &&
			r.Header.Get("Tailscale-Funnel-Request") == ""
		r = r.WithContext(context.WithValue(r.Context(), homeKey{}, home))
		next.ServeHTTP(w, r)
	})
}

// lanWarnEvery is how often the "device treated as a proxy" warning may repeat.
const lanWarnEvery = 6 * time.Hour

// dockerNets are where Docker's own networks usually are (its default
// address pools start there): a proxy in another container, or the
// gateway a published port forwards from.
var dockerNets = []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")}

// lanBrowserAsProxy reports a request that looks like a browser on the LAN
// reaching Browsy directly, although the peer is a trusted proxy: a
// private IPv4 address outside Docker's usual networks and the proxies
// named in BROWSY_HOME_PROXIES / BROWSY_CLIENT_IP_HEADER_FROM, sending no
// forwarding header at all (proxies always send one).
func lanBrowserAsProxy(peer netip.Addr, r *http.Request, hdr string, named ...[]netip.Prefix) bool {
	if !peer.Is4() || inNets(peer, loopbackNets) || !inNets(peer, privateNets) || inNets(peer, dockerNets) {
		return false
	}
	for _, n := range named {
		if inNets(peer, n) {
			return false
		}
	}
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("X-Forwarded-Proto") != "" {
		return false
	}
	return hdr == "" || r.Header.Get(hdr) == ""
}

// netsOverlap reports whether any network in a overlaps one in b.
func netsOverlap(a, b []netip.Prefix) bool {
	for _, x := range a {
		for _, y := range b {
			if x.Overlaps(y) {
				return true
			}
		}
	}
	return false
}

// homeKey holds whether a request that came through a trusted proxy counts
// as home (see realClient).
type homeKey struct{}

// fromHome reports whether the request comes from the home network or the
// tailnet (as opposed to the public internet).
func fromHome(r *http.Request) bool {
	if home, ok := r.Context().Value(homeKey{}).(bool); ok {
		return home
	}
	a, ok := parseIP(r.RemoteAddr)
	return ok && inNets(a, homeNets)
}

// slotKey is the client's network for caps on pending logins anyone may
// start (app logins, passkey ceremonies): an IPv4 /24 or an IPv6 /48. One
// visitor easily holds many addresses in one /24, so counting single IPv4
// addresses let a few dozen of them take every slot.
func slotKey(r *http.Request) string {
	a, ok := parseIP(clientIP(r))
	if !ok {
		return clientIP(r)
	}
	bits := 48
	if a.Is4() {
		bits = 24
	}
	p, _ := a.Prefix(bits)
	return p.String()
}

// wideKey groups slotKeys into wider networks for choosing which pending
// login makes room: an IPv4 /16 or an IPv6 /40. Someone with many /24s or
// /48s usually holds them inside one such network, so their logins are
// counted together and pushed out first.
func wideKey(r *http.Request) string {
	a, ok := parseIP(clientIP(r))
	if !ok {
		return clientIP(r)
	}
	bits := 40
	if a.Is4() {
		bits = 16
	}
	p, _ := a.Prefix(bits)
	return p.String()
}

// slotGrace is how long a new pending login can't be pushed out by anyone
// else's: long enough to open the approval page (app logins) or touch the
// security key (passkeys).
const slotGrace = 2 * time.Minute

// slotEntry is a pending login that may make room for a new one.
type slotEntry struct {
	id      string
	key     string // slotKey of whoever started it
	wide    string // wideKey of whoever started it
	created time.Time
}

// pickEvictee chooses which pending login makes room for one from the
// network wide, when all slots are taken: the oldest of the wide network
// holding the most (the newcomer's own first among equals), so one
// person's many addresses push out their own first. One younger than
// slotGrace is pushed out only by someone from its own network, or whose
// network holds at least two fewer (so the swap leaves no network with
// less than the newcomer's): a burst from elsewhere can't push out a login
// someone just started, and many networks with one login each can only
// push out others' logins past their grace, one new network each time.
// "" means none may go: answer 429.
func pickEvictee(entries []slotEntry, key, wide string, now time.Time) string {
	held := map[string]int{}
	for _, e := range entries {
		held[e.wide]++
	}
	var best *slotEntry
	for i := range entries {
		e := &entries[i]
		// In its grace a login goes only for one from its own /24 or /48,
		// or from its wider network when that holds several (it is
		// replacing its own), or when its network holds far more than the
		// newcomer's. A lone login in a /16 isn't pushed out by one request
		// from elsewhere in it (a carrier's or campus's range).
		if now.Sub(e.created) < slotGrace && e.key != key &&
			!(e.wide == wide && held[wide] >= 2) && held[e.wide] < held[wide]+2 {
			continue
		}
		switch {
		case best == nil, held[e.wide] > held[best.wide]:
			best = e
		case held[e.wide] < held[best.wide]:
		case (e.wide == wide) != (best.wide == wide):
			if e.wide == wide {
				best = e
			}
		case e.created.Before(best.created):
			best = e
		}
	}
	if best == nil {
		return ""
	}
	return best.id
}

// Starting a pending login is limited per slotKey: maxStartsPerMinute a
// minute; and per wideKey: maxWideStarts in wideStartWindow, so networks
// can't keep restarting their logins to keep them in their grace forever
// (which would refuse everyone else). Twenty minutes is several grace periods.
const (
	maxStartsPerMinute = 10
	maxWideStarts      = 15
	wideStartWindow    = 20 * time.Minute
)

func newStartLimit() *auth.Throttle { return auth.NewThrottle(maxStartsPerMinute, time.Minute) }

func newWideStartLimit() *auth.Throttle { return auth.NewThrottle(maxWideStarts, wideStartWindow) }

// allowStart counts a start for key, or reports false when key started too
// many in the last minute.
func allowStart(t *auth.Throttle, key string) bool {
	done, ok := t.Begin(key)
	if ok {
		done(true)
	}
	return ok
}

func requestIsHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// secureCookie: login cookies are HTTPS-only when the request came over
// HTTPS (TLS, or a trusted proxy's X-Forwarded-Proto), or is for the host
// of an https public address (a proxy may not say so). Plain http to any
// other host (http://192.168.1.10:8080 at home) gets a cookie the browser
// will keep: a Secure one would be dropped and the login would silently
// fail.
func (s *Server) secureCookie(r *http.Request) bool {
	if requestIsHTTPS(r) {
		return true
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	for _, pub := range []string{s.Cfg.BaseURL, s.Cfg.ShareURL} {
		if u, err := url.Parse(pub); err == nil && strings.EqualFold(u.Scheme, "https") &&
			u.Hostname() != "" && strings.EqualFold(u.Hostname(), host) {
			return true
		}
	}
	return false
}

// need2FA reports whether a login from this request must use a second
// factor (an authenticator code or a passkey).
func (s *Server) need2FA(r *http.Request) bool {
	switch Require2FAMode(s.Cfg.Require2FA) {
	case "all":
		return true
	case "outside":
		return !fromHome(r)
	}
	return false
}

// Require2FAMode reads BROWSY_REQUIRE_2FA: "all", "outside" or "off".
func Require2FAMode(v string) string {
	switch v {
	case "all", "always", "on", "true":
		return "all"
	case "outside", "external", "public":
		return "outside"
	}
	return "off"
}

// ---- security headers ----

// appCSP is the Content-Security-Policy of the web app. Inline styles are
// allowed (React and Tailwind set style attributes); scripts only from self.
const appCSP = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; " +
	"worker-src 'self' blob:; frame-src 'self' blob:; object-src 'none'; base-uri 'self'; " +
	"form-action 'self'; frame-ancestors 'self'; manifest-src 'self'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(self), payment=()")
		if requestIsHTTPS(r) {
			// No includeSubDomains: the host may be a shared domain like ts.net.
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		// Handlers that serve files set their own, stricter policy.
		h.Set("Content-Security-Policy", appCSP)
		next.ServeHTTP(w, r)
	})
}

// ---- known devices ----

// A browser that has logged in to an account gets a signed "known device"
// cookie. When an account is under attack (many failed logins from many
// addresses), logins are refused except from known devices, so an attacker
// can slow down guessing without locking the owner out.

const knownCookie = "browsy_known"

// The password hash is part of it: changing or resetting the password
// forgets every known device.
func (s *Server) knownMAC(userID int64, pwHash string) string {
	m := hmac.New(sha256.New, s.shareSecret())
	fmt.Fprintf(m, "known-device|%d|%s", userID, pwHash)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

func (s *Server) isKnownDevice(r *http.Request, userID int64, pwHash string) bool {
	want := s.knownMAC(userID, pwHash)
	for _, c := range r.Cookies() {
		if c.Name != knownCookie {
			continue
		}
		for _, v := range strings.Split(c.Value, ".") {
			if id, mac, ok := strings.Cut(v, "~"); ok && id == strconv.FormatInt(userID, 10) && hmac.Equal([]byte(mac), []byte(want)) {
				return true
			}
		}
	}
	return false
}

// markKnownDevice adds the account to the browser's known-device cookie
// (several people may share a browser).
func (s *Server) markKnownDevice(w http.ResponseWriter, r *http.Request, userID int64, pwHash string) {
	if s.isKnownDevice(r, userID, pwHash) {
		return
	}
	var parts []string
	if c, err := r.Cookie(knownCookie); err == nil && c.Value != "" {
		parts = strings.Split(c.Value, ".")
		if len(parts) > 8 {
			parts = parts[len(parts)-8:]
		}
	}
	id := strconv.FormatInt(userID, 10)
	kept := parts[:0]
	for _, p := range parts {
		if !strings.HasPrefix(p, id+"~") { // drop this account's old entry
			kept = append(kept, p)
		}
	}
	parts = append(kept, id+"~"+s.knownMAC(userID, pwHash))
	http.SetCookie(w, &http.Cookie{
		Name: knownCookie, Value: strings.Join(parts, "."), Path: "/api/auth/",
		Expires: time.Now().Add(400 * 24 * time.Hour), HttpOnly: true,
		Secure: s.secureCookie(r), SameSite: http.SameSiteStrictMode,
	})
}
