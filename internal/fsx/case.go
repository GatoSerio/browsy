package fsx

import (
	"os"
	"path/filepath"
	"strings"
)

// onDiskCase returns real, an existing path inside realRoot, with each part
// spelled as its folder stores it. On a case-insensitive disk (FAT, exFAT,
// HFS+) "family/FINANCE" opens "family/Finance"; access rules and the
// internal folders are matched by name, so they must see the stored names.
func onDiskCase(realRoot, real string) string {
	if real == realRoot || !caseInsensitive(real) {
		return real
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return real
	}
	cur := realRoot
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, storedName(cur, part))
	}
	return cur
}

// storedName is how dir spells name: name itself if an entry has exactly
// that name, else the entry equal to it ignoring case.
func storedName(dir, name string) string {
	f, err := os.Open(dir)
	if err != nil {
		return name
	}
	defer f.Close()
	match := ""
	for {
		names, err := f.Readdirnames(256)
		for _, n := range names {
			if n == name {
				return n
			}
			if match == "" && strings.EqualFold(n, name) {
				match = n
			}
		}
		if err != nil {
			break
		}
	}
	if match != "" {
		return match
	}
	return name
}

// EntryName is how dir stores name, on case-insensitive disks (see
// onDiskCase); elsewhere name itself. Use it for names joined onto a
// resolved folder before access checks.
func EntryName(dir, name string) string {
	if !caseInsensitive(dir) {
		return name
	}
	return storedName(dir, name)
}

// CaseInsensitive reports whether the filesystem at p matches names
// ignoring case (FAT, exFAT, HFS+).
func CaseInsensitive(p string) bool { return caseInsensitive(p) }
