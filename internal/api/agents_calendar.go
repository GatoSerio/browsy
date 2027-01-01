package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/ical"
	"github.com/GatoSerio/browsy/internal/module"
)

// What AI agents may do with the person's calendars (agents.go): see what
// they have and add to it. What is there already they only suggest to change.
// To an agent an event is its calendar and name: "3/5f0c.ics".

const (
	calendarArea  = "calendar"
	suggestEvents = "events"

	mostAdded = 100
	eventTime = "2006-01-02T15:04"
	shownTime = "2006-01-02 15:04" // to the person
)

func (s *Server) calendarTools() []module.Tool {
	when := "2027-03-05T10:00, or 2027-03-05 for a whole day"
	return []module.Tool{
		{Name: "overview", Title: "The calendars", Args: module.Object(module.Schema{}), Do: s.tellCalendars,
			About: "Lists the calendars the person sees, theirs and those shared with them, and which they may change, with the time here and the time zone. Start here."},
		{Name: "events", Title: "What is in the calendar", Do: s.tellEvents, Finds: true, Lately: map[string]module.Schema{"coming": {}},
			About: "Lists events in order: the next 31 days, or the days you name. One that repeats is there each time. With text and no days, looks at all years and tells each event once, the next time it happens or else the last. Times are on the clock of the zone it tells.",
			Args: module.Object(module.Page(module.Schema{
				"text":     module.Text("Words in the title, place or notes."),
				"from":     module.Text("This day or later: 2027-01-31. Today, unless you say."),
				"to":       module.Text("This day or before, at most a year after from."),
				"calendar": module.Number("Only this one, by its id."),
			}))},
		{Name: "add", Title: "Add events", Writes: true, Do: s.agentAddsEvents,
			About: "Adds new events to a calendar, at once. Others see them too in a calendar that is shared. Add only what the person asked for, and look first whether it is there already. Tell them what you added and when.",
			Args: module.Object(module.Schema{
				"zone": module.Text("The time zone of the times, such as Europe/Lisbon. The one calendar_overview tells, unless you say."),
				"events": module.List(module.Object(module.Schema{
					"calendar":  module.Number("Its id. The person's first one unless you say."),
					"title":     module.Text("What it is."),
					"start":     module.Text(when),
					"end":       module.Text("When it ends, written as start is. For whole days the last one. An hour after, or the same day, unless you say."),
					"place":     module.Text("Where."),
					"notes":     module.Text("Anything else."),
					"reminders": module.List(module.Schema{"type": "integer"}, "Minutes before the start to remind them at."),
					"repeat":    module.OneOf("If it repeats.", "daily", "weekly", "monthly", "yearly"),
					"every":     module.Number("2 for every second day, week, month or year."),
					"until":     module.Text("The last day it may repeat on: 2027-06-30."),
				}, "title", "start"), "At most 100."),
			}, "events")},
		{Name: "suggest_changes", Title: "Suggest changes to events", Do: s.suggestEvents,
			About: "Suggests another title, time, place or notes for events that are there, or to take them out. Nothing changes until the person says yes, and they can undo it. For one that repeats, only says which time is meant; without it all change, and then not when they are.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"events": module.List(module.Object(module.Schema{
					"event":  module.Text("As calendar_events tells it."),
					"only":   module.Text("Of one that repeats, only this time, as calendar_events tells it."),
					"title":  module.Text("Its new title."),
					"start":  module.Text("Its new start: " + when + ". On the clock of the zone calendar_events tells."),
					"end":    module.Text("Its new end. As long as it was, unless you say."),
					"place":  module.Text("Its new place."),
					"notes":  module.Text("Its new notes, all of them."),
					"remove": module.Schema{"type": "boolean", "description": "Take it out."},
					"why":    module.Text("Only if this one has a reason of its own."),
				}, "event"), "At most 500.")}, "title", "why", "events")},
	}
}

func (s *Server) calendarSuggests() map[string]module.Suggests {
	return map[string]module.Suggests{suggestEvents: {Do: s.takeEvent, Undo: s.undoEvent}, suggestTasks: {Do: s.takeTask, Undo: s.undoTask}}
}

// clockOf is the time zone a person's times are told in: Browsy's own, or if
// nobody set that, the one most of their last events are in.
func (s *Server) clockOf(r *http.Request) *time.Location {
	here := s.clock
	if here == nil {
		here = clockHere()
	}
	if n := here.String(); n != "UTC" && n != "Etc/UTC" {
		return here
	}
	rows, err := s.DB.QueryContext(r.Context(), `SELECT o.data FROM calendar_objects o JOIN calendars c ON c.id = o.calendar_id
		WHERE c.owner_id = ? AND o.component = 'VEVENT' ORDER BY o.modified DESC LIMIT 20`, userFrom(r).ID)
	if err != nil {
		return here
	}
	defer rows.Close()
	in, most := map[string]int{}, 0
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			break
		}
		cal, err := ical.Parse(data)
		if err != nil {
			continue
		}
		ev := mainEvent(cal)
		if ev == nil || ev.Prop("DTSTART") == nil {
			continue
		}
		loc := ical.Location(ev.Prop("DTSTART").Param("TZID"))
		if loc == time.UTC {
			continue
		}
		if in[loc.String()]++; in[loc.String()] > most {
			here, most = loc, in[loc.String()]
		}
	}
	return here
}

// clockHere is the time zone Browsy runs in, by name if it has one.
func clockHere() *time.Location {
	name := time.Local.String()
	if name == "Local" {
		at, _ := os.Readlink("/etc/localtime")
		_, name, _ = strings.Cut(at, "zoneinfo/")
	}
	return ical.Location(name)
}

func calRefused(err error) error {
	var no *calError
	if errors.As(err, &no) {
		return module.Refused(no.msg)
	}
	return err
}

func (s *Server) tellCalendars(r *http.Request, _ json.RawMessage) (any, error) {
	list, err := s.calendars(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	type told struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		About  string `json:"about,omitempty"`
		Owner  string `json:"sharedBy,omitempty"`
		Change bool   `json:"mayChange"`
	}
	out := []told{}
	for _, c := range list {
		t := told{ID: c.ID, Name: c.Name, About: c.Description, Change: c.writable()}
		if c.Access != "owner" {
			t.Owner = c.Owner
		}
		out = append(out, t)
	}
	zone := s.clockOf(r)
	return map[string]any{"calendars": out, "now": time.Now().In(zone).Format(eventTime), "zone": zone.String()}, nil
}

// ---- when things happen ----

// happens is an event, one of the times if it repeats.
type happens struct {
	only       string // which one, for one that repeats
	start, end time.Time
	allDay     bool
	ev         *ical.Comp
	rule       string
}

func (h happens) text(prop string) string {
	return strings.TrimSpace(ical.UnescapeText(h.ev.Value(prop)))
}

// at writes its start and end as an agent gives them: whole days with the last.
func (h happens) at(whole string) (start, end string) {
	if h.allDay {
		return h.start.Format(time.DateOnly), h.end.AddDate(0, 0, -1).Format(time.DateOnly)
	}
	return h.start.Format(whole), h.end.Format(whole)
}

// timed reads when a component is, without its repeats.
func timed(ev *ical.Comp, zone *time.Location) (h happens, ok bool) {
	p := ev.Prop("DTSTART")
	if p == nil {
		return h, false
	}
	at := timesOf(p, zone.String())
	if len(at) != 1 {
		return h, false
	}
	h = happens{start: at[0], end: at[0], allDay: isDate(p), ev: ev}
	if h.allDay {
		h.end = h.start.AddDate(0, 0, 1)
	}
	if p := ev.Prop("DTEND"); p != nil {
		if at := timesOf(p, zone.String()); len(at) == 1 && at[0].After(h.start) {
			h.end = at[0]
		}
	} else if d, err := ical.Duration(ev.Value("DURATION")); err == nil && d > 0 {
		h.end = h.start.Add(d)
	}
	return h, true
}

// timesBetween are the times an event happens between two moments.
func timesBetween(cal *ical.Comp, zone *time.Location, from, to time.Time) (out []happens) {
	moment := func(t time.Time, allDay bool) time.Time {
		if allDay { // a day where the person is
			return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, zone)
		}
		return t
	}
	add := func(h happens) {
		start, end := moment(h.start, h.allDay), moment(h.end, h.allDay)
		if start.Before(to) && (end.After(from) || !start.Before(from)) {
			if !h.allDay {
				h.start, h.end = h.start.In(zone), h.end.In(zone)
			}
			out = append(out, h)
		}
	}
	which := func(t time.Time, allDay bool) string {
		if allDay {
			return t.Format(time.DateOnly)
		}
		return t.UTC().Format(time.RFC3339)
	}
	not := map[int64]bool{} // changed, or taken out
	for _, c := range cal.Comps {
		if c.Name != "VEVENT" {
			continue
		}
		if id := c.Prop("RECURRENCE-ID"); id != nil {
			h, ok := timed(c, zone)
			if at := timesOf(id, zone.String()); ok && len(at) == 1 {
				not[at[0].Unix()] = true
				h.only = which(at[0], isDate(id))
				add(h)
			}
			continue
		}
		for i := range c.Props {
			if c.Props[i].Name == "EXDATE" {
				for _, t := range timesOf(&c.Props[i], zone.String()) {
					not[t.Unix()] = true
				}
			}
		}
	}
	main := mainEvent(cal)
	if main == nil {
		return out
	}
	h, ok := timed(main, zone)
	if !ok {
		return out
	}
	h.rule = main.Value("RRULE")
	starts := []time.Time{h.start}
	if h.rule != "" {
		starts = ical.Repeats(h.start, h.rule, from.Add(h.start.Sub(h.end)-24*time.Hour), to.Add(24*time.Hour))
	}
	repeats := h.rule != ""
	for i := range main.Props {
		if main.Props[i].Name == "RDATE" {
			repeats = true
			starts = append(starts, timesOf(&main.Props[i], zone.String())...)
		}
	}
	slices.SortFunc(starts, time.Time.Compare)
	long, days := h.end.Sub(h.start), int(h.end.Sub(h.start).Hours()/24)
	for _, t := range slices.CompactFunc(starts, time.Time.Equal) {
		if not[t.Unix()] {
			continue
		}
		o := h
		o.start, o.end = t, t.Add(long)
		if h.allDay {
			o.end = t.AddDate(0, 0, days)
		}
		if repeats {
			o.only = which(t, h.allDay)
		}
		add(o)
	}
	return out
}

type toldEvent struct {
	Event     string `json:"event"`
	Only      string `json:"only,omitempty"` // which one, if it repeats
	Title     string `json:"title"`
	Calendar  string `json:"calendar"`
	Start     string `json:"start"`
	End       string `json:"end"`
	Place     string `json:"place,omitempty"`
	Notes     string `json:"notes,omitempty"`
	Repeats   string `json:"repeats,omitempty"` // as iCalendar's RRULE
	Cancelled bool   `json:"cancelled,omitempty"`

	from time.Time
}

func (s *Server) tellEvents(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text, From, To string
		Calendar       int64
		Limit, Offset  int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	zone := s.clockOf(r)
	now := time.Now().In(zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	from, to := today, time.Time{}
	var err error
	if a.From != "" {
		from, err = time.ParseInLocation(time.DateOnly, a.From, zone)
	}
	if a.To != "" && err == nil {
		to, err = time.ParseInLocation(time.DateOnly, a.To, zone)
		to = to.AddDate(0, 0, 1)
	}
	if err != nil {
		return nil, module.Refused("write days like 2024-01-31")
	}
	words := strings.Fields(strings.ToLower(a.Text))
	once := len(words) > 0 && a.From == "" && a.To == ""
	switch {
	case a.To == "":
		to = from.AddDate(0, 0, 31)
	case !to.After(from) || to.After(from.AddDate(1, 0, 1)):
		return nil, module.Refused("give from and to, at most a year apart")
	}
	cals, err := s.calendars(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	if a.Calendar != 0 {
		cals = slices.DeleteFunc(cals, func(c calendar) bool { return c.ID != a.Calendar })
		if len(cals) == 0 {
			return nil, calRefused(errCalNotFound)
		}
	}
	list := []toldEvent{}
	for _, c := range cals {
		since, until := &from, &to
		if once {
			since, until = nil, nil
		}
		objs, err := s.calObjects(r.Context(), &c, since, until, true)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if o.Component != "VEVENT" || once && !mayHold(o.Data, words) {
				continue
			}
			cal, err := ical.Parse(o.Data)
			if err != nil {
				continue
			}
			var times []happens
			if once {
				times = nextOrLast(cal, zone, now, words)
			} else {
				times = timesBetween(cal, zone, from, to)
			}
			for _, h := range times {
				if !h.has(words) {
					continue
				}
				t := toldEvent{Event: fmt.Sprintf("%d/%s", c.ID, o.Name), Only: h.only, Title: h.text("SUMMARY"), Calendar: c.Name, Place: h.text("LOCATION"),
					Notes: shortText(h.text("DESCRIPTION"), 500), Repeats: h.rule, Cancelled: strings.EqualFold(h.ev.Value("STATUS"), "CANCELLED"), from: h.start}
				t.Start, t.End = h.at(eventTime)
				list = append(list, t)
			}
		}
	}
	slices.SortStableFunc(list, func(a, b toldEvent) int {
		if once { // what comes next first, then what was last
			if past := b.from.Before(today); past != a.from.Before(today) {
				return map[bool]int{true: -1, false: 1}[past]
			} else if past {
				return b.from.Compare(a.from)
			}
		}
		return cmp.Or(a.from.Compare(b.from), strings.Compare(a.Title, b.Title))
	})
	limit := module.HowMany(a.Limit)
	out := module.Told("events", list[min(max(a.Offset, 0), len(list)):], limit)
	out["zone"] = zone.String()
	return out, nil
}

// mayHold is a quick look at an event's text, before it is taken apart. Long
// lines are broken in it, and signs escaped: then it can't say no.
func mayHold(data string, words []string) bool {
	low := strings.ToLower(data)
	return strings.Contains(low, "\n ") || strings.Contains(low, "\n\t") || strings.Contains(low, `\`) ||
		!slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(low, w) })
}

func (h happens) has(words []string) bool {
	if len(words) == 0 {
		return true
	}
	all := strings.ToLower(h.text("SUMMARY") + "\n" + h.text("LOCATION") + "\n" + h.text("DESCRIPTION"))
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(all, w) })
}

// nextOrLast is the next time an event with these words happens, or the last.
func nextOrLast(cal *ical.Comp, zone *time.Location, now time.Time, words []string) []happens {
	with := func(from, to time.Time) []happens {
		l := slices.DeleteFunc(timesBetween(cal, zone, from, to), func(h happens) bool { return !h.has(words) })
		slices.SortStableFunc(l, func(a, b happens) int { return a.start.Compare(b.start) })
		return l
	}
	if l := with(now, now.AddDate(5, 0, 0)); len(l) > 0 {
		return l[:1]
	}
	for _, years := range []int{1, 10, 200} { // the near ones first: a daily one has many
		if l := with(now.AddDate(-years, 0, 0), now); len(l) > 0 {
			return l[len(l)-1:]
		}
	}
	return with(now, now.AddDate(200, 0, 0))
}

// ---- adding ----

// clockTime reads a time as agents write it, on this clock.
func clockTime(t string, zone *time.Location) (at time.Time, allDay bool, err error) {
	t = strings.Replace(strings.TrimSpace(t), " ", "T", 1)
	if at, err = time.ParseInLocation(time.DateOnly, t, zone); err == nil {
		return at, true, nil
	}
	for _, l := range []string{eventTime, "2006-01-02T15:04:05", time.RFC3339} {
		if at, err = time.ParseInLocation(l, t, zone); err == nil {
			return at.In(zone), false, nil
		}
	}
	return at, false, module.Refused("write times like 2027-03-05T10:00, or 2027-03-05 for a whole day")
}

// span fills in the times of an event. Without an end it is as long as long.
func (in *eventInput) span(start, end string, zone *time.Location, long time.Duration) error {
	from, allDay, err := clockTime(start, zone)
	if err != nil {
		return err
	}
	to, days := from.Add(long), allDay
	if allDay {
		to = from.AddDate(0, 0, int(long.Hours()/24))
	}
	if end != "" {
		if to, days, err = clockTime(end, zone); err != nil {
			return err
		}
	}
	if days != allDay {
		return module.Refused("write the start and the end the same way: both days, or both times")
	}
	layout := eventTime
	if allDay {
		layout = time.DateOnly
	}
	in.AllDay, in.TZ, in.Start, in.End = allDay, zone.String(), from.Format(layout), to.Format(layout)
	return nil
}

func (s *Server) agentAddsEvents(r *http.Request, args json.RawMessage) (any, error) {
	type event struct {
		Calendar                                       int64
		Title, Start, End, Place, Notes, Repeat, Until string
		Every                                          int
		Reminders                                      *[]int
	}
	var a struct {
		Zone   string
		Events []event
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Events) == 0 || len(a.Events) > mostAdded {
		return nil, module.Refused("add 1 to 100 events at a time")
	}
	zone := s.clockOf(r)
	if a.Zone != "" {
		if zone = ical.Location(a.Zone); zone == time.UTC && a.Zone != "UTC" {
			return nil, module.Refused("unknown time zone")
		}
	}
	cals, err := s.calendars(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	add := func(e event) (string, string, error) {
		i := slices.IndexFunc(cals, func(c calendar) bool {
			return c.ID == e.Calendar || e.Calendar == 0 && c.writable()
		})
		if i < 0 {
			return "", "", calRefused(errCalNotFound)
		}
		in := eventInput{Summary: e.Title, Location: e.Place, Description: e.Notes, Repeat: e.Repeat, Interval: e.Every, Until: e.Until, Reminders: e.Reminders}
		long := time.Hour
		if _, days, _ := clockTime(e.Start, zone); days {
			long = 0
		}
		if err := in.span(e.Start, e.End, zone, long); err != nil {
			return "", "", err
		}
		data, name, err := buildEvent(nil, in, time.Now())
		if err != nil {
			return "", "", module.Refused(err.Error())
		}
		_, _, err = s.calPut(r.Context(), &cals[i], name, data, calPutOpts{ifNoneMatch: true})
		return fmt.Sprintf("%d/%s", cals[i].ID, name), cals[i].Name, calRefused(err)
	}
	type told struct {
		Title    string `json:"title"`
		Event    string `json:"event,omitempty"`
		Calendar string `json:"calendar,omitempty"`
		Why      string `json:"notAdded,omitempty"`
	}
	out, n := []told{}, 0
	for _, e := range a.Events {
		t := told{Title: e.Title}
		t.Event, t.Calendar, err = add(e)
		var no module.Refused
		switch {
		case errors.As(err, &no):
			t = told{Title: e.Title, Why: string(no)}
		case err != nil:
			return nil, err
		default:
			n++
		}
		out = append(out, t)
	}
	if n == 0 {
		return nil, module.Refused(out[0].Why)
	}
	return map[string]any{"added": n, "events": out}, nil
}

// ---- changing, once the person says yes ----

// theEvent finds what an agent calls "3/5f0c.ics", and the one meant of those
// it repeats.
func (s *Server) theEvent(r *http.Request, event, only string) (*calendar, *calObject, happens, error) {
	no := func(err error) (*calendar, *calObject, happens, error) { return nil, nil, happens{}, calRefused(err) }
	id, name, _ := strings.Cut(event, "/")
	n, _ := strconv.ParseInt(id, 10, 64)
	c, err := s.calendar(r.Context(), userFrom(r), n)
	if err != nil {
		return no(err)
	}
	if !c.writable() {
		return no(errCalReadOnly)
	}
	o, err := s.calObject(r.Context(), c, name)
	if err != nil {
		return no(err)
	}
	cal, err := ical.Parse(o.Data)
	if err != nil {
		return no(module.Refused("the event as saved can't be read"))
	}
	zone := s.clockOf(r)
	if only == "" {
		if ev := mainEvent(cal); ev != nil {
			if h, ok := timed(ev, zone); ok {
				h.rule = ev.Value("RRULE") + ev.Value("RDATE")
				if !h.allDay {
					h.start, h.end = h.start.In(zone), h.end.In(zone)
				}
				return c, o, h, nil
			}
		}
		return no(module.Refused("only events can be changed here"))
	}
	at, _, err := clockTime(only, zone)
	if err != nil {
		return no(err)
	}
	// It may have been moved to another day: then it is among the changed ones.
	for _, h := range timesBetween(cal, zone, at.AddDate(-2, 0, 0), at.AddDate(2, 0, 0)) {
		if h.only == only {
			return c, o, h, nil
		}
	}
	return no(errCalNotFound)
}

func (h happens) says() map[string]string {
	start, end := h.at(shownTime)
	return map[string]string{"title": h.text("SUMMARY"), "start": start, "end": end, "place": h.text("LOCATION"), "notes": h.text("DESCRIPTION"), "event": h.text("SUMMARY") + ", " + start}
}

func (s *Server) suggestEvents(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Events     []struct {
			Event, Only, Start, End, Why string
			Title, Place, Notes          *string
			Remove                       bool
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	not, items, zone := []module.NotSuggested{}, []module.Suggested{}, s.clockOf(r)
	for _, e := range a.Events {
		key := e.Event
		if e.Only != "" {
			key += onlyThis + e.Only
		}
		no := func(why string) { not = append(not, module.NotSuggested{Key: key, Why: why}) }
		c, _, h, err := s.theEvent(r, e.Event, e.Only)
		var refused module.Refused
		if errors.As(err, &refused) {
			no(string(refused))
			continue
		}
		if err != nil {
			return nil, err
		}
		is := h.says()
		it := module.Suggested{Key: key, Name: h.text("SUMMARY"), By: c.Name + ", " + is["start"], Why: e.Why}
		change := func(field, to string) {
			if to = strings.TrimSpace(to); to != is[field] {
				it.Changes = append(it.Changes, module.Change{Field: field, From: is[field], To: to})
			}
		}
		if e.Remove {
			change("event", "")
		} else {
			if e.Title != nil && strings.TrimSpace(*e.Title) == "" {
				no("give the event a title")
				continue
			}
			if e.Start != "" || e.End != "" {
				if h.rule != "" && e.Only == "" {
					no("say with only which time is meant: when all of them are, the person changes in Browsy")
					continue
				}
				var in eventInput
				start, long := e.Start, h.end.Sub(h.start)
				if start == "" {
					start = is["start"]
				} else if _, days, err := clockTime(start, zone); err == nil && days != h.allDay && e.End == "" {
					long = map[bool]time.Duration{true: 24 * time.Hour, false: time.Hour}[days]
				}
				if _, days, _ := clockTime(start, zone); days {
					long -= 24 * time.Hour // the last day
				}
				if err := in.span(start, e.End, zone, long); err != nil {
					no(err.Error())
					continue
				}
				change("start", strings.Replace(in.Start, "T", " ", 1))
				change("end", strings.Replace(in.End, "T", " ", 1))
				if in.End < in.Start {
					no("the event ends before it starts")
					continue
				}
			}
			for field, to := range map[string]*string{"title": e.Title, "place": e.Place, "notes": e.Notes} {
				if to != nil {
					change(field, *to)
				}
			}
		}
		if len(it.Changes) == 0 {
			no("it says that already")
			continue
		}
		order := []string{"title", "start", "end", "place", "notes"}
		slices.SortFunc(it.Changes, func(a, b module.Change) int { return slices.Index(order, a.Field) - slices.Index(order, b.Field) })
		items = append(items, it)
	}
	n, more, err := moduleHost{s, calendarArea}.Suggest(r, suggestEvents, a.Title, a.Why, items)
	if err != nil {
		return nil, err
	}
	return map[string]any{"suggested": n, "leftOut": append(not, more...)}, nil
}

const onlyThis = " only " // in a suggestion's key, before which one it is

func whichEvent(key string) (event, only string) {
	if i := strings.LastIndex(key, onlyThis); i >= 0 {
		return key[:i], key[i+len(onlyThis):]
	}
	return key, ""
}

// eventWas is how an event was before a suggestion, and what it became.
type eventWas struct {
	Data string `json:"data"`
	ETag string `json:"etag"` // "" if it was taken out
}

func (s *Server) takeEvent(r *http.Request, x module.Suggested) (string, error) {
	event, only := whichEvent(x.Key)
	c, o, h, err := s.theEvent(r, event, only)
	if err != nil {
		return "", err
	}
	is, to := h.says(), map[string]string{}
	for _, ch := range x.Changes {
		if is[ch.Field] != ch.From {
			return "", module.Refused("it was changed meanwhile, and says something else now")
		}
		to[ch.Field] = ch.To
	}
	was := eventWas{Data: o.Data}
	now, zone := time.Now(), s.clockOf(r)
	_, remove := to["event"]
	switch {
	case remove && only == "":
		err = s.calDeleteObject(r.Context(), c, o.Name, o.ETag)
	default:
		var data string
		if remove {
			data, err = withoutOccurrence(o.Data, only, zone.String(), now)
		} else {
			data, err = changedEvent(o, h, only, to, now, zone)
		}
		if err != nil {
			return "", module.Refused(err.Error())
		}
		was.ETag, _, err = s.calPut(r.Context(), c, o.Name, data, calPutOpts{ifMatch: o.ETag})
	}
	if err != nil {
		return "", calRefused(err)
	}
	b, err := json.Marshal(was)
	return string(b), err
}

// changedEvent is an event's text with some of it changed. Its times stay as
// its app wrote them unless they are what changes.
func changedEvent(o *calObject, h happens, only string, to map[string]string, now time.Time, zone *time.Location) (string, error) {
	is := h.says()
	for k, v := range to {
		is[k] = v
	}
	_, start := to["start"]
	_, end := to["end"]
	if start || end {
		if only == "" && h.rule != "" { // since it was suggested
			return "", errors.New("it was changed meanwhile, and says something else now")
		}
		in := eventInput{Name: o.Name, Summary: is["title"], Location: is["place"], Description: is["notes"], Only: only}
		if err := in.span(is["start"], is["end"], zone, 0); err != nil {
			return "", err
		}
		data, _, err := buildEvent(o, in, now)
		return data, err
	}
	cal, err := ical.Parse(o.Data)
	if err != nil {
		return "", err
	}
	ev := mainEvent(cal)
	if only != "" {
		if ev, err = occurrence(cal, ev, only, zone.String()); err != nil {
			return "", err
		}
		if h.ev.Prop("RECURRENCE-ID") == nil { // made just now: it is when this one is
			for name, at := range map[string]time.Time{"DTSTART": h.start, "DTEND": h.end} {
				ev.Set(likeStart(name, mainEvent(cal).Prop("DTSTART"), at, zone.String()))
			}
			ev.Remove("DURATION")
		}
	}
	seq, _ := strconv.Atoi(ev.Value("SEQUENCE"))
	stamp := now.UTC().Format("20060102T150405Z")
	for name, v := range map[string]string{"SEQUENCE": strconv.Itoa(seq + 1), "DTSTAMP": stamp, "LAST-MODIFIED": stamp} {
		ev.Set(ical.Prop{Name: name, Value: v})
	}
	for field, name := range map[string]string{"title": "SUMMARY", "place": "LOCATION", "notes": "DESCRIPTION"} {
		if v, ok := to[field]; ok {
			ev.Set(ical.Prop{Name: name, Value: ical.EscapeText(v)})
		}
	}
	return ical.Encode(cal), nil
}

func (s *Server) undoEvent(r *http.Request, x module.Suggested, had string) error {
	var was eventWas
	if err := json.Unmarshal([]byte(had), &was); err != nil {
		return err
	}
	event, _ := whichEvent(x.Key)
	id, name, _ := strings.Cut(event, "/")
	n, _ := strconv.ParseInt(id, 10, 64)
	c, err := s.calendar(r.Context(), userFrom(r), n)
	if err != nil {
		return calRefused(err)
	}
	_, _, err = s.calPut(r.Context(), c, name, was.Data, calPutOpts{ifMatch: was.ETag, ifNoneMatch: was.ETag == ""})
	if errors.Is(err, errCalChanged) || errors.Is(err, errCalExists) {
		return module.Refused("it was changed meanwhile, and says something else now")
	}
	return calRefused(err)
}
