package mounter

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Switching a mounted disk between read-only and writable repeats every
// mount option, the owner included: ntfs3 resets what a remount leaves out,
// and the files would turn root's (Browsy could no longer read them).
func TestSwitchKeepsOwner(t *testing.T) {
	for _, c := range []struct{ conf, mounted string }{
		{"ntfs", "ntfs3"}, // fs=ntfs, mounted by the kernel driver
		{"ntfs3", "ntfs3"},
		{"ntfs", "ntfs"}, // newer kernels call ntfs3 "ntfs" too
		{"exfat", "exfat"},
		{"vfat", "vfat"},
	} {
		t.Run(c.conf+"/"+c.mounted, func(t *testing.T) {
			m, r, _ := fakeEnv(t, "root ROOT\nowner 1000:1001\ndisk media uuid=AAAA fs="+c.conf+" modes=ro,rw", c.conf)
			dev := plug(t, m, "AAAA")
			point := filepath.Join(m.cfg.Root, "media")
			for _, sw := range []struct{ from, to string }{{"ro", "rw"}, {"rw", "ro"}} {
				os.WriteFile(m.MountInfo, []byte(fmt.Sprintf("81 79 7:0 / %s %s,nosuid,nodev,noexec - %s %s %s,uid=1000,gid=1001,fmask=0133,dmask=0022\n", point, sw.from, c.mounted, dev, sw.from)), 0o644)
				if err := m.Mount("media", sw.to); err != nil {
					t.Fatal(err)
				}
				want := "mount -c -o remount," + sw.to + ",nosuid,nodev,noexec,uid=1000,gid=1001,fmask=0133,dmask=0022 /proc/self/fd/3"
				if last := r.cmds[len(r.cmds)-1]; last != want {
					t.Fatalf("%s→%s: %q\nwant %q", sw.from, sw.to, last, want)
				}
				if r.at[len(r.at)-1] != point {
					t.Fatalf("remounted %q", r.at[len(r.at)-1])
				}
			}
		})
	}
}

// ntfs-3g (FUSE) can't switch in place: it is unmounted and mounted again,
// with the owner, never remounted.
func TestSwitchFuseRemounts(t *testing.T) {
	m, r, _ := fakeEnv(t, "root ROOT\nowner 1000:1000\ndisk media uuid=AAAA fs=ntfs modes=ro,rw", "ntfs")
	dev := plug(t, m, "AAAA")
	point := filepath.Join(m.cfg.Root, "media")
	fuse := func(mode string) {
		os.WriteFile(m.MountInfo, []byte(fmt.Sprintf("81 79 7:0 / %s %s,nosuid,nodev,noexec - fuseblk %s %s,user_id=0,group_id=0,allow_other\n", point, mode, dev, mode)), 0o644)
	}
	fuse("ro")
	r.then = func(cmd string) {
		switch {
		case strings.HasPrefix(cmd, "umount"):
			os.WriteFile(m.MountInfo, nil, 0o644)
		case strings.HasPrefix(cmd, "mount -c -t ntfs-3g -o rw"):
			fuse("rw")
		}
	}
	r.fail = map[string]string{"mount -c -t ntfs3": "unknown filesystem type 'ntfs3'"}
	hasCommand = func(string) bool { return true }
	defer func() { hasCommand = defaultHasCommand }()
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(r.cmds, "\n")
	for _, want := range []string{
		"umount " + point,
		"mount -c -t ntfs-3g -o rw,nosuid,nodev,noexec,uid=1000,gid=1000,fmask=0133,dmask=0022 " + dev + " /proc/self/fd/3",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("commands:\n%s\nmissing %q", got, want)
		}
	}
	if strings.Contains(got, "remount") {
		t.Fatalf("remounted a FUSE mount:\n%s", got)
	}
}

// realManager is realEnv with a config of the test's own (ROOT is replaced
// by a temporary folder). Root only; run the tests in `unshare -m`.
func realManager(t *testing.T, conf string) *Manager {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root (real mounts)")
	}
	dir := t.TempDir()
	c, err := ParseConfig(strings.NewReader(strings.ReplaceAll(conf, "ROOT", filepath.Join(dir, "disks"))))
	if err != nil {
		t.Fatal(err)
	}
	c.StateFile = filepath.Join(dir, "state.json")
	c.Socket = filepath.Join(dir, "run", "m.sock")
	m := NewManager(c, nil)
	m.DevDir = filepath.Join(dir, "by-uuid")
	m.Logf = t.Logf
	m.CheckDir = func(string) error { return nil } // t.TempDir is under /tmp
	os.MkdirAll(m.DevDir, 0o755)
	t.Cleanup(func() {
		for _, d := range c.Disks {
			for i := 0; i < 3; i++ {
				exec.Command("umount", "-l", m.point(d)).Run()
			}
		}
	})
	return m
}

// loopImage makes a filesystem image with mkfs (args before the image
// path), attaches it to a loop device and links it in by-uuid.
func loopImage(t *testing.T, m *Manager, uuid string, mkfs ...string) string {
	t.Helper()
	if _, err := exec.LookPath(mkfs[0]); err != nil {
		t.Skipf("%s is not installed", mkfs[0])
	}
	img := filepath.Join(t.TempDir(), "disk.img")
	if out, err := exec.Command("truncate", "-s", "32M", img).CombinedOutput(); err != nil {
		t.Skipf("truncate: %s", out)
	}
	if out, err := exec.Command(mkfs[0], append(mkfs[1:], img)...).CombinedOutput(); err != nil {
		t.Skipf("%s: %s", mkfs[0], out)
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

func ownerOf(t *testing.T, p string) (uint32, uint32) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return st.Uid, st.Gid
}

// A real NTFS disk through ntfs-3g (the fallback when the kernel has no
// ntfs3): files belong to the configured owner in either mode and across
// switches, which unmount and mount again rather than remount.
func TestRealNtfs3gSwitchKeepsOwner(t *testing.T) {
	m := realManager(t, "root ROOT\nowner 1234:2345\ndisk media uuid=0123456789ABCDEF fs=ntfs modes=ro,rw")
	if !hasCommand("ntfs-3g") {
		t.Skip("ntfs-3g is not installed")
	}
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("no /dev/fuse")
	}
	loopImage(t, m, "0123456789ABCDEF", "mkfs.ntfs", "-Q", "-F", "-q")
	point := filepath.Join(m.cfg.Root, "media")
	check := func(mode string) {
		t.Helper()
		d := m.Status().Disks[0]
		if !d.Mounted || d.Mode != mode {
			t.Fatalf("after %s: %+v (%s)", mode, d, mountOpts(t, point))
		}
		if u, g := ownerOf(t, point); u != 1234 || g != 2345 {
			t.Fatalf("after %s: the disk's files belong to %d:%d", mode, u, g)
		}
	}
	if err := m.Mount("media", "ro"); err != nil {
		t.Fatal(err)
	}
	check("ro")
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	check("rw")
	if err := os.WriteFile(filepath.Join(point, "x"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write after switching to rw: %v", err)
	}
	if u, _ := ownerOf(t, filepath.Join(point, "x")); u != 1234 {
		t.Fatalf("new file belongs to %d", u)
	}
	if err := m.Mount("media", "ro"); err != nil {
		t.Fatal(err)
	}
	check("ro")
	if err := os.WriteFile(filepath.Join(point, "y"), []byte("y"), 0o644); err == nil {
		t.Fatal("wrote after switching back to ro")
	}
	if err := m.Unmount("media"); err != nil {
		t.Fatal(err)
	}
	if m.entry(point) != nil {
		t.Fatal("still mounted")
	}
}

// kernelHas reports whether the running kernel has a filesystem driver
// loaded or built in (/proc/filesystems). Modules aren't loaded here.
func kernelHas(fs string) bool {
	b, _ := os.ReadFile("/proc/filesystems")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[len(f)-1] == fs {
			return true
		}
	}
	return false
}

// Real exFAT, FAT and NTFS (kernel ntfs3) disks: switching ro → rw → ro
// keeps the configured owner on the disk's files, new files get it too,
// and read-only really is read-only. Skipped where the kernel lacks the
// driver (load it first: modprobe exfat vfat ntfs3).
func TestRealKernelFSSwitchKeepsOwner(t *testing.T) {
	for _, c := range []struct{ fs, driver, uuid string }{
		{"exfat", "exfat", "1A2B-3C4D"},
		{"vfat", "vfat", "5E6F-7A8B"},
		{"ntfs3", "ntfs3", "0123456789ABCDEF"},
	} {
		t.Run(c.fs, func(t *testing.T) {
			m := realManager(t, "root ROOT\nowner 1234:2345\ndisk media uuid="+c.uuid+" fs="+c.fs+" modes=ro,rw")
			if !kernelHas(c.driver) {
				t.Skipf("the kernel has no %s driver (/proc/filesystems)", c.driver)
			}
			mkfs := map[string][]string{
				"exfat": {"mkfs.exfat", "-q"},
				"vfat":  {"mkfs.vfat"},
				"ntfs3": {"mkfs.ntfs", "-Q", "-F", "-q"},
			}[c.fs]
			loopImage(t, m, c.uuid, mkfs...)
			point := filepath.Join(m.cfg.Root, "media")
			check := func(mode string) {
				t.Helper()
				d := m.Status().Disks[0]
				if !d.Mounted || d.Mode != mode {
					t.Fatalf("after %s: %+v (%s)", mode, d, mountOpts(t, point))
				}
				if u, g := ownerOf(t, point); u != 1234 || g != 2345 {
					t.Fatalf("after %s: the disk's files belong to %d:%d (%s)", mode, u, g, mountOpts(t, point))
				}
			}
			if err := m.Mount("media", "ro"); err != nil {
				t.Fatal(err)
			}
			check("ro")
			if err := os.WriteFile(filepath.Join(point, "x"), []byte("x"), 0o644); err == nil {
				t.Fatal("wrote while read-only")
			}
			if err := m.Mount("media", "rw"); err != nil {
				t.Fatal(err)
			}
			check("rw")
			if err := os.WriteFile(filepath.Join(point, "x"), []byte("x"), 0o644); err != nil {
				t.Fatalf("write after switching to rw: %v", err)
			}
			if u, g := ownerOf(t, filepath.Join(point, "x")); u != 1234 || g != 2345 {
				t.Fatalf("new file belongs to %d:%d", u, g)
			}
			if err := m.Mount("media", "ro"); err != nil {
				t.Fatal(err)
			}
			check("ro")
			if u, _ := ownerOf(t, filepath.Join(point, "x")); u != 1234 {
				t.Fatalf("file belongs to %d after switching back", u)
			}
			if err := os.WriteFile(filepath.Join(point, "y"), []byte("y"), 0o644); err == nil {
				t.Fatal("wrote after switching back to ro")
			}
			if err := m.Unmount("media"); err != nil {
				t.Fatal(err)
			}
			if m.entry(point) != nil {
				t.Fatal("still mounted")
			}
		})
	}
}

// A mount root that is a link (root /mnt/disks → /srv/disks): the kernel
// lists the mounts by their real path, and the helper still recognises
// them as its own.
func TestRootBehindLink(t *testing.T) {
	m, r, dir := fakeEnv(t, "root ROOT\ndisk media uuid=AAAA fs=ext4 modes=ro,rw", "ext4")
	dev := plug(t, m, "AAAA")
	real := filepath.Join(dir, "real-disks")
	os.MkdirAll(filepath.Join(real, "media"), 0o755)
	os.Symlink(real, m.cfg.Root)
	if err := m.CheckPaths(false); err != nil {
		t.Fatal(err)
	}
	point := filepath.Join(real, "media")
	os.WriteFile(m.MountInfo, []byte(fmt.Sprintf("40 30 8:17 / %s ro,nosuid,nodev,noexec - ext4 %s ro\n", point, dev)), 0o644)
	m.wanted["media"] = "ro"
	if d := m.Status().Disks[0]; !d.Mounted || d.Mode != "ro" || d.Other != "" {
		t.Fatalf("status = %+v", d)
	}
	m.Tick()
	if len(r.cmds) != 0 {
		t.Fatalf("Tick ran %q on a mounted disk", r.cmds)
	}
	if err := m.Unmount("media"); err != nil {
		t.Fatal(err)
	}
	if last := r.cmds[len(r.cmds)-1]; last != "umount "+point {
		t.Fatalf("unmount ran %q", last)
	}
}

// The same with real mounts.
func TestRealRootBehindLink(t *testing.T) {
	m := realManager(t, "root ROOT\ndisk media uuid=11111111-2222-3333-4444-555555555555 fs=ext4 modes=ro,rw")
	loopImage(t, m, "11111111-2222-3333-4444-555555555555", "mkfs.ext4", "-q", "-U", "11111111-2222-3333-4444-555555555555")
	real := filepath.Join(filepath.Dir(m.cfg.Root), "real-disks")
	os.MkdirAll(real, 0o755)
	os.Symlink(real, m.cfg.Root)
	if err := m.CheckPaths(true); err != nil {
		t.Fatal(err)
	}
	point := filepath.Join(real, "media")
	if err := m.Mount("media", "ro"); err != nil {
		t.Fatal(err)
	}
	if d := m.Status().Disks[0]; !d.Mounted || d.Mode != "ro" {
		t.Fatalf("status after mount = %+v", d)
	}
	for i := 0; i < 3; i++ {
		m.Tick()
	}
	if n := strings.Count(mountTable(), " "+point+" "); n != 1 {
		t.Fatalf("mounted %d times at %s", n, point)
	}
	if err := m.Mount("media", "rw"); err != nil {
		t.Fatal(err)
	}
	if d := m.Status().Disks[0]; !d.Mounted || d.Mode != "rw" {
		t.Fatalf("status after switch = %+v", d)
	}
	if err := m.Unmount("media"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(mountTable(), " "+point+" ") {
		t.Fatal("still mounted after Unmount")
	}
}

func mountTable() string {
	b, _ := os.ReadFile("/proc/self/mountinfo")
	return string(b)
}

// smartDisks: configured disks on partition 1 of sdb, sdc, sdd…, all
// mounted, each with its by-uuid link and sysfs entry.
func smartDisks(t *testing.T, names ...string) (*Manager, *fakeRunner, string) {
	conf := "root ROOT"
	for i, n := range names {
		conf += fmt.Sprintf("\ndisk %s uuid=UUID%d fs=ext4", n, i)
	}
	m, r, dir := fakeEnv(t, conf, "ext4")
	var mi strings.Builder
	for i, n := range names {
		part := "sd" + string(rune('b'+i)) + "1"
		dev := sysPart(t, m, dir, part)
		os.Symlink(dev, filepath.Join(m.DevDir, fmt.Sprintf("UUID%d", i)))
		fmt.Fprintf(&mi, "4%d 30 8:17 / %s ro,nosuid,nodev,noexec - ext4 %s ro\n", i, filepath.Join(m.cfg.Root, n), dev)
	}
	os.WriteFile(m.MountInfo, []byte(mi.String()), 0o644)
	return m, r, dir
}

// sysPart makes a device file stand-in and a sysfs entry for partition
// part (sdc1) of its disk (sdc).
func sysPart(t *testing.T, m *Manager, dir, part string) string {
	dev := filepath.Join(dir, part)
	os.WriteFile(dev, nil, 0o644)
	p := filepath.Join(dir, "devices", "usb1", "block", part[:len(part)-1], part)
	os.MkdirAll(p, 0o755)
	os.WriteFile(filepath.Join(p, "partition"), []byte("1"), 0o644)
	os.MkdirAll(m.SysBlock, 0o755)
	os.Symlink(p, filepath.Join(m.SysBlock, part))
	return dev
}

// SMART is read from the device the helper mounted, not from whatever
// /dev/disk/by-uuid points to now: a stick with a copied UUID must not be
// read or self-tested in the disk's place.
func TestSmartImpostor(t *testing.T) {
	m, r, dir := smartDisks(t, "media")
	real, _ := filepath.EvalSymlinks(filepath.Join(m.DevDir, "UUID0"))
	fake := sysPart(t, m, dir, "sdx1")
	os.Remove(filepath.Join(m.DevDir, "UUID0"))
	os.Symlink(fake, filepath.Join(m.DevDir, "UUID0")) // the impostor won the link
	var calls []string
	m.Smartctl = func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args[len(args)-1])
		return []byte("{}"), nil
	}
	ctx := context.Background()
	for _, op := range []string{"info", "short"} {
		res, err := m.Smart(ctx, "media", op, "")
		if err != nil || res.Device != "/dev/sdb" {
			t.Fatalf("%s while mounted: %+v %v", op, res, err)
		}
	}

	// Not mounted: no self-test at all, and reads only when one device
	// alone has the UUID.
	os.WriteFile(m.MountInfo, nil, 0o644)
	calls = nil
	if _, err := m.Smart(ctx, "media", "short", ""); err == nil || !strings.Contains(err.Error(), "Mount the disk") {
		t.Fatalf("self-test while not mounted: %v", err)
	}
	r.all = fmt.Sprintf("DEVNAME=%s\nUUID=uuid0\nTYPE=ext4\n\nDEVNAME=%s\nUUID=UUID0\nTYPE=ext4\n", real, fake)
	if _, err := m.Smart(ctx, "media", "info", ""); err == nil || !strings.Contains(err.Error(), "2 devices") {
		t.Fatalf("two devices with the UUID: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("smartctl ran on %q", calls)
	}
	r.all = fmt.Sprintf("DEVNAME=/dev/sda1\nUUID=other\n\nDEVNAME=%s\nUUID=UUID0\nTYPE=ext4\n", fake)
	if res, err := m.Smart(ctx, "media", "info", ""); err != nil || res.Device != "/dev/sdx" {
		t.Fatalf("one device with the UUID: %+v %v", res, err)
	}
	if !strings.Contains(strings.Join(r.cmds, "\n"), "blkid -c /dev/null -o export") {
		t.Fatalf("blkid not asked: %q", r.cmds)
	}
}

// One disk that doesn't answer blocks only itself: other disks are read,
// callers stop waiting when they give up, and at most smartSlots smartctl
// runs at once.
func TestSmartHungDisk(t *testing.T) {
	m, _, _ := smartDisks(t, "a", "b", "c")
	// Long enough that killed runs keep their slots for the whole test
	// (TestSmartStuckSlotFreed covers what happens after).
	defer func(d time.Duration) { smartctlWaitDelay = d }(smartctlWaitDelay)
	smartctlWaitDelay = time.Hour
	hang := make(chan struct{})
	defer close(hang)
	m.Smartctl = func(_ context.Context, args ...string) ([]byte, error) {
		if dev := args[len(args)-1]; dev == "/dev/sdb" || dev == "/dev/sdc" {
			<-hang // ignores its context, like smartctl stuck in the kernel
		}
		return []byte("{}"), nil
	}
	call := func(disk string, wait time.Duration) error {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := m.Smart(ctx, disk, "info", ""); done <- err }()
		select {
		case err := <-done:
			return err
		case <-time.After(wait + 5*time.Second):
			t.Fatalf("%s: Smart did not return after its caller gave up", disk)
			return nil
		}
	}
	if err := call("a", 100*time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("hung disk: %v", err)
	}
	if err := call("c", 2*time.Second); err != nil {
		t.Fatalf("another disk while one hangs: %v", err)
	}
	if err := call("a", 100*time.Millisecond); err == nil || !strings.Contains(err.Error(), "still busy") {
		t.Fatalf("hung disk again: %v", err)
	}
	// A second hung disk takes the last slot: nothing more runs.
	if err := call("b", 100*time.Millisecond); err == nil {
		t.Fatal("hung disk b answered")
	}
	if err := call("c", 100*time.Millisecond); err == nil || !strings.Contains(err.Error(), "other disks") {
		t.Fatalf("third disk with both slots taken: %v", err)
	}
}

// smartctl stuck in the kernel (D state) ignores SIGKILL: once it has been
// killed and WaitDelay has passed, it stops counting against the slots, so
// two such disks don't stop SMART for every other disk. Each still keeps
// its own disk busy until its smartctl really ends.
func TestSmartStuckSlotFreed(t *testing.T) {
	m, _, _ := smartDisks(t, "a", "b", "c", "d")
	defer func(d time.Duration) { smartctlWaitDelay = d }(smartctlWaitDelay)
	smartctlWaitDelay = 50 * time.Millisecond
	var logs []string
	var logMu sync.Mutex
	m.Logf = func(f string, a ...any) { logMu.Lock(); logs = append(logs, fmt.Sprintf(f, a...)); logMu.Unlock() }
	stuck := make(chan struct{})
	var killed sync.WaitGroup
	m.Smartctl = func(ctx context.Context, args ...string) ([]byte, error) {
		select {
		case <-stuck: // the disks answer again
			return []byte("{}"), nil
		default:
		}
		if dev := args[len(args)-1]; dev == "/dev/sdb" || dev == "/dev/sdc" {
			<-ctx.Done() // killed: SIGKILL sent...
			killed.Done()
			<-stuck // ...but the process doesn't exit
			return nil, ctx.Err()
		}
		return []byte("{}"), nil
	}
	call := func(disk string, wait time.Duration) error {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		_, err := m.Smart(ctx, disk, "info", "")
		return err
	}
	killed.Add(2)
	for _, d := range []string{"a", "b"} {
		if err := call(d, 100*time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not answer") {
			t.Fatalf("stuck disk %s: %v", d, err)
		}
	}
	killed.Wait()
	// Both slots are free again once kill + WaitDelay has passed.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := call("c", 200*time.Millisecond)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("other disks still blocked by two stuck smartctl runs: %v", err)
		}
	}
	if err := call("d", time.Second); err != nil {
		t.Fatalf("second other disk: %v", err)
	}
	// The stuck disks themselves stay busy.
	for _, d := range []string{"a", "b"} {
		if err := call(d, 100*time.Millisecond); err == nil || !strings.Contains(err.Error(), "still busy") {
			t.Fatalf("stuck disk %s again: %v", d, err)
		}
	}
	logMu.Lock()
	n := 0
	for _, l := range logs {
		if strings.Contains(l, "did not end after it was killed") {
			n++
		}
	}
	logMu.Unlock()
	if n != 2 {
		t.Fatalf("logged %d stuck runs, want 2: %q", n, logs)
	}
	// When they finally end, the disks work again and no slot is freed twice.
	close(stuck)
	deadline = time.Now().Add(5 * time.Second)
	for _, d := range []string{"a", "b"} {
		for {
			err := call(d, 200*time.Millisecond)
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("disk %s after its smartctl ended: %v", d, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// An answer arrives just before its slot is let go, so allow a moment;
	// a slot that leaked never comes back.
	deadline = time.Now().Add(5 * time.Second)
	for len(m.smartSem) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d slots still taken", len(m.smartSem))
		}
		time.Sleep(time.Millisecond)
	}
}

// A smartctl killed for taking too long can't hang the helper through a
// child that keeps its output open.
func TestRunSmartctlWaitDelay(t *testing.T) {
	script := filepath.Join(t.TempDir(), "smartctl")
	os.WriteFile(script, []byte("#!/bin/sh\nsleep 30 &\nexec sleep 30\n"), 0o755)
	defer func(c string, d time.Duration) { smartctlCmd, smartctlWaitDelay = c, d }(smartctlCmd, smartctlWaitDelay)
	smartctlCmd, smartctlWaitDelay = script, 200*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := runSmartctl(ctx, "--json"); err == nil {
		t.Fatal("no error from a killed smartctl")
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("runSmartctl returned after %v", d)
	}
}

// The same with real devices: two loop devices with one UUID. SMART goes
// to the one the helper mounted, and while unmounted to neither.
func TestRealSmartImpostor(t *testing.T) {
	const uuid = "11111111-2222-3333-4444-555555555555"
	m := realManager(t, "root ROOT\ndisk media uuid="+uuid+" fs=ext4 modes=ro,rw")
	mkfs := []string{"mkfs.ext4", "-q", "-U", uuid}
	real := loopImage(t, m, uuid, mkfs...)
	if err := m.Mount("media", "ro"); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(m.DevDir, uuid)
	os.Remove(link)
	fake := loopImage(t, m, uuid, mkfs...) // now by-uuid points here
	if dst, _ := filepath.EvalSymlinks(link); dst != fake {
		t.Fatalf("by-uuid → %s, want %s", dst, fake)
	}
	var got []string
	m.Smartctl = func(_ context.Context, a ...string) ([]byte, error) {
		got = append(got, a[len(a)-1])
		return []byte("{}"), nil
	}
	if res, err := m.Smart(context.Background(), "media", "info", ""); err != nil || res.Device != real {
		t.Fatalf("mounted: %+v %v (mounted %s, impostor %s)", res, err, real, fake)
	}
	os.Remove(link) // (Unmount refuses while by-uuid names another device)
	os.Symlink(real, link)
	if err := m.Unmount("media"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Smart(context.Background(), "media", "info", ""); err == nil || !strings.Contains(err.Error(), "2 devices") {
		t.Fatalf("not mounted, two devices: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("smartctl ran on %q", got)
	}
}

// A failed switch of an ntfs-3g disk mounts it read-only again instead of
// leaving it unmounted; and a rw mount ntfs-3g quietly made read-only is
// reported, not taken for rw.
func TestSwitchFuseFailsKeepsDisk(t *testing.T) {
	m, r, _ := fakeEnv(t, "root ROOT\nowner 1000:1000\ndisk media uuid=AAAA fs=ntfs modes=ro,rw", "ntfs")
	dev := plug(t, m, "AAAA")
	point := filepath.Join(m.cfg.Root, "media")
	fuse := func(mode string) {
		os.WriteFile(m.MountInfo, []byte(fmt.Sprintf("81 79 7:0 / %s %s,nosuid,nodev,noexec - fuseblk %s %s,user_id=0,group_id=0,allow_other\n", point, mode, dev, mode)), 0o644)
	}
	hasCommand = func(string) bool { return true }
	defer func() { hasCommand = defaultHasCommand }()

	fuse("ro")
	r.then = func(cmd string) {
		switch {
		case strings.HasPrefix(cmd, "umount"):
			os.WriteFile(m.MountInfo, nil, 0o644)
		case strings.HasPrefix(cmd, "mount -c -t ntfs-3g -o ro"):
			fuse("ro")
		}
	}
	r.fail = map[string]string{"mount -c -t ntfs3": "no ntfs3", "mount -c -t ntfs-3g -o rw": "hibernated"}
	if err := m.Mount("media", "rw"); err == nil {
		t.Fatal("switch succeeded")
	}
	if e := m.entry(point); e == nil || !e.ro {
		t.Fatalf("disk left unmounted:\n%s", strings.Join(r.cmds, "\n"))
	}

	// ntfs-3g answers rw but mounts ro.
	r.fail = map[string]string{"mount -c -t ntfs3": "no ntfs3"}
	r.then = func(cmd string) {
		switch {
		case strings.HasPrefix(cmd, "umount"):
			os.WriteFile(m.MountInfo, nil, 0o644)
		case strings.HasPrefix(cmd, "mount -c -t ntfs-3g"):
			fuse("ro")
		}
	}
	if err := m.Mount("media", "rw"); err == nil {
		t.Fatal("a read-only mount was reported as rw")
	}
	if w := m.wantedOf("media"); w != "ro" {
		t.Fatalf("wanted %q", w)
	}
}

// A blkid that hangs holds up one run, however many SMART reads ask.
func TestBlkidSharedRun(t *testing.T) {
	block := make(chan struct{})
	var runs atomic.Int32
	m := NewManager(Config{}, runnerFunc(func(name string, args ...string) (string, error) {
		runs.Add(1)
		<-block
		return "", nil
	}))
	defer close(block)
	before := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		if _, err := m.blkid(ctx); err == nil {
			t.Fatal("no error from a hung blkid")
		}
		cancel()
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("%d blkid runs", n)
	}
	if g := runtime.NumGoroutine(); g > before+2 {
		t.Fatalf("goroutines %d → %d", before, g)
	}
}
