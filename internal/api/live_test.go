package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type liveState struct {
	Session  string
	Doc      string
	Version  int
	Rev      int
	CanWrite bool
	Reset    bool
	Left     bool
	Ok       bool
	Status   string
	Note     string
	Unsaved  bool
	People   []struct {
		Client       string
		Name         string
		Anchor, Head *int
	}
	Updates []struct {
		ClientID string
		Changes  json.RawMessage
	}
}

func liveCall(c *client, method, path string, body any, want int) liveState {
	c.e.t.Helper()
	var s liveState
	if err := json.Unmarshal(c.ok(method, path, body, want), &s); err != nil {
		c.e.t.Fatal(err)
	}
	return s
}

func livePullOf(c *client, session, client string, version, rev int) liveState {
	c.e.t.Helper()
	return liveCall(c, "GET", fmt.Sprintf("/api/live/pull?session=%s&client=%s&version=%d&rev=%d", session, client, version, rev), nil, 200)
}

func livePushOf(c *client, session, client string, version int, changes string, want int) liveState {
	c.e.t.Helper()
	return liveCall(c, "POST", "/api/live/push", map[string]any{"session": session, "client": client, "version": version,
		"updates": []map[string]any{{"clientID": client, "changes": json.RawMessage(changes)}}}, want)
}

// eventually waits up to 3 s for cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestLiveEditing(t *testing.T) {
	e := newEnv(t)
	srvOf(e).live.times = liveTimes{
		tick: 10 * time.Millisecond, saveDelay: 150 * time.Millisecond, saveMax: time.Second, clientTTL: 5 * time.Second,
		pollWait: 300 * time.Millisecond, outsideCheck: 30 * time.Millisecond, versionEvery: time.Hour, giveUp: time.Second,
	}
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	for _, n := range []string{"ana", "bo"} {
		admin.ok("POST", "/api/admin/users", map[string]string{"username": n, "password": "another-long-pw"}, 200)
	}
	grantTo(admin, userID(t, e, "ana"), "media", "notes", "write")
	grantTo(admin, userID(t, e, "bo"), "media", "notes", "read")
	file := filepath.Join(e.disks, "media", "notes", "todo.md")
	writeFile(t, file, []byte("milk\n"))
	ana, bo := loginAs(e, "ana"), loginAs(e, "bo")
	read := func() string { b, _ := os.ReadFile(file); return string(b) }

	// Both open the same session; only ana may change it.
	a := liveCall(ana, "POST", "/api/live/open", map[string]string{"disk": "media", "path": "notes/todo.md", "client": "a1"}, 200)
	b := liveCall(bo, "POST", "/api/live/open", map[string]string{"disk": "media", "path": "notes/todo.md", "client": "b1"}, 200)
	if a.Session == "" || a.Session != b.Session || a.Doc != "milk\n" || !a.CanWrite || b.CanWrite || len(b.People) != 2 {
		t.Fatalf("open: %+v / %+v", a, b)
	}
	// Someone with no access can't open it, or join by session.
	admin.ok("POST", "/api/admin/users", map[string]string{"username": "cy", "password": "another-long-pw"}, 200)
	cy := loginAs(e, "cy")
	cy.ok("POST", "/api/live/open", map[string]string{"disk": "media", "path": "notes/todo.md", "client": "c1"}, 404) // as if it weren't there
	cy.ok("GET", "/api/live/pull?session="+a.Session+"&client=c1&version=0&rev=0", nil, 403)

	// ana adds a line; a push against an old version is refused.
	if s := livePushOf(ana, a.Session, "a1", 0, `[5,[0,"eggs",""]]`, 200); !s.Ok {
		t.Fatalf("push: %+v", s)
	}
	if s := livePushOf(ana, a.Session, "a1", 0, `[5,[0,"x"]]`, 200); s.Ok {
		t.Fatal("stale push accepted")
	}
	livePushOf(ana, a.Session, "a1", 1, `[99,[0,"x"]]`, 400) // doesn't fit the text
	livePushOf(bo, b.Session, "b1", 1, `[10,[0,"x"]]`, 403)  // read-only

	// bo gets it, and the file is saved a moment later.
	p := livePullOf(bo, b.Session, "b1", 0, b.Rev)
	if len(p.Updates) != 1 || p.Updates[0].ClientID != "a1" || p.Version != 1 {
		t.Fatalf("pull: %+v", p)
	}
	eventually(t, "the save", func() bool { return read() == "milk\neggs\n" })
	var versions, edits int
	eventually(t, "the log", func() bool { // written right after the file
		srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'edit' AND path = 'notes/todo.md'`).Scan(&edits)
		return edits > 0
	})
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM versions WHERE path = 'notes/todo.md'`).Scan(&versions)
	if versions != 1 || edits != 1 {
		t.Fatalf("versions %d, edits %d", versions, edits)
	}

	// A pull with nothing new waits, then answers with nothing.
	p = livePullOf(bo, b.Session, "b1", 1, p.Rev)
	if len(p.Updates) != 0 {
		t.Fatalf("idle pull: %+v", p)
	}
	// ana's cursor shows for bo, moved along by later changes.
	liveCall(ana, "POST", "/api/live/cursor", map[string]any{"session": a.Session, "client": "a1", "version": 1, "anchor": 7, "head": 7}, 200)
	livePushOf(ana, a.Session, "a1", 1, `[[2],8]`, 200) // "milk" → "lk"
	p = livePullOf(bo, b.Session, "b1", 1, p.Rev)
	var anaAt *int
	for _, pp := range p.People {
		if pp.Name == "ana" {
			anaAt = pp.Anchor
		}
	}
	if anaAt == nil || *anaAt != 5 {
		t.Fatalf("ana's cursor: %+v", p.People)
	}
	eventually(t, "the second save", func() bool { return read() == "lk\neggs\n" })

	// Changed from outside while nothing is unsaved: everyone opens it again.
	time.Sleep(20 * time.Millisecond)
	writeFile(t, file, []byte("from the network drive\n"))
	eventually(t, "the reset", func() bool { return livePullOf(bo, b.Session, "b1", 2, -1).Reset })
	a = liveCall(ana, "POST", "/api/live/open", map[string]string{"disk": "media", "path": "notes/todo.md", "client": "a1"}, 200)
	if a.Session == b.Session || a.Doc != "from the network drive\n" {
		t.Fatalf("reopen: %+v", a)
	}

	// Changed from outside while something is unsaved: the live text wins,
	// the outside version is kept, and everyone is told.
	livePushOf(ana, a.Session, "a1", 0, `[[4],19]`, 200)
	writeFile(t, file, []byte("also from outside\n"))
	eventually(t, "the note about the outside change", func() bool { return livePullOf(ana, a.Session, "a1", 1, -1).Note != "" })
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM versions WHERE path = 'notes/todo.md'`).Scan(&versions)
	if got := read(); versions != 2 || got != " the network drive\n" {
		t.Fatalf("versions %d, file %q", versions, got)
	}

	// The last one out ends the session; a pull that was on its way
	// doesn't bring them back.
	ana.ok("POST", "/api/live/leave", map[string]string{"session": a.Session, "client": "a1"}, 200)
	if s := livePullOf(ana, a.Session, "a1", 1, -1); !s.Left && !s.Reset { // reset: it ended already
		t.Fatal("a pull after leaving brings the editor back")
	}
	eventually(t, "the end", func() bool {
		srvOf(e).live.mu.Lock()
		defer srvOf(e).live.mu.Unlock()
		return srvOf(e).live.byID[a.Session] == nil
	})

	// Files that aren't plain UTF-8 open in the old editor.
	writeFile(t, filepath.Join(e.disks, "media", "notes", "latin1.txt"), []byte("caf\xe9\n"))
	code, out := ana.do("POST", "/api/live/open", map[string]string{"disk": "media", "path": "notes/latin1.txt", "client": "a1"})
	if code != 415 {
		t.Fatalf("latin1 open = %d %s", code, out)
	}
}
