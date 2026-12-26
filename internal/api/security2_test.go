package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Regression tests for the resource-exhaustion findings of the security
// review.

func TestSecParallelLoginsAreThrottled(t *testing.T) {
	e := newEnv(t)
	e.client().ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "paulo", "password": fmt.Sprint("wrong-", i)})
			mu.Lock()
			codes[code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	// Five tries per address, however many arrive at once.
	if codes[401] > 5 || codes[429] < 15 {
		t.Fatalf("answers = %v", codes)
	}
}

func TestSecLikeMatch(t *testing.T) {
	for _, c := range []struct {
		p, s string
		want bool
	}{
		{"%.jpg", "Photo.JPG", true}, {"a_c", "abc", true}, {"a_c", "ac", false},
		{"%", "", true}, {"a%b%c", "aXbYc", true}, {"a%b%c", "aXbY", false},
		{"%a", "ba", true}, {"abc", "abcd", false}, {"%%x", "yx", true},
	} {
		if got := likeMatch(c.p, c.s); got != c.want {
			t.Errorf("likeMatch(%q, %q) = %v", c.p, c.s, got)
		}
	}
	start := time.Now()
	likeMatch(strings.Repeat("%a", 30)+"b", strings.Repeat("a", 200))
	if d := time.Since(start); d > time.Second {
		t.Fatalf("pathological pattern took %v", d)
	}
}

func TestSecZipRepeatedNames(t *testing.T) {
	e, admin, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "a.txt"), []byte("hello"))
	q := "disk=media&dir=" + strings.Repeat("&name=a.txt", 500)
	out := admin.ok("GET", "/api/fs/zip?"+q, nil, 200)
	zr, err := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	if err != nil || len(zr.File) != 1 {
		t.Fatalf("zip has %d entries (%v)", len(zr.File), err)
	}
}

func TestSecDAVLimits(t *testing.T) {
	e, _, nc := ncEnv(t)
	os.MkdirAll(filepath.Join(e.disks, "media", "a", "b", "c"), 0o755)
	writeFile(t, filepath.Join(e.disks, "media", "a", "b", "c", "deep.txt"), []byte("x"))
	base := "/remote.php/dav/files/paulo/media/"

	// No Depth header: one level, not the whole disk.
	code, out := nc("PROPFIND", base+"a/", "")
	if code != 207 || strings.Contains(out, "deep.txt") || !strings.Contains(out, "a/b/") {
		t.Fatalf("PROPFIND without Depth = %d %s", code, out)
	}
	// Property requests are small.
	if code, _ := nc("PROPFIND", base+"a/", strings.Repeat(" ", 2<<20), "Depth", "0"); code < 400 {
		t.Fatalf("2 MB PROPFIND body = %d", code)
	}
	// A folder can't be copied into itself.
	if code, _ := nc("COPY", base+"a", "", "Destination", base+"a/b/a"); code != 403 {
		t.Fatalf("COPY into itself = %d", code)
	}
	// Nor copied when it holds a link to a folder (which can loop).
	os.Symlink(".", filepath.Join(e.disks, "media", "a", "b", "loop"))
	if code, _ := nc("COPY", base+"a", "", "Destination", base+"a2"); code != 403 {
		t.Fatalf("COPY of a folder with a looping link = %d", code)
	}
}

func TestSecNCChunkStaging(t *testing.T) {
	v := secSetup(t)
	var ap struct{ Password string }
	json.Unmarshal(v.kid.ok("POST", "/api/me/app-passwords", map[string]string{"name": "phone"}, 201), &ap)
	up := "/remote.php/dav/uploads/kid/"
	dest := "/remote.php/dav/files/kid/media/family/"

	// A destination on a disk that doesn't exist: not staged anywhere
	// (it used to fall back to the data folder on the system disk).
	if code, _ := davReq(t, v.e, "MKCOL", up+"x1", "kid", ap.Password, "", "Destination", v.e.ts.URL+"/remote.php/dav/files/kid/nodisk/f.bin"); code < 400 {
		t.Fatalf("MKCOL for a missing disk = %d", code)
	}
	// A closed folder: refused (as missing: it is hidden from the kid).
	if code, _ := davReq(t, v.e, "MKCOL", up+"x2", "kid", ap.Password, "", "Destination", v.e.ts.URL+dest+"sub/finance/f.bin"); code < 400 {
		t.Fatalf("MKCOL into a closed folder = %d", code)
	}
	// No destination, and no write access anywhere: refused.
	v.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": v.kidID, "disk": "media", "path": "family", "access": "read"}, 200)
	if code, _ := davReq(t, v.e, "MKCOL", up+"x3", "kid", ap.Password, ""); code != 403 {
		t.Fatalf("MKCOL by a read-only user = %d", code)
	}
}

func TestSecUploadLocksOnlyForRealUploads(t *testing.T) {
	e, admin, _ := ncEnv(t)
	for i := 0; i < 50; i++ {
		admin.do("PATCH", fmt.Sprintf("/api/uploads/made-up-%d", i), []byte("x"), "Upload-Offset", "0")
	}
	n := 0
	srvOf(e).uploadLocks.Range(func(any, any) bool { n++; return true })
	if n != 0 {
		t.Fatalf("%d locks for uploads that don't exist", n)
	}
}

func TestSecPasskeyCeremoniesCapped(t *testing.T) {
	var c ceremonies
	for i := 0; i < maxCeremoniesPerIP; i++ {
		if _, ok := c.put(ceremony{}, "1.2.3.4", "1.2.3.4"); !ok {
			t.Fatalf("ceremony %d refused", i)
		}
	}
	if _, ok := c.put(ceremony{}, "1.2.3.4", "1.2.3.4"); ok {
		t.Fatal("no per-address cap")
	}
	if _, ok := c.put(ceremony{}, "5.6.7.8", "5.6.7.8"); !ok {
		t.Fatal("another address refused")
	}
}

func TestSecSlowBodyIsCut(t *testing.T) {
	e := newEnv(t)
	old := bodyTotal
	bodyTotal = 300 * time.Millisecond
	t.Cleanup(func() { bodyTotal = old })
	conn, err := net.Dial("tcp", strings.TrimPrefix(e.ts.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/auth/login HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	buf := make([]byte, 512)
	for {
		if _, err := conn.Read(buf); err != nil {
			break
		}
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("a stalled body held the connection for %v", d)
	}
}
