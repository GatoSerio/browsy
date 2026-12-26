package mounter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Runner runs a host command (mount, umount, blkid) and returns its output.
type Runner interface {
	Run(name string, args ...string) (string, error)
	// RunAt runs a command with dir as its file descriptor 3, so that it
	// can name that exact folder as /proc/self/fd/3 (fdTarget).
	RunAt(dir *os.File, name string, args ...string) (string, error)
}

// fdTarget is how a command started by RunAt names its folder. The kernel
// resolves it to the folder the helper opened, whatever happens to the
// folder's path in between (a swapped link can't redirect a mount).
const fdTarget = "/proc/self/fd/3"

type execRunner struct{}

func (execRunner) Run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (execRunner) RunAt(dir *os.File, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.ExtraFiles = []*os.File{dir} // becomes fd 3
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// runSmartctl runs smartctl with a fixed environment and returns its JSON.
// smartctl reports the disk's state in its exit bits, so a non-zero exit is
// not an error here: the JSON says it all.
func runSmartctl(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, smartctlTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, smartctlCmd, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	// Once smartctl is killed, don't wait for its output pipe to close: a
	// child it left behind could hold it open forever.
	cmd.WaitDelay = smartctlWaitDelay
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ctx.Err() == nil {
		err = nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		err = errors.New("smartctl is not installed on the host (sudo apt install smartmontools)")
	}
	return out, err
}

var (
	smartctlCmd       = "smartctl"
	smartctlWaitDelay = 5 * time.Second
	// smartctlTimeout: longest a smartctl run may take before it is killed.
	smartctlTimeout = 2 * time.Minute
)

// Errors the API maps to status codes.
var (
	ErrUnknownDisk = errors.New("no such disk in the helper's config")
	ErrNotPresent  = errors.New("the disk is not plugged in")
	ErrNotAllowed  = errors.New("the helper's config does not allow this mode for this disk")
	ErrOther       = errors.New("something else is mounted at this disk's folder; leaving it alone")
)

// BusyError: the disk could not be unmounted because files on it are open.
type BusyError struct{ Users []string }

func (e *BusyError) Error() string {
	return "files on the disk are in use: " + strings.Join(e.Users, "; ")
}

// MountError carries the mount command's message, with a hint when one helps.
type MountError struct{ Msg string }

func (e *MountError) Error() string { return e.Msg }

type DiskStatus struct {
	Name    string   `json:"name"`
	Present bool     `json:"present"`           // plugged in
	Mounted bool     `json:"mounted"`           // mounted at its folder by us
	Mode    string   `json:"mode,omitempty"`    // "ro" or "rw" while mounted
	FS      string   `json:"fs,omitempty"`      // filesystem type
	Modes   []string `json:"modes"`             // modes the config allows
	NoRW    string   `json:"noRW,omitempty"`    // why "writable" is not offered
	Wanted  string   `json:"wanted"`            // remembered state: "ro", "rw" or "off"
	Other   string   `json:"other,omitempty"`   // something else mounted at its folder
	Problem string   `json:"problem,omitempty"` // last automatic mount error
}

// Unknown is a USB filesystem that is plugged in but not in the config.
type Unknown struct {
	Device    string `json:"device"`
	UUID      string `json:"uuid"`
	FS        string `json:"fs"`
	Label     string `json:"label,omitempty"`
	Size      uint64 `json:"size"`
	MountedAt string `json:"mountedAt,omitempty"` // mounted elsewhere (fstab, by hand)
	Line      string `json:"line"`                // config line to add it
}

type Status struct {
	Root    string       `json:"root"`
	Disks   []DiskStatus `json:"disks"`
	Unknown []Unknown    `json:"unknown"`
}

type Manager struct {
	cfg Config
	run Runner

	// Host paths, replaced in tests.
	DevDir    string // /dev/disk/by-uuid
	MountInfo string // /proc/self/mountinfo
	ProcDir   string // /proc
	SysBlock  string // /sys/class/block
	Logf      func(format string, a ...any)

	// CheckDir refuses a folder that someone other than root could change
	// (TrustedDir); tests that work under /tmp replace it.
	CheckDir func(dir string) error
	// Smartctl runs smartctl; tests replace it.
	Smartctl func(ctx context.Context, args ...string) ([]byte, error)

	// rootReal is the mount root with links resolved (see root).
	rootMu   sync.Mutex
	rootReal string

	mu sync.Mutex
	// SMART: one smartctl per disk at a time, and at most smartSlots in
	// all, so a disk that hangs only blocks itself.
	smartMu   sync.Mutex
	smartDisk map[string]chan struct{} // device → its lock
	smartSem  chan struct{}
	// blkid: one listing at a time, shared by every caller that asks
	// while it runs, so a device that hangs blkid holds up one run only.
	blkidMu  sync.Mutex
	blkidRun *blkidCall
	wanted   map[string]string // disk → "ro", "rw" or "off"
	problems map[string]string // disk → last automatic mount error
}

func NewManager(cfg Config, run Runner) *Manager {
	if run == nil {
		run = execRunner{}
	}
	m := &Manager{cfg: cfg, run: run,
		DevDir: "/dev/disk/by-uuid", MountInfo: "/proc/self/mountinfo", ProcDir: "/proc", SysBlock: "/sys/class/block",
		Logf: log.Printf, CheckDir: TrustedDir, Smartctl: runSmartctl,
		smartDisk: map[string]chan struct{}{}, smartSem: make(chan struct{}, smartSlots),
		wanted: map[string]string{}, problems: map[string]string{}}
	if b, err := os.ReadFile(cfg.StateFile); err == nil {
		json.Unmarshal(b, &m.wanted)
	}
	return m
}

func (m *Manager) Config() Config { return m.cfg }

// CheckPaths makes sure the mount root, the socket's folder and the state
// file's folder exist (with create) and that only root can change them or
// any folder above them. The helper refuses to start otherwise: whoever
// could rename things there could make it mount a disk over a system folder
// or hand the socket to someone else.
func (m *Manager) CheckPaths(create bool) error {
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{{m.cfg.Root, 0o755}, {filepath.Dir(m.cfg.Socket), 0o755}, {filepath.Dir(m.cfg.StateFile), 0o700}} {
		if create {
			if _, err := os.Lstat(d.path); errors.Is(err, fs.ErrNotExist) {
				if err := os.MkdirAll(d.path, d.mode); err != nil {
					return err
				}
				// The service runs with UMask=0077; Browsy must be able to
				// reach the disks and the socket.
				if err := os.Chmod(d.path, d.mode); err != nil {
					return err
				}
			}
		}
		if err := m.CheckDir(d.path); err != nil {
			return err
		}
		if d.path == m.cfg.Root {
			if err := m.resolveRoot(); err != nil {
				return err
			}
		}
	}
	return nil
}

// resolveRoot resolves the mount root once, at startup: the root may be a
// link the admin made, but the kernel lists mounts by their real path, so
// the helper must name its mount points by that path to recognise them.
func (m *Manager) resolveRoot() error {
	real, err := filepath.EvalSymlinks(m.cfg.Root)
	if err != nil {
		return err
	}
	if err := m.CheckDir(real); err != nil {
		return err
	}
	m.rootMu.Lock()
	m.rootReal = real
	m.rootMu.Unlock()
	return nil
}

// root is the mount root's real path: as resolved at startup (CheckPaths),
// or else the first time it exists. Until then, the path in the config.
func (m *Manager) root() string {
	m.rootMu.Lock()
	defer m.rootMu.Unlock()
	if m.rootReal == "" {
		real, err := filepath.EvalSymlinks(m.cfg.Root)
		if err != nil {
			return m.cfg.Root
		}
		m.rootReal = real
	}
	return m.rootReal
}

// TrustedDir checks that dir, every folder above it, and the same for the
// folder it leads to if links are involved, belong to root and can't be
// written by group or others.
func TrustedDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("%s: not an absolute path", dir)
	}
	if err := trustedChain(dir); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if real != filepath.Clean(dir) {
		return trustedChain(real)
	}
	return nil
}

func trustedChain(dir string) error {
	for p := filepath.Clean(dir); ; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			return fmt.Errorf("%s: can't read its owner", p)
		}
		fix := fmt.Sprintf("browsy-mounter runs as root and mounts disks under %s; whoever can change %s could make it mount a disk over a system folder. Fix: sudo chown root:root %s && sudo chmod go-w %s", dir, p, p, p)
		if st.Uid != 0 {
			return fmt.Errorf("%s belongs to user id %d, not root. %s", p, st.Uid, fix)
		}
		if fi.Mode()&fs.ModeSymlink == 0 && fi.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s can be written by its group or by everyone (mode %04o). %s", p, fi.Mode().Perm(), fix)
		}
		if p == "/" {
			return nil
		}
	}
}

// Prepare creates the mount point of every configured disk, so Browsy lists
// them (as not connected) before they are mounted.
func (m *Manager) Prepare() {
	for _, d := range m.cfg.Disks {
		f, err := m.openPoint(d, true)
		if err != nil {
			m.Logf("%s: create %s: %v", d.Name, m.point(d), err)
			continue
		}
		f.Close()
	}
}

func (m *Manager) point(d Disk) string { return filepath.Join(m.root(), d.Name) }

// openPoint opens the disk's mount point, creating it if asked. It must be
// a real folder directly in the root: the open does not follow a link in
// its place, and the folder is opened from the root's own descriptor. The
// result is an O_PATH descriptor to hand to mount as fdTarget. Opened while
// a disk is mounted there, it is the mounted disk's top folder.
func (m *Manager) openPoint(d Disk, create bool) (*os.File, error) {
	if _, err := os.Lstat(m.root()); create && errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(m.cfg.Root, 0o755); err != nil {
			return nil, err
		}
		if err := os.Chmod(m.cfg.Root, 0o755); err != nil {
			return nil, err
		}
	}
	rootReal := m.root()
	if err := m.CheckDir(rootReal); err != nil {
		return nil, &MountError{err.Error()}
	}
	rootFD, err := unix.Open(rootReal, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: rootReal, Err: err}
	}
	defer unix.Close(rootFD)
	created := false
	if create {
		switch err := unix.Mkdirat(rootFD, d.Name, 0o755); {
		case err == nil:
			created = true
		case !errors.Is(err, unix.EEXIST):
			return nil, &os.PathError{Op: "mkdir", Path: m.point(d), Err: err}
		}
	}
	fd, err := unix.Openat(rootFD, d.Name, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return nil, &MountError{fmt.Sprintf("%s is not a plain folder (a link or a file); the helper only mounts at plain folders. Remove it and try again.", m.point(d))}
		}
		return nil, &os.PathError{Op: "open", Path: m.point(d), Err: err}
	}
	f := os.NewFile(uintptr(fd), m.point(d))
	if created {
		// Through the descriptor, so it is the folder just made. The
		// service runs with UMask=0077, and Browsy must see the folder.
		if err := os.Chmod(fmt.Sprintf("/proc/self/fd/%d", fd), 0o755); err != nil {
			f.Close()
			return nil, err
		}
	}
	return f, nil
}

// plainPoint checks, before an unmount by path, that the root is still
// trusted and the mount point is a folder, not a link put in its place.
// (umount has no way to take a descriptor: an open one keeps the disk busy.)
func (m *Manager) plainPoint(d Disk) error {
	if err := m.CheckDir(m.root()); err != nil {
		return &MountError{err.Error()}
	}
	if fi, err := os.Lstat(m.point(d)); err != nil || !fi.IsDir() {
		return &MountError{fmt.Sprintf("%s is not a plain folder; leaving it alone.", m.point(d))}
	}
	return nil
}

// device returns the disk's device (/dev/sdX1) if it is plugged in.
func (m *Manager) device(d Disk) (string, bool) {
	link := filepath.Join(m.DevDir, d.UUID)
	if _, err := os.Stat(link); err != nil {
		// by-uuid keeps blkid's case (NTFS upper, ext4 lower); accept either.
		entries, _ := os.ReadDir(m.DevDir)
		found := false
		for _, e := range entries {
			if strings.EqualFold(e.Name(), d.UUID) {
				link, found = filepath.Join(m.DevDir, e.Name()), true
				break
			}
		}
		if !found {
			return "", false
		}
	}
	dev, err := filepath.EvalSymlinks(link)
	if err != nil {
		return "", false
	}
	return dev, true
}

type mountEntry struct {
	point, fsType, source string
	ro                    bool
}

func (m *Manager) table() []mountEntry {
	data, err := os.ReadFile(m.MountInfo)
	if err != nil {
		return nil
	}
	var out []mountEntry
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 7 {
			continue
		}
		e := mountEntry{point: unescape(f[4]), ro: hasOpt(f[5], "ro")}
		for i := 6; i < len(f); i++ {
			if f[i] == "-" && i+2 < len(f) {
				e.fsType, e.source = f[i+1], unescape(f[i+2])
				if i+3 < len(f) && hasOpt(f[i+3], "ro") {
					e.ro = true
				}
				break
			}
		}
		out = append(out, e)
	}
	return out
}

// entry returns what is mounted at p (the last mount wins, as in the kernel).
func (m *Manager) entry(p string) *mountEntry {
	var found *mountEntry
	t := m.table()
	for i := range t {
		if t[i].point == p {
			found = &t[i]
		}
	}
	return found
}

func hasOpt(opts, want string) bool {
	for _, o := range strings.Split(opts, ",") {
		if o == want {
			return true
		}
	}
	return false
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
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

// sameDevice: is the mount's source our device? (ntfs-3g shows /dev/sdX too.)
func sameDevice(source, dev string) bool {
	if source == dev {
		return true
	}
	r, err := filepath.EvalSymlinks(source)
	return err == nil && r == dev
}

// detectFS is the filesystem type blkid finds on dev, "" if it can't tell.
func (m *Manager) detectFS(dev string) string {
	out, err := m.run.Run("blkid", "-p", "-o", "value", "-s", "TYPE", dev)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// fsFamily groups the names one filesystem goes by (the kernel's ext4
// driver also mounts ext2 and ext3; ntfs3 and ntfs-3g both read NTFS).
func fsFamily(fs string) string {
	switch fs {
	case "ntfs", "ntfs3", "ntfs-3g":
		return "ntfs"
	case "ext2", "ext3", "ext4":
		return "ext"
	}
	return fs
}

func isHFS(fs string) bool { return fs == "hfsplus" || fs == "hfs" }

func noRW(d Disk, fs string) string {
	switch {
	case !d.Allows("rw"):
		return "The helper's config allows this disk read-only only."
	case isHFS(fs):
		return "Linux can't safely write to Mac (HFS+) disks."
	}
	return ""
}

// options are the only mount options ever used: the mode plus no setuid
// programs, device files or executables from the disk, and an owner for
// filesystems that have none.
func (m *Manager) options(fs, mode string) string {
	o := []string{mode, "nosuid", "nodev", "noexec"}
	owner := fmt.Sprintf("uid=%d,gid=%d", m.cfg.UID, m.cfg.GID)
	switch fs {
	case "ntfs", "ntfs3", "ntfs-3g", "exfat", "vfat":
		o = append(o, owner, "fmask=0133", "dmask=0022")
	case "hfsplus", "hfs":
		o = append(o, owner)
	}
	return strings.Join(o, ",")
}

// Status reports every configured disk, and USB filesystems not configured.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{Root: m.cfg.Root, Disks: []DiskStatus{}, Unknown: m.unknown()}
	for _, d := range m.cfg.Disks {
		s := DiskStatus{Name: d.Name, Modes: d.Modes, Wanted: m.wantedOf(d.Name), Problem: m.problems[d.Name]}
		dev, present := m.device(d)
		s.Present = present
		if present {
			s.FS = d.FS
		}
		if e := m.entry(m.point(d)); e != nil {
			if present && sameDevice(e.source, dev) {
				s.Mounted = true
				s.Mode = map[bool]string{true: "ro", false: "rw"}[e.ro]
			} else {
				s.Other = e.source
			}
		}
		s.NoRW = noRW(d, s.FS)
		st.Disks = append(st.Disks, s)
	}
	return st
}

func (m *Manager) wantedOf(name string) string {
	if w := m.wanted[name]; w != "" {
		return w
	}
	return "off"
}

// Mount mounts the disk in mode ("ro" or "rw"), or switches it if it is
// already mounted the other way.
func (m *Manager) Mount(name, mode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mount(name, mode)
}

func (m *Manager) mount(name, mode string) error {
	d, ok := m.cfg.Disk(name)
	if !ok {
		return ErrUnknownDisk
	}
	if mode != "ro" && mode != "rw" {
		return fmt.Errorf("mode must be ro or rw")
	}
	if !d.Allows(mode) {
		return ErrNotAllowed
	}
	dev, ok := m.device(d)
	if !ok {
		return ErrNotPresent
	}
	fs := d.FS
	if fs == "" {
		return &MountError{"The helper's config has no fs= for this disk."}
	}
	if !knownFS[fs] {
		return &MountError{fmt.Sprintf("Unsupported filesystem %q.", fs)}
	}
	if mode == "rw" && isHFS(fs) {
		return &MountError{"Linux can't safely write to Mac (HFS+) disks; mount it read-only."}
	}
	// What is plugged in must have the filesystem the config names: a UUID
	// alone is easy to copy onto another disk or USB stick.
	if got := m.detectFS(dev); got != "" && fsFamily(got) != fsFamily(fs) {
		return &MountError{fmt.Sprintf("The disk plugged in with this UUID has a %s filesystem, but the helper's config says fs=%s. Not mounting it: it may be a different disk using the same UUID.", got, fs)}
	}
	point := m.point(d)
	// Mounted as root: the folder must be a real folder where it says it
	// is, and mount is pointed at the opened folder itself, not its path
	// (see openPoint and fdTarget).
	f, err := m.openPoint(d, true)
	if err != nil {
		return err
	}
	defer func() { f.Close() }()
	was := "" // the mode an ntfs-3g disk had before it was unmounted to switch
	if e := m.entry(point); e != nil {
		if !sameDevice(e.source, dev) {
			return ErrOther
		}
		if e.ro == (mode == "ro") {
			m.setWanted(name, mode)
			return nil
		}
		if e.fsType == "fuseblk" { // ntfs-3g can't switch in place
			f.Close() // an open descriptor would keep the disk busy
			if err := m.plainPoint(d); err != nil {
				return err
			}
			if out, err := m.run.Run("umount", point); err != nil {
				return m.unmountError(point, out)
			}
			was = "rw"
			if e.ro {
				was = "ro"
			}
			if f, err = m.openPoint(d, false); err != nil {
				return err
			}
		} else {
			// Without its path, mount can't look up the current options,
			// and some drivers (ntfs3) reset what a remount leaves out to
			// their defaults: every option is given again, the owner
			// included, for the driver actually in use.
			if out, err := m.run.RunAt(f, "mount", "-c", "-o", "remount,"+m.options(remountFS(e.fsType, fs), mode), fdTarget); err != nil {
				return m.mountError(fs, mode, out)
			}
			m.setWanted(name, mode)
			m.Logf("%s: switched to %s", name, mode)
			return nil
		}
	}
	kfs := fs
	if fs == "ntfs" {
		kfs = "ntfs3" // the kernel driver; ntfs-3g is the fallback
	}
	out, err := m.mountAt(f, fs, kfs, mode, dev)
	if err != nil {
		if was != "" {
			// Put the disk back the way it was rather than leave it gone.
			if _, err2 := m.mountAt(f, fs, kfs, was, dev); err2 != nil {
				m.Logf("%s: couldn't mount it %s again: %v", name, was, err2)
			}
		}
		return m.mountError(fs, mode, out)
	}
	// ntfs-3g quietly mounts read-only what it can't write (a read-only
	// device, a hibernated Windows): don't report rw when it isn't.
	if e := m.entry(point); e != nil && mode == "rw" && e.ro {
		m.setWanted(name, "ro")
		return &MountError{"The disk was mounted read-only: it can't be written now (is Windows hibernated, or the device write-protected?)."}
	}
	m.setWanted(name, mode)
	m.Logf("%s: mounted %s (%s) at %s", name, mode, fs, point)
	return nil
}

// mountAt mounts dev on the folder f is open at, with ntfs-3g as the
// fallback for fs=ntfs.
func (m *Manager) mountAt(f *os.File, fs, kfs, mode, dev string) (string, error) {
	// -c: mount must not resolve fdTarget into a path of its own.
	out, err := m.run.RunAt(f, "mount", "-c", "-t", kfs, "-o", m.options(fs, mode), dev, fdTarget)
	if err != nil && fs == "ntfs" && hasCommand("ntfs-3g") {
		out2, err2 := m.run.RunAt(f, "mount", "-c", "-t", "ntfs-3g", "-o", m.options("ntfs-3g", mode), dev, fdTarget)
		if err2 == nil {
			return out2, nil
		}
		out = out + "\n" + out2
	}
	return out, err
}

// remountFS is the filesystem whose options a remount repeats: the type
// the kernel reports for the mount (ntfs3 for fs=ntfs, say), or the
// configured one if the kernel's name is not one the helper knows.
func remountFS(mounted, configured string) string {
	if knownFS[mounted] {
		return mounted
	}
	return configured
}

var hasCommand = defaultHasCommand

func defaultHasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (m *Manager) mountError(fs, mode, out string) error {
	msg := lastLine(out)
	if msg == "" {
		msg = "mount failed"
	}
	low := strings.ToLower(out)
	if strings.HasPrefix(fs, "ntfs") && mode == "rw" && (strings.Contains(low, "dirty") || strings.Contains(low, "unclean") || strings.Contains(low, "hibernat")) {
		msg += " — Windows didn't shut this disk down cleanly (or Fast Startup is on). Check it in Windows (chkdsk), or mount it read-only."
	}
	return &MountError{msg}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// Unmount unmounts the disk; it refuses while files on it are open.
func (m *Manager) Unmount(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.cfg.Disk(name)
	if !ok {
		return ErrUnknownDisk
	}
	point := m.point(d)
	e := m.entry(point)
	if e == nil {
		m.setWanted(name, "off")
		return nil
	}
	if dev, present := m.device(d); present && !sameDevice(e.source, dev) {
		return ErrOther
	}
	if err := m.plainPoint(d); err != nil {
		return err
	}
	if out, err := m.run.Run("umount", point); err != nil {
		return m.unmountError(point, out)
	}
	m.setWanted(name, "off")
	m.Logf("%s: unmounted", name)
	return nil
}

func (m *Manager) unmountError(point, out string) error {
	if users := m.users(point); len(users) > 0 {
		return &BusyError{users}
	}
	if msg := lastLine(out); msg != "" {
		return &MountError{msg}
	}
	return &MountError{"unmount failed"}
}

// users lists the programs with files or folders open on the disk.
func (m *Manager) users(point string) []string {
	procs, _ := os.ReadDir(m.ProcDir)
	seen := map[string]bool{}
	var out []string
	under := func(p string) (string, bool) {
		if p == point {
			return "/", true
		}
		if strings.HasPrefix(p, point+"/") {
			return strings.TrimPrefix(p, point), true
		}
		return "", false
	}
	for _, pr := range procs {
		if _, err := strconv.Atoi(pr.Name()); err != nil {
			continue
		}
		dir := filepath.Join(m.ProcDir, pr.Name())
		var paths []string
		if cwd, err := os.Readlink(filepath.Join(dir, "cwd")); err == nil {
			paths = append(paths, cwd)
		}
		fds, _ := os.ReadDir(filepath.Join(dir, "fd"))
		for _, fd := range fds {
			if t, err := os.Readlink(filepath.Join(dir, "fd", fd.Name())); err == nil {
				paths = append(paths, t)
			}
		}
		comm, _ := os.ReadFile(filepath.Join(dir, "comm"))
		for _, p := range paths {
			if rel, ok := under(p); ok {
				u := fmt.Sprintf("%s (%s)", strings.TrimSpace(string(comm)), rel)
				if !seen[u] {
					seen[u] = true
					out = append(out, u)
				}
			}
		}
	}
	sort.Strings(out)
	if len(out) > 8 {
		out = append(out[:8], fmt.Sprintf("and %d more", len(out)-8))
	}
	return out
}

func (m *Manager) setWanted(name, w string) {
	delete(m.problems, name)
	if m.wanted[name] == w {
		return
	}
	m.wanted[name] = w
	if m.cfg.StateFile == "" {
		return
	}
	b, _ := json.MarshalIndent(m.wanted, "", "  ")
	os.MkdirAll(filepath.Dir(m.cfg.StateFile), 0o700)
	tmp := m.cfg.StateFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		os.Rename(tmp, m.cfg.StateFile)
	}
}

// Tick puts disks back: one plugged in (or present at boot) that was
// mounted gets mounted again, and one pulled out while mounted is detached
// so its folder doesn't point at a dead device. Automatic mounts are always
// read-only: anyone can plug in a stick posing as a disk, so making a disk
// writable takes a deliberate action in Browsy.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.cfg.Disks {
		want := m.wantedOf(d.Name)
		point := m.point(d)
		_, present := m.device(d)
		e := m.entry(point)
		switch {
		case e != nil && !present && e.source != "" && strings.HasPrefix(e.source, "/dev/") && !exists(e.source):
			if err := m.plainPoint(d); err != nil {
				m.Logf("%s: unplugged while mounted; not detaching: %v", d.Name, err)
				continue
			}
			if out, err := m.run.Run("umount", "-l", point); err != nil {
				m.Logf("%s: unplugged while mounted; detach failed: %s", d.Name, lastLine(out))
			} else {
				m.Logf("%s: unplugged while mounted; detached", d.Name)
			}
		case e == nil && present && (want == "ro" || want == "rw"):
			if m.problems[d.Name] != "" {
				continue // tried and failed; wait for a manual mount
			}
			if err := m.mount(d.Name, "ro"); err != nil {
				m.problems[d.Name] = err.Error()
				m.Logf("%s: automatic mount (read-only) failed: %v", d.Name, err)
			} else if want == "rw" {
				m.Logf("%s: mounted read-only; it was writable before: make it writable again in Browsy", d.Name)
			}
		case !present:
			delete(m.problems, d.Name) // unplugged: try again next time
		}
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9._-]+`)

// unknown lists USB filesystems that are plugged in but not configured.
func (m *Manager) unknown() []Unknown {
	out := []Unknown{}
	known := map[string]bool{}
	for _, d := range m.cfg.Disks {
		known[strings.ToLower(d.UUID)] = true
	}
	entries, _ := os.ReadDir(m.SysBlock)
	mounts := m.table()
	used := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") || strings.HasPrefix(name, "sr") {
			continue
		}
		real, err := filepath.EvalSymlinks(filepath.Join(m.SysBlock, name))
		if err != nil || !strings.Contains(real, "/usb") {
			continue
		}
		// A whole disk with partitions: the partitions are listed on their own.
		if !exists(filepath.Join(real, "partition")) {
			if subs, _ := os.ReadDir(real); hasPartition(real, subs) {
				continue
			}
		}
		dev := "/dev/" + name
		info, err := m.run.Run("blkid", "-o", "export", dev)
		if err != nil {
			continue
		}
		kv := map[string]string{}
		for _, l := range strings.Split(info, "\n") {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
				kv[k] = v
			}
		}
		u := Unknown{Device: dev, UUID: kv["UUID"], FS: kv["TYPE"], Label: kv["LABEL"]}
		if u.UUID == "" || u.FS == "" || known[strings.ToLower(u.UUID)] || u.FS == "swap" || u.FS == "crypto_LUKS" {
			continue
		}
		if b, err := os.ReadFile(filepath.Join(real, "size")); err == nil {
			n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
			u.Size = n * 512
		}
		for _, mt := range mounts {
			if sameDevice(mt.source, dev) {
				u.MountedAt = mt.point
				break
			}
		}
		slug := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(u.Label), "-"), "-.")
		if slug == "" || !nameRe.MatchString(slug) {
			slug = "disk-" + strings.ToLower(u.UUID[:min(4, len(u.UUID))])
		}
		for used[slug] {
			slug += "-2"
		}
		used[slug] = true
		modes := "ro,rw"
		if isHFS(u.FS) {
			modes = "ro"
		}
		u.Line = fmt.Sprintf("disk %s uuid=%s fs=%s modes=%s", slug, u.UUID, u.FS, modes)
		out = append(out, u)
	}
	return out
}

func hasPartition(real string, subs []os.DirEntry) bool {
	for _, s := range subs {
		if exists(filepath.Join(real, s.Name(), "partition")) {
			return true
		}
	}
	return false
}

// ---- SMART ----

// SmartResult is smartctl's JSON output for one disk, and the device read.
type SmartResult struct {
	Device string `json:"device"`
	Output string `json:"output"`
}

// The only smartctl runs the helper makes, by name: reading the SMART data
// without waking a sleeping disk, and starting a self-test.
var smartOps = map[string][]string{
	"info":  {"-a", "-n", "standby"},
	"short": {"-t", "short"},
	"long":  {"-t", "long"},
}

// Device types Browsy tries: automatic, and SCSI-to-ATA translation (most
// USB bridges).
var smartTypes = map[string]bool{"": true, "sat": true}

var blockNameRe = regexp.MustCompile(`^[a-z][a-z0-9]{1,31}$`)

// Smart runs smartctl on the whole disk holding a configured disk's
// filesystem, so Browsy needs no access to the disk devices itself. Only
// disks in the config, only the operations in smartOps, and the command
// line is fixed: nothing Browsy sends is passed to smartctl as is.
func (m *Manager) Smart(ctx context.Context, name, op, devType string) (*SmartResult, error) {
	opArgs, ok := smartOps[op]
	if !ok {
		return nil, fmt.Errorf("op must be info, short or long")
	}
	if !smartTypes[devType] {
		return nil, fmt.Errorf("type must be empty or sat")
	}
	d, ok := m.cfg.Disk(name)
	if !ok {
		return nil, ErrUnknownDisk
	}
	dev, err := m.smartDevice(ctx, d, op)
	if err != nil {
		return nil, err
	}
	node, err := m.wholeDisk(dev)
	if err != nil {
		return nil, &MountError{err.Error()}
	}
	args := append([]string{"--json"}, opArgs...)
	if devType != "" {
		args = append(args, "-d", devType)
	}
	args = append(args, node)

	releaseSlot, releaseLock, err := m.smartLock(ctx, node)
	if err != nil {
		return nil, err
	}
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	ended := make(chan struct{}) // closed when m.Smartctl has returned
	runCtx, cancel := context.WithTimeout(ctx, smartctlTimeout)
	grace := 2 * smartctlWaitDelay
	go func() {
		// The disk's lock is let go only when smartctl has ended: a disk
		// that hangs keeps its own lock, not everyone's.
		defer releaseLock()
		defer releaseSlot()
		defer close(ended)
		out, err := m.Smartctl(runCtx, args...)
		done <- result{out, err}
	}()
	go func() {
		defer cancel()
		// smartctl is killed when runCtx ends. One stuck in the kernel (D
		// state) can't die until the disk answers, which may be never:
		// past the kill and WaitDelay it no longer counts against the
		// slots, so other disks keep working. It still holds its disk's
		// lock, so each disk has at most one such smartctl.
		select {
		case <-ended:
			return
		case <-runCtx.Done():
		}
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-ended:
		case <-t.C:
			m.Logf("%s: smartctl on %s did not end after it was killed (stuck in the kernel?); the disk stays busy until it does, other disks go on", name, node)
			releaseSlot()
		}
	}()
	var out []byte
	select {
	case r := <-done:
		if r.err != nil {
			return nil, &MountError{"smartctl: " + r.err.Error()}
		}
		out = r.out
	case <-ctx.Done():
		return nil, &MountError{"smartctl: the disk did not answer in time"}
	}
	if len(out) > 4<<20 {
		return nil, &MountError{"smartctl: output too large"}
	}
	if op != "info" {
		m.Logf("%s: started a %s SMART self-test on %s", name, op, node)
	}
	return &SmartResult{Device: node, Output: string(out)}, nil
}

// smartDevice is the device (partition) SMART is read for. The UUID alone
// is easy to copy onto another disk or stick, so: while the disk is
// mounted at its folder, the device mounted there (checked when the helper
// mounted it); otherwise only reads, and only if exactly one device has
// the UUID. Self-tests need the disk mounted.
func (m *Manager) smartDevice(ctx context.Context, d Disk, op string) (string, error) {
	if e := m.entry(m.point(d)); e != nil {
		if !filepath.IsAbs(e.source) {
			return "", &MountError{fmt.Sprintf("%s is mounted at the disk's folder, not a disk device.", e.source)}
		}
		dev, err := filepath.EvalSymlinks(e.source)
		if err != nil {
			return "", &MountError{fmt.Sprintf("the mounted device %s: %v", e.source, err)}
		}
		return dev, nil
	}
	dev, ok := m.device(d)
	if !ok {
		return "", ErrNotPresent
	}
	if op != "info" {
		return "", &MountError{"Mount the disk first: the helper only starts a self-test on a disk it has mounted."}
	}
	devs, err := m.devicesWithUUID(ctx, d.UUID)
	if err != nil {
		return "", &MountError{"can't list the devices with this disk's UUID: " + err.Error()}
	}
	if len(devs) != 1 || !sameDevice(devs[0], dev) {
		return "", &MountError{fmt.Sprintf("%d devices have this disk's UUID (%s); not reading SMART while it isn't mounted. Unplug the other one, or mount the disk.", len(devs), strings.Join(devs, ", "))}
	}
	return dev, nil
}

// devicesWithUUID lists every block device whose filesystem has the UUID,
// as blkid finds them now (no cache).
func (m *Manager) devicesWithUUID(ctx context.Context, uuid string) ([]string, error) {
	out, err := m.blkid(ctx)
	if err != nil && strings.TrimSpace(out) != "" {
		return nil, errors.New(lastLine(out))
	}
	// blkid exits 2 when it finds nothing at all.
	var devs []string
	dev := ""
	for _, l := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		switch k {
		case "DEVNAME":
			dev = v
		case "UUID":
			if dev != "" && strings.EqualFold(v, uuid) {
				devs = append(devs, dev)
			}
		case "":
			dev = ""
		}
	}
	return devs, nil
}

// blkidCall is one blkid run that callers share.
type blkidCall struct {
	done chan struct{}
	out  string
	err  error
}

// blkid lists the block devices. Callers that ask while a run is going
// share it, and each waits only as long as it wants: a device that hangs
// blkid keeps one blkid (and one goroutine) waiting, not one per request.
func (m *Manager) blkid(ctx context.Context) (string, error) {
	m.blkidMu.Lock()
	c := m.blkidRun
	if c == nil {
		c = &blkidCall{done: make(chan struct{})}
		m.blkidRun = c
		go func() {
			c.out, c.err = m.run.Run("blkid", "-c", "/dev/null", "-o", "export")
			m.blkidMu.Lock()
			m.blkidRun = nil
			m.blkidMu.Unlock()
			close(c.done)
		}()
	}
	m.blkidMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	select {
	case <-c.done:
		return c.out, c.err
	case <-ctx.Done():
		return "", errors.New("blkid is not answering (a device may be hanging)")
	}
}

// smartSlots is how many smartctl runs the helper allows at once.
const smartSlots = 2

// smartLock waits for the disk's own lock, then for a free slot, as long
// as the caller waits. It returns one func to let go of the slot and one
// for the disk's lock; each may be called more than once.
func (m *Manager) smartLock(ctx context.Context, node string) (releaseSlot, releaseLock func(), err error) {
	m.smartMu.Lock()
	lock := m.smartDisk[node]
	if lock == nil {
		lock = make(chan struct{}, 1)
		m.smartDisk[node] = lock
	}
	m.smartMu.Unlock()
	busy := &MountError{"smartctl is still busy with this disk (it may not be answering); try again later."}
	select {
	case lock <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, busy
	}
	select {
	case m.smartSem <- struct{}{}:
	case <-ctx.Done():
		<-lock
		return nil, nil, &MountError{"smartctl is busy with other disks; try again later."}
	}
	var slotOnce, lockOnce sync.Once
	return func() { slotOnce.Do(func() { <-m.smartSem }) },
		func() { lockOnce.Do(func() { <-lock }) }, nil
}

// wholeDisk finds the disk a partition belongs to (/dev/sdb1 → /dev/sdb)
// through sysfs.
func (m *Manager) wholeDisk(dev string) (string, error) {
	real, err := filepath.EvalSymlinks(filepath.Join(m.SysBlock, filepath.Base(dev)))
	if err != nil {
		return "", fmt.Errorf("%s is not in %s", dev, m.SysBlock)
	}
	if exists(filepath.Join(real, "partition")) {
		real = filepath.Dir(real)
	}
	if slaves, _ := os.ReadDir(filepath.Join(real, "slaves")); len(slaves) > 0 {
		return "", errors.New("the filesystem is on a RAID, LVM or encrypted volume; check its disks on the host")
	}
	name := filepath.Base(real)
	if !blockNameRe.MatchString(name) {
		return "", fmt.Errorf("unexpected disk name %q", name)
	}
	return "/dev/" + name, nil
}
