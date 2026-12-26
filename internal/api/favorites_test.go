package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/auth"
)

func TestFavoritesRecentShared(t *testing.T) {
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

	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password"}, 200), &kid)
	var fam struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/groups", map[string]any{"name": "Family", "members": []int64{kid.ID}}, 200), &fam)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"groupId": fam.ID, "disk": "media", "path": "family", "access": "write"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"groupId": fam.ID, "disk": "media", "path": "family/photos", "access": "write"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "movies", "access": "read"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "family/finance", "access": "none"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"groupId": fam.ID, "disk": "media", "path": "work", "access": "read"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "work", "access": "none"}, 200)

	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)
	c.ok("GET", "/api/me", nil, 200) // makes the home folder

	// Shared with me: top folders given to them, not the folder inside one,
	// not one their own setting closes, not their home.
	var shared []struct{ Disk, Path, Access, From string }
	json.Unmarshal(c.ok("GET", "/api/shared-with-me", nil, 200), &shared)
	if len(shared) != 2 || shared[0].Path != "family" || shared[0].From != "Family" || shared[0].Access != "write" ||
		shared[1].Path != "movies" || shared[1].From != "" || shared[1].Access != "read" {
		t.Fatalf("shared = %+v", shared)
	}
	if out := admin.ok("GET", "/api/shared-with-me", nil, 200); string(out) != "[]\n" && string(out) != "[]" {
		t.Fatalf("admin shared = %s", out)
	}

	// Favorites.
	type item struct {
		Disk, Path, Name, Action string
		IsDir                    bool
	}
	favs := func() []item {
		var l []item
		json.Unmarshal(c.ok("GET", "/api/favorites", nil, 200), &l)
		return l
	}
	c.ok("PUT", "/api/favorites", map[string]string{"disk": "media", "path": "family/photos/a.jpg"}, 204)
	c.ok("PUT", "/api/favorites", map[string]string{"disk": "media", "path": "movies"}, 204)
	c.ok("PUT", "/api/favorites", map[string]string{"disk": "media", "path": "movies"}, 204) // twice is fine
	c.do("PUT", "/api/favorites", map[string]string{"disk": "media", "path": "family/finance/tax.pdf"})
	c.do("PUT", "/api/favorites", map[string]string{"disk": "media", "path": "family/nothing.txt"})
	if l := favs(); len(l) != 2 || l[0].Path != "movies" || !l[0].IsDir || l[1].Name != "a.jpg" {
		t.Fatalf("favorites = %+v", l)
	}
	// Renaming a folder keeps them; losing access hides them.
	c.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "family", "from": "photos", "to": "pics"}, 200)
	if l := favs(); len(l) != 2 || l[1].Path != "family/pics/a.jpg" {
		t.Fatalf("after rename = %+v", l)
	}
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "movies", "access": "inherit"}, 200)
	if l := favs(); len(l) != 1 {
		t.Fatalf("after losing access = %+v", l)
	}
	c.ok("DELETE", "/api/favorites?"+q("media", "family/pics/a.jpg"), nil, 204)
	if l := favs(); len(l) != 0 {
		t.Fatalf("after unstar = %+v", l)
	}

	// Recent: opened, new and edited files; newest first.
	recent := func() []item {
		var l []item
		json.Unmarshal(c.ok("GET", "/api/recent", nil, 200), &l)
		return l
	}
	c.ok("POST", "/api/recent", map[string]string{"disk": "media", "path": "family/pics/a.jpg"}, 204)
	c.do("POST", "/api/recent", map[string]string{"disk": "media", "path": "family/finance/tax.pdf"})
	c.do("POST", "/api/recent", map[string]string{"disk": "media", "path": "family"})
	c.ok("POST", "/api/fs/newfile", map[string]string{"disk": "private", "dir": "kid", "name": "notes.txt"}, 200)
	if l := recent(); len(l) != 2 || l[0].Name != "notes.txt" || l[0].Action != "edited" || l[1].Action != "opened" {
		t.Fatalf("recent = %+v", l)
	}
	os.Remove(filepath.Join(e.disks, "private", "kid", "notes.txt"))
	if l := recent(); len(l) != 1 {
		t.Fatalf("recent after delete = %+v", l)
	}
	c.ok("DELETE", "/api/recent", nil, 204)
	if l := recent(); len(l) != 0 {
		t.Fatalf("recent after clear = %+v", l)
	}
	// Only the last 100 are kept.
	s := srvOf(e)
	u := &auth.User{ID: kid.ID}
	for i := 0; i < recentKeep+20; i++ {
		s.addRecent(u, "media", "f"+string(rune('a'+i%26))+strings.Repeat("x", i), "opened")
	}
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM recent WHERE user_id = ?`, u.ID).Scan(&n)
	if n != recentKeep {
		t.Fatalf("kept %d", n)
	}
}

func TestNextcloudFavorites(t *testing.T) {
	e, admin, nc := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "a.jpg"), []byte("jpg"))
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "b.jpg"), []byte("jpg2"))
	srvOf(e).Index.ScanDisk(context.Background(), "media")

	star := func(p, v string) (int, string) {
		return nc("PROPPATCH", p, `<?xml version="1.0"?><d:propertyupdate xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:set><d:prop><oc:favorite>`+v+`</oc:favorite></d:prop></d:set></d:propertyupdate>`)
	}
	if code, out := star("/remote.php/dav/files/paulo/media/Trip/a.jpg", "1"); code != 207 || !strings.Contains(out, "200 OK") {
		t.Fatalf("star = %d %s", code, out)
	}
	if code, out := star("/remote.php/dav/files/paulo/media/Trip", "1"); code != 207 || !strings.Contains(out, "200 OK") {
		t.Fatalf("star folder = %d %s", code, out)
	}
	// Other properties can't be changed.
	code, out := nc("PROPPATCH", "/remote.php/dav/files/paulo/media/Trip/b.jpg", `<?xml version="1.0"?><d:propertyupdate xmlns:d="DAV:" xmlns:x="urn:x"><d:set><d:prop><x:color>red</x:color></d:prop></d:set></d:propertyupdate>`)
	if code != 207 || !strings.Contains(out, "403") {
		t.Fatalf("other prop = %d %s", code, out)
	}
	// Same favorites as the web app.
	if out := admin.ok("GET", "/api/favorites", nil, 200); !strings.Contains(string(out), "Trip/a.jpg") {
		t.Fatalf("web favorites: %s", out)
	}
	// Listings report them.
	_, out = nc("PROPFIND", "/remote.php/dav/files/paulo/media/Trip/", "", "Depth", "1")
	if !strings.Contains(out, ">1</oc:favorite>") || !strings.Contains(out, ">0</oc:favorite>") {
		t.Fatalf("PROPFIND favorite: %s", out)
	}
	// The Favorites view.
	report := `<?xml version="1.0"?><oc:filter-files xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns"><d:prop><d:getetag/><oc:fileid/><oc:favorite/><d:resourcetype/></d:prop><oc:filter-rules><oc:favorite>1</oc:favorite></oc:filter-rules></oc:filter-files>`
	code, out = nc("REPORT", "/remote.php/dav/files/paulo/", report)
	if code != 207 || !strings.Contains(out, "/media/Trip/a.jpg") || !strings.Contains(out, "/media/Trip/</d:href>") || strings.Contains(out, "b.jpg") {
		t.Fatalf("REPORT = %d %s", code, out)
	}
	// Unstar.
	nc("PROPPATCH", "/remote.php/dav/files/paulo/media/Trip/a.jpg", `<?xml version="1.0"?><d:propertyupdate xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns"><d:remove><d:prop><oc:favorite/></d:prop></d:remove></d:propertyupdate>`)
	if _, out = nc("REPORT", "/remote.php/dav/files/paulo/", report); strings.Contains(out, "a.jpg") {
		t.Fatalf("after unstar: %s", out)
	}
}
