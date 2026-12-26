package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The file list shows each folder's total from the index, except where the
// person may not open something inside it.
func TestFolderSizesInList(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	for _, d := range []string{"family/finance", "family/photos/2026", "work", "empty"} {
		os.MkdirAll(filepath.Join(media, d), 0o755)
	}
	os.WriteFile(filepath.Join(media, "family", "finance", "tax.pdf"), make([]byte, 400), 0o644)
	os.WriteFile(filepath.Join(media, "family", "photos", "2026", "a.jpg"), make([]byte, 100), 0o644)
	os.WriteFile(filepath.Join(media, "family", "photos", "b.jpg"), make([]byte, 20), 0o644)
	os.WriteFile(filepath.Join(media, "work", "notes.txt"), make([]byte, 3), 0o644)

	type item struct {
		Name  string
		IsDir bool
		Size  int64
		Files int64
		Sized bool
	}
	list := func(c *client, dir string) (map[string]item, bool) {
		var l struct {
			Entries      []item
			SizesPending bool
		}
		json.Unmarshal(c.ok("GET", "/api/fs/list?"+q("media", dir), nil, 200), &l)
		m := map[string]item{}
		for _, it := range l.Entries {
			m[it.Name] = it
		}
		return m, l.SizesPending
	}

	// Before the first scan has finished: no sizes, and nothing to wait for.
	if m, pending := list(admin, ""); m["family"].Sized || pending {
		t.Fatalf("sized before the scan: %+v %v", m["family"], pending)
	}

	if err := srvOf(e).Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	m, _ := list(admin, "")
	if f := m["family"]; !f.Sized || f.Size != 520 || f.Files != 3 {
		t.Fatalf("family: %+v", f)
	}
	if w := m["work"]; !w.Sized || w.Size != 3 || w.Files != 1 {
		t.Fatalf("work: %+v", w)
	}
	if x := m["empty"]; !x.Sized || x.Size != 0 {
		t.Fatalf("empty: %+v", x)
	}
	m, _ = list(admin, "family")
	if p := m["photos"]; !p.Sized || p.Size != 120 || p.Files != 2 {
		t.Fatalf("photos: %+v", p)
	}

	// Someone who can't open family/finance sees no total for family (it
	// would tell how much is in there), but does for what they can open whole.
	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password", "role": "user"}, 200), &kid)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "", "access": "read"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "family/finance", "access": "none"}, 200)
	k := e.client()
	k.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)
	m, _ = list(k, "")
	if f := m["family"]; f.Sized || f.Size != 0 {
		t.Fatalf("kid sees family's total: %+v", f)
	}
	if w := m["work"]; !w.Sized || w.Size != 3 {
		t.Fatalf("kid work: %+v", w)
	}
	m, _ = list(k, "family")
	if p := m["photos"]; !p.Sized || p.Size != 120 {
		t.Fatalf("kid photos: %+v", p)
	}
	if _, ok := m["finance"]; ok {
		t.Fatal("kid sees finance")
	}
}
