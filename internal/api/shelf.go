package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/GatoSerio/browsy/internal/ical"
	"github.com/GatoSerio/browsy/internal/vcard"
)

// shelf is what differs between the two kinds of things apps sync over DAV:
// calendars of events and tasks, and address books of contacts. Both are
// lists people own, share and sync, in tables with the same columns, and the
// code for them (calendars.go, caldav.go) is the same.
type shelf struct {
	sets, items, tombs, shares string // tables
	id                         string // the column of the others that says whose list it is
	more                       []string
	home, ns                   string // in addresses, and the XML namespace of its own words
	first, slug                string // the list everyone starts with, and the address of one without a better
	parts                      []string
	set, a, item, an           string // for messages
	badText, log               string // log: in the activity log

	notFound, readOnly, owner, changed, exists *calError

	// read looks at what an app sent before it is kept.
	read func(c *calendar, name, data string) (kept, error)
}

// kept is what the database notes of an event or a contact, beside its text.
type kept struct {
	uid, part string
	more      []any // as shelf.more
}

// sql puts the tables of this shelf in a query.
func (on *shelf) sql(q string) string {
	return strings.NewReplacer("{sets}", on.sets, "{items}", on.items, "{tombs}", on.tombs, "{shares}", on.shares, "{id}", on.id).Replace(q)
}

var calendarShelf = &shelf{
	sets: "calendars", items: "calendar_objects", tombs: "calendar_tombstones", shares: "calendar_shares", id: "calendar_id",
	more: []string{"range_start", "range_end"},
	home: "calendars", ns: nsCalDAV, first: "Calendar", slug: "calendar", parts: calComponents,
	set: "calendar", a: "a calendar", item: "event", an: "an event", badText: "supported-calendar-data", log: "calendar",
	notFound: errCalNotFound, readOnly: errCalReadOnly, owner: errCalOwner, changed: errCalChanged, exists: errCalExists,
	read: readCalObject,
}

var bookShelf = &shelf{
	sets: "address_books", items: "contacts", tombs: "contact_tombstones", shares: "address_book_shares", id: "book_id",
	more: []string{"info"},
	home: "addressbooks", ns: nsCardDAV, first: "Contacts", slug: "contacts", parts: []string{"VCARD"},
	set: "address book", a: "an address book", item: "contact", an: "a contact", badText: "supported-address-data", log: "contacts",
	notFound: &calError{code: http.StatusNotFound, msg: "no such address book or contact"},
	readOnly: &calError{code: http.StatusForbidden, msg: "this address book is shared with you to look at only"},
	owner:    &calError{code: http.StatusForbidden, msg: "only the address book's owner can do that"},
	changed:  &calError{code: http.StatusPreconditionFailed, msg: "the contact was changed meanwhile: reload it"},
	exists:   &calError{code: http.StatusPreconditionFailed, msg: "a contact with that name exists"},
	read:     readContact,
}

func readCalObject(c *calendar, _, data string) (k kept, err error) {
	cal, err := ical.Parse(data)
	if err != nil {
		return k, &calError{code: http.StatusBadRequest, msg: "that isn't a valid calendar event", cond: xname{nsCalDAV, "valid-calendar-data"}}
	}
	obj, err := ical.Inspect(cal, c.Components)
	if err != nil {
		return k, &calError{code: http.StatusForbidden, msg: err.Error(), cond: xname{nsCalDAV, "valid-calendar-object-resource"}}
	}
	var rs, re *int64
	if obj.Start != nil {
		v := obj.Start.Unix()
		rs = &v
	}
	if obj.End != nil {
		v := obj.End.Unix()
		re = &v
	}
	return kept{obj.UID, obj.Component, []any{rs, re}}, nil
}

func readContact(_ *calendar, name, data string) (k kept, err error) {
	card, err := vcard.Parse(data)
	if err != nil {
		return k, &calError{code: http.StatusBadRequest, msg: "that isn't a valid contact", cond: xname{nsCardDAV, "valid-address-data"}}
	}
	if v := card.Version(); v != "3.0" && v != "4.0" {
		return k, &calError{code: http.StatusUnsupportedMediaType, msg: "send contacts as vCard 3.0 or 4.0", cond: xname{nsCardDAV, "supported-address-data"}}
	}
	info := card.Info()
	part := "VCARD"
	if info.IsGroup {
		part = "GROUP"
	}
	uid := card.UID()
	if uid == "" { // it should have one, but some apps send none
		uid = strings.TrimSuffix(name, ".vcf")
	}
	b, err := json.Marshal(info)
	return kept{uid, part, []any{string(b)}}, err
}
