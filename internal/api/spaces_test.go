package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
)

func spacesSetup(t *testing.T) *secEnv {
	t.Helper()
	e := newEnvWith(t, func(c *config.Config) { c.SpacesDisk = "spaces" })
	os.MkdirAll(filepath.Join(e.disks, "spaces"), 0o755)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password"}, 200), &kid)
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)
	return &secEnv{e, admin, c, kid.ID, filepath.Join(e.disks, "media")}
}

func diskNames(t *testing.T, c *client) map[string]string {
	t.Helper()
	var list []struct{ Name, Type string }
	json.Unmarshal(c.ok("GET", "/api/disks", nil, 200), &list)
	out := map[string]string{}
	for _, d := range list {
		out[d.Name] = d.Type
	}
	return out
}

func TestSpaces(t *testing.T) {
	v := spacesSetup(t)
	v.admin.ok("POST", "/api/admin/spaces", map[string]string{"name": "Family"}, 201)
	got := diskNames(t, v.admin)
	if got["Family"] != "space" {
		t.Fatalf("space not listed as one: %v", got)
	}
	if _, ok := got["spaces"]; ok {
		t.Fatalf("the spaces folder itself is listed: %v", got)
	}
	// It works like a disk: folders, files, access.
	v.admin.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "Family", "dir": "", "name": "Photos"}, 200)
	if _, err := os.Stat(filepath.Join(v.e.disks, "spaces/Family/Photos")); err != nil {
		t.Fatal(err)
	}
	if _, ok := diskNames(t, v.kid)["Family"]; ok {
		t.Fatal("kid sees a space nobody gave them")
	}
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "Family", "path": "", "access": "read"}, 200)
	v.kid.ok("GET", "/api/fs/list?"+q("Family", ""), nil, 200)

	// Names a disk, another space or Browsy uses are refused, in any case.
	for _, n := range []string{"media", "MEDIA", "family", "spaces", ".hidden", "a/b", " x"} {
		if code, _ := v.admin.do("POST", "/api/admin/spaces", map[string]string{"name": n}); code != 400 {
			t.Errorf("space %q = %d", n, code)
		}
	}
	// The spaces folder can't be opened as a disk.
	if code, _ := v.admin.do("GET", "/api/fs/list?"+q("spaces", ""), nil); code < 400 {
		t.Fatalf("spaces folder opened as a disk: %d", code)
	}
	// Only admins manage spaces.
	if code, _ := v.kid.do("POST", "/api/admin/spaces", map[string]string{"name": "Mine"}); code != 403 {
		t.Fatalf("kid made a space: %d", code)
	}

	// Renaming keeps its access.
	v.admin.ok("PATCH", "/api/admin/spaces/Family", map[string]string{"name": "Casa"}, 200)
	if _, ok := diskNames(t, v.kid)["Casa"]; !ok {
		t.Fatal("access lost on rename")
	}
	if code, _ := v.kid.do("GET", "/api/fs/list?"+q("Family", ""), nil); code < 400 {
		t.Fatal("old name still opens")
	}
	v.admin.ok("PATCH", "/api/admin/spaces/Casa", map[string]string{"name": "CASA"}, 200) // only the case
	if code, _ := v.admin.do("PATCH", "/api/admin/spaces/CASA", map[string]string{"name": "media"}); code != 400 {
		t.Fatalf("renamed over a disk: %d", code)
	}

	// Deleting keeps the files aside and forgets its access.
	v.admin.ok("DELETE", "/api/admin/spaces/CASA", nil, 200)
	if _, ok := diskNames(t, v.admin)["CASA"]; ok {
		t.Fatal("deleted space still listed")
	}
	kept, _ := filepath.Glob(filepath.Join(v.e.disks, "spaces/.browsy-deleted/CASA~*/Photos"))
	if len(kept) != 1 {
		t.Fatalf("deleted space not kept aside: %v", kept)
	}
	var n int
	srvOf(v.e).DB.QueryRow(`SELECT count(*) FROM grants WHERE disk = 'CASA'`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d grants left for a deleted space", n)
	}
	// A new space of the old name starts closed.
	v.admin.ok("POST", "/api/admin/spaces", map[string]string{"name": "CASA"}, 201)
	if _, ok := diskNames(t, v.kid)["CASA"]; ok {
		t.Fatal("new space inherited the deleted one's access")
	}
}

func TestSpacesOff(t *testing.T) {
	v := secSetup(t)
	out := string(v.admin.ok("GET", "/api/admin/spaces", nil, 200))
	if !strings.Contains(out, `"enabled":false`) {
		t.Fatal(out)
	}
	if code, _ := v.admin.do("POST", "/api/admin/spaces", map[string]string{"name": "X"}); code != 409 {
		t.Fatalf("space made with spaces off: %d", code)
	}
}

func TestDiskForget(t *testing.T) {
	v := secSetup(t)
	os.Mkdir(filepath.Join(v.e.disks, "compare"), 0o755)
	writeFile(t, filepath.Join(v.e.disks, "backup", "x.txt"), []byte("x"))
	if code, _ := v.admin.do("DELETE", "/api/admin/disks/backup", nil); code != 409 {
		t.Fatalf("non-empty folder removed: %d", code)
	}
	if code, _ := v.kid.do("DELETE", "/api/admin/disks/compare", nil); code != 403 {
		t.Fatalf("kid removed a folder: %d", code)
	}
	v.admin.ok("DELETE", "/api/admin/disks/compare", nil, 200)
	if _, err := os.Stat(filepath.Join(v.e.disks, "compare")); err == nil {
		t.Fatal("folder still there")
	}
}
