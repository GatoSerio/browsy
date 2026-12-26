// Package mounter is browsy-mounter: a small root service on the host that
// mounts, remounts and unmounts the disks listed in its config file, on
// request from Browsy over a local socket. Browsy can only name a disk from
// that list and say "read-only", "writable" or "unmount": devices, mount
// points and options all come from the config, so a compromised Browsy
// cannot mount anything else, anywhere else, or with other options.
//
// The same package holds the client Browsy uses.
package mounter

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Disk is one disk the helper may manage.
type Disk struct {
	Name  string // folder under Root, and the name Browsy shows
	UUID  string // filesystem UUID, as in /dev/disk/by-uuid
	FS    string // filesystem type (required: see ParseConfig)
	Modes []string
}

// Allows reports whether the disk may be mounted in mode ("ro" or "rw").
func (d Disk) Allows(mode string) bool {
	for _, m := range d.Modes {
		if m == mode {
			return true
		}
	}
	return false
}

type Config struct {
	Root      string // mount points are Root/<name>
	Socket    string
	AllowUIDs []int // besides root, who may use the socket (Browsy's user)
	// SocketGID, when set (> 0), is the socket's group: the socket is
	// root:SocketGID, mode 0660, so only that group and root can open it.
	// 0 (no socket-group line, as in configs before 1.13): the socket
	// belongs to the first allowed user, mode 0600.
	SocketGID int
	UID, GID  int // owner of files on filesystems without Unix owners (NTFS, exFAT, FAT)
	StateFile string
	Disks     []Disk
}

func (c *Config) Disk(name string) (Disk, bool) {
	for _, d := range c.Disks {
		if d.Name == name {
			return d, true
		}
	}
	return Disk{}, false
}

// Filesystems the helper will mount. Anything else is refused.
var knownFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "f2fs": true,
	"exfat": true, "vfat": true, "ntfs": true, "ntfs3": true, "ntfs-3g": true,
	"hfsplus": true, "hfs": true,
}

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	uuidRe = regexp.MustCompile(`^[A-Za-z0-9-]{4,64}$`)
)

func DefaultConfig() Config {
	return Config{
		Root:      "/mnt/disks",
		Socket:    "/run/browsy-mounter/browsy-mounter.sock",
		AllowUIDs: []int{1000},
		UID:       1000,
		GID:       1000,
		StateFile: "/var/lib/browsy-mounter/state.json",
	}
}

// LoadConfig reads a config file:
//
//	root /mnt/disks
//	allow-uid 1000
//	socket-group 1000
//	owner 1000:1000
//	disk media   uuid=1FDC8F255637B68D fs=ntfs modes=ro,rw
//	disk old     uuid=D29A7C609A7C4351 fs=ntfs3 modes=ro
func LoadConfig(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	return ParseConfig(f)
}

func ParseConfig(r io.Reader) (Config, error) {
	c := DefaultConfig()
	allowSet := false
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		bad := func(format string, a ...any) error {
			return fmt.Errorf("line %d: %s", n, fmt.Sprintf(format, a...))
		}
		switch f[0] {
		case "root", "socket", "state":
			if len(f) != 2 || !filepath.IsAbs(f[1]) || filepath.Clean(f[1]) == "/" {
				return c, bad("%s needs one absolute path (not /)", f[0])
			}
			p := filepath.Clean(f[1])
			switch f[0] {
			case "root":
				c.Root = p
			case "socket":
				c.Socket = p
			case "state":
				c.StateFile = p
			}
		case "allow-uid":
			if len(f) < 2 {
				return c, bad("allow-uid needs at least one user id")
			}
			if !allowSet {
				c.AllowUIDs, allowSet = nil, true
			}
			for _, v := range f[1:] {
				id, err := strconv.Atoi(v)
				if err != nil || id < 0 {
					return c, bad("bad user id %q", v)
				}
				c.AllowUIDs = append(c.AllowUIDs, id)
			}
		case "socket-group":
			if len(f) != 2 {
				return c, bad("socket-group needs one group id")
			}
			id, err := strconv.Atoi(f[1])
			if err != nil || id <= 0 {
				return c, bad("socket-group: %q is not a group id (a number, not 0: root's group is not Browsy's)", f[1])
			}
			c.SocketGID = id
		case "owner":
			u, g, ok := strings.Cut(strings.Join(f[1:], ""), ":")
			uid, err1 := strconv.Atoi(u)
			gid, err2 := strconv.Atoi(g)
			if len(f) != 2 || !ok || err1 != nil || err2 != nil || uid < 0 || gid < 0 {
				return c, bad("owner needs uid:gid, e.g. 1000:1000")
			}
			c.UID, c.GID = uid, gid
		case "disk":
			if len(f) < 3 {
				return c, bad("disk needs a name and uuid=…")
			}
			d := Disk{Name: f[1], Modes: []string{"ro"}}
			if !nameRe.MatchString(d.Name) {
				return c, bad("disk name %q: use letters, digits, '.', '_' or '-' (not starting with '.')", d.Name)
			}
			if _, dup := c.Disk(d.Name); dup {
				return c, bad("disk %q is listed twice", d.Name)
			}
			for _, kv := range f[2:] {
				k, v, _ := strings.Cut(kv, "=")
				switch k {
				case "uuid":
					if !uuidRe.MatchString(v) {
						return c, bad("bad uuid %q", v)
					}
					d.UUID = v
				case "fs":
					if !knownFS[v] {
						return c, bad("unsupported filesystem %q", v)
					}
					d.FS = v
				case "modes":
					d.Modes = nil
					for _, m := range strings.Split(v, ",") {
						if m != "ro" && m != "rw" {
							return c, bad("modes are ro and/or rw, not %q", m)
						}
						d.Modes = append(d.Modes, m)
					}
					// After a reboot or a replug the helper mounts a disk
					// again read-only only (see Manager.Tick): without ro,
					// it would never come back.
					if !d.Allows("ro") {
						return c, bad("disk %q: automatic mounts are read-only, so modes must include ro: use modes=ro,rw", d.Name)
					}
				default:
					return c, bad("unknown setting %q (uuid=, fs=, modes=)", k)
				}
			}
			if d.UUID == "" {
				return c, bad("disk %q has no uuid=", d.Name)
			}
			// A UUID is easy to copy onto a USB stick. With the filesystem
			// written down, a stick posing as this disk must also have the
			// same kind of filesystem, and the helper never guesses one.
			if d.FS == "" {
				return c, bad("disk %q has no fs=: add the disk's filesystem, e.g. fs=ext4, fs=ntfs or fs=exfat (`sudo browsy-mounter check` and `lsblk -f` show it)", d.Name)
			}
			for _, o := range c.Disks {
				if strings.EqualFold(o.UUID, d.UUID) {
					return c, bad("disks %q and %q have the same uuid", o.Name, d.Name)
				}
			}
			c.Disks = append(c.Disks, d)
		default:
			return c, bad("unknown setting %q", f[0])
		}
	}
	return c, sc.Err()
}

// Warnings lists weaknesses in a config that is still valid, so older
// configs keep working: the helper logs them at start and `check` shows
// them. passwd is the host's user list (/etc/passwd; "" skips that part).
func (c Config) Warnings(passwd string) []string {
	var w []string
	if c.SocketGID == 0 && len(c.AllowUIDs) > 0 {
		w = append(w, fmt.Sprintf("no socket-group line: the socket belongs to user %d (mode 0600). Give Browsy its own user and group and add `socket-group <its gid>` (deploy/host-setup.md, step 11, \"Browsy's own user\")", c.AllowUIDs[0]))
	}
	login := loginUsers(passwd)
	for _, id := range c.AllowUIDs {
		if name, ok := login[id]; ok {
			w = append(w, fmt.Sprintf("allow-uid %d is %s, a login user: every program it runs can mount and unmount disks through the helper, not only Browsy. Run Browsy as its own user (deploy/host-setup.md, step 4)", id, name))
		}
	}
	return w
}

// loginUsers maps the uids of passwd entries that have a login shell to
// their names.
func loginUsers(passwd string) map[int]string {
	users := map[int]string{}
	for _, l := range strings.Split(passwd, "\n") {
		f := strings.Split(strings.TrimSpace(l), ":")
		if len(f) < 7 || strings.HasPrefix(f[0], "#") {
			continue
		}
		id, err := strconv.Atoi(f[2])
		shell := filepath.Base(f[6])
		if err != nil || id == 0 || f[6] == "" || shell == "nologin" || shell == "false" || shell == "sync" {
			continue
		}
		users[id] = f[0]
	}
	return users
}
