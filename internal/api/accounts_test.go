package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestAvatars(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]string{"username": "ana", "password": "another-long-pw"}, 200)
	ana := loginAs(e, "ana")
	anaID := userID(t, e, "ana")

	if code, _ := ana.do("PUT", "/api/me/avatar", []byte("not a picture")); code != 400 {
		t.Fatalf("garbage avatar = %d", code)
	}
	if code, _ := ana.do("PUT", "/api/me/avatar", testPNG(t, 8, 8)); code != 400 {
		t.Fatalf("tiny avatar = %d", code)
	}
	ana.ok("PUT", "/api/me/avatar", testPNG(t, 1200, 900), 200)
	var me struct{ Avatar int64 }
	json.Unmarshal(ana.ok("GET", "/api/me", nil, 200), &me)
	if me.Avatar == 0 {
		t.Fatal("avatar version not set")
	}
	// Anyone logged in sees it, as a square JPEG at most 512 wide.
	out := admin.ok("GET", fmt.Sprintf("/api/avatars/%d?v=%d", anaID, me.Avatar), nil, 200)
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil || img.Bounds().Dx() != 512 || img.Bounds().Dy() != 512 {
		t.Fatalf("avatar: %v %v", err, img)
	}
	if code, _ := e.client().do("GET", fmt.Sprintf("/api/avatars/%d", anaID), nil); code != 401 {
		t.Fatalf("avatar without login = %d", code)
	}
	// In the people list, for sharing.
	var people struct{ Users []person }
	json.Unmarshal(admin.ok("GET", "/api/people?q=ana", nil, 200), &people)
	if len(people.Users) != 1 || people.Users[0].Avatar != me.Avatar {
		t.Fatalf("people: %+v", people)
	}
	// The Nextcloud apps.
	ap := userWithAppPassword(t, e, admin, "kid", map[string]string{})
	if code, body := davReq(t, e, "GET", "/index.php/avatar/ana/64", "kid", ap, ""); code != 200 || len(body) < 100 {
		t.Fatalf("nextcloud avatar = %d", code)
	}
	if code, _ := davReq(t, e, "GET", "/index.php/avatar/kid/64/dark", "kid", ap, ""); code != 404 {
		t.Fatalf("nextcloud avatar without one = %d", code)
	}
	if code, _ := davReq(t, e, "GET", "/index.php/avatar/ana/64", "", "", ""); code != 401 {
		t.Fatalf("nextcloud avatar without login = %d", code)
	}
	// Admins set and remove anyone's; users only their own.
	if code, _ := ana.do("PUT", fmt.Sprintf("/api/admin/users/%d/avatar", userID(t, e, "kid")), testPNG(t, 64, 64)); code != 403 {
		t.Fatalf("user setting another's avatar = %d", code)
	}
	admin.ok("PUT", fmt.Sprintf("/api/admin/users/%d/avatar", userID(t, e, "kid")), testPNG(t, 64, 64), 200)
	admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d/avatar", anaID), nil, 200)
	admin.ok("GET", fmt.Sprintf("/api/avatars/%d", anaID), nil, 404)
	if _, err := os.Stat(srvOf(e).avatarPath(anaID)); !os.IsNotExist(err) {
		t.Fatal("avatar file left behind")
	}
}

func TestSpaceLimits(t *testing.T) {
	e := newEnv(t)
	srvOf(e).Cfg.HomesDisk = "private"
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw", "limits": map[string]any{"quota": 10000}}, 200)
	ana := loginAs(e, "ana")
	ana.ok("GET", "/api/me", nil, 200) // makes the home folder
	home := filepath.Join(e.disks, "private", "ana")
	writeFile(t, filepath.Join(home, "old.bin"), make([]byte, 4000))
	srvOf(e).quota.use = nil // written behind Browsy's back (as by Samba): measured again

	var me struct {
		Limits struct{ Quota int64 }
		Space  struct{ Used, Limit int64 }
	}
	json.Unmarshal(ana.ok("GET", "/api/me", nil, 200), &me)
	if me.Limits.Quota != 10000 || me.Space.Limit != 10000 || me.Space.Used != 4000 {
		t.Fatalf("me: %+v", me)
	}

	// Web upload: refused up front when the size is declared too big.
	code, out := ana.do("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "big.bin", "size": 7000})
	if code != 507 || !strings.Contains(string(out), "your files use") {
		t.Fatalf("big upload = %d %s", code, out)
	}
	var up struct{ ID string }
	json.Unmarshal(ana.ok("POST", "/api/uploads", map[string]any{"disk": "private", "dir": "ana", "name": "ok.bin", "size": 3000}, 200), &up)
	if code, out := ana.do("PATCH", "/api/uploads/"+up.ID, make([]byte, 3000), "Upload-Offset", "0"); code != 200 {
		t.Fatalf("upload chunk = %d %s", code, out)
	}
	// 7000 used: a text file of 4000 bytes doesn't fit.
	code, _ = ana.do("POST", "/api/fs/newfile", map[string]any{"disk": "private", "dir": "ana", "name": "n.txt", "content": strings.Repeat("x", 4000)})
	if code != 507 {
		t.Fatalf("new file over the limit = %d", code)
	}

	// The network drive and the Nextcloud apps get 507 too.
	ap := func() string {
		var p struct{ Password string }
		json.Unmarshal(ana.ok("POST", "/api/me/app-passwords", map[string]string{"name": "Phone"}, 201), &p)
		return p.Password
	}()
	if code, out := davReq(t, e, "PUT", "/dav/private/ana/d.bin", "ana", ap, strings.Repeat("y", 5000)); code != 507 {
		t.Fatalf("dav PUT over the limit = %d %s", code, out)
	}
	if code, _ := davReq(t, e, "PUT", "/dav/private/ana/d.bin", "ana", ap, strings.Repeat("y", 1000)); code != 201 {
		t.Fatalf("dav PUT within = %d", code)
	}
	if code, out := davReq(t, e, "COPY", "/dav/private/ana/old.bin", "ana", ap, "", "Destination", "/dav/private/ana/copy.bin"); code != 507 {
		t.Fatalf("dav COPY over the limit = %d %s", code, out)
	}
	// Renaming in place uses no space.
	if code, _ := davReq(t, e, "MOVE", "/dav/private/ana/old.bin", "ana", ap, "", "Destination", "/dav/private/ana/renamed.bin"); code != 201 {
		t.Fatalf("dav MOVE inside = %d", code)
	}
	nc := "/remote.php/dav/files/ana/"
	if code, _ := davReq(t, e, "PUT", nc+"e.bin", "ana", ap, strings.Repeat("z", 3000)); code != 507 {
		t.Fatalf("nextcloud PUT over the limit = %d", code)
	}
	// Chunked: refused when it starts (total length), and chunks as they
	// arrive, even staged before the destination is known.
	if code, _ := davReq(t, e, "MKCOL", "/remote.php/dav/uploads/ana/up1", "ana", ap, "", "Destination", "http://x"+nc+"big.bin", "OC-Total-Length", "50000"); code != 507 {
		t.Fatalf("nextcloud chunked start over the limit = %d", code)
	}
	davReq(t, e, "MKCOL", "/remote.php/dav/uploads/ana/up2", "ana", ap, "")
	if code, _ := davReq(t, e, "PUT", "/remote.php/dav/uploads/ana/up2/00001", "ana", ap, strings.Repeat("c", 3000)); code != 507 {
		t.Fatalf("nextcloud chunk over the limit = %d", code)
	}
	if code, _ := davReq(t, e, "MOVE", "/remote.php/dav/uploads/ana/up2/.file", "ana", ap, "", "Destination", "http://x"+nc+"chunked.bin"); code != 201 {
		t.Fatalf("nextcloud chunked assemble of nothing = %d", code)
	}
	davReq(t, e, "DELETE", "/remote.php/dav/files/ana/chunked.bin", "ana", ap, "")
	// The apps are told the limit.
	if code, out := davReq(t, e, "PROPFIND", nc, "ana", ap, "", "Depth", "0"); code != 207 || !strings.Contains(out, "quota-available-bytes>2000<") {
		t.Fatalf("nextcloud quota = %d %s", code, out)
	}

	// Deleting always works; the trash still counts until it is emptied.
	if code, _ := davReq(t, e, "DELETE", "/dav/private/ana/renamed.bin", "ana", ap, ""); code != 204 {
		t.Fatalf("delete = %d", code)
	}
	time.Sleep(10 * time.Millisecond)
	if used := srvOf(e).homeUsed(context.Background(), "ana"); used != 8000 {
		t.Fatalf("used after delete (trash counts) = %d", used)
	}
	srvOf(e).DB.Exec(`DELETE FROM trash`)
	srvOf(e).quota.use = nil
	if used := srvOf(e).homeUsed(context.Background(), "ana"); used != 4000 {
		t.Fatalf("used after emptying trash = %d", used)
	}

	// The limit counts for the owner, whoever writes: an admin's copy too.
	writeFile(t, filepath.Join(e.disks, "media", "huge.bin"), make([]byte, 20000))
	code, out = admin.do("POST", "/api/fs/transfer", map[string]any{"op": "copy", "disk": "media", "dir": "", "names": []string{"huge.bin"}, "destDisk": "private", "destDir": "ana"})
	if code != 507 || !strings.Contains(string(out), "ana's files") {
		t.Fatalf("admin copy into ana's files = %d %s", code, out)
	}

	// Admins see use and limit, and change the limit; 0 is no limit.
	var users []adminUser
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	for _, u := range users {
		if u.Username == "ana" && (u.Effective.Quota != 10000 || u.Limits.Quota == nil || u.Used == nil || *u.Used != 4000) {
			t.Fatalf("admin view: %+v", u)
		}
	}
	admin.ok("PATCH", fmt.Sprintf("/api/admin/users/%d", userID(t, e, "ana")), map[string]any{"limits": map[string]any{"set": map[string]any{"quota": 0}}}, 200)
	if code, _ := davReq(t, e, "PUT", "/dav/private/ana/free.bin", "ana", ap, strings.Repeat("y", 50000)); code != 201 {
		t.Fatalf("PUT without a limit = %d", code)
	}
	// Without a limit the apps are still told what ana's files use, not the disk's use.
	{
		code, out := davReq(t, e, "PROPFIND", nc, "ana", ap, "", "Depth", "0")
		if want := fmt.Sprintf("quota-used-bytes>%d<", srvOf(e).homeUsed(context.Background(), "ana")); code != 207 || !strings.Contains(out, want) {
			t.Fatalf("nextcloud use without a limit = %d, want %s in %s", code, want, out)
		}
	}
	if code, _ := admin.do("PATCH", fmt.Sprintf("/api/admin/users/%d", userID(t, e, "ana")), map[string]any{"limits": map[string]any{"set": map[string]any{"quota": -5}}}); code != 400 {
		t.Fatalf("negative limit = %d", code)
	}
}

func TestInvitesAndResets(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)

	// An invite: no password, a link to choose one.
	var made struct {
		ID   int64
		Link accountLink
	}
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "invite": true, "email": "ana@example.org", "limits": map[string]any{"quota": 5 << 30}}, 200), &made)
	if made.Link.Kind != "invite" || !strings.Contains(made.Link.URL, "/join#") {
		t.Fatalf("invite: %+v", made)
	}
	tok := linkToken(t, made.Link.URL)
	// It can't be used to log in yet, with any password.
	if code, _ := e.client().do("POST", "/api/auth/login", map[string]string{"username": "ana", "password": ""}); code != 401 {
		t.Fatalf("login before the invite = %d", code)
	}
	var users []adminUser
	json.Unmarshal(admin.ok("GET", "/api/admin/users", nil, 200), &users)
	if u := users[0]; u.Username != "ana" || !u.Pending || u.Link == nil || u.Link.Kind != "invite" || u.Link.URL != "" || u.Email != "ana@example.org" {
		t.Fatalf("admin list: %+v", users[0])
	}
	// Emailing needs email to be set up.
	if code, out := admin.do("POST", fmt.Sprintf("/api/admin/users/%d/link", made.ID), map[string]any{"kind": "invite", "email": true}); code != 400 || !strings.Contains(string(out), "not set up") {
		t.Fatalf("email without SMTP = %d %s", code, out)
	}

	anon := e.client()
	var info struct{ Kind, Username string }
	json.Unmarshal(anon.ok("POST", "/api/account-link/info", map[string]string{"token": tok}, 200), &info)
	if info.Kind != "invite" || info.Username != "ana" {
		t.Fatalf("link info: %+v", info)
	}
	anon.ok("POST", "/api/account-link/info", map[string]string{"token": "not-a-real-token-but-long-enough-to-look-like-one-xx"}, 404)
	// What the link opens is in activation_test.go.
	anon.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 200)
	anon.ok("POST", "/api/activate/password", map[string]string{"password": "anas-own-password"}, 200)
	anon.ok("POST", "/api/activate/finish", nil, 200)
	anon.ok("POST", "/api/activate/start", map[string]string{"token": tok}, 404) // once only
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "anas-own-password"}, 200)
	// An invite link can't be made for an account in use, only a
	// reset (or one for a new second factor).
	if code, _ := admin.do("POST", fmt.Sprintf("/api/admin/users/%d/link", made.ID), map[string]any{"kind": "invite"}); code != 400 {
		t.Fatalf("invite for an active account = %d", code)
	}

	// A reset link: replaces the password and logs out browsers.
	var link accountLink
	json.Unmarshal(admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", made.ID), map[string]any{"kind": "reset"}, 200), &link)
	if !strings.Contains(link.URL, "/reset#") {
		t.Fatalf("reset link: %+v", link)
	}
	rtok := linkToken(t, link.URL)
	// A newer link replaces it.
	var link2 accountLink
	json.Unmarshal(admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", made.ID), map[string]any{"kind": "reset"}, 200), &link2)
	anon.ok("POST", "/api/account-link/info", map[string]string{"token": rtok}, 404)
	rtok = linkToken(t, link2.URL)
	anon.ok("POST", "/api/account-link", map[string]string{"token": rtok, "password": "a-brand-new-password"}, 200)
	ana.ok("GET", "/api/me", nil, 401)
	e.client().ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "a-brand-new-password"}, 200)
	// Revoked links stop working.
	json.Unmarshal(admin.ok("POST", fmt.Sprintf("/api/admin/users/%d/link", made.ID), map[string]any{"kind": "reset"}, 200), &link)
	admin.ok("DELETE", fmt.Sprintf("/api/admin/users/%d/link", made.ID), nil, 200)
	anon.ok("POST", "/api/account-link/info", map[string]string{"token": linkToken(t, link.URL)}, 404)

	// Without email set up, "Forgot password?" isn't offered.
	var st struct{ CanReset bool }
	json.Unmarshal(anon.ok("GET", "/api/setup", nil, 200), &st)
	if st.CanReset {
		t.Fatal("canReset without email")
	}
	anon.ok("POST", "/api/auth/forgot", map[string]string{"username": "ana"}, 404)

	// Changing your own email needs your password again.
	fresh := e.client()
	fresh.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "a-brand-new-password"}, 200)
	if code, _ := fresh.do("PATCH", "/api/me/settings", map[string]string{"email": "bad"}); code != 400 {
		t.Fatalf("bad email = %d", code)
	}
	fresh.ok("PATCH", "/api/me/settings", map[string]string{"email": "ana@new.example"}, 200) // just logged in: confirmed
	var me struct{ Email string }
	json.Unmarshal(fresh.ok("GET", "/api/me", nil, 200), &me)
	if me.Email != "ana@new.example" {
		t.Fatalf("email: %q", me.Email)
	}
}

func TestForgotPassword(t *testing.T) {
	// The emailed link needs the public address (security5_auth_test.go).
	e := newEnvWith(t, func(c *config.Config) { c.ShareURL = "https://files.example.org" })
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-long-pw", "email": "ana@example.org"}, 200)
	// Pretend email is set up; the mail itself fails (no server), which the
	// person asking doesn't see.
	admin.ok("PUT", "/api/admin/alerts", map[string]any{"smtpHost": "127.0.0.1", "smtpPort": 1, "mailFrom": "browsy@example.org"}, 200)
	anon := e.client()
	var st struct{ CanReset bool }
	json.Unmarshal(anon.ok("GET", "/api/setup", nil, 200), &st)
	if !st.CanReset {
		t.Fatal("canReset with email set up")
	}
	a := anon.ok("POST", "/api/auth/forgot", map[string]string{"username": "ana"}, 200)
	srvOf(e).forgot = forgotLimit{} // next request from the same address
	b := anon.ok("POST", "/api/auth/forgot", map[string]string{"username": "nobody"}, 200)
	if string(a) != string(b) {
		t.Fatalf("answers differ: %s vs %s", a, b)
	}
	var n int
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM account_links WHERE kind = 'reset' AND expires_at < ?`, time.Now().Add(2*time.Hour).Unix()).Scan(&n)
	if n != 1 {
		t.Fatalf("reset links: %d", n)
	}
	// Asked again right away: no new link (one email per 10 minutes).
	srvOf(e).forgot.last = map[string]time.Time{"u:2": time.Now()}
	srvOf(e).DB.Exec(`DELETE FROM account_links`)
	anon.ok("POST", "/api/auth/forgot", map[string]string{"username": "ana@example.org"}, 200)
	srvOf(e).DB.QueryRow(`SELECT COUNT(*) FROM account_links`).Scan(&n)
	if n != 0 {
		t.Fatal("a second link within 10 minutes")
	}
	// Too many requests from one address.
	if code, _ := anon.do("POST", "/api/auth/forgot", map[string]string{"username": "x"}); code != 429 {
		t.Fatalf("burst = %d", code)
	}
}
