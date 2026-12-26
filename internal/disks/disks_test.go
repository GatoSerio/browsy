package disks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBindMountCountsAsMounted(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"usb", "my photos", "unplugged"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	table := filepath.Join(t.TempDir(), "mountinfo")
	content := "22 27 0:21 / /proc rw - proc proc rw\n" +
		"40 30 8:1 /srv/usb " + filepath.Join(root, "usb") + " rw - ext4 /dev/sda1 rw\n" +
		"41 30 8:1 /home/me/photos " + filepath.Join(root, "my\\040photos") + " rw - ext4 /dev/sda1 rw\n"
	if err := os.WriteFile(table, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	old := mountInfoPath
	mountInfoPath = table
	t.Cleanup(func() { mountInfoPath = old })

	list, err := List(root, true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, d := range list {
		got[d.Name] = d.Mounted
	}
	if !got["usb"] || !got["my photos"] || got["unplugged"] {
		t.Fatalf("mounted = %v", got)
	}
	if !IsMountPoint(filepath.Join(root, "my photos")) || IsMountPoint(filepath.Join(root, "unplugged")) {
		t.Fatal("IsMountPoint disagrees with List")
	}
}

func TestClassify(t *testing.T) {
	root := t.TempDir()
	names := []string{"usb", "crypt", "ssd", "photos", "volume", "nas", "smb", "plain", "old"}
	for _, d := range names {
		os.Mkdir(filepath.Join(root, d), 0o755)
	}
	// Fake sysfs: 8:1 is a partition of a USB disk, 8:17 of a SATA disk,
	// 253:0 an encrypted volume on the USB disk.
	sys := t.TempDir()
	mk := func(dev, real string) {
		full := filepath.Join(sys, real)
		os.MkdirAll(full, 0o755)
		os.MkdirAll(filepath.Join(sys, "dev", "block"), 0o755)
		os.Symlink(full, filepath.Join(sys, "dev", "block", dev))
	}
	mk("8:1", "devices/pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host0/target0:0:0/0:0:0:0/block/sda/sda1")
	mk("8:17", "devices/pci0000:00/0000:00:17.0/ata1/host1/target1:0:0/1:0:0:0/block/sdb/sdb1")
	mk("253:0", "devices/virtual/block/dm-0")
	os.MkdirAll(filepath.Join(sys, "devices/virtual/block/dm-0/slaves/sda1"), 0o755)
	os.WriteFile(filepath.Join(sys, "devices/virtual/block/dm-0/slaves/sda1/dev"), []byte("8:1\n"), 0o644)

	at := func(n string) string { return filepath.Join(root, n) }
	table := filepath.Join(t.TempDir(), "mountinfo")
	content := "40 30 8:1 / " + at("usb") + " rw - ext4 /dev/sda1 rw\n" +
		"41 30 253:0 / " + at("crypt") + " rw - ext4 /dev/mapper/backup rw\n" +
		"42 30 8:17 / " + at("ssd") + " rw - ext4 /dev/sdb1 rw\n" +
		"43 30 259:2 /home/paulo/Photos " + at("photos") + " rw - ext4 /dev/nvme0n1p2 rw\n" +
		"44 30 259:2 /var/lib/docker/volumes/music/_data " + at("volume") + " rw - ext4 /dev/nvme0n1p2 rw\n" +
		"45 30 0:55 / " + at("nas") + " rw - nfs4 nas.local:/export/media rw\n" +
		"46 30 0:56 / " + at("smb") + " rw - cifs //nas/share rw\n" +
		"47 30 8:1 / " + at("old") + " ro,nosuid - ntfs3 /dev/sda1 rw\n"
	os.WriteFile(table, []byte(content), 0o644)
	oldT, oldS := mountInfoPath, sysRoot
	mountInfoPath, sysRoot = table, sys
	t.Cleanup(func() { mountInfoPath, sysRoot = oldT, oldS })

	list, err := List(root, true)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Disk{}
	for _, d := range list {
		got[d.Name] = d
	}
	want := map[string][2]string{
		"usb":    {TypeUSB, "/dev/sda1"},
		"crypt":  {TypeUSB, "/dev/mapper/backup"},
		"ssd":    {TypeDrive, "/dev/sdb1"},
		"photos": {TypeFolder, "/home/paulo/Photos"},
		"volume": {TypeFolder, "/var/lib/docker/volumes/music/_data"},
		"nas":    {TypeNetwork, "nas.local:/export/media"},
		"smb":    {TypeNetwork, "//nas/share"},
	}
	for n, w := range want {
		if d := got[n]; d.Type != w[0] || d.Source != w[1] || !d.Mounted {
			t.Errorf("%s = %+v, want %v", n, d, w)
		}
	}
	if !got["old"].ReadOnly || got["usb"].ReadOnly {
		t.Errorf("read-only: old=%v usb=%v", got["old"].ReadOnly, got["usb"].ReadOnly)
	}
	if got["plain"].Mounted || got["plain"].Type != "" {
		t.Errorf("plain = %+v, want unmounted with no type", got["plain"])
	}
	for n, has := range map[string]bool{"usb": true, "ssd": true, "photos": false, "nas": false} {
		if got[n].HasDevice() != has {
			t.Errorf("%s HasDevice = %v", n, !has)
		}
	}
}

func TestSpacesAndHidden(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"media", "spaces/Family", "spaces/media", "spaces/.browsy-deleted", "compare"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	SetSpaces(root, "spaces")
	Hidden = func() map[string]bool { return map[string]bool{"compare": true, "media": true} }
	t.Cleanup(func() { SetSpaces(root, ""); Hidden = nil })

	// Development (no mounts required): every folder counts as mounted, so
	// nothing is hidden; the spaces folder is replaced by its spaces.
	list, _ := List(root, false)
	names := map[string]string{}
	for _, d := range list {
		names[d.Name] = d.Type
	}
	if _, ok := names["spaces"]; ok || names["Family"] != TypeSpace || len(names) != 3 {
		t.Fatalf("listing: %v", names)
	}
	if Dir(root, "Family") != filepath.Join(root, "spaces/Family") || Dir(root, "media") != filepath.Join(root, "media") {
		t.Fatal("Dir maps wrongly; a disk must win over a space")
	}
	if Dir(root, ".browsy-deleted") != filepath.Join(root, ".browsy-deleted") {
		t.Fatal("hidden folder of the spaces folder reachable")
	}

	// Mounts required: plain folders are not mounted, and the hidden ones go.
	list, _ = List(root, true)
	names = map[string]string{}
	for _, d := range list {
		names[d.Name] = d.Type
	}
	if _, ok := names["compare"]; ok {
		t.Fatalf("hidden folder listed: %v", names)
	}
	if IsMountPoint(filepath.Join(root, "spaces/Family")) {
		t.Fatal("a space of an unmounted spaces folder counts as mounted")
	}
}
