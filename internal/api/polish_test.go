package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFile(t *testing.T, p string, data []byte) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func docx(t *testing.T, text string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("word/document.xml")
	fmt.Fprintf(w, `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>%s</w:t></w:r></w:p></w:body></w:document>`, text)
	zw.Close()
	return buf.Bytes()
}

func TestShares(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "a.txt"), []byte("hello trip"))
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "sub", "b.txt"), []byte("deeper"))
	writeFile(t, filepath.Join(e.disks, "media", "other.txt"), []byte("not shared"))
	os.Symlink(filepath.Join(e.disks, "media", "other.txt"), filepath.Join(e.disks, "media", "Trip", "link.txt"))

	var sh struct {
		ID    int64
		Token string
		IsDir bool
	}
	admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "nope"}, 404)
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Trip"}, 201), &sh)
	if len(sh.Token) < 20 || !sh.IsDir {
		t.Fatalf("share: %+v", sh)
	}

	anon := e.client()
	base := "/api/s/" + sh.Token
	var info struct {
		Name     string
		IsDir    bool
		Unlocked bool
	}
	json.Unmarshal(anon.ok("GET", base, nil, 200), &info)
	if info.Name != "Trip" || !info.IsDir || !info.Unlocked {
		t.Fatalf("info: %+v", info)
	}
	var list struct{ Entries []struct{ Name string } }
	json.Unmarshal(anon.ok("GET", base+"/list?path=", nil, 200), &list)
	names := []string{}
	for _, e := range list.Entries {
		names = append(names, e.Name)
	}
	// The symlink leads outside the shared folder, so it is hidden.
	if strings.Join(names, ",") != "a.txt,sub" {
		t.Fatalf("list: %v", names)
	}
	if got := anon.ok("GET", base+"/raw?path=sub/b.txt", nil, 200); string(got) != "deeper" {
		t.Fatalf("raw: %q", got)
	}
	for _, p := range []string{"../other.txt", "link.txt", "../../secret.txt", "/../other.txt"} {
		if code, out := anon.do("GET", base+"/raw?path="+p, nil); code == 200 {
			t.Fatalf("escaped with %q: %s", p, out)
		}
	}
	anon.ok("GET", base+"/zip", nil, 200)
	anon.ok("GET", "/api/s/AAAAAAAAAAAAAAAAAAAAAAAA", nil, 404)

	// Password-protected file share.
	var sh2 struct {
		ID    int64
		Token string
	}
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "other.txt", "password": "open sesame", "expiresDays": 7}, 201), &sh2)
	b2 := "/api/s/" + sh2.Token
	json.Unmarshal(anon.ok("GET", b2, nil, 200), &info)
	if info.Unlocked {
		t.Fatal("locked share reported unlocked")
	}
	anon.ok("GET", b2+"/raw", nil, 401)
	anon.ok("POST", b2+"/unlock", map[string]string{"password": "wrong"}, 401)
	anon.ok("POST", b2+"/unlock", map[string]string{"password": "open sesame"}, 200)
	if got := anon.ok("GET", b2+"/raw?download=1", nil, 200); string(got) != "not shared" {
		t.Fatalf("unlocked raw: %q", got)
	}
	// A file share has no inside.
	anon.ok("GET", b2+"/raw?path=x", nil, 404)
	// The unlock cookie of one share does not open another.
	other := e.client()
	other.ok("GET", b2+"/raw", nil, 401)

	// Listing, revoking, deleting.
	var mine []struct {
		ID        int64
		Downloads int64
		Revoked   bool
	}
	json.Unmarshal(admin.ok("GET", "/api/shares", nil, 200), &mine)
	if len(mine) != 2 || mine[0].ID != sh2.ID || mine[0].Downloads != 1 {
		t.Fatalf("mine: %+v", mine)
	}
	admin.ok("PATCH", fmt.Sprintf("/api/shares/%d", sh.ID), map[string]bool{"revoked": true}, 200)
	anon.ok("GET", base+"/list?path=", nil, 404)
	admin.ok("PATCH", fmt.Sprintf("/api/shares/%d", sh.ID), map[string]bool{"revoked": false}, 200)
	anon.ok("GET", base+"/list?path=", nil, 200)

	// Another user's shares are not theirs to manage, and a share stops
	// working when its owner loses access.
	var ana struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "ana", "password": "another-password", "role": "user"}, 200), &ana)
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", ana.ID), map[string]string{"media": "read"}, 200)
	anaC := e.client()
	anaC.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	anaC.ok("DELETE", fmt.Sprintf("/api/shares/%d", sh.ID), nil, 404)
	var anaShare struct{ Token string }
	json.Unmarshal(anaC.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Trip/a.txt"}, 201), &anaShare)
	anon.ok("GET", "/api/s/"+anaShare.Token+"/raw", nil, 200)
	anaC.ok("POST", "/api/shares", map[string]any{"disk": "backup", "path": ""}, 404)
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", ana.ID), map[string]string{"media": "none"}, 200)
	anon.ok("GET", "/api/s/"+anaShare.Token+"/raw", nil, 404)

	admin.ok("DELETE", fmt.Sprintf("/api/shares/%d", sh.ID), nil, 200)
	anon.ok("GET", base, nil, 404)
}

func TestOfficeContentAudit(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	writeFile(t, filepath.Join(e.disks, "media", "Docs", "plan.docx"), docx(t, "The zebra crossing plan"))
	writeFile(t, filepath.Join(e.disks, "media", "Docs", "notes.md"), []byte("# Notes\nRemember the zebra and the giraffe."))
	writeFile(t, filepath.Join(e.disks, "media", "Docs", "broken.docx"), []byte("not a zip"))
	writeFile(t, filepath.Join(e.disks, "private", "secret.txt"), []byte("zebra secrets"))
	srv := srvOf(e)
	srv.Cfg.ContentSearch = true
	ctx := context.Background()
	for _, d := range []string{"media", "private"} {
		srv.Index.ScanDisk(ctx, d)
	}

	// Office preview.
	var doc struct {
		Format string
		Blocks []struct {
			Kind string
			Runs []struct{ T string }
		}
	}
	json.Unmarshal(admin.ok("GET", "/api/fs/office?"+q("media", "Docs/plan.docx"), nil, 200), &doc)
	if doc.Format != "docx" || len(doc.Blocks) != 1 || doc.Blocks[0].Runs[0].T != "The zebra crossing plan" {
		t.Fatalf("office: %+v", doc)
	}
	admin.ok("GET", "/api/fs/office?"+q("media", "Docs/broken.docx"), nil, 422)
	admin.ok("GET", "/api/fs/office?"+q("media", "Docs/notes.md"), nil, 422)

	// Content search.
	for {
		n, err := srv.Index.ContentBatchForTest(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	var res struct {
		Total int
		Hits  []struct{ Path, Snippet string }
	}
	json.Unmarshal(admin.ok("GET", "/api/search?in=content&q=zebra", nil, 200), &res)
	if res.Total != 3 {
		t.Fatalf("content search: %+v", res)
	}
	json.Unmarshal(admin.ok("GET", "/api/search?in=content&q=giraffe", nil, 200), &res)
	if res.Total != 1 || res.Hits[0].Path != "Docs/notes.md" || !strings.Contains(res.Hits[0].Snippet, "\x01giraffe\x02") {
		t.Fatalf("giraffe: %+v", res)
	}
	// Names are not content.
	json.Unmarshal(admin.ok("GET", "/api/search?in=content&q=plan", nil, 200), &res)
	if res.Total != 1 {
		t.Fatalf("plan: %+v", res)
	}
	var st struct {
		Content struct{ Files, Pending int64 }
	}
	json.Unmarshal(admin.ok("GET", "/api/index", nil, 200), &st)
	if st.Content.Files != 4 || st.Content.Pending != 0 {
		t.Fatalf("content status: %+v", st)
	}

	// A user without access to "private" does not find its contents.
	var ana struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]string{"username": "ana", "password": "another-password", "role": "user"}, 200), &ana)
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/permissions", ana.ID), map[string]string{"media": "read"}, 200)
	anaC := e.client()
	anaC.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	json.Unmarshal(anaC.ok("GET", "/api/search?in=content&q=zebra", nil, 200), &res)
	if res.Total != 2 {
		t.Fatalf("ana content search: %+v", res)
	}
	anaC.ok("GET", "/api/admin/audit", nil, 403)

	// Audit log filters and CSV.
	var audit struct {
		Entries []struct{ Action, User string }
		More    bool
		Actions []string
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/audit?action=user_*", nil, 200), &audit)
	if len(audit.Entries) != 1 || audit.Entries[0].Action != "user_created" {
		t.Fatalf("audit filter: %+v", audit)
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/audit?limit=1", nil, 200), &audit)
	if len(audit.Entries) != 1 || !audit.More || len(audit.Actions) < 2 {
		t.Fatalf("audit paging: %+v", audit)
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/audit?user=nobody", nil, 200), &audit)
	if len(audit.Entries) != 0 {
		t.Fatalf("audit user filter: %+v", audit)
	}
	csv := string(admin.ok("GET", "/api/admin/audit.csv", nil, 200))
	if !strings.HasPrefix(csv, "time,user,action") || !strings.Contains(csv, "user_created") {
		t.Fatalf("csv: %s", csv)
	}
}

func TestPasskeyBegin(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	// An IP address cannot be a WebAuthn relying party.
	admin.ok("POST", "/api/me/passkeys/begin", nil, 400)
	srvOf(e).Cfg.BaseURL = "http://localhost:8080"
	var reg struct {
		ID      string
		Options struct {
			PublicKey struct {
				Challenge string
				Rp        struct{ ID string }
				User      struct{ Name string }
			}
		}
	}
	json.Unmarshal(admin.ok("POST", "/api/me/passkeys/begin", nil, 200), &reg)
	if reg.ID == "" || reg.Options.PublicKey.Challenge == "" || reg.Options.PublicKey.Rp.ID != "localhost" || reg.Options.PublicKey.User.Name != "paulo" {
		t.Fatalf("register options: %+v", reg)
	}
	// A made-up credential is rejected, and the ceremony can be used once.
	admin.ok("POST", "/api/me/passkeys/finish", map[string]any{"id": reg.ID, "name": "x", "credential": map[string]string{"id": "abc"}}, 400)
	admin.ok("POST", "/api/me/passkeys/finish", map[string]any{"id": reg.ID, "name": "x", "credential": map[string]string{"id": "abc"}}, 400)

	anon := e.client()
	var login struct{ ID string }
	json.Unmarshal(anon.ok("POST", "/api/auth/passkey/begin", nil, 200), &login)
	anon.ok("POST", "/api/auth/passkey/finish", map[string]any{"id": login.ID, "credential": map[string]string{"id": "abc"}}, 401)
	anon.ok("GET", "/api/me", nil, 401)
	var keys []any
	json.Unmarshal(admin.ok("GET", "/api/me/passkeys", nil, 200), &keys)
	if len(keys) != 0 {
		t.Fatalf("keys: %v", keys)
	}
	_ = http.StatusOK
}
