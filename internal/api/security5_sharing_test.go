package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Regression tests for the December 2026 audit, sharing between people:
// shares planted by moving a folder (H2), the sync API taking a shared
// folder itself (H3), links made by people something was shared with (M3),
// trash and versions seen by people shared with later (M6), and two small
// ones (a deleted account's home folder, names hidden in a folder).

type s5Env struct {
	e               *env
	admin, ana, kid *client
	anaPw, kidPw    string // app passwords, for the sync API and the apps
	anaID, kidID    int64
	familyID        int64 // a group kid is in
	homes           string
}

func s5Setup(t *testing.T) *s5Env {
	t.Helper()
	e, admin, _ := ncEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	homes := filepath.Join(e.disks, "private")
	for _, d := range []string{"ana", "kid"} {
		os.MkdirAll(filepath.Join(homes, d), 0o755)
	}
	anaPw := userWithAppPassword(t, e, admin, "ana", map[string]string{})
	kidPw := userWithAppPassword(t, e, admin, "kid", map[string]string{})
	anaID, kidID := userID(t, e, "ana"), userID(t, e, "kid")
	var g struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/groups", map[string]any{"name": "family", "members": []int64{kidID}}, 200), &g)
	return &s5Env{e: e, admin: admin, ana: loginAs(e, "ana"), kid: loginAs(e, "kid"), anaPw: anaPw, kidPw: kidPw,
		anaID: anaID, kidID: kidID, familyID: g.ID, homes: homes}
}

// shareWithKid shares ana/<p> with kid and returns the share's ID.
func (v *s5Env) shareWithKid(t *testing.T, p, access string) int64 {
	t.Helper()
	os.MkdirAll(filepath.Join(v.homes, "ana", p), 0o755)
	var sh struct{ ID int64 }
	json.Unmarshal(v.ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/" + p, "userId": v.kidID, "access": access}, 200), &sh)
	return sh.ID
}

func (v *s5Env) grantCount(t *testing.T, where string, args ...any) int {
	t.Helper()
	var n int
	if err := srvOf(v.e).DB.QueryRow(`SELECT COUNT(*) FROM grants WHERE `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// H2: kid (write on ana/drop) moves a folder he shared with his group into
// ana/drop. His share must not come along, so it ends when ana stops sharing.
func TestSec5MovedInShareIsDropped(t *testing.T) {
	v := s5Setup(t)
	drop := v.shareWithKid(t, "drop", "write")
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": "inbox"}, 200)
	v.kid.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "kid/inbox", "groupId": v.familyID, "access": "write"}, 200)
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "kid", "names": []string{"inbox"}, "destDisk": "private", "destDir": "ana/drop"}, 202)
	v.kid.waitJobs()
	if n := v.grantCount(t, `path LIKE 'ana/drop/inbox%'`); n != 0 {
		t.Fatalf("%d grants came along into ana's home", n)
	}
	v.ana.ok("DELETE", fmt.Sprintf("/api/people-shares/%d", drop), nil, 200)
	writeFile(t, filepath.Join(v.homes, "ana", "drop", "inbox", "salary.txt"), []byte("ANA-SECRET"))
	if code, out := v.kid.do("GET", "/api/fs/raw?"+q("private", "ana/drop/inbox/salary.txt"), nil); code == 200 {
		t.Fatalf("kid still reads after the share ended: %s", out)
	}

	// The same with a rename over WebDAV and a move with the sync API.
	drop = v.shareWithKid(t, "drop2", "write")
	for i, move := range []func(){
		func() {
			davReq(t, v.e, "MOVE", "/dav/private/kid/box1", "kid", v.kidPw, "", "Destination", v.e.ts.URL+"/dav/private/ana/drop2/box1")
		},
		func() {
			syncReq(t, v.e, v.kidPw, "POST", "/api/sync/move", `{"Disk":"private","Path":"kid/box2","ToPath":"ana/drop2/box2"}`)
		},
	} {
		name := fmt.Sprintf("box%d", i+1)
		v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": name}, 200)
		v.kid.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "kid/" + name, "groupId": v.familyID, "access": "write"}, 200)
		move()
		if _, err := os.Stat(filepath.Join(v.homes, "ana", "drop2", name)); err != nil {
			t.Fatalf("%s not moved: %v", name, err)
		}
		if n := v.grantCount(t, `path = ?`, "ana/drop2/"+name); n != 0 {
			t.Fatalf("%s: %d grants came along into ana's home", name, n)
		}
	}
	_ = drop
}

// H2: ana's own shares follow her folders inside her home; an admin's
// grants follow anywhere.
func TestSec5OwnSharesStillMove(t *testing.T) {
	v := s5Setup(t)
	v.shareWithKid(t, "Trip", "read")
	os.MkdirAll(filepath.Join(v.homes, "ana", "Old"), 0o755)
	v.ana.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "ana", "names": []string{"Trip"}, "destDisk": "private", "destDir": "ana/Old"}, 202)
	v.ana.waitJobs()
	if n := v.grantCount(t, `path = 'ana/Old/Trip' AND shared_by = ?`, v.anaID); n != 1 {
		t.Fatalf("ana's share did not follow her folder: %d", n)
	}
	// An admin grant inside kid's home moves into ana's with the folder.
	os.MkdirAll(filepath.Join(v.homes, "kid", "x", "closed"), 0o755)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.anaID, "disk": "private", "path": "kid/x/closed", "access": "none"}, 200)
	v.admin.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "kid", "names": []string{"x"}, "destDisk": "media", "destDir": ""}, 202)
	v.admin.waitJobs()
	if n := v.grantCount(t, `disk = 'media' AND path = 'x/closed' AND shared_by IS NULL`); n != 1 {
		t.Fatalf("the admin's grant did not follow: %d", n)
	}
}

// H2: a share planted for ana inside her home (read-only for her) does not
// lower her access there; she sees it in her list and can end it.
func TestSec5PlantedShareCantLockOwnerOut(t *testing.T) {
	v := s5Setup(t)
	v.shareWithKid(t, "drop", "write")
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": "x"}, 200)
	v.kid.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "kid/x", "userId": v.anaID, "access": "read"}, 200)
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "kid", "names": []string{"x"}, "destDisk": "private", "destDir": "ana/drop"}, 202)
	v.kid.waitJobs()
	v.ana.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "ana/drop/x", "name": "new"}, 200)

	// As left by an older version: a share by kid inside ana's home.
	srv := srvOf(v.e)
	os.MkdirAll(filepath.Join(v.homes, "ana", "drop", "y"), 0o755)
	res, err := srv.DB.Exec(`INSERT INTO grants(user_id, disk, path, access, shared_by) VALUES (?, 'private', 'ana/drop/y', 'read', ?)`, v.anaID, v.kidID)
	if err != nil {
		t.Fatal(err)
	}
	planted, _ := res.LastInsertId()
	srv.permsChanged()
	v.ana.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "ana/drop/y", "name": "new"}, 200)
	v.ana.ok("POST", "/api/fs/delete", map[string]any{"disk": "private", "dir": "ana/drop", "names": []string{"y"}}, 200)
	var list struct{ Shares []peopleShare }
	json.Unmarshal(v.ana.ok("GET", "/api/people-shares", nil, 200), &list)
	found := false
	for _, s := range list.Shares {
		found = found || s.ID == planted
	}
	if !found {
		t.Fatalf("ana doesn't see the share in her home: %+v", list.Shares)
	}
	v.ana.ok("DELETE", fmt.Sprintf("/api/people-shares/%d", planted), nil, 200)
	// Not someone else's share outside her home.
	var other struct{ ID int64 }
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": "z"}, 200)
	json.Unmarshal(v.kid.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "kid/z", "groupId": v.familyID, "access": "read"}, 200), &other)
	if code, _ := v.ana.do("DELETE", fmt.Sprintf("/api/people-shares/%d", other.ID), nil); code != 404 {
		t.Fatalf("ana ended kid's share in his home: %d", code)
	}
}

// H2: shares left outside their sharer's home by older versions end at start.
func TestSec5StraySharesEndAtStart(t *testing.T) {
	v := s5Setup(t)
	v.shareWithKid(t, "Trip", "read")
	srv := srvOf(v.e)
	srv.DB.Exec(`INSERT INTO grants(group_id, disk, path, access, shared_by) VALUES (?, 'private', 'ana/Trip/in', 'write', ?)`, v.familyID, v.kidID)
	srv.DB.Exec(`INSERT INTO grants(group_id, disk, path, access, shared_by) VALUES (?, 'media', 'x', 'write', ?)`, v.familyID, v.kidID)
	srv.dropStrayShares()
	if n := v.grantCount(t, `shared_by = ?`, v.kidID); n != 0 {
		t.Fatalf("%d stray shares left", n)
	}
	if n := v.grantCount(t, `shared_by = ?`, v.anaID); n != 1 {
		t.Fatalf("ana's own share was dropped: %d", n)
	}
}

// H3: with write on ana/Trip, kid may change what is in it with the sync
// API, but not delete or move Trip itself (as over WebDAV).
func TestSec5SyncCantTakeSharedFolder(t *testing.T) {
	v := s5Setup(t)
	v.shareWithKid(t, "Trip", "write")
	writeFile(t, filepath.Join(v.homes, "ana", "Trip", "a.jpg"), []byte("trip"))
	writeFile(t, filepath.Join(v.homes, "ana", "Trip", "b.jpg"), []byte("trip"))
	if r := syncReq(t, v.e, v.kidPw, "DELETE", "/api/sync/file?disk=private&path=ana/Trip", ""); r.code != 403 {
		t.Fatalf("sync delete of the shared folder = %d %s", r.code, r.body)
	}
	if r := syncReq(t, v.e, v.kidPw, "POST", "/api/sync/move", `{"Disk":"private","Path":"ana/Trip","ToPath":"kid/Stolen"}`); r.code != 403 {
		t.Fatalf("sync move of the shared folder = %d %s", r.code, r.body)
	}
	if _, err := os.Stat(filepath.Join(v.homes, "ana", "Trip", "a.jpg")); err != nil {
		t.Fatal("Trip is gone")
	}
	// Inside it is fine.
	if r := syncReq(t, v.e, v.kidPw, "DELETE", "/api/sync/file?disk=private&path=ana/Trip/a.jpg", ""); r.code != 200 {
		t.Fatalf("sync delete inside = %d %s", r.code, r.body)
	}
	if r := syncReq(t, v.e, v.kidPw, "POST", "/api/sync/move", `{"Disk":"private","Path":"ana/Trip/b.jpg","ToPath":"ana/Trip/c.jpg"}`); r.code != 200 {
		t.Fatalf("sync rename inside = %d %s", r.code, r.body)
	}
}

// M3: someone ana shared with (to look at or to change) can't make share
// links or upload links to her things; links they made before stop
// working; ana sees them and can remove them.
func TestSec5RecipientsCantMakeLinks(t *testing.T) {
	v := s5Setup(t)
	v.shareWithKid(t, "Trip", "read")
	v.shareWithKid(t, "docs", "write")
	writeFile(t, filepath.Join(v.homes, "ana", "Trip", "a.jpg"), []byte("PRIVATE-PHOTO"))
	for _, p := range []string{"ana/Trip", "ana/docs"} {
		if code, out := v.kid.do("POST", "/api/shares", map[string]any{"disk": "private", "path": p}); code != 403 {
			t.Fatalf("kid's link to %s = %d %s", p, code, out)
		}
	}
	if code, out := v.kid.do("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "ana/docs"}); code != 403 {
		t.Fatalf("kid's upload link into ana/docs = %d %s", code, out)
	}
	if code, out := ocsCall(t, v.e, "kid", v.kidPw, "POST", "/shares", "path=%2FTrip&shareType=3&permissions=1"); code != 403 {
		t.Fatalf("kid's link from the app = %d %s", code, out)
	}
	// The apps don't offer to share it.
	code, out := davReq(t, v.e, "PROPFIND", "/remote.php/dav/files/kid/Trip", "kid", v.kidPw, "", "Depth", "0")
	if code != 207 || !strings.Contains(out, "<oc:permissions>") || strings.Contains(out, "<oc:permissions>R") {
		t.Fatalf("PROPFIND as kid = %d %s", code, out)
	}
	// ana still can, and kid still can in his own home.
	v.ana.ok("POST", "/api/shares", map[string]any{"disk": "private", "path": "ana/Trip"}, 201)
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": "mine"}, 200)
	v.kid.ok("POST", "/api/shares", map[string]any{"disk": "private", "path": "kid/mine"}, 201)
	v.kid.ok("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": "kid/mine"}, 201)

	// Links kid made before this was checked.
	srv := srvOf(v.e)
	now := time.Now().Unix()
	res, _ := srv.DB.Exec(`INSERT INTO shares(token, user_id, disk, path, is_dir, created_at) VALUES ('kidlink-0123456789abcdef', ?, 'private', 'ana/Trip', 1, ?)`, v.kidID, now)
	linkID, _ := res.LastInsertId()
	res, _ = srv.DB.Exec(`INSERT INTO upload_requests(token, user_id, disk, path, created_at) VALUES ('kidreq-0123456789abcdef', ?, 'private', 'ana/docs', ?)`, v.kidID, now)
	reqID, _ := res.LastInsertId()
	anon := v.e.client()
	if code, out := anon.do("GET", "/api/s/kidlink-0123456789abcdef/raw?path=a.jpg", nil); code == 200 {
		t.Fatalf("kid's old link still works: %s", out)
	}
	if code, out := anon.do("GET", "/api/u/kidreq-0123456789abcdef", nil); code == 200 {
		t.Fatalf("kid's old upload link still works: %s", out)
	}
	// ana sees both and removes them.
	var links []share
	json.Unmarshal(v.ana.ok("GET", "/api/shares", nil, 200), &links)
	var reqs []uploadRequest
	json.Unmarshal(v.ana.ok("GET", "/api/upload-requests", nil, 200), &reqs)
	seen := 0
	for _, l := range links {
		if l.ID == linkID && l.Owner == "kid" {
			seen++
		}
	}
	for _, r := range reqs {
		if r.ID == reqID && r.Owner == "kid" {
			seen++
		}
	}
	if seen != 2 {
		t.Fatalf("ana doesn't see kid's links: %+v %+v", links, reqs)
	}
	v.ana.ok("DELETE", fmt.Sprintf("/api/shares/%d", linkID), nil, 200)
	v.ana.ok("DELETE", fmt.Sprintf("/api/upload-requests/%d", reqID), nil, 200)
	// But not kid's links in his own home.
	json.Unmarshal(v.kid.ok("GET", "/api/shares", nil, 200), &links)
	for _, l := range links {
		if code, _ := v.ana.do("DELETE", fmt.Sprintf("/api/shares/%d", l.ID), nil); code != 404 {
			t.Fatalf("ana removed kid's link to %s: %d", l.Path, code)
		}
	}
}

// M3: outside homes, links still work for what an admin opened to someone.
func TestSec5LinksOnAdminGrants(t *testing.T) {
	v := s5Setup(t)
	writeFile(t, filepath.Join(v.e.disks, "media", "Trip", "a.jpg"), []byte("x"))
	grantTo(v.admin, v.kidID, "media", "Trip", "write")
	var link struct{ Token string }
	json.Unmarshal(v.kid.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Trip"}, 201), &link)
	v.kid.ok("POST", "/api/upload-requests", map[string]any{"disk": "media", "path": "Trip"}, 201)
	v.e.client().ok("GET", "/api/s/"+link.Token+"/raw?path=a.jpg", nil, 200)
}

// M6: what ana deleted before sharing a folder stays out of kid's trash;
// what kid deletes there, both see.
func TestSec5TrashOnlyForOwnerAndDeleter(t *testing.T) {
	v := s5Setup(t)
	writeFile(t, filepath.Join(v.homes, "ana", "docs", "diary.txt"), []byte("DELETED-BEFORE-SHARING"))
	writeFile(t, filepath.Join(v.homes, "ana", "docs", "list.txt"), []byte("list"))
	v.ana.ok("POST", "/api/fs/delete", map[string]any{"disk": "private", "dir": "ana/docs", "names": []string{"diary.txt"}}, 200)
	v.shareWithKid(t, "docs", "write")
	v.kid.ok("POST", "/api/fs/delete", map[string]any{"disk": "private", "dir": "ana/docs", "names": []string{"list.txt"}}, 200)

	trashOf := func(c *client) map[string]string {
		var items []trashItem
		json.Unmarshal(c.ok("GET", "/api/trash", nil, 200), &items)
		out := map[string]string{}
		for _, it := range items {
			out[it.Name] = it.ID
		}
		return out
	}
	kids, anas := trashOf(v.kid), trashOf(v.ana)
	if _, ok := kids["diary.txt"]; ok || len(kids) != 1 || kids["list.txt"] == "" {
		t.Fatalf("kid's trash = %v", kids)
	}
	if len(anas) != 2 {
		t.Fatalf("ana's trash = %v", anas)
	}
	// Asking by ID doesn't help either.
	var res struct{ Restored []string }
	json.Unmarshal(v.kid.ok("POST", "/api/trash/restore", map[string]any{"ids": []string{anas["diary.txt"]}}, 200), &res)
	if len(res.Restored) != 0 {
		t.Fatalf("kid restored %v", res.Restored)
	}
	if code, out := v.kid.do("GET", "/api/fs/raw?"+q("private", "ana/docs/diary.txt"), nil); code == 200 {
		t.Fatalf("kid reads the deleted diary: %s", out)
	}
	// Nor from the apps.
	code, out := davReq(t, v.e, "PROPFIND", "/remote.php/dav/trashbin/kid/trash", "kid", v.kidPw, "", "Depth", "1")
	if code != 207 || strings.Contains(out, "diary.txt") || !strings.Contains(out, "list.txt") {
		t.Fatalf("kid's app trash = %d %s", code, out)
	}
	// Purging all of kid's trash leaves ana's diary.
	v.kid.ok("POST", "/api/trash/purge", map[string]any{"all": true}, 202)
	v.kid.waitJobs()
	if anas = trashOf(v.ana); anas["diary.txt"] == "" || anas["list.txt"] != "" {
		t.Fatalf("ana's trash after kid emptied his = %v", anas)
	}
}

// M6: versions go with a file into the trash, come back with it, and are
// deleted with it; a file that isn't there has none.
func TestSec5VersionsFollowTheFile(t *testing.T) {
	v := s5Setup(t)
	p := filepath.Join(v.homes, "ana", "docs", "plan.txt")
	writeFile(t, p, []byte("OLD-SECRET-DRAFT"))
	save := func(content string) {
		var tx struct{ ETag string }
		json.Unmarshal(v.ana.ok("GET", "/api/fs/text?"+q("private", "ana/docs/plan.txt"), nil, 200), &tx)
		if code, out := v.ana.do("PUT", "/api/fs/text", map[string]any{"disk": "private", "path": "ana/docs/plan.txt", "content": content, "etag": tx.ETag}); code >= 300 {
			t.Fatalf("save %d %s", code, out)
		}
	}
	save("clean")
	versions := func(c *client) (int, []fileVersion) {
		code, out := c.do("GET", "/api/fs/versions?"+q("private", "ana/docs/plan.txt"), nil)
		var vs []fileVersion
		json.Unmarshal(out, &vs)
		return code, vs
	}
	if _, vs := versions(v.ana); len(vs) != 1 {
		t.Fatalf("versions = %+v", vs)
	}
	srv := srvOf(v.e)
	var vid string
	srv.DB.QueryRow(`SELECT id FROM versions`).Scan(&vid)

	// Into the trash: gone from its place, even for a file made there later.
	v.ana.ok("POST", "/api/fs/delete", map[string]any{"disk": "private", "dir": "ana/docs", "names": []string{"plan.txt"}}, 200)
	v.shareWithKid(t, "docs", "write")
	if code, _ := versions(v.kid); code != 404 {
		t.Fatalf("versions of a deleted file = %d", code)
	}
	if code, _ := v.kid.do("GET", "/api/fs/versions/raw?"+q("private", "ana/docs/plan.txt")+"&id="+vid, nil); code != 404 {
		t.Fatalf("version of a deleted file = %d", code)
	}
	v.kid.ok("POST", "/api/fs/newfile", map[string]any{"disk": "private", "dir": "ana/docs", "name": "plan.txt", "content": "new"}, 200)
	if code, vs := versions(v.kid); code != 200 || len(vs) != 0 {
		t.Fatalf("a new file at the same place has old versions: %d %+v", code, vs)
	}
	if code, out := v.kid.do("GET", "/api/fs/versions/raw?"+q("private", "ana/docs/plan.txt")+"&id="+vid, nil); code != 404 {
		t.Fatalf("old version through a new file = %d %s", code, out)
	}

	// Back from the trash (as "plan (1).txt"): the versions come back with it.
	var items []trashItem
	json.Unmarshal(v.ana.ok("GET", "/api/trash", nil, 200), &items)
	var back struct{ Restored []string }
	json.Unmarshal(v.ana.ok("POST", "/api/trash/restore", map[string]any{"ids": []string{items[0].ID}}, 200), &back)
	if len(back.Restored) != 1 {
		t.Fatalf("restored %v", back.Restored)
	}
	var vs []fileVersion
	json.Unmarshal(v.ana.ok("GET", "/api/fs/versions?"+q("private", back.Restored[0]), nil, 200), &vs)
	if len(vs) != 1 || vs[0].ID != vid {
		t.Fatalf("versions after restore = %+v", vs)
	}
	if out := v.ana.ok("GET", "/api/fs/versions/raw?"+q("private", back.Restored[0])+"&id="+vid, nil, 200); string(out) != "OLD-SECRET-DRAFT" {
		t.Fatalf("restored version = %s", out)
	}

	// Deleted for good: so are its versions.
	name := filepath.Base(back.Restored[0])
	v.ana.ok("POST", "/api/fs/delete", map[string]any{"disk": "private", "dir": "ana/docs", "names": []string{name}}, 200)
	v.ana.ok("POST", "/api/trash/purge", map[string]any{"all": true}, 202)
	v.ana.waitJobs()
	var n int
	srv.DB.QueryRow(`SELECT COUNT(*) FROM versions WHERE id = ?`, vid).Scan(&n)
	if n != 0 {
		t.Fatal("version kept after the trash was emptied")
	}
	if _, err := os.Stat(filepath.Join(v.homes, ".browsy-versions", vid)); !os.IsNotExist(err) {
		t.Fatalf("version file kept: %v", err)
	}
}

// Low: a deleted account's home folder is set aside, so a new account
// with the same name starts empty.
func TestSec5DeletedHomeSetAside(t *testing.T) {
	v := s5Setup(t)
	writeFile(t, filepath.Join(v.homes, "ana", "tax.pdf"), []byte("ANA-TAX"))
	writeFile(t, filepath.Join(v.homes, "ana", "old.txt"), []byte("old"))
	v.ana.ok("POST", "/api/fs/delete", map[string]any{"disk": "private", "dir": "ana", "names": []string{"old.txt"}}, 200)
	v.admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d", v.anaID), nil, 200)
	aside := filepath.Join(v.homes, "ana (deleted "+time.Now().Format("2006-01-02")+")")
	if b, err := os.ReadFile(filepath.Join(aside, "tax.pdf")); err != nil || string(b) != "ANA-TAX" {
		t.Fatalf("not set aside: %q %v", b, err)
	}
	v.admin.ok("POST", "/api/admin/users", map[string]string{"username": "ana", "password": "another-long-pw"}, 200)
	ana := loginAs(v.e, "ana")
	for _, p := range []string{"ana/tax.pdf", "ANA/tax.pdf"} {
		if code, out := ana.do("GET", "/api/fs/raw?"+q("private", p), nil); code == 200 {
			t.Fatalf("new ana reads %s: %s", p, out)
		}
	}
	var items []trashItem
	json.Unmarshal(ana.ok("GET", "/api/trash", nil, 200), &items)
	if len(items) != 0 {
		t.Fatalf("new ana sees the old trash: %+v", items)
	}
}

// Low: in a folder they may change, a name closed to someone is refused
// the same way whether something has it or not.
func TestSec5HiddenNamesNotGuessable(t *testing.T) {
	v := secSetup(t)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/ghost", "access": "none"}, 200)
	try := func(name string) [3]string {
		var out [3]string
		for i, call := range []func() (int, []byte){
			func() (int, []byte) {
				return v.kid.do("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "family/sub", "name": name})
			},
			func() (int, []byte) {
				return v.kid.do("POST", "/api/fs/newfile", map[string]any{"disk": "media", "dir": "family/sub", "name": name, "content": "x"})
			},
			func() (int, []byte) {
				os.WriteFile(filepath.Join(v.media, "family/sub/mine.txt"), nil, 0o644)
				return v.kid.do("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "family/sub", "from": "mine.txt", "to": name})
			},
		} {
			code, body := call()
			out[i] = fmt.Sprintf("%d %s", code, body)
		}
		return out
	}
	there, notThere := try("finance"), try("ghost")
	if there != notThere || !strings.HasPrefix(there[0], "403") {
		t.Fatalf("existing hidden name: %v; missing hidden name: %v", there, notThere)
	}
	if _, err := os.Stat(filepath.Join(v.media, "family/sub/ghost")); err == nil {
		t.Fatal("made a closed name")
	}
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "family/sub", "name": "open"}, 200)
	v.taxIntact(t)
}

// Versions whose file went away outside the trash (deleted over Samba, or
// before versions followed their file) are dropped by the hourly cleanup,
// so a file made at that place later can't bring them back.
func TestSec5OrphanVersionsDropped(t *testing.T) {
	v := s5Setup(t)
	p := filepath.Join(v.homes, "ana", "docs", "plan.txt")
	writeFile(t, p, []byte("OLD-SECRET-DRAFT"))
	var tx struct{ ETag string }
	json.Unmarshal(v.ana.ok("GET", "/api/fs/text?"+q("private", "ana/docs/plan.txt"), nil, 200), &tx)
	v.ana.ok("PUT", "/api/fs/text", map[string]any{"disk": "private", "path": "ana/docs/plan.txt", "content": "clean", "etag": tx.ETag}, 200)
	srv := srvOf(v.e)
	var vid string
	srv.DB.QueryRow(`SELECT id FROM versions`).Scan(&vid)
	if vid == "" {
		t.Fatal("no version kept")
	}
	if err := os.Remove(p); err != nil { // deleted outside Browsy
		t.Fatal(err)
	}
	if n := srv.dropOrphanVersions(); n != 1 {
		t.Fatalf("dropped %d versions, want 1", n)
	}
	v.shareWithKid(t, "docs", "write")
	v.kid.ok("POST", "/api/fs/newfile", map[string]any{"disk": "private", "dir": "ana/docs", "name": "plan.txt", "content": "new"}, 200)
	if code, out := v.kid.do("GET", "/api/fs/versions/raw?"+q("private", "ana/docs/plan.txt")+"&id="+vid, nil); code != 404 {
		t.Fatalf("old version after the file was recreated = %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(srv.versionsDir("private"), vid)); !os.IsNotExist(err) {
		t.Fatalf("version file still on disk: %v", err)
	}
}
