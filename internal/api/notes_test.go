package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestNotes(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	write := func(rel, text string) {
		p := filepath.Join(media, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Notes/.notes", "")
	write("Notes/Index.md", "# Index\nStart at [[Garden]] or [[projects/plan|the plan]].\n")
	write("Notes/Garden.md", "# Garden\nTomatoes. Back to [[index]].\n")
	write("Notes/projects/Plan.md", "Plan for the [[Garden#Beds]].\n```\n[[Garden]] in code\n```\n")
	write("Notes/projects/.hidden/Secret.md", "[[Garden]]")
	write("Notes/private/Diary.md", "Today [[Garden]] again, and [[Garden|twice]] on one line.\n")
	write("Notes/private/Other.txt", "[[Garden]]")
	write("Notes/Loose.md", "No links.")
	write("Loose/Alone.md", "[[Other]]")
	write("Loose/Other.md", "")
	write("Loose/sub/Deep.md", "[[Alone]]")
	os.Symlink(filepath.Join(media, "Loose"), filepath.Join(media, "Notes", "linked"))

	type listRes struct {
		Root, Note string
		Marker     bool
		Notes      []struct{ Path, Name string }
	}
	list := func(c *client, p string) listRes {
		var l listRes
		json.Unmarshal(c.ok("GET", "/api/notes?"+q("media", p), nil, 200), &l)
		return l
	}
	paths := func(l listRes) []string {
		var out []string
		for _, n := range l.Notes {
			out = append(out, n.Path)
		}
		sort.Strings(out)
		return out
	}
	type blRes struct {
		Backlinks []struct {
			Path  string
			Lines []struct {
				Line int
				Text string
			}
		}
	}
	backlinks := func(c *client, p string) blRes {
		var b blRes
		json.Unmarshal(c.ok("GET", "/api/notes/backlinks?"+q("media", p), nil, 200), &b)
		return b
	}

	// The marker makes Notes the root, from a note deep inside too.
	l := list(admin, "Notes/projects/Plan.md")
	if l.Root != "Notes" || !l.Marker || l.Note != "projects/Plan.md" {
		t.Fatalf("root %+v", l)
	}
	want := []string{"Garden.md", "Index.md", "Loose.md", "private/Diary.md", "projects/Plan.md"}
	if got := paths(l); !reflect.DeepEqual(got, want) {
		t.Fatalf("notes = %v, want %v", got, want)
	}
	// Without a marker, the note's own folder and those inside it.
	l = list(admin, "Loose/Alone.md")
	if l.Root != "Loose" || l.Marker || !reflect.DeepEqual(paths(l), []string{"Alone.md", "Other.md", "sub/Deep.md"}) {
		t.Fatalf("loose %+v", l)
	}
	if l = list(admin, "Notes"); l.Root != "Notes" || l.Note != "" {
		t.Fatalf("folder %+v", l)
	}
	admin.ok("GET", "/api/notes?"+q("media", "Notes/private/Other.txt"), nil, 400)
	admin.ok("GET", "/api/notes?"+q("media", "Notes/missing.md"), nil, 404)
	admin.ok("GET", "/api/notes?"+q("media", "../x.md"), nil, 404) // stays inside the disk

	b := backlinks(admin, "Notes/Garden.md")
	var from []string
	for _, x := range b.Backlinks {
		from = append(from, x.Path)
	}
	sort.Strings(from)
	if !reflect.DeepEqual(from, []string{"Index.md", "private/Diary.md", "projects/Plan.md"}) {
		t.Fatalf("backlinks = %+v", b)
	}
	for _, x := range b.Backlinks {
		if len(x.Lines) != 1 {
			t.Errorf("%s: lines %+v", x.Path, x.Lines)
		}
		if x.Path == "Index.md" && (x.Lines[0].Line != 2 || !strings.Contains(x.Lines[0].Text, "[[Garden]]")) {
			t.Errorf("index line %+v", x.Lines)
		}
	}
	if b := backlinks(admin, "Notes/projects/Plan.md"); len(b.Backlinks) != 1 || b.Backlinks[0].Path != "Index.md" {
		t.Fatalf("plan backlinks %+v", b)
	}
	if b := backlinks(admin, "Loose/sub/Deep.md"); len(b.Backlinks) != 0 {
		t.Fatalf("deep backlinks %+v", b)
	}
	// Edits are seen (the cache follows the file).
	write("Notes/Loose.md", "Now about the [[GARDEN.md]].")
	os.Chtimes(filepath.Join(media, "Notes/Loose.md"), timeNowPlus(), timeNowPlus())
	if b := backlinks(admin, "Notes/Garden.md"); len(b.Backlinks) != 4 {
		t.Fatalf("after edit %+v", b)
	}
	admin.ok("GET", "/api/notes/backlinks?"+q("media", "Notes"), nil, 400)

	// Someone who may read Notes but not Notes/private never sees its notes.
	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password"}, 200), &kid)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Notes", "access": "read"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Notes/private", "access": "none"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Notes/Loose.md", "access": "none"}, 200)
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)
	l = list(c, "Notes/Garden.md")
	if !reflect.DeepEqual(paths(l), []string{"Garden.md", "Index.md", "projects/Plan.md"}) {
		t.Fatalf("kid notes = %v", paths(l))
	}
	b = backlinks(c, "Notes/Garden.md")
	for _, x := range b.Backlinks {
		if strings.HasPrefix(x.Path, "private/") || x.Path == "Loose.md" {
			t.Fatalf("kid sees %s", x.Path)
		}
	}
	if len(b.Backlinks) != 2 {
		t.Fatalf("kid backlinks %+v", b)
	}
	c.ok("GET", "/api/notes?"+q("media", "Notes/private/Diary.md"), nil, 404)
	c.ok("GET", "/api/notes/backlinks?"+q("media", "Notes/private/Diary.md"), nil, 404)
	c.ok("GET", "/api/notes?"+q("media", "Loose/Alone.md"), nil, 404)

	// A root above what the person can read is never used: with read on
	// Notes/projects only, the marker in Notes isn't looked at.
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Notes", "access": "none"}, 200)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Notes/projects", "access": "read"}, 200)
	if l = list(c, "Notes/projects/Plan.md"); l.Root != "Notes/projects" || l.Marker || !reflect.DeepEqual(paths(l), []string{"Plan.md"}) {
		t.Fatalf("kid narrow %+v", l)
	}
	e.client().ok("GET", "/api/notes?"+q("media", "Notes"), nil, 401)
}

func TestSaveNew(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	os.MkdirAll(filepath.Join(media, "Docs"), 0o755)
	os.WriteFile(filepath.Join(media, "Docs", "a (edited).pdf"), []byte("old"), 0o644)

	save := func(c *client, dir, name string, body []byte) (int, string) {
		code, out := c.do("POST", "/api/fs/save-new?disk=media&dir="+dir+"&name="+name, body)
		var r struct{ Name string }
		json.Unmarshal(out, &r)
		return code, r.Name
	}
	code, name := save(admin, "Docs", "a%20(edited).pdf", []byte("%PDF-new"))
	if code != 200 || name != "a (edited) (1).pdf" {
		t.Fatalf("save = %d %q", code, name)
	}
	if b, _ := os.ReadFile(filepath.Join(media, "Docs", "a (edited).pdf")); string(b) != "old" {
		t.Fatal("existing file was replaced")
	}
	if b, _ := os.ReadFile(filepath.Join(media, "Docs", name)); string(b) != "%PDF-new" {
		t.Fatalf("saved %q", b)
	}
	if code, _ := save(admin, "Docs", "b.pdf", []byte("x")); code != 200 {
		t.Fatal(code)
	}
	for _, bad := range []string{"..%2Fx.pdf", ".browsy-trash", "", ".hidden"} {
		if code, _ := save(admin, "Docs", bad, []byte("x")); code != 400 {
			t.Errorf("name %q: %d", bad, code)
		}
	}
	// ".." stays inside the disk.
	save(admin, "..", "x.pdf", []byte("x"))
	if _, err := os.Stat(filepath.Join(e.disks, "x.pdf")); err == nil {
		t.Error("saved outside the disk")
	}
	if code, _ := save(admin, "escape", "x.pdf", []byte("x")); code == 200 {
		t.Errorf("through a link out of the disk: %d", code)
	}
	if code, _ := save(admin, ".browsy-versions", "x.pdf", []byte("x")); code != 404 {
		t.Errorf("internal: %d", code)
	}

	// Read-only people can't save.
	var kid struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "kid", "password": "another-password"}, 200), &kid)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": kid.ID, "disk": "media", "path": "Docs", "access": "read"}, 200)
	c := e.client()
	c.ok("POST", "/api/auth/login", map[string]string{"username": "kid", "password": "another-password"}, 200)
	if code, _ := save(c, "Docs", "k.pdf", []byte("x")); code != 403 {
		t.Errorf("read-only: %d", code)
	}
	if _, err := os.Stat(filepath.Join(media, "Docs", "k.pdf")); err == nil {
		t.Error("read-only save landed")
	}
	if code, _ := save(e.client(), "Docs", "k.pdf", []byte("x")); code != 401 {
		t.Errorf("anonymous: %d", code)
	}
}

func timeNowPlus() time.Time { return time.Now().Add(2 * time.Second) }
