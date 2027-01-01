package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/vcard"
	"github.com/go-chi/chi/v5"
	"golang.org/x/text/unicode/norm"
)

// The Contacts page. Address books are kept and synced by the code for
// calendars (shelf.go); here is what people do with the contacts in them.
//
// Groups are of two kinds, and shown as one. An iPhone keeps a group as a
// contact of its own that lists who is in it; other apps write the group's
// name in each contact (CATEGORIES). Browsy does the second, and changes the
// first where there is one of that name.

const (
	maxPhoto    = 700 << 10 // within calMaxObjectSize once written as text
	maxImport   = 64 << 20
	mostAtOnce  = 1000 // contacts changed in one go
	photoPixels = 4096
)

func (s *Server) contactsAPIRoutes(r chi.Router) {
	r.Get("/contacts", s.contactsList)
	r.Post("/contacts", s.contactSave)
	r.Put("/contacts/{contact}", s.contactSave)
	r.Delete("/contacts/{contact}", s.contactDelete)
	r.Get("/contacts/{contact}/photo", s.contactPhoto)
	r.Put("/contacts/{contact}/photo", s.contactPhotoSet)
	r.Delete("/contacts/{contact}/photo", s.contactPhotoSet)
	r.Get("/contacts/{contact}/vcf", s.contactVCF)
	r.Post("/contacts/groups", s.contactsGroup)
	r.Get("/contacts/duplicates", s.contactsDuplicates)
	r.Post("/contacts/apart", s.contactsApart)
	r.Post("/contacts/merge", s.contactsMerge)
	r.Post("/contacts/books", s.bookCreate)
	r.Patch("/contacts/books/{id}", s.setPatch(bookShelf))
	r.Delete("/contacts/books/{id}", s.setDelete(bookShelf))
	r.Put("/contacts/books/{id}/shares", s.setShare(bookShelf))
	r.Delete("/contacts/books/{id}/shares/{share}", s.setUnshare(bookShelf))
	r.Get("/contacts/books/{id}/export", s.bookExport)
	r.Post("/contacts/books/{id}/import", s.bookImport)
}

// contact is one of an address book.
type contact struct {
	ID       int64      `json:"id"`
	Book     int64      `json:"book"`
	ETag     string     `json:"etag"`
	Modified int64      `json:"modified"`
	Info     vcard.Info `json:"info"`
	Groups   []string   `json:"groups,omitempty"`
	Name     string     `json:"file"` // the last part of its address

	uid string
	in  *calendar
}

func (c *contact) key() string { return vcard.Bare(c.uid) }

// contactsIn reads the contacts of some address books, in no order, with the
// groups they are in. cards are the groups kept as contacts.
func (s *Server) contactsIn(ctx context.Context, books []calendar) (out, cards []contact, err error) {
	for i := range books {
		rows, err := s.DB.QueryContext(ctx, `SELECT id, name, uid, etag, modified, info FROM contacts WHERE book_id = ?`, books[i].ID)
		if err != nil {
			return nil, nil, err
		}
		from, groups := len(out), len(cards)
		for rows.Next() {
			c := contact{Book: books[i].ID, in: &books[i]}
			var info string
			if err := rows.Scan(&c.ID, &c.Name, &c.uid, &c.ETag, &c.Modified, &info); err != nil {
				rows.Close()
				return nil, nil, err
			}
			if err := json.Unmarshal([]byte(info), &c.Info); err != nil {
				rows.Close()
				return nil, nil, err
			}
			if c.Info.IsGroup {
				cards = append(cards, c)
			} else {
				c.Groups, c.Info.Tags = c.Info.Tags, nil
				out = append(out, c)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		at := map[string]int{}
		for k := from; k < len(out); k++ {
			at[out[k].key()] = k
		}
		for _, g := range cards[groups:] {
			for _, m := range g.Info.Members {
				if k, ok := at[m]; ok && !slices.Contains(out[k].Groups, g.Info.Name) {
					out[k].Groups = append(out[k].Groups, g.Info.Name)
				}
			}
		}
	}
	return out, cards, nil
}

func (s *Server) allContacts(ctx context.Context, u *auth.User) (books []calendar, out, cards []contact, err error) {
	if books, err = s.shelved(ctx, bookShelf, u); err != nil {
		return nil, nil, nil, err
	}
	out, cards, err = s.contactsIn(ctx, books)
	return books, out, cards, err
}

// theContact is one the person sees, with its text.
func (s *Server) theContact(ctx context.Context, u *auth.User, id int64) (*contact, *vcard.Card, error) {
	var book int64
	var name string
	if err := s.DB.QueryRowContext(ctx, `SELECT book_id, name FROM contacts WHERE id = ?`, id).Scan(&book, &name); err != nil {
		return nil, nil, bookShelf.notFound
	}
	b, err := s.fromShelf(ctx, bookShelf, u, book)
	if err != nil {
		return nil, nil, err
	}
	o, err := s.calObject(ctx, b, name)
	if err != nil {
		return nil, nil, err
	}
	card, err := vcard.Parse(o.Data)
	if err != nil {
		return nil, nil, errors.New("a contact as saved can't be read")
	}
	return &contact{ID: id, Book: book, ETag: o.ETag, Name: name, uid: o.UID, in: b, Info: card.Info()}, card, nil
}

func (s *Server) putCard(ctx context.Context, b *calendar, name string, card *vcard.Card, opts calPutOpts) (string, error) {
	etag, _, err := s.calPut(ctx, b, name, card.Encode(), opts)
	return etag, err
}

// contactInput is a contact as it should be: all of it.
type contactInput struct {
	vcard.Info
	Book   int64    `json:"book"` // 0: where it is, or the person's first
	ETag   string   `json:"etag"`
	Groups []string `json:"groups"`
}

// saveContact makes a contact (id 0), or changes one.
func (s *Server) saveContact(ctx context.Context, u *auth.User, id int64, in contactInput) (int64, error) {
	now := time.Now()
	var is *contact
	var card *vcard.Card
	var err error
	if id > 0 {
		if is, card, err = s.theContact(ctx, u, id); err != nil {
			return 0, err
		}
		if in.ETag != "" && in.ETag != is.ETag {
			return 0, bookShelf.changed
		}
		if !is.in.writable() {
			return 0, bookShelf.readOnly
		}
	} else {
		uid := newEventUID()
		card = vcard.New(uid)
		is = &contact{Name: uid + ".vcf", uid: uid}
	}
	to := is.in
	if to == nil || in.Book > 0 && in.Book != to.ID {
		books, err := s.shelved(ctx, bookShelf, u)
		if err != nil {
			return 0, err
		}
		i := slices.IndexFunc(books, func(b calendar) bool { return b.ID == in.Book || in.Book == 0 && b.writable() })
		if i < 0 {
			return 0, bookShelf.notFound
		}
		to = &books[i]
	}
	if !to.writable() {
		return 0, bookShelf.readOnly
	}
	// Those that are contacts of their own (an iPhone's), and the rest.
	_, groups, err := s.contactsIn(ctx, []calendar{*to})
	if err != nil {
		return 0, err
	}
	in.Info.Tags = slices.DeleteFunc(slices.Clone(in.Groups), func(g string) bool {
		return slices.ContainsFunc(groups, func(c contact) bool { return c.Info.Name == g })
	})
	if err := card.Apply(in.Info, now); err != nil {
		return 0, &calError{code: http.StatusBadRequest, msg: err.Error()}
	}
	moved := is.in != nil && to.ID != is.in.ID
	opts := calPutOpts{ifMatch: is.ETag, ifNoneMatch: id == 0}
	if moved {
		opts = calPutOpts{ifNoneMatch: true}
	}
	if _, err := s.putCard(ctx, to, is.Name, card, opts); err != nil {
		return 0, err
	}
	if moved {
		if err := s.calDeleteObject(ctx, is.in, is.Name, is.ETag); err != nil {
			s.calDeleteObject(ctx, to, is.Name, "")
			return 0, err
		}
	}
	for _, g := range groups {
		if err := s.setMember(ctx, to, g.Name, is.uid, slices.Contains(in.Groups, g.Info.Name), now); err != nil {
			return 0, err
		}
	}
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM contacts WHERE book_id = ? AND name = ?`, to.ID, is.Name).Scan(&id)
	return id, err
}

// setMember puts a contact in a group kept as a contact, or takes it out.
func (s *Server) setMember(ctx context.Context, b *calendar, group, uid string, in bool, now time.Time) error {
	o, err := s.calObject(ctx, b, group)
	if err != nil {
		return err
	}
	card, err := vcard.Parse(o.Data)
	if err != nil || !card.SetMember(uid, in, now) {
		return nil
	}
	_, err = s.putCard(ctx, b, group, card, calPutOpts{ifMatch: o.ETag})
	return err
}

func contactID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "contact"), 10, 64)
	if err != nil || id <= 0 {
		fail(w, http.StatusBadRequest, "bad id")
		return 0, false
	}
	return id, true
}

// ---- the page ----

type bookView struct {
	calendar
	Shares  []calShareView `json:"shares,omitempty"` // owner only
	CardDAV string         `json:"carddav"`
}

func (s *Server) contactsList(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r)
	books, list, cards, err := s.allContacts(r.Context(), u)
	if err != nil {
		calFail(w, err)
		return
	}
	base := s.publicBase(r)
	out := []bookView{}
	for _, b := range books {
		v := bookView{calendar: b, CardDAV: base + b.on.setHref(u.Username, b.homeSegment())}
		if b.Access == "owner" {
			v.Shares = s.calShares(r, &b)
		}
		out = append(out, v)
	}
	groups := []string{} // also those with nobody in them
	for _, g := range cards {
		if !slices.Contains(groups, g.Info.Name) {
			groups = append(groups, g.Info.Name)
		}
	}
	if list == nil {
		list = []contact{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"books": out, "contacts": list, "groups": groups, "carddav": base + carddavPrefix + "/", "username": u.Username, "apps": u.UsesApps()})
}

func (s *Server) contactSave(w http.ResponseWriter, r *http.Request) {
	var id int64
	if r.Method == http.MethodPut {
		var ok bool
		if id, ok = contactID(w, r); !ok {
			return
		}
	}
	var in contactInput
	if !readJSON(w, r, &in) {
		return
	}
	id, err := s.saveContact(r.Context(), userFrom(r), id, in)
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"id": id})
}

func (s *Server) contactDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := contactID(w, r)
	if !ok {
		return
	}
	c, _, err := s.theContact(r.Context(), userFrom(r), id)
	if err == nil {
		err = s.calDeleteObject(r.Context(), c.in, c.Name, r.URL.Query().Get("etag"))
	}
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) contactPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := contactID(w, r)
	if !ok {
		return
	}
	c, card, err := s.theContact(r.Context(), userFrom(r), id)
	if err != nil {
		calFail(w, err)
		return
	}
	kind, img := card.Photo()
	if kind == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", c.ETag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(img))
}

func (s *Server) contactPhotoSet(w http.ResponseWriter, r *http.Request) {
	id, ok := contactID(w, r)
	if !ok {
		return
	}
	var img []byte
	if r.Method == http.MethodPut {
		var err error
		if img, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxPhoto)); err != nil {
			fail(w, http.StatusRequestEntityTooLarge, "that picture is too big")
			return
		}
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(img))
		if err != nil || kind != "jpeg" || cfg.Width > photoPixels || cfg.Height > photoPixels {
			fail(w, http.StatusBadRequest, "send the picture as a JPEG")
			return
		}
	}
	c, card, err := s.theContact(r.Context(), userFrom(r), id)
	if err == nil {
		card.SetPhoto(img, time.Now())
		_, err = s.putCard(r.Context(), c.in, c.Name, card, calPutOpts{ifMatch: c.ETag})
	}
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) contactVCF(w http.ResponseWriter, r *http.Request) {
	id, ok := contactID(w, r)
	if !ok {
		return
	}
	c, _, err := s.theContact(r.Context(), userFrom(r), id)
	if err != nil {
		calFail(w, err)
		return
	}
	one := *c.in
	one.Name = c.Info.Name
	s.serveBookExport(w, r, &one, map[string]bool{c.Name: true})
}

// contactsGroup puts contacts in a group or takes them out. A group is there
// while someone is in it.
func (s *Server) contactsGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs   []int64 `json:"ids"`
		Group string  `json:"group"`
		In    bool    `json:"in"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Group = strings.TrimSpace(req.Group)
	if req.Group == "" || len(req.Group) > 200 || len(req.IDs) == 0 || len(req.IDs) > mostAtOnce {
		fail(w, http.StatusBadRequest, "choose contacts and a group")
		return
	}
	_, all, _, err := s.allContacts(r.Context(), userFrom(r))
	n := 0
	for _, c := range all {
		if err != nil {
			break
		}
		if !slices.Contains(req.IDs, c.ID) || slices.Contains(c.Groups, req.Group) == req.In {
			continue
		}
		groups := slices.DeleteFunc(slices.Clone(c.Groups), func(g string) bool { return g == req.Group })
		if req.In {
			groups = append(groups, req.Group)
		}
		_, err = s.saveContact(r.Context(), userFrom(r), c.ID, contactInput{Info: c.Info, ETag: c.ETag, Groups: groups})
		n++
	}
	if err != nil {
		calFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"n": n})
}

// ---- address books ----

func (s *Server) bookCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	b, err := s.calCreate(r.Context(), bookShelf, userFrom(r), req.Name, "", "", nil)
	if err != nil {
		calFail(w, err)
		return
	}
	s.auditSet(r, b, "created", "")
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) bookExport(w http.ResponseWriter, r *http.Request) {
	if b, ok := s.setFromURL(w, r, bookShelf); ok {
		s.serveBookExport(w, r, b, nil)
	}
}

// bookImport adds the contacts of a .vcf file. One that is there already (the
// same UID, or all the same) isn't added again.
func (s *Server) bookImport(w http.ResponseWriter, r *http.Request) {
	b, ok := s.setFromURL(w, r, bookShelf)
	if !ok {
		return
	}
	if !b.writable() {
		calFail(w, bookShelf.readOnly)
		return
	}
	text, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImport))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "that file is too big")
		return
	}
	cards, bad := vcard.ParseAll(string(text))
	if len(cards) == 0 {
		fail(w, http.StatusBadRequest, "there are no contacts in that file")
		return
	}
	have, groups, err := s.contactsIn(r.Context(), []calendar{*b})
	if err != nil {
		calFail(w, err)
		return
	}
	same := func(i vcard.Info) string {
		i.Photo, i.Tags = false, nil
		k, _ := json.Marshal(i)
		return string(k)
	}
	uids, says := map[string]bool{}, map[string]bool{}
	for _, c := range append(have, groups...) {
		uids[c.key()], says[same(c.Info)] = true, true
	}
	added, there := 0, 0
	for _, c := range cards {
		if uid := c.UID(); uid != "" && uids[vcard.Bare(uid)] || says[same(c.Info())] {
			there++
			continue
		}
		name := newEventUID()
		if c.UID() == "" {
			c.SetUID(name)
		}
		if _, err := s.putCard(r.Context(), b, name+".vcf", c, calPutOpts{ifNoneMatch: true}); err != nil {
			var no *calError
			if errors.As(err, &no) && no.code != http.StatusInsufficientStorage && no.code != http.StatusForbidden {
				bad++
				continue
			}
			calFail(w, err)
			return
		}
		uids[vcard.Bare(c.UID())], says[same(c.Info())] = true, true
		added++
	}
	s.audit(r, "contacts_imported", "", "", map[string]any{"contacts": b.Name, "n": added})
	writeJSON(w, http.StatusOK, map[string]int{"added": added, "there": there, "bad": bad})
}

// ---- two that are one ----

// foldText writes a text without capitals and accents, to compare by.
func foldText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(s))
}

// nameWords are the words of a name, to compare by.
func nameWords(name string) []string {
	w := strings.Fields(foldText(strings.NewReplacer(".", " ", ",", " ", "-", " ").Replace(name)))
	slices.Sort(w)
	return slices.Compact(w)
}

// alike tells whether one name holds all the words of the other.
func alike(a, b []string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	for _, w := range a {
		if !slices.Contains(b, w) {
			return false
		}
	}
	return len(a) > 0
}

// lookAlikes finds the contacts that seem to be one person: the same name, or
// the same phone or e-mail and names that don't say otherwise (a family may
// share a phone). Only those the person can change.
func (s *Server) lookAlikes(ctx context.Context, u *auth.User) ([][]contact, error) {
	_, all, _, err := s.allContacts(ctx, u)
	if err != nil {
		return nil, err
	}
	all = slices.DeleteFunc(all, func(c contact) bool { return !c.in.writable() })
	slices.SortFunc(all, func(a, b contact) int { return int(a.ID - b.ID) })
	rows, err := s.DB.QueryContext(ctx, `SELECT a, b FROM contacts_apart WHERE user_id = ?`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	apart := map[[2]string]bool{}
	for rows.Next() {
		var p [2]string
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, err
		}
		apart[p] = true
	}
	names := make([][]string, len(all))
	by := map[string][]int{}
	for i, c := range all {
		names[i] = nameWords(c.Info.Name)
		if len(names[i]) > 0 {
			by["n "+strings.Join(names[i], " ")] = append(by["n "+strings.Join(names[i], " ")], i)
		}
		for _, p := range c.Info.Phones {
			if k := vcard.PhoneKey(p.Value); len(k) >= 7 {
				by["p "+k] = append(by["p "+k], i)
			}
		}
		for _, e := range c.Info.Emails {
			k := "e " + strings.ToLower(e.Value)
			by[k] = append(by[k], i)
		}
	}
	in := make([]int, len(all)) // the first of those it goes with
	for i := range in {
		in[i] = i
	}
	var root func(i int) int
	root = func(i int) int {
		if in[i] != i {
			in[i] = root(in[i])
		}
		return in[i]
	}
	for k, l := range by {
		for x, i := range l[:min(len(l), 50)] {
			for _, j := range l[x+1 : min(len(l), 50)] {
				if i != j && (k[0] == 'n' || alike(names[i], names[j])) && !apart[pair(&all[i], &all[j])] {
					a, b := root(i), root(j)
					in[max(a, b)] = min(a, b)
				}
			}
		}
	}
	sets := map[int][]contact{}
	for i := range all {
		sets[root(i)] = append(sets[root(i)], all[i])
	}
	out := [][]contact{}
	for i := range all {
		if l := sets[i]; len(l) > 1 {
			out = append(out, l)
		}
	}
	return out, nil
}

func pair(a, b *contact) [2]string {
	return [2]string{min(a.key(), b.key()), max(a.key(), b.key())}
}

func (s *Server) contactsDuplicates(w http.ResponseWriter, r *http.Request) {
	sets, err := s.lookAlikes(r.Context(), userFrom(r))
	if err != nil {
		calFail(w, err)
		return
	}
	out := [][]int64{}
	for _, l := range sets {
		ids := []int64{}
		for _, c := range l {
			ids = append(ids, c.ID)
		}
		out = append(out, ids)
	}
	writeJSON(w, http.StatusOK, out)
}

// readContacts reads the ids of a request, and finds them.
func (s *Server) readContacts(w http.ResponseWriter, r *http.Request) ([]*contact, []*vcard.Card, bool) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if !readJSON(w, r, &req) {
		return nil, nil, false
	}
	l, cards, err := s.theseContacts(r.Context(), userFrom(r), req.IDs)
	if err != nil {
		calFail(w, err)
		return nil, nil, false
	}
	return l, cards, true
}

func (s *Server) theseContacts(ctx context.Context, u *auth.User, ids []int64) (l []*contact, cards []*vcard.Card, err error) {
	if slices.Sort(ids); len(slices.Compact(slices.Clone(ids))) != len(ids) || len(ids) < 2 || len(ids) > 50 {
		return nil, nil, &calError{code: http.StatusBadRequest, msg: "choose 2 to 50 contacts"}
	}
	for _, id := range ids {
		c, card, err := s.theContact(ctx, u, id)
		if err != nil {
			return nil, nil, err
		}
		if !c.in.writable() {
			return nil, nil, bookShelf.readOnly
		}
		l, cards = append(l, c), append(cards, card)
	}
	return l, cards, nil
}

func (s *Server) contactsApart(w http.ResponseWriter, r *http.Request) {
	l, _, ok := s.readContacts(w, r)
	if !ok {
		return
	}
	for i := range l {
		for j := range l[:i] {
			p := pair(l[i], l[j])
			if _, err := s.DB.ExecContext(r.Context(), `INSERT OR IGNORE INTO contacts_apart(user_id, a, b) VALUES (?, ?, ?)`, userFrom(r).ID, p[0], p[1]); err != nil {
				failErr(w, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// fullest is which of some contacts says the most: the others go into it.
func fullest(l []*contact) int {
	best, most := 0, -1
	for i, c := range l {
		n := len(c.Info.Phones) + len(c.Info.Emails) + len(c.Info.Addresses) + len(nameWords(c.Info.Name))
		for _, has := range []bool{c.Info.Photo, c.Info.Org != "", c.Info.Birthday != "", c.Info.Note != ""} {
			if has {
				n++
			}
		}
		if n > most {
			best, most = i, n
		}
	}
	return best
}

// merge makes one contact of several, which were as they are in l. The one
// kept is written before the others go: if it stops halfway nothing is lost.
func (s *Server) mergeContacts(ctx context.Context, l []*contact, cards []*vcard.Card) (*contact, error) {
	now, k := time.Now(), fullest(l)
	into, card := l[k], cards[k]
	for i, o := range cards {
		if i != k {
			card.Merge(o, now)
		}
	}
	etag, err := s.putCard(ctx, into.in, into.Name, card, calPutOpts{ifMatch: into.ETag})
	if err != nil {
		return nil, err
	}
	into.ETag = etag
	for i, o := range l {
		if i == k {
			continue
		}
		_, groups, err := s.contactsIn(ctx, []calendar{*into.in})
		if err != nil {
			return nil, err
		}
		for _, g := range groups { // the one kept takes its place
			if slices.Contains(g.Info.Members, o.key()) {
				if err := errors.Join(s.setMember(ctx, into.in, g.Name, into.uid, true, now), s.setMember(ctx, into.in, g.Name, o.uid, false, now)); err != nil {
					return nil, err
				}
			}
		}
		if err := s.calDeleteObject(ctx, o.in, o.Name, o.ETag); err != nil {
			return nil, err
		}
	}
	return into, nil
}

func (s *Server) contactsMerge(w http.ResponseWriter, r *http.Request) {
	l, cards, ok := s.readContacts(w, r)
	if !ok {
		return
	}
	c, err := s.mergeContacts(r.Context(), l, cards)
	if err != nil {
		calFail(w, err)
		return
	}
	s.audit(r, "contacts_merged", "", "", map[string]any{"contacts": c.in.Name, "n": len(l)})
	writeJSON(w, http.StatusOK, map[string]int64{"id": c.ID})
}

// ---- birthdays ----

// bornOn is a contact's birthday in a year: the day, and how old they get (0:
// not known). Who was born on a 29th of February has it on the 28th between.
func bornOn(birthday string, year int) (day time.Time, age int, ok bool) {
	rest, short := strings.CutPrefix(birthday, "--")
	if short {
		rest = "2000-" + rest
	}
	t, err := time.Parse(time.DateOnly, rest)
	if err != nil || !short && t.Year() > year {
		return day, 0, false
	}
	day = time.Date(year, t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	if day.Month() != t.Month() {
		day = time.Date(year, 2, 28, 0, 0, 0, 0, time.UTC)
	}
	if !short {
		age = year - t.Year()
	}
	return day, age, true
}
