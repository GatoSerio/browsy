package api

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/mounter"
)

// Browsy and a real browsy-mounter, on an ext4 image on a loop device.
// Needs root (real mounts); skipped otherwise.
func TestMountControls(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root (real mounts)")
	}
	const uuid = "abcdef01-2222-3333-4444-555555555555"
	tmp := t.TempDir()
	img := filepath.Join(tmp, "disk.img")
	for _, c := range [][]string{{"truncate", "-s", "32M", img}, {"mkfs.ext4", "-q", "-U", uuid, img}} {
		if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
			t.Skipf("%s: %s", c[0], out)
		}
	}
	out, err := exec.Command("losetup", "-f", "--show", img).CombinedOutput()
	if err != nil {
		t.Skipf("losetup: %s", out)
	}
	dev := strings.TrimSpace(string(out))
	t.Cleanup(func() { exec.Command("losetup", "-d", dev).Run() })

	e := newEnv(t)
	srvOf(e).Cfg.RequireMount = true
	cfg, err := mounter.ParseConfig(strings.NewReader("root " + e.disks + "\ndisk usb1 uuid=" + uuid + " fs=ext4 modes=ro,rw\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Socket = filepath.Join(tmp, "run", "m.sock")
	cfg.StateFile = filepath.Join(tmp, "state.json")
	m := mounter.NewManager(cfg, nil)
	m.DevDir = filepath.Join(tmp, "by-uuid")
	m.Logf = t.Logf
	m.CheckDir = func(string) error { return nil } // t.TempDir is under /tmp
	os.MkdirAll(m.DevDir, 0o755)
	os.Symlink(dev, filepath.Join(m.DevDir, uuid))
	m.Prepare()
	l, err := m.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Serve(ctx, l)
	t.Cleanup(func() { exec.Command("umount", "-l", filepath.Join(e.disks, "usb1")).Run() })
	srvOf(e).Cfg.MounterSocket = cfg.Socket

	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	act := func(action, pw string, want int) []byte {
		return admin.ok("POST", "/api/admin/mounts/usb1", map[string]string{"action": action, "password": pw}, want)
	}
	diskView := func() map[string]any {
		var list []map[string]any
		json.Unmarshal(admin.ok("GET", "/api/disks", nil, 200), &list)
		for _, d := range list {
			if d["name"] == "usb1" {
				return d
			}
		}
		t.Fatal("usb1 not listed")
		return nil
	}

	var st struct {
		Available bool
		Disks     []mounter.DiskStatus
	}
	json.Unmarshal(admin.ok("GET", "/api/admin/mounts", nil, 200), &st)
	if !st.Available || len(st.Disks) != 1 || !st.Disks[0].Present || st.Disks[0].Mounted {
		t.Fatalf("status = %+v", st)
	}

	act("ro", "wrong", 400)
	act("ro", "a-long-password", 200)
	if d := diskView(); d["mounted"] != true || d["readOnly"] != true || d["access"] != "read" {
		t.Fatalf("after ro mount: %v", d)
	}
	if out := admin.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "usb1", "dir": "", "name": "New"}, 403); !strings.Contains(string(out), "mounted read-only") {
		t.Fatalf("mkdir on read-only disk: %s", out)
	}
	act("rw", "a-long-password", 200)
	if d := diskView(); d["readOnly"] == true || d["access"] != "write" {
		t.Fatalf("after switching to rw: %v", d)
	}
	admin.ok("POST", "/api/fs/mkdir", map[string]string{"disk": "usb1", "dir": "", "name": "New"}, 200)

	// A file held open blocks the unmount; the answer says what holds it.
	f, _ := os.Open(filepath.Join(e.disks, "usb1", "New"))
	if out := act("unmount", "a-long-password", 409); !strings.Contains(string(out), "/New") {
		t.Fatalf("busy unmount: %s", out)
	}
	f.Close()
	act("unmount", "a-long-password", 200)
	if d := diskView(); d["mounted"] == true {
		t.Fatalf("still mounted: %v", d)
	}

	// Not for other users.
	admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "another-password", "role": "user"}, 200)
	ana := e.client()
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "another-password"}, 200)
	ana.ok("POST", "/api/admin/mounts/usb1", map[string]string{"action": "ro", "password": "another-password"}, 403)

	var audit struct{ Entries []struct{ Action string } }
	json.Unmarshal(admin.ok("GET", "/api/admin/audit?disk=usb1", nil, 200), &audit)
	seen := map[string]bool{}
	for _, a := range audit.Entries {
		seen[a.Action] = true
	}
	for _, want := range []string{"disk_mounted", "disk_unmounted", "mount_refused", "mount_failed"} {
		if !seen[want] {
			t.Errorf("no %s in the audit log: %v", want, audit)
		}
	}
}
