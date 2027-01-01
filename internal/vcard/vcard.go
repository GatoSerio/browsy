// Package vcard reads and writes contacts (vCard 3.0 and 4.0; 2.1 is turned
// into 3.0). As with events (internal/ical), what other apps put in a contact
// stays as they wrote it, whatever is changed here.
package vcard

import (
	"encoding/base64"
	"errors"
	"io"
	"mime/quotedprintable"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/ical"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
)

var (
	ErrSyntax = errors.New("vcard: not a valid contact")
	ErrLimit  = errors.New("vcard: too much in one contact")
)

const maxProps = 5000

// Prop is a line of a contact. Group ties lines together: "item1.TEL" and
// "item1.X-ABLabel".
type Prop struct {
	Group string
	ical.Prop
}

type Card struct{ Props []Prop }

// Parse reads one contact.
func Parse(text string) (*Card, error) {
	if len(text) > 0 && strings.HasPrefix(text, "\ufeff") {
		text = text[len("\ufeff"):]
	}
	var c *Card
	done := false
	for line := range ical.Lines(text) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if done {
			return nil, ErrSyntax
		}
		p, err := parseLine(line)
		if err != nil {
			return nil, err
		}
		switch p.Name {
		case "BEGIN":
			if c != nil || !strings.EqualFold(strings.TrimSpace(p.Value), "VCARD") {
				return nil, ErrSyntax
			}
			c = &Card{}
		case "END":
			if c == nil || !strings.EqualFold(strings.TrimSpace(p.Value), "VCARD") {
				return nil, ErrSyntax
			}
			done = true
		default:
			if c == nil {
				return nil, ErrSyntax
			}
			if len(c.Props) >= maxProps {
				return nil, ErrLimit
			}
			c.Props = append(c.Props, p)
		}
	}
	if !done {
		return nil, ErrSyntax
	}
	return c, nil
}

func parseLine(line string) (Prop, error) {
	group := ""
	if dot := strings.IndexByte(line, '.'); dot > 0 && dot < strings.IndexAny(line+":", ";:") {
		group, line = line[:dot], line[dot+1:]
		for _, r := range group {
			if !(r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
				return Prop{}, ErrSyntax
			}
		}
	}
	p, err := ical.ParseLine(line, "TYPE")
	if err != nil {
		return Prop{}, ErrSyntax
	}
	return Prop{group, p}, nil
}

// ParseAll reads a file of contacts as other apps export them, and says how
// many couldn't be read. Old ones (2.1) come out as 3.0.
func ParseAll(text string) (cards []*Card, bad int) {
	if !utf8.ValidString(text) {
		if t, err := charmap.Windows1252.NewDecoder().String(text); err == nil {
			text = t
		}
	}
	var one []string
	depth, soft := 0, false
	for line := range strings.SplitSeq(strings.TrimPrefix(text, "\ufeff"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if soft { // quoted-printable goes on in the next line
			last := &one[len(one)-1]
			*last = strings.TrimSuffix(*last, "=") + line
			soft = strings.HasSuffix(line, "=")
			continue
		}
		switch strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(line), " ", "")) {
		case "BEGIN:VCARD":
			if depth++; depth == 1 {
				one = one[:0]
			}
		case "END:VCARD":
			if depth--; depth == 0 {
				c, err := Parse(strings.Join(append(one, "END:VCARD"), "\n"))
				if err != nil {
					bad++
				} else {
					c.upgrade()
					cards = append(cards, c)
				}
			}
			depth = max(depth, 0)
			if depth == 0 {
				continue
			}
		}
		if depth == 1 { // one inside another (AGENT) is left out
			one = append(one, line)
			head, _, _ := strings.Cut(strings.ToUpper(line), ":")
			soft = strings.HasSuffix(line, "=") && strings.Contains(head, "QUOTED-PRINTABLE")
		}
	}
	if depth > 0 {
		bad++
	}
	return cards, bad
}

// upgrade turns 2.1 into 3.0.
func (c *Card) upgrade() {
	if v := c.Version(); v == "3.0" || v == "4.0" {
		return
	}
	out := []Prop{{Prop: ical.Prop{Name: "VERSION", Value: "3.0"}}}
	for _, p := range c.Props {
		if p.Name == "VERSION" || p.Name == "AGENT" {
			continue
		}
		enc, charset := "", p.Param("CHARSET")
		var params []ical.Param
		for _, q := range p.Params {
			if q.Name == "CHARSET" || q.Name == "ENCODING" {
				if q.Name == "ENCODING" && len(q.Values) > 0 {
					enc = strings.ToUpper(q.Values[0])
				}
				continue
			}
			if q.Name == "TYPE" {
				q.Values = slices.DeleteFunc(slices.Clone(q.Values), func(v string) bool {
					switch v = strings.ToUpper(v); v {
					case "QUOTED-PRINTABLE", "BASE64", "8BIT", "7BIT":
						enc = v
						return true
					}
					return false
				})
				if len(q.Values) == 0 {
					continue
				}
			}
			params = append(params, q)
		}
		switch enc {
		case "QUOTED-PRINTABLE":
			if b, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(p.Value))); err == nil {
				p.Value = string(b)
				if charset != "" && !strings.EqualFold(charset, "UTF-8") {
					if e, err := htmlindex.Get(charset); err == nil {
						if t, err := e.NewDecoder().String(p.Value); err == nil {
							p.Value = t
						}
					}
				}
				p.Value = strings.ToValidUTF8(p.Value, "�")
				p.Value = strings.NewReplacer("\r\n", `\n`, "\n", `\n`, "\r", `\n`).Replace(p.Value)
			}
		case "BASE64", "B":
			p.Value = strings.ReplaceAll(p.Value, " ", "")
			params = append(params, ical.Param{Name: "ENCODING", Values: []string{"b"}})
		}
		if enc != "BASE64" && enc != "B" && p.Name != "N" && p.Name != "ADR" && p.Name != "ORG" && p.Name != "CATEGORIES" { // a comma was only a comma
			p.Value = commas(p.Value)
		}
		p.Params = params
		out = append(out, p)
	}
	c.Props = out
}

// commas escapes those that aren't.
func commas(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			b.WriteByte(s[i])
			i++
		} else if s[i] == ',' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Encode writes the contact as text.
func (c *Card) Encode() string {
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\r\n")
	for _, p := range c.Props {
		line := ical.PropLine(p.Prop)
		if p.Group != "" {
			line = p.Group + "." + line
		}
		ical.WriteLine(&b, line)
	}
	b.WriteString("END:VCARD\r\n")
	return b.String()
}

func New(uid string) *Card {
	return &Card{Props: []Prop{{Prop: ical.Prop{Name: "VERSION", Value: "3.0"}}, {Prop: ical.Prop{Name: "PRODID", Value: "-//Browsy//Contacts//EN"}}, {Prop: ical.Prop{Name: "UID", Value: uid}}}}
}

func (c *Card) at(name string) int {
	return slices.IndexFunc(c.Props, func(p Prop) bool { return p.Name == name })
}

func (c *Card) value(name string) string {
	if i := c.at(name); i >= 0 {
		return c.Props[i].Value
	}
	return ""
}

func (c *Card) text(name string) string {
	return strings.TrimSpace(ical.UnescapeText(c.value(name)))
}

func (c *Card) Version() string { return strings.TrimSpace(c.value("VERSION")) }
func (c *Card) UID() string     { return strings.TrimSpace(c.value("UID")) }

// SetUID gives the contact another name for apps to know it by.
func (c *Card) SetUID(uid string) { c.set("UID", uid) }

// Bare is a UID as group members name it, without "urn:uuid:".
func Bare(uid string) string {
	uid = strings.TrimSpace(uid)
	if len(uid) > 9 && strings.EqualFold(uid[:9], "urn:uuid:") {
		uid = uid[9:]
	}
	return strings.ToLower(uid)
}

// set gives the first property of a name this (escaped) value, and takes the
// others out; "" takes all out.
func (c *Card) set(name, value string) {
	i := c.at(name)
	if value == "" {
		c.Props = slices.DeleteFunc(c.Props, func(p Prop) bool { return p.Name == name })
		return
	}
	if i < 0 {
		c.Props = append(c.Props, Prop{Prop: ical.Prop{Name: name, Value: value}})
		return
	}
	if c.Props[i].Value == value {
		return
	}
	c.Props[i].Value = value
	n := -1
	c.Props = slices.DeleteFunc(c.Props, func(p Prop) bool { n++; return n > i && p.Name == name })
}

// split cuts a value at the separators that aren't escaped, and unescapes the parts.
func split(v string, sep byte) []string {
	var out []string
	from := 0
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '\\':
			i++
		case sep:
			out = append(out, strings.TrimSpace(ical.UnescapeText(v[from:i])))
			from = i + 1
		}
	}
	return append(out, strings.TrimSpace(ical.UnescapeText(v[from:])))
}

func join(parts []string) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = ical.EscapeText(p)
	}
	return strings.Join(out, ";")
}

// Value is a phone, address of e-mail or the web, and what it is: "mobile",
// "home", "work", "main", "fax", "pager", "other", words of one's own, or
// nothing.
type Value struct {
	N     int    `json:"n,omitempty"` // which one of the contact's, from 1; 0: a new one
	Type  string `json:"type"`
	Value string `json:"value"`
}

type Address struct {
	N       int    `json:"n,omitempty"`
	Type    string `json:"type"`
	Street  string `json:"street"`
	City    string `json:"city"`
	Region  string `json:"region"`
	Code    string `json:"code"`
	Country string `json:"country"`
}

func (a Address) parts() []string { return []string{a.Street, a.City, a.Region, a.Code, a.Country} }

// String is the address in one line.
func (a Address) String() string {
	return strings.Join(slices.DeleteFunc(a.parts(), func(s string) bool { return s == "" }), ", ")
}

// Info is what Browsy shows of a contact, and lets be changed.
type Info struct {
	Name      string    `json:"name"`
	Prefix    string    `json:"prefix,omitempty"`
	First     string    `json:"first,omitempty"`
	Middle    string    `json:"middle,omitempty"`
	Last      string    `json:"last,omitempty"`
	Suffix    string    `json:"suffix,omitempty"`
	Nick      string    `json:"nick,omitempty"`
	Org       string    `json:"org,omitempty"`
	Dept      string    `json:"dept,omitempty"`
	Title     string    `json:"title,omitempty"`
	Phones    []Value   `json:"phones,omitempty"`
	Emails    []Value   `json:"emails,omitempty"`
	Links     []Value   `json:"links,omitempty"`
	Addresses []Address `json:"addresses,omitempty"`
	Birthday  string    `json:"birthday,omitempty"` // 1985-04-12, or --04-12 without the year
	Note      string    `json:"note,omitempty"`
	Tags      []string  `json:"tags,omitempty"`
	Photo     bool      `json:"photo,omitempty"`
	IsGroup   bool      `json:"isGroup,omitempty"`
	Members   []string  `json:"members,omitempty"` // of a group: Bare UIDs
}

var types = map[string]string{"cell": "mobile", "iphone": "mobile", "mobile": "mobile", "fax": "fax", "pager": "pager", "main": "main", "work": "work", "home": "home", "other": "other"}

// typeOf is what a phone or address is, by its label or its types.
func (c *Card) typeOf(p Prop) string {
	if p.Group != "" {
		for _, q := range c.Props {
			if q.Name == "X-ABLABEL" && strings.EqualFold(q.Group, p.Group) {
				l := strings.TrimSpace(ical.UnescapeText(q.Value))
				if in, ok := strings.CutPrefix(l, "_$!<"); ok {
					l = strings.ToLower(strings.TrimSuffix(in, ">!$_"))
				}
				if l != "" {
					return l
				}
			}
		}
	}
	is := ""
	rank := []string{"", "other", "home", "work", "main", "mobile", "pager", "fax"}
	for _, q := range p.Params {
		if q.Name != "TYPE" {
			continue
		}
		for _, v := range q.Values {
			for w := range strings.SplitSeq(strings.ToLower(v), ",") {
				if t := types[strings.TrimSpace(w)]; slices.Index(rank, t) > slices.Index(rank, is) {
					is = t
				}
			}
		}
	}
	return is
}

// setType says what the i-th line is, in place of what it said.
func (c *Card) setType(i int, to string) {
	to = strings.TrimSpace(to)
	p := &c.Props[i]
	if c.typeOf(*p) == to {
		return
	}
	group := p.Group
	var params []ical.Param
	for _, q := range p.Params {
		if q.Name == "TYPE" {
			var keep []string
			for _, v := range q.Values {
				for w := range strings.SplitSeq(v, ",") {
					if types[strings.ToLower(strings.TrimSpace(w))] == "" {
						keep = append(keep, w)
					}
				}
			}
			if q.Values = keep; len(keep) == 0 {
				continue
			}
		}
		params = append(params, q)
	}
	p.Params = params
	known := map[string]string{"mobile": "CELL", "home": "HOME", "work": "WORK", "main": "MAIN", "fax": "FAX", "pager": "PAGER", "other": "OTHER"}[to]
	if known != "" {
		p.Params = append(p.Params, ical.Param{Name: "TYPE", Values: []string{known}})
	}
	if group != "" {
		c.Props = slices.DeleteFunc(c.Props, func(q Prop) bool { return q.Name == "X-ABLABEL" && strings.EqualFold(q.Group, group) })
	}
	if known == "" && to != "" {
		if group == "" { // and then nothing was taken out above: p is still the line
			group = c.freeGroup()
			p.Group = group
		}
		c.Props = append(c.Props, Prop{group, ical.Prop{Name: "X-ABLABEL", Value: ical.EscapeText(to)}})
	}
}

func (c *Card) freeGroup() string {
	used := map[string]bool{}
	for _, p := range c.Props {
		used[strings.ToLower(p.Group)] = true
	}
	for n := 1; ; n++ {
		if g := "item" + strconv.Itoa(n); !used[g] {
			return g
		}
	}
}

// drop takes lines out, with the labels tied to them.
func (c *Card) drop(gone func(i int, p Prop) bool) {
	groups := map[string]bool{}
	n := -1
	c.Props = slices.DeleteFunc(c.Props, func(p Prop) bool {
		n++
		if gone(n, p) {
			if p.Group != "" {
				groups[strings.ToLower(p.Group)] = true
			}
			return true
		}
		return false
	})
	for _, p := range c.Props {
		if !strings.HasPrefix(p.Name, "X-AB") {
			delete(groups, strings.ToLower(p.Group))
		}
	}
	c.Props = slices.DeleteFunc(c.Props, func(p Prop) bool { return groups[strings.ToLower(p.Group)] && p.Group != "" })
}

func plain(name, v string) string {
	v = strings.TrimSpace(ical.UnescapeText(v))
	if name == "TEL" && len(v) > 4 && strings.EqualFold(v[:4], "tel:") {
		v = v[4:]
	}
	if name == "EMAIL" && len(v) > 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	return v
}

func (c *Card) values(name string) (out []Value) {
	n := 0
	for _, p := range c.Props {
		if p.Name == name {
			n++
			if v := plain(name, p.Value); v != "" {
				out = append(out, Value{n, c.typeOf(p), v})
			}
		}
	}
	return out
}

func addressOf(p Prop) Address {
	f := append(split(p.Value, ';'), make([]string, 7)...)
	street := f[2]
	for _, more := range []string{f[1], f[0]} { // an extra line, a PO box
		if more != "" {
			street = strings.TrimPrefix(street+"\n"+more, "\n")
		}
	}
	return Address{Street: street, City: f[3], Region: f[4], Code: f[5], Country: f[6]}
}

// Info reads what Browsy shows.
func (c *Card) Info() (in Info) {
	in.Name = c.text("FN")
	n := append(split(c.value("N"), ';'), make([]string, 5)...)
	spaces := func(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, ",", " ")), " ") } // several names
	in.Last, in.First, in.Middle, in.Prefix, in.Suffix = spaces(n[0]), spaces(n[1]), spaces(n[2]), spaces(n[3]), spaces(n[4])
	org := append(split(c.value("ORG"), ';'), "", "")
	in.Org, in.Dept = org[0], org[1]
	in.Nick, in.Title, in.Note = c.text("NICKNAME"), c.text("TITLE"), c.text("NOTE")
	in.Phones, in.Emails, in.Links = c.values("TEL"), c.values("EMAIL"), c.values("URL")
	k := 0
	for _, p := range c.Props {
		switch p.Name {
		case "ADR":
			k++
			if a := addressOf(p); a.String() != "" {
				a.N, a.Type = k, c.typeOf(p)
				in.Addresses = append(in.Addresses, a)
			}
		case "CATEGORIES":
			for _, t := range split(p.Value, ',') {
				if t != "" && !slices.Contains(in.Tags, t) {
					in.Tags = append(in.Tags, t)
				}
			}
		case "MEMBER", "X-ADDRESSBOOKSERVER-MEMBER":
			in.Members = append(in.Members, Bare(p.Value))
		case "KIND", "X-ADDRESSBOOKSERVER-KIND":
			in.IsGroup = in.IsGroup || strings.EqualFold(strings.TrimSpace(p.Value), "group")
		case "PHOTO":
			in.Photo = in.Photo || len(p.Value) > 100 && !strings.HasPrefix(strings.ToLower(p.Value), "http")
		case "BDAY":
			if in.Birthday == "" {
				in.Birthday = birthday(p)
			}
		}
	}
	if in.Name == "" {
		in.Name = in.made()
	}
	return in
}

// made is the name to show, from the rest.
func (in Info) made() string {
	if s := strings.Join(strings.Fields(strings.Join([]string{in.Prefix, in.First, in.Middle, in.Last, in.Suffix}, " ")), " "); s != "" {
		return s
	}
	for _, s := range []string{in.Org, in.Nick} {
		if s != "" {
			return s
		}
	}
	for _, l := range [][]Value{in.Emails, in.Phones} {
		for _, v := range l {
			if v.Value != "" {
				return v.Value
			}
		}
	}
	return ""
}

func birthday(p Prop) string {
	v := strings.TrimSpace(p.Value)
	if strings.EqualFold(p.Param("VALUE"), "TEXT") {
		return ""
	}
	v, _, _ = strings.Cut(v, "T")
	if rest, ok := strings.CutPrefix(v, "--"); ok {
		if t, err := time.Parse("20060102", "2000"+strings.ReplaceAll(rest, "-", "")); err == nil {
			return t.Format("--01-02")
		}
		return ""
	}
	t, err := time.Parse("20060102", strings.ReplaceAll(v, "-", ""))
	if err != nil {
		return ""
	}
	if no := p.Param("X-APPLE-OMIT-YEAR"); no != "" && no == strconv.Itoa(t.Year()) {
		return t.Format("--01-02")
	}
	return t.Format(time.DateOnly)
}

// ValidBirthday tells of a day written as Info.Birthday is.
func ValidBirthday(s string) bool {
	rest, short := strings.CutPrefix(s, "--")
	if short {
		rest = "2000-" + rest
	}
	t, err := time.Parse(time.DateOnly, rest)
	return err == nil && t.Year() >= 1800 && t.Year() <= 2200
}

// Apply makes the contact say what in does: all of it, but for the picture,
// the group things, and what isn't in Info, which stay. Lines that say the
// same stay as they were written.
func (c *Card) Apply(in Info, now time.Time) error {
	is := c.Info()
	trim := func(s *string, most int) error {
		if *s = strings.TrimSpace(strings.ToValidUTF8(*s, "")); utf8.RuneCountInString(*s) > most {
			return errors.New("something in the contact is too long")
		}
		return nil
	}
	for _, s := range []*string{&in.Name, &in.Prefix, &in.First, &in.Middle, &in.Last, &in.Suffix, &in.Nick, &in.Org, &in.Dept, &in.Title} {
		if err := trim(s, 300); err != nil {
			return err
		}
	}
	if err := trim(&in.Note, 50000); err != nil {
		return err
	}
	tidy := func(l []Value) ([]Value, error) {
		out := []Value{}
		for _, v := range l {
			if err := errors.Join(trim(&v.Value, 2000), trim(&v.Type, 100)); err != nil {
				return nil, errors.New("something in the contact is too long")
			}
			if v.Value != "" {
				out = append(out, v)
			}
		}
		if len(out) > 100 {
			return nil, errors.New("something in the contact is too long")
		}
		return out, nil
	}
	var err error
	if in.Phones, err = tidy(in.Phones); err != nil {
		return err
	}
	if in.Emails, err = tidy(in.Emails); err != nil {
		return err
	}
	if in.Links, err = tidy(in.Links); err != nil {
		return err
	}
	if in.Birthday != "" && in.Birthday != is.Birthday && !ValidBirthday(in.Birthday) {
		return errors.New("the birthday isn't a date")
	}

	// The name. One given whole is split at its last word.
	parts := func(i Info) []string { return []string{i.Last, i.First, i.Middle, i.Prefix, i.Suffix} }
	if in.Name != "" && in.Name != is.Name && slices.Equal(parts(in), parts(is)) && in.Name != in.Org {
		w := strings.Fields(in.Name)
		in.Prefix, in.Middle, in.Suffix = "", "", ""
		in.First, in.Last = strings.Join(w[:max(len(w)-1, 1)], " "), ""
		if len(w) > 1 {
			in.Last = w[len(w)-1]
		}
	} else if in.Name == "" || in.Name == is.Name && !slices.Equal(parts(in), parts(is)) || in.Name == is.Name && is.Name == is.made() {
		in.Name = in.made()
	}
	if in.Name == "" {
		return errors.New("give the contact a name")
	}
	c.set("FN", ical.EscapeText(in.Name))
	if !slices.Equal(parts(in), parts(is)) || c.at("N") < 0 {
		c.set("N", join(parts(in)))
	}
	if in.Org != is.Org || in.Dept != is.Dept {
		org := append(split(c.value("ORG"), ';'), "", "")
		if org[0], org[1] = in.Org, in.Dept; in.Org == "" && in.Dept == "" {
			c.set("ORG", "")
		} else {
			for len(org) > 1 && org[len(org)-1] == "" {
				org = org[:len(org)-1]
			}
			c.set("ORG", join(org))
		}
	}
	for name, v := range map[string][2]string{"NICKNAME": {is.Nick, in.Nick}, "TITLE": {is.Title, in.Title}, "NOTE": {is.Note, in.Note}} {
		if v[0] != v[1] {
			c.set(name, ical.EscapeText(v[1]))
		}
	}
	if in.Birthday != is.Birthday {
		c.setBirthday(in.Birthday)
	}
	c.setValues("TEL", in.Phones)
	c.setValues("EMAIL", in.Emails)
	c.setValues("URL", in.Links)
	if err := c.setAddresses(in.Addresses); err != nil {
		return err
	}
	c.SetTags(in.Tags)
	c.Stamp(now)
	return nil
}

// Stamp says when the contact was changed.
func (c *Card) Stamp(now time.Time) { c.set("REV", now.UTC().Format("20060102T150405Z")) }

// SetTags are the groups it says it is in.
func (c *Card) SetTags(tags []string) {
	var clean []string
	for _, t := range tags {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(clean, t) {
			clean = append(clean, t)
		}
	}
	if slices.Equal(clean, c.Info().Tags) {
		return
	}
	for i := range clean {
		clean[i] = ical.EscapeText(clean[i])
	}
	c.set("CATEGORIES", strings.Join(clean, ","))
}

func (c *Card) setBirthday(day string) {
	c.set("BDAY", "")
	if day == "" {
		return
	}
	p := Prop{Prop: ical.Prop{Name: "BDAY", Value: day}}
	if rest, ok := strings.CutPrefix(day, "--"); ok {
		if c.Version() == "4.0" {
			p.Value = "--" + strings.ReplaceAll(rest, "-", "")
		} else { // 3.0 can't say it; this is how an iPhone does
			p.Value = "1604-" + rest
			p.Params = []ical.Param{{Name: "VALUE", Values: []string{"date"}}, {Name: "X-APPLE-OMIT-YEAR", Values: []string{"1604"}}}
		}
	} else if c.Version() == "4.0" {
		p.Value = strings.ReplaceAll(day, "-", "")
	}
	c.Props = append(c.Props, p)
}

// lines are where the properties of a name are.
func (c *Card) lines(name string) (at []int) {
	for i, p := range c.Props {
		if p.Name == name {
			at = append(at, i)
		}
	}
	return at
}

// keep goes through the n lines wanted for a name: change gets the line it is
// kept in, or 0 for a new one. The others go.
func (c *Card) keep(name string, n int, which func(k int) int, change func(k int, p *Prop), kind func(k int) string) {
	at := c.lines(name)
	used := map[int]bool{}
	place := make([]int, n)
	for k := range n {
		place[k] = -1
		if w := which(k); w >= 1 && w <= len(at) && !used[w] {
			used[w], place[k] = true, w
		}
	}
	for k := range n {
		if place[k] > 0 {
			change(k, &c.Props[at[place[k]-1]])
		}
	}
	// Types last, as they move lines; each line is known by its turn.
	c.drop(func(i int, p Prop) bool {
		w := slices.Index(at, i) + 1
		return w > 0 && !used[w]
	})
	turn := 0
	order := map[int]int{}
	for w := 1; w <= len(at); w++ {
		if used[w] {
			order[w] = turn
			turn++
		}
	}
	for k := range n {
		if place[k] > 0 {
			c.setType(c.lines(name)[order[place[k]]], kind(k))
		}
	}
	for k := range n {
		if place[k] < 0 {
			p := Prop{Prop: ical.Prop{Name: name}}
			change(k, &p)
			c.Props = append(c.Props, p)
			c.setType(len(c.Props)-1, kind(k))
		}
	}
}

func (c *Card) setValues(name string, want []Value) {
	is := c.values(name)
	c.keep(name, len(want), func(k int) int {
		if want[k].N > 0 {
			return want[k].N
		}
		for _, v := range is { // the same one, by who doesn't know its number
			if v.Value == want[k].Value && !slices.ContainsFunc(want, func(w Value) bool { return w.N == v.N }) {
				return v.N
			}
		}
		return 0
	}, func(k int, p *Prop) {
		if plain(name, p.Value) == want[k].Value {
			return
		}
		p.Value = want[k].Value
		p.SetParam("VALUE", "") // it may have been a tel: address
		if name != "URL" {
			p.Value = ical.EscapeText(p.Value)
		}
	}, func(k int) string { return want[k].Type })
}

func (c *Card) setAddresses(want []Address) error {
	want = slices.DeleteFunc(slices.Clone(want), func(a Address) bool { return strings.TrimSpace(a.String()) == "" })
	for _, a := range want {
		if len(want) > 50 || len(strings.Join(a.parts(), "")) > 5000 {
			return errors.New("something in the contact is too long")
		}
	}
	is := c.Info().Addresses
	c.keep("ADR", len(want), func(k int) int {
		if want[k].N > 0 {
			return want[k].N
		}
		for _, a := range is {
			if slices.Equal(a.parts(), want[k].parts()) && !slices.ContainsFunc(want, func(w Address) bool { return w.N == a.N }) {
				return a.N
			}
		}
		return 0
	}, func(k int, p *Prop) {
		if p.Value == "" || !slices.Equal(addressOf(*p).parts(), want[k].parts()) {
			a := want[k]
			p.Value = join([]string{"", "", strings.TrimSpace(a.Street), strings.TrimSpace(a.City), strings.TrimSpace(a.Region), strings.TrimSpace(a.Code), strings.TrimSpace(a.Country)})
			p.SetParam("LABEL", "") // the whole as text, which it isn't any more
		}
	}, func(k int) string { return want[k].Type })
	return nil
}

// ---- pictures ----

// Photo is the contact's picture, if it has one in it. One elsewhere on the
// web isn't fetched.
func (c *Card) Photo() (kind string, img []byte) {
	for _, p := range c.Props {
		if p.Name != "PHOTO" {
			continue
		}
		v := p.Value
		if rest, ok := strings.CutPrefix(v, "data:"); ok {
			_, v, _ = strings.Cut(rest, ",")
		} else if strings.Contains(v[:min(len(v), 12)], "://") {
			continue
		}
		b, err := base64.StdEncoding.DecodeString(strings.NewReplacer(" ", "", "\t", "", `\n`, "").Replace(ical.UnescapeText(v)))
		if err != nil {
			continue
		}
		switch kind = http.DetectContentType(b); kind { // never as it says it is
		case "image/jpeg", "image/png", "image/gif", "image/webp":
			return kind, b
		}
	}
	return "", nil
}

// SetPhoto gives it a JPEG, or takes the picture out.
func (c *Card) SetPhoto(jpeg []byte, now time.Time) {
	c.drop(func(_ int, p Prop) bool { return p.Name == "PHOTO" })
	if len(jpeg) > 0 {
		p := Prop{Prop: ical.Prop{Name: "PHOTO", Value: base64.StdEncoding.EncodeToString(jpeg)}}
		if c.Version() == "4.0" {
			p.Value = "data:image/jpeg;base64," + p.Value
		} else {
			p.Params = []ical.Param{{Name: "ENCODING", Values: []string{"b"}}, {Name: "TYPE", Values: []string{"JPEG"}}}
		}
		c.Props = append(c.Props, p)
	}
	c.Stamp(now)
}

// ---- groups ----

// SetMember puts a contact in a group, or takes it out, and says whether that
// changed anything.
func (c *Card) SetMember(uid string, in bool, now time.Time) bool {
	name := "X-ADDRESSBOOKSERVER-MEMBER"
	if c.Version() == "4.0" {
		name = "MEMBER"
	}
	is := slices.Contains(c.Info().Members, Bare(uid))
	if is == in {
		return false
	}
	if in {
		v := strings.TrimSpace(uid)
		if !strings.Contains(v, ":") {
			v = "urn:uuid:" + v
		}
		c.Props = append(c.Props, Prop{Prop: ical.Prop{Name: name, Value: v}})
	} else {
		c.Props = slices.DeleteFunc(c.Props, func(p Prop) bool {
			return (p.Name == "MEMBER" || p.Name == "X-ADDRESSBOOKSERVER-MEMBER") && Bare(p.Value) == Bare(uid)
		})
	}
	c.Stamp(now)
	return true
}

// ---- two that are one ----

// PhoneKey is a phone number to compare by: with or without the country, and
// however it is written.
func PhoneKey(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			b = append(b, s[i])
		}
	}
	return string(b[max(0, len(b)-9):])
}

func key(name, v string) string {
	switch name {
	case "TEL":
		if k := PhoneKey(v); len(k) >= 6 {
			return k
		}
	case "URL":
		v = strings.TrimSuffix(v, "/")
	}
	return strings.ToLower(strings.TrimSpace(v))
}

// Merge adds to the contact what another says and it doesn't.
func (c *Card) Merge(o *Card, now time.Time) {
	skip := map[string]bool{"VERSION": true, "UID": true, "REV": true, "PRODID": true, "FN": true, "N": true, "CATEGORIES": true, "NOTE": true, "BDAY": true, "PHOTO": true, "TEL": true, "EMAIL": true, "URL": true, "ADR": true}
	one := map[string]bool{"ORG": true, "TITLE": true, "ROLE": true, "NICKNAME": true, "ANNIVERSARY": true, "GENDER": true, "KIND": true, "SORT-STRING": true, "TZ": true, "GEO": true}
	groups := map[string]string{} // theirs → here
	take := func(p Prop) {
		if p.Group != "" {
			g := strings.ToLower(p.Group)
			if groups[g] == "" {
				groups[g] = c.freeGroup()
				for _, q := range o.Props {
					if strings.HasPrefix(q.Name, "X-AB") && strings.EqualFold(q.Group, p.Group) {
						q.Group = groups[g]
						c.Props = append(c.Props, q)
					}
				}
			}
			p.Group = groups[g]
		}
		p.Params = slices.Clone(p.Params)
		c.Props = append(c.Props, p)
	}
	mine, theirs := c.Info(), o.Info()
	if c.value("N") == "" || strings.Trim(c.value("N"), ";") == "" {
		if n := o.value("N"); strings.Trim(n, ";") != "" {
			c.set("N", n)
			c.set("FN", o.value("FN"))
		}
	}
	for _, name := range []string{"TEL", "EMAIL", "URL"} {
		has := map[string]bool{}
		for _, v := range c.values(name) {
			has[key(name, v.Value)] = true
		}
		for _, p := range o.Props {
			if k := key(name, plain(name, p.Value)); p.Name == name && k != "" && !has[k] {
				has[k] = true
				take(p)
			}
		}
	}
	for _, p := range o.Props {
		switch {
		case p.Name == "ADR":
			a := strings.ToLower(addressOf(p).String())
			if a != "" && !slices.ContainsFunc(c.Props, func(q Prop) bool { return q.Name == "ADR" && strings.ToLower(addressOf(q).String()) == a }) {
				take(p)
			}
		case skip[p.Name] || strings.HasPrefix(p.Name, "X-AB") && p.Group != "":
		case one[p.Name]:
			if c.at(p.Name) < 0 {
				take(p)
			}
		case !slices.ContainsFunc(c.Props, func(q Prop) bool { return q.Name == p.Name && q.Value == p.Value }):
			if !strings.HasPrefix(p.Name, "X-ADDRESSBOOKSERVER-") {
				take(p)
			}
		}
	}
	if theirs.Note != "" && !strings.Contains(mine.Note, theirs.Note) {
		c.set("NOTE", ical.EscapeText(strings.TrimSpace(mine.Note+"\n\n"+theirs.Note)))
	}
	if theirs.Birthday != "" && (mine.Birthday == "" || strings.HasPrefix(mine.Birthday, "--") && strings.HasSuffix(theirs.Birthday, mine.Birthday[1:])) {
		c.setBirthday(theirs.Birthday)
	}
	if kind, _ := c.Photo(); kind == "" {
		if kind, img := o.Photo(); kind != "" {
			c.SetPhoto(img, now)
			i := c.at("PHOTO")
			sub := strings.TrimPrefix(kind, "image/")
			if c.Version() == "4.0" {
				c.Props[i].Value = strings.Replace(c.Props[i].Value, "image/jpeg", kind, 1)
			} else {
				c.Props[i].SetParam("TYPE", strings.ToUpper(sub))
			}
		}
	}
	c.SetTags(append(slices.Clone(mine.Tags), theirs.Tags...))
	c.Stamp(now)
}

// Each is the lines of a name, which may say of what group ("item1.TEL").
func (c *Card) Each(name string) (out []Prop) {
	group := ""
	if g, n, ok := strings.Cut(name, "."); ok {
		group, name = g, n
	}
	for _, p := range c.Props {
		if strings.EqualFold(p.Name, name) && (group == "" || strings.EqualFold(group, p.Group)) {
			out = append(out, p)
		}
	}
	return out
}

// Text is the whole value, as people read it.
func (p Prop) Text() string { return ical.UnescapeText(p.Value) }
