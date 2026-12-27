package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// The notice that Browsy is not a backup: accepted in setup or later, kept
// for each person, and in the activity log once for an admin.
func TestBackupNotice(t *testing.T) {
	seen := func(c *client) bool {
		t.Helper()
		var me struct{ BackupNotice *bool }
		if err := json.Unmarshal(c.ok("GET", "/api/me", nil, 200), &me); err != nil || me.BackupNotice == nil {
			t.Fatalf("me doesn't say it: %v", err)
		}
		return *me.BackupNotice
	}
	logged := func(c *client) int {
		return strings.Count(string(c.ok("GET", "/api/admin/audit", nil, 200)), `"action":"backup_notice"`)
	}

	// Set up without it, as before (a script, or an update): asked later.
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]any{"username": "paulo", "password": "a-long-password"}, 200)
	if seen(admin) || logged(admin) != 0 {
		t.Fatal("accepted without being asked")
	}
	admin.ok("POST", "/api/me/backup-notice", nil, 200)
	admin.ok("POST", "/api/me/backup-notice", nil, 200)
	if !seen(admin) || logged(admin) != 1 {
		t.Fatalf("after accepting twice: seen %v, logged %d", seen(admin), logged(admin))
	}

	// Each person for themselves, and only admins in the log.
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-password", "role": "user"}, 200)
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	if seen(ana) {
		t.Fatal("someone else's answer counted for ana")
	}
	ana.ok("POST", "/api/me/backup-notice", nil, 200)
	if !seen(ana) || logged(admin) != 1 {
		t.Fatal("ana's answer")
	}
	e.client().ok("POST", "/api/me/backup-notice", nil, 401)

	// Ticked in setup.
	e = newEnv(t)
	first := e.client()
	first.ok("POST", "/api/setup", map[string]any{"username": "paulo", "password": "a-long-password", "backupNotice": true}, 200)
	if !seen(first) || logged(first) != 1 {
		t.Fatal("the tick in setup was not kept")
	}
}
