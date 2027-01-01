package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"slices"
	"time"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/health"
	"github.com/GatoSerio/browsy/internal/module"
)

// What AI agents may look at to help someone take care of the server
// (agents.go): the disks and their copies, for admins, and what is shared.
// They change nothing here, and suggest nothing.

const (
	careArea   = "care"
	sharesArea = "shares"
)

func (s *Server) careTools() []module.Tool {
	return []module.Tool{
		{Name: "disks", Title: "How the disks are", Args: module.Object(module.Schema{}), Do: s.tellCare,
			About: "Tells how each disk is: what it says of itself (SMART), its problems, temperature, age and wear, how bad sectors went in the last year, the space left and how fast it fills. You can't test or repair anything: the person does, in Disks."},
		{Name: "copies", Title: "The copies", Args: module.Object(module.Schema{}), Do: s.tellCopies,
			About: "Lists the scheduled copies: from where to where, when they run, how the last one went, and what the last check against the original found. Also tells which disks nothing is copied from. You can't start or change any: the person does, in Admin."},
	}
}

func (s *Server) sharesTools() []module.Tool {
	return []module.Tool{
		{Name: "list", Title: "What is shared", Do: s.tellShares,
			About: "Lists what the person shared, and what others or an admin opened of theirs: links anyone can open, links to send files in, people and groups who can open a folder, calendars and address books. lookAt says what is worth a look, such as a link without a password that never ends. The address of a link isn't told. You can't end or change any: the person does, in Shares.",
			Args:  module.Object(module.Schema{"everyone": module.Schema{"type": "boolean", "description": "For admins: what everyone shared."}})},
	}
}

// ---- disks ----

func (s *Server) tellCare(r *http.Request, _ json.RawMessage) (any, error) {
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		return nil, err
	}
	type disk struct {
		Disk      string         `json:"disk"`
		Connected bool           `json:"connected"`
		Bytes     uint64         `json:"bytes,omitempty"`
		Free      uint64         `json:"freeBytes"`
		PerMonth  *int64         `json:"fillsPerMonthBytes,omitempty"` // below 0: it empties
		Status    string         `json:"status"`                       // as health.Report, or "unknown"
		Problems  []string       `json:"problems"`
		Note      string         `json:"note,omitempty"`
		Checked   *time.Time     `json:"checked,omitempty"`
		Asleep    bool           `json:"asleep,omitempty"`
		Model     string         `json:"model,omitempty"`
		Spins     bool           `json:"spins"`
		Passed    *bool          `json:"passed,omitempty"` // its own verdict
		TempC     *int           `json:"tempC,omitempty"`
		Hours     *int64         `json:"hoursOn,omitempty"`
		Worn      *int           `json:"wornPercent,omitempty"`
		SelfTest  string         `json:"lastSelfTest,omitempty"`
		Year      []health.Trend `json:"lastYear,omitempty"`
	}
	latest, out := s.Health.Latest(), []disk{}
	for _, d := range list {
		t := disk{Disk: d.Name, Connected: d.Mounted, Bytes: d.TotalBytes, Free: d.FreeBytes, Status: "unknown", Problems: []string{}}
		if rep, ok := latest[d.Name]; ok {
			t.Status, t.Note, t.Checked, t.Asleep, t.Model, t.Spins, t.Passed = rep.Status, rep.Note, &rep.CheckedAt, rep.Asleep, rep.Model, rep.Rotational, rep.Passed
			t.TempC, t.Hours, t.SelfTest = rep.TempC, rep.PowerOnHours, rep.LastSelfTest
			t.Problems = append(t.Problems, rep.Problems...)
			if rep.NVMe != nil {
				t.Worn = &rep.NVMe.PercentUsed
			}
		}
		points, used, err := s.Health.History(r.Context(), d.Name, 365)
		if err != nil {
			return nil, err
		}
		t.Year = health.Trends(points)
		t.PerMonth = fillsBy(used)
		out = append(out, t)
	}
	return map[string]any{"disks": out, "checkedEveryMinutes": s.Cfg.HealthEvery.Minutes()}, nil
}

// fillsBy is how much a disk fills in 30 days, by its last three months; nil
// if there are only a few days to go by.
func fillsBy(used []health.UsagePoint) *int64 {
	since := time.Now().AddDate(0, 0, -90).Format(time.DateOnly)
	used = slices.DeleteFunc(slices.Clone(used), func(p health.UsagePoint) bool { return p.Day < since })
	if len(used) < 2 {
		return nil
	}
	a, b := used[0], used[len(used)-1]
	from, _ := time.Parse(time.DateOnly, a.Day)
	to, _ := time.Parse(time.DateOnly, b.Day)
	days := to.Sub(from).Hours() / 24
	if days < 7 {
		return nil
	}
	n := int64(float64(b.Used-a.Used) / days * 30)
	return &n
}

// ---- copies ----

func (s *Server) tellCopies(r *http.Request, _ json.RawMessage) (any, error) {
	k := &module.Kept{}
	s.copyJobsList(k, r)
	if err := k.Why(); err != nil {
		return nil, err
	}
	var jobs []copyJob
	if err := json.Unmarshal(k.Body.Bytes(), &jobs); err != nil {
		return nil, err
	}
	type run struct {
		Started *time.Time   `json:"started,omitempty"`
		Ended   *time.Time   `json:"ended,omitempty"`
		Status  string       `json:"status"` // "running", "ok", "partial" or "failed"
		Found   *copyReport  `json:"found,omitempty"`
		Checked *checkReport `json:"checked,omitempty"`
	}
	type told struct {
		Name    string     `json:"name"`
		From    string     `json:"from"`
		To      string     `json:"to"`
		Mode    string     `json:"mode"` // "copy", or "mirror": what is gone goes from the copy too
		On      bool       `json:"on"`
		At      string     `json:"at"`
		Days    []string   `json:"days"`
		Next    *time.Time `json:"next,omitempty"`
		Running bool       `json:"running"`
		Last    *run       `json:"last,omitempty"`
		Check   *run       `json:"lastCheck,omitempty"`
	}
	out, from := []told{}, map[string]bool{}
	for _, j := range jobs {
		t := told{Name: j.Name, From: path.Join(j.SrcDisk, j.SrcPath), To: path.Join(j.DstDisk, j.DstPath), Mode: j.Mode, On: j.Enabled, Running: j.Running, Days: []string{},
			At: fmt.Sprintf("%02d:%02d", j.AtMinute/60, j.AtMinute%60)}
		for d := range 7 {
			if j.Days&(1<<d) != 0 {
				t.Days = append(t.Days, time.Weekday(d).String())
			}
		}
		if j.Enabled {
			t.Next = j.NextRun
			from[j.SrcDisk] = true
		}
		if j.LastStart != nil {
			t.Last = &run{Started: j.LastStart, Ended: j.LastEnd, Status: j.LastStatus, Found: j.LastReport}
		}
		if c := j.LastCheck; c != nil {
			t.Check = &run{Started: &c.StartedAt, Ended: c.FinishedAt, Status: c.Status, Checked: c.Report}
		}
		out = append(out, t)
	}
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		return nil, err
	}
	without := []string{}
	for _, d := range list {
		if !from[d.Name] {
			without = append(without, d.Name)
		}
	}
	return map[string]any{"copies": out, "nothingCopiedFrom": without}, nil
}

// ---- what is shared ----

func (s *Server) tellShares(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ Everyone bool }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	u := userFrom(r)
	if a.Everyone && !u.IsAdmin() {
		return nil, module.Refused("only an admin sees what everyone shared")
	}
	ask := r.Clone(r.Context())
	ask.URL.RawQuery = ""
	if a.Everyone {
		ask.URL.RawQuery = "all=1"
	}
	has := func(do http.HandlerFunc, into any) error {
		k := &module.Kept{}
		do(k, ask)
		if err := k.Why(); err != nil {
			return err
		}
		return json.Unmarshal(k.Body.Bytes(), into)
	}
	var links []share
	var into []uploadRequest
	if err := has(s.sharesList, &links); err != nil {
		return nil, err
	}
	if err := has(s.uploadRequestsList, &into); err != nil {
		return nil, err
	}
	var people []peopleShare
	var err error
	if a.Everyone {
		var admins []peopleShare
		if people, err = s.peopleShares(r.Context(), `1`); err == nil {
			admins, err = s.grantShares(r.Context(), true, `g.access != 'none'`)
			people = append(people, admins...)
		}
	} else {
		people, err = s.homeShares(r.Context(), u)
	}
	if err != nil {
		return nil, err
	}
	cals, err := s.sharedCalendars(r, a.Everyone)
	if err != nil {
		return nil, err
	}
	books, err := s.sharedBooks(r, a.Everyone)
	if err != nil {
		return nil, err
	}

	// A link's token opens it: it is never told.
	type link struct {
		What      string     `json:"what"`
		By        string     `json:"by"`
		Label     string     `json:"label,omitempty"`
		Password  bool       `json:"password"`
		Edits     bool       `json:"canEdit,omitempty"`
		Made      time.Time  `json:"made"`
		Ends      *time.Time `json:"ends,omitempty"`
		Works     bool       `json:"works"` // not ended nor revoked
		Opened    int64      `json:"opened"`
		LastOpen  *time.Time `json:"lastOpened,omitempty"`
		Downloads int64      `json:"downloads"`
		LookAt    []string   `json:"lookAt,omitempty"`
	}
	type upload struct {
		To       string     `json:"to"`
		By       string     `json:"by"`
		Label    string     `json:"label,omitempty"`
		Password bool       `json:"password"`
		Made     time.Time  `json:"made"`
		Ends     *time.Time `json:"ends,omitempty"`
		Works    bool       `json:"works"`
		Files    int64      `json:"files"`
		Bytes    int64      `json:"bytes"`
		Last     *time.Time `json:"lastFile,omitempty"`
		LookAt   []string   `json:"lookAt,omitempty"`
	}
	type person struct {
		What   string `json:"what"`
		With   string `json:"with"`
		Group  bool   `json:"group,omitempty"`
		Access string `json:"access"` // "read" or "write"
		By     string `json:"by"`
		LookAt string `json:"lookAt,omitempty"`
	}
	toldLinks, uploads, with := []link{}, []upload{}, []person{}
	for _, l := range links {
		t := link{What: path.Join(l.Disk, l.Path), By: l.Owner, Label: l.Label, Password: l.Password, Edits: l.CanEdit, Made: l.CreatedAt, Ends: l.ExpiresAt, Works: !l.Expired && !l.Revoked,
			Opened: l.Views, LastOpen: l.LastViewAt, Downloads: l.Downloads}
		if l.Module != "" {
			t.What = l.Module + ": " + l.Name
		}
		if t.Works {
			t.LookAt = worthALook(l.Password, l.ExpiresAt, l.CreatedAt, l.LastViewAt)
			if l.Module == "" && s.gone(l.Disk, l.Path) {
				t.LookAt = append(t.LookAt, "what it opens isn't there any more")
			}
			if l.CanEdit && !l.Password {
				t.LookAt = append(t.LookAt, "anyone who has it can change the file")
			}
		}
		toldLinks = append(toldLinks, t)
	}
	for _, q := range into {
		t := upload{To: path.Join(q.Disk, q.Path), By: q.Owner, Label: q.Label, Password: q.HasPassword, Made: q.CreatedAt, Ends: q.ExpiresAt, Works: !q.Expired && !q.Revoked, Files: q.Files, Bytes: q.Bytes, Last: q.LastUploadAt}
		if t.Works {
			t.LookAt = worthALook(q.HasPassword, q.ExpiresAt, q.CreatedAt, q.LastUploadAt)
			if s.gone(q.Disk, q.Path) {
				t.LookAt = append(t.LookAt, "the folder isn't there any more")
			}
		}
		uploads = append(uploads, t)
	}
	for _, p := range people {
		t := person{What: path.Join(p.Disk, p.Path), With: p.Username, Access: p.Access, By: p.SharedBy}
		if p.GroupID != nil {
			t.With, t.Group = p.Group, true
		}
		if p.ByAdmin {
			t.By = "an admin"
		}
		if s.gone(p.Disk, p.Path) {
			t.LookAt = "what it opens isn't there any more"
		}
		with = append(with, t)
	}
	return map[string]any{"links": toldLinks, "uploadLinks": uploads, "people": with, "calendars": cals, "addressBooks": books}, nil
}

const longUnused = 180 * 24 * time.Hour

// worthALook is what someone would want to know of a link that works.
func worthALook(password bool, ends *time.Time, made time.Time, used *time.Time) (out []string) {
	if !password && ends == nil {
		out = append(out, "no password, and it never ends")
	}
	if last := used; time.Since(made) > longUnused && (last == nil || time.Since(*last) > longUnused) {
		out = append(out, "not used in the last six months")
	}
	return out
}

// gone: a disk that is there, without this in it.
func (s *Server) gone(disk, rel string) bool {
	root, err := moduleHost{s, sharesArea}.root(disk)
	if err == nil {
		_, err = os.Lstat(root)
	}
	if err != nil {
		return false
	}
	abs, err := fsx.Resolve(root, rel)
	if err == nil {
		_, err = os.Lstat(abs)
	}
	return os.IsNotExist(err)
}

type toldCalendar struct {
	Calendar string   `json:"calendar,omitempty"`
	Book     string   `json:"addressBook,omitempty"`
	By       string   `json:"by"`
	Reads    []string `json:"canSee,omitempty"`
	Writes   []string `json:"canChange,omitempty"`
	Link     bool     `json:"link,omitempty"` // anyone with its address can see it
	LookAt   string   `json:"lookAt,omitempty"`
}

func (s *Server) sharedBooks(r *http.Request, everyone bool) ([]toldCalendar, error) {
	names := func(access string) string {
		return `(SELECT coalesce(json_group_array(coalesce(u.username, g.name)), '[]') FROM address_book_shares sh LEFT JOIN users u ON u.id = sh.user_id LEFT JOIN groups g ON g.id = sh.group_id WHERE sh.book_id = b.id AND sh.access = '` + access + `')`
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT b.name, o.username, `+names("read")+`, `+names("write")+` FROM address_books b JOIN users o ON o.id = b.owner_id
		WHERE (? OR b.owner_id = ?) AND EXISTS (SELECT 1 FROM address_book_shares sh WHERE sh.book_id = b.id) ORDER BY o.username, b.name COLLATE NOCASE`, everyone, userFrom(r).ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []toldCalendar{}
	for rows.Next() {
		var c toldCalendar
		var reads, writes string
		if err := rows.Scan(&c.Book, &c.By, &reads, &writes); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(reads), &c.Reads)
		json.Unmarshal([]byte(writes), &c.Writes)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Server) sharedCalendars(r *http.Request, everyone bool) ([]toldCalendar, error) {
	rows, err := s.DB.QueryContext(r.Context(), `SELECT c.name, o.username, coalesce(l.created_at, 0), coalesce(l.fetched_at, 0),
			(SELECT coalesce(json_group_array(coalesce(u.username, g.name)), '[]') FROM calendar_shares sh LEFT JOIN users u ON u.id = sh.user_id LEFT JOIN groups g ON g.id = sh.group_id WHERE sh.calendar_id = c.id AND sh.access = 'read'),
			(SELECT coalesce(json_group_array(coalesce(u.username, g.name)), '[]') FROM calendar_shares sh LEFT JOIN users u ON u.id = sh.user_id LEFT JOIN groups g ON g.id = sh.group_id WHERE sh.calendar_id = c.id AND sh.access = 'write')
		FROM calendars c JOIN users o ON o.id = c.owner_id LEFT JOIN calendar_links l ON l.calendar_id = c.id
		WHERE (? OR c.owner_id = ?) AND (l.calendar_id IS NOT NULL OR EXISTS (SELECT 1 FROM calendar_shares sh WHERE sh.calendar_id = c.id))
		ORDER BY o.username, c.name COLLATE NOCASE`, everyone, userFrom(r).ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []toldCalendar{}
	for rows.Next() {
		var c toldCalendar
		var made, used int64
		var reads, writes string
		if err := rows.Scan(&c.Calendar, &c.By, &made, &used, &reads, &writes); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(reads), &c.Reads)
		json.Unmarshal([]byte(writes), &c.Writes)
		c.Link = made > 0
		if old := time.Now().Add(-longUnused).Unix(); c.Link && made < old && used < old {
			c.LookAt = "its link wasn't used in the last six months"
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
