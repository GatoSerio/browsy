package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/extract"
)

// Regression tests for the re-audit of 1.12.0: Office previews (R12) and
// Nextcloud search (R22).

type officeEnv struct {
	e     *env
	admin *client
	token string
	dir   string
}

func officeSetup(t *testing.T) *officeEnv {
	t.Helper()
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	dir := filepath.Join(e.disks, "media", "Docs")
	for _, n := range []string{"a", "b", "c"} {
		writeFile(t, filepath.Join(dir, n+".docx"), docx(t, "document "+n))
	}
	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Docs"}, 201), &sh)
	return &officeEnv{e: e, admin: admin, token: sh.Token, dir: dir}
}

func (o *officeEnv) anon(name string) (int, []byte) {
	return o.e.client().do("GET", "/api/s/"+o.token+"/office?path="+name, nil)
}

func (o *officeEnv) user(name string) (int, []byte) {
	return o.admin.do("GET", "/api/fs/office?"+q("media", "Docs/"+name), nil)
}

// countParses counts calls to the Office reader, which waits for gate (if
// not nil) before reading.
func countParses(t *testing.T, gate chan struct{}) *atomic.Int32 {
	var n atomic.Int32
	old := parseOffice
	parseOffice = func(ctx context.Context, r io.ReaderAt, size int64, name string) (*extract.Doc, error) {
		n.Add(1)
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return old(ctx, r, size, name)
	}
	t.Cleanup(func() { parseOffice = old })
	return &n
}

// R12: one anonymous visitor (one address) gets one preview at a time.
func TestSec6OfficeOnePerVisitor(t *testing.T) {
	o := officeSetup(t)
	if !officeVisitors.take("127.0.0.1") { // a preview of theirs still running
		t.Fatal("address busy")
	}
	code, _ := o.anon("a.docx")
	officeVisitors.done("127.0.0.1")
	if code != 429 {
		t.Fatalf("second preview from one address = %d", code)
	}
	if code, _ := o.anon("a.docx"); code != 200 {
		t.Fatalf("preview = %d", code)
	}
}

// R12: anonymous visitors can't take every slot; logged-in users keep one.
func TestSec6OfficeSlotForUsers(t *testing.T) {
	o := officeSetup(t)
	old := officeTimeout
	officeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { officeTimeout = old })
	// Two anonymous previews running (from two other addresses).
	for range cap(officeAnonSlots) {
		officeAnonSlots <- struct{}{}
		officeSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(officeAnonSlots) {
			<-officeAnonSlots
			<-officeSlots
		}
	})
	if code, _ := o.anon("b.docx"); code != 503 {
		t.Fatalf("third anonymous preview = %d", code)
	}
	officeTimeout = old
	if code, _ := o.user("b.docx"); code != 200 {
		t.Fatalf("logged-in preview with anonymous ones running = %d", code)
	}
}

// R12: a preview is kept per version of the file; asking again, or many
// asking at once, reads it once.
func TestSec6OfficeCached(t *testing.T) {
	o := officeSetup(t)
	n := countParses(t, nil)
	for range 3 {
		if code, _ := o.anon("c.docx"); code != 200 {
			t.Fatalf("preview = %d", code)
		}
		if code, _ := o.user("c.docx"); code != 200 {
			t.Fatalf("preview = %d", code)
		}
	}
	if n.Load() != 1 {
		t.Fatalf("parsed %d times", n.Load())
	}
	// A changed file is read again.
	p := filepath.Join(o.dir, "c.docx")
	writeFile(t, p, docx(t, "changed"))
	os.Chtimes(p, time.Now(), time.Now().Add(time.Second))
	code, out := o.user("c.docx")
	if code != 200 || n.Load() != 2 || !json.Valid(out) || !strings.Contains(string(out), "changed") {
		t.Fatalf("after a change: %d, parsed %d times: %s", code, n.Load(), out)
	}
	// Files that are no document are kept too.
	writeFile(t, filepath.Join(o.dir, "bad.docx"), []byte("not a zip"))
	for range 3 {
		if code, _ := o.anon("bad.docx"); code != 422 {
			t.Fatalf("bad file = %d", code)
		}
	}
	if n.Load() != 3 {
		t.Fatalf("parsed %d times", n.Load())
	}
}

func TestSec6OfficeConcurrentOnce(t *testing.T) {
	o := officeSetup(t)
	gate := make(chan struct{})
	n := countParses(t, gate)
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = o.user("a.docx")
		}()
	}
	time.Sleep(200 * time.Millisecond)
	close(gate)
	wg.Wait()
	for _, c := range codes {
		if c != 200 {
			t.Fatalf("codes %v", codes)
		}
	}
	if n.Load() != 1 {
		t.Fatalf("parsed %d times", n.Load())
	}
}

// searchBody is a SEARCH over all of paulo's files whose where-clause is
// an OR of the given conditions.
func searchBody(conds ...string) string {
	return `<?xml version="1.0"?><d:searchrequest xmlns:d="DAV:"><d:basicsearch><d:select><d:prop><d:displayname/></d:prop></d:select><d:from><d:scope><d:href>/files/paulo</d:href><d:depth>infinity</d:depth></d:scope></d:from><d:where><d:or>` +
		strings.Join(conds, "") + `</d:or></d:where></d:basicsearch></d:searchrequest>`
}

func like(lit string) string {
	return `<d:like><d:prop><d:displayname/></d:prop><d:literal>` + lit + `</d:literal></d:like>`
}

// R22: a search within the where-clause limits still cost ~2.8 ms per
// file (99 LIKEs of 252 bytes against long names). It now stops once its
// work budget is spent, and answers with what it found.
func TestSec6SearchWorkBudget(t *testing.T) {
	e, _, nc := ncEnv(t)
	const files = 300
	long := strings.Repeat("a", 200)
	for i := 0; i < files; i++ {
		writeFile(t, filepath.Join(e.disks, "media", "d", fmt.Sprintf("%s%04d", long, i)), []byte("x"))
	}
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	var conds []string
	for range 98 {
		conds = append(conds, like("%"+strings.Repeat("a", 250)+"b"))
	}
	conds = append(conds, like("%")) // every file matches in the end
	body := searchBody(conds...)
	// The time limit is TestSec6SearchTimeout's; here a slow machine (CI
	// under -race) must not hit it before the work budget.
	oldT := ncSearchTimeout
	ncSearchTimeout = 2 * time.Minute
	t.Cleanup(func() { ncSearchTimeout = oldT })
	start := time.Now()
	code, out := nc("SEARCH", "/remote.php/dav/", body, "Content-Type", "text/xml")
	el := time.Since(start)
	all := strings.Count(out, "<d:response>")
	t.Logf("full budget: %d results in %v (%.2f ms/file)", all, el, float64(el.Microseconds())/1000/files)
	if code != 207 || all < files {
		t.Fatalf("SEARCH = %d with %d results", code, all)
	}
	// A budget for ~20 files: the search stops early, with what it found.
	old := ncSearchBudget
	ncSearchBudget = 20 * 99 * 260 * 210
	t.Cleanup(func() { ncSearchBudget = old })
	code, out = nc("SEARCH", "/remote.php/dav/", body, "Content-Type", "text/xml")
	if n := strings.Count(out, "<d:response>"); code != 207 || n == 0 || n > 25 {
		t.Fatalf("with a small budget: %d with %d results", code, n)
	}
}

// R22: a search stops at its time limit.
func TestSec6SearchTimeout(t *testing.T) {
	e, _, nc := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "a.txt"), []byte("x"))
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	old := ncSearchTimeout
	ncSearchTimeout = time.Nanosecond
	t.Cleanup(func() { ncSearchTimeout = old })
	code, out := nc("SEARCH", "/remote.php/dav/", searchBody(like("%")), "Content-Type", "text/xml")
	if code != 207 || strings.Contains(out, "<d:response>") {
		t.Fatalf("SEARCH past its time = %d %s", code, out)
	}
}

// R22: one search at a time per user; another waits a little, then 429.
func TestSec6SearchOnePerUser(t *testing.T) {
	e, _, nc := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "a.txt"), []byte("x"))
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	old := ncSearchWait
	ncSearchWait = 100 * time.Millisecond
	t.Cleanup(func() { ncSearchWait = old })
	user := fmt.Sprint(userID(t, e, "paulo"))
	if !ncSearchRunning.take(user) {
		t.Fatal("busy")
	}
	code, _ := nc("SEARCH", "/remote.php/dav/", searchBody(like("%")), "Content-Type", "text/xml")
	ncSearchRunning.done(user)
	if code != 429 {
		t.Fatalf("second search = %d", code)
	}
	if code, out := nc("SEARCH", "/remote.php/dav/", searchBody(like("%")), "Content-Type", "text/xml"); code != 207 || !strings.Contains(out, "a.txt") {
		t.Fatalf("search = %d %s", code, out)
	}
}

// A request body of 1 MB of attributes is refused without building them.
func TestSec6SearchBodyAttrs(t *testing.T) {
	_, _, nc := ncEnv(t)
	body := `<d:searchrequest xmlns:d="DAV:" ` + strings.Repeat(`a="" `, (1<<20)/6-100) + `>`
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	code, _ := nc("SEARCH", "/remote.php/dav/", body, "Content-Type", "text/xml")
	runtime.ReadMemStats(&after)
	n := after.TotalAlloc - before.TotalAlloc
	t.Logf("allocated %d MB", n>>20)
	if code != 400 || n > 32<<20 {
		t.Fatalf("SEARCH = %d, allocated %d MB", code, n>>20)
	}
}
