// Package ical reads and writes iCalendar (RFC 5545) text: what calendar
// apps send and fetch. It keeps every property as written, so an event
// changed in one place keeps what other apps put in it (alarms, attendees,
// their own X- properties).
package ical

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata" // time zones even where the system has none
	"unicode/utf8"
)

// Limits on what one calendar object may hold, so a document can't make the
// server spend a lot of memory or time.
const (
	MaxDepth = 8     // VCALENDAR > VEVENT > VALARM is 3
	MaxComps = 5000  // components in one object (an event and its changed occurrences)
	MaxProps = 50000 // properties in one object
)

var (
	ErrSyntax = errors.New("ical: not valid iCalendar")
	ErrLimit  = errors.New("ical: too many components or properties")
)

// Param is one property parameter: TZID=Europe/Lisbon, VALUE=DATE.
type Param struct {
	Name   string
	Values []string
}

// Prop is one property line: name, parameters and value (still escaped as
// written: TEXT values have \n, \, and \; in them).
type Prop struct {
	Name   string
	Params []Param
	Value  string
}

// Param gives a parameter's first value, or "".
func (p *Prop) Param(name string) string {
	for _, q := range p.Params {
		if strings.EqualFold(q.Name, name) && len(q.Values) > 0 {
			return q.Values[0]
		}
	}
	return ""
}

// SetParam sets a parameter to one value, or removes it when value is "".
func (p *Prop) SetParam(name, value string) {
	out := p.Params[:0]
	for _, q := range p.Params {
		if !strings.EqualFold(q.Name, name) {
			out = append(out, q)
		}
	}
	p.Params = out
	if value != "" {
		p.Params = append(p.Params, Param{Name: strings.ToUpper(name), Values: []string{value}})
	}
}

// Comp is a component: VCALENDAR, VEVENT, VTODO, VALARM, VTIMEZONE…
type Comp struct {
	Name  string
	Props []Prop
	Comps []*Comp
}

// Prop gives the first property of that name, or nil.
func (c *Comp) Prop(name string) *Prop {
	for i := range c.Props {
		if strings.EqualFold(c.Props[i].Name, name) {
			return &c.Props[i]
		}
	}
	return nil
}

// Value gives the first property's value, or "".
func (c *Comp) Value(name string) string {
	if p := c.Prop(name); p != nil {
		return p.Value
	}
	return ""
}

// Set replaces every property of that name with p (added at the end when
// there was none). An empty value removes them.
func (c *Comp) Set(p Prop) {
	out := c.Props[:0]
	done := false
	for _, q := range c.Props {
		if strings.EqualFold(q.Name, p.Name) {
			if !done && p.Value != "" {
				out = append(out, p)
				done = true
			}
			continue
		}
		out = append(out, q)
	}
	c.Props = out
	if !done && p.Value != "" {
		c.Props = append(c.Props, p)
	}
}

// Remove drops every property of that name.
func (c *Comp) Remove(name string) { c.Set(Prop{Name: name}) }

// Parse reads one VCALENDAR.
func Parse(text string) (*Comp, error) {
	var stack []*Comp
	var root *Comp
	comps, props := 0, 0
	for line := range Lines(text) {
		if line == "" {
			continue
		}
		p, err := parseLine(line)
		if err != nil {
			return nil, err
		}
		switch strings.ToUpper(p.Name) {
		case "BEGIN":
			name := strings.ToUpper(strings.TrimSpace(p.Value))
			if name == "" || len(stack) >= MaxDepth || (root != nil && len(stack) == 0) {
				return nil, ErrSyntax
			}
			if comps++; comps > MaxComps {
				return nil, ErrLimit
			}
			c := &Comp{Name: name}
			if len(stack) == 0 {
				if name != "VCALENDAR" {
					return nil, ErrSyntax
				}
				root = c
			} else {
				top := stack[len(stack)-1]
				top.Comps = append(top.Comps, c)
			}
			stack = append(stack, c)
		case "END":
			if len(stack) == 0 || !strings.EqualFold(strings.TrimSpace(p.Value), stack[len(stack)-1].Name) {
				return nil, ErrSyntax
			}
			stack = stack[:len(stack)-1]
		default:
			if len(stack) == 0 {
				return nil, ErrSyntax
			}
			if props++; props > MaxProps {
				return nil, ErrLimit
			}
			top := stack[len(stack)-1]
			top.Props = append(top.Props, p)
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, ErrSyntax
	}
	return root, nil
}

// Lines unfolds the text: a line starting with a space or a tab
// goes on the one before it. Lines end with CRLF, or LF alone.
func Lines(text string) func(func(string) bool) {
	return func(yield func(string) bool) {
		var cur strings.Builder
		have := false
		for len(text) > 0 {
			i := strings.IndexByte(text, '\n')
			var raw string
			if i < 0 {
				raw, text = text, ""
			} else {
				raw, text = text[:i], text[i+1:]
			}
			raw = strings.TrimSuffix(raw, "\r")
			if raw != "" && (raw[0] == ' ' || raw[0] == '\t') {
				cur.WriteString(raw[1:])
				continue
			}
			if have && !yield(cur.String()) {
				return
			}
			cur.Reset()
			cur.WriteString(raw)
			have = true
		}
		if have {
			yield(cur.String())
		}
	}
}

func parseLine(line string) (Prop, error) { return ParseLine(line, "") }

// ParseLine splits "NAME;PARAM=a,"b";X=y:value". bare is what a parameter
// without a name is ("TEL;CELL:" of old vCards); "": not allowed.
func ParseLine(line, bare string) (Prop, error) {
	var p Prop
	i := strings.IndexAny(line, ";:")
	if i <= 0 {
		return p, ErrSyntax
	}
	p.Name = strings.ToUpper(line[:i])
	if !validName(p.Name) {
		return p, ErrSyntax
	}
	rest := line[i:]
	for len(rest) > 0 && rest[0] == ';' {
		rest = rest[1:]
		eq := strings.IndexByte(rest, '=')
		if end := strings.IndexAny(rest, ";:"); bare != "" && end > 0 && (eq < 0 || end < eq) {
			p.Params = append(p.Params, Param{Name: bare, Values: []string{rest[:end]}})
			rest = rest[end:]
			continue
		}
		if eq <= 0 {
			return p, ErrSyntax
		}
		param := Param{Name: strings.ToUpper(rest[:eq])}
		if !validName(param.Name) {
			return p, ErrSyntax
		}
		rest = rest[eq+1:]
		for {
			var v string
			if len(rest) > 0 && rest[0] == '"' {
				end := strings.IndexByte(rest[1:], '"')
				if end < 0 {
					return p, ErrSyntax
				}
				v, rest = rest[1:1+end], rest[2+end:]
			} else {
				end := strings.IndexAny(rest, ",;:")
				if end < 0 {
					return p, ErrSyntax
				}
				v, rest = rest[:end], rest[end:]
			}
			param.Values = append(param.Values, v)
			if len(rest) > 0 && rest[0] == ',' {
				rest = rest[1:]
				continue
			}
			break
		}
		p.Params = append(p.Params, param)
	}
	if len(rest) == 0 || rest[0] != ':' {
		return p, ErrSyntax
	}
	p.Value = rest[1:]
	return p, nil
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// Encode writes the component as iCalendar text: CRLF line ends, lines
// folded at 75 bytes without splitting a character.
func Encode(c *Comp) string {
	var b strings.Builder
	encode(&b, c)
	return b.String()
}

func encode(b *strings.Builder, c *Comp) {
	WriteLine(b, "BEGIN:"+c.Name)
	for _, p := range c.Props {
		WriteLine(b, PropLine(p))
	}
	for _, k := range c.Comps {
		encode(b, k)
	}
	WriteLine(b, "END:"+c.Name)
}

// PropLine is the property as one unfolded line.
func PropLine(p Prop) string {
	var b strings.Builder
	b.WriteString(p.Name)
	for _, q := range p.Params {
		b.WriteByte(';')
		b.WriteString(q.Name)
		b.WriteByte('=')
		for i, v := range q.Values {
			if i > 0 {
				b.WriteByte(',')
			}
			if strings.ContainsAny(v, `,;:"`) {
				b.WriteString(`"` + strings.ReplaceAll(v, `"`, "") + `"`)
			} else {
				b.WriteString(v)
			}
		}
	}
	b.WriteByte(':')
	b.WriteString(p.Value)
	return b.String()
}

// WriteLine adds a line, folded.
func WriteLine(b *strings.Builder, line string) {
	first := true
	for len(line) > 0 {
		max := 75
		if !first {
			max = 74 // after the space
		}
		n := len(line)
		if n > max {
			n = max
			for n > 0 && !utf8.RuneStart(line[n]) {
				n--
			}
		}
		if !first {
			b.WriteByte(' ')
		}
		b.WriteString(line[:n])
		b.WriteString("\r\n")
		line = line[n:]
		first = false
	}
	if first {
		b.WriteString("\r\n")
	}
}

// EscapeText escapes a TEXT value (SUMMARY, DESCRIPTION, LOCATION).
func EscapeText(s string) string {
	r := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)
	return r.Replace(s)
}

// UnescapeText undoes EscapeText.
func UnescapeText(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n', 'N':
				b.WriteByte('\n')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Time reads a DATE or DATE-TIME property. allDay: a DATE. A time with a
// TZID Browsy doesn't know, or with none ("floating"), is read as UTC:
// exact reads add a day's margin.
func Time(p *Prop) (t time.Time, allDay bool, err error) {
	v := strings.TrimSpace(p.Value)
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i] // RDATE lists: the first
	}
	if strings.EqualFold(p.Param("VALUE"), "DATE") || len(v) == 8 {
		t, err = time.Parse("20060102", v)
		return t, true, err
	}
	if strings.HasSuffix(v, "Z") {
		t, err = time.Parse("20060102T150405Z", v)
		return t, false, err
	}
	loc := time.UTC
	if tz := p.Param("TZID"); tz != "" {
		loc = Location(tz)
	}
	t, err = time.ParseInLocation("20060102T150405", v, loc)
	return t, false, err
}

var zones sync.Map // TZID → *time.Location (UTC when unknown)

// Location is the time zone a TZID names (as most apps write them, an IANA
// name such as Europe/Lisbon), or UTC when it isn't one.
func Location(tzid string) *time.Location {
	tzid = strings.TrimPrefix(strings.TrimSpace(tzid), "/")
	if tzid == "" || len(tzid) > 64 {
		return time.UTC
	}
	if l, ok := zones.Load(tzid); ok {
		return l.(*time.Location)
	}
	l, err := time.LoadLocation(tzid)
	if err != nil {
		l = time.UTC
	}
	if n := zonesKept.Add(1); n <= 1000 { // names sent by apps: don't keep without end
		zones.Store(tzid, l)
	}
	return l
}

var zonesKept atomic.Int64

// Duration reads an iCalendar duration: P1D, PT1H30M, -PT15M, P2W.
func Duration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	neg := false
	if strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	} else {
		s = strings.TrimPrefix(s, "+")
	}
	if !strings.HasPrefix(s, "P") {
		return 0, ErrSyntax
	}
	s = s[1:]
	var d time.Duration
	inTime := false
	num := 0
	digits := false
	units := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			if num > 1e7 {
				return 0, ErrSyntax
			}
			num = num*10 + int(r-'0')
			digits = true
			continue
		case r == 'T':
			inTime = true
			continue
		}
		if !digits {
			return 0, ErrSyntax
		}
		n := time.Duration(num)
		switch {
		case r == 'W' && !inTime:
			d += n * 7 * 24 * time.Hour
		case r == 'D' && !inTime:
			d += n * 24 * time.Hour
		case r == 'H' && inTime:
			d += n * time.Hour
		case r == 'M' && inTime:
			d += n * time.Minute
		case r == 'S' && inTime:
			d += n * time.Second
		default:
			return 0, ErrSyntax
		}
		num, digits = 0, false
		units++
	}
	if digits || units == 0 {
		return 0, ErrSyntax
	}
	if neg {
		d = -d
	}
	return d, nil
}

// Object is what a calendar object resource holds: one event or task (with
// its changed occurrences, all sharing one UID) and the time zones they use.
type Object struct {
	UID       string
	Component string // VEVENT or VTODO
	// Range is when it happens, a day wider on each side. End is nil when
	// it has no end (repeats forever, or a task without dates).
	Start, End *time.Time
}

// Inspect checks that cal is one calendar object resource (RFC 4791 4.1):
// one UID, one kind of component, among allowed.
func Inspect(cal *Comp, allowed []string) (Object, error) {
	var o Object
	first := true
	var lo, hi time.Time
	open := false
	for _, c := range cal.Comps {
		if c.Name == "VTIMEZONE" {
			continue
		}
		ok := false
		for _, a := range allowed {
			ok = ok || c.Name == a
		}
		if !ok {
			return o, fmt.Errorf("ical: %s is not kept in this calendar", c.Name)
		}
		uid := strings.TrimSpace(c.Value("UID"))
		if uid == "" {
			return o, errors.New("ical: an event without a UID")
		}
		if first {
			o.UID, o.Component = uid, c.Name
		} else if uid != o.UID || c.Name != o.Component {
			return o, errors.New("ical: more than one event in one object")
		}
		s, e, endless := span(c)
		switch {
		case s.IsZero():
			open = true // a task without dates: always in range
		default:
			if lo.IsZero() || s.Before(lo) {
				lo = s
			}
			if endless {
				open = true
			} else if e.After(hi) {
				hi = e
			}
		}
		first = false
	}
	if first {
		return o, errors.New("ical: no event or task in it")
	}
	if !lo.IsZero() {
		lo = lo.Add(-24 * time.Hour)
		o.Start = &lo
	}
	if !open && !hi.IsZero() {
		hi = hi.Add(24 * time.Hour)
		o.End = &hi
	}
	return o, nil
}

// span is when one component happens: its first start, last end, and
// whether it repeats with no end. Zero start: no dates.
func span(c *Comp) (start, end time.Time, endless bool) {
	sp := c.Prop("DTSTART")
	if sp == nil && c.Name == "VTODO" {
		sp = c.Prop("DUE")
	}
	if sp == nil {
		return time.Time{}, time.Time{}, false
	}
	s, allDay, err := Time(sp)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	e := s
	length := time.Duration(0)
	if p := c.Prop("DTEND"); p != nil {
		if t, _, err := Time(p); err == nil && t.After(s) {
			e = t
		}
	} else if p := c.Prop("DUE"); p != nil && c.Name == "VTODO" {
		if t, _, err := Time(p); err == nil && t.After(s) {
			e = t
		}
	} else if v := c.Value("DURATION"); v != "" {
		if d, err := Duration(v); err == nil && d > 0 {
			e = s.Add(d)
		}
	} else if allDay {
		e = s.Add(24 * time.Hour)
	}
	length = e.Sub(s)
	if rr := c.Value("RRULE"); rr != "" {
		until := ""
		count := false
		for _, part := range strings.Split(rr, ";") {
			k, v, _ := strings.Cut(part, "=")
			switch strings.ToUpper(k) {
			case "UNTIL":
				until = v
			case "COUNT":
				count = true
			}
		}
		if until == "" || count {
			return s, e, true // COUNT: worked out exactly would need the whole rule; treat as open
		}
		if t, _, err := Time(&Prop{Value: until}); err == nil && t.Add(length).After(e) {
			e = t.Add(length)
		}
	}
	for _, p := range c.Props {
		if p.Name != "RDATE" {
			continue
		}
		for _, v := range strings.Split(p.Value, ",") {
			q := p
			q.Value = strings.SplitN(v, "/", 2)[0]
			if t, _, err := Time(&q); err == nil {
				if t.Before(s) {
					s = t
				}
				if t.Add(length).After(e) {
					e = t.Add(length)
				}
			}
		}
	}
	return s, e, false
}
