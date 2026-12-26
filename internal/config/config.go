// Package config loads runtime settings from environment variables.
package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr      string // HTTP listen address
	DataDir   string // SQLite DB and caches; must live on the internal disk
	DisksRoot string // each subdirectory is one mounted disk

	// RequireMount refuses file operations on a disk folder that is not a
	// mount point, so an unplugged USB disk never makes Browsy write onto the
	// NUC's own system disk. Turn off only for development.
	RequireMount bool

	RescanEvery time.Duration // full index rescan interval (BROWSY_RESCAN_HOURS)
	HealthEvery time.Duration // SMART check interval (BROWSY_HEALTH_MINUTES, 0 turns checks off)
	BaseURL     string        // public URL, for links in alerts, shares and passkeys (BROWSY_BASE_URL)
	// ShareURL is the address put in share links (BROWSY_SHARE_URL, default
	// BaseURL), e.g. a Cloudflare Tunnel hostname while you yourself use
	// Browsy over Tailscale. Empty: links use the address the page is open on.
	ShareURL string
	// MounterSocket is browsy-mounter's socket (BROWSY_MOUNTER_SOCKET), for
	// mounting and unmounting disks from Browsy. Absent: those buttons are hidden.
	MounterSocket string
	// HomesDisk is the folder under the disks root that holds each user's
	// home folder (BROWSY_HOMES, e.g. "homes"); empty turns homes off.
	HomesDisk string
	// SpacesDisk is the folder under the disks root that holds the spaces
	// (BROWSY_SPACES, e.g. "spaces"): each folder in it is shown at the top
	// level, and admins make, rename and delete them. Empty turns spaces off.
	SpacesDisk string

	ContentSearch bool // read text files, PDFs and Office files for content search (BROWSY_CONTENT_SEARCH)

	// TrustedProxies lists the reverse proxies (CIDRs, or "loopback",
	// "private", "none") whose X-Forwarded-For / X-Forwarded-Proto headers
	// are believed (BROWSY_TRUSTED_PROXIES). Anyone else's are ignored.
	TrustedProxies string
	// ClientIPHeader, if set, is a header carrying the visitor's address that
	// a trusted proxy always overwrites, e.g. CF-Connecting-IP (BROWSY_CLIENT_IP_HEADER).
	ClientIPHeader string
	// ClientIPHeaderFrom lists the peers (same format as TrustedProxies,
	// and they must be trusted proxies too) whose ClientIPHeader is
	// believed (BROWSY_CLIENT_IP_HEADER_FROM). Empty: nobody's, so the
	// header is never believed until this names the tunnel's address.
	ClientIPHeaderFrom string
	// HomeProxies lists the trusted proxies (same format as TrustedProxies)
	// whose forwarded visitor address may count as home, e.g. the address
	// `tailscale serve` connects from (BROWSY_HOME_PROXIES). Empty: nobody's,
	// so everyone who comes through a proxy counts as outside.
	HomeProxies string
	// SetupToken is a setup code chosen by the owner (BROWSY_SETUP_TOKEN),
	// asked for when making the first admin. Unset, or shorter than 16
	// characters, Browsy prints a random one while there are no accounts.
	SetupToken string
	// Require2FA: "off", "outside" (logins from public addresses need a
	// second factor) or "all" (BROWSY_REQUIRE_2FA).
	Require2FA string
	// Modules lists the optional parts to turn on, by ID (BROWSY_MODULES,
	// e.g. "books"; docs/modules.md). Empty: none.
	Modules []string
}

func Load() Config {
	c := Config{
		Addr:         env("BROWSY_ADDR", ":8080"),
		DataDir:      env("BROWSY_DATA", "./data"),
		DisksRoot:    env("BROWSY_DISKS_ROOT", "/mnt/disks"),
		RequireMount: !isFalse(env("BROWSY_REQUIRE_MOUNT", "true")),
		RescanEvery:  time.Duration(envInt("BROWSY_RESCAN_HOURS", 24)) * time.Hour,
		HealthEvery:  time.Duration(envIntZero("BROWSY_HEALTH_MINUTES", 60)) * time.Minute,
		BaseURL:      strings.TrimSuffix(env("BROWSY_BASE_URL", ""), "/"),

		ContentSearch: !isFalse(env("BROWSY_CONTENT_SEARCH", "true")),

		TrustedProxies:     env("BROWSY_TRUSTED_PROXIES", "loopback,private"),
		ClientIPHeader:     env("BROWSY_CLIENT_IP_HEADER", ""),
		ClientIPHeaderFrom: env("BROWSY_CLIENT_IP_HEADER_FROM", ""),
		HomeProxies:        env("BROWSY_HOME_PROXIES", ""),
		SetupToken:         strings.TrimSpace(env("BROWSY_SETUP_TOKEN", "")),
		Require2FA:         strings.ToLower(env("BROWSY_REQUIRE_2FA", "off")),
	}
	c.Modules = strings.FieldsFunc(strings.ToLower(env("BROWSY_MODULES", "")), func(r rune) bool { return r == ',' || r == ' ' })
	c.ShareURL = strings.TrimSuffix(env("BROWSY_SHARE_URL", c.BaseURL), "/")
	c.MounterSocket = env("BROWSY_MOUNTER_SOCKET", "/run/browsy-mounter/browsy-mounter.sock")
	c.HomesDisk = strings.Trim(env("BROWSY_HOMES", ""), "/")
	c.SpacesDisk = strings.Trim(env("BROWSY_SPACES", ""), "/")
	// Paths are compared with the absolute ones the file system gives back:
	// a relative folder (./disks) would make every folder look like the top.
	c.DataDir, c.DisksRoot = absPath(c.DataDir), absPath(c.DisksRoot)
	return c
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func (c Config) DBPath() string { return filepath.Join(c.DataDir, "browsy.db") }

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func isFalse(v string) bool {
	switch strings.ToLower(v) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(env(key, "")); err == nil && n > 0 {
		return n
	}
	return def
}

// envIntZero is envInt that also accepts 0.
func envIntZero(key string, def int) int {
	if n, err := strconv.Atoi(env(key, "")); err == nil && n >= 0 {
		return n
	}
	return def
}

func (c Config) ThumbDir() string { return filepath.Join(c.DataDir, "cache", "thumbs") }
