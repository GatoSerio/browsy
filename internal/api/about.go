package api

import (
	"bufio"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The About page: the app and how it was built (everyone), and for admins
// the machine, the process, what Browsy keeps, and the traffic counters
// (stats.go). Everything is read on request from /proc, /sys and the
// database; nothing runs in the background for it.

var started = time.Now()

type buildDep struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

type aboutInfo struct {
	Version   string     `json:"version"`
	Built     string     `json:"built,omitempty"`
	Commit    string     `json:"commit,omitempty"`
	GoVersion string     `json:"goVersion"`
	Platform  string     `json:"platform"`
	Started   time.Time  `json:"started"`
	Module    string     `json:"module"`
	Deps      []buildDep `json:"deps"`
}

func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	info := aboutInfo{
		Version:   s.Version,
		Built:     s.Built,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
		Started:   started.UTC(),
		Deps:      []buildDep{},
	}
	if _, c, ok := strings.Cut(s.Version, "+"); ok {
		info.Commit = c
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		info.Module = bi.Main.Path
		for _, d := range bi.Deps {
			if d.Replace != nil {
				d = d.Replace
			}
			info.Deps = append(info.Deps, buildDep{Path: d.Path, Version: d.Version})
		}
		for _, st := range bi.Settings {
			if st.Key == "vcs.revision" && info.Commit == "" && len(st.Value) >= 7 {
				info.Commit = st.Value[:7]
			}
		}
	}
	writeJSON(w, http.StatusOK, info)
}

// ---- the machine ----

type cpuInfo struct {
	Model   string    `json:"model"`
	Cores   int       `json:"cores"`            // CPUs Browsy may use
	Threads int       `json:"threads"`          // logical CPUs of the machine
	MHz     float64   `json:"mhz,omitempty"`    // average current clock
	MaxMHz  float64   `json:"maxMhz,omitempty"` // highest clock
	Usage   float64   `json:"usage"`            // % of the whole machine, over a quarter second
	Temp    float64   `json:"temp,omitempty"`   // °C
	Load    []float64 `json:"load"`             // 1, 5 and 15 minute load averages
}

type memInfo struct {
	Total     int64 `json:"total"`
	Available int64 `json:"available"`
	Cached    int64 `json:"cached"`
	SwapTotal int64 `json:"swapTotal"`
	SwapFree  int64 `json:"swapFree"`
	Limit     int64 `json:"limit,omitempty"` // the container's memory limit
}

type procInfo struct {
	PID        int     `json:"pid"`
	RSS        int64   `json:"rss"`
	PeakRSS    int64   `json:"peakRss"`
	Threads    int     `json:"threads"`
	OpenFiles  int     `json:"openFiles"`
	CPUSeconds float64 `json:"cpuSeconds"` // since start
	CPU        float64 `json:"cpu"`        // % of one core, over a quarter second
	Goroutines int     `json:"goroutines"`
	Heap       int64   `json:"heap"`
	GoSys      int64   `json:"goSys"` // memory the Go runtime holds from the system
	GCRuns     uint32  `json:"gcRuns"`
	GCPauseNs  uint64  `json:"gcPauseNs"` // in all
	MaxProcs   int     `json:"maxProcs"`
}

type dataInfo struct {
	Database   int64            `json:"database"` // bytes, with its WAL
	Thumbnails int64            `json:"thumbnails"`
	ThumbFiles int64            `json:"thumbFiles"`
	Files      int64            `json:"files"`
	Folders    int64            `json:"folders"`
	Indexed    int64            `json:"indexed"` // bytes of the indexed files
	Disks      []diskCount      `json:"disks"`
	Counts     map[string]int64 `json:"counts"`
}

type diskCount struct {
	Disk  string `json:"disk"`
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

type systemInfo struct {
	Host struct {
		Kernel    string  `json:"kernel"`
		Arch      string  `json:"arch"`
		ImageOS   string  `json:"imageOs,omitempty"`
		Container bool    `json:"container"`
		Uptime    float64 `json:"uptime"` // seconds
	} `json:"host"`
	CPU     cpuInfo  `json:"cpu"`
	Memory  memInfo  `json:"memory"`
	Process procInfo `json:"process"`
	Network struct {
		Received int64 `json:"received"`
		Sent     int64 `json:"sent"`
	} `json:"network"`
	Data    dataInfo `json:"data"`
	Traffic struct {
		Since        statTotals  `json:"sinceStart"`
		SinceRecords statRecords `json:"sinceStartRecords"`
		All          savedStats  `json:"all"`
		Now          int64       `json:"now"` // requests open now
	} `json:"traffic"`
}

func (s *Server) adminSystem(w http.ResponseWriter, r *http.Request) {
	var out systemInfo
	out.Host.Kernel = strings.TrimSpace(readFile("/proc/sys/kernel/osrelease"))
	out.Host.Arch = runtime.GOARCH
	out.Host.ImageOS = osRelease()
	_, err := os.Stat("/.dockerenv")
	out.Host.Container = err == nil
	if f := strings.Fields(readFile("/proc/uptime")); len(f) > 0 {
		out.Host.Uptime, _ = strconv.ParseFloat(f[0], 64)
	}

	// CPU use over a quarter second, for the machine and for Browsy.
	busy0, total0 := cpuTimes()
	self0 := procCPUSeconds()
	t0 := time.Now()
	select {
	case <-r.Context().Done():
		return
	case <-time.After(250 * time.Millisecond):
	}
	busy1, total1 := cpuTimes()
	self1 := procCPUSeconds()
	out.CPU = readCPUInfo()
	if total1 > total0 {
		out.CPU.Usage = 100 * (busy1 - busy0) / (total1 - total0)
	}
	out.Memory = readMemInfo()

	p := readProcStatus()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	out.Process = procInfo{
		PID: os.Getpid(), RSS: p.rss, PeakRSS: p.peakRSS, Threads: p.threads,
		OpenFiles: countDir("/proc/self/fd"), CPUSeconds: self1,
		CPU:        100 * (self1 - self0) / time.Since(t0).Seconds(),
		Goroutines: runtime.NumGoroutine(), Heap: int64(ms.HeapAlloc), GoSys: int64(ms.Sys),
		GCRuns: ms.NumGC, GCPauseNs: ms.PauseTotalNs, MaxProcs: runtime.GOMAXPROCS(0),
	}
	out.Network.Received, out.Network.Sent = netBytes()
	out.Data = s.dataStats()
	out.Traffic.Since, out.Traffic.SinceRecords, out.Traffic.All = s.statsNow()
	out.Traffic.Now = s.traffic.inflight.Load()
	writeJSON(w, http.StatusOK, out)
}

// ---- what Browsy keeps (cached: a walk of the thumbnails takes a moment) ----

type dataCache struct {
	sync.Mutex
	at  time.Time
	val dataInfo
}

func (s *Server) dataStats() dataInfo {
	c := &s.dataCache
	c.Lock()
	defer c.Unlock()
	if time.Since(c.at) < time.Minute {
		return c.val
	}
	var d dataInfo
	dbFile := s.Cfg.DBPath()
	var seq int
	var name string
	s.DB.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &dbFile)
	for _, f := range []string{dbFile, dbFile + "-wal"} {
		if st, err := os.Stat(f); err == nil {
			d.Database += st.Size()
		}
	}
	filepath.WalkDir(s.Cfg.ThumbDir(), func(_ string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if info, err := e.Info(); err == nil {
				d.Thumbnails += info.Size()
				d.ThumbFiles++
			}
		}
		return nil
	})
	d.Disks = []diskCount{}
	if rows, err := s.DB.Query(`SELECT disk, SUM(is_dir), COUNT(*) - SUM(is_dir), SUM(size) FROM files GROUP BY disk ORDER BY disk`); err == nil {
		for rows.Next() {
			var c diskCount
			var dirs int64
			if rows.Scan(&c.Disk, &dirs, &c.Files, &c.Bytes) == nil {
				d.Folders += dirs
				d.Files += c.Files
				d.Indexed += c.Bytes
				d.Disks = append(d.Disks, c)
			}
		}
		rows.Close()
	}
	d.Counts = map[string]int64{}
	for name, q := range map[string]string{
		"users":        `SELECT COUNT(*) FROM users`,
		"groups":       `SELECT COUNT(*) FROM groups`,
		"shares":       `SELECT COUNT(*) FROM shares`,
		"appPasswords": `SELECT COUNT(*) FROM app_passwords`,
		"favorites":    `SELECT COUNT(*) FROM favorites`,
		"versions":     `SELECT COUNT(*) FROM versions`,
		"trash":        `SELECT COUNT(*) FROM trash`,
		"hashes":       `SELECT COUNT(*) FROM hashes`,
		"imageHashes":  `SELECT COUNT(*) FROM image_hashes`,
		"contentDocs":  `SELECT COUNT(*) FROM content_files`,
		"auditEntries": `SELECT COUNT(*) FROM audit_log`,
		"jobs":         `SELECT COUNT(*) FROM jobs`,
	} {
		var n int64
		if s.DB.QueryRow(q).Scan(&n) == nil {
			d.Counts[name] = n
		}
	}
	c.at, c.val = time.Now(), d
	return d
}

// ---- /proc and /sys readers (Linux; elsewhere they read nothing) ----

func readFile(name string) string {
	b, _ := os.ReadFile(name)
	return string(b)
}

func countDir(name string) int {
	e, _ := os.ReadDir(name)
	return len(e)
}

func osRelease() string {
	for _, line := range strings.Split(readFile("/etc/os-release"), "\n") {
		if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

func readCPUInfo() cpuInfo {
	c := cpuInfo{Cores: runtime.NumCPU(), Load: []float64{}}
	var mhz float64
	var n int
	sc := bufio.NewScanner(strings.NewReader(readFile("/proc/cpuinfo")))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "model name", "Model":
			if c.Model == "" {
				c.Model = v
			}
		case "processor":
			c.Threads++
		case "cpu MHz":
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				mhz += f
				n++
			}
		}
	}
	if n > 0 {
		c.MHz = mhz / float64(n)
	}
	if khz, err := strconv.ParseFloat(strings.TrimSpace(readFile("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq")), 64); err == nil {
		c.MaxMHz = khz / 1000
	}
	if c.MHz == 0 {
		if khz, err := strconv.ParseFloat(strings.TrimSpace(readFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq")), 64); err == nil {
			c.MHz = khz / 1000
		}
	}
	for _, f := range strings.Fields(readFile("/proc/loadavg")) {
		if len(c.Load) == 3 {
			break
		}
		v, _ := strconv.ParseFloat(f, 64)
		c.Load = append(c.Load, v)
	}
	c.Temp = cpuTemp()
	return c
}

// cpuTemp is the CPU package temperature, or the hottest thermal zone.
func cpuTemp() float64 {
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	sort.Strings(zones)
	var hottest float64
	for _, z := range zones {
		milli, err := strconv.ParseFloat(strings.TrimSpace(readFile(z+"/temp")), 64)
		if err != nil || milli <= 0 {
			continue
		}
		t := milli / 1000
		typ := strings.TrimSpace(readFile(z + "/type"))
		if typ == "x86_pkg_temp" || strings.Contains(typ, "cpu") {
			return t
		}
		if t > hottest {
			hottest = t
		}
	}
	return hottest
}

// cpuTimes is the machine's busy and total CPU time, in ticks.
func cpuTimes() (busy, total float64) {
	line, _, _ := strings.Cut(readFile("/proc/stat"), "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0
	}
	for i, v := range f[1:] {
		n, _ := strconv.ParseFloat(v, 64)
		total += n
		if i != 3 && i != 4 { // idle and iowait
			busy += n
		}
	}
	return busy, total
}

// procCPUSeconds is the CPU time this process has used.
func procCPUSeconds() float64 {
	st := readFile("/proc/self/stat")
	if i := strings.LastIndexByte(st, ')'); i >= 0 {
		f := strings.Fields(st[i+1:])
		if len(f) > 12 {
			ut, _ := strconv.ParseFloat(f[11], 64)
			sys, _ := strconv.ParseFloat(f[12], 64)
			return (ut + sys) / 100 // USER_HZ is 100 on Linux
		}
	}
	return 0
}

type procStatus struct {
	rss, peakRSS int64
	threads      int
}

func readProcStatus() procStatus {
	var p procStatus
	for _, line := range strings.Split(readFile("/proc/self/status"), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseInt(f[0], 10, 64)
		switch k {
		case "VmRSS":
			p.rss = n << 10
		case "VmHWM":
			p.peakRSS = n << 10
		case "Threads":
			p.threads = int(n)
		}
	}
	return p
}

func readMemInfo() memInfo {
	var m memInfo
	for _, line := range strings.Split(readFile("/proc/meminfo"), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseInt(f[0], 10, 64)
		n <<= 10
		switch k {
		case "MemTotal":
			m.Total = n
		case "MemAvailable":
			m.Available = n
		case "Cached":
			m.Cached = n
		case "SwapTotal":
			m.SwapTotal = n
		case "SwapFree":
			m.SwapFree = n
		}
	}
	// cgroup v2, then v1. "max" or a huge number means no limit.
	for _, f := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		if n, err := strconv.ParseInt(strings.TrimSpace(readFile(f)), 10, 64); err == nil && n > 0 && (m.Total == 0 || n < m.Total) {
			m.Limit = n
			break
		}
	}
	return m
}

// netBytes is what this process's network namespace (the container) has
// received and sent, loopback left out.
func netBytes() (rx, tx int64) {
	for _, line := range strings.Split(readFile("/proc/net/dev"), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseInt(f[0], 10, 64)
		t, _ := strconv.ParseInt(f[8], 10, 64)
		rx += r
		tx += t
	}
	return rx, tx
}
