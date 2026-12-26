package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Deleting says where in the trash things went, so the app can offer "Undo".
func TestDeleteCanBeUndone(t *testing.T) {
	e, admin, _ := ncEnv(t)
	dir := filepath.Join(e.disks, "media", "undo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.txt", "b.txt"} {
		os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644)
	}
	var r struct {
		TrashIDs []string `json:"trashIds"`
	}
	json.Unmarshal(admin.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "undo", "names": []string{"a.txt", "b.txt"}}, 200), &r)
	if len(r.TrashIDs) != 2 {
		t.Fatalf("trashIds: %v", r.TrashIDs)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); err == nil {
		t.Fatal("a.txt was not moved to the trash")
	}
	admin.ok("POST", "/api/trash/restore", map[string]any{"ids": r.TrashIDs}, 200)
	for _, n := range []string{"a.txt", "b.txt"} {
		if b, err := os.ReadFile(filepath.Join(dir, n)); err != nil || string(b) != n {
			t.Fatalf("%s after undo: %q %v", n, b, err)
		}
	}
}

// A database that doesn't answer is not a logout: the app shows the login
// page on a 401.
func TestDatabaseTroubleIsNotALogout(t *testing.T) {
	e, _, _ := ncEnv(t)
	srvOf(e).DB.Close()
	h := srvOf(e).requireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("let in") }))
	req := httptest.NewRequest("GET", "/api/auth/me", nil)
	req.AddCookie(&http.Cookie{Name: "browsy_session", Value: "x"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d %s, want 503", w.Code, w.Body)
	}
}

// Old trash is deleted by itself only once an admin asks for it, only when it
// is old enough, and never while its disk is away.
func TestTrashExpires(t *testing.T) {
	e, admin, _ := ncEnv(t)
	s := srvOf(e)
	trash := func(disk, name string, days int) string {
		t.Helper()
		os.WriteFile(filepath.Join(e.disks, disk, name), []byte("x"), 0o644)
		var r struct {
			TrashIDs []string `json:"trashIds"`
		}
		json.Unmarshal(admin.ok("POST", "/api/fs/delete", map[string]any{"disk": disk, "dir": "", "names": []string{name}}, 200), &r)
		if _, err := s.DB.Exec(`UPDATE trash SET deleted_at = datetime('now', ?) WHERE id = ?`, fmt.Sprintf("-%d days", days), r.TrashIDs[0]); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(e.disks, disk, ".browsy-trash", r.TrashIDs[0], name)
	}
	there := func(p string) bool { _, err := os.Stat(p); return err == nil }
	old, recent, away := trash("media", "old.txt", 31), trash("media", "recent.txt", 29), trash("backup", "away.txt", 31)

	s.ExpireTrash(t.Context())
	if !there(old) {
		t.Fatal("deleted without being turned on")
	}
	for _, bad := range []any{map[string]any{}, map[string]any{"keepDays": -1}} {
		admin.ok("PUT", "/api/admin/trash", bad, 400)
	}
	admin.ok("PUT", "/api/admin/trash", map[string]any{"keepDays": 30}, 200)

	disk, parked := filepath.Join(e.disks, "backup"), filepath.Join(e.disks, "..", "parked")
	if err := os.Rename(disk, parked); err != nil {
		t.Fatal(err)
	}
	s.ExpireTrash(t.Context())
	if there(old) || !there(recent) {
		t.Fatalf("old still there: %v, recent still there: %v", there(old), there(recent))
	}
	os.Rename(parked, disk)
	if !there(away) {
		t.Fatal("lost the trash of a disk that was away")
	}
	s.ExpireTrash(t.Context())
	if there(away) {
		t.Fatal("not deleted once its disk was back")
	}
}

func TestSecTrashSettingsAdminOnly(t *testing.T) {
	e, admin, _ := ncEnv(t)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-password", "role": "user"}, 200)
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	ana.ok("PUT", "/api/admin/trash", map[string]any{"keepDays": 1}, 403)
	ana.ok("GET", "/api/trash/settings", nil, 200)
}
