// Package fsx contains filesystem helpers. Resolve is the single gate every
// user-supplied path must pass through before touching the disk.
package fsx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var ErrOutsideRoot = errors.New("path escapes disk root")

// Resolve joins a user-supplied relative path onto root and guarantees the
// result (after resolving symlinks) stays inside root. The target itself may
// not exist yet (e.g. mkdir/upload); in that case its nearest existing parent
// is checked instead.
func Resolve(root, rel string) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", ErrOutsideRoot
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	realRoot, err = filepath.Abs(realRoot)
	if err != nil {
		return "", err
	}

	// Clean as if rel were absolute, so ".." can never climb above "/".
	cleaned := filepath.Clean("/" + filepath.ToSlash(rel))
	full := filepath.Join(realRoot, cleaned)

	// Walk up to the deepest component that exists and resolve symlinks there.
	existing, rest := full, ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", ErrOutsideRoot
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}
	if !within(realRoot, real) {
		return "", ErrOutsideRoot
	}
	return filepath.Join(onDiskCase(realRoot, real), rest), nil
}

func within(root, p string) bool {
	if p == root {
		return true
	}
	return strings.HasPrefix(p, root+string(filepath.Separator))
}
