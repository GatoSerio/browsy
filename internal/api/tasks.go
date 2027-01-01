package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/ical"
	"github.com/go-chi/chi/v5"
)

// The Tasks page. A list of tasks is a calendar that holds tasks (VTODO), so
// phones and apps sync them as they do events, and sharing is the same.

const (
	mostTasks = 500 // added or ticked at once
	oldDone   = 200 // done ones shown of each list, the last first
)

func (s *Server) tasksAPIRoutes(r chi.Router) {
	r.Get("/tasks", s.tasksList)
	r.Post("/tasks/{id}", s.tasksAdd)
	r.Put("/tasks/{id}", s.taskSave)
	r.Delete("/tasks/{id}", s.taskDelete)
	r.Post("/tasks/{id}/done", s.tasksTick)
	r.Delete("/tasks/{id}/done", s.tasksClear)
}

// task is one as people see it.
type task struct {
	List      int64  `json:"list"`
	Name      string `json:"name"`
	ETag      string `json:"etag"`
	UID       string `json:"uid"`
	Parent    string `json:"parent,omitempty"` // the UID of the task it is a part of
	Title     string `json:"title"`
	Notes     string `json:"notes,omitempty"`
	Due       string `json:"due,omitempty"`      // 2027-01-31, or 2027-01-31T10:00 on the clock asked for
	Priority  string `json:"priority,omitempty"` // high, medium or low
	Done      bool   `json:"done"`
	DoneAt    int64  `json:"doneAt,omitempty"`
	Repeat    string `json:"repeat,omitempty"` // daily, weekly, monthly or yearly; "keep": another way
	Interval  int    `json:"interval,omitempty"`
	Reminders []int  `json:"reminders,omitempty"`
	Made      int64  `json:"made"`

	due time.Time
}

func holdsTasks(c calendar) bool { return slices.Contains(c.Components, "VTODO") }

// taskLists are the lists of tasks someone sees, those with nothing but tasks
// first: new tasks go into the first they may change.
func (s *Server) taskLists(ctx context.Context, u *auth.User) ([]calendar, error) {
	all, err := s.calendars(ctx, u)
	all = slices.DeleteFunc(all, func(c calendar) bool { return !holdsTasks(c) })
	slices.SortStableFunc(all, func(a, b calendar) int { return len(a.Components) - len(b.Components) })
	return all, err
}

func (s *Server) tasksOf(ctx context.Context, c *calendar, zone *time.Location) ([]task, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT name, etag, modified, data FROM calendar_objects WHERE calendar_id = ? AND component = 'VTODO'`, c.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []task{}
	for rows.Next() {
		var name, etag, data string
		var modified int64
		if err := rows.Scan(&name, &etag, &modified, &data); err != nil {
			return nil, err
		}
		cal, err := ical.Parse(data)
		if err != nil {
			continue
		}
		t, ok := readTask(cal, zone)
		if !ok {
			continue
		}
		t.List, t.Name, t.ETag = c.ID, name, etag
		t.Made = cmp.Or(t.Made, modified)
		if t.Done && t.DoneAt == 0 {
			t.DoneAt = modified
		}
		out = append(out, t)
	}
	// What is due first, then the newest; what is done last.
	slices.SortFunc(out, func(a, b task) int {
		if a.Done != b.Done {
			return map[bool]int{false: -1, true: 1}[a.Done]
		}
		if a.Done {
			return cmp.Or(cmp.Compare(b.DoneAt, a.DoneAt), cmp.Compare(a.Name, b.Name))
		}
		if a.due.IsZero() != b.due.IsZero() {
			return map[bool]int{false: -1, true: 1}[a.due.IsZero()]
		}
		return cmp.Or(a.due.Compare(b.due), cmp.Compare(a.Made, b.Made), cmp.Compare(a.Title, b.Title), cmp.Compare(a.Name, b.Name))
	})
	if i := slices.IndexFunc(out, func(t task) bool { return t.Done }); i >= 0 && len(out) > i+oldDone {
		out = out[:i+oldDone]
	}
	return out, rows.Err()
}

func mainTask(cal *ical.Comp) *ical.Comp {
	for _, c := range cal.Comps {
		if c.Name == "VTODO" && c.Prop("RECURRENCE-ID") == nil {
			return c
		}
	}
	return nil
}

// dueOf is when a task is due: a moment, or the start of a day on this clock.
func dueOf(td *ical.Comp, zone *time.Location) (at time.Time, allDay, ok bool) {
	p := td.Prop("DUE")
	if p == nil {
		start := td.Prop("DTSTART")
		d, err := ical.Duration(td.Value("DURATION"))
		if start == nil || err != nil {
			return at, false, false
		}
		if t := timesOf(start, zone.String()); len(t) == 1 {
			return t[0].Add(d).In(zone), false, true
		}
		return at, false, false
	}
	t := timesOf(p, zone.String())
	if len(t) != 1 {
		return at, false, false
	}
	if isDate(p) {
		return time.Date(t[0].Year(), t[0].Month(), t[0].Day(), 0, 0, 0, 0, zone), true, true
	}
	return t[0].In(zone), false, true
}

func isDone(td *ical.Comp) bool {
	st := strings.ToUpper(td.Value("STATUS"))
	return st == "COMPLETED" || st == "CANCELLED" || st == "" && td.Prop("COMPLETED") != nil
}

func readTask(cal *ical.Comp, zone *time.Location) (t task, ok bool) {
	td := mainTask(cal)
	if td == nil {
		return t, false
	}
	text := func(n string) string { return strings.TrimSpace(ical.UnescapeText(td.Value(n))) }
	t = task{UID: td.Value("UID"), Title: text("SUMMARY"), Notes: text("DESCRIPTION"), Done: isDone(td)}
	for _, p := range td.Props {
		if p.Name == "RELATED-TO" && (p.Param("RELTYPE") == "" || strings.EqualFold(p.Param("RELTYPE"), "PARENT")) {
			t.Parent = ical.UnescapeText(p.Value)
		}
	}
	if at, allDay, ok := dueOf(td, zone); ok {
		t.due = at
		if t.Due = at.Format(eventTime); allDay {
			t.Due = at.Format(time.DateOnly)
		}
	}
	switch n, _ := strconv.Atoi(td.Value("PRIORITY")); {
	case n >= 1 && n <= 4:
		t.Priority = "high"
	case n == 5:
		t.Priority = "medium"
	case n >= 6 && n <= 9:
		t.Priority = "low"
	}
	if p := td.Prop("COMPLETED"); p != nil && t.Done {
		if at, _, err := ical.Time(p); err == nil {
			t.DoneAt = at.Unix()
		}
	}
	if p := td.Prop("CREATED"); p != nil {
		if at, _, err := ical.Time(p); err == nil {
			t.Made = at.Unix()
		}
	}
	if rule := td.Value("RRULE"); rule != "" {
		t.Repeat, t.Interval = "keep", 1
		simple := true
		for part := range strings.SplitSeq(strings.ToUpper(rule), ";") {
			k, v, _ := strings.Cut(part, "=")
			switch k {
			case "FREQ":
				t.Repeat = strings.ToLower(v)
			case "INTERVAL":
				t.Interval, _ = strconv.Atoi(v)
			case "WKST":
			default:
				simple = false
			}
		}
		if !simple || !slices.Contains([]string{"daily", "weekly", "monthly", "yearly"}, t.Repeat) {
			t.Repeat, t.Interval = "keep", 0
		}
	}
	for _, a := range td.Comps {
		if m, ok := reminderOf(a); ok {
			t.Reminders = append(t.Reminders, m)
		}
	}
	return t, true
}

// taskInput is a task as the form gives it, all of it.
type taskInput struct {
	Name      string `json:"name"` // the task being changed; "" for a new one
	ETag      string `json:"etag"`
	List      int64  `json:"list"` // where it goes, if not where it is
	Title     string `json:"title"`
	Notes     string `json:"notes"`
	Due       string `json:"due"`
	TZ        string `json:"tz"`
	Priority  string `json:"priority"`
	Repeat    string `json:"repeat"`
	Interval  int    `json:"interval"`
	Reminders *[]int `json:"reminders"` // left out: they stay
}

// buildTask makes a task's text, or changes one, keeping what other apps put in it.
func buildTask(existing *calObject, in taskInput, now time.Time) (data, name string, err error) {
	in.Title = strings.TrimSpace(strings.ToValidUTF8(in.Title, ""))
	switch {
	case in.Title == "":
		return "", "", errors.New("give the task a title")
	case utf8.RuneCountInString(in.Title) > 500, utf8.RuneCountInString(in.Notes) > 20000:
		return "", "", errors.New("the title or notes are too long")
	}
	zone := time.UTC
	if in.TZ != "" && in.TZ != "UTC" {
		if zone = ical.Location(in.TZ); zone == time.UTC {
			return "", "", errors.New("unknown time zone")
		}
	}
	var cal, td *ical.Comp
	if existing != nil {
		if cal, err = ical.Parse(existing.Data); err != nil {
			return "", "", errors.New("the task as saved can't be read")
		}
		if td = mainTask(cal); td == nil {
			return "", "", errors.New("only tasks can be changed here")
		}
		name = existing.Name
	} else {
		uid := newEventUID()
		name = uid + ".ics"
		td = &ical.Comp{Name: "VTODO", Props: []ical.Prop{{Name: "UID", Value: uid}, {Name: "CREATED", Value: now.UTC().Format("20060102T150405Z")}, {Name: "STATUS", Value: "NEEDS-ACTION"}}}
		cal = &ical.Comp{Name: "VCALENDAR", Props: []ical.Prop{{Name: "VERSION", Value: "2.0"}, {Name: "PRODID", Value: icalProdID}, {Name: "CALSCALE", Value: "GREGORIAN"}}, Comps: []*ical.Comp{td}}
	}
	is, _ := readTask(cal, zone)
	td.Set(ical.Prop{Name: "SUMMARY", Value: ical.EscapeText(in.Title)})
	if notes := strings.TrimSpace(strings.ToValidUTF8(in.Notes, "")); notes != is.Notes {
		td.Set(ical.Prop{Name: "DESCRIPTION", Value: ical.EscapeText(notes)})
	}
	if in.Due != is.Due {
		if in.Due == "" {
			for _, n := range []string{"DUE", "DURATION", "DTSTART"} {
				td.Remove(n)
			}
			in.Repeat = "" // it has nothing to count from
		} else if err := setDue(cal, td, in.Due, zone); err != nil {
			return "", "", err
		}
	}
	if in.Priority != is.Priority {
		n, ok := map[string]string{"": "", "high": "1", "medium": "5", "low": "9"}[in.Priority]
		if !ok {
			return "", "", errors.New("the priority isn't high, medium or low")
		}
		td.Set(ical.Prop{Name: "PRIORITY", Value: n})
	}
	in.Repeat = strings.ToLower(in.Repeat)
	if in.Repeat != "keep" && (in.Repeat != is.Repeat || max(in.Interval, 1) != max(is.Interval, 1)) {
		switch in.Repeat {
		case "":
			for _, n := range []string{"RRULE", "RDATE", "EXDATE"} {
				td.Remove(n)
			}
		case "daily", "weekly", "monthly", "yearly":
			if td.Prop("DTSTART") == nil {
				if td.Prop("DUE") == nil {
					return "", "", errors.New("give the task a day, to repeat from")
				}
				start := *td.Prop("DUE")
				start.Name = "DTSTART"
				td.Set(start)
			}
			rule := "FREQ=" + strings.ToUpper(in.Repeat)
			if in.Interval > 1 {
				rule += ";INTERVAL=" + strconv.Itoa(min(in.Interval, 999))
			}
			td.Set(ical.Prop{Name: "RRULE", Value: rule})
		default:
			return "", "", errors.New("unknown repeat")
		}
	}
	if in.Reminders != nil {
		if len(*in.Reminders) > 0 && td.Prop("DUE") == nil {
			return "", "", errors.New("give the task a day, to be reminded of it")
		}
		if err := setReminders(td, *in.Reminders, in.Title); err != nil {
			return "", "", err
		}
	}
	stampTask(td, now)
	return ical.Encode(cal), name, nil
}

func stampTask(td *ical.Comp, now time.Time) {
	seq, _ := strconv.Atoi(td.Value("SEQUENCE"))
	stamp := now.UTC().Format("20060102T150405Z")
	td.Set(ical.Prop{Name: "SEQUENCE", Value: strconv.Itoa(seq + 1)})
	td.Set(ical.Prop{Name: "DTSTAMP", Value: stamp})
	td.Set(ical.Prop{Name: "LAST-MODIFIED", Value: stamp})
}

// setDue gives a task a day or a time. It starts then too, as in an iPhone's
// Reminders: alarms and repeats count from the start.
func setDue(cal, td *ical.Comp, due string, zone *time.Location) error {
	at, allDay, err := clockTime(due, zone)
	if err != nil || at.Year() < 1900 || at.Year() > 2200 {
		return errors.New("the day it is due isn't a date")
	}
	was, _, had := dueOf(td, zone)
	p := ical.Prop{Name: "DUE"}
	switch {
	case allDay:
		p.Params, p.Value = []ical.Param{{Name: "VALUE", Values: []string{"DATE"}}}, at.Format("20060102")
	case zone == time.UTC:
		p.Value = at.Format("20060102T150405Z")
	default:
		p.Params, p.Value = []ical.Param{{Name: "TZID", Values: []string{zone.String()}}}, at.Format("20060102T150405")
		if !slices.ContainsFunc(cal.Comps, func(c *ical.Comp) bool { return c.Name == "VTIMEZONE" && c.Value("TZID") == zone.String() }) {
			cal.Comps = append([]*ical.Comp{vtimezone(zone)}, cal.Comps...)
		}
	}
	td.Remove("DURATION")
	td.Set(p)
	p.Name = "DTSTART"
	td.Set(p)
	if had {
		moveAlarms(td, at.Sub(was))
	}
	return nil
}

// moveAlarms moves the alarms set for a moment, as an iPhone's are.
func moveAlarms(td *ical.Comp, by time.Duration) {
	for _, a := range td.Comps {
		t := a.Prop("TRIGGER")
		if a.Name != "VALARM" || t == nil || !strings.EqualFold(t.Param("VALUE"), "DATE-TIME") {
			continue
		}
		if at, _, err := ical.Time(t); err == nil && at.Year() > 1990 {
			a.Set(ical.Prop{Name: "TRIGGER", Params: t.Params, Value: at.Add(by).UTC().Format("20060102T150405Z")})
			a.Remove("ACKNOWLEDGED")
		}
	}
}

// tickTask says that a task is done, or isn't. One that repeats goes on to its
// next time instead.
func tickTask(data string, done bool, zone *time.Location, now time.Time) (string, error) {
	cal, err := ical.Parse(data)
	if err != nil {
		return "", errors.New("the task as saved can't be read")
	}
	td := mainTask(cal)
	if td == nil {
		return "", errors.New("only tasks can be changed here")
	}
	if isDone(td) == done {
		return data, nil
	}
	if !done || !nextTime(td, zone, now) {
		if done {
			td.Set(ical.Prop{Name: "STATUS", Value: "COMPLETED"})
			td.Set(ical.Prop{Name: "COMPLETED", Value: now.UTC().Format("20060102T150405Z")})
			td.Set(ical.Prop{Name: "PERCENT-COMPLETE", Value: "100"})
		} else {
			td.Set(ical.Prop{Name: "STATUS", Value: "NEEDS-ACTION"})
			td.Remove("COMPLETED")
			td.Remove("PERCENT-COMPLETE")
		}
	}
	stampTask(td, now)
	return ical.Encode(cal), nil
}

// nextTime moves a task that repeats to the next time after today, and says
// whether there is one.
func nextTime(td *ical.Comp, zone *time.Location, now time.Time) bool {
	rule := td.Value("RRULE")
	start := td.Prop("DTSTART")
	if start == nil {
		start = td.Prop("DUE")
	}
	if rule == "" || start == nil {
		return false
	}
	at := timesOf(start, zone.String())
	if len(at) != 1 {
		return false
	}
	if !isDate(start) {
		at[0] = at[0].In(zoneOf(start, zone.String()))
	}
	n := now.In(zone)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	from := at[0]
	if today.After(from) {
		from = today
	}
	passed := 0
	for _, t := range ical.Repeats(at[0], rule, at[0], from.AddDate(5, 0, 0)) {
		if !t.After(at[0]) || t.Before(today) {
			passed++
			continue
		}
		for _, name := range []string{"DTSTART", "DUE"} {
			p := td.Prop(name)
			if p == nil {
				continue
			}
			is := timesOf(p, zone.String())
			if len(is) != 1 {
				return false
			}
			td.Set(likeStart(name, p, t.Add(is[0].Sub(at[0])), zone.String()))
		}
		parts := strings.Split(rule, ";")
		for i, p := range parts { // so many times, of which some are gone
			if k, v, _ := strings.Cut(p, "="); strings.EqualFold(k, "COUNT") {
				left, _ := strconv.Atoi(v)
				parts[i] = "COUNT=" + strconv.Itoa(max(left-passed, 1))
			}
		}
		td.Set(ical.Prop{Name: "RRULE", Value: strings.Join(parts, ";")})
		moveAlarms(td, t.Sub(at[0]))
		return true
	}
	return false
}

// ---- the page ----

// zoneIn is the clock of the browser that asks.
func zoneIn(tz string) *time.Location { return ical.Location(tz) }

type listView struct {
	calendar
	Shares []calShareView `json:"shares,omitempty"` // owner only
}

func (s *Server) tasksList(w http.ResponseWriter, r *http.Request) {
	lists, err := s.taskLists(r.Context(), userFrom(r))
	if err != nil {
		calFail(w, err)
		return
	}
	out, tasks := []listView{}, []task{}
	for i := range lists {
		v := listView{calendar: lists[i]}
		if v.Access == "owner" {
			v.Shares = s.calShares(r, &lists[i])
		}
		out = append(out, v)
		l, err := s.tasksOf(r.Context(), &lists[i], zoneIn(r.URL.Query().Get("tz")))
		if err != nil {
			calFail(w, err)
			return
		}
		tasks = append(tasks, l...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": out, "tasks": tasks})
}

func (s *Server) listFromURL(w http.ResponseWriter, r *http.Request) (*calendar, bool) {
	c, ok := s.calFromURL(w, r)
	if ok && !holdsTasks(*c) {
		calFail(w, errNoTasks)
		return nil, false
	}
	return c, ok
}

var errNoTasks = &calError{code: http.StatusForbidden, msg: "that calendar holds no tasks"}

// addTasks puts new tasks in a list.
func (s *Server) addTasks(ctx context.Context, c *calendar, items []taskInput) ([]string, error) {
	if len(items) == 0 || len(items) > mostTasks {
		return nil, &calError{code: http.StatusBadRequest, msg: "add 1 to 500 tasks at a time"}
	}
	type made struct{ name, data string }
	var all []made
	now := time.Now()
	for i, in := range items { // all are looked at before one is added
		data, name, err := buildTask(nil, in, now.Add(time.Duration(i)*time.Second)) // so they stay in this order
		if err != nil {
			return nil, &calError{code: http.StatusBadRequest, msg: err.Error()}
		}
		all = append(all, made{name, data})
	}
	var names []string
	for _, m := range all {
		if _, _, err := s.calPut(ctx, c, m.name, m.data, calPutOpts{ifNoneMatch: true}); err != nil {
			return names, err
		}
		names = append(names, m.name)
	}
	return names, nil
}

func (s *Server) tasksAdd(w http.ResponseWriter, r *http.Request) {
	c, ok := s.listFromURL(w, r)
	if !ok {
		return
	}
	var req struct {
		Tasks []taskInput `json:"tasks"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	names, err := s.addTasks(r.Context(), c, req.Tasks)
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"names": names})
}

func (s *Server) taskSave(w http.ResponseWriter, r *http.Request) {
	c, ok := s.listFromURL(w, r)
	if !ok {
		return
	}
	var in taskInput
	if !readJSON(w, r, &in) {
		return
	}
	o, err := s.calObject(r.Context(), c, in.Name)
	if err != nil {
		calFail(w, err)
		return
	}
	data, _, err := buildTask(o, in, time.Now())
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	etag := cmp.Or(in.ETag, o.ETag)
	if in.List == 0 || in.List == c.ID {
		_, _, err = s.calPut(r.Context(), c, o.Name, data, calPutOpts{ifMatch: etag})
	} else {
		var to *calendar
		if to, err = s.calendar(r.Context(), userFrom(r), in.List); err == nil {
			switch {
			case !holdsTasks(*to):
				err = errNoTasks
			case !c.writable():
				err = errCalReadOnly
			case etag != o.ETag:
				err = errCalChanged
			default:
				if _, _, err = s.calPut(r.Context(), to, o.Name, data, calPutOpts{ifNoneMatch: true}); err == nil {
					err = s.calDeleteObject(r.Context(), c, o.Name, etag)
				}
			}
		}
	}
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) taskDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.listFromURL(w, r)
	if !ok {
		return
	}
	o, err := s.calObject(r.Context(), c, r.URL.Query().Get("name"))
	if err == nil && o.Component != "VTODO" {
		err = errCalNotFound
	}
	if err == nil {
		err = s.calDeleteObject(r.Context(), c, o.Name, r.URL.Query().Get("etag"))
	}
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// tick says that a task is done or not, however it was changed meanwhile.
func (s *Server) tick(ctx context.Context, c *calendar, name string, done bool, zone *time.Location) error {
	for try := 0; ; try++ {
		o, err := s.calObject(ctx, c, name)
		if err != nil {
			return err
		}
		data, err := tickTask(o.Data, done, zone, time.Now())
		if err != nil {
			return &calError{code: http.StatusBadRequest, msg: err.Error()}
		}
		if data == o.Data {
			return nil
		}
		if _, _, err = s.calPut(ctx, c, name, data, calPutOpts{ifMatch: o.ETag}); !errors.Is(err, errCalChanged) || try == 3 {
			return err
		}
	}
}

func (s *Server) tasksTick(w http.ResponseWriter, r *http.Request) {
	c, ok := s.listFromURL(w, r)
	if !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
		Done bool   `json:"done"`
		TZ   string `json:"tz"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.tick(r.Context(), c, req.Name, req.Done, zoneIn(req.TZ)); err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// tasksClear takes the done ones out of a list.
func (s *Server) tasksClear(w http.ResponseWriter, r *http.Request) {
	c, ok := s.listFromURL(w, r)
	if !ok {
		return
	}
	n := 0
	for { // tasksOf gives the last ones of many
		l, err := s.tasksOf(r.Context(), c, time.UTC)
		l = slices.DeleteFunc(l, func(t task) bool { return !t.Done })
		for _, t := range l {
			if err = s.calDeleteObject(r.Context(), c, t.Name, t.ETag); err != nil {
				break
			}
			n++
		}
		if err != nil {
			calFail(w, err)
			return
		}
		if len(l) < oldDone {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"n": n})
}
