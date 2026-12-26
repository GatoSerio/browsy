package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Regression tests for the third review (round 3), sharing: names closed
// deeper down than the top of a copy, move or extraction; the Shares page
// and the Nextcloud apps' share list showing admin grants above a home and
// no carried "none" grants; extractions taking room, not only checking it.

// s8Jobs waits for c's jobs to end and returns the errors of those that failed.
func s8Jobs(t *testing.T, c *client) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var jobs []struct{ Status, Error string }
		json.Unmarshal(c.ok("GET", "/api/jobs", nil, 200), &jobs)
		busy, failed := false, []string{}
		for _, j := range jobs {
			switch j.Status {
			case "queued", "running":
				busy = true
			case "failed":
				failed = append(failed, j.Error)
			}
		}
		if !busy {
			return failed
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("jobs did not finish")
	return nil
}

func s8Zip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for n, body := range files {
		f, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	zw.Close()
	return b.Bytes()
}

func s8Exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// A name an admin closed to kid deeper down (family/sub/nd/inner, not
// there yet): a copy or move of kid's folder nd into family/sub would put
// a file there. The whole operation is refused before anything is
// written, the same way whether something is at the closed path or not.
func TestSec8ClosedNameDeeperTransfer(t *testing.T) {
	v := secSetup(t)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/nd/inner", "access": "none"}, 200)
	writeFile(t, filepath.Join(v.media, "family/kid/nd/inner/planted.txt"), []byte("x"))
	writeFile(t, filepath.Join(v.media, "family/kid/nd/other.txt"), []byte("x"))
	dest := filepath.Join(v.media, "family/sub/nd")
	for _, op := range []string{"copy", "move"} {
		for _, conflict := range []string{"", "rename", "skip", "overwrite"} {
			code, out := v.kid.do("POST", "/api/fs/transfer", map[string]any{"op": op, "disk": "media", "dir": "family/kid", "names": []string{"nd"}, "destDisk": "media", "destDir": "family/sub", "conflict": conflict})
			if code != 403 || !strings.Contains(string(out), errClosedName.Error()) {
				t.Fatalf("%s (%q) into a deeper closed name = %d %s", op, conflict, code, out)
			}
		}
	}
	s8Jobs(t, v.kid)
	if s8Exists(dest) {
		t.Fatal("something was written at family/sub/nd")
	}
	// Same answer with the closed folder there (made by an admin).
	os.MkdirAll(filepath.Join(dest, "inner"), 0o755)
	code, out := v.kid.do("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "names": []string{"nd"}, "destDisk": "media", "destDir": "family/sub", "conflict": "rename"})
	if code != 403 || !strings.Contains(string(out), errClosedName.Error()) {
		t.Fatalf("with the closed folder there = %d %s", code, out)
	}
	os.RemoveAll(dest)
	// Named in another case (case-insensitive disks): refused too.
	os.Rename(filepath.Join(v.media, "family/kid/nd/inner"), filepath.Join(v.media, "family/kid/nd/INNER"))
	if code, _ := v.kid.do("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "names": []string{"nd"}, "destDisk": "media", "destDir": "family/sub"}); code != 403 {
		t.Fatalf("closed name in another case = %d", code)
	}
	// Without the closed part, the copy goes ahead.
	os.RemoveAll(filepath.Join(v.media, "family/kid/nd/INNER"))
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "names": []string{"nd"}, "destDisk": "media", "destDir": "family/sub"}, 202)
	if failed := s8Jobs(t, v.kid); len(failed) != 0 {
		t.Fatalf("copy failed: %v", failed)
	}
	if !s8Exists(filepath.Join(dest, "other.txt")) {
		t.Fatal("open copy did not happen")
	}
	// The sync API's move is refused the same way.
	os.RemoveAll(dest)
	writeFile(t, filepath.Join(v.media, "family/kid/nd/inner/planted.txt"), []byte("x"))
	if code, out := v.kid.do("POST", "/api/sync/move", map[string]string{"Disk": "media", "Path": "family/kid/nd", "ToPath": "family/sub/nd"}); code != 403 {
		t.Fatalf("sync move into a deeper closed name = %d %s", code, out)
	}
	if s8Exists(dest) {
		t.Fatal("sync move wrote at family/sub/nd")
	}
}

// WebDAV (and the Nextcloud apps' WebDAV) COPY and MOVE are refused too.
func TestSec8ClosedNameDeeperDAV(t *testing.T) {
	v := secSetup(t)
	var ap struct{ Password string }
	json.Unmarshal(v.kid.ok("POST", "/api/me/app-passwords", map[string]string{"name": "x"}, 201), &ap)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/nd/Inner", "access": "none"}, 200)
	writeFile(t, filepath.Join(v.media, "family/kid/nd/inner/planted.txt"), []byte("x"))
	for _, m := range []string{"COPY", "MOVE"} {
		for _, base := range []string{"/dav/media", "/remote.php/dav/files/kid/media"} {
			code, out := davReq(t, v.e, m, base+"/family/kid/nd", "kid", ap.Password, "", "Destination", v.e.ts.URL+base+"/family/sub/nd")
			if code != 403 {
				t.Fatalf("%s %s into a deeper closed name = %d %s", m, base, code, out)
			}
		}
	}
	if s8Exists(filepath.Join(v.media, "family/sub/nd")) {
		t.Fatal("WebDAV wrote at family/sub/nd")
	}
	if !s8Exists(filepath.Join(v.media, "family/kid/nd/inner/planted.txt")) {
		t.Fatal("source gone")
	}
}

// Extracting an archive into its new folder: an entry on a path closed to
// the person (here family/kid/nd/inner) fails the extraction, and nothing
// is left behind.
func TestSec8ClosedNameDeeperExtract(t *testing.T) {
	v := secSetup(t)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/kid/nd/inner", "access": "none"}, 200)
	writeFile(t, filepath.Join(v.media, "family/kid/nd.zip"), s8Zip(t, map[string]string{"a.txt": "a", "inner/planted.txt": "x"}))
	var res struct{ Folder string }
	json.Unmarshal(v.kid.ok("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": "family/kid/nd.zip"}, 202), &res)
	if res.Folder != "nd" {
		t.Fatalf("folder = %q", res.Folder)
	}
	failed := s8Jobs(t, v.kid)
	if len(failed) != 1 || !strings.Contains(failed[0], errClosedName.Error()) {
		t.Fatalf("extraction into a deeper closed name: %v", failed)
	}
	if s8Exists(filepath.Join(v.media, "family/kid/nd")) {
		t.Fatal("extraction left something behind")
	}
	// Only the open entry: fine.
	v.kid.ok("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": "family/kid/nd.zip", "entries": []string{"a.txt"}}, 202)
	if failed := s8Jobs(t, v.kid); len(failed) != 1 { // the earlier one
		t.Fatalf("open entry: %v", failed)
	}
	if !s8Exists(filepath.Join(v.media, "family/kid/nd/a.txt")) || s8Exists(filepath.Join(v.media, "family/kid/nd/inner")) {
		t.Fatal("open entry not extracted alone")
	}
}

// Moved into someone else's home, a folder loses the admin's "none"
// grants on it: they closed parts of the home to the people its owner
// shares it with, and the owner's list didn't show them.
func TestSec8CarriedNoneGrantEnds(t *testing.T) {
	v := s6Setup(t)
	os.MkdirAll(filepath.Join(v.homes, "ana", "drop"), 0o755)
	v.ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/drop", "userId": v.kidID, "access": "write"}, 200)
	v.ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/drop", "userId": v.carlID, "access": "write"}, 200)
	for _, n := range []string{"inbox", "inbox2"} {
		v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": n}, 200)
		grantTo(v.admin, v.anaID, "private", "kid/"+n, "none")
		grantTo(v.admin, v.carlID, "private", "kid/"+n, "none")
	}
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "kid", "names": []string{"inbox"}, "destDisk": "private", "destDir": "ana/drop"}, 202)
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "private", "dir": "kid", "names": []string{"inbox2"}, "destDisk": "private", "destDir": "ana/drop"}, 202)
	if failed := s8Jobs(t, v.kid); len(failed) != 0 {
		t.Fatal(failed)
	}
	if n := v.grantCount(t, `disk = 'private' AND path LIKE 'ana/drop/inbox%'`); n != 0 {
		t.Fatalf("%d admin grants carried into ana's home", n)
	}
	writeFile(t, filepath.Join(v.homes, "ana", "drop", "inbox", "x.txt"), []byte("x"))
	for who, c := range map[string]*client{"ana": v.ana, "carl": v.carl} {
		if code, _ := c.do("GET", "/api/fs/raw?"+q("private", "ana/drop/inbox/x.txt"), nil); code != 200 {
			t.Fatalf("%s can't read what ana shared with them: %d", who, code)
		}
	}
	// Moved out of a home elsewhere (not into a home), "none" still comes along.
	os.MkdirAll(filepath.Join(v.e.disks, "media", "fam"), 0o755)
	grantTo(v.admin, v.kidID, "media", "fam", "write")
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": "out"}, 200)
	grantTo(v.admin, v.carlID, "private", "kid/out", "none")
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "kid", "names": []string{"out"}, "destDisk": "media", "destDir": "fam"}, 202)
	s8Jobs(t, v.kid)
	if n := v.grantCount(t, `disk = 'media' AND path = 'fam/out' AND access = 'none'`); n != 1 {
		t.Fatalf("closing grant moved outside homes: %d", n)
	}
}

// The Shares page lists an admin's grant above the home (the whole homes
// disk) that opens the home, marked, and nothing about other homes or
// other disks.
func TestSec8AdminGrantAboveHomeListed(t *testing.T) {
	v := s6Setup(t)
	os.MkdirAll(filepath.Join(v.homes, "kid", "k"), 0o755)
	os.MkdirAll(filepath.Join(v.homes, "anax", "k"), 0o755)
	os.MkdirAll(filepath.Join(v.e.disks, "media", "ana"), 0o755)
	grantTo(v.admin, v.carlID, "private", "kid/k", "read")
	grantTo(v.admin, v.carlID, "private", "anax/k", "read")
	grantTo(v.admin, v.carlID, "media", "ana", "read")
	grantTo(v.admin, v.kidID, "private", "", "read")
	grantTo(v.admin, v.anaID, "private", "", "write") // her own: does nothing
	list := func() []peopleShare {
		var l struct{ Shares []peopleShare }
		json.Unmarshal(v.ana.ok("GET", "/api/people-shares", nil, 200), &l)
		return l.Shares
	}
	var above []peopleShare
	for _, s := range list() {
		if s.Disk != "private" || !(s.Path == "ana" || strings.HasPrefix(s.Path, "ana/")) {
			t.Fatalf("ana sees a grant outside her home: %+v", s)
		}
		if s.Via != nil {
			above = append(above, s)
		}
	}
	if len(above) != 1 || above[0].Username != "kid" || *above[0].Via != "" || above[0].Path != "ana" || !above[0].ByAdmin || above[0].Access != "read" {
		t.Fatalf("admin grant on the homes disk not listed as such: %+v", above)
	}
	if code, _ := v.ana.do("DELETE", fmt.Sprintf("/api/people-shares/%d", above[0].ID), nil); code != 404 {
		t.Fatalf("ana ended an admin grant: %d", code)
	}
	// kid's list says nothing about ana's home.
	var l struct{ Shares []peopleShare }
	json.Unmarshal(v.kid.ok("GET", "/api/people-shares", nil, 200), &l)
	for _, s := range l.Shares {
		if strings.HasPrefix(s.Path, "ana") {
			t.Fatalf("kid sees ana's: %+v", s)
		}
	}
	// A closer grant that closes her home to kid: the one above doesn't reach it.
	grantTo(v.admin, v.kidID, "private", "ana", "none")
	for _, s := range list() {
		if s.Via != nil {
			t.Fatalf("listed though it doesn't reach her home: %+v", s)
		}
	}
}

// The Nextcloud apps' share list is the Shares page's: links to what is
// in the home made by others, and what an admin opened there (read-only).
func TestSec8NextcloudShareListMatchesWeb(t *testing.T) {
	v := s6Setup(t)
	srv := srvOf(v.e)
	now := time.Now().Unix()
	srv.DB.Exec(`INSERT INTO shares(token, user_id, disk, path, is_dir, created_at) VALUES ('kidlink-0123456789abcdef', ?, 'private', 'ana/Trip', 1, ?)`, v.kidID, now)
	srv.DB.Exec(`INSERT INTO shares(token, user_id, disk, path, is_dir, created_at) VALUES ('kidown-0123456789abcdef', ?, 'private', 'kid', 1, ?)`, v.kidID, now)
	os.MkdirAll(filepath.Join(v.homes, "ana", "pub"), 0o755)
	grantTo(v.admin, v.carlID, "private", "ana/pub", "read")
	grantTo(v.admin, v.kidID, "private", "", "read")
	grantTo(v.admin, v.carlID, "private", "kid", "read") // another home's
	v.shareTrip(t, v.carlID)
	code, data := ocsCall(t, v.e, "ana", v.anaPw, "GET", "/shares", "")
	if code != 200 {
		t.Fatalf("list = %d", code)
	}
	var items []map[string]any
	json.Unmarshal(data, &items)
	var link, adminPub, above, own bool
	for _, it := range items {
		p, _ := it["path"].(string)
		switch {
		case it["token"] == "kidlink-0123456789abcdef":
			link = true
		case it["token"] == "kidown-0123456789abcdef":
			t.Fatalf("ana sees kid's link to his own home: %v", it)
		case it["share_with"] == "carl" && strings.HasSuffix(p, "/pub"):
			adminPub = it["can_edit"] == false && it["can_delete"] == false
		case it["share_with"] == "kid" && it["note"] != nil && strings.Contains(fmt.Sprint(it["note"]), "admin"):
			above = it["can_edit"] == false && it["can_delete"] == false
		case it["share_with"] == "carl" && strings.HasSuffix(p, "/Trip"):
			own = it["can_delete"] == true
		}
		if strings.Contains(p, "kid") && it["token"] == nil && it["share_with"] == "carl" {
			t.Fatalf("ana sees another home's grant: %v", it)
		}
	}
	if !link || !adminPub || !above || !own {
		t.Fatalf("list incomplete (link %v adminPub %v above %v own %v): %s", link, adminPub, above, own, data)
	}
	// ana can end the link kid made to her home (as on the Shares page),
	// but not an admin's grant.
	var id int64
	srv.DB.QueryRow(`SELECT id FROM shares WHERE token = 'kidlink-0123456789abcdef'`).Scan(&id)
	if code, _ := ocsCall(t, v.e, "ana", v.anaPw, "DELETE", fmt.Sprintf("/shares/%d", id), ""); code != 200 {
		t.Fatalf("ana ends kid's link to her home: %d", code)
	}
	var gid int64
	srv.DB.QueryRow(`SELECT id FROM grants WHERE path = 'ana/pub'`).Scan(&gid)
	if code, _ := ocsCall(t, v.e, "ana", v.anaPw, "GET", fmt.Sprintf("/shares/%d", ncPeopleBase+gid), ""); code != 200 {
		t.Fatalf("ana reads the admin grant: %d", code)
	}
	if code, _ := ocsCall(t, v.e, "ana", v.anaPw, "DELETE", fmt.Sprintf("/shares/%d", ncPeopleBase+gid), ""); code != 403 {
		t.Fatalf("ana ends an admin grant: %d", code)
	}
	if n := v.grantCount(t, `id = ?`, gid); n != 1 {
		t.Fatal("admin grant gone")
	}
	// kid's list has his own link, and nothing in ana's home.
	_, data = ocsCall(t, v.e, "kid", v.kidPw, "GET", "/shares", "")
	if !strings.Contains(string(data), "kidown-0123456789abcdef") || strings.Contains(string(data), "/pub") {
		t.Fatalf("kid's list: %s", data)
	}
}

// Extractions take room (disk and space limit) as uploads do, so two side
// by side (or an extraction and an upload) can't both count on the same
// room; the room is given back when done.
func TestSec8ExtractReservesRoom(t *testing.T) {
	e, ana := dosQuotaUser(t, map[string]any{"quota": 20000})
	srv := srvOf(e)
	writeFile(t, filepath.Join(e.disks, "private", "ana", "a.zip"), s8Zip(t, map[string]string{"big.txt": strings.Repeat("A", 6000)}))
	// Room held by something else being written now.
	done, err := srv.reserveQuota(context.Background(), nil, "private", "ana", 15000)
	if err != nil {
		t.Fatal(err)
	}
	ana.ok("POST", "/api/archive/extract", map[string]any{"disk": "private", "path": "ana/a.zip"}, 202)
	if failed := s8Jobs(t, ana); len(failed) != 1 {
		t.Fatalf("extraction into room another write holds: %v", failed)
	}
	if s8Exists(filepath.Join(e.disks, "private", "ana", "a", "big.txt")) {
		t.Fatal("extracted into held room")
	}
	done(0)
	// The disk's free space held by writes in progress counts too.
	srv.writing.adjust(1<<62, "disk:private")
	ana.ok("POST", "/api/archive/extract", map[string]any{"disk": "private", "path": "ana/a.zip"}, 202)
	if failed := s8Jobs(t, ana); len(failed) != 2 || !strings.Contains(failed[0]+failed[1], "free") {
		t.Fatalf("extraction into disk room held by others: %v", failed)
	}
	srv.writing.adjust(-(1 << 62), "disk:private")
	// Room free: it works, and holds nothing afterwards.
	ana.ok("POST", "/api/archive/extract", map[string]any{"disk": "private", "path": "ana/a.zip"}, 202)
	if failed := s8Jobs(t, ana); len(failed) != 2 {
		t.Fatalf("extraction with room: %v", failed)
	}
	if b, _ := os.ReadFile(filepath.Join(e.disks, "private", "ana", "a", "big.txt")); len(b) != 6000 {
		t.Fatalf("extracted %d bytes", len(b))
	}
	if d, qh := s7Held(srv, "private"); d != 0 || qh != 0 {
		t.Fatalf("room still held after extracting: disk %d, space %d", d, qh)
	}
	// What was written counts as used from now on.
	if room, _ := srv.quotaRoom(context.Background(), nil, "private", "ana"); room > 14000 {
		t.Fatalf("written bytes not counted: room %d", room)
	}
}
