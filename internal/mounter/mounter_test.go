package mounter

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	c, err := ParseConfig(strings.NewReader(`
# home server
root /mnt/disks
allow-uid 1000 1001
owner 1000:10
disk media  uuid=1FDC8F255637B68D fs=ntfs modes=ro,rw   # Apple 1TB
disk old    uuid=D29A7C609A7C4351 fs=ntfs3      # failing
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Root != "/mnt/disks" || len(c.AllowUIDs) != 2 || c.GID != 10 || len(c.Disks) != 2 {
		t.Fatalf("config = %+v", c)
	}
	if d, _ := c.Disk("old"); d.Allows("rw") || !d.Allows("ro") || d.FS != "ntfs3" {
		t.Fatalf("old = %+v (read-only by default)", d)
	}
	for _, bad := range []string{
		"disk ../x uuid=1234 fs=ext4",
		"disk .hidden uuid=1234 fs=ext4",
		"disk a uuid=12/34 fs=ext4",
		"disk a uuid=1234 fs=nfs",
		"disk a uuid=1234 fs=ext4 modes=rwx",
		"disk a uuid=1234 fs=ext4 options=exec",
		"disk a uuid=1234 fs=ext4 modes=rw", // never mounted again after a reboot (auto-mounts are read-only)
		"disk a uuid=1234 fs=ext4 modes=rw,rw",
		"disk a",
		"disk a uuid=1234",          // no fs=: a stick copying the UUID must not be mounted as whatever it is
		"disk a uuid=1234 modes=ro", // same
		"disk a uuid=1234 fs=ext4\ndisk a uuid=5678 fs=ext4",
		"disk a uuid=1234 fs=ext4\ndisk b uuid=1234 fs=ext4",
		"root /",
		"root relative",
		"rm -rf /",
	} {
		if _, err := ParseConfig(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// fakeRunner records commands and answers blkid with a filesystem type.
type fakeRunner struct {
	fs   string
	cmds []string
	at   []string          // for RunAt: the folder fd 3 is
	fail map[string]string // command prefix → error output
	all  string            // blkid's list of every device (-c /dev/null -o export)
	then func(cmd string)  // called after each command that succeeds
}

func (f *fakeRunner) RunAt(dir *os.File, name string, args ...string) (string, error) {
	f.at = append(f.at, fdPath(dir))
	return f.Run(name, args...)
}

// fdPath is the folder an open descriptor refers to now.
func fdPath(f *os.File) string {
	p, _ := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	return p
}

func (f *fakeRunner) Run(name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	f.cmds = append(f.cmds, cmd)
	for p, out := range f.fail {
		if strings.HasPrefix(cmd, p) {
			return out, errors.New("exit status 32")
		}
	}
	if f.then != nil {
		f.then(cmd)
	}
	if name == "blkid" && args[0] == "-c" {
		return f.all, nil
	}
	if name == "blkid" {
		return f.fs, nil
	}
	return "", nil
}

func fakeEnv(t *testing.T, conf, fs string) (*Manager, *fakeRunner, string) {
	t.Helper()
	dir := t.TempDir()
	c, err := ParseConfig(strings.NewReader(strings.ReplaceAll(conf, "ROOT", filepath.Join(dir, "disks"))))
	if err != nil {
		t.Fatal(err)
	}
	c.StateFile = filepath.Join(dir, "state.json")
	c.Socket = filepath.Join(dir, "run", "mounter.sock") // never the host's
	r := &fakeRunner{fs: fs}
	m := NewManager(c, r)
	m.DevDir = filepath.Join(dir, "by-uuid")
	m.MountInfo = filepath.Join(dir, "mountinfo")
	m.SysBlock = filepath.Join(dir, "sys")
	m.Logf = t.Logf
	m.CheckDir = func(string) error { return nil } // t.TempDir is under /tmp
	os.MkdirAll(m.DevDir, 0o755)
	os.WriteFile(m.MountInfo, nil, 0o644)
	return m, r, dir
}

func plug(t *testing.T, m *Manager, uuid string) string {
	dev := filepath.Join(filepath.Dir(m.DevDir), "sdb1")
	os.WriteFile(dev, nil, 0o644)
	os.Symlink(dev, filepath.Join(m.DevDir, uuid))
	return dev
}

func TestMountPolicy(t *testing.T) {
	m, r, _ := fakeEnv(t, "root ROOT\nowner 1000:1000\ndisk media uuid=AAAA fs=ntfs modes=ro,rw\ndisk old uuid=BBBB fs=ntfs3\ndisk mac uuid=CCCC modes=ro,rw fs=hfsplus\ndisk lin uuid=DDDD fs=ext4 modes=ro,rw", "ntfs")

	if err := m.Mount("nope", "ro"); !errors.Is(err, ErrUnknownDisk) {
		t.Fatalf("unknown disk: %v", err)
	}
	if err := m.Mount("media", "ro"); !errors.Is(err, ErrNotPresent) {
		t.Fatalf("unplugged disk: %v", err)
	}
	if err := m.Mount("old", "rw"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("rw on a read-only disk: %v", err)
	}
	if err := m.Mount("media", "exec"); err == nil {
		t.Fatal("accepted a made-up mode")
	}
	dev := plug(t, m, "aaaa") // by-uuid case differs from the config: still found
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	want := "mount -c -t ntfs3 -o rw,nosuid,nodev,noexec,uid=1000,gid=1000,fmask=0133,dmask=0022 " + dev + " /proc/self/fd/3"
	if last := r.cmds[len(r.cmds)-1]; last != want {
		t.Fatalf("command = %q\nwant      %q", last, want)
	}
	if at := r.at[len(r.at)-1]; at != filepath.Join(m.cfg.Root, "media") {
		t.Fatalf("mounted at %q", at)
	}
	if fi, _ := os.Stat(filepath.Join(m.cfg.Root, "media")); fi.Mode().Perm() != 0o755 {
		t.Fatalf("mount point mode %v", fi.Mode().Perm())
	}
	// A disk whose UUID matches but whose filesystem is not the configured
	// one (a stick posing as the disk) is not mounted.
	os.Symlink(dev, filepath.Join(m.DevDir, "DDDD"))
	n := len(r.cmds)
	if err := m.Mount("lin", "ro"); err == nil || !strings.Contains(err.Error(), "fs=ext4") {
		t.Fatalf("filesystem mismatch: %v", err)
	}
	for _, c := range r.cmds[n:] {
		if strings.HasPrefix(c, "mount ") {
			t.Fatalf("ran %q", c)
		}
	}
	// HFS+ is never mounted writable, even if the config says so.
	os.Symlink(dev, filepath.Join(m.DevDir, "CCCC"))
	if err := m.Mount("mac", "rw"); err == nil || !strings.Contains(err.Error(), "HFS+") {
		t.Fatalf("hfs+ rw: %v", err)
	}
	st := m.Status()
	for _, d := range st.Disks {
		if d.Name == "mac" && d.NoRW == "" || d.Name == "old" && d.NoRW == "" || d.Name == "media" && d.NoRW != "" {
			t.Errorf("%s noRW = %q", d.Name, d.NoRW)
		}
	}

	// A dirty NTFS volume gets a hint.
	r.fail = map[string]string{"mount -c -t ntfs3": "mount: /mnt/x: volume is dirty and \"force\" flag is not set"}
	hasCommand = func(string) bool { return false }
	defer func() { hasCommand = func(n string) bool { _, err := exec.LookPath(n); return err == nil } }()
	if err := m.Mount("media", "rw"); err == nil || !strings.Contains(err.Error(), "chkdsk") {
		t.Fatalf("dirty ntfs: %v", err)
	}
}

func TestStatusAndSwitch(t *testing.T) {
	m, r, _ := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4 modes=ro,rw", "ext4")
	dev := plug(t, m, "AAAA")
	point := filepath.Join(m.cfg.Root, "media")
	os.WriteFile(m.MountInfo, []byte(fmt.Sprintf("40 30 8:17 / %s ro,nosuid - ext4 %s rw\n", point, dev)), 0o644)
	st := m.Status()
	if d := st.Disks[0]; !d.Mounted || d.Mode != "ro" || !d.Present || d.FS != "ext4" {
		t.Fatalf("status = %+v", d)
	}
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	if last := r.cmds[len(r.cmds)-1]; last != "mount -c -o remount,rw,nosuid,nodev,noexec /proc/self/fd/3" || r.at[len(r.at)-1] != point {
		t.Fatalf("switch = %q", last)
	}
	// Something else mounted at the folder is left alone.
	os.WriteFile(m.MountInfo, []byte(fmt.Sprintf("40 30 8:17 / %s rw - ext4 /dev/sdz9 rw\n", point)), 0o644)
	if err := m.Unmount("media"); !errors.Is(err, ErrOther) {
		t.Fatalf("unmount someone else's mount: %v", err)
	}
	if m.Status().Disks[0].Other != "/dev/sdz9" {
		t.Fatal("other mount not reported")
	}
}

func TestUnknownDisks(t *testing.T) {
	m, _, dir := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4", "")
	r := &fakeRunner{}
	m.run = r
	mk := func(name, real string, part bool) {
		full := filepath.Join(dir, "devices", real)
		os.MkdirAll(full, 0o755)
		os.WriteFile(filepath.Join(full, "size"), []byte("1953525168\n"), 0o644)
		if part {
			os.WriteFile(filepath.Join(full, "partition"), []byte("1"), 0o644)
		}
		os.MkdirAll(m.SysBlock, 0o755)
		os.Symlink(full, filepath.Join(m.SysBlock, name))
	}
	mk("sda", "pci0000:00/usb2/2-1/host0/block/sda", false)
	mk("sda1", "pci0000:00/usb2/2-1/host0/block/sda/sda1", true)
	mk("nvme0n1p2", "pci0000:00/nvme/nvme0n1/nvme0n1p2", true)
	m.run = runnerFunc(func(name string, args ...string) (string, error) {
		switch args[len(args)-1] {
		case "/dev/sda1":
			return "DEVNAME=/dev/sda1\nUUID=36185A4B185A0A6F\nTYPE=ntfs\nLABEL=Toshiba 2TB", nil
		}
		return "", errors.New("no")
	})
	u := m.Status().Unknown
	if len(u) != 1 || u[0].Line != "disk toshiba-2tb uuid=36185A4B185A0A6F fs=ntfs modes=ro,rw" || u[0].Size != 1953525168*512 {
		t.Fatalf("unknown = %+v", u)
	}
}

type runnerFunc func(name string, args ...string) (string, error)

func (f runnerFunc) Run(name string, args ...string) (string, error) { return f(name, args...) }
func (f runnerFunc) RunAt(_ *os.File, name string, args ...string) (string, error) {
	return f(name, args...)
}

// ---- real mounts (root only) ----

// loopDisk makes an ext4 image on a loop device and a fake by-uuid link.
func loopDisk(t *testing.T, m *Manager, uuid string) string {
	t.Helper()
	img := filepath.Join(t.TempDir(), "disk.img")
	if out, err := exec.Command("truncate", "-s", "32M", img).CombinedOutput(); err != nil {
		t.Skipf("truncate: %s", out)
	}
	if out, err := exec.Command("mkfs.ext4", "-q", "-U", uuid, img).CombinedOutput(); err != nil {
		t.Skipf("mkfs.ext4: %s", out)
	}
	out, err := exec.Command("losetup", "-f", "--show", img).CombinedOutput()
	if err != nil {
		t.Skipf("losetup: %s", out)
	}
	dev := strings.TrimSpace(string(out))
	t.Cleanup(func() { exec.Command("losetup", "-d", dev).Run() })
	os.Symlink(dev, filepath.Join(m.DevDir, uuid))
	return dev
}

func realEnv(t *testing.T) *Manager {
	if os.Geteuid() != 0 {
		t.Skip("needs root (real mounts)")
	}
	dir := t.TempDir()
	c, err := ParseConfig(strings.NewReader(fmt.Sprintf(`root %s/disks
state %s/state.json
disk media uuid=11111111-2222-3333-4444-555555555555 fs=ext4 modes=ro,rw
disk safe  uuid=66666666-7777-8888-9999-000000000000 fs=ext4`, dir, dir)))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(c, nil)
	m.DevDir = filepath.Join(dir, "by-uuid")
	m.Logf = t.Logf
	m.CheckDir = func(string) error { return nil } // t.TempDir is under /tmp
	os.MkdirAll(m.DevDir, 0o755)
	t.Cleanup(func() {
		for _, d := range c.Disks {
			exec.Command("umount", "-l", filepath.Join(c.Root, d.Name)).Run()
		}
	})
	return m
}

func TestRealMounts(t *testing.T) {
	m := realEnv(t)
	loopDisk(t, m, "11111111-2222-3333-4444-555555555555")
	point := filepath.Join(m.cfg.Root, "media")
	m.Prepare()

	if err := m.Mount("media", "ro"); err != nil {
		t.Fatal(err)
	}
	if d := m.Status().Disks[0]; !d.Mounted || d.Mode != "ro" || d.FS != "ext4" {
		t.Fatalf("after ro mount: %+v", d)
	}
	if err := os.WriteFile(filepath.Join(point, "x"), []byte("x"), 0o644); err == nil {
		t.Fatal("wrote to a read-only mount")
	}
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(point, "x"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write after switching to rw: %v", err)
	}
	// The switch (by descriptor) kept the safety flags.
	if opts := mountOpts(t, point); !strings.Contains(opts, "nosuid") || !strings.Contains(opts, "nodev") || !strings.Contains(opts, "noexec") || !strings.HasPrefix(opts, "rw") {
		t.Fatalf("options after switching to rw: %s", opts)
	}

	// An open file blocks the unmount, and is named.
	f, _ := os.Open(filepath.Join(point, "x"))
	err := m.Unmount("media")
	var busy *BusyError
	if !errors.As(err, &busy) || !strings.Contains(strings.Join(busy.Users, " "), "/x") {
		t.Fatalf("busy unmount: %v", err)
	}
	f.Close()
	if err := m.Unmount("media"); err != nil {
		t.Fatal(err)
	}
	if m.entry(point) != nil {
		t.Fatal("still mounted")
	}

	// Remembered state: mounted rw → after a "reboot", Tick mounts it
	// again, but only read-only: writable needs a deliberate action.
	m.Mount("media", "rw")
	exec.Command("umount", point).Run()
	m2 := NewManager(m.cfg, nil)
	m2.DevDir, m2.Logf, m2.CheckDir = m.DevDir, t.Logf, m.CheckDir
	m2.Tick()
	if d := m2.Status().Disks[0]; !d.Mounted || d.Mode != "ro" {
		t.Fatalf("not restored read-only: %+v", d)
	}
}

// mountOpts is the per-mount options of what is mounted at point.
func mountOpts(t *testing.T, point string) string {
	t.Helper()
	data, _ := os.ReadFile("/proc/self/mountinfo")
	opts := ""
	for _, l := range strings.Split(string(data), "\n") {
		if f := strings.Fields(l); len(f) > 5 && unescape(f[4]) == point {
			opts = f[5]
		}
	}
	if opts == "" {
		t.Fatalf("nothing mounted at %s", point)
	}
	return opts
}

// A folder swapped for a link right before mount runs: the real mount
// still lands on the folder the helper checked, not where the link points.
func TestRealMountByDescriptor(t *testing.T) {
	m := realEnv(t)
	loopDisk(t, m, "11111111-2222-3333-4444-555555555555")
	point := filepath.Join(m.cfg.Root, "media")
	target := filepath.Join(t.TempDir(), "etc-cron.d")
	os.MkdirAll(target, 0o755)
	m.run = &racingRunner{Runner: execRunner{}, point: point, target: target}
	t.Cleanup(func() { exec.Command("umount", "-l", point+".old").Run() })
	if err := m.Mount("media", "ro"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile("/proc/self/mountinfo")
	if strings.Contains(string(data), " "+target+" ") {
		t.Fatal("the disk was mounted where the link points")
	}
	mountOpts(t, point+".old")
}

// racingRunner plays someone who can write in the root and swaps the
// mount point for a link between the helper's checks and mount itself.
type racingRunner struct {
	Runner
	point, target string
}

func (r *racingRunner) RunAt(dir *os.File, name string, args ...string) (string, error) {
	if name == "mount" {
		os.Rename(r.point, r.point+".old")
		os.Symlink(r.target, r.point)
	}
	return r.Runner.RunAt(dir, name, args...)
}

func TestSocketAPI(t *testing.T) {
	m := realEnv(t)
	loopDisk(t, m, "66666666-7777-8888-9999-000000000000")
	m.cfg.Socket = filepath.Join(t.TempDir(), "s", "mounter.sock")
	m.cfg.AllowUIDs = []int{4242}
	l, err := m.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Serve(ctx, l)

	fi, _ := os.Stat(m.cfg.Socket)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v", fi.Mode().Perm())
	}
	c := NewClient(m.cfg.Socket)
	if err := c.Mount(ctx, "safe", "rw"); err == nil || err.(*APIError).Code != 403 {
		t.Fatalf("rw on read-only disk over the API: %v", err)
	}
	if err := c.Mount(ctx, "ghost", "ro"); err == nil || err.(*APIError).Code != 404 {
		t.Fatalf("unknown disk: %v", err)
	}
	if err := c.Mount(ctx, "safe", "ro"); err != nil {
		t.Fatal(err)
	}
	st, err := c.Status(ctx)
	if err != nil || !st.Disks[1].Mounted {
		t.Fatalf("status = %+v %v", st, err)
	}
	if err := c.Unmount(ctx, "safe"); err != nil {
		t.Fatal(err)
	}

	// Another user is turned away even if the file mode let them in; no
	// peer information at all is refused too.
	for _, ctx := range []context.Context{context.WithValue(context.Background(), peerKey{}, 65534), context.Background()} {
		rec := httptest.NewRecorder()
		m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/status", nil).WithContext(ctx))
		if rec.Code != 403 {
			t.Fatalf("stranger got %d", rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/status", nil).WithContext(context.WithValue(context.Background(), peerKey{}, 4242)))
	if rec.Code != 200 {
		t.Fatalf("allowed user got %d", rec.Code)
	}
}

func TestMountPointMustBePlain(t *testing.T) {
	m, r, dir := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4 modes=ro,rw", "ext4")
	plug(t, m, "AAAA")
	// Someone who can write in the root swaps the folder for a link.
	elsewhere := filepath.Join(dir, "etc-udev")
	os.MkdirAll(elsewhere, 0o755)
	os.MkdirAll(m.cfg.Root, 0o755)
	os.Symlink(elsewhere, filepath.Join(m.cfg.Root, "media"))
	n := len(r.cmds)
	if err := m.Mount("media", "rw"); err == nil {
		t.Fatal("mounted over a link")
	}
	for _, c := range r.cmds[n:] {
		if strings.HasPrefix(c, "mount ") {
			t.Fatalf("ran %q", c)
		}
	}
	// A root that is itself a link is fine.
	os.Remove(filepath.Join(m.cfg.Root, "media"))
	real := filepath.Join(dir, "real-disks")
	os.Rename(m.cfg.Root, real)
	os.Symlink(real, m.cfg.Root)
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatalf("root behind a link: %v", err)
	}
}
