package disks

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// TypeSpace is a space: a folder an admin made inside the spaces folder,
// shown at the top level beside the disks.
const TypeSpace = "space"

// Hidden, when set, returns the names of empty folders an admin removed from
// the list. They are left out while nothing is mounted there.
var Hidden func() map[string]bool

// spacesDir is the folder under the disks root that holds the spaces
// ("" when spaces are off). Set once at startup with SetSpaces.
var spacesDir string

// SetSpaces names the folder under root that holds the spaces. It is not
// listed itself: each folder inside it is, as a space.
func SetSpaces(root, name string) {
	spacesDir = ""
	if name != "" {
		spacesDir = filepath.Join(root, name)
	}
}

// SpacesDir is the folder that holds the spaces, or "".
func SpacesDir() string { return spacesDir }

// IsSpacesDir reports whether name, under root, is the spaces folder.
func IsSpacesDir(root, name string) bool {
	return spacesDir != "" && filepath.Join(root, name) == spacesDir
}

// spaceName reports whether name can be a space: one plain folder name that
// is not hidden.
func spaceName(name string) bool {
	return name != "" && name != ".." && !strings.HasPrefix(name, ".") && !strings.ContainsAny(name, "/\x00")
}

// Dir is the folder of the disk or space called name. A disk wins over a
// space of the same name (making one refuses that anyway).
func Dir(root, name string) string {
	p := filepath.Join(root, name)
	if spacesDir == "" || !spaceName(name) || filepath.Dir(spacesDir) != filepath.Clean(root) {
		return p
	}
	if _, err := os.Lstat(p); err == nil {
		return p
	}
	sp := filepath.Join(spacesDir, name)
	if fi, err := os.Lstat(sp); err == nil && fi.IsDir() {
		return sp
	}
	return p
}

// inSpaces reports whether p is a space's folder: one folder directly in the
// spaces folder. A space is as mounted, and as read-only, as that folder.
func inSpaces(p string) bool {
	return spacesDir != "" && filepath.Dir(filepath.Clean(p)) == spacesDir && spaceName(filepath.Base(p))
}

// listSpaces adds the spaces to a listing of root. taken holds the names
// already under root: a space never hides a disk.
func listSpaces(root string, requireMount bool, rootDev uint64, table []mountEntry, taken map[string]bool) []Disk {
	if spacesDir == "" || filepath.Dir(spacesDir) != filepath.Clean(root) {
		return nil
	}
	var st unix.Stat_t
	if unix.Stat(spacesDir, &st) != nil {
		return nil
	}
	mounted := !requireMount || st.Dev != rootDev || findMount(table, spacesDir) != nil
	entries, err := os.ReadDir(spacesDir)
	if err != nil {
		return nil
	}
	var fs unix.Statfs_t
	haveFS := mounted && unix.Statfs(spacesDir, &fs) == nil
	ro := haveFS && fs.Flags&unix.ST_RDONLY != 0
	if e := findMount(table, spacesDir); e != nil && e.readOnly {
		ro = true
	}
	var out []Disk
	for _, e := range entries {
		if !e.IsDir() || !spaceName(e.Name()) || taken[e.Name()] {
			continue
		}
		d := Disk{Name: e.Name(), Path: filepath.Join(spacesDir, e.Name()), Mounted: mounted, Type: TypeSpace, ReadOnly: ro}
		if haveFS {
			bs := uint64(fs.Bsize)
			d.TotalBytes = fs.Blocks * bs
			d.FreeBytes = fs.Bavail * bs
			d.UsedBytes = (fs.Blocks - fs.Bfree) * bs
		}
		out = append(out, d)
	}
	return out
}
