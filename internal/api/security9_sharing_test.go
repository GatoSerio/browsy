package api

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
)

// R4-1: /api/fs/rename puts a whole tree at a new name, but only the top
// name is checked: a folder holding "inner" renamed to "nd" lands on the
// closed family/sub/nd/inner.
func TestSec9RenameLandsOnClosedDeeper(t *testing.T) {
	v := secSetup(t)
	grantTo(v.admin, v.kidID, "media", "family/sub/nd/inner", "none")
	// kid builds family/sub/x/inner/planted.txt through the API (x/inner is open).
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "family/sub", "name": "x"}, 200)
	v.kid.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "media", "dir": "family/sub/x", "name": "inner"}, 200)
	writeFile(t, filepath.Join(v.media, "family/sub/x/inner/planted.txt"), []byte("planted"))
	code, out := v.kid.do("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "family/sub", "from": "x", "to": "nd"})
	t.Logf("rename x -> nd = %d %s", code, out)
	if s8Exists(filepath.Join(v.media, "family/sub/nd/inner/planted.txt")) {
		t.Errorf("BYPASS: rename put kid's file at the closed family/sub/nd/inner")
	}
	// Compare: transfer of the same tree is refused.
	os.Rename(filepath.Join(v.media, "family/sub/nd"), filepath.Join(v.media, "family/sub/x"))
	code, _ = v.kid.do("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "media", "dir": "family/sub", "names": []string{"x"}, "destDisk": "media", "destDir": "family"})
	t.Logf("control: transfer allowed=%d", code)
}

// R4-2: copy checks the source tree, then copies it: a folder made in the
// source while a big file ahead of it is being copied lands on the
// closed name.
func TestSec9CopyRaceClosedDeeper(t *testing.T) {
	v := secSetup(t)
	grantTo(v.admin, v.kidID, "media", "family/sub/nd/z/inner", "none")
	src := filepath.Join(v.media, "family/kid/nd")
	os.MkdirAll(filepath.Join(src, "z"), 0o755)
	f, _ := os.Create(filepath.Join(src, "a_big"))
	f.Truncate(600 << 20) // sparse 3 GiB: copying it takes a while
	f.Close()
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid", "names": []string{"nd"}, "destDisk": "media", "destDir": "family/sub"}, 202)
	deadline := time.Now().Add(10 * time.Second)
	for !s8Exists(filepath.Join(v.media, "family/sub/nd")) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	// kid adds z/inner to his own folder now (he may: it's his).
	writeFile(t, filepath.Join(src, "z/inner/planted.txt"), []byte("planted"))
	failed := s8Jobs(t, v.kid)
	t.Logf("jobs failed: %v", failed)
	if s8Exists(filepath.Join(v.media, "family/sub/nd/z/inner/planted.txt")) {
		t.Errorf("RACE: copy put kid's file at the closed family/sub/nd/z/inner")
	}
}

// R4-3: extracting a single .gz (no declared size) takes all the free
// room on the disk for as long as it runs: other people's extractions
// (and Nextcloud chunk uploads, which want 512 MiB spare) are refused.
func TestSec9GzExtractHoldsAllRoom(t *testing.T) {
	v := secSetup(t)
	srv := srvOf(v.e)
	p := filepath.Join(v.media, "family/kid/big.bin.gz")
	f, _ := os.Create(p)
	zw, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	buf := make([]byte, 1<<20)
	for i := 0; i < 400; i++ { // 400 MB of zeros: several 64 MB growth steps
		zw.Write(buf)
	}
	zw.Close()
	f.Close()
	// admin has a small sized zip elsewhere on the same disk.
	writeFile(t, filepath.Join(v.media, "other/s.zip"), s8Zip(t, map[string]string{"a.txt": "a"}))
	v.kid.ok("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": "family/kid/big.bin.gz"}, 202)
	deadline := time.Now().Add(10 * time.Second)
	for srv.writing.get("disk:media") == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	held := srv.writing.get("disk:media")
	free := freeSpace(filepath.Join(v.media, "family"))
	t.Logf("held %d MiB of %d MiB free", held>>20, free>>20)
	code, out := v.admin.do("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": "other/s.zip"})
	t.Logf("admin extract = %d %s", code, out)
	time.Sleep(300 * time.Millisecond)
	var jobs []struct{ Status, Error, Title string }
	json.Unmarshal(v.admin.ok("GET", "/api/jobs", nil, 200), &jobs)
	t.Logf("admin jobs: %+v", jobs)
	t.Logf("diskHasRoom(100MiB) for others: %v", srv.diskHasRoom(filepath.Join(v.media), "media", 100<<20))
	if held > free/2 {
		t.Errorf("DOS: one user's .gz extraction holds %d MiB of %d MiB free on the disk", held>>20, free>>20)
	}
	s8Jobs(t, v.kid)
	if h := srv.writing.get("disk:media"); h != 0 {
		t.Errorf("room still held after: %d", h)
	}
	os.RemoveAll(filepath.Join(v.media, "family/kid/big.bin"))
}

// R4-4: case/collision checks for homes on a case-sensitive disk.
func TestSec9HomeCase(t *testing.T) {
	v := s6Setup(t)
	srv := srvOf(v.e)
	// a folder "Ana" (other case) made by an admin is not ana's.
	os.MkdirAll(filepath.Join(v.homes, "Ana", "x"), 0o755)
	writeFile(t, filepath.Join(v.homes, "Ana", "x", "s.txt"), []byte("s"))
	if code, _ := v.ana.do("GET", "/api/fs/raw?"+q("private", "Ana/x/s.txt"), nil); code == 200 {
		t.Errorf("ana reads Ana/ on a case-sensitive disk")
	}
	if _, id, ok := srv.homeOwner(t.Context(), "private", "Ana/x"); ok {
		t.Errorf("Ana/ owned by %d", id)
	}
	// ana2 isn't ana's.
	os.MkdirAll(filepath.Join(v.homes, "ana2"), 0o755)
	if srv.inHome(&auth.User{ID: v.anaID, Username: "ana", Role: "user"}, "private", "ana2") {
		t.Errorf("ana2 in ana's home")
	}
	// ana still has her own home.
	v.ana.ok("GET", "/api/fs/list?"+q("private", "ana"), nil, 200)
}

// R4-5: ana (home owner) manages links via the Nextcloud API: one kid made
// to his own home is not hers; one kid made in her home that kid moved
// out (he had write) is no longer hers.
func TestSec9NcOwnShareBoundaries(t *testing.T) {
	v := s6Setup(t)
	srv := srvOf(v.e)
	os.MkdirAll(filepath.Join(v.homes, "ana", "drop", "sub"), 0o755)
	v.ana.ok("PUT", "/api/people-shares", map[string]any{"disk": "private", "path": "ana/drop", "userId": v.kidID, "access": "write"}, 200)
	now := time.Now().Unix()
	srv.DB.Exec(`INSERT INTO shares(token, user_id, disk, path, is_dir, created_at) VALUES ('kidsub-0123456789abcdef', ?, 'private', 'ana/drop/sub', 1, ?)`, v.kidID, now)
	srv.DB.Exec(`INSERT INTO shares(token, user_id, disk, path, is_dir, created_at) VALUES ('kidhome-0123456789abcdef', ?, 'private', 'kid', 1, ?)`, v.kidID, now)
	srv.DB.Exec(`INSERT INTO shares(token, user_id, disk, path, is_dir, created_at) VALUES ('kidpre-0123456789abcdef', ?, 'private', 'ana2', 1, ?)`, v.kidID, now)
	id := func(tok string) int64 {
		var i int64
		srv.DB.QueryRow(`SELECT id FROM shares WHERE token = ?`, tok).Scan(&i)
		return i
	}
	for _, tok := range []string{"kidhome-0123456789abcdef", "kidpre-0123456789abcdef"} {
		if code, out := ocsCall(t, v.e, "ana", v.anaPw, "PUT", fmt.Sprintf("/shares/%d", id(tok)), "label=x"); code == 200 {
			t.Errorf("ana changed %s: %s", tok, out)
		}
		if code, _ := ocsCall(t, v.e, "ana", v.anaPw, "DELETE", fmt.Sprintf("/shares/%d", id(tok)), ""); code == 200 {
			t.Errorf("ana deleted %s", tok)
		}
	}
	// kid moves sub out of ana's home into his own.
	v.kid.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "private", "dir": "ana/drop", "names": []string{"sub"}, "destDisk": "private", "destDir": "kid"}, 202)
	s8Jobs(t, v.kid)
	var p string
	srv.DB.QueryRow(`SELECT path FROM shares WHERE token = 'kidsub-0123456789abcdef'`).Scan(&p)
	t.Logf("link path now %q", p)
	if code, _ := ocsCall(t, v.e, "ana", v.anaPw, "DELETE", fmt.Sprintf("/shares/%d", id("kidsub-0123456789abcdef")), ""); code == 200 {
		t.Errorf("ana deleted kid's link after it moved out of her home")
	}
	// kid's list must not include ana's own links.
	_, data := ocsCall(t, v.e, "ana", v.anaPw, "GET", "/shares", "")
	if strings.Contains(string(data), "kidhome") || strings.Contains(string(data), "kidpre") {
		t.Errorf("ana's list has others' links outside her home: %s", data)
	}
}

// R4-6: upload names with folders ("INNER/x.txt") check only the full
// path, and only it in another case: the folder in another case passes,
// though a transfer of the same tree is refused (closedBelow folds case).
func TestSec9UploadSubfolderOtherCase(t *testing.T) {
	v := secSetup(t)
	grantTo(v.admin, v.kidID, "media", "family/sub/nd/inner", "none")
	os.MkdirAll(filepath.Join(v.media, "family/sub/nd"), 0o755)
	code, out := v.kid.do("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "family/sub/nd", "name": "INNER/x.txt", "size": 1})
	t.Logf("upload INNER/x.txt = %d %s", code, out)
	code2, out2 := v.kid.do("POST", "/api/uploads", map[string]any{"disk": "media", "dir": "family/sub/nd", "name": "inner/x.txt", "size": 1})
	t.Logf("upload inner/x.txt = %d %s", code2, out2)
	writeFile(t, filepath.Join(v.media, "family/kid/t/INNER/x.txt"), []byte("x"))
	code3, _ := v.kid.do("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "family/kid/t", "names": []string{"INNER"}, "destDisk": "media", "destDir": "family/sub/nd"})
	t.Logf("transfer INNER = %d", code3)
	if code == 200 && code3 == 403 {
		t.Errorf("INCONSISTENT: upload into INNER/ accepted, transfer of INNER refused")
	}
}

// R4-7: a cancelled .gz extraction gives back all the room it took.
func TestSec9GzExtractCancelReleases(t *testing.T) {
	v := secSetup(t)
	srv := srvOf(v.e)
	p := filepath.Join(v.media, "family/kid/big.bin.gz")
	f, _ := os.Create(p)
	zw, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	buf := make([]byte, 1<<20)
	for i := 0; i < 400; i++ { // 400 MB: still running when cancelled
		zw.Write(buf)
	}
	zw.Close()
	f.Close()
	var res struct{ Job struct{ ID string } }
	json.Unmarshal(v.kid.ok("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": "family/kid/big.bin.gz"}, 202), &res)
	deadline := time.Now().Add(10 * time.Second)
	for srv.writing.get("disk:media") == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // a fast disk has it all in under 200
	v.kid.do("DELETE", "/api/jobs/"+res.Job.ID, nil)
	s8Jobs(t, v.kid)
	if h := srv.writing.get("disk:media"); h != 0 {
		t.Errorf("LEAK: %d held after cancel", h)
	}
	if s8Exists(filepath.Join(v.media, "family/kid/big.bin")) {
		t.Errorf("partial left")
	}
}
