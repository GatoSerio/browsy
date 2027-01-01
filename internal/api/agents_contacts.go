package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/vcard"
)

// What AI agents may do with the person's contacts (agents.go): look someone
// up, add, and suggest changes. To an agent a contact is its address book and
// name: "3/5f0c.vcf".

const (
	contactsArea   = "contacts"
	suggestPeople  = "contacts"
	suggestMerging = "merges"
)

func (s *Server) contactsTools() []module.Tool {
	kinds := "mobile, home, work, main, fax, other, or a word of the person's own"
	values := func(what string) module.Schema {
		return module.List(module.Object(module.Schema{"value": module.Text(what), "type": module.Text("What it is: " + kinds + ".")}, "value"), "")
	}
	fields := func(all string) module.Schema {
		f := module.Schema{
			"name":     module.Text("The whole name."),
			"org":      module.Text("Where they work, or the company it is."),
			"title":    module.Text("What they do there."),
			"phones":   values("The number."),
			"emails":   values("The address."),
			"links":    values("A web address."),
			"birthday": module.Text("1985-04-12, or --04-12 if the year isn't known."),
			"notes":    module.Text("Anything else."),
			"groups":   module.List(module.Schema{"type": "string"}, "Groups, such as Family."+all),
			"addresses": module.List(module.Object(module.Schema{"type": module.Text("What it is: " + kinds + "."), "street": module.Text("With the door."), "city": module.Text(""), "region": module.Text(""),
				"code": module.Text("The postal code."), "country": module.Text("")}), "Where they live or work."+all),
		}
		if all != "" {
			for _, k := range []string{"phones", "emails", "links"} {
				f[k].(module.Schema)["description"] = strings.TrimSpace(all)
			}
		}
		return f
	}
	change := fields(" All of them, as they should be: one you leave out goes.")
	change["contact"] = module.Text("As contacts_find tells it.")
	change["remove"] = module.Schema{"type": "boolean", "description": "Delete the contact."}
	change["why"] = module.Text("Only if this one has a reason of its own.")
	add := fields("")
	add["book"] = module.Number("The address book's id. The person's first one unless you say.")
	return []module.Tool{
		{Name: "overview", Title: "The address books", Args: module.Object(module.Schema{}), Do: s.tellBooks,
			About: "Lists the person's address books, and those shared with them, with how many contacts each has and the groups there are."},
		{Name: "find", Title: "Find contacts", Do: s.tellContacts, Finds: true,
			About: "Finds people and companies by name, phone, e-mail, address, group or notes, with all Browsy knows of them but the picture. Without anything to look for, lists them by name.",
			Args: module.Object(module.Page(module.Schema{
				"text":  module.Text("Words, or a part of a phone number."),
				"group": module.Text("Only those in this group."),
				"book":  module.Number("Only in this address book, by its id."),
			}))},
		{Name: "birthdays", Title: "Birthdays", Do: s.tellBirthdays,
			About: "Lists the birthdays of the contacts, the next 31 days or the days you name, and how old each gets when the year is known.",
			Args:  module.Object(module.Schema{"from": module.Text("This day or later: 2027-01-31. Today, unless you say."), "to": module.Text("This day or before, at most a year after from.")})},
		{Name: "duplicates", Title: "Contacts that look like the same", Args: module.Object(module.Schema{}), Do: s.tellDuplicates,
			About: "Lists contacts that seem to be one person: the same name, or the same phone or e-mail with names that go together. Look well before you suggest with contacts_suggest_merges that they are: a father and son may share a name."},
		{Name: "add", Title: "Add contacts", Writes: true, Do: s.agentAddsContacts,
			About: "Adds new contacts, at once. They go to the person's phone too, if it syncs, and others see them in an address book that is shared. Add only what the person asked for, and look first whether they are there already. Tell them what you added.",
			Args:  module.Object(module.Schema{"contacts": module.List(module.Object(add), "At most 100. Each needs a name, or an org.")}, "contacts")},
		{Name: "suggest_changes", Title: "Suggest changes to contacts", Do: s.suggestContacts,
			About: "Suggests changes to contacts that are there, or to delete them. Give only what changes. Nothing does until the person says yes, and they can undo it.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"contacts": module.List(module.Object(change, "contact"), "At most 500.")}, "title", "why", "contacts")},
		{Name: "suggest_merges", Title: "Suggest to merge contacts", Do: s.suggestMerges,
			About: "Suggests making one contact of several that are the same person. It keeps all they say. Nothing changes until the person says yes, and they can undo it.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"merges": module.List(module.Object(module.Schema{"contacts": module.List(module.Text("As contacts_find tells it."), "2 or more that are one."), "why": module.Text("How one can tell.")}, "contacts"), "At most 200.")}, "title", "why", "merges")},
	}
}

func (s *Server) contactsSuggests() map[string]module.Suggests {
	return map[string]module.Suggests{suggestPeople: {Do: s.takeContact, Undo: s.undoContact}, suggestMerging: {Do: s.takeMerge, Undo: s.undoContact}}
}

func (c *contact) named() string { return fmt.Sprintf("%d/%s", c.Book, c.Name) }

func (s *Server) tellBooks(r *http.Request, _ json.RawMessage) (any, error) {
	books, all, _, err := s.allContacts(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	type told struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Owner  string `json:"sharedBy,omitempty"`
		Change bool   `json:"mayChange"`
		N      int    `json:"contacts"`
	}
	out, groups := []told{}, map[string]int{}
	for _, b := range books {
		t := told{ID: b.ID, Name: b.Name, Change: b.writable()}
		if b.Access != "owner" {
			t.Owner = b.Owner
		}
		for _, c := range all {
			if c.Book == b.ID {
				t.N++
			}
		}
		out = append(out, t)
	}
	for _, c := range all {
		for _, g := range c.Groups {
			groups[g]++
		}
	}
	return map[string]any{"addressBooks": out, "groups": groups}, nil
}

type toldContact struct {
	Contact   string          `json:"contact"`
	Name      string          `json:"name"`
	Org       string          `json:"org,omitempty"`
	Title     string          `json:"title,omitempty"`
	Nick      string          `json:"nickname,omitempty"`
	Phones    []vcard.Value   `json:"phones,omitempty"`
	Emails    []vcard.Value   `json:"emails,omitempty"`
	Links     []vcard.Value   `json:"links,omitempty"`
	Addresses []vcard.Address `json:"addresses,omitempty"`
	Birthday  string          `json:"birthday,omitempty"`
	Notes     string          `json:"notes,omitempty"`
	Groups    []string        `json:"groups,omitempty"`
	Book      string          `json:"book"`
}

func (c *contact) told() toldContact {
	i := c.Info
	for _, l := range [][]vcard.Value{i.Phones, i.Emails, i.Links} {
		for k := range l {
			l[k].N = 0
		}
	}
	for k := range i.Addresses {
		i.Addresses[k].N = 0
	}
	org := strings.Trim(i.Org+", "+i.Dept, ", ")
	return toldContact{c.named(), i.Name, org, i.Title, i.Nick, i.Phones, i.Emails, i.Links, i.Addresses, i.Birthday, i.Note, c.Groups, c.in.Name}
}

// has tells whether a contact says all these words. Digits look for a phone,
// however it is written.
func (c *contact) has(words []string, digits string) bool {
	i := c.Info
	all := []string{i.Name, i.First, i.Last, i.Nick, i.Org, i.Dept, i.Title, i.Note}
	for _, l := range [][]vcard.Value{i.Phones, i.Emails, i.Links} {
		for _, v := range l {
			all = append(all, v.Value)
		}
	}
	for _, a := range i.Addresses {
		all = append(all, a.String())
	}
	text := foldText(strings.Join(append(all, c.Groups...), "\n"))
	if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
		return true
	}
	return len(digits) >= 4 && slices.ContainsFunc(i.Phones, func(v vcard.Value) bool { return strings.Contains(onlyDigits(v.Value), digits) })
}

func onlyDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
}

func (s *Server) tellContacts(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text, Group   string
		Book          int64
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	_, all, _, err := s.allContacts(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	digits := ""
	if strings.Trim(a.Text, "+0123456789 ()-./") == "" {
		digits = onlyDigits(a.Text)
	}
	words := strings.Fields(foldText(a.Text))
	all = slices.DeleteFunc(all, func(c contact) bool {
		return a.Book > 0 && c.Book != a.Book || a.Group != "" && !slices.ContainsFunc(c.Groups, func(g string) bool { return strings.EqualFold(g, a.Group) }) || !c.has(words, digits)
	})
	slices.SortFunc(all, func(a, b contact) int {
		return cmp.Or(strings.Compare(foldText(a.Info.Name), foldText(b.Info.Name)), cmp.Compare(a.ID, b.ID))
	})
	out := []toldContact{}
	for _, c := range all[min(max(a.Offset, 0), len(all)):] {
		if out = append(out, c.told()); len(out) > module.HowMany(a.Limit) {
			break
		}
	}
	return module.Told("contacts", out, module.HowMany(a.Limit)), nil
}

func (s *Server) tellBirthdays(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ From, To string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	now := time.Now().In(s.clockOf(r))
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var err error
	if a.From != "" {
		from, err = time.Parse(time.DateOnly, a.From)
	}
	to := from.AddDate(0, 0, 31)
	if a.To != "" && err == nil {
		to, err = time.Parse(time.DateOnly, a.To)
	}
	if err != nil {
		return nil, module.Refused("write days like 2024-01-31")
	}
	if to.Before(from) || to.After(from.AddDate(1, 0, 0)) {
		return nil, module.Refused("give from and to, at most a year apart")
	}
	_, all, _, err := s.allContacts(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	type told struct {
		Day     string `json:"day"`
		Name    string `json:"name"`
		Turns   int    `json:"turns,omitempty"`
		Contact string `json:"contact"`
	}
	out := []told{}
	for _, b := range bornBetween(all, from, to) {
		out = append(out, told{b.day.Format(time.DateOnly), b.Info.Name, b.age, b.named()})
	}
	return map[string]any{"birthdays": out, "today": now.Format(time.DateOnly)}, nil
}

func (s *Server) tellDuplicates(r *http.Request, _ json.RawMessage) (any, error) {
	sets, err := s.lookAlikes(r.Context(), userFrom(r))
	if err != nil {
		return nil, err
	}
	out := [][]toldContact{}
	for _, l := range sets[:min(len(sets), module.MostTold)] {
		t := []toldContact{}
		for i := range l {
			t = append(t, l[i].told())
		}
		out = append(out, t)
	}
	return module.Told("same", out, 100), nil
}

// peopleArgs is what an agent says of a contact. What it leaves out stays.
type peopleArgs struct {
	Name, Org, Title, Birthday, Notes *string
	Phones, Emails, Links             *[]vcard.Value
	Addresses                         *[]vcard.Address
	Groups                            *[]string
}

func (s *Server) agentAddsContacts(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Contacts []struct {
			Book int64
			peopleArgs
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Contacts) == 0 || len(a.Contacts) > mostAdded {
		return nil, module.Refused("add 1 to 100 contacts at a time")
	}
	type told struct {
		Name    string `json:"name"`
		Contact string `json:"contact,omitempty"`
		Book    string `json:"book,omitempty"`
		Why     string `json:"notAdded,omitempty"`
	}
	out, n := []told{}, 0
	for _, x := range a.Contacts {
		in := contactInput{Book: x.Book}
		x.put(&in)
		id, err := s.saveContact(r.Context(), userFrom(r), 0, in)
		if err = calRefused(err); err != nil {
			var no module.Refused
			if !errors.As(err, &no) {
				return nil, err
			}
			out = append(out, told{Name: in.Name, Why: string(no)})
			continue
		}
		c, _, err := s.theContact(r.Context(), userFrom(r), id)
		if err != nil {
			return nil, err
		}
		n++
		out = append(out, told{Name: c.Info.Name, Contact: c.named(), Book: c.in.Name})
	}
	if n == 0 {
		return nil, module.Refused(out[0].Why)
	}
	return map[string]any{"added": n, "contacts": out}, nil
}

// put writes what the agent said over a contact.
func (p peopleArgs) put(in *contactInput) {
	for to, v := range map[*string]*string{&in.Name: p.Name, &in.Org: p.Org, &in.Title: p.Title, &in.Birthday: p.Birthday, &in.Note: p.Notes} {
		if v != nil {
			*to = strings.TrimSpace(*v)
		}
	}
	for to, v := range map[*[]vcard.Value]*[]vcard.Value{&in.Phones: p.Phones, &in.Emails: p.Emails, &in.Links: p.Links} {
		if v != nil {
			*to = *v
		}
	}
	if p.Addresses != nil {
		in.Addresses = *p.Addresses
	}
	if p.Groups != nil {
		in.Groups = *p.Groups
	}
}

// ---- changing, once the person says yes ----

// byName finds what an agent calls "3/5f0c.vcf", if the person may change it.
func (s *Server) byName(ctx context.Context, u *auth.User, key string) (*contact, *vcard.Card, error) {
	book, name, _ := strings.Cut(key, "/")
	n, _ := strconv.ParseInt(book, 10, 64)
	var id int64
	if err := s.DB.QueryRowContext(ctx, `SELECT id FROM contacts WHERE book_id = ? AND name = ?`, n, name).Scan(&id); err != nil {
		return nil, nil, calRefused(bookShelf.notFound)
	}
	c, card, err := s.theContact(ctx, u, id)
	if err != nil {
		return nil, nil, calRefused(err)
	}
	if !c.in.writable() {
		return nil, nil, calRefused(bookShelf.readOnly)
	}
	if c.Info.IsGroup {
		return nil, nil, calRefused(bookShelf.notFound)
	}
	all, _, err := s.contactsIn(ctx, []calendar{*c.in})
	for i := range all {
		if all[i].ID == id {
			c.Groups = all[i].Groups
		}
	}
	return c, card, err
}

const typed = " · " // in a suggestion, between a phone and what it is

func sayValues(l []vcard.Value) string {
	out := []string{}
	for _, v := range l {
		t := strings.Join(strings.Fields(v.Value), " ")
		if v.Type != "" {
			t += typed + v.Type
		}
		out = append(out, t)
	}
	return strings.Join(out, "\n")
}

func readValues(s string) (out []vcard.Value) {
	for line := range strings.SplitSeq(s, "\n") {
		v := vcard.Value{Value: line}
		if i := strings.LastIndex(line, typed); i >= 0 {
			v.Value, v.Type = line[:i], line[i+len(typed):]
		}
		out = append(out, v)
	}
	return out
}

// Addresses are told part by part, so that they can be read again.
func sayAddresses(l []vcard.Address) string {
	out := []string{}
	for _, a := range l {
		parts := []string{a.Street, a.City, a.Region, a.Code, a.Country}
		for i := range parts {
			parts[i] = strings.ReplaceAll(strings.Join(strings.Fields(strings.ReplaceAll(parts[i], "\n", ", ")), " "), ";", ",")
		}
		out = append(out, sayValues([]vcard.Value{{Type: a.Type, Value: strings.Join(parts, "; ")}}))
	}
	return strings.Join(out, "\n")
}

func readAddresses(s string) (out []vcard.Address) {
	for _, v := range readValues(s) {
		p := append(strings.Split(v.Value, ";"), make([]string, 5)...)
		for i := range p {
			p[i] = strings.TrimSpace(p[i])
		}
		out = append(out, vcard.Address{Type: v.Type, Street: p[0], City: p[1], Region: p[2], Code: p[3], Country: p[4]})
	}
	return out
}

var contactFields = []string{"name", "org", "title", "phones", "emails", "links", "addresses", "birthday", "groups", "notes"}

func saysContact(i vcard.Info, groups []string) map[string]string {
	return map[string]string{"contact": i.Name, "name": i.Name, "org": i.Org, "title": i.Title, "phones": sayValues(i.Phones), "emails": sayValues(i.Emails), "links": sayValues(i.Links),
		"addresses": sayAddresses(i.Addresses), "birthday": i.Birthday, "groups": strings.Join(groups, "\n"), "notes": i.Note}
}

func (s *Server) suggestContacts(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Contacts   []struct {
			Contact, Why string
			Remove       bool
			Name         *string
			Org          *string
			JobTitle     *string `json:"title"`
			Birthday     *string
			Notes        *string
			Phones       *[]vcard.Value
			Emails       *[]vcard.Value
			Links        *[]vcard.Value
			Addresses    *[]vcard.Address
			Groups       *[]string
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	not, items := []module.NotSuggested{}, []module.Suggested{}
	for _, e := range a.Contacts {
		no := func(why string) { not = append(not, module.NotSuggested{Key: e.Contact, Why: why}) }
		c, card, err := s.byName(r.Context(), userFrom(r), e.Contact)
		var refused module.Refused
		if errors.As(err, &refused) {
			no(string(refused))
			continue
		}
		if err != nil {
			return nil, err
		}
		it := module.Suggested{Key: e.Contact, Name: c.Info.Name, By: c.in.Name, Why: e.Why}
		is := saysContact(c.Info, c.Groups)
		if e.Remove {
			it.Changes = []module.Change{{Field: "contact", From: c.Info.Name}}
			items = append(items, it)
			continue
		}
		in := contactInput{Info: c.Info, Groups: c.Groups}
		peopleArgs{e.Name, e.Org, e.JobTitle, e.Birthday, e.Notes, e.Phones, e.Emails, e.Links, e.Addresses, e.Groups}.put(&in)
		to := saysContact(in.Info, in.Groups)
		for _, f := range contactFields {
			if is[f] != to[f] {
				it.Changes = append(it.Changes, module.Change{Field: f, From: is[f], To: to[f]})
			}
		}
		if len(it.Changes) == 0 {
			no("it says that already")
			continue
		}
		if err := card.Apply(in.Info, time.Now()); err != nil { // as it will be
			no(err.Error())
			continue
		}
		items = append(items, it)
	}
	n, more, err := moduleHost{s, contactsArea}.Suggest(r, suggestPeople, a.Title, a.Why, items)
	if err != nil {
		return nil, err
	}
	return map[string]any{"suggested": n, "leftOut": append(not, more...)}, nil
}

// contactWas is how a contact was before a suggestion, and what it became.
type contactWas struct {
	Key    string   `json:"key"`
	Data   string   `json:"data"`
	ETag   string   `json:"etag"` // "" if it was taken out
	Groups []string `json:"groups"`
}

func (s *Server) takeContact(r *http.Request, x module.Suggested) (string, error) {
	ctx, u := r.Context(), userFrom(r)
	c, _, err := s.byName(ctx, u, x.Key)
	if err != nil {
		return "", err
	}
	is := saysContact(c.Info, c.Groups)
	in := contactInput{Info: c.Info, Groups: c.Groups, ETag: c.ETag}
	remove := false
	for _, ch := range x.Changes {
		if is[ch.Field] != ch.From {
			return "", module.Refused("it was changed meanwhile, and says something else now")
		}
		lines := slices.DeleteFunc(strings.Split(ch.To, "\n"), func(l string) bool { return l == "" })
		switch ch.Field {
		case "contact":
			remove = true
		case "name":
			in.Name = ch.To
		case "org":
			in.Org = ch.To
		case "title":
			in.Title = ch.To
		case "phones":
			in.Phones = readValues(ch.To)
		case "emails":
			in.Emails = readValues(ch.To)
		case "links":
			in.Links = readValues(ch.To)
		case "addresses":
			in.Addresses = sameAddresses(readAddresses(ch.To), c.Info.Addresses)
		case "birthday":
			in.Birthday = ch.To
		case "groups":
			in.Groups = lines
		case "notes":
			in.Note = ch.To
		}
	}
	o, err := s.calObject(ctx, c.in, c.Name) // as it was written
	if err != nil {
		return "", calRefused(err)
	}
	was := contactWas{Key: x.Key, Data: o.Data, Groups: c.Groups}
	if remove {
		err = s.calDeleteObject(ctx, c.in, c.Name, c.ETag)
	} else if _, err = s.saveContact(ctx, u, c.ID, in); err == nil {
		var now *calObject
		if now, err = s.calObject(ctx, c.in, c.Name); err == nil {
			was.ETag = now.ETag
		}
	}
	if err != nil {
		return "", calRefused(err)
	}
	b, err := json.Marshal([]contactWas{was})
	return string(b), err
}

// sameAddresses gives back to those that only look different once told (their
// lines are told as one) what they were.
func sameAddresses(to, is []vcard.Address) []vcard.Address {
	for i, a := range to {
		for _, b := range is {
			plain := a
			plain.Type, plain.N = b.Type, b.N
			if sayAddresses([]vcard.Address{plain}) == sayAddresses([]vcard.Address{b}) && !slices.ContainsFunc(to, func(x vcard.Address) bool { return x.N == b.N }) {
				b.Type = a.Type
				to[i] = b
				break
			}
		}
	}
	return to
}

// undoContact puts contacts back as they were: those taken out first, so that
// nothing is lost if it stops.
func (s *Server) undoContact(r *http.Request, _ module.Suggested, had string) error {
	var was []contactWas
	if err := json.Unmarshal([]byte(had), &was); err != nil {
		return err
	}
	ctx := r.Context()
	slices.SortStableFunc(was, func(a, b contactWas) int { return cmp.Compare(len(a.ETag), len(b.ETag)) })
	books := make([]*calendar, len(was))
	for i, w := range was {
		id, name, _ := strings.Cut(w.Key, "/")
		n, _ := strconv.ParseInt(id, 10, 64)
		b, err := s.fromShelf(ctx, bookShelf, userFrom(r), n)
		if err != nil {
			return calRefused(err)
		}
		books[i] = b
		if o, err := s.calObject(ctx, b, name); w.ETag == "" && err == nil && o.Data == w.Data { // put back before, and it stopped
			continue
		} else if w.ETag != "" && (err != nil || o.ETag != w.ETag) {
			return module.Refused("it was changed meanwhile, and says something else now")
		}
	}
	for i, w := range was {
		_, name, _ := strings.Cut(w.Key, "/")
		_, _, err := s.calPut(ctx, books[i], name, w.Data, calPutOpts{ifMatch: w.ETag})
		if err != nil {
			return calRefused(err)
		}
		card, err := vcard.Parse(w.Data)
		if err != nil {
			return err
		}
		_, groups, err := s.contactsIn(ctx, []calendar{*books[i]})
		if err != nil {
			return err
		}
		for _, g := range groups {
			uid := cmp.Or(card.UID(), strings.TrimSuffix(name, ".vcf"))
			if err := s.setMember(ctx, books[i], g.Name, uid, slices.Contains(w.Groups, g.Info.Name), time.Now()); err != nil {
				return calRefused(err)
			}
		}
	}
	return nil
}

// ---- two that are one ----

const andThis = " + " // between the contacts in the key of a merge

// toMerge finds the contacts of a merge, and tells them one by one and as one.
func (s *Server) toMerge(r *http.Request, keys []string) (l []*contact, cards []*vcard.Card, from, to string, err error) {
	if len(keys) < 2 || len(keys) > 20 {
		return nil, nil, "", "", module.Refused("say 2 to 20 contacts that are one")
	}
	tell := func(i vcard.Info, groups []string) string {
		is, out := saysContact(i, groups), []string{}
		for _, f := range contactFields {
			if is[f] != "" {
				out = append(out, is[f])
			}
		}
		return strings.Join(out, "\n")
	}
	var each, groups []string
	for i, k := range keys {
		if slices.Contains(keys[:i], k) {
			return nil, nil, "", "", module.Refused("say 2 to 20 contacts that are one")
		}
		c, card, err := s.byName(r.Context(), userFrom(r), k)
		if err != nil {
			return nil, nil, "", "", err
		}
		l, cards, each = append(l, c), append(cards, card), append(each, tell(c.Info, c.Groups))
		for _, g := range c.Groups {
			if !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
	}
	// On copies: these are still to be merged.
	k := fullest(l)
	one := &vcard.Card{Props: slices.Clone(cards[k].Props)}
	for i, o := range cards {
		if i != k {
			one.Merge(o, time.Now())
		}
	}
	return l, cards, strings.Join(each, "\n\n"), tell(one.Info(), groups), nil
}

func (s *Server) suggestMerges(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Merges     []struct {
			Contacts []string
			Why      string
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Merges) > module.MostTold {
		return nil, module.Refused("suggest at most 200 merges at a time")
	}
	not, items := []module.NotSuggested{}, []module.Suggested{}
	used := map[string]bool{}
	for _, m := range a.Merges {
		slices.Sort(m.Contacts)
		key := strings.Join(m.Contacts, andThis)
		l, _, from, to, err := s.toMerge(r, m.Contacts)
		if err == nil && slices.ContainsFunc(m.Contacts, func(k string) bool { return used[k] }) {
			err = module.Refused("one of them is in another merge here")
		}
		var refused module.Refused
		if errors.As(err, &refused) {
			not = append(not, module.NotSuggested{Key: key, Why: string(refused)})
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, k := range m.Contacts {
			used[k] = true
		}
		c := l[fullest(l)]
		items = append(items, module.Suggested{Key: key, Name: c.Info.Name, By: c.in.Name, Why: m.Why, Changes: []module.Change{{Field: "merge", From: from, To: to}}})
	}
	n, more, err := moduleHost{s, contactsArea}.Suggest(r, suggestMerging, a.Title, a.Why, items)
	if err != nil {
		return nil, err
	}
	return map[string]any{"suggested": n, "leftOut": append(not, more...)}, nil
}

func (s *Server) takeMerge(r *http.Request, x module.Suggested) (string, error) {
	ctx := r.Context()
	l, cards, from, _, err := s.toMerge(r, strings.Split(x.Key, andThis))
	if err != nil {
		return "", err
	}
	if len(x.Changes) != 1 || x.Changes[0].From != from {
		return "", module.Refused("it was changed meanwhile, and says something else now")
	}
	was := []contactWas{}
	for _, c := range l {
		o, err := s.calObject(ctx, c.in, c.Name)
		if err != nil {
			return "", calRefused(err)
		}
		was = append(was, contactWas{Key: c.named(), Data: o.Data, Groups: c.Groups})
	}
	into, err := s.mergeContacts(ctx, l, cards)
	if err != nil {
		return "", calRefused(err)
	}
	for i := range was {
		if was[i].Key == into.named() {
			was[i].ETag = into.ETag
		}
	}
	b, err := json.Marshal(was)
	return string(b), err
}
