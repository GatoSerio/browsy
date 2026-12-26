package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestPermsRules(t *testing.T) {
	p := &perms{grants: []grant{
		{disk: "media", path: "family", access: Write, group: true, from: "family"},
		{disk: "media", path: "family", access: Read, group: true, from: "guests"},
		{disk: "media", path: "family/finance", access: NoAccess},
		{disk: "media", path: "movies", access: Read, group: true, from: "family"},
		{disk: "media", path: "movies/kids", access: Write, group: true, from: "kids"},
		{disk: "media", path: "movies/kids", access: Read}, // own grant beats the group's
	}}
	cases := []struct {
		rel         string
		at, tree    Access
		traversable bool
	}{
		{"", NoAccess, NoAccess, true},
		{"other", NoAccess, NoAccess, false},
		{"family", Write, NoAccess, false},
		{"family/photos/x.jpg", Write, Write, false},
		{"family/finance", NoAccess, NoAccess, false},
		{"family/finance/tax.pdf", NoAccess, NoAccess, false},
		{"family/financeX", Write, Write, false},
		{"movies", Read, Read, false},
		{"movies/kids/a.mp4", Read, Read, false},
	}
	for _, c := range cases {
		if a := p.At("media", c.rel); a != c.at {
			t.Errorf("At(%q) = %v, want %v", c.rel, a, c.at)
		}
		if a := p.Tree("media", c.rel); a != c.tree {
			t.Errorf("Tree(%q) = %v, want %v", c.rel, a, c.tree)
		}
		if b := p.Traversable("media", c.rel); b != c.traversable {
			t.Errorf("Traversable(%q) = %v", c.rel, b)
		}
	}
	if _, by := p.decide("media", "family/x"); by == nil || by.from != "family" {
		t.Errorf("decided by %+v, want group family", by)
	}
	if p.Visible("backup") || !p.Visible("media") {
		t.Error("visibility")
	}
	allow, deny := p.Scope("media")
	sort.Strings(allow)
	if !reflect.DeepEqual(allow, []string{"family", "movies"}) || !reflect.DeepEqual(deny, []string{"family/finance"}) {
		t.Errorf("scope = %v / %v", allow, deny)
	}
	if !(&perms{admin: true}).Visible("anything") {
		t.Error("admin sees all")
	}
}

func TestFolderGrants(t *testing.T) {
	e := newEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	for _, d := range []string{"family/finance", "family/photos", "movies", "work"} {
		os.MkdirAll(filepath.Join(media, d), 0o755)
	}
	os.WriteFile(filepath.Join(media, "family", "finance", "tax.pdf"), []byte("tax"), 0o644)
	os.WriteFile(filepath.Join(media, "family", "photos", "a.jpg"), []byte("jpg"), 0o644)
	os.WriteFile(filepath.Join(media, "movies", "m.mp4"), []byte("mp4"), 0o644)
	os.WriteFile(filepath.Join(media, "work", "w.txt"), []byte("work"), 0o644)

	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password"}, 200), &kid)
	var fam struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/groups", map[string]any{"name": "family", "members": []int64{kid.ID}}, 200), &fam)
	admin.ok("POST", "/api/admin/groups", map[string]any{"name": "Family"}, 409)
	admin.ok("POST", "/api/admin/groups", map[string]any{"name": "a/b"}, 400)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"groupId": fam.ID, "disk": "media", "path": "family", "access": "write"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"groupId": fam.ID, "disk": "media", "path": "movies", "access": "read"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "family/finance/", "access": "none"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "nope", "path": "", "access": "read"}, 400)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "groupId": fam.ID, "disk": "media", "access": "read"}, 400)

	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)

	// Home folder.
	var me struct{ Home struct{ Disk, Path string } }
	json.Unmarshal(c.ok("GET", "/api/me", nil, 200), &me)
	if me.Home.Disk != "private" || me.Home.Path != "kid" {
		t.Fatalf("home = %+v", me.Home)
	}
	c.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": "School"}, 200)
	os.MkdirAll(filepath.Join(e.disks, "private", "paulo-stuff"), 0o755)

	var disks []struct {
		Name    string
		Access  string
		Partial bool
	}
	json.Unmarshal(c.ok("GET", "/api/disks", nil, 200), &disks)
	got := map[string]bool{}
	for _, d := range disks {
		got[d.Name] = d.Partial
	}
	if len(got) != 2 || !got["media"] || !got["private"] {
		t.Fatalf("disks = %+v", disks)
	}

	list := func(disk, p string) (names []string, passThrough, canWrite bool) {
		var l struct {
			PassThrough, CanWrite bool
			Entries               []struct{ Name string }
		}
		json.Unmarshal(c.ok("GET", "/api/fs/list?"+q(disk, p), nil, 200), &l)
		for _, e := range l.Entries {
			names = append(names, e.Name)
		}
		sort.Strings(names)
		return names, l.PassThrough, l.CanWrite
	}
	if n, pt, cw := list("media", ""); !reflect.DeepEqual(n, []string{"family", "movies"}) || !pt || cw {
		t.Fatalf("media root = %v %v %v", n, pt, cw)
	}
	if n, pt, cw := list("media", "family"); !reflect.DeepEqual(n, []string{"photos"}) || pt || !cw {
		t.Fatalf("family = %v %v %v", n, pt, cw)
	}
	if n, _, _ := list("private", ""); !reflect.DeepEqual(n, []string{"kid"}) {
		t.Fatalf("private root = %v", n)
	}
	c.ok("GET", "/api/fs/list?"+q("media", "family/finance"), nil, 404)
	c.ok("GET", "/api/fs/raw?"+q("media", "family/finance/tax.pdf"), nil, 404)
	c.ok("GET", "/api/fs/raw?"+q("media", "work/w.txt"), nil, 404)
	c.ok("GET", "/api/fs/raw?"+q("media", "family/photos/a.jpg"), nil, 200)
	c.ok("GET", "/api/fs/list?"+q("private", "paulo-stuff"), nil, 404)

	// Writes stay inside what they may change.
	c.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "", "name": "mine"}, 403)
	c.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "movies", "name": "mine"}, 403)
	c.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "family", "name": "mine"}, 200)
	c.ok("PUT", "/api/fs/text", map[string]any{"disk": "media", "path": "movies/m.mp4", "content": "x", "force": true}, 403)
	// Whole-folder operations can't reach around the hidden finance folder.
	c.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "", "names": []string{"family"}}, 403)
	if out := c.ok("GET", "/api/fs/zip?disk=media&dir=&name=family", nil, 403); !strings.Contains(string(out), "can't") {
		t.Fatalf("zip family: %s", out)
	}
	c.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "", "names": []string{"family"},
		"destDisk": "private", "destDir": "kid"}, 403)
	c.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "", "names": []string{"movies"},
		"destDisk": "private", "destDir": "kid"}, 202)
	c.waitJobs()
	if _, err := os.Stat(filepath.Join(e.disks, "private", "kid", "movies", "m.mp4")); err != nil {
		t.Fatal("copy to home:", err)
	}

	// Effective access, as the admin sees it.
	var acc []struct {
		Username, Access, Tree, Source, Group, From string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/access?"+q("media", "family/photos"), nil, 200), &acc)
	for _, a := range acc {
		if a.Username == "kid" && (a.Access != "write" || a.Source != "group" || a.Group != "family" || a.From != "family") {
			t.Fatalf("kid access = %+v", a)
		}
	}

	// Renaming a folder carries its grants.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "family", "from": "finance", "to": "money"}, 200)
	c.ok("GET", "/api/fs/list?"+q("media", "family/money"), nil, 404)
	var grants []struct{ Path string }
	json.Unmarshal(admin.ok("GET", "/api/admin/grants?"+q("media", "family/money"), nil, 200), &grants)
	if len(grants) != 2 { // family (group) and family/money (kid)
		t.Fatalf("grants = %+v", grants)
	}

	// Leaving the group takes the group's folders away at once.
	admin.ok("PATCH", "/api/admin/groups/"+itoa(fam.ID), map[string]any{"members": []int64{}}, 200)
	c.ok("GET", "/api/fs/list?"+q("media", "family"), nil, 404)
	json.Unmarshal(c.ok("GET", "/api/disks", nil, 200), &disks)
	if len(disks) != 1 || disks[0].Name != "private" {
		t.Fatalf("disks after leaving = %+v", disks)
	}
	admin.ok("DELETE", "/api/admin/groups/"+itoa(fam.ID), nil, 200)
	json.Unmarshal(admin.ok("GET", "/api/admin/grants?disk=media", nil, 200), &grants)
	if len(grants) != 1 {
		t.Fatalf("grants after group delete = %+v", grants)
	}
}

func TestDavFolderGrants(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	os.MkdirAll(filepath.Join(media, "shared"), 0o755)
	os.MkdirAll(filepath.Join(media, "hidden"), 0o755)
	os.WriteFile(filepath.Join(media, "hidden", "h.txt"), []byte("h"), 0o644)
	pw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	var users []struct {
		ID       int64
		Username string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "ana" {
			admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": u.ID, "disk": "media", "path": "shared", "access": "write"}, 200)
		}
	}
	code, out := davReq(t, e, "PROPFIND", "/dav/media/", "ana", pw, "", "Depth", "1")
	if code != 207 || !strings.Contains(out, "shared") || strings.Contains(out, "hidden") {
		t.Fatalf("PROPFIND %d: %s", code, out)
	}
	if code, _ := davReq(t, e, "GET", "/dav/media/hidden/h.txt", "ana", pw, ""); code != 404 {
		t.Fatalf("GET hidden = %d", code)
	}
	if code, _ := davReq(t, e, "PUT", "/dav/media/top.txt", "ana", pw, "x"); code == 201 || code == 204 {
		t.Fatalf("PUT at root = %d", code)
	}
	if code, _ := davReq(t, e, "PUT", "/dav/media/shared/ok.txt", "ana", pw, "x"); code != 201 {
		t.Fatalf("PUT in shared = %d", code)
	}
}
