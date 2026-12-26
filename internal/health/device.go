package health

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Block describes the physical disk behind a mounted folder.
type Block struct {
	Name       string // kernel name, e.g. "sdb"
	Major      uint32
	Minor      uint32
	Model      string
	Rotational bool
	Removable  bool
	Node       string // device node usable by smartctl, "" if none found
}

// sysfs and /dev locations; tests point them at fake trees.
var (
	sysRoot = "/sys"
	devRoot = "/dev"
)

// BlockFor finds the whole disk holding the filesystem mounted at dir:
// the folder's device number leads to /sys/dev/block/M:m, which is either the
// disk or a partition of it (then its parent folder is the disk). Device
// mapper and md volumes are followed to their single underlying disk.
func BlockFor(dir string) (*Block, error) {
	var st unix.Stat_t
	if err := unix.Stat(dir, &st); err != nil {
		return nil, err
	}
	major, minor := unix.Major(st.Dev), unix.Minor(st.Dev)
	if major == 0 {
		return nil, errors.New("the filesystem is not on a block device (FUSE, network or virtual filesystem)")
	}
	return blockFromNumber(major, minor, 0)
}

func blockFromNumber(major, minor uint32, depth int) (*Block, error) {
	link := filepath.Join(sysRoot, "dev", "block", fmt.Sprintf("%d:%d", major, minor))
	real, err := filepath.EvalSymlinks(link)
	if err != nil {
		return nil, fmt.Errorf("no block device %d:%d in sysfs", major, minor)
	}
	if exists(filepath.Join(real, "partition")) {
		real = filepath.Dir(real)
	}
	// dm-*/md* volumes: follow to the one disk underneath.
	if slaves, _ := os.ReadDir(filepath.Join(real, "slaves")); len(slaves) > 0 {
		if len(slaves) > 1 || depth > 4 {
			return nil, errors.New("the filesystem spans several disks (RAID or LVM); check them individually")
		}
		maj, min, err := readDevNumber(filepath.Join(real, "slaves", slaves[0].Name(), "dev"))
		if err != nil {
			return nil, err
		}
		return blockFromNumber(maj, min, depth+1)
	}
	b := &Block{Name: filepath.Base(real)}
	if b.Major, b.Minor, err = readDevNumber(filepath.Join(real, "dev")); err != nil {
		return nil, err
	}
	b.Model = strings.TrimSpace(readFile(filepath.Join(real, "device", "model")))
	b.Rotational = strings.TrimSpace(readFile(filepath.Join(real, "queue", "rotational"))) == "1"
	b.Removable = strings.TrimSpace(readFile(filepath.Join(real, "removable"))) == "1"
	b.Node = findNode(b.Name, b.Major, b.Minor)
	return b, nil
}

// findNode looks for a block device node with the given number: /dev/<name>
// first, then anywhere under /dev (Docker may name a passed-through device
// differently, e.g. /dev/disk/by-id/...).
func findNode(name string, major, minor uint32) string {
	want := unix.Mkdev(major, minor)
	match := func(p string) bool {
		var st unix.Stat_t
		return unix.Stat(p, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFBLK && st.Rdev == want
	}
	if p := filepath.Join(devRoot, name); match(p) {
		return p
	}
	found := ""
	filepath.WalkDir(devRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || found != "" {
			return fs.SkipDir
		}
		if d.IsDir() {
			switch d.Name() {
			case "pts", "shm", "mqueue", "hugepages":
				return fs.SkipDir
			}
			return nil
		}
		if match(p) {
			found = p
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func readDevNumber(p string) (uint32, uint32, error) {
	var major, minor uint32
	if _, err := fmt.Sscanf(strings.TrimSpace(readFile(p)), "%d:%d", &major, &minor); err != nil {
		return 0, 0, fmt.Errorf("read %s: %w", p, err)
	}
	return major, minor, nil
}

func readFile(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
