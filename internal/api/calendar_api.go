package api

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/ical"
)

// The web app's calendar: list, make, change and share calendars, and
// show and edit events. Calendar apps use CalDAV (caldav.go) instead.

func (s *Server) calendarAPIRoutes(r chi.Router) {
	r.Get("/calendars", s.calendarsList)
	r.Post("/calendars", s.calendarCreate)
	r.Patch("/calendars/{id}", s.setPatch(calendarShelf))
	r.Delete("/calendars/{id}", s.setDelete(calendarShelf))
	r.Get("/calendars/events", s.calendarEvents)
	r.Put("/calendars/{id}/events", s.calendarEventSave)
	r.Delete("/calendars/{id}/events", s.calendarEventDelete)
	r.Put("/calendars/{id}/shares", s.setShare(calendarShelf))
	r.Delete("/calendars/{id}/shares/{share}", s.setUnshare(calendarShelf))
	r.Post("/calendars/{id}/link", s.calendarLinkCreate)
	r.Delete("/calendars/{id}/link", s.calendarLinkDelete)
}

func calFail(w http.ResponseWriter, err error) {
	code, msg := calErrCode(err)
	if code == http.StatusInternalServerError {
		failErr(w, err)
		return
	}
	fail(w, code, msg)
}

type calShareView struct {
	ID     int64  `json:"id"`
	UserID int64  `json:"userId,omitempty"`
	Group  int64  `json:"groupId,omitempty"`
	Name   string `json:"name"`
	Access string `json:"access"`
}

type calView struct {
	calendar
	Events int64          `json:"events"`
	Shares []calShareView `json:"shares,omitempty"` // owner only
	Link   string         `json:"link,omitempty"`   // owner only: the subscription address
	CalDAV string         `json:"caldav"`           // the calendar's own CalDAV address
}

func (s *Server) calViews(r *http.Request, cals []calendar) []calView {
	base, out := s.publicBase(r), []calView{}
	for _, c := range cals {
		v := calView{calendar: c, CalDAV: base + c.on.setHref(userFrom(r).Username, c.homeSegment())}
		s.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM calendar_objects WHERE calendar_id = ?`, c.ID).Scan(&v.Events)
		if c.Access == "owner" {
			v.Shares = s.calShares(r, &c)
			var tok string
			if s.DB.QueryRowContext(r.Context(), `SELECT token FROM calendar_links WHERE calendar_id = ?`, c.ID).Scan(&tok) == nil {
				v.Link = s.linkBase(r) + "/cal/" + tok + ".ics"
			}
		}
		out = append(out, v)
	}
	return out
}

func (s *Server) calendarsList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	cals, err := s.calendars(r.Context(), u)
	if err != nil {
		calFail(w, err)
		return
	}
	out := s.calViews(r, cals)
	writeJSON(w, http.StatusOK, map[string]any{
		"calendars": out,
		"caldav":    s.publicBase(r) + caldavPrefix + "/",
		"username":  u.Username,
		"apps":      u.UsesApps(),
	})
}

// publicBase is the address apps reach Browsy at: its configured address,
// else the one this request came to.
func (s *Server) publicBase(r *http.Request) string {
	if s.Cfg.BaseURL != "" {
		return strings.TrimRight(s.Cfg.BaseURL, "/")
	}
	scheme := "http"
	if requestIsHTTPS(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// linkBase is the address for links given to others (BROWSY_SHARE_URL).
func (s *Server) linkBase(r *http.Request) string {
	if s.Cfg.ShareURL != "" {
		return strings.TrimRight(s.Cfg.ShareURL, "/")
	}
	return s.publicBase(r)
}

func (s *Server) calShares(r *http.Request, c *calendar) []calShareView {
	out := []calShareView{}
	rows, err := s.DB.QueryContext(r.Context(), c.on.sql(`SELECT sh.id, COALESCE(sh.user_id, 0), COALESCE(sh.group_id, 0), COALESCE(u.username, g.name, ''), sh.access
		FROM {shares} sh LEFT JOIN users u ON u.id = sh.user_id LEFT JOIN groups g ON g.id = sh.group_id
		WHERE sh.{id} = ? ORDER BY sh.group_id IS NULL, 4 COLLATE NOCASE`), c.ID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var v calShareView
		if rows.Scan(&v.ID, &v.UserID, &v.Group, &v.Name, &v.Access) == nil {
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) calendarCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		Color string `json:"color"`
		Tasks bool   `json:"tasks"` // a list of tasks, with no events
	}
	if !readJSON(w, r, &req) {
		return
	}
	var parts []string
	if req.Tasks {
		parts = []string{"VTODO"}
	}
	c, err := s.calCreate(r.Context(), calendarShelf, userFrom(r), req.Name, req.Color, "", parts)
	if err != nil {
		calFail(w, err)
		return
	}
	s.auditSet(r, c, "created", "")
	writeJSON(w, http.StatusOK, c)
}

// auditSet notes in the activity log what happened to a calendar or an
// address book.
func (s *Server) auditSet(r *http.Request, c *calendar, what, via string) {
	about := map[string]any{c.on.log: c.Name}
	if via != "" {
		about["via"] = via
	}
	s.audit(r, c.on.log+"_"+what, "", "", about)
}

func (s *Server) calFromURL(w http.ResponseWriter, r *http.Request) (*calendar, bool) {
	return s.setFromURL(w, r, calendarShelf)
}

func (s *Server) setFromURL(w http.ResponseWriter, r *http.Request, on *shelf) (*calendar, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad id")
		return nil, false
	}
	c, err := s.fromShelf(r.Context(), on, userFrom(r), id)
	if err != nil {
		calFail(w, err)
		return nil, false
	}
	return c, true
}

func (s *Server) setPatch(on *shelf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.setFromURL(w, r, on)
		if !ok {
			return
		}
		var req struct {
			Name        *string `json:"name"`
			Color       *string `json:"color"`
			Description *string `json:"description"`
			Order       *int64  `json:"order"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		if err := s.calUpdate(r.Context(), c, req.Name, req.Color, req.Description, req.Order); err != nil {
			calFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, c)
	}
}

func (s *Server) setDelete(on *shelf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.setFromURL(w, r, on)
		if !ok {
			return
		}
		if err := s.calDelete(r.Context(), c); err != nil {
			calFail(w, err)
			return
		}
		s.auditSet(r, c, "deleted", "")
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

// calendarEvents gives the events of the calendars shown, as iCalendar
// text (the web app works out repeats), that may fall between from and to.
func (s *Server) calendarEvents(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	q := r.URL.Query()
	var from, to *time.Time
	if t, err := time.Parse(time.RFC3339, q.Get("from")); err == nil {
		from = &t
	}
	if t, err := time.Parse(time.RFC3339, q.Get("to")); err == nil {
		to = &t
	}
	if from == nil || to == nil || to.Sub(*from) > 400*24*time.Hour || to.Before(*from) {
		fail(w, http.StatusBadRequest, "give from and to, at most a year apart")
		return
	}
	cals, err := s.calendars(r.Context(), u)
	if err != nil {
		calFail(w, err)
		return
	}
	want := map[int64]bool{}
	for _, v := range strings.Split(q.Get("ids"), ",") {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			want[id] = true
		}
	}
	type ev struct {
		Calendar int64 `json:"calendar"`
		calObject
	}
	out := []ev{}
	for _, c := range cals {
		if len(want) > 0 && !want[c.ID] {
			continue
		}
		objs, err := s.calObjects(r.Context(), &c, from, to, true)
		if err != nil {
			calFail(w, err)
			return
		}
		for _, o := range objs {
			out = append(out, ev{c.ID, o})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// eventInput is an event as the web app's form gives it.
type eventInput struct {
	Name        string `json:"name"` // the event being changed; "" for a new one
	ETag        string `json:"etag"`
	Summary     string `json:"summary"`
	Location    string `json:"location"`
	Description string `json:"description"`
	AllDay      bool   `json:"allDay"`
	Start       string `json:"start"` // 2026-12-14T10:00, or 2026-12-14 all day
	End         string `json:"end"`   // all day: the last day (included)
	TZ          string `json:"tz"`    // the browser's time zone, Europe/Lisbon
	Repeat      string `json:"repeat"`
	Interval    int    `json:"interval"`
	Until       string `json:"until"` // 2027-06-30, the last day it may happen
	// Only this one of a repeating event: when it starts by the repeat (a
	// moment, or a day like 2026-12-14 for all-day events).
	Only string `json:"only"`
	// Minutes before the start to remind at (below 0: after it, for all-day
	// events, which start at midnight). Left out: the reminders stay as they are.
	Reminders *[]int `json:"reminders"`
}

func (s *Server) calendarEventSave(w http.ResponseWriter, r *http.Request) {
	c, ok := s.calFromURL(w, r)
	if !ok {
		return
	}
	var in eventInput
	if !readJSON(w, r, &in) {
		return
	}
	var existing *calObject
	if in.Name != "" {
		o, err := s.calObject(r.Context(), c, in.Name)
		if err != nil {
			calFail(w, err)
			return
		}
		existing = o
	}
	data, name, err := buildEvent(existing, in, time.Now())
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	opts := calPutOpts{ifNoneMatch: existing == nil}
	if existing != nil {
		opts.ifMatch = in.ETag
		if opts.ifMatch == "" {
			opts.ifMatch = existing.ETag
		}
	}
	etag, _, err := s.calPut(r.Context(), c, name, data, opts)
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "etag": etag})
}

func (s *Server) calendarEventDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.calFromURL(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	if at := q.Get("only"); at != "" { // one of a repeating event
		o, err := s.calObject(r.Context(), c, q.Get("name"))
		if err != nil {
			calFail(w, err)
			return
		}
		data, err := withoutOccurrence(o.Data, at, q.Get("tz"), time.Now())
		if err != nil {
			fail(w, http.StatusBadRequest, err.Error())
			return
		}
		opts := calPutOpts{ifMatch: q.Get("etag")}
		if opts.ifMatch == "" {
			opts.ifMatch = o.ETag
		}
		if _, _, err := s.calPut(r.Context(), c, o.Name, data, opts); err != nil {
			calFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if err := s.calDeleteObject(r.Context(), c, q.Get("name"), q.Get("etag")); err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

const icalProdID = "-//Browsy//Calendar//EN"

func newEventUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ---- reminders ----

const (
	maxReminders   = 10
	reminderBefore = 60 * 24 * 60 // at most 60 days before
	reminderAfter  = 24 * 60      // or a day after the start
)

// reminderOf is the minutes before the start an alarm rings at, when it is
// one the form can show: a message or sound, by a time from the start. Others
// (by email, at a fixed moment, from the end) belong to the app that set them.
func reminderOf(a *ical.Comp) (int, bool) {
	t := a.Prop("TRIGGER")
	if a.Name != "VALARM" || t == nil || strings.EqualFold(t.Param("RELATED"), "END") {
		return 0, false
	}
	if act := strings.ToUpper(a.Value("ACTION")); act != "DISPLAY" && act != "AUDIO" {
		return 0, false
	}
	d, err := ical.Duration(t.Value)
	if err != nil || d%time.Minute != 0 {
		return 0, false
	}
	return int(-d / time.Minute), true
}

// setReminders makes the event ring at these times only. An alarm already
// there for one of them stays as its app wrote it.
func setReminders(ev *ical.Comp, minutes []int, summary string) error {
	want := map[int]bool{}
	for _, m := range minutes {
		if m > reminderBefore || m < -reminderAfter {
			return errors.New("that reminder is too far from the event")
		}
		want[m] = true
	}
	if len(want) > maxReminders {
		return errors.New("that's too many reminders")
	}
	comps := []*ical.Comp{} // not in place: a changed repeat shares them with its event
	for _, c := range ev.Comps {
		m, ours := reminderOf(c)
		if ours && !want[m] {
			continue
		}
		if ours {
			want[m] = false // already there
		}
		comps = append(comps, c)
	}
	for _, m := range minutes {
		if !want[m] {
			continue
		}
		want[m] = false
		sign := "-"
		n := m
		if m <= 0 {
			sign, n = "", -m
		}
		trigger := fmt.Sprintf("%sPT%dM", sign, n)
		if n > 0 && n%(24*60) == 0 {
			trigger = fmt.Sprintf("%sP%dD", sign, n/(24*60))
		}
		comps = append(comps, &ical.Comp{Name: "VALARM", Props: []ical.Prop{
			{Name: "ACTION", Value: "DISPLAY"},
			{Name: "TRIGGER", Value: trigger},
			{Name: "DESCRIPTION", Value: ical.EscapeText(summary)},
		}})
	}
	ev.Comps = comps
	return nil
}

// ---- one of a repeating event ----

// mainEvent is the event itself, not one of its changed occurrences.
func mainEvent(cal *ical.Comp) *ical.Comp {
	for _, c := range cal.Comps {
		if c.Name == "VEVENT" && c.Prop("RECURRENCE-ID") == nil {
			return c
		}
	}
	return nil
}

func isDate(p *ical.Prop) bool {
	return strings.EqualFold(p.Param("VALUE"), "DATE") || len(strings.TrimSpace(p.Value)) == 8
}

// zoneOf is the clock a time is written in: its own zone, or tz (the
// browser's) when it names none, or one Browsy doesn't know.
func zoneOf(p *ical.Prop, tz string) *time.Location {
	if strings.HasSuffix(strings.TrimSpace(p.Value), "Z") {
		return time.UTC
	}
	id := p.Param("TZID")
	if loc := ical.Location(id); loc != time.UTC || strings.EqualFold(id, "UTC") {
		return loc
	}
	return ical.Location(tz)
}

// timesOf reads a property's times (EXDATE may hold several), each on its
// own clock.
func timesOf(p *ical.Prop, tz string) []time.Time {
	layout, loc := "20060102T150405", zoneOf(p, tz)
	if isDate(p) {
		layout, loc = "20060102", time.UTC
	}
	var out []time.Time
	for _, v := range strings.Split(p.Value, ",") {
		if t, err := time.ParseInLocation(layout, strings.TrimSuffix(strings.TrimSpace(v), "Z"), loc); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// likeStart is a property holding t, written the way start (DTSTART) is.
func likeStart(name string, start *ical.Prop, t time.Time, tz string) ical.Prop {
	p := ical.Prop{Name: name, Params: slices.Clone(start.Params)}
	switch {
	case isDate(start):
		p.Value = t.Format("20060102")
	case strings.HasSuffix(strings.TrimSpace(start.Value), "Z"):
		p.Value = t.UTC().Format("20060102T150405Z")
	default:
		p.Value = t.In(zoneOf(start, tz)).Format("20060102T150405")
	}
	return p
}

// which reads the "only" of a request as a RECURRENCE-ID of ev, and finds
// the changed occurrence for it, if there is one (its place in cal.Comps, or -1).
func which(cal, ev *ical.Comp, only, tz string) (ical.Prop, int, error) {
	start := ev.Prop("DTSTART")
	if start == nil || (ev.Prop("RRULE") == nil && ev.Prop("RDATE") == nil) {
		return ical.Prop{}, -1, errors.New("this event doesn't repeat")
	}
	layout := time.RFC3339
	if isDate(start) {
		layout = "2006-01-02"
	}
	at, err := time.Parse(layout, only)
	if err != nil {
		return ical.Prop{}, -1, errors.New("which repeat to change isn't clear")
	}
	i := slices.IndexFunc(cal.Comps, func(c *ical.Comp) bool {
		id := c.Prop("RECURRENCE-ID")
		if c.Name != "VEVENT" || id == nil {
			return false
		}
		t := timesOf(id, tz)
		return len(t) == 1 && t[0].Equal(at)
	})
	return likeStart("RECURRENCE-ID", start, at, tz), i, nil
}

// occurrence is the part of cal for one repeat of ev, made from ev when
// that repeat has not been changed before.
func occurrence(cal, ev *ical.Comp, only, tz string) (*ical.Comp, error) {
	id, i, err := which(cal, ev, only, tz)
	if err != nil {
		return nil, err
	}
	if i >= 0 {
		return cal.Comps[i], nil
	}
	one := &ical.Comp{Name: ev.Name, Props: slices.Clone(ev.Props), Comps: slices.Clone(ev.Comps)}
	for _, n := range []string{"RRULE", "RDATE", "EXDATE", "EXRULE"} {
		one.Remove(n)
	}
	one.Set(id)
	cal.Comps = append(cal.Comps, one)
	return one, nil
}

// withoutOccurrence takes one repeat out of an event.
func withoutOccurrence(data, only, tz string, now time.Time) (string, error) {
	cal, err := ical.Parse(data)
	if err != nil {
		return "", errors.New("the event as saved can't be read")
	}
	ev := mainEvent(cal)
	if ev == nil {
		return "", errors.New("only events can be changed here")
	}
	id, i, err := which(cal, ev, only, tz)
	if err != nil {
		return "", err
	}
	if i >= 0 {
		cal.Comps = slices.Delete(cal.Comps, i, i+1)
	}
	id.Name = "EXDATE"
	ev.Props = append(ev.Props, id)
	seq, _ := strconv.Atoi(ev.Value("SEQUENCE"))
	ev.Set(ical.Prop{Name: "SEQUENCE", Value: strconv.Itoa(seq + 1)})
	ev.Set(ical.Prop{Name: "DTSTAMP", Value: now.UTC().Format("20060102T150405Z")})
	ev.Set(ical.Prop{Name: "LAST-MODIFIED", Value: now.UTC().Format("20060102T150405Z")})
	return ical.Encode(cal), nil
}

// moveExceptions keeps the repeats taken out (EXDATE) or changed
// (RECURRENCE-ID) matched to theirs when the event moves to another day or
// hour: they are named by when they would have started. Without this, a
// deleted repeat would come back.
func moveExceptions(cal, ev *ical.Comp, start time.Time, allDay bool, loc *time.Location) {
	old := ev.Prop("DTSTART")
	if old == nil {
		return
	}
	was := timesOf(old, loc.String())
	if len(was) != 1 {
		return
	}
	// The day on the clock the event is written in from now on.
	day := func(t time.Time, date bool) time.Time {
		if !date {
			t = t.In(loc)
		}
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	if isDate(old) == allDay && (allDay && was[0].Equal(start) || !allDay && was[0].Equal(start) && zoneOf(old, loc.String()).String() == loc.String()) {
		return // it didn't move
	}
	shift := day(start, allDay).Sub(day(was[0], isDate(old)))
	move := func(p ical.Prop) []ical.Prop {
		var out []ical.Prop
		for _, t := range timesOf(&p, loc.String()) {
			d := day(t, isDate(&p)).Add(shift)
			q := ical.Prop{Name: p.Name}
			switch {
			case allDay:
				q.Params, q.Value = []ical.Param{{Name: "VALUE", Values: []string{"DATE"}}}, d.Format("20060102")
			default:
				at := time.Date(d.Year(), d.Month(), d.Day(), start.Hour(), start.Minute(), start.Second(), 0, loc)
				if q.Value = at.Format("20060102T150405"); loc == time.UTC {
					q.Value += "Z"
				} else {
					q.Params = []ical.Param{{Name: "TZID", Values: []string{loc.String()}}}
				}
			}
			out = append(out, q)
		}
		return out
	}
	var props []ical.Prop
	for _, p := range ev.Props {
		if p.Name == "EXDATE" {
			props = append(props, move(p)...)
		} else {
			props = append(props, p)
		}
	}
	ev.Props = props
	for _, c := range cal.Comps {
		if id := c.Prop("RECURRENCE-ID"); c.Name == "VEVENT" && id != nil {
			if q := move(*id); len(q) == 1 {
				c.Set(q[0])
			}
		}
	}
}

// buildEvent makes an event's text from the form, or changes an existing
// one, keeping everything the form doesn't show (alarms, attendees, other
// apps' properties, changed occurrences).
//
// With in.Only, only that one of a repeating event changes.
func buildEvent(existing *calObject, in eventInput, now time.Time) (data, name string, err error) {
	in.Summary = strings.TrimSpace(in.Summary)
	switch {
	case in.Summary == "":
		return "", "", errors.New("give the event a title")
	case utf8.RuneCountInString(in.Summary) > 500, utf8.RuneCountInString(in.Location) > 500, utf8.RuneCountInString(in.Description) > 20000:
		return "", "", errors.New("the title, place or notes are too long")
	}
	loc := time.UTC
	if in.TZ != "" && in.TZ != "UTC" {
		loc = ical.Location(in.TZ)
		if loc == time.UTC {
			return "", "", errors.New("unknown time zone")
		}
	}
	var start, end time.Time
	if in.AllDay {
		start, err = time.Parse("2006-01-02", in.Start)
		if err == nil {
			end, err = time.Parse("2006-01-02", in.End)
		}
		end = end.AddDate(0, 0, 1) // iCalendar's end day is the day after
	} else {
		start, err = time.ParseInLocation("2006-01-02T15:04", in.Start, loc)
		if err == nil {
			end, err = time.ParseInLocation("2006-01-02T15:04", in.End, loc)
		}
	}
	if err != nil {
		return "", "", errors.New("the start or end isn't a date")
	}
	if end.Before(start) {
		return "", "", errors.New("the event ends before it starts")
	}
	if start.Year() < 1900 || start.Year() > 2200 {
		return "", "", errors.New("that date is too far away")
	}

	var cal *ical.Comp
	var ev *ical.Comp
	if existing != nil {
		cal, err = ical.Parse(existing.Data)
		if err != nil {
			return "", "", errors.New("the event as saved can't be read")
		}
		if ev = mainEvent(cal); ev == nil {
			return "", "", errors.New("only events can be changed here")
		}
		name = existing.Name
		if in.Only != "" {
			if ev, err = occurrence(cal, ev, in.Only, in.TZ); err != nil {
				return "", "", err
			}
			in.Repeat = ""
		}
		// An event keeps the zone it was made in: a meeting at 9:00 in New York
		// changed from Lisbon stays at 9:00 there, all year.
		if p := ev.Prop("DTSTART"); p != nil && !in.AllDay && !isDate(p) {
			if own := ical.Location(p.Param("TZID")); own != time.UTC {
				loc, start, end = own, start.In(own), end.In(own)
			}
		}
		if in.Only == "" && in.Repeat != "" {
			moveExceptions(cal, ev, start, in.AllDay, loc)
		}
		seq, _ := strconv.Atoi(ev.Value("SEQUENCE"))
		ev.Set(ical.Prop{Name: "SEQUENCE", Value: strconv.Itoa(seq + 1)})
	} else {
		uid := newEventUID()
		name = uid + ".ics"
		ev = &ical.Comp{Name: "VEVENT", Props: []ical.Prop{{Name: "UID", Value: uid}, {Name: "CREATED", Value: now.UTC().Format("20060102T150405Z")}}}
		cal = &ical.Comp{Name: "VCALENDAR", Props: []ical.Prop{{Name: "VERSION", Value: "2.0"}, {Name: "PRODID", Value: icalProdID}, {Name: "CALSCALE", Value: "GREGORIAN"}}, Comps: []*ical.Comp{ev}}
	}
	ev.Set(ical.Prop{Name: "DTSTAMP", Value: now.UTC().Format("20060102T150405Z")})
	ev.Set(ical.Prop{Name: "LAST-MODIFIED", Value: now.UTC().Format("20060102T150405Z")})
	ev.Set(ical.Prop{Name: "SUMMARY", Value: ical.EscapeText(in.Summary)})
	ev.Set(ical.Prop{Name: "LOCATION", Value: ical.EscapeText(strings.TrimSpace(in.Location))})
	ev.Set(ical.Prop{Name: "DESCRIPTION", Value: ical.EscapeText(strings.TrimRight(in.Description, " \n"))})
	ev.Remove("DURATION")
	switch {
	case in.AllDay:
		ev.Set(ical.Prop{Name: "DTSTART", Params: []ical.Param{{Name: "VALUE", Values: []string{"DATE"}}}, Value: start.Format("20060102")})
		ev.Set(ical.Prop{Name: "DTEND", Params: []ical.Param{{Name: "VALUE", Values: []string{"DATE"}}}, Value: end.Format("20060102")})
	case loc == time.UTC:
		ev.Set(ical.Prop{Name: "DTSTART", Value: start.UTC().Format("20060102T150405Z")})
		ev.Set(ical.Prop{Name: "DTEND", Value: end.UTC().Format("20060102T150405Z")})
	default:
		tzid := []ical.Param{{Name: "TZID", Values: []string{loc.String()}}}
		ev.Set(ical.Prop{Name: "DTSTART", Params: tzid, Value: start.Format("20060102T150405")})
		ev.Set(ical.Prop{Name: "DTEND", Params: tzid, Value: end.Format("20060102T150405")})
		has := false
		for _, c := range cal.Comps {
			has = has || (c.Name == "VTIMEZONE" && c.Value("TZID") == loc.String())
		}
		if !has {
			cal.Comps = append([]*ical.Comp{vtimezone(loc)}, cal.Comps...)
		}
	}
	if in.Reminders != nil {
		if err := setReminders(ev, *in.Reminders, in.Summary); err != nil {
			return "", "", err
		}
	}
	switch strings.ToUpper(in.Repeat) {
	case "KEEP":
		// a repeat the form can't show: left as it is
	case "":
		ev.Remove("RRULE")
		ev.Remove("RDATE")
		ev.Remove("EXDATE")
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
		rule := "FREQ=" + strings.ToUpper(in.Repeat)
		if in.Interval > 1 {
			rule += ";INTERVAL=" + strconv.Itoa(min(in.Interval, 999))
		}
		if in.Until != "" {
			u, err := time.ParseInLocation("2006-01-02", in.Until, loc)
			if err != nil || u.Before(start.Truncate(24*time.Hour)) {
				return "", "", errors.New("it must repeat until a day after it starts")
			}
			if in.AllDay {
				rule += ";UNTIL=" + u.Format("20060102")
			} else {
				rule += ";UNTIL=" + u.Add(24*time.Hour-time.Second).UTC().Format("20060102T150405Z")
			}
		}
		ev.Set(ical.Prop{Name: "RRULE", Value: rule})
	default:
		return "", "", errors.New("unknown repeat")
	}
	return ical.Encode(cal), name, nil
}

// ---- sharing ----

func (s *Server) setShare(on *shelf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.setFromURL(w, r, on)
		if !ok {
			return
		}
		u := userFrom(r)
		if c.Access != "owner" {
			calFail(w, on.owner)
			return
		}
		if !s.limitsFor(r.Context(), u.ID).SharePeople {
			fail(w, http.StatusForbidden, "sharing with people is turned off for your account")
			return
		}
		var req struct {
			UserID  int64  `json:"userId"`
			GroupID int64  `json:"groupId"`
			Access  string `json:"access"`
		}
		if !readJSON(w, r, &req) {
			return
		}
		if req.Access != "read" && req.Access != "write" {
			fail(w, http.StatusBadRequest, "access is read or write")
			return
		}
		var n int
		s.DB.QueryRowContext(r.Context(), on.sql(`SELECT COUNT(*) FROM {shares} WHERE {id} = ?`), c.ID).Scan(&n)
		switch {
		case (req.UserID == 0) == (req.GroupID == 0):
			fail(w, http.StatusBadRequest, "share with a person or a group")
			return
		case req.UserID == u.ID:
			fail(w, http.StatusBadRequest, "it's yours already")
			return
		case n >= calMaxShares:
			fail(w, http.StatusForbidden, on.a+" can be shared with at most 100 people and groups")
			return
		}
		var exists int
		if req.UserID != 0 {
			s.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM users WHERE id = ? AND `+auth.Active("users"), req.UserID).Scan(&exists)
		} else {
			s.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM groups WHERE id = ?`, req.GroupID).Scan(&exists)
		}
		if exists == 0 {
			fail(w, http.StatusNotFound, "no such person or group")
			return
		}
		var uid, gid any
		conflict := "user_id"
		if req.UserID != 0 {
			uid = req.UserID
		} else {
			gid, conflict = req.GroupID, "group_id"
		}
		_, err := s.DB.ExecContext(r.Context(), on.sql(`INSERT INTO {shares} ({id}, user_id, group_id, access, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT ({id}, `+conflict+`) DO UPDATE SET access = excluded.access`), c.ID, uid, gid, req.Access, time.Now().Unix())
		if err != nil {
			failErr(w, err)
			return
		}
		// Apps notice the change at their next sync.
		s.DB.ExecContext(r.Context(), on.sql(`UPDATE {sets} SET sync = sync + 1 WHERE id = ?`), c.ID)
		s.audit(r, on.log+"_shared", "", "", map[string]any{on.log: c.Name, "user": req.UserID, "group": req.GroupID, "access": req.Access})
		writeJSON(w, http.StatusOK, s.calShares(r, c))
	}
}

func (s *Server) setUnshare(on *shelf) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.setFromURL(w, r, on)
		if !ok {
			return
		}
		if c.Access != "owner" {
			calFail(w, on.owner)
			return
		}
		id, _ := strconv.ParseInt(chi.URLParam(r, "share"), 10, 64)
		res, err := s.DB.ExecContext(r.Context(), on.sql(`DELETE FROM {shares} WHERE id = ? AND {id} = ?`), id, c.ID)
		if err != nil {
			failErr(w, err)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			fail(w, http.StatusNotFound, "no such share")
			return
		}
		s.audit(r, on.log+"_unshared", "", "", map[string]any{on.log: c.Name, "share": id})
		writeJSON(w, http.StatusOK, s.calShares(r, c))
	}
}

// ---- subscription links ----

func (s *Server) calendarLinkCreate(w http.ResponseWriter, r *http.Request) {
	c, ok := s.calFromURL(w, r)
	if !ok {
		return
	}
	u := userFrom(r)
	if c.Access != "owner" {
		calFail(w, errCalOwner)
		return
	}
	if !s.limitsFor(r.Context(), u.ID).ShareLinks {
		fail(w, http.StatusForbidden, "share links are turned off for your account")
		return
	}
	tok := newToken(32)
	if _, err := s.DB.ExecContext(r.Context(), `INSERT INTO calendar_links (calendar_id, token, created_at) VALUES (?, ?, ?)
		ON CONFLICT (calendar_id) DO UPDATE SET token = excluded.token, created_at = excluded.created_at, fetched_at = NULL`,
		c.ID, tok, time.Now().Unix()); err != nil {
		failErr(w, err)
		return
	}
	s.audit(r, "calendar_link_created", "", "", map[string]any{"calendar": c.Name})
	writeJSON(w, http.StatusOK, map[string]string{"link": s.linkBase(r) + "/cal/" + tok + ".ics"})
}

func (s *Server) calendarLinkDelete(w http.ResponseWriter, r *http.Request) {
	c, ok := s.calFromURL(w, r)
	if !ok {
		return
	}
	if c.Access != "owner" {
		calFail(w, errCalOwner)
		return
	}
	s.DB.ExecContext(r.Context(), `DELETE FROM calendar_links WHERE calendar_id = ?`, c.ID)
	s.audit(r, "calendar_link_deleted", "", "", map[string]any{"calendar": c.Name})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// calendarLinkServe answers a subscription link with the whole calendar,
// read-only. It stops when the link is removed, the owner's account ends,
// or share links are turned off for them.
func (s *Server) calendarLinkServe(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimSuffix(chi.URLParam(r, "token"), ".ics")
	if len(tok) < 40 || len(tok) > 64 {
		http.NotFound(w, r)
		return
	}
	c := calendar{on: calendarShelf}
	var fetched sql.NullInt64
	err := s.DB.QueryRowContext(r.Context(), `SELECT `+calCols+`, l.fetched_at FROM calendar_links l
		JOIN calendars c ON c.id = l.calendar_id JOIN users u ON u.id = c.owner_id
		WHERE l.token = ? AND `+auth.Active("u"), tok).Scan(&c.ID, &c.OwnerID, &c.Owner, &c.Slug, &c.Name, &c.Color, &c.Description, &c.Order, new(string), &c.Sync, &c.SyncFloor, &fetched)
	if err != nil || !s.limitsFor(r.Context(), c.OwnerID).ShareLinks {
		http.NotFound(w, r)
		return
	}
	if now := time.Now().Unix(); !fetched.Valid || now-fetched.Int64 > 3600 {
		s.DB.ExecContext(r.Context(), `UPDATE calendar_links SET fetched_at = ? WHERE calendar_id = ?`, now, c.ID)
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	s.serveCalendarExport(w, r, &c)
}

// serveCalendarExport writes a whole calendar as one .ics file.
func (s *Server) serveCalendarExport(w http.ResponseWriter, r *http.Request, c *calendar) {
	etag := `"c` + strconv.FormatInt(c.ID, 10) + "-" + strconv.FormatInt(c.Sync, 10) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=300")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	objs, err := s.calObjects(r.Context(), c, nil, nil, true)
	if err != nil {
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="`+calSlugFrom(c.Name, "calendar")+`.ics"`)
	if r.Method == http.MethodHead {
		return
	}
	head := &ical.Comp{Name: "VCALENDAR", Props: []ical.Prop{
		{Name: "VERSION", Value: "2.0"},
		{Name: "PRODID", Value: icalProdID},
		{Name: "CALSCALE", Value: "GREGORIAN"},
		{Name: "X-WR-CALNAME", Value: ical.EscapeText(c.Name)},
		{Name: "X-PUBLISHED-TTL", Value: "PT1H"},
		{Name: "REFRESH-INTERVAL", Params: []ical.Param{{Name: "VALUE", Values: []string{"DURATION"}}}, Value: "PT1H"},
	}}
	if c.Color != "" {
		head.Props = append(head.Props, ical.Prop{Name: "X-APPLE-CALENDAR-COLOR", Value: c.Color})
	}
	text := ical.Encode(head)
	io.WriteString(w, strings.TrimSuffix(text, "END:VCALENDAR\r\n"))
	zones := map[string]bool{}
	for _, o := range objs {
		cal, err := ical.Parse(o.Data)
		if err != nil {
			continue
		}
		for _, k := range cal.Comps {
			if k.Name == "VTIMEZONE" {
				id := k.Value("TZID")
				if zones[id] {
					continue
				}
				zones[id] = true
			}
			io.WriteString(w, ical.Encode(k))
		}
	}
	io.WriteString(w, "END:VCALENDAR\r\n")
}
