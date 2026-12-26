package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveTools(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	media := filepath.Join(e.disks, "media")
	os.MkdirAll(filepath.Join(media, "trip", "day1"), 0o755)
	os.WriteFile(filepath.Join(media, "trip", "notes.md"), []byte("# Trip\n"), 0o644)
	os.WriteFile(filepath.Join(media, "trip", "day1", "a.jpg"), []byte("jpegdata"), 0o644)

	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			var created struct{ Name string }
			json.Unmarshal(admin.ok("POST", "/api/archive/create", map[string]any{"disk": "media", "dir": "", "names": []string{"trip"}, "format": format}, 202), &created)
			admin.waitJobs()
			if created.Name != "trip."+format {
				t.Fatalf("name = %q", created.Name)
			}
			if _, err := os.Stat(filepath.Join(media, created.Name)); err != nil {
				t.Fatal("archive not written:", err)
			}
			if des, _ := os.ReadDir(filepath.Join(media, ".browsy-tmp")); len(des) != 0 {
				t.Errorf("temp files left: %d", len(des))
			}

			var list struct {
				Entries []struct {
					Name  string
					IsDir bool
				}
				Files int
			}
			json.Unmarshal(admin.ok("GET", "/api/archive/list?"+q("media", created.Name), nil, 200), &list)
			if list.Files != 2 || len(list.Entries) != 4 {
				t.Fatalf("list = %+v", list)
			}
			if raw := admin.ok("GET", "/api/archive/raw?"+q("media", created.Name)+"&entry=trip/notes.md", nil, 200); string(raw) != "# Trip\n" {
				t.Fatalf("raw = %q", raw)
			}
			admin.ok("GET", "/api/archive/raw?"+q("media", created.Name)+"&entry=../x", nil, 400)
			admin.ok("GET", "/api/archive/raw?"+q("media", created.Name)+"&entry=trip/nope", nil, 404)

			var ex struct{ Folder string }
			json.Unmarshal(admin.ok("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": created.Name}, 202), &ex)
			admin.waitJobs()
			// "trip" exists already, so it goes to "trip (1)".
			if ex.Folder != "trip (1)" {
				t.Fatalf("folder = %q", ex.Folder)
			}
			if b, _ := os.ReadFile(filepath.Join(media, ex.Folder, "trip", "day1", "a.jpg")); string(b) != "jpegdata" {
				t.Fatalf("extracted %q", b)
			}
			os.RemoveAll(filepath.Join(media, ex.Folder))
			os.Remove(filepath.Join(media, created.Name))
		})
	}

	admin.ok("POST", "/api/archive/list?"+q("media", "trip/notes.md"), nil, 405)
	admin.ok("GET", "/api/archive/list?"+q("media", "trip/notes.md"), nil, 415)
	admin.ok("POST", "/api/archive/create", map[string]any{"disk": "media", "dir": "", "names": []string{"trip"}, "format": "rar"}, 400)
	admin.ok("POST", "/api/archive/create", map[string]any{"disk": "media", "dir": "", "names": []string{"../x"}, "format": "zip"}, 400)

	// Properties and checksum.
	var st struct {
		IsDir       bool
		Size, Files int64
		Dirs        int64
		Complete    bool
	}
	json.Unmarshal(admin.ok("GET", "/api/fs/stat?"+q("media", "trip"), nil, 200), &st)
	if !st.IsDir || st.Files != 2 || st.Dirs != 1 || st.Size != int64(len("# Trip\n")+len("jpegdata")) || !st.Complete {
		t.Fatalf("stat = %+v", st)
	}
	var sum struct{ SHA256 string }
	json.Unmarshal(admin.ok("GET", "/api/fs/checksum?"+q("media", "trip/notes.md"), nil, 200), &sum)
	want := sha256.Sum256([]byte("# Trip\n"))
	if sum.SHA256 != hex.EncodeToString(want[:]) {
		t.Fatalf("sha256 = %s", sum.SHA256)
	}
	admin.ok("GET", "/api/fs/checksum?"+q("media", "trip"), nil, 400)

	// Read-only users can look inside but not extract or compress.
	admin.ok("POST", "/api/archive/create", map[string]any{"disk": "media", "dir": "", "names": []string{"trip"}, "format": "zip"}, 202)
	admin.waitJobs()
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-password", "role": "user"}, 200)
	var users []struct {
		ID       int64
		Username string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "ana" {
			admin.ok("PUT", "/api/admin/users/"+itoa(u.ID)+"/permissions", map[string]string{"media": "read"}, 200)
		}
	}
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	ana.ok("GET", "/api/archive/list?"+q("media", "trip.zip"), nil, 200)
	if out := ana.ok("POST", "/api/archive/extract", map[string]any{"disk": "media", "path": "trip.zip"}, 403); !strings.Contains(string(out), "read-only") {
		t.Fatalf("extract by reader: %s", out)
	}
	ana.ok("POST", "/api/archive/create", map[string]any{"disk": "media", "dir": "", "names": []string{"trip"}, "format": "zip"}, 403)
}
