package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type syncResp struct {
	code int
	body []byte
	etag string
}

func syncReq(t *testing.T, e *env, token, method, path, body string, headers ...string) syncResp {
	t.Helper()
	var rd io.Reader
	if body != "" || method == "PUT" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, e.ts.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return syncResp{res.StatusCode, out, res.Header.Get("ETag")}
}

type syncEntryJSON struct {
	ID    int64
	Disk  string
	Path  string
	IsDir bool
	Size  int64
	ETag  string
}

type syncChange struct {
	Seq            int64
	Op, Disk, Path string
	OldPath        string
	ID             int64
	IsDir          bool
	ETag           string
}

func TestSyncAPI(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "Docs", "a.txt"), []byte("hello"))
	writeFile(t, filepath.Join(e.disks, "backup", "b.txt"), []byte("bee"))
	srv := srvOf(e)
	for _, d := range []string{"media", "backup", "private"} {
		srv.Index.ScanDisk(context.Background(), d)
	}
	var ap struct{ Password string }
	json.Unmarshal(admin.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Desktop"}, 201), &ap)
	tok := ap.Password
	do := func(method, path, body string, headers ...string) syncResp {
		t.Helper()
		return syncReq(t, e, tok, method, path, body, headers...)
	}

	// Auth: bad token, no token, then a good one (no X-Browsy header needed).
	if r := syncReq(t, e, "nope-nope", "GET", "/api/sync/info", ""); r.code != 401 {
		t.Fatalf("bad token: %d", r.code)
	}
	if r := syncReq(t, e, "", "GET", "/api/sync/info", ""); r.code != 401 {
		t.Fatalf("no token: %d", r.code)
	}
	r := do("GET", "/api/sync/info", "")
	var info struct {
		APIVersion int
		Cursor     int64
		Disks      []struct{ Name, Access string }
	}
	json.Unmarshal(r.body, &info)
	if r.code != 200 || info.APIVersion != 1 || len(info.Disks) != 3 || info.Disks[0].Access != "write" {
		t.Fatalf("info: %d %s", r.code, r.body)
	}
	// A session works too (the web app could use it).
	if code, _ := admin.do("GET", "/api/sync/info", nil); code != 200 {
		t.Fatalf("session: %d", code)
	}

	// Full listing.
	r = do("GET", "/api/sync/list?disk=media", "")
	var list struct {
		Cursor   int64
		Complete bool
		Entries  []syncEntryJSON
		More     bool
	}
	json.Unmarshal(r.body, &list)
	if r.code != 200 || !list.Complete || len(list.Entries) != 3 || list.More || list.Cursor != info.Cursor {
		t.Fatalf("list: %d %s", r.code, r.body)
	}
	var aID int64
	var aTag string
	for _, en := range list.Entries {
		if en.Path == "Docs/a.txt" {
			aID, aTag = en.ID, en.ETag
		}
	}
	if aID == 0 || !strings.HasPrefix(aTag, `W/"`) {
		t.Fatalf("entry: %+v", list.Entries)
	}
	cursor := list.Cursor

	// Download by ID, with a strong ETag and 304.
	r = do("GET", fmt.Sprintf("/api/sync/file?id=%d", aID), "")
	if r.code != 200 || string(r.body) != "hello" || !strings.HasPrefix(r.etag, `"`) {
		t.Fatalf("download: %d %q %q", r.code, r.body, r.etag)
	}
	strong := r.etag
	if r := do("GET", fmt.Sprintf("/api/sync/file?id=%d", aID), "", "If-None-Match", strong); r.code != 304 {
		t.Fatalf("304: %d", r.code)
	}

	// Writes need a precondition.
	if r := do("PUT", "/api/sync/file?disk=media&path=Docs/a.txt", "x"); r.code != 428 {
		t.Fatalf("blind write: %d", r.code)
	}
	// Create-only on an existing file conflicts.
	if r := do("PUT", "/api/sync/file?disk=media&path=Docs/a.txt", "x", "If-None-Match", "*"); r.code != 412 {
		t.Fatalf("create over existing: %d", r.code)
	}
	// Update with the version we have (weak tag from the listing works).
	r = do("PUT", "/api/sync/file?disk=media&path=Docs/a.txt", "hello v2", "If-Match", aTag)
	var put syncEntryJSON
	json.Unmarshal(r.body, &put)
	if r.code != 200 || put.ID != aID || put.Size != 8 || put.ETag == strong {
		t.Fatalf("update: %d %s", r.code, r.body)
	}
	// Another device still holding the old version is refused, and told the new tag.
	r = do("PUT", "/api/sync/file?disk=media&path=Docs/a.txt", "stale", "If-Match", strong)
	if r.code != 412 || r.etag != put.ETag {
		t.Fatalf("stale update: %d %s %q", r.code, r.body, r.etag)
	}
	got, _ := os.ReadFile(filepath.Join(e.disks, "media", "Docs", "a.txt"))
	if string(got) != "hello v2" {
		t.Fatalf("content %q", got)
	}

	// Create with a modification time; parent must exist.
	if r := do("PUT", "/api/sync/file?disk=media&path=Nope/x.txt", "x", "If-None-Match", "*"); r.code != 409 {
		t.Fatalf("missing parent: %d", r.code)
	}
	r = do("POST", "/api/sync/mkdir", `{"disk":"media","path":"New/Deep"}`)
	if r.code != 200 {
		t.Fatalf("mkdir: %d %s", r.code, r.body)
	}
	r = do("PUT", "/api/sync/file?disk=media&path=New/Deep/n.txt", "new", "If-None-Match", "*", "X-Browsy-Mtime", "1700000000000")
	var created syncEntryJSON
	json.Unmarshal(r.body, &created)
	if r.code != 201 || created.ID == 0 {
		t.Fatalf("create: %d %s", r.code, r.body)
	}
	if st, _ := os.Stat(filepath.Join(e.disks, "media", "New", "Deep", "n.txt")); st.ModTime().Unix() != 1700000000 {
		t.Fatalf("mtime %v", st.ModTime())
	}

	// Move keeps the ID, across folders and across disks.
	r = do("POST", "/api/sync/move", `{"disk":"media","path":"New/Deep/n.txt","toPath":"Docs/renamed.txt"}`)
	var moved syncEntryJSON
	json.Unmarshal(r.body, &moved)
	if r.code != 200 || moved.ID != created.ID || moved.Path != "Docs/renamed.txt" {
		t.Fatalf("move: %d %s", r.code, r.body)
	}
	if r := do("POST", "/api/sync/move", `{"disk":"media","path":"Docs/renamed.txt","toDisk":"backup","toPath":"b.txt"}`); r.code != 409 {
		t.Fatalf("move onto existing: %d", r.code)
	}
	r = do("POST", "/api/sync/move", `{"disk":"media","path":"Docs/renamed.txt","toDisk":"backup","toPath":"renamed.txt"}`)
	json.Unmarshal(r.body, &moved)
	if r.code != 200 || moved.ID != created.ID || moved.Disk != "backup" {
		t.Fatalf("move across disks: %d %s", r.code, r.body)
	}

	// Delete with a stale tag fails; with none it goes to the trash.
	if r := do("DELETE", "/api/sync/file?disk=media&path=Docs/a.txt", "", "If-Match", strong); r.code != 412 {
		t.Fatalf("stale delete: %d", r.code)
	}
	if r := do("DELETE", "/api/sync/file?disk=backup&path=b.txt", ""); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	srv.Index.RefreshDir(context.Background(), "backup", "")

	// The feed shows it all, in order, with IDs.
	r = do("GET", fmt.Sprintf("/api/sync/changes?cursor=%d", cursor), "")
	var feed struct {
		Changes []syncChange
		Cursor  int64
		More    bool
	}
	json.Unmarshal(r.body, &feed)
	var ops []string
	for _, c := range feed.Changes {
		ops = append(ops, c.Op+" "+c.Disk+":"+c.Path)
	}
	want := []string{
		"update media:Docs/a.txt",
		"create media:New", "create media:New/Deep",
		"create media:New/Deep/n.txt",
		"move media:Docs/renamed.txt",
		"move backup:renamed.txt",
		"delete backup:b.txt",
	}
	if r.code != 200 || strings.Join(ops, "|") != strings.Join(want, "|") {
		t.Fatalf("feed: %d\n%v\nwant\n%v", r.code, ops, want)
	}
	for _, c := range feed.Changes[3:6] {
		if c.ID != created.ID {
			t.Fatalf("id changed in feed: %+v", feed.Changes)
		}
	}
	// Caught up: an empty page with the same cursor; waiting returns when something changes.
	r = do("GET", fmt.Sprintf("/api/sync/changes?cursor=%d", feed.Cursor), "")
	json.Unmarshal(r.body, &feed)
	if len(feed.Changes) != 0 {
		t.Fatalf("caught up: %s", r.body)
	}
	done := make(chan syncResp)
	go func() { done <- do("GET", fmt.Sprintf("/api/sync/changes?cursor=%d&wait=10", feed.Cursor), "") }()
	writeFile(t, filepath.Join(e.disks, "media", "late.txt"), []byte("late"))
	srv.Index.RefreshDir(context.Background(), "media", "")
	r = <-done
	if !strings.Contains(string(r.body), "late.txt") {
		t.Fatalf("long poll: %s", r.body)
	}

	// An expired cursor asks for a full listing.
	srv.Index.PruneChanges(context.Background(), 0, 0)
	if r := do("GET", "/api/sync/changes?cursor=1", ""); r.code != 410 {
		t.Fatalf("expired cursor: %d", r.code)
	}

	// A read-only user can read and follow the feed but not write; other disks stay hidden.
	var ana struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "ana", "password": "another-password", "role": "user"}, 200), &ana)
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", ana.ID), map[string]string{"media": "read"}, 200)
	anaC := e.client()
	anaC.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	var anaAP struct{ Password string }
	json.Unmarshal(anaC.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Mac"}, 201), &anaAP)
	ar := func(method, path, body string, headers ...string) syncResp {
		return syncReq(t, e, anaAP.Password, method, path, body, headers...)
	}
	r = ar("GET", "/api/sync/info", "")
	json.Unmarshal(r.body, &info)
	if len(info.Disks) != 1 || info.Disks[0].Access != "read" {
		t.Fatalf("ana info: %s", r.body)
	}
	if r := ar("PUT", "/api/sync/file?disk=media&path=x.txt", "x", "If-None-Match", "*"); r.code != 403 {
		t.Fatalf("ana write: %d", r.code)
	}
	if r := ar("GET", "/api/sync/list?disk=backup", ""); r.code != 404 {
		t.Fatalf("ana other disk: %d", r.code)
	}
	if r := ar("GET", fmt.Sprintf("/api/sync/file?id=%d", created.ID), ""); r.code != 404 {
		t.Fatalf("ana file on other disk by id: %d", r.code)
	}
	writeFile(t, filepath.Join(e.disks, "backup", "hidden.txt"), []byte("h"))
	writeFile(t, filepath.Join(e.disks, "media", "seen.txt"), []byte("s"))
	_, floor, _ := srv.Index.Cursor(context.Background())
	srv.Index.RefreshDir(context.Background(), "backup", "")
	srv.Index.RefreshDir(context.Background(), "media", "")
	r = ar("GET", "/api/sync/changes?cursor="+url.QueryEscape(fmt.Sprint(floor)), "")
	if !strings.Contains(string(r.body), "seen.txt") || strings.Contains(string(r.body), "hidden.txt") {
		t.Fatalf("ana feed: %s", r.body)
	}

	// Renames and moves made in the web app keep IDs too.
	admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "Docs", "from": "a.txt", "to": "a2.txt"}, 200)
	if en, err := srv.Index.Lookup(context.Background(), 0, "media", "Docs/a2.txt"); err != nil || en.ID != aID {
		t.Fatalf("web rename: %v %+v", err, en)
	}
	admin.ok("POST", "/api/fs/transfer", map[string]any{"op": "move", "disk": "media", "dir": "Docs", "names": []string{"a2.txt"}, "destDisk": "media", "destDir": "New"}, 202)
	waitFor(t, func() bool {
		en, err := srv.Index.Lookup(context.Background(), 0, "media", "New/a2.txt")
		return err == nil && en.ID == aID
	})

	// Revoking the device token locks it out.
	var aps []struct{ ID int64 }
	json.Unmarshal(admin.ok("GET", "/api/me/app-passwords", nil, 200), &aps)
	admin.ok("DELETE", fmt.Sprintf("/api/me/app-passwords/%d", aps[0].ID), nil, 200)
	if r := do("GET", "/api/sync/info", ""); r.code != 401 {
		t.Fatalf("revoked: %d", r.code)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for range 100 {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out")
}
