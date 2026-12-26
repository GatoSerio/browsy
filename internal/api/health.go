package api

import (
	"net/http"
	"os"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/health"
	"github.com/GatoSerio/browsy/internal/notify"
)

// healthSummary is what the disk list shows next to each disk.
type healthSummary struct {
	Status   string   `json:"status"`
	TempC    *int     `json:"tempC,omitempty"`
	Asleep   bool     `json:"asleep"`
	Problems []string `json:"problems"`
}

func summarize(r health.Report) *healthSummary {
	return &healthSummary{Status: r.Status, TempC: r.TempC, Asleep: r.Asleep, Problems: r.Problems}
}

// readDisk checks read access to a disk by name, without requiring it to be
// mounted (health and usage history are useful for an unplugged disk too).
func (s *Server) readDisk(w http.ResponseWriter, r *http.Request) (string, bool) {
	disk := chi.URLParam(r, "disk")
	if fsx.ValidName(disk) != nil || !s.permsFor(userFrom(r)).Visible(disk) {
		fail(w, http.StatusNotFound, "no such disk")
		return "", false
	}
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM disks WHERE name = ?`, disk).Scan(&n)
	if _, err := os.Stat(disks.Dir(s.Cfg.DisksRoot, disk)); err != nil && n == 0 {
		fail(w, http.StatusNotFound, "no such disk")
		return "", false
	}
	return disk, true
}

func (s *Server) diskHealth(w http.ResponseWriter, r *http.Request) {
	disk, ok := s.readDisk(w, r)
	if !ok {
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 366 {
		days = 30
	}
	hp, up, err := s.Health.History(r.Context(), disk, days)
	if err != nil {
		failErr(w, err)
		return
	}
	var rep any
	if rp, ok := s.Health.Latest()[disk]; ok {
		if !userFrom(r).IsAdmin() {
			rp.Serial = ""
			rp.Device = ""
		}
		rep = rp
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": rep, "health": hp, "usage": up, "trends": health.Trends(hp), "interval": s.Cfg.HealthEvery.Minutes()})
}

func (s *Server) diskUsage(w http.ResponseWriter, r *http.Request) {
	disk, ok := s.readDisk(w, r)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if fsx.IsInternal(p) {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	// Usage names everything inside: only for folders the user can read whole.
	if !s.checkTree(w, r, disk, p, Read) {
		return
	}
	u, err := s.Index.Usage(r.Context(), disk, p, 60)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) healthCheckNow(w http.ResponseWriter, r *http.Request) {
	s.Health.CheckAll(r.Context())
	s.audit(r, "health.check", "", "", nil)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) healthSelfTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk string `json:"disk"`
		Kind string `json:"kind"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if fsx.ValidName(req.Disk) != nil {
		fail(w, http.StatusBadRequest, "invalid disk")
		return
	}
	if list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount); err == nil {
		for _, d := range list {
			if d.Name == req.Disk && d.Mounted && !d.HasDevice() {
				fail(w, http.StatusBadRequest, "this is a folder or network share, not a drive of its own")
				return
			}
		}
	}
	msg, err := s.Health.SelfTest(r.Context(), req.Disk, req.Kind)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "health.selftest", req.Disk, "", map[string]string{"kind": req.Kind})
	writeJSON(w, http.StatusOK, map[string]string{"message": msg})
}

func (s *Server) alertsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, notify.Public(s.Notify.Load(r.Context())))
}

func (s *Server) alertsPut(w http.ResponseWriter, r *http.Request) {
	var upd notify.Settings
	if !readJSON(w, r, &upd) {
		return
	}
	merged := notify.Merge(s.Notify.Load(r.Context()), upd)
	if merged.UsageCrit < merged.UsageWarn {
		fail(w, http.StatusBadRequest, "the critical level must be at least the warning level")
		return
	}
	if err := s.Notify.Save(r.Context(), merged); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "alerts.update", "", "", map[string]any{"channels": merged.Channels()})
	writeJSON(w, http.StatusOK, notify.Public(merged))
}

// alertsTest sends a test message with the settings in the request (merged
// with the saved secrets), so they can be tried before saving.
func (s *Server) alertsTest(w http.ResponseWriter, r *http.Request) {
	var upd notify.Settings
	if !readJSON(w, r, &upd) {
		return
	}
	set := notify.Merge(s.Notify.Load(r.Context()), upd)
	if len(set.Channels()) == 0 {
		fail(w, http.StatusBadRequest, "no alert channel is set up")
		return
	}
	err := s.Notify.SendWith(r.Context(), set, notify.Message{Title: "Browsy test alert", Body: "Alerts from Browsy reach you here."})
	if err != nil {
		fail(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": set.Channels()})
}
