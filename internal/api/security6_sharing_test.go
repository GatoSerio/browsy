package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/recipeimport"
)

// Regression tests for the re-audit of 1.12.0, sharing between people:
// WebDAV locks on shared folders (R7, R8), admin grants moved between home
// folders (R9), links to the homes disk itself (R10), names closed to
// someone chosen for them by Browsy (R11), deleting an account while the
// homes disk is away (R20), and two small ones (R24).

type s6Env struct {
	*s5Env
	carl   *client
	carlPw string
	carlID int64
}

// s6Setup: ana shares ana/Trip (with a.jpg) with kid and carl, to change.
func s6Setup(t *testing.T) *s6Env {
	t.Helper()
	v := s5Setup(t)
	os.MkdirAll(filepath.Join(v.homes, "carl"), 0o755)
	carlPw := userWithAppPassword(t, v.e, v.admin, "carl", map[string]string{})
	carlID := userID(t, v.e, "carl")
	writeFile(t, filepath.Join(v.homes, "ana", "Trip", "a.jpg"), []byte("trip"))
	return &s6Env{s5Env: v, carl: loginAs(v.e, "carl"), carlPw: carlPw, carlID: carlID}
}

func (v *s6Env) shareTrip(t *testing.T, uid int64) int64 {
	t.Helper()
	var sh struct{ ID int64 }
	json.Unmarshal(v.ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/Trip", "userId": uid, "access": "write"}, 200), &sh)
	return sh.ID
}

var lockTokenRE = regexp.MustCompile(`locktoken><D:href>([^<]+)<`)

func (v *s6Env) lock(t *testing.T, p, user, pw, depth string) (int, string) {
	t.Helper()
	code, out := davReq(t, v.e, "LOCK", p, user, pw, dosLockBody, "Depth", depth, "Timeout", "Second-600")
	if m := lockTokenRE.FindStringSubmatch(out); m != nil {
		return code, m[1]
	}
	return code, ""
}

func (v *s6Env) trip() string {
	b, _ := os.ReadFile(filepath.Join(v.homes, "ana", "Trip", "a.jpg"))
	return string(b)
}

// R7: someone a folder is shared with can't lock the whole folder, and
// their locks on files in it never hold its owner back.
func TestSec6RecipientLocksDontHoldOwner(t *testing.T) {
	v := s6Setup(t)
	v.shareTrip(t, v.kidID)
	v.shareTrip(t, v.carlID)

	if code, _ := v.lock(t, "/remote.php/dav/files/kid/Trip", "kid", v.kidPw, "infinity"); code < 400 {
		t.Fatalf("kid locked ana's whole shared folder: %d", code)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/ana/Trip/new.jpg", "ana", v.anaPw, "data"); code != 201 {
		t.Fatalf("ana PUT in her folder = %d", code)
	}
	// A file: kid's lock holds carl back, not ana; her write ends it.
	code, tok := v.lock(t, "/remote.php/dav/files/kid/Trip/a.jpg", "kid", v.kidPw, "0")
	if code != 200 || tok == "" {
		t.Fatalf("kid LOCK a file = %d", code)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/carl/Trip/a.jpg", "carl", v.carlPw, "carl"); code != 423 {
		t.Fatalf("carl PUT on kid's locked file = %d", code)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/ana/Trip/a.jpg", "ana", v.anaPw, "ana"); code >= 300 {
		t.Fatalf("ana PUT on her file locked by kid = %d", code)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/kid/Trip/a.jpg", "kid", v.kidPw, "kid", "If", "(<"+tok+">)"); code != 412 {
		t.Fatalf("kid's lock still there after ana wrote: %d", code)
	}
	if v.trip() != "ana" {
		t.Fatalf("a.jpg = %q", v.trip())
	}
	// Through /dav too, and the owner may UNLOCK a lock in her home.
	_, tok = v.lock(t, "/dav/private/ana/Trip/a.jpg", "kid", v.kidPw, "0")
	if code, _ := davReq(t, v.e, "PUT", "/dav/private/ana/Trip/a.jpg", "ana", v.anaPw, "ana2"); code >= 300 {
		t.Fatalf("ana PUT over /dav = %d", code)
	}
	_, tok = v.lock(t, "/remote.php/dav/files/kid/Trip/b.jpg", "kid", v.kidPw, "0")
	if code, _ := davReq(t, v.e, "UNLOCK", "/remote.php/dav/files/ana/Trip/b.jpg", "ana", v.anaPw, "", "Lock-Token", "<"+tok+">"); code != 204 {
		t.Fatalf("ana UNLOCK kid's lock in her home = %d", code)
	}
	// carl can't end kid's lock.
	_, tok = v.lock(t, "/remote.php/dav/files/kid/Trip/c.jpg", "kid", v.kidPw, "0")
	if code, _ := davReq(t, v.e, "UNLOCK", "/remote.php/dav/files/carl/Trip/c.jpg", "carl", v.carlPw, "", "Lock-Token", "<"+tok+">"); code < 400 {
		t.Fatalf("carl UNLOCK kid's lock = %d", code)
	}
	// The owner's own locks bind everyone else, as before; she may lock
	// the whole folder.
	if code, _ := v.lock(t, "/remote.php/dav/files/ana/Trip", "ana", v.anaPw, "infinity"); code != 200 {
		t.Fatalf("ana LOCK her folder = %d", code)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/kid/Trip/a.jpg", "kid", v.kidPw, "kid"); code != 423 {
		t.Fatalf("kid PUT in ana's locked folder = %d", code)
	}
}

// R7: a lock ends with its holder's access (the share ended).
func TestSec6LockEndsWithShare(t *testing.T) {
	v := s6Setup(t)
	kidShare := v.shareTrip(t, v.kidID)
	v.shareTrip(t, v.carlID)
	if code, _ := v.lock(t, "/remote.php/dav/files/kid/Trip/a.jpg", "kid", v.kidPw, "0"); code != 200 {
		t.Fatalf("kid LOCK = %d", code)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/carl/Trip/a.jpg", "carl", v.carlPw, "carl"); code != 423 {
		t.Fatalf("carl PUT while kid holds the lock = %d", code)
	}
	v.ana.ok("DELETE", fmt.Sprintf("/api/people-shares/%d", kidShare), nil, 200)
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/carl/Trip/a.jpg", "carl", v.carlPw, "carl"); code >= 300 {
		t.Fatalf("kid's lock outlived his share: carl PUT = %d", code)
	}
	if v.trip() != "carl" {
		t.Fatalf("a.jpg = %q", v.trip())
	}
}

// R8: lock tokens can't be guessed, and someone else's token is no use.
func TestSec6LockTokenOnlyForItsHolder(t *testing.T) {
	v := s6Setup(t)
	v.shareTrip(t, v.kidID)
	code, anaTok := v.lock(t, "/remote.php/dav/files/ana/Trip/a.jpg", "ana", v.anaPw, "0")
	if code != 200 || !regexp.MustCompile(`^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`).MatchString(anaTok) {
		t.Fatalf("ana LOCK = %d, token %q", code, anaTok)
	}
	_, other := v.lock(t, "/remote.php/dav/files/ana/Trip/b.jpg", "ana", v.anaPw, "0")
	if other == anaTok || other[:20] == anaTok[:20] {
		t.Fatalf("tokens look alike: %s %s", anaTok, other)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/kid/Trip/a.jpg", "kid", v.kidPw, "kid"); code != 423 {
		t.Fatalf("kid PUT on ana's locked file = %d", code)
	}
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/kid/Trip/a.jpg", "kid", v.kidPw, "kid", "If", "(<"+anaTok+">)"); code < 400 {
		t.Fatalf("kid wrote through ana's lock with her token: %d", code)
	}
	if code, _ := davReq(t, v.e, "LOCK", "/remote.php/dav/files/kid/Trip/a.jpg", "kid", v.kidPw, "", "If", "(<"+anaTok+">)"); code < 400 {
		t.Fatalf("kid refreshed ana's lock: %d", code)
	}
	if v.trip() != "trip" {
		t.Fatalf("a.jpg = %q", v.trip())
	}
	// Her own token works for her.
	if code, _ := davReq(t, v.e, "PUT", "/remote.php/dav/files/ana/Trip/a.jpg", "ana", v.anaPw, "ana", "If", "(<"+anaTok+">)"); code >= 300 {
		t.Fatalf("ana PUT with her token = %d", code)
	}
}

// R9: an admin's grant inside kid's home doesn't come along when kid moves
// the folder into ana's home; ana sees the admin grants in her home.
func TestSec6AdminGrantNotCarriedIntoAnotherHome(t *testing.T) {
	v := s6Setup(t)
	drop := v.shareWithKid(t, "drop", "write")
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "private", "dir": "kid", "name": "inbox"}, 200)
	v.kid.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "kid/inbox", "userId": v.carlID, "access": "write"}, 200)
	grantTo(v.admin, v.carlID, "private", "kid/inbox", "write") // an admin takes the share over
	grantTo(v.admin, v.carlID, "private", "kid/inbox/closed", "none")
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "kid", "names": []string{"inbox"}, "destDisk": "private", "destDir": "ana/drop"}, 202)
	v.kid.waitJobs()
	if n := v.grantCount(t, `path = 'ana/drop/inbox'`); n != 0 {
		t.Fatalf("%d grants came along into ana's home", n)
	}
	// Closing grants end too (round 3): moved into a home, they would
	// close parts of it without its owner seeing why.
	if n := v.grantCount(t, `path = 'ana/drop/inbox/closed' AND access = 'none'`); n != 0 {
		t.Fatalf("closing grant came along into ana's home: %d", n)
	}
	v.ana.ok("DELETE", fmt.Sprintf("/api/people-shares/%d", drop), nil, 200)
	writeFile(t, filepath.Join(v.homes, "ana", "drop", "inbox", "salary.txt"), []byte("ANA-SECRET"))
	if code, out := v.carl.do("GET", "/api/fs/raw?"+q("private", "ana/drop/inbox/salary.txt"), nil); code == 200 {
		t.Fatalf("carl reads ana's file through a carried admin grant: %s", out)
	}

	// An admin grant in her home (set by an admin there) shows in her list,
	// marked, and she can't end it herself.
	os.MkdirAll(filepath.Join(v.homes, "ana", "pub"), 0o755)
	grantTo(v.admin, v.carlID, "private", "ana/pub", "read")
	var list struct{ Shares []peopleShare }
	json.Unmarshal(v.ana.ok("GET", "/api/people-shares", nil, 200), &list)
	var seen *peopleShare
	for i, s := range list.Shares {
		if s.Path == "ana/pub" {
			seen = &list.Shares[i]
		}
	}
	if seen == nil || !seen.ByAdmin || seen.Username != "carl" || seen.Access != "read" {
		t.Fatalf("ana doesn't see the admin grant in her home: %+v", list.Shares)
	}
	if code, _ := v.ana.do("DELETE", fmt.Sprintf("/api/people-shares/%d", seen.ID), nil); code != 404 {
		t.Fatalf("ana ended an admin grant: %d", code)
	}
	// kid doesn't see it.
	json.Unmarshal(v.kid.ok("GET", "/api/people-shares", nil, 200), &list)
	for _, s := range list.Shares {
		if s.Path == "ana/pub" {
			t.Fatalf("kid sees ana's admin grant")
		}
	}

	// An admin moving it keeps the grant.
	os.MkdirAll(filepath.Join(v.homes, "kid", "adm"), 0o755)
	grantTo(v.admin, v.carlID, "private", "kid/adm", "read")
	v.admin.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "kid", "names": []string{"adm"}, "destDisk": "private", "destDir": "ana"}, 202)
	v.admin.waitJobs()
	if n := v.grantCount(t, `path = 'ana/adm' AND shared_by IS NULL`); n != 1 {
		t.Fatalf("admin's own move dropped the grant: %d", n)
	}
}

// R10: someone who may read the whole homes disk can't make a link (or an
// upload link) to it; a link made before stops working.
func TestSec6NoLinksToHomesDisk(t *testing.T) {
	v := s6Setup(t)
	writeFile(t, filepath.Join(v.homes, "ana", "secret.txt"), []byte("ANA"))
	grantTo(v.admin, v.carlID, "private", "", "write")
	if code, out := v.carl.do("POST", "/api/shares", map[string]any{"disk": "private", "path": ""}); code != 403 {
		t.Fatalf("carl link to the homes disk = %d %s", code, out)
	}
	if code, out := v.carl.do("POST", "/api/upload-requests", map[string]any{"disk": "private", "path": ""}); code != 403 {
		t.Fatalf("carl upload link to the homes disk = %d %s", code, out)
	}
	// One left from before.
	tok := "homesrootlink-0123456789"
	if _, err := srvOf(v.e).DB.Exec(`INSERT INTO shares(token, user_id, disk, path, is_dir, created_at) VALUES (?, ?, 'private', '', 1, ?)`, tok, v.carlID, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if code, out := v.e.client().do("GET", "/api/s/"+tok+"/raw?path=ana/secret.txt", nil); code == 200 {
		t.Fatalf("old link to the homes disk still works: %s", out)
	}
	// Admins still can.
	v.admin.ok("POST", "/api/shares", map[string]any{"disk": "private", "path": ""}, 201)
	// Elsewhere on that disk, a link to a folder an admin opened works.
	os.MkdirAll(filepath.Join(v.homes, "common"), 0o755)
	v.carl.ok("POST", "/api/shares", map[string]any{"disk": "private", "path": "common"}, 201)
}

// R11: where Browsy picks a name ("x (1)"), names closed to the person
// count as taken, so the name picked tells nothing of what is hidden and
// nothing is written into a closed name.
func TestSec6ClosedNamesNotPicked(t *testing.T) {
	v := secSetup(t) // kid: write on family, none on family/sub/finance (there)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/ghost", "access": "none"}, 200)
	sub := filepath.Join(v.media, "family", "sub")
	ghostMade := func(what string) {
		t.Helper()
		if _, err := os.Lstat(filepath.Join(sub, "ghost")); err == nil {
			t.Fatalf("%s wrote into the closed name", what)
		}
	}

	// Extract: both archives get "<name> (1)".
	zipFile := func() []byte {
		var b bytes.Buffer
		zw := zip.NewWriter(&b)
		f, _ := zw.Create("a.txt")
		f.Write([]byte("x"))
		zw.Close()
		return b.Bytes()
	}
	folders := map[string]string{}
	for _, n := range []string{"finance", "ghost"} {
		writeFile(t, filepath.Join(sub, n+".zip"), zipFile())
		var res struct{ Folder string }
		json.Unmarshal(v.kid.ok("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": "family/sub/" + n + ".zip"}, 202), &res)
		v.kid.waitJobs()
		folders[n] = res.Folder
	}
	if folders["finance"] != "finance (1)" || folders["ghost"] != "ghost (1)" {
		t.Fatalf("extracted to %v", folders)
	}
	ghostMade("extract")

	// Copy (rename on conflict): the same for an existing hidden name and
	// a missing one; skip copies nothing; overwrite is refused for both.
	for _, n := range []string{"finance", "ghost"} {
		os.MkdirAll(filepath.Join(v.media, "family", "kid", n), 0o755)
		writeFile(t, filepath.Join(v.media, "family", "kid", n, "planted.txt"), []byte("x"))
	}
	for _, n := range []string{"finance", "ghost"} {
		v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "names": []string{n}, "destDisk": "media", "destDir": "family/sub", "conflict": "skip"}, 202)
		v.kid.waitJobs()
		if code, _ := v.kid.do("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "names": []string{n}, "destDisk": "media", "destDir": "family/sub", "conflict": "overwrite"}); code != 403 {
			t.Fatalf("overwrite %s = %d", n, code)
		}
		v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "names": []string{n}, "destDisk": "media", "destDir": "family/sub"}, 202)
		v.kid.waitJobs()
		if _, err := os.Stat(filepath.Join(sub, n+" (2)", "planted.txt")); err != nil {
			t.Fatalf("copy of %s: %v", n, err) // "(1)" is the extracted folder
		}
	}
	ghostMade("copy")
	if _, err := os.Stat(filepath.Join(sub, "finance", "planted.txt")); err == nil {
		t.Fatal("copy wrote into the hidden folder")
	}
	// Moving it in works the same way.
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "media", "dir": "family/kid", "names": []string{"ghost"}, "destDisk": "media", "destDir": "family/sub"}, 202)
	v.kid.waitJobs()
	ghostMade("move")

	// Compress: a closed name is passed over.
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/kid/ghost.zip", "access": "none"}, 200)
	v.kid.ok("POST", "/api/archive/create", map[string]any{"disk": "media", "dir": "family/kid", "names": []string{"finance"}, "format": "zip", "name": "ghost.zip"}, 202)
	v.kid.waitJobs()
	if _, err := os.Stat(filepath.Join(v.media, "family", "kid", "ghost (1).zip")); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(v.media, "family", "kid", "ghost.zip")); err == nil {
		t.Fatal("compress wrote into the closed name")
	}

	// Save new: the name asked for is refused; numbered ones are passed over.
	save := func(name string) (int, string) {
		code, out := v.kid.do("POST", "/api/fs/save-new?disk=media&dir=family/sub&name="+name, []byte("x"))
		var res struct{ Name string }
		json.Unmarshal(out, &res)
		return code, res.Name
	}
	if code, _ := save("ghost"); code != 403 {
		t.Fatalf("save-new to a closed name = %d", code)
	}
	ghostMade("save-new")
	writeFile(t, filepath.Join(sub, "doc.pdf"), []byte("x"))
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/doc (1).pdf", "access": "none"}, 200)
	if code, name := save("doc.pdf"); code != 200 || name != "doc (2).pdf" {
		t.Fatalf("save-new = %d %q", code, name)
	}

	// Trash: restored next to a taken name, a closed numbered name is passed over.
	writeFile(t, filepath.Join(sub, "t.txt"), []byte("old"))
	v.kid.ok("POST", "/api/fs/delete", map[string]any{"disk": "media", "dir": "family/sub", "names": []string{"t.txt"}}, 200)
	writeFile(t, filepath.Join(sub, "t.txt"), []byte("new"))
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/t (1).txt", "access": "none"}, 200)
	var items []trashItem
	json.Unmarshal(v.kid.ok("GET", "/api/trash", nil, 200), &items)
	if len(items) != 1 {
		t.Fatalf("trash: %+v", items)
	}
	var back struct{ Restored []string }
	json.Unmarshal(v.kid.ok("POST", "/api/trash/restore", map[string]any{"ids": []string{items[0].ID}}, 200), &back)
	if len(back.Restored) != 1 || back.Restored[0] != "family/sub/t (2).txt" {
		t.Fatalf("restored as %v", back.Restored)
	}

	// Recipe import: a closed name is passed over, the photo too.
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/b.jpg" {
			w.Write([]byte("\xff\xd8\xff\xe0 jpeg"))
			return
		}
		w.Write([]byte(`<script type="application/ld+json">{"@type":"Recipe","name":"Bolo","image":"/b.jpg","recipeIngredient":["3 ovos"],"recipeInstructions":"Bata."}</script>`))
	}))
	defer site.Close()
	old := importFetcher
	importFetcher = recipeimport.New()
	importFetcher.AllowPrivate = true
	defer func() { importFetcher = old }()
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/Bolo.cook", "access": "none"}, 200)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family/sub/Bolo (1).jpg", "access": "none"}, 200)
	var got struct{ Name, Photo string }
	json.Unmarshal(v.kid.ok("POST", "/api/fs/import-recipe", map[string]any{"disk": "media", "dir": "family/sub", "url": site.URL + "/bolo", "photo": true}, 200), &got)
	if got.Name != "Bolo (1).cook" || got.Photo != "" {
		t.Fatalf("recipe saved as %+v", got)
	}
	v.taxIntact(t)
}

// R20: an account isn't deleted while the homes disk is away: its home
// folder couldn't be set aside, and a new account with the name would get it.
func TestSec6NoDeleteWhileHomesAway(t *testing.T) {
	v := s5Setup(t)
	writeFile(t, filepath.Join(v.homes, "ana", "tax.pdf"), []byte("ANA-TAX"))
	os.Rename(v.homes, v.homes+".off")
	code, out := v.admin.do("DELETE", fmt.Sprintf("/api/admin/users/%d", v.anaID), nil)
	os.Rename(v.homes+".off", v.homes)
	if code != 409 || !strings.Contains(string(out), "not connected") {
		t.Fatalf("delete while the homes disk is away = %d %s", code, out)
	}
	var n int
	srvOf(v.e).DB.QueryRow(`SELECT COUNT(*) FROM users WHERE id = ?`, v.anaID).Scan(&n)
	if n != 1 {
		t.Fatal("the account was deleted")
	}
	// Back: deleted, folder set aside.
	v.admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d", v.anaID), nil, 200)
	if _, err := os.Stat(filepath.Join(v.homes, "ana")); err == nil {
		t.Fatal("home not set aside")
	}
}

// R24: the Admin screen refuses a grant for someone inside their own home
// (it would do nothing); the sync download refuses script loads before 304.
func TestSec6SmallOnes(t *testing.T) {
	v := s5Setup(t)
	os.MkdirAll(filepath.Join(v.homes, "kid", "locked"), 0o755)
	code, out := v.admin.do("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "private", "path": "kid/locked", "access": "none"})
	if code != 400 || !strings.Contains(string(out), "own home") {
		t.Fatalf("grant inside their own home = %d %s", code, out)
	}
	if code, _ := v.admin.do("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "private", "path": "kid", "access": "read"}); code != 400 {
		t.Fatalf("grant on their own home = %d", code)
	}
	// For someone else there, or a group, it does something.
	grantTo(v.admin, v.anaID, "private", "kid/locked", "read")
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"groupId": v.familyID, "disk": "private", "path": "kid/locked", "access": "read"}, 200)
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "private", "path": "kid/locked", "access": "inherit"}, 200)

	writeFile(t, filepath.Join(v.homes, "ana", "x.js"), []byte("alert(1)"))
	res := syncReq(t, v.e, v.anaPw, "GET", "/api/sync/file?"+q("private", "ana/x.js"), "")
	if res.code != 200 || res.etag == "" {
		t.Fatalf("sync download = %d", res.code)
	}
	res = syncReq(t, v.e, v.anaPw, "GET", "/api/sync/file?"+q("private", "ana/x.js"), "", "If-None-Match", res.etag, "Sec-Fetch-Dest", "script")
	if res.code != 403 {
		t.Fatalf("script load with a matching ETag = %d", res.code)
	}
}
