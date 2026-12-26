package fsx

import "golang.org/x/sys/unix"

// caseInsensitive reports filesystems that match names ignoring case.
func caseInsensitive(p string) bool {
	var st unix.Statfs_t
	if unix.Statfs(p, &st) != nil {
		return false
	}
	switch uint64(st.Type) {
	case 0x4d44, // vfat, msdos
		0x2011bab0, // exfat
		0x482b:     // hfsplus
		return true
	}
	return false
}
