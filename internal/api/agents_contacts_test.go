package api

import (
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

func noticeOf(title string) module.Notice { return module.Notice{Title: title} }

type tPeople struct {
	Contacts []struct {
		Contact, Name, Org, Birthday, Notes string
		Phones, Emails                      []struct{ Type, Value string }
		Addresses                           []struct{ Street, City, Code string }
		Groups                              []string
	}
}

func (l tPeople) String() string {
	out := []string{}
	for _, c := range l.Contacts {
		out = append(out, c.Name)
	}
	return strings.Join(out, ", ")
}

func TestAgentsContacts(t *testing.T) {
	e, admin, ana := filesEnv(t)
	a, _, _ := admin.agent("Claude", "contacts")
	b, _, _ := ana.agent("Muse", "contacts")
	f, _, _ := admin.agent("Other", "calendar")
	if s := strings.Join(f.tools(), " "); strings.Contains(s, "contacts_") || !strings.Contains(s, "calendar_add_tasks") {
		t.Fatal(s)
	}
	find := func(who tAgent, args map[string]any) (l tPeople) {
		t.Helper()
		who.gets("contacts_find", args, &l)
		return l
	}
	var added struct {
		Added    int
		Contacts []struct{ Contact, NotAdded string }
	}
	a.gets("contacts_add", map[string]any{"contacts": []map[string]any{
		{"name": "Rui Alves", "phones": []map[string]any{{"value": "+351 912 345 678", "type": "mobile"}, {"value": "212 000 000", "type": "Praia"}}, "groups": []string{"Bola"}, "birthday": "--02-29",
			"addresses": []map[string]any{{"type": "home", "street": "Rua Nova 3", "city": "Lisboa", "code": "1000-001"}}},
		{"name": "Rui Pedro Alves", "phones": []map[string]any{{"value": "912345678"}}, "emails": []map[string]any{{"value": "rui@example.com"}}, "notes": "Canalizador"},
		{"org": "Padaria Sol"},
		{"name": "Bad", "birthday": "soon"},
	}}, &added)
	if added.Added != 3 || added.Contacts[3].NotAdded == "" {
		t.Fatalf("%+v", added)
	}
	one, two, shop := added.Contacts[0].Contact, added.Contacts[1].Contact, added.Contacts[2].Contact
	for text, want := range map[string]string{"": "Padaria Sol, Rui Alves, Rui Pedro Alves", "alves rui": "Rui Alves, Rui Pedro Alves", "912 345": "Rui Alves, Rui Pedro Alves", "canalizador": "Rui Pedro Alves", "lisboa": "Rui Alves", "nobody": ""} {
		if l := find(a, map[string]any{"text": text}); l.String() != want {
			t.Errorf("%q: %s", text, l)
		}
	}
	if l := find(a, map[string]any{"group": "bola"}); l.String() != "Rui Alves" {
		t.Fatal(l)
	}
	if l := find(b, nil); len(l.Contacts) != 0 {
		t.Fatal(l)
	}
	var days struct{ Birthdays []struct{ Day, Name string } }
	a.gets("contacts_birthdays", map[string]any{"from": "2027-02-01", "to": "2028-02-01"}, &days)
	if len(days.Birthdays) != 1 || days.Birthdays[0].Day != "2027-02-28" {
		t.Fatalf("%+v", days)
	}
	var same struct{ Same [][]struct{ Name string } }
	if a.gets("contacts_duplicates", nil, &same); len(same.Same) != 1 || len(same.Same[0]) != 2 {
		t.Fatalf("%+v", same)
	}

	var out tOut
	a.gets("contacts_suggest_changes", map[string]any{"title": "Tidy", "why": "sure", "contacts": []map[string]any{
		{"contact": one, "phones": []map[string]any{{"value": "+351 912 345 678", "type": "work"}}, "groups": []string{"Bola", "Obras"}, "title": "Guarda-redes"},
		{"contact": shop, "remove": true},
		{"contact": two, "name": "Rui Pedro Alves"},
		{"contact": two, "birthday": "x"},
		{"contact": "1/none.vcf", "remove": true},
	}}, &out)
	if out.Suggested != 2 || len(out.LeftOut) != 3 {
		t.Fatalf("%+v", out)
	}
	b.gets("contacts_suggest_changes", map[string]any{"title": "x", "why": "x", "contacts": []map[string]any{{"contact": one, "remove": true}}}, &out)
	if out.Suggested != 0 {
		t.Fatal(out)
	}
	ids := []int64{}
	items := admin.suggestion(admin.suggestions()[0].ID)
	for _, x := range items {
		ids = append(ids, x.ID)
	}
	if c := items[0].Changes; len(c) != 3 || c[1].Field != "phones" || c[1].From != "+351 912 345 678 · mobile\n212 000 000 · Praia" || c[1].To != "+351 912 345 678 · work" {
		t.Fatalf("%+v", items)
	}
	was := string(admin.ok("GET", "/api/contacts/books/1/export", nil, 200))
	if w := admin.answers("yes", ids...); len(w) != 0 {
		t.Fatal(w)
	}
	l := find(a, nil)
	if c := l.Contacts[0]; l.String() != "Rui Alves, Rui Pedro Alves" || len(c.Phones) != 1 || c.Phones[0].Type != "work" || len(c.Groups) != 2 || len(c.Addresses) != 1 {
		t.Fatalf("%+v", l)
	}
	if w := admin.answers("undo", ids...); len(w) != 0 {
		t.Fatal(w)
	}
	if now := string(admin.ok("GET", "/api/contacts/books/1/export", nil, 200)); len(now) != len(was) || find(a, nil).String() != "Padaria Sol, Rui Alves, Rui Pedro Alves" {
		t.Fatalf("%s\n%s", was, now)
	}

	// Two that are one, and back.
	a.gets("contacts_suggest_merges", map[string]any{"title": "Same", "why": "the same phone", "merges": []map[string]any{{"contacts": []string{one, two}}, {"contacts": []string{one}}}}, &out)
	if out.Suggested != 1 || len(out.LeftOut) != 1 {
		t.Fatalf("%+v", out)
	}
	id := admin.suggestions()[0].ID
	m := admin.suggestion(id)[0]
	if !strings.Contains(m.Changes[0].To, "rui@example.com") || !strings.Contains(m.Changes[0].To, "Praia") || !strings.Contains(m.Changes[0].From, "\n\n") {
		t.Fatalf("%+v", m)
	}
	if w := admin.answers("yes", m.ID); len(w) != 0 {
		t.Fatal(w)
	}
	l = find(a, map[string]any{"text": "rui"})
	if c := l.Contacts[0]; len(l.Contacts) != 1 || len(c.Phones) != 2 || len(c.Emails) != 1 || c.Notes != "Canalizador" {
		t.Fatalf("%+v", l)
	}
	if w := admin.answers("undo", m.ID); len(w) != 0 {
		t.Fatal(w)
	}
	if now := string(admin.ok("GET", "/api/contacts/books/1/export", nil, 200)); len(now) != len(was) {
		t.Fatalf("%s\n%s", was, now)
	}

	// Shared address books are told of among the shares.
	admin.ok("PUT", "/api/contacts/books/1/shares", map[string]any{"userId": userID(t, e, "ana"), "access": "read"}, 200)
	if l := find(b, map[string]any{"text": "rui"}); len(l.Contacts) != 2 {
		t.Fatal(l)
	}
	sh, _, _ := admin.agent("Shares", "shares")
	var told struct {
		AddressBooks []struct {
			AddressBook string
			CanSee      []string
		}
	}
	if sh.gets("shares_list", nil, &told); len(told.AddressBooks) != 1 || told.AddressBooks[0].CanSee[0] != "ana" {
		t.Fatalf("%+v", told)
	}
}

func TestAgentsTasks(t *testing.T) {
	e, admin, _ := filesEnv(t)
	srvOf(e).clock, _ = time.LoadLocation("Europe/Lisbon")
	a, _, _ := admin.agent("Claude", "calendar")
	type list struct {
		Tasks []struct {
			Task, List, Title, Due, Priority string
			Late                             bool
		}
		Lists []struct {
			ID   int64
			Todo int
		}
	}
	tasks := func(args map[string]any) (l list, s string) {
		t.Helper()
		a.gets("calendar_tasks", args, &l)
		for _, x := range l.Tasks {
			s += strings.TrimSpace(x.Title+" "+x.Due) + ", "
		}
		return l, strings.TrimSuffix(s, ", ")
	}
	var added struct {
		Added int
		List  string
		Tasks []string
	}
	a.gets("calendar_add_tasks", map[string]any{"newList": "Compras", "tasks": []map[string]any{{"title": "Leite"}, {"title": "Ovos"}}}, &added)
	a.gets("calendar_add_tasks", map[string]any{"newList": "compras", "tasks": []map[string]any{{"title": "Pagar", "due": "2020-01-31", "priority": "high", "reminders": []int{-540}}}}, &added)
	if added.List != "Compras" || len(added.Tasks) != 1 {
		t.Fatalf("%+v", added)
	}
	a.no("calendar_add_tasks", map[string]any{"newList": "Outra", "tasks": []map[string]any{{"title": "x", "due": "soon"}}}, "isn't a date")
	l, s := tasks(nil)
	if s != "Pagar 2020-01-31, Leite, Ovos" || !l.Tasks[0].Late || len(l.Lists) != 2 || l.Lists[0].Todo != 3 {
		t.Fatalf("%s %+v", s, l)
	}
	if _, s := tasks(map[string]any{"due": "2020-02-01"}); s != "Pagar 2020-01-31" {
		t.Fatal(s)
	}
	pay, milk := l.Tasks[0].Task, l.Tasks[1].Task
	a.gets("calendar_tick_tasks", map[string]any{"tasks": []string{milk}}, nil)
	if _, s := tasks(map[string]any{"done": true}); s != "Leite" {
		t.Fatal(s)
	}
	var out tOut
	a.gets("calendar_suggest_task_changes", map[string]any{"title": "Later", "why": "sure", "tasks": []map[string]any{{"task": pay, "due": "2027-03-05T10:00", "priority": "none"}, {"task": l.Tasks[2].Task, "remove": true}, {"task": pay, "title": "Pagar"}}}, &out)
	if out.Suggested != 2 || len(out.LeftOut) != 1 {
		t.Fatalf("%+v", out)
	}
	ids := []int64{}
	for _, x := range admin.suggestion(admin.suggestions()[0].ID) {
		ids = append(ids, x.ID)
	}
	if w := admin.answers("yes", ids...); len(w) != 0 {
		t.Fatal(w)
	}
	if l, s := tasks(nil); s != "Pagar 2027-03-05T10:00" || l.Tasks[0].Priority != "" {
		t.Fatal(s)
	}
	if w := admin.answers("undo", ids...); len(w) != 0 {
		t.Fatal(w)
	}
	if l, s := tasks(nil); s != "Pagar 2020-01-31, Ovos" || l.Tasks[0].Priority != "high" {
		t.Fatal(s)
	}
}
