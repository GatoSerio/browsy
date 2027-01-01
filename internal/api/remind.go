package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/ical"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/push"
)

// Reminders of the calendar on someone's devices, also with Browsy closed:
// of events and tasks as their alarms say, and of birthdays in the morning.
// A device asks for them (push.go), and says what clock it is on.
//
// What is to ring in the next hour is worked out once, and again when a
// calendar changes, so that it costs next to nothing.

const (
	remindEvery = 20 * time.Second
	remindAhead = time.Hour        // worked out at a time
	remindLate  = 30 * time.Minute // Browsy was off: later than this nobody is told
	birthdayAt  = 9                // o'clock
)

type ring struct {
	at       time.Time
	from     time.Time // when the event starts; zero if it doesn't matter
	key      string
	calendar int64
	title    string
	body     func(now time.Time, lang string) string
	path     string
}

type remindPlan struct {
	state string // of the calendars it is made from
	until time.Time
	rings []ring
}

type remindDevice struct {
	push.Device
	user   int64
	zone   string
	lang   string
	hidden []int64
}

func (s *Server) runRemind(ctx context.Context) {
	t := time.NewTicker(remindEvery)
	defer t.Stop()
	s.planned = map[string]*remindPlan{}
	for {
		if err := s.remind(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Warn("calendar reminders", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// remind sends the reminders whose time has come.
func (s *Server) remind(ctx context.Context, now time.Time) error {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.endpoint, d.p256dh, d.auth, d.user_id, d.zone, d.lang, d.hidden FROM push_devices d
		JOIN sessions s ON s.token_hash = d.session JOIN users u ON u.id = d.user_id
		WHERE d.remind AND s.expires_at > ? AND `+auth.Active("u")+` ORDER BY d.user_id, d.zone`, now.UTC())
	if err != nil {
		return err
	}
	var devices []remindDevice
	for rows.Next() {
		var d remindDevice
		var hidden string
		if err = rows.Scan(&d.Endpoint, &d.P256dh, &d.Auth, &d.user, &d.zone, &d.lang, &hidden); err != nil {
			break
		}
		json.Unmarshal([]byte(hidden), &d.hidden)
		devices = append(devices, d)
	}
	rows.Close()
	if err = cmp.Or(err, rows.Err()); err != nil {
		return err
	}
	used := map[string]bool{}
	var bad error
	for _, d := range devices {
		who := fmt.Sprint(d.user, " ", d.zone)
		if !used[who] {
			used[who] = true
			if err := s.plan(ctx, who, d.user, ical.Location(d.zone), now); err != nil {
				bad = err
				delete(s.planned, who)
			}
		}
		p := s.planned[who]
		if p == nil {
			continue
		}
		for _, g := range p.rings {
			if g.at.After(now) || !g.at.After(now.Add(-remindLate)) || slices.Contains(d.hidden, g.calendar) ||
				!g.from.IsZero() && g.from.Before(now.Add(-10*time.Minute)) { // it began a while ago
				continue
			}
			if err := s.ring(ctx, d, g, now); err != nil {
				bad = err
			}
		}
	}
	for who := range s.planned {
		if !used[who] {
			delete(s.planned, who)
		}
	}
	return bad
}

// ring tells a device of something, once.
func (s *Server) ring(ctx context.Context, d remindDevice, g ring, now time.Time) error {
	sum := sha256.Sum256([]byte(d.Endpoint + "\n" + g.key))
	// Noted first: told at most once, also if sending fails.
	res, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO reminded(what, at) VALUES (?, ?)`, hex.EncodeToString(sum[:16]), now.Unix())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM reminded WHERE at < ?`, now.Add(-48*time.Hour).Unix()); err != nil {
		return err
	}
	k, err := s.pushKey(ctx)
	if err != nil {
		return err
	}
	text, _ := json.Marshal(module.Notice{Title: shortText(g.title, 200), Body: shortText(g.body(now.In(ical.Location(d.zone)), d.lang), 300), Path: g.path, Tag: "calendar " + hex.EncodeToString(sum[:8])})
	switch err := push.Send(ctx, k, d.Device, text); {
	case errors.Is(err, push.ErrGone):
		_, err = s.DB.ExecContext(ctx, `DELETE FROM push_devices WHERE endpoint = ?`, d.Endpoint)
		return err
	case err != nil:
		slog.Warn("push: reminder not sent", "err", err)
	}
	return nil
}

// plan works out what is to ring for a person, if that isn't known already.
func (s *Server) plan(ctx context.Context, who string, user int64, zone *time.Location, now time.Time) error {
	var u auth.User
	dest, done := auth.UserDest(&u)
	if err := s.DB.QueryRowContext(ctx, `SELECT `+auth.UserCols+` FROM users u WHERE u.id = ?`, user).Scan(dest...); err != nil {
		return err
	}
	done()
	cals, err := s.calendars(ctx, &u)
	if err != nil {
		return err
	}
	books, err := s.shelved(ctx, bookShelf, &u)
	if err != nil {
		return err
	}
	var state strings.Builder
	for _, c := range append(slices.Clone(cals), books...) {
		fmt.Fprintf(&state, "%s%d-%d ", c.on.log, c.ID, c.Sync)
	}
	if p := s.planned[who]; p != nil && p.state == state.String() && now.Before(p.until) && !now.Before(p.until.Add(-2*remindAhead)) {
		return nil
	}
	p := &remindPlan{state: state.String(), until: now.Add(remindAhead)}
	from, to := now.Add(-remindLate), p.until.Add(time.Minute)
	for i := range cals {
		// Only what has an alarm, and may be near enough for it.
		rows, err := s.DB.QueryContext(ctx, `SELECT component, data FROM calendar_objects WHERE calendar_id = ? AND instr(data, 'BEGIN:VALARM') > 0
			AND (component = 'VTODO' OR (range_start IS NULL OR range_start < ?) AND (range_end IS NULL OR range_end > ?))`,
			cals[i].ID, to.Add((reminderBefore+24*60)*time.Minute).Unix(), from.Add(-2*reminderAfter*time.Minute).Unix())
		if err != nil {
			return err
		}
		for rows.Next() {
			var kind, data string
			if err := rows.Scan(&kind, &data); err != nil {
				rows.Close()
				return err
			}
			if cal, err := ical.Parse(data); err == nil {
				p.rings = append(p.rings, ringsOf(cal, kind, cals[i].ID, zone, from, to)...)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}
	people, _, err := s.contactsIn(ctx, books)
	if err != nil {
		return err
	}
	said := map[string]bool{}
	for _, c := range people {
		if c.Info.Birthday == "" {
			continue
		}
		for _, year := range slices.Compact([]int{from.In(zone).Year(), to.In(zone).Year()}) {
			day, age, ok := bornOn(c.Info.Birthday, year)
			at := time.Date(day.Year(), day.Month(), day.Day(), birthdayAt, 0, 0, 0, zone)
			key := "born " + strings.Join(nameWords(c.Info.Name), " ") + day.Format(time.DateOnly) // once, if in two address books
			if !ok || at.Before(from) || at.After(to) || said[key] {
				continue
			}
			said[key] = true
			p.rings = append(p.rings, ring{at: at, key: key, title: c.Info.Name, path: fmt.Sprintf("/contacts?c=%d", c.ID), calendar: birthdaysID,
				body: func(_ time.Time, lang string) string { return sayBirthday(lang, age) }})
		}
	}
	s.planned[who] = p
	return nil
}

// birthdaysID is the calendar of birthdays, which the web app makes from the
// contacts.
const birthdaysID = -2

// ringsOf are the alarms of an event or a task that ring between two moments.
func ringsOf(cal *ical.Comp, kind string, calendar int64, zone *time.Location, from, to time.Time) (out []ring) {
	add := func(h happens, path string) {
		title := h.text("SUMMARY")
		if title == "" {
			title = "Browsy"
		}
		start, end := h.start, h.end
		if h.allDay {
			start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, zone)
			end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, zone)
		}
		for _, a := range h.ev.Comps {
			at, after, ok := alarmAt(a, h, start, end)
			if !ok || at.Before(from) || at.After(to) {
				continue
			}
			place := h.text("LOCATION")
			g := ring{at: at, calendar: calendar, title: title, path: path, key: fmt.Sprintf("%d %s %d %d", calendar, h.text("UID"), start.Unix(), at.Unix()),
				body: func(now time.Time, lang string) string {
					return strings.Trim(sayWhen(lang, start.In(zone), h.allDay, now)+" · "+place, " ·")
				}}
			if !h.allDay && !after && kind == "VEVENT" {
				g.from = start
			}
			out = append(out, g)
		}
	}
	if kind == "VTODO" {
		td := mainTask(cal)
		if td == nil || isDone(td) {
			return nil
		}
		due, allDay, ok := dueOf(td, zone)
		if !ok {
			due = time.Time{}
		}
		add(happens{start: due, end: due, allDay: allDay && ok, ev: td}, "/tasks")
		return out
	}
	longest := time.Duration(0)
	for _, c := range cal.Comps {
		for _, a := range c.Comps {
			if d, err := ical.Duration(strings.TrimSpace(a.Value("TRIGGER"))); err == nil {
				longest = max(longest, -d)
			}
		}
	}
	if longest > (reminderBefore+24*60)*time.Minute { // one of these a year before isn't worth the work
		longest = (reminderBefore + 24*60) * time.Minute
	}
	for _, h := range timesBetween(cal, zone, from.Add(-2*reminderAfter*time.Minute), to.Add(longest+time.Minute)) {
		if strings.EqualFold(h.ev.Value("STATUS"), "CANCELLED") {
			continue
		}
		add(h, "/calendar?day="+h.start.Format(time.DateOnly))
	}
	return out
}

// alarmAt is when an alarm rings for one time of an event. after: it is meant
// to be after the start.
func alarmAt(a *ical.Comp, h happens, start, end time.Time) (at time.Time, after, ok bool) {
	t := a.Prop("TRIGGER")
	act := strings.ToUpper(a.Value("ACTION"))
	if a.Name != "VALARM" || t == nil || act != "DISPLAY" && act != "AUDIO" {
		return at, false, false
	}
	if strings.EqualFold(t.Param("VALUE"), "DATE-TIME") {
		if h.only != "" { // which one of them it is for isn't said
			return at, false, false
		}
		var err error
		if at, _, err = ical.Time(t); err != nil {
			return at, false, false
		}
		after = at.After(start)
	} else {
		d, err := ical.Duration(t.Value)
		if err != nil || start.IsZero() {
			return at, false, false
		}
		if strings.EqualFold(t.Param("RELATED"), "END") {
			start, after = end, true
		}
		after = after || d > 0
		if h.allDay { // by the clock: 9:00 stays 9:00 when it changes
			at = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, int(d/time.Second), 0, start.Location())
		} else {
			at = start.Add(d)
		}
	}
	if p := a.Prop("ACKNOWLEDGED"); p != nil { // seen on a phone
		if seen, _, err := ical.Time(p); err == nil && !seen.Before(at) {
			return at, after, false
		}
	}
	return at, after, true
}

// ---- in words ----

var (
	ptDays   = []string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}
	ptMonths = []string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
)

// sayWhen is when something is, for a notice.
func sayWhen(lang string, t time.Time, allDay bool, now time.Time) string {
	if t.Year() < 1900 {
		return ""
	}
	pt := strings.HasPrefix(lang, "pt")
	day := t.Format("Monday 2 January")
	if pt {
		day = fmt.Sprintf("%s, %d de %s", ptDays[t.Weekday()], t.Day(), ptMonths[t.Month()-1])
	}
	for i, w := range [][2]string{{"Today", "Hoje"}, {"Tomorrow", "Amanhã"}} {
		if now.AddDate(0, 0, i).Format(time.DateOnly) == t.Format(time.DateOnly) {
			if day = w[0]; pt {
				day = w[1]
			}
		}
	}
	if allDay {
		return day
	}
	return day + ", " + t.Format("15:04")
}

func sayBirthday(lang string, age int) string {
	pt := strings.HasPrefix(lang, "pt")
	switch {
	case pt && age == 1:
		return "Faz 1 ano hoje"
	case pt && age > 0:
		return fmt.Sprintf("Faz %d anos hoje", age)
	case pt:
		return "Faz anos hoje"
	case age > 0:
		return fmt.Sprintf("Turns %d today", age)
	}
	return "Birthday today"
}

// bornBetween are the birthdays of the contacts in some days, in order.
type born struct {
	contact
	day time.Time
	age int
}

func bornBetween(all []contact, from, to time.Time) (out []born) {
	for _, c := range all {
		for y := from.Year(); c.Info.Birthday != "" && y <= to.Year(); y++ {
			if day, age, ok := bornOn(c.Info.Birthday, y); ok && !day.Before(from) && !day.After(to) {
				out = append(out, born{c, day, age})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b born) int { return cmp.Or(a.day.Compare(b.day), cmp.Compare(a.Info.Name, b.Info.Name)) })
	return out
}

