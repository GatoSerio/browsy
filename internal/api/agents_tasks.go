package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/ical"
	"github.com/GatoSerio/browsy/internal/module"
)

// What AI agents may do with the person's tasks (tasks.go). They go with the
// calendar: who may see one may see the other. To an agent a task is its list
// and name, as an event is: "3/5f0c.ics".

const suggestTasks = "tasks"

func (s *Server) taskTools() []module.Tool {
	due := "2027-03-05, or 2027-03-05T10:00"
	return []module.Tool{
		{Name: "tasks", Title: "The tasks", Do: s.tellTasks, Finds: true, Lately: map[string]module.Schema{"todo": {}},
			About: "Lists the person's tasks that aren't done, what is due first at the top, and their lists. Lists may be shared with others: a shopping list, for example.",
			Args: module.Object(module.Page(module.Schema{
				"text": module.Text("Words in the title or notes."),
				"list": module.Number("Only this list, by its id."),
				"due":  module.Text("Only what is due this day or before: 2027-01-31."),
				"done": module.Schema{"type": "boolean", "description": "Those that are done instead, the last ones first."},
			}))},
		{Name: "add_tasks", Title: "Add tasks", Writes: true, Do: s.agentAddsTasks,
			About: "Adds tasks to a list, at once: things to do, or to buy, such as what a recipe needs. Add only what the person asked for, and look first whether it is there already. Tell them what you added and to what list.",
			Args: module.Object(module.Schema{
				"list":    module.Number("Its id. The person's first one unless you say."),
				"newList": module.Text("Make a list with this name for them, if the person wants one. One of theirs that has that name already is used."),
				"zone":    module.Text("The time zone of the times, such as Europe/Lisbon. The one calendar_overview tells, unless you say."),
				"tasks": module.List(module.Object(module.Schema{
					"title":     module.Text("What to do."),
					"notes":     module.Text("Anything else."),
					"due":       module.Text("When: " + due + "."),
					"priority":  module.OneOf("If it matters more or less than others.", "high", "medium", "low"),
					"reminders": module.List(module.Schema{"type": "integer"}, "Minutes before it is due to remind them at. A day starts at midnight: -540 is 9 in the morning."),
					"repeat":    module.OneOf("If it comes again once done.", "daily", "weekly", "monthly", "yearly"),
					"every":     module.Number("2 for every second day, week, month or year."),
				}, "title"), "At most 200."),
			}, "tasks")},
		{Name: "tick_tasks", Title: "Tick tasks", Writes: true, Do: s.agentTicksTasks,
			About: "Says that tasks are done, or that they aren't after all, at once. Only when the person tells you so. One that repeats goes on to its next time.",
			Args: module.Object(module.Schema{
				"tasks": module.List(module.Text("As calendar_tasks tells it."), "At most 200."),
				"done":  module.Schema{"type": "boolean", "description": "false: it isn't done after all. Done, unless you say."},
			}, "tasks")},
		{Name: "suggest_task_changes", Title: "Suggest changes to tasks", Do: s.suggestTaskChanges,
			About: "Suggests another title, day, priority or notes for tasks that are there, or to take them out. Nothing changes until the person says yes, and they can undo it.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"tasks": module.List(module.Object(module.Schema{
					"task":     module.Text("As calendar_tasks tells it."),
					"title":    module.Text("Its new title."),
					"due":      module.Text("When it is due now: " + due + ". Empty: no day."),
					"priority": module.OneOf("Its new priority.", "high", "medium", "low", "none"),
					"notes":    module.Text("Its new notes, all of them."),
					"remove":   module.Schema{"type": "boolean", "description": "Take it out."},
					"why":      module.Text("Only if this one has a reason of its own."),
				}, "task"), "At most 500.")}, "title", "why", "tasks")},
	}
}

func (s *Server) tellTasks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text, Due     string
		List          int64
		Done          bool
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	zone := s.clockOf(r)
	var until time.Time
	if a.Due != "" {
		day, err := time.ParseInLocation(time.DateOnly, a.Due, zone)
		if err != nil {
			return nil, module.Refused("write days like 2024-01-31")
		}
		until = day.AddDate(0, 0, 1)
	}
	lists, err := s.taskLists(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	type told struct {
		Task      string `json:"task"`
		List      string `json:"list"`
		Title     string `json:"title"`
		Notes     string `json:"notes,omitempty"`
		Due       string `json:"due,omitempty"`
		Late      bool   `json:"late,omitempty"`
		Priority  string `json:"priority,omitempty"`
		Repeats   string `json:"repeats,omitempty"`
		PartOf    string `json:"partOf,omitempty"`
		DoneOn    string `json:"doneOn,omitempty"`
		Reminders []int  `json:"reminders,omitempty"`
		at        time.Time
	}
	type list struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Owner  string `json:"sharedBy,omitempty"`
		Change bool   `json:"mayChange"`
		Todo   int    `json:"todo"`
	}
	out, of := []told{}, []list{}
	words, now := strings.Fields(foldText(a.Text)), time.Now()
	for i := range lists {
		c := &lists[i]
		l, err := s.tasksOf(r.Context(), c, zone)
		if err != nil {
			return nil, err
		}
		t := list{ID: c.ID, Name: c.Name, Change: c.writable()}
		if c.Access != "owner" {
			t.Owner = c.Owner
		}
		names := map[string]string{}
		for _, x := range l {
			names[x.UID] = x.Title
			if !x.Done {
				t.Todo++
			}
		}
		of = append(of, t)
		for _, x := range l {
			all := foldText(x.Title + "\n" + x.Notes)
			if a.List > 0 && a.List != c.ID || x.Done != a.Done || !until.IsZero() && (x.due.IsZero() || !x.due.Before(until)) ||
				slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(all, w) }) {
				continue
			}
			t := told{Task: fmt.Sprintf("%d/%s", c.ID, x.Name), List: c.Name, Title: x.Title, Notes: x.Notes, Due: x.Due, Priority: x.Priority, Repeats: x.Repeat, PartOf: names[x.Parent], Reminders: x.Reminders, at: x.due}
			if x.Repeat == "keep" {
				t.Repeats = "yes"
			}
			ends := x.due
			if len(x.Due) == len(time.DateOnly) {
				ends = ends.AddDate(0, 0, 1)
			}
			t.Late = !x.Done && !x.due.IsZero() && ends.Before(now)
			if x.Done {
				t.at = time.Unix(x.DoneAt, 0).In(zone)
				t.DoneOn = t.at.Format(time.DateOnly)
			}
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(x, y told) int {
		if a.Done {
			return y.at.Compare(x.at)
		}
		if x.at.IsZero() != y.at.IsZero() {
			return map[bool]int{true: 1, false: -1}[x.at.IsZero()]
		}
		return x.at.Compare(y.at)
	})
	res := module.Told("tasks", out[min(max(a.Offset, 0), len(out)):], module.HowMany(a.Limit))
	res["lists"], res["zone"], res["now"] = of, zone.String(), now.In(zone).Format(eventTime)
	return res, nil
}

func (s *Server) agentAddsTasks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		List          int64
		NewList, Zone string
		Tasks         []struct {
			Title, Notes, Due, Priority, Repeat string
			Every                               int
			Reminders                           *[]int
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Tasks) == 0 || len(a.Tasks) > module.MostTold {
		return nil, module.Refused("add 1 to 200 tasks at a time")
	}
	zone := s.clockOf(r)
	if a.Zone != "" {
		if zone = ical.Location(a.Zone); zone == time.UTC && a.Zone != "UTC" {
			return nil, module.Refused("unknown time zone")
		}
	}
	items := []taskInput{}
	for _, t := range a.Tasks {
		in := taskInput{Title: t.Title, Notes: t.Notes, Due: t.Due, TZ: zone.String(), Priority: t.Priority, Repeat: t.Repeat, Interval: t.Every, Reminders: t.Reminders}
		if _, _, err := buildTask(nil, in, time.Now()); err != nil { // before a list is made for them
			return nil, module.Refused(t.Title + ": " + err.Error())
		}
		items = append(items, in)
	}
	lists, err := s.taskLists(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.NewList)
	i := slices.IndexFunc(lists, func(c calendar) bool {
		if name != "" {
			return c.writable() && strings.EqualFold(c.Name, name)
		}
		return c.ID == a.List || a.List == 0 && c.writable()
	})
	var to *calendar
	switch {
	case i >= 0:
		to = &lists[i]
	case name == "":
		return nil, module.Refused("there is no such list")
	default:
		if to, err = s.calCreate(r.Context(), calendarShelf, userFrom(r), name, "", "", []string{"VTODO"}); err != nil {
			return nil, calRefused(err)
		}
		s.auditSet(r, to, "created", "agent")
	}
	names, err := s.addTasks(r.Context(), to, items)
	if err != nil {
		return nil, calRefused(err)
	}
	for i := range names {
		names[i] = fmt.Sprintf("%d/%s", to.ID, names[i])
	}
	return map[string]any{"added": len(names), "list": to.Name, "listId": to.ID, "tasks": names}, nil
}

// theTask finds what an agent calls "3/5f0c.ics", in a list the person may change.
func (s *Server) theTask(r *http.Request, key string) (*calendar, *calObject, task, error) {
	no := func(err error) (*calendar, *calObject, task, error) { return nil, nil, task{}, calRefused(err) }
	id, name, _ := strings.Cut(key, "/")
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
	if cal, err := ical.Parse(o.Data); err == nil {
		if t, ok := readTask(cal, s.clockOf(r)); ok {
			return c, o, t, nil
		}
	}
	return no(module.Refused("that isn't a task"))
}

func (s *Server) agentTicksTasks(r *http.Request, args json.RawMessage) (any, error) {
	a := struct {
		Tasks []string
		Done  bool
	}{Done: true}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Tasks) == 0 || len(a.Tasks) > module.MostTold {
		return nil, module.Refused("say which tasks, at most 200")
	}
	n, not := 0, []module.NotSuggested{}
	titles := []string{}
	for _, key := range a.Tasks {
		c, o, t, err := s.theTask(r, key)
		if err == nil {
			err = calRefused(s.tick(r.Context(), c, o.Name, a.Done, s.clockOf(r)))
		}
		var no module.Refused
		switch {
		case errors.As(err, &no):
			not = append(not, module.NotSuggested{Key: key, Why: string(no)})
		case err != nil:
			return nil, err
		default:
			n++
			titles = append(titles, t.Title)
		}
	}
	return map[string]any{"changed": n, "titles": titles, "leftOut": not}, nil
}

func (t task) says() map[string]string {
	return map[string]string{"title": t.Title, "due": strings.Replace(t.Due, "T", " ", 1), "priority": t.Priority, "notes": t.Notes, "task": t.Title}
}

const taskKey = "task " // before which one, in a suggestion's key: the page opens the tasks for it

func (s *Server) suggestTaskChanges(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Tasks      []struct {
			Task, Why                   string
			Title, Due, Priority, Notes *string
			Remove                      bool
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	not, items, zone := []module.NotSuggested{}, []module.Suggested{}, s.clockOf(r)
	for _, e := range a.Tasks {
		no := func(why string) { not = append(not, module.NotSuggested{Key: e.Task, Why: why}) }
		c, _, t, err := s.theTask(r, e.Task)
		var refused module.Refused
		if errors.As(err, &refused) {
			no(string(refused))
			continue
		}
		if err != nil {
			return nil, err
		}
		is := t.says()
		it := module.Suggested{Key: taskKey + e.Task, Name: t.Title, By: c.Name, Why: e.Why}
		change := func(field string, to *string) {
			if to == nil {
				return
			}
			if v := strings.TrimSpace(*to); v != is[field] {
				it.Changes = append(it.Changes, module.Change{Field: field, From: is[field], To: v})
			}
		}
		if e.Remove {
			change("task", new(string))
		} else {
			if e.Title != nil && strings.TrimSpace(*e.Title) == "" {
				no("give the task a title")
				continue
			}
			if e.Due != nil && strings.TrimSpace(*e.Due) != "" {
				at, allDay, err := clockTime(*e.Due, zone)
				if err != nil {
					no(err.Error())
					continue
				}
				due := at.Format(shownTime)
				if allDay {
					due = at.Format(time.DateOnly)
				}
				e.Due = &due
			}
			if e.Priority != nil && *e.Priority == "none" {
				e.Priority = new(string)
			}
			change("title", e.Title)
			change("due", e.Due)
			change("priority", e.Priority)
			change("notes", e.Notes)
		}
		if len(it.Changes) == 0 {
			no("it says that already")
			continue
		}
		items = append(items, it)
	}
	n, more, err := moduleHost{s, calendarArea}.Suggest(r, suggestTasks, a.Title, a.Why, items)
	if err != nil {
		return nil, err
	}
	return map[string]any{"suggested": n, "leftOut": append(not, more...)}, nil
}

func (s *Server) takeTask(r *http.Request, x module.Suggested) (string, error) {
	c, o, t, err := s.theTask(r, strings.TrimPrefix(x.Key, taskKey))
	if err != nil {
		return "", err
	}
	is := t.says()
	remove := false
	for _, ch := range x.Changes {
		if is[ch.Field] != ch.From {
			return "", module.Refused("it was changed meanwhile, and says something else now")
		}
		is[ch.Field] = ch.To
		remove = remove || ch.Field == "task"
	}
	was := eventWas{Data: o.Data}
	if remove {
		err = s.calDeleteObject(r.Context(), c, o.Name, o.ETag)
	} else {
		in := taskInput{Title: is["title"], Notes: is["notes"], Due: strings.Replace(is["due"], " ", "T", 1), TZ: s.clockOf(r).String(), Priority: is["priority"], Repeat: "keep"}
		data, _, err := buildTask(o, in, time.Now())
		if err != nil {
			return "", module.Refused(err.Error())
		}
		if was.ETag, _, err = s.calPut(r.Context(), c, o.Name, data, calPutOpts{ifMatch: o.ETag}); err != nil {
			return "", calRefused(err)
		}
	}
	if err != nil {
		return "", calRefused(err)
	}
	b, err := json.Marshal(was)
	return string(b), err
}

func (s *Server) undoTask(r *http.Request, x module.Suggested, had string) error {
	x.Key = strings.TrimPrefix(x.Key, taskKey)
	return s.undoEvent(r, x, had)
}
