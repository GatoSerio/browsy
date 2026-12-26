package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/notify"
)

type checkResult struct {
	Status string
	Report struct {
		SourceFiles, Present, NewSince, Missing, Different, Extra, Sampled, ErrorCount int
		SampleBytes                                                                    int64
		MissingList, DifferentList, ExtraList, SampleList                              []string
		Note                                                                           string
	}
}

// treeState sums up a folder (names, sizes, dates, contents) to prove a
// check changed nothing.
func treeState(t *testing.T, root string) string {
	t.Helper()
	h := sha256.New()
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fi, _ := d.Info()
		fmt.Fprintf(h, "%s %d %d %v\n", p, fi.Size(), fi.ModTime().UnixNano(), fi.Mode())
		if fi.Mode().IsRegular() {
			f, _ := os.Open(p)
			io.Copy(h, f)
			f.Close()
		}
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil))
}

func TestBackupCheck(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media, backup := filepath.Join(e.disks, "media"), filepath.Join(e.disks, "backup")
	old := time.Now().Add(-48 * time.Hour)
	for i := 0; i < 30; i++ {
		p := filepath.Join(media, "Photos", fmt.Sprintf("y%d", i%3), fmt.Sprintf("img%02d.jpg", i))
		writeFile(t, p, []byte(strings.Repeat(fmt.Sprint(i), 100+i)))
		os.Chtimes(p, old.Add(time.Duration(i)*time.Minute), old.Add(time.Duration(i)*time.Minute))
	}
	time.Sleep(1100 * time.Millisecond) // the files' change times are before the copy

	var c struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/copies", map[string]any{"name": "Photos", "srcDisk": "media", "srcPath": "Photos",
		"dstDisk": "backup", "dstPath": "copies/Photos", "mode": "mirror"}, 200), &c)
	id := itoa(c.ID)
	admin.ok("POST", "/api/admin/copies/"+id+"/run", nil, 202)
	admin.waitJobs()

	check := func() checkResult {
		t.Helper()
		before := treeState(t, media) + treeState(t, backup)
		admin.ok("POST", "/api/admin/copies/"+id+"/check", nil, 202)
		admin.waitJobs()
		if after := treeState(t, media) + treeState(t, backup); after != before {
			t.Fatal("the check changed files")
		}
		var list []struct {
			LastCheck *checkResult
			Checking  bool
		}
		json.Unmarshal(admin.ok("GET", "/api/admin/copies", nil, 200), &list)
		if len(list) != 1 || list[0].LastCheck == nil || list[0].Checking {
			t.Fatalf("list: %+v", list)
		}
		return *list[0].LastCheck
	}

	// A matching copy passes; every file is sampled (small set).
	r := check()
	if r.Status != "ok" || r.Report.SourceFiles != 30 || r.Report.Present != 30 || r.Report.Sampled != 30 || r.Report.Missing+r.Report.Different+r.Report.Extra != 0 {
		t.Fatalf("matching copy: %+v", r)
	}

	// The sample is bounded: the newest files, some at random, and a byte budget.
	saved := checkCopyLimits
	checkCopyLimits = checkLimits{Newest: 3, Random: 4, MaxBytes: 1 << 20}
	r = check()
	if r.Status != "ok" || r.Report.Sampled != 7 || r.Report.Present != 30 {
		t.Fatalf("bounded sample: %+v", r)
	}
	for _, newest := range []string{"y2/img29.jpg", "y1/img28.jpg", "y0/img27.jpg"} {
		if !strings.Contains(strings.Join(r.Report.SampleList[:3], ","), newest) {
			t.Fatalf("newest files not sampled first: %v", r.Report.SampleList)
		}
	}
	checkCopyLimits = checkLimits{Newest: 30, Random: 0, MaxBytes: 500}
	if r = check(); r.Report.SampleBytes > 500 || r.Report.Sampled == 0 {
		t.Fatalf("byte budget: %+v", r)
	}
	checkCopyLimits = saved

	// Bit rot on the copy: same size and date, other contents.
	rotten := filepath.Join(backup, "copies", "Photos", "y1", "img04.jpg")
	fi, _ := os.Stat(rotten)
	b, _ := os.ReadFile(rotten)
	b[10] ^= 0xff
	os.WriteFile(rotten, b, 0o644)
	os.Chtimes(rotten, fi.ModTime(), fi.ModTime())
	r = check()
	if r.Status != "problems" || r.Report.Different != 1 || !strings.Contains(r.Report.DifferentList[0], "y1/img04.jpg: the contents differ") {
		t.Fatalf("changed file: %+v", r)
	}

	// A file missing from the copy, and one only on the copy (a mirror).
	os.Remove(filepath.Join(backup, "copies", "Photos", "y0", "img00.jpg"))
	writeFile(t, filepath.Join(backup, "copies", "Photos", "stray.txt"), []byte("x"))
	r = check()
	if r.Report.Missing != 1 || r.Report.MissingList[0] != "y0/img00.jpg" || r.Report.Extra != 1 || r.Report.ExtraList[0] != "stray.txt" {
		t.Fatalf("missing/extra: %+v", r)
	}

	// A file added to the original after the copy is the next copy's job.
	writeFile(t, filepath.Join(media, "Photos", "new.jpg"), []byte("new"))
	if r = check(); r.Report.NewSince != 1 || r.Report.Missing != 1 {
		t.Fatalf("new since: %+v", r)
	}

	// The weekly round: checks, then alerts (no email set up here).
	var mu sync.Mutex
	var got []string
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, r.Header.Get("Title")+"|"+string(b))
		mu.Unlock()
	}))
	defer ntfy.Close()
	srv := srvOf(e)
	set := notify.Defaults()
	set.NtfyURL = ntfy.URL + "/t"
	srv.Notify.Save(context.Background(), set)
	res := srv.backupCheckRound(context.Background())
	if len(res) != 1 || res[0].Check.Status != "problems" || !res[0].Check.Scheduled {
		t.Fatalf("round: %+v", res)
	}
	mu.Lock()
	if len(got) != 1 || !strings.Contains(got[0], "1 copy needs a look") || !strings.Contains(got[0], "y0/img00.jpg") {
		t.Fatalf("alert: %q", got)
	}
	mu.Unlock()

	// The backup disk is unplugged: nothing is read, the check says so.
	os.Rename(backup, filepath.Join(filepath.Dir(e.disks), "unplugged"))
	r = check()
	if r.Status != "unavailable" || !strings.Contains(r.Report.Note, "not connected") {
		t.Fatalf("unplugged: %+v", r)
	}
	rep0 := r.Report0()
	_, body, bad := backupReport([]roundResult{{Job: &copyJob{Name: "Photos", SrcDisk: "media", DstDisk: "backup"}, Check: &copyCheck{Status: "unavailable", Report: &rep0}}}, "")
	if bad != 1 || !strings.Contains(body, "Not checked") {
		t.Fatalf("report: %d %q", bad, body)
	}

	// Only ten checks are kept per copy; deleting the copy deletes them.
	for i := 0; i < 3; i++ {
		check()
	}
	var n int
	srv.DB.QueryRow(`SELECT COUNT(*) FROM copy_checks`).Scan(&n)
	if n != 10 {
		t.Fatalf("checks kept: %d", n)
	}
	admin.ok("DELETE", "/api/admin/copies/"+id, nil, 200)
	srv.DB.QueryRow(`SELECT COUNT(*) FROM copy_checks`).Scan(&n)
	if n != 0 {
		t.Fatalf("checks left: %d", n)
	}
}

// Report0 turns the test's view of a report back into the server's.
func (r checkResult) Report0() checkReport {
	return checkReport{Note: r.Report.Note}
}

// With mounts required, disks that are not mount points are never read.
func TestBackupCheckNotMounted(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.RequireMount = true })
	srv := srvOf(e)
	writeFile(t, filepath.Join(e.disks, "media", "a.txt"), []byte("a"))
	cj := &copyJob{ID: 1, Name: "x", SrcDisk: "media", DstDisk: "backup", Mode: "mirror"}
	rep, err := srv.checkCopy(context.Background(), cj, checkCopyLimits, nil)
	if st := checkStatus(rep, err); st != "unavailable" || rep.SourceFiles != 0 {
		t.Fatalf("status %s: %+v", st, rep)
	}
}
