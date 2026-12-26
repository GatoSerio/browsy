// Package disks discovers mounted disks under the disks root.
package disks

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Types of entries under the disks root.
const (
	TypeUSB     = "usb"     // a USB disk (or a filesystem on one)
	TypeDrive   = "drive"   // another physical drive (SATA, NVMe…)
	TypeFolder  = "folder"  // a folder from another filesystem (bind mount, Docker volume)
	TypeNetwork = "network" // a network share (NFS, SMB, SSHFS…)
)

type Disk struct {
	Name    string `json:"name"`
	Path    string `json:"-"`
	Mounted bool   `json:"mounted"`
	// Type is one of the Type* constants ("" when not mounted: unknown).
	Type string `json:"type"`
	// Source says where it comes from: the folder's path on its filesystem,
	// the share's address, or the device. Shown to admins only.
	Source     string `json:"source,omitempty"`
	TotalBytes uint64 `json:"totalBytes"`
	FreeBytes  uint64 `json:"freeBytes"`
	UsedBytes  uint64 `json:"usedBytes"`
	// ReadOnly: mounted read-only, so nobody can write there whatever their access.
	ReadOnly bool `json:"readOnly,omitempty"`
}

// HasDevice reports whether the entry is a whole filesystem on a drive, so
// disk health (SMART) and its space make sense for it. Folders from another
// filesystem and network shares have neither. A plain folder (development,
// no mount) is still tried.
func (d Disk) HasDevice() bool {
	switch d.Type {
	case TypeNetwork, TypeSpace:
		return false
	case TypeFolder:
		return d.Source == ""
	}
	return true
}

// IsMountPoint reports whether p is a mount point: on a different
// filesystem than its parent, or listed in the kernel's mount table (a bind
// mount of a folder that lives on the same filesystem, e.g. a Docker volume).
// An empty folder whose disk is unplugged is neither, so it is never written to.
func IsMountPoint(p string) bool {
	if inSpaces(p) {
		fi, err := os.Lstat(p)
		return err == nil && fi.IsDir() && IsMountPoint(spacesDir)
	}
	var st, parent unix.Stat_t
	if unix.Stat(p, &st) != nil || unix.Stat(filepath.Dir(p), &parent) != nil {
		return false
	}
	return st.Dev != parent.Dev || inMountTable(p)
}

// mountInfoPath is a variable so tests can supply their own mount table.
var mountInfoPath = "/proc/self/mountinfo"

type mountEntry struct {
	major, minor uint32
	root         string // path inside the source filesystem ("/" unless a bind mount of a subfolder)
	point        string
	fsType       string
	source       string
	readOnly     bool // mounted read-only (this mount or the whole filesystem)
}

// mountTable reads /proc/self/mountinfo.
func mountTable() []mountEntry {
	data, err := os.ReadFile(mountInfoPath)
	if err != nil {
		return nil
	}
	var out []mountEntry
	for _, line := range strings.Split(string(data), "\n") {
		// "36 35 98:0 /mnt1 /mnt/parent rw,noatime master:1 - ext3 /dev/root rw"
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		e := mountEntry{root: unescapeMount(f[3]), point: unescapeMount(f[4])}
		if len(f) > 5 && hasOpt(f[5], "ro") {
			e.readOnly = true
		}
		maj, min, _ := strings.Cut(f[2], ":")
		if n, err := strconv.ParseUint(maj, 10, 32); err == nil {
			e.major = uint32(n)
		}
		if n, err := strconv.ParseUint(min, 10, 32); err == nil {
			e.minor = uint32(n)
		}
		for i := 5; i < len(f); i++ {
			if f[i] == "-" && i+2 < len(f) {
				e.fsType, e.source = f[i+1], unescapeMount(f[i+2])
				if i+3 < len(f) && hasOpt(f[i+3], "ro") {
					e.readOnly = true
				}
				break
			}
		}
		out = append(out, e)
	}
	return out
}

func hasOpt(opts, want string) bool {
	for _, o := range strings.Split(opts, ",") {
		if o == want {
			return true
		}
	}
	return false
}

// ReadOnly reports whether the filesystem at p is mounted read-only. Writes
// there would fail, so Browsy treats the disk as read-only for everyone.
func ReadOnly(p string) bool {
	if inSpaces(p) {
		p = spacesDir
	}
	var st unix.Statfs_t
	if unix.Statfs(p, &st) == nil && st.Flags&unix.ST_RDONLY != 0 {
		return true
	}
	if e := findMount(mountTable(), p); e != nil {
		return e.readOnly
	}
	return false
}

func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return filepath.Clean(p)
}

// findMount returns the entry mounted exactly at p (the last one wins, as
// in the kernel).
func findMount(table []mountEntry, p string) *mountEntry {
	p = resolved(p)
	var found *mountEntry
	for i := range table {
		if table[i].point == p {
			found = &table[i]
		}
	}
	return found
}

// inMountTable reports whether p (after resolving symlinks) is the mount point
// of an entry in /proc/self/mountinfo.
func inMountTable(p string) bool { return findMount(mountTable(), p) != nil }

var networkFS = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "9p": true, "afs": true,
	"fuse.sshfs": true, "fuse.rclone": true, "davfs": true, "fuse.davfs2": true, "glusterfs": true, "ceph": true,
}

// sysRoot is a variable so tests can supply a fake sysfs.
var sysRoot = "/sys"

// onUSB reports whether block device major:minor sits on a USB bus,
// following device-mapper/RAID volumes (e.g. an encrypted USB disk).
func onUSB(major, minor uint32, depth int) bool {
	real, err := filepath.EvalSymlinks(filepath.Join(sysRoot, "dev", "block", fmt.Sprintf("%d:%d", major, minor)))
	if err != nil || depth > 4 {
		return false
	}
	if strings.Contains(real, "/usb") {
		return true
	}
	slaves, _ := os.ReadDir(filepath.Join(real, "slaves"))
	for _, sl := range slaves {
		var ma, mi uint32
		b, _ := os.ReadFile(filepath.Join(real, "slaves", sl.Name(), "dev"))
		if _, err := fmt.Sscanf(strings.TrimSpace(string(b)), "%d:%d", &ma, &mi); err == nil && onUSB(ma, mi, depth+1) {
			return true
		}
	}
	return false
}

// classify works out what a mounted entry is.
func classify(table []mountEntry, p string) (typ, source string) {
	e := findMount(table, p)
	if e == nil {
		return TypeFolder, "" // a plain folder (development) or an unknown mount
	}
	switch {
	case networkFS[e.fsType] || strings.HasPrefix(e.source, "//"):
		return TypeNetwork, e.source
	case e.root != "/":
		return TypeFolder, e.root
	case e.major == 0:
		return TypeFolder, e.fsType // tmpfs, overlay, other virtual filesystems
	case onUSB(e.major, e.minor, 0):
		return TypeUSB, e.source
	}
	return TypeDrive, e.source
}

// unescapeMount decodes the octal escapes (\040 for a space) the kernel uses
// in mount paths.
func unescapeMount(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// List returns one entry per directory directly under root. A directory that
// is not a separate mount point (disk unplugged, fstab "nofail") is reported
// with Mounted=false so the UI can show it as offline. With requireMount off
// (development), every folder counts as mounted.
func List(root string, requireMount bool) ([]Disk, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var rootStat unix.Stat_t
	if err := unix.Stat(root, &rootStat); err != nil {
		return nil, err
	}
	out := []Disk{}
	table := mountTable()
	taken := map[string]bool{}
	var hidden map[string]bool
	if Hidden != nil {
		hidden = Hidden()
	}
	for _, e := range entries {
		taken[e.Name()] = true
		if !e.IsDir() || IsSpacesDir(root, e.Name()) {
			continue
		}
		p := filepath.Join(root, e.Name())
		d := Disk{Name: e.Name(), Path: p}
		var st unix.Stat_t
		if err := unix.Stat(p, &st); err == nil {
			d.Mounted = !requireMount || st.Dev != rootStat.Dev || findMount(table, p) != nil
		}
		// An unmounted folder would report the parent filesystem's size.
		var fs unix.Statfs_t
		if d.Mounted && unix.Statfs(p, &fs) == nil {
			bs := uint64(fs.Bsize)
			d.TotalBytes = fs.Blocks * bs
			d.FreeBytes = fs.Bavail * bs
			d.UsedBytes = (fs.Blocks - fs.Bfree) * bs
		}
		if d.Mounted {
			d.Type, d.Source = classify(table, p)
			d.ReadOnly = fs.Flags&unix.ST_RDONLY != 0
			if e := findMount(table, p); e != nil && e.readOnly {
				d.ReadOnly = true
			}
		}
		if !d.Mounted && hidden[d.Name] {
			continue
		}
		out = append(out, d)
	}
	out = append(out, listSpaces(root, requireMount, uint64(rootStat.Dev), table, taken)...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
