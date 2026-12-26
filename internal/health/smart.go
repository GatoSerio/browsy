// Package health reads SMART data from the disks with smartctl, judges it,
// keeps a history and raises alerts.
package health

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Status values, from best to worst. Asleep, unsupported and no-access are
// not problems: they mean there is no fresh SMART data.
const (
	OK          = "ok"
	Warning     = "warning"
	Failing     = "failing"
	Unknown     = "unknown"
	Asleep      = "asleep"      // disk spun down; not woken to check it
	Unsupported = "unsupported" // the USB bridge does not pass SMART through
	NoAccess    = "no-access"   // the device node is not available in the container
	Offline     = "offline"     // not mounted
)

// Level orders statuses for alerts: 0 fine, 1 warning, 2 critical.
func Level(status string) int {
	switch status {
	case Warning:
		return 1
	case Failing:
		return 2
	}
	return 0
}

type Attr struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Value      int    `json:"value"`
	Worst      int    `json:"worst"`
	Thresh     int    `json:"thresh"`
	Raw        int64  `json:"raw"`
	RawText    string `json:"rawText"`
	WhenFailed string `json:"whenFailed,omitempty"` // "now" or "past"
	Watch      bool   `json:"watch"`                // one of the attributes that predict failure
}

type NVMe struct {
	CriticalWarning  int   `json:"criticalWarning"`
	AvailableSpare   int   `json:"availableSpare"`
	SpareThreshold   int   `json:"spareThreshold"`
	PercentUsed      int   `json:"percentUsed"`
	MediaErrors      int64 `json:"mediaErrors"`
	UnsafeShutdowns  int64 `json:"unsafeShutdowns"`
	DataUnitsWritten int64 `json:"dataUnitsWritten"` // units of 512,000 bytes
}

type Report struct {
	Disk      string    `json:"disk"`
	Device    string    `json:"device,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	Status    string    `json:"status"`
	Problems  []string  `json:"problems"`
	Note      string    `json:"note,omitempty"` // why there is no data, or how to fix it

	Model        string `json:"model,omitempty"`
	Serial       string `json:"serial,omitempty"`
	Firmware     string `json:"firmware,omitempty"`
	Protocol     string `json:"protocol,omitempty"` // ATA, NVMe, SCSI
	Rotational   bool   `json:"rotational"`
	Capacity     int64  `json:"capacity,omitempty"`
	Passed       *bool  `json:"passed,omitempty"`
	TempC        *int   `json:"tempC,omitempty"`
	PowerOnHours *int64 `json:"powerOnHours,omitempty"`
	PowerCycles  *int64 `json:"powerCycles,omitempty"`
	LastSelfTest string `json:"lastSelfTest,omitempty"`
	SelfTestRun  string `json:"selfTestRunning,omitempty"`

	Hot bool `json:"hot"` // at or above the temperature warning

	Attrs []Attr `json:"attrs,omitempty"`
	NVMe  *NVMe  `json:"nvme,omitempty"`

	Asleep bool `json:"asleep"` // spun down at the last check

	// DataFrom is set when the SMART fields come from an earlier check
	// (the disk was asleep this time).
	DataFrom *time.Time `json:"dataFrom,omitempty"`

	trend []string // the problem lines about rising sector counts (this check only)
}

// Counter returns an ATA attribute's raw value, or -1 if the disk lacks it.
func (r *Report) Counter(id int) int64 {
	for _, a := range r.Attrs {
		if a.ID == id {
			return a.Raw
		}
	}
	return -1
}

// Attributes that predict failure (Backblaze's list, plus CRC errors, which
// usually mean a bad cable or USB enclosure rather than a bad disk).
const (
	attrReallocated   = 5
	attrReportedUncor = 187
	attrCommandTO     = 188
	attrPending       = 197
	attrOfflineUncor  = 198
	attrCRC           = 199
	attrTemp          = 194
	attrTempAirflow   = 190
)

var watched = map[int]bool{attrReallocated: true, attrReportedUncor: true, attrCommandTO: true, attrPending: true, attrOfflineUncor: true, attrCRC: true}

// smartJSON is the part of `smartctl --json -a` output that we use.
type smartJSON struct {
	Smartctl struct {
		ExitStatus int `json:"exit_status"`
		Messages   []struct {
			String   string `json:"string"`
			Severity string `json:"severity"`
		} `json:"messages"`
	} `json:"smartctl"`
	Device struct {
		Protocol string `json:"protocol"`
	} `json:"device"`
	ModelName       string `json:"model_name"`
	ModelFamily     string `json:"model_family"`
	ScsiModelName   string `json:"scsi_model_name"`
	SerialNumber    string `json:"serial_number"`
	FirmwareVersion string `json:"firmware_version"`
	UserCapacity    struct {
		Bytes int64 `json:"bytes"`
	} `json:"user_capacity"`
	RotationRate *int `json:"rotation_rate"`
	SmartSupport struct {
		Available bool `json:"available"`
		Enabled   bool `json:"enabled"`
	} `json:"smart_support"`
	SmartStatus *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature *struct {
		Current int `json:"current"`
	} `json:"temperature"`
	PowerOnTime *struct {
		Hours int64 `json:"hours"`
	} `json:"power_on_time"`
	PowerCycleCount *int64 `json:"power_cycle_count"`
	ATAAttributes   *struct {
		Table []struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Value      int    `json:"value"`
			Worst      int    `json:"worst"`
			Thresh     int    `json:"thresh"`
			WhenFailed string `json:"when_failed"`
			Raw        struct {
				Value  int64  `json:"value"`
				String string `json:"string"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	ATASelfTestLog *struct {
		Standard *struct {
			Table []struct {
				Type   struct{ String string } `json:"type"`
				Status struct {
					String string `json:"string"`
					Passed *bool  `json:"passed"`
				} `json:"status"`
				LifetimeHours int64 `json:"lifetime_hours"`
			} `json:"table"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
	ATASmartData *struct {
		SelfTest struct {
			Status struct {
				Value            int    `json:"value"`
				String           string `json:"string"`
				RemainingPercent *int   `json:"remaining_percent"`
			} `json:"status"`
		} `json:"self_test"`
	} `json:"ata_smart_data"`
	NVMeLog *struct {
		CriticalWarning  int   `json:"critical_warning"`
		Temperature      int   `json:"temperature"`
		AvailableSpare   int   `json:"available_spare"`
		SpareThreshold   int   `json:"available_spare_threshold"`
		PercentageUsed   int   `json:"percentage_used"`
		DataUnitsWritten int64 `json:"data_units_written"`
		PowerCycles      int64 `json:"power_cycles"`
		PowerOnHours     int64 `json:"power_on_hours"`
		UnsafeShutdowns  int64 `json:"unsafe_shutdowns"`
		MediaErrors      int64 `json:"media_errors"`
	} `json:"nvme_smart_health_information_log"`
}

// smartctl exit status bits (see `man smartctl`).
const (
	exitCmdLine    = 1 << 0
	exitOpenFailed = 1 << 1 // also: disk in standby with -n standby
	exitSmartCmd   = 1 << 2
	exitDiskFail   = 1 << 3
	exitPrefail    = 1 << 4 // some prefail attribute is at or below threshold
)

// Parse turns smartctl JSON output into a judged report. tempWarn is the
// temperature (°C) from which a disk counts as too hot.
func Parse(out []byte, tempWarn int) (*Report, error) {
	var j smartJSON
	if err := json.Unmarshal(out, &j); err != nil {
		return nil, fmt.Errorf("smartctl output: %w", err)
	}
	r := &Report{Status: Unknown, Problems: []string{}}
	exit := j.Smartctl.ExitStatus
	msgs := []string{}
	for _, m := range j.Smartctl.Messages {
		msgs = append(msgs, m.String)
	}
	joined := strings.Join(msgs, "; ")

	if exit&exitOpenFailed != 0 && strings.Contains(strings.ToLower(joined), "standby") {
		r.Status = Asleep
		r.Note = "The disk is spun down. It is not woken just to check it."
		return r, nil
	}
	if exit&(exitCmdLine|exitOpenFailed) != 0 {
		r.Status = Unsupported
		r.Note = joined
		if strings.Contains(joined, "Permission denied") || strings.Contains(joined, "Operation not permitted") {
			r.Status = NoAccess
		}
		return r, nil
	}

	r.Protocol = j.Device.Protocol
	r.Model = firstNonEmpty(j.ModelName, j.ScsiModelName, j.ModelFamily)
	r.Serial = j.SerialNumber
	r.Firmware = j.FirmwareVersion
	r.Capacity = j.UserCapacity.Bytes
	r.Rotational = j.RotationRate != nil && *j.RotationRate > 0
	if j.SmartStatus != nil {
		p := j.SmartStatus.Passed
		r.Passed = &p
	}
	if j.Temperature != nil && j.Temperature.Current > 0 {
		t := j.Temperature.Current
		r.TempC = &t
	}
	if j.PowerOnTime != nil {
		h := j.PowerOnTime.Hours
		r.PowerOnHours = &h
	}
	r.PowerCycles = j.PowerCycleCount

	if j.ATAAttributes != nil {
		for _, a := range j.ATAAttributes.Table {
			r.Attrs = append(r.Attrs, Attr{ID: a.ID, Name: strings.ReplaceAll(a.Name, "_", " "), Value: a.Value, Worst: a.Worst,
				Thresh: a.Thresh, Raw: a.Raw.Value, RawText: a.Raw.String, WhenFailed: a.WhenFailed, Watch: watched[a.ID]})
		}
	}
	if j.ATASelfTestLog != nil && j.ATASelfTestLog.Standard != nil && len(j.ATASelfTestLog.Standard.Table) > 0 {
		t := j.ATASelfTestLog.Standard.Table[0]
		r.LastSelfTest = fmt.Sprintf("%s: %s (at %d h)", t.Type.String, t.Status.String, t.LifetimeHours)
		if t.Status.Passed != nil && !*t.Status.Passed {
			r.Problems = append(r.Problems, "The last self-test failed: "+t.Status.String)
		}
	}
	if j.ATASmartData != nil {
		// Status values 240–255 mean a self-test is in progress.
		if st := j.ATASmartData.SelfTest.Status; st.Value>>4 == 0xF {
			r.SelfTestRun = st.String
		}
	}
	if n := j.NVMeLog; n != nil {
		r.NVMe = &NVMe{CriticalWarning: n.CriticalWarning, AvailableSpare: n.AvailableSpare, SpareThreshold: n.SpareThreshold,
			PercentUsed: n.PercentageUsed, MediaErrors: n.MediaErrors, UnsafeShutdowns: n.UnsafeShutdowns, DataUnitsWritten: n.DataUnitsWritten}
		if r.PowerOnHours == nil {
			h := n.PowerOnHours
			r.PowerOnHours = &h
		}
		if r.PowerCycles == nil {
			c := n.PowerCycles
			r.PowerCycles = &c
		}
		if r.TempC == nil && n.Temperature > 0 {
			t := n.Temperature
			r.TempC = &t
		}
	}

	if r.Passed == nil && len(r.Attrs) == 0 && r.NVMe == nil {
		r.Status = Unsupported
		r.Note = "The disk or its USB enclosure does not report SMART data."
		if joined != "" {
			r.Note += " " + joined
		}
		return r, nil
	}
	judge(r, exit, tempWarn)
	return r, nil
}

func judge(r *Report, exit, tempWarn int) {
	failing := false
	if r.Passed != nil && !*r.Passed || exit&exitDiskFail != 0 {
		failing = true
		r.Problems = append(r.Problems, "The disk's own health check FAILED. Copy your data off it now.")
	}
	for _, a := range r.Attrs {
		if a.Thresh > 0 && a.Value <= a.Thresh && a.WhenFailed == "now" {
			failing = true
			r.Problems = append(r.Problems, fmt.Sprintf("%s is below the failure threshold (%d ≤ %d).", a.Name, a.Value, a.Thresh))
		}
	}
	warn := func(id int, msg string) {
		if v := r.Counter(id); v > 0 {
			r.Problems = append(r.Problems, fmt.Sprintf(msg, v))
		}
	}
	warn(attrReallocated, "%d reallocated sectors: the disk has replaced bad areas.")
	warn(attrPending, "%d sectors are waiting to be reallocated (unreadable right now).")
	warn(attrOfflineUncor, "%d sectors could not be read during the offline scan.")
	warn(attrReportedUncor, "%d read errors the disk could not correct.")
	// CRC errors are judged by recent growth instead (see Monitor.check):
	// the counter never resets, and one old cable glitch should not warn forever.
	if n := r.NVMe; n != nil {
		if n.CriticalWarning != 0 {
			failing = true
			r.Problems = append(r.Problems, fmt.Sprintf("The SSD reports a critical warning (code %d).", n.CriticalWarning))
		}
		if n.MediaErrors > 0 {
			r.Problems = append(r.Problems, fmt.Sprintf("%d media errors.", n.MediaErrors))
		}
		if n.PercentUsed >= 90 {
			r.Problems = append(r.Problems, fmt.Sprintf("The SSD has used %d%% of its rated life.", n.PercentUsed))
		}
		if n.SpareThreshold > 0 && n.AvailableSpare <= n.SpareThreshold {
			failing = true
			r.Problems = append(r.Problems, "The SSD has run out of spare blocks.")
		}
	}
	if r.TempC != nil && tempWarn > 0 && *r.TempC >= tempWarn {
		r.Hot = true
		r.Problems = append(r.Problems, fmt.Sprintf("Running hot: %d °C (warning from %d °C).", *r.TempC, tempWarn))
	}
	switch {
	case failing:
		r.Status = Failing
	case len(r.Problems) > 0:
		r.Status = Warning
	default:
		r.Status = OK
	}
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
