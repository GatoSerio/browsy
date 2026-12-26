package mounter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

func TestTrustedDir(t *testing.T) {
	// System folders belong to root and only root can write them.
	for _, ok := range []string{"/", "/usr"} {
		if err := TrustedDir(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	// Under /tmp (world-writable) or owned by a normal user: refused.
	dir := t.TempDir()
	open := filepath.Join(dir, "open")
	os.Mkdir(open, 0o777)
	os.Chmod(open, 0o777)
	for _, bad := range []string{dir, open, "relative/path"} {
		if err := TrustedDir(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if err := TrustedDir(open); !strings.Contains(err.Error(), "chmod go-w") && !strings.Contains(err.Error(), "not root") {
		t.Errorf("unhelpful message: %v", err)
	}
	// A link to an untrusted folder is refused even from a trusted place.
	if os.Geteuid() == 0 {
		link := filepath.Join("/", "browsy-mounter-test-link")
		os.Remove(link)
		if err := os.Symlink(open, link); err == nil {
			defer os.Remove(link)
			if err := TrustedDir(link); err == nil {
				t.Error("link to a writable folder accepted")
			}
		}
	}
}

// With the real check, a mount root anyone can write refuses to start
// and refuses mounts, before running anything.
func TestUntrustedRootRefused(t *testing.T) {
	m, r, _ := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4 modes=ro,rw", "ext4")
	m.CheckDir = TrustedDir
	plug(t, m, "AAAA")
	os.MkdirAll(m.cfg.Root, 0o777)
	os.Chmod(m.cfg.Root, 0o777)
	if err := m.CheckPaths(true); err == nil {
		t.Fatal("started with a writable mount root")
	}
	n := len(r.cmds)
	if err := m.Mount("media", "rw"); err == nil {
		t.Fatal("mounted under a writable root")
	}
	if err := m.Unmount("media"); err != nil && !strings.Contains(err.Error(), "root") {
		t.Logf("unmount: %v", err)
	}
	for _, c := range r.cmds[n:] {
		if strings.HasPrefix(c, "mount ") || strings.HasPrefix(c, "umount ") {
			t.Fatalf("ran %q", c)
		}
	}
	m.cfg.Socket = filepath.Join(m.cfg.Root, "run", "m.sock") // under the writable folder
	if l, err := m.Listen(); err == nil {
		l.Close()
		t.Fatal("listened in an untrusted folder")
	}
}

// The audit's race: the mount point is swapped for a link to another
// folder after the checks, right before mount runs. mount is given the
// folder that was checked (by descriptor), so the link changes nothing.
func TestMountPointTOCTOU(t *testing.T) {
	m, fr, dir := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4 modes=ro,rw", "ext4")
	plug(t, m, "AAAA")
	point := filepath.Join(m.cfg.Root, "media")
	target := filepath.Join(dir, "etc-cron.d")
	os.MkdirAll(target, 0o755)
	m.run = &racingRunner{Runner: fr, point: point, target: target}
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	last := fr.cmds[len(fr.cmds)-1]
	if !strings.HasSuffix(last, " /proc/self/fd/3") || !strings.Contains(last, " -c ") {
		t.Fatalf("mount by path: %q", last)
	}
	if at := fr.at[len(fr.at)-1]; at != point+".old" {
		t.Fatalf("mount would land on %q, want the checked folder (now %s.old)", at, point)
	}
}

// After a replug or a reboot a disk comes back read-only, even if it was
// writable: making it writable is a deliberate action.
func TestAutoMountReadOnly(t *testing.T) {
	m, r, _ := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4 modes=ro,rw", "ext4")
	plug(t, m, "AAAA")
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	// "Unplugged and plugged back": nothing mounted, the state says rw.
	m2 := NewManager(m.cfg, r)
	m2.DevDir, m2.MountInfo, m2.SysBlock, m2.Logf, m2.CheckDir = m.DevDir, m.MountInfo, m.SysBlock, t.Logf, m.CheckDir
	if m2.wantedOf("media") != "rw" {
		t.Fatalf("state not kept: %q", m2.wantedOf("media"))
	}
	m2.Tick()
	last := r.cmds[len(r.cmds)-1]
	if !strings.HasPrefix(last, "mount -c -t ext4 -o ro,") {
		t.Fatalf("automatic mount: %q", last)
	}
}

// smartEnv: a configured disk on partition sdb1 of disk sdb, mounted.
func smartEnv(t *testing.T) (*Manager, *[][]string) {
	m, _, dir := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4 modes=ro\ndisk away uuid=BBBB fs=ext4", "ext4")
	dev := plug(t, m, "AAAA")
	os.WriteFile(m.MountInfo, []byte(fmt.Sprintf("40 30 8:17 / %s ro,nosuid,nodev,noexec - ext4 %s ro\n", filepath.Join(m.cfg.Root, "media"), dev)), 0o644)
	part := filepath.Join(dir, "devices", "usb1", "block", "sdb", "sdb1")
	os.MkdirAll(part, 0o755)
	os.WriteFile(filepath.Join(part, "partition"), []byte("1"), 0o644)
	os.MkdirAll(m.SysBlock, 0o755)
	os.Symlink(part, filepath.Join(m.SysBlock, "sdb1"))
	var calls [][]string
	m.Smartctl = func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		return []byte(`{"smartctl":{"exit_status":0}}`), nil
	}
	return m, &calls
}

func TestSmartRequest(t *testing.T) {
	m, calls := smartEnv(t)
	ctx := context.Background()

	for _, c := range []struct{ op, typ string }{
		{"info", ""}, {"info", "sat"}, {"short", ""}, {"long", "sat"},
	} {
		res, err := m.Smart(ctx, "media", c.op, c.typ)
		if err != nil || res.Device != "/dev/sdb" || !strings.Contains(res.Output, "exit_status") {
			t.Fatalf("%v: %+v %v", c, res, err)
		}
	}
	want := [][]string{
		{"--json", "-a", "-n", "standby", "/dev/sdb"},
		{"--json", "-a", "-n", "standby", "-d", "sat", "/dev/sdb"},
		{"--json", "-t", "short", "/dev/sdb"},
		{"--json", "-t", "long", "-d", "sat", "/dev/sdb"},
	}
	if !reflect.DeepEqual(*calls, want) {
		t.Fatalf("smartctl runs:\n%q\nwant\n%q", *calls, want)
	}

	// Anything else is refused before smartctl runs.
	*calls = nil
	for _, c := range []struct{ disk, op, typ string }{
		{"ghost", "info", ""},           // not in the config
		{"../media", "info", ""},        // not a name
		{"-a", "info", ""},              // not a name
		{"/dev/sda", "info", ""},        // devices can't be named at all
		{"media", "", ""},               // no operation
		{"media", "-s on", ""},          // options are not operations
		{"media", "info -s on", ""},     // nor are several words
		{"media", "--scan", ""},         //
		{"media", "offline", ""},        // only the operations Browsy uses
		{"media", "info", "auto"},       // only the device types Browsy uses
		{"media", "info", "-T"},         //
		{"media", "info", "sat,12"},     //
		{"media", "info", "sat /dev/x"}, //
		{"away", "info", ""},            // configured but not plugged in
	} {
		if _, err := m.Smart(ctx, c.disk, c.op, c.typ); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("smartctl ran: %q", *calls)
	}
	if _, err := m.Smart(ctx, "ghost", "info", ""); !errors.Is(err, ErrUnknownDisk) {
		t.Fatalf("unknown disk: %v", err)
	}
	if _, err := m.Smart(ctx, "away", "info", ""); !errors.Is(err, ErrNotPresent) {
		t.Fatalf("unplugged disk: %v", err)
	}
}

func TestSmartOverHTTP(t *testing.T) {
	m, calls := smartEnv(t)
	call := func(uid any, body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/v1/smart", strings.NewReader(body))
		if uid != nil {
			req = req.WithContext(context.WithValue(context.Background(), peerKey{}, uid))
		}
		rec := httptest.NewRecorder()
		m.Handler().ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	if code, out := call(1000, `{"disk":"media","op":"info"}`); code != 200 || out["device"] != "/dev/sdb" {
		t.Fatalf("allowed user: %d %v", code, out)
	}
	if code, _ := call(1000, `{"disk":"ghost","op":"info"}`); code != http.StatusNotFound {
		t.Fatalf("unknown disk: %d", code)
	}
	if code, _ := call(1000, `{"disk":"media","op":"--scan"}`); code != http.StatusBadRequest {
		t.Fatalf("bad op: %d", code)
	}
	if code, _ := call(65534, `{"disk":"media","op":"info"}`); code != http.StatusForbidden {
		t.Fatalf("stranger: %d", code)
	}
	if code, _ := call(nil, `{"disk":"media","op":"info"}`); code != http.StatusForbidden {
		t.Fatalf("no peer: %d", code)
	}
	if len(*calls) != 1 {
		t.Fatalf("smartctl ran %d times", len(*calls))
	}
	// The client sees a 404 as "not one of the helper's disks".
	if !errors.Is(&APIError{Code: 404}, ErrUnknownDisk) || errors.Is(&APIError{Code: 409}, ErrUnknownDisk) {
		t.Fatal("APIError.Is")
	}
	if _, err := NewClient(filepath.Join(t.TempDir(), "none.sock")).Smart(context.Background(), "media", "info", ""); !errors.Is(err, ErrNoHelper) {
		t.Fatalf("no helper: %v", err)
	}
}

// The socket is made 0600 from the start (umask), owned by Browsy's user.
func TestListenSocket(t *testing.T) {
	m, _, dir := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4", "ext4")
	m.cfg.Socket = filepath.Join(dir, "run", "m.sock")
	m.cfg.AllowUIDs = []int{os.Getuid()}
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	l, err := m.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fi, err := os.Lstat(m.cfg.Socket)
	if err != nil || fi.Mode().Type() != os.ModeSocket || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket: %v %v", fi.Mode(), err)
	}
	if fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		t.Fatal("socket owner")
	}
	if fi, _ := os.Stat(filepath.Dir(m.cfg.Socket)); fi.Mode().Perm() != 0o755 {
		t.Fatalf("socket folder mode %v", fi.Mode().Perm())
	}
	if now := syscall.Umask(0o022); now != 0o022 {
		t.Fatalf("umask left at %o", now)
	}
}

// With socket-group, the socket is root:<group>, 0660 from the start, and
// the peer check still lets only the allowed users (and root) in.
func TestListenSocketGroup(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (the socket is given to root:<group>)")
	}
	m, _, dir := fakeEnv(t, "root ROOT\nallow-uid 1234\nsocket-group 4321\ndisk media uuid=AAAA fs=ext4", "ext4")
	m.cfg.Socket = filepath.Join(dir, "run", "m.sock")
	l, err := m.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fi, err := os.Lstat(m.cfg.Socket)
	if err != nil || fi.Mode().Type() != os.ModeSocket || fi.Mode().Perm() != 0o660 {
		t.Fatalf("socket: %v %v", fi.Mode(), err)
	}
	if st := fi.Sys().(*syscall.Stat_t); st.Uid != 0 || st.Gid != 4321 {
		t.Fatalf("socket owner %d:%d", st.Uid, st.Gid)
	}
	for uid, want := range map[int]bool{0: true, 1234: true, 4321: false, 1000: false} {
		if got := m.allowed(uid); got != want {
			t.Errorf("allowed(%d) = %v", uid, got)
		}
	}
}

// Configs without socket-group still work, with a warning, as does an
// allowed user that is somebody's login.
func TestConfigWarnings(t *testing.T) {
	passwd := "root:x:0:0:root:/root:/bin/bash\npaulo:x:1000:1000::/home/paulo:/bin/bash\nbrowsy:x:998:998::/nonexistent:/usr/sbin/nologin\n"
	c, err := ParseConfig(strings.NewReader("allow-uid 1000"))
	if err != nil {
		t.Fatal(err)
	}
	w := strings.Join(c.Warnings(passwd), "\n")
	if !strings.Contains(w, "no socket-group") || !strings.Contains(w, "paulo, a login user") {
		t.Fatalf("warnings: %q", w)
	}
	c, err = ParseConfig(strings.NewReader("allow-uid 998\nsocket-group 998\nowner 998:998"))
	if err != nil || c.SocketGID != 998 {
		t.Fatalf("%+v %v", c, err)
	}
	if w := c.Warnings(passwd); len(w) != 0 {
		t.Fatalf("warnings for a dedicated user: %q", w)
	}
	for _, bad := range []string{"socket-group", "socket-group 0", "socket-group browsy", "socket-group 1 2", "socket-group -5"} {
		if _, err := ParseConfig(strings.NewReader(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The example config, with its sample disk lines, is valid.
func TestExampleConfig(t *testing.T) {
	b, err := os.ReadFile("../../deploy/browsy-mounter.conf.example")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		lines = append(lines, strings.TrimPrefix(l, "# disk ")) // uncommented samples start with "disk"
		if strings.HasPrefix(l, "# disk ") {
			lines[len(lines)-1] = "disk " + lines[len(lines)-1]
		}
	}
	c, err := ParseConfig(strings.NewReader(strings.Join(lines, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Disks) != 3 {
		t.Fatalf("disks: %+v", c.Disks)
	}
	for _, d := range c.Disks {
		if d.FS == "" {
			t.Fatalf("%s has no fs", d.Name)
		}
	}
}
