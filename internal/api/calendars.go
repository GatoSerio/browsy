package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Calendars: each person's own, kept in the database, synced with calendar
// apps over CalDAV (caldav.go) and shown in the web app (calendar_api.go).
// Address books (contacts.go) are kept the same way, by the same code: what
// is different between the two is in shelf.go.
// A calendar can be shared with people and groups, to look at or to change,
// and published read-only as an .ics subscription link.

const (
	calMaxPerOwner   = 50
	calMaxObjects    = 20000   // events and tasks in one calendar
	calMaxObjectSize = 1 << 20 // one event, with its changed occurrences and alarms
	calMaxShares     = 100
	calMaxTombstones = 5000      // deletions remembered for apps that sync by token
	calSharedPrefix  = "shared-" // how a calendar shared with you is named in your CalDAV home
)

var calComponents = []string{"VEVENT", "VTODO"}

type calendar struct {
	ID          int64    `json:"id"`
	OwnerID     int64    `json:"ownerId"`
	Owner       string   `json:"owner"`
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Color       string   `json:"color"`
	Description string   `json:"description"`
	Order       int64    `json:"order"`
	Components  []string `json:"components"`
	Sync        int64    `json:"-"`
	SyncFloor   int64    `json:"-"`
	Access      string   `json:"access"` // owner, write or read

	on *shelf // calendars, or address books
}

func (c *calendar) writable() bool { return c.Access == "owner" || c.Access == "write" }

// homeSegment is the calendar's name in the CalDAV home of whoever sees it.
func (c *calendar) homeSegment() string {
	if c.Access == "owner" {
		return c.Slug
	}
	return calSharedPrefix + strconv.FormatInt(c.ID, 10)
}

type calError struct {
	code int
	msg  string
	cond xname // a DAV precondition element, when one applies
}

func (e *calError) Error() string { return e.msg }

var (
	errCalNotFound = &calError{code: http.StatusNotFound, msg: "no such calendar or event"}
	errCalReadOnly = &calError{code: http.StatusForbidden, msg: "this calendar is shared with you to look at only"}
	errCalOwner    = &calError{code: http.StatusForbidden, msg: "only the calendar's owner can do that"}
	errCalChanged  = &calError{code: http.StatusPreconditionFailed, msg: "the event was changed meanwhile: reload it"}
	errCalExists   = &calError{code: http.StatusPreconditionFailed, msg: "an event with that name exists"}
	errCalTooOld   = &calError{code: http.StatusForbidden, msg: "sync token too old", cond: xname{nsDAV, "valid-sync-token"}}
)

func calErrCode(err error) (int, string) {
	var ce *calError
	if errors.As(err, &ce) {
		return ce.code, ce.msg
	}
	return http.StatusInternalServerError, "something went wrong"
}

const calCols = `c.id, c.owner_id, u.username, c.slug, c.name, c.color, c.description, c.sort_order, c.components, c.sync, c.sync_floor`

func scanCal(sc interface{ Scan(...any) error }, c *calendar) error {
	var comps string
	if err := sc.Scan(&c.ID, &c.OwnerID, &c.Owner, &c.Slug, &c.Name, &c.Color, &c.Description, &c.Order, &comps, &c.Sync, &c.SyncFloor); err != nil {
		return err
	}
	c.Components = strings.Split(comps, ",")
	return nil
}

// calendars lists what u sees: their own (making the first one when there
// is none) and those shared with them, by a person or a group, with the
// most access any share gives.
func (s *Server) calendars(ctx context.Context, u *auth.User) ([]calendar, error) {
	return s.shelved(ctx, calendarShelf, u)
}

func (s *Server) shelved(ctx context.Context, on *shelf, u *auth.User) ([]calendar, error) {
	if err := s.calEnsureDefault(ctx, on, u); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, on.sql(`SELECT `+calCols+`, CASE WHEN c.owner_id = ? THEN 'owner' ELSE
			(SELECT MAX(sh.access) FROM {shares} sh WHERE sh.{id} = c.id AND
				(sh.user_id = ? OR sh.group_id IN (SELECT group_id FROM group_members WHERE user_id = ?))) END AS access
		FROM {sets} c JOIN users u ON u.id = c.owner_id
		WHERE (c.owner_id = ? OR EXISTS (SELECT 1 FROM {shares} sh WHERE sh.{id} = c.id AND
				(sh.user_id = ? OR sh.group_id IN (SELECT group_id FROM group_members WHERE user_id = ?))))
			AND (c.owner_id = ? OR `+auth.Active("u")+`)
		ORDER BY c.owner_id != ?, c.sort_order, c.name COLLATE NOCASE, c.id`),
		u.ID, u.ID, u.ID, u.ID, u.ID, u.ID, u.ID, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []calendar{}
	for rows.Next() {
		c := calendar{on: on}
		var comps string
		if err := rows.Scan(&c.ID, &c.OwnerID, &c.Owner, &c.Slug, &c.Name, &c.Color, &c.Description, &c.Order, &comps, &c.Sync, &c.SyncFloor, &c.Access); err != nil {
			return nil, err
		}
		c.Components = strings.Split(comps, ",")
		// MAX over 'read' and 'write' is 'write'.
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A share stops when its owner may no longer share with people, as
	// shared folders do.
	kept := out[:0]
	may := map[int64]bool{}
	for _, c := range out {
		if c.Access != "owner" {
			ok, seen := may[c.OwnerID]
			if !seen {
				ok = s.limitsFor(ctx, c.OwnerID).SharePeople
				may[c.OwnerID] = ok
			}
			if !ok {
				continue
			}
		}
		kept = append(kept, c)
	}
	return kept, nil
}

// calendar is one calendar u can see, by id.
func (s *Server) calendar(ctx context.Context, u *auth.User, id int64) (*calendar, error) {
	return s.fromShelf(ctx, calendarShelf, u, id)
}

func (s *Server) fromShelf(ctx context.Context, on *shelf, u *auth.User, id int64) (*calendar, error) {
	all, err := s.shelved(ctx, on, u)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, on.notFound
}

// setInHome is the calendar or address book named seg in u's DAV home.
func (s *Server) setInHome(ctx context.Context, on *shelf, u *auth.User, seg string) (*calendar, error) {
	all, err := s.shelved(ctx, on, u)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].homeSegment() == seg {
			return &all[i], nil
		}
	}
	return nil, on.notFound
}

func (s *Server) calEnsureDefault(ctx context.Context, on *shelf, u *auth.User) error {
	var n int
	if err := s.DB.QueryRowContext(ctx, on.sql(`SELECT COUNT(*) FROM {sets} WHERE owner_id = ? AND instr(components, ?) > 0`), u.ID, on.parts[0]).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := s.calCreate(ctx, on, u, on.first, "#0ea5e9", "", nil)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return nil // made by a request at the same moment
	}
	return err
}

var calSlugRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+-]{0,99}$`)
var calColorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$`)

// calSlugFrom makes an address name from a calendar's name.
func calSlugFrom(name, without string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		s = without
	}
	return s
}

func (on *shelf) cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 100 || strings.ContainsAny(name, "\r\n\x00") {
		return "", &calError{code: http.StatusBadRequest, msg: "give the " + on.set + " a name of up to 100 characters"}
	}
	return name, nil
}

// calCreate makes a calendar owned by u. slug "": one is made from the name.
// parts is what it may hold; nil: all that can be.
func (s *Server) calCreate(ctx context.Context, on *shelf, u *auth.User, name, color, slug string, parts []string) (*calendar, error) {
	if parts == nil {
		parts = on.parts
	}
	name, err := on.cleanName(name)
	if err != nil {
		return nil, err
	}
	if color != "" && !calColorRe.MatchString(color) {
		return nil, &calError{code: http.StatusBadRequest, msg: "a colour is written #rrggbb"}
	}
	if slug != "" && (!calSlugRe.MatchString(slug) || strings.HasPrefix(strings.ToLower(slug), calSharedPrefix)) {
		return nil, &calError{code: http.StatusForbidden, msg: on.a + " can't have that address"}
	}
	var n int
	if err := s.DB.QueryRowContext(ctx, on.sql(`SELECT COUNT(*) FROM {sets} WHERE owner_id = ?`), u.ID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= calMaxPerOwner {
		return nil, &calError{code: http.StatusInsufficientStorage, msg: fmt.Sprintf("you have the most %ss one person can have (%d)", on.set, calMaxPerOwner)}
	}
	base, fixed := slug, slug != ""
	if !fixed {
		base = calSlugFrom(name, on.slug)
	}
	slug = base
	for i := 2; ; i++ {
		var taken int
		s.DB.QueryRowContext(ctx, on.sql(`SELECT COUNT(*) FROM {sets} WHERE owner_id = ? AND slug = ?`), u.ID, slug).Scan(&taken)
		if taken == 0 {
			break
		}
		if fixed {
			return nil, &calError{code: http.StatusMethodNotAllowed, msg: on.a + " with that address exists"}
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}
	res, err := s.DB.ExecContext(ctx, on.sql(`INSERT INTO {sets} (owner_id, slug, name, color, sort_order, components, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		u.ID, slug, name, color, n, strings.Join(parts, ","), time.Now().Unix())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &calendar{ID: id, OwnerID: u.ID, Owner: u.Username, Slug: slug, Name: name, Color: color,
		Order: int64(n), Components: parts, Sync: 1, Access: "owner", on: on}, nil
}

// calUpdate changes a calendar's name, colour, description or order.
func (s *Server) calUpdate(ctx context.Context, c *calendar, name, color, desc *string, order *int64) error {
	if c.Access != "owner" {
		return c.on.owner
	}
	if name != nil {
		n, err := c.on.cleanName(*name)
		if err != nil {
			return err
		}
		c.Name = n
	}
	if color != nil {
		if *color != "" && !calColorRe.MatchString(*color) {
			return &calError{code: http.StatusBadRequest, msg: "a colour is written #rrggbb"}
		}
		c.Color = *color
	}
	if desc != nil {
		if len(*desc) > 2000 {
			return &calError{code: http.StatusBadRequest, msg: "the description is too long"}
		}
		c.Description = *desc
	}
	if order != nil {
		c.Order = max(0, min(*order, 1000))
	}
	// Apps compare the sync token to notice changes, names and colours too.
	_, err := s.DB.ExecContext(ctx, c.on.sql(`UPDATE {sets} SET name = ?, color = ?, description = ?, sort_order = ?, sync = sync + 1 WHERE id = ?`),
		c.Name, c.Color, c.Description, c.Order, c.ID)
	return err
}

func (s *Server) calDelete(ctx context.Context, c *calendar) error {
	if c.Access != "owner" {
		return c.on.owner
	}
	_, err := s.DB.ExecContext(ctx, c.on.sql(`DELETE FROM {sets} WHERE id = ?`), c.ID)
	return err
}

type calObject struct {
	Name      string    `json:"name"`
	UID       string    `json:"uid"`
	Component string    `json:"component"`
	ETag      string    `json:"etag"`
	Data      string    `json:"data,omitempty"`
	Modified  time.Time `json:"modified"`
}

func calETag(data string) string {
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:16])
}

// validObjectName: what apps name events ("<uuid>.ics"), never a path.
func validObjectName(n string) bool {
	if n == "" || len(n) > 255 || n[0] == '.' || !utf8.ValidString(n) {
		return false
	}
	for _, r := range n {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

// calObjects lists a calendar's events, with their text when withData,
// only those that may fall between from and to when given.
func (s *Server) calObjects(ctx context.Context, c *calendar, from, to *time.Time, withData bool) ([]calObject, error) {
	q := `SELECT name, uid, component, etag, modified, ` + map[bool]string{true: "data", false: "''"}[withData] + c.on.sql(` FROM {items} WHERE {id} = ?`)
	args := []any{c.ID}
	if from != nil {
		q += ` AND (range_end IS NULL OR range_end >= ?)`
		args = append(args, from.Unix())
	}
	if to != nil {
		q += ` AND (range_start IS NULL OR range_start <= ?)`
		args = append(args, to.Unix())
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []calObject{}
	for rows.Next() {
		var o calObject
		var mod int64
		if err := rows.Scan(&o.Name, &o.UID, &o.Component, &o.ETag, &mod, &o.Data); err != nil {
			return nil, err
		}
		o.Modified = time.Unix(mod, 0)
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Server) calObject(ctx context.Context, c *calendar, name string) (*calObject, error) {
	var o calObject
	var mod int64
	err := s.DB.QueryRowContext(ctx, c.on.sql(`SELECT name, uid, component, etag, modified, data FROM {items} WHERE {id} = ? AND name = ?`), c.ID, name).
		Scan(&o.Name, &o.UID, &o.Component, &o.ETag, &mod, &o.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, c.on.notFound
	}
	if err != nil {
		return nil, err
	}
	o.Modified = time.Unix(mod, 0)
	return &o, nil
}

// calPutOpts are an upload's conditions: ifMatch the ETag it replaces,
// ifNoneMatch "*" when it must be new.
type calPutOpts struct {
	ifMatch     string
	ifNoneMatch bool
}

// calPut stores an event as text. created: it is new.
func (s *Server) calPut(ctx context.Context, c *calendar, name, data string, opts calPutOpts) (etag string, created bool, err error) {
	if !c.writable() {
		return "", false, c.on.readOnly
	}
	if !validObjectName(name) {
		return "", false, &calError{code: http.StatusForbidden, msg: c.on.an + " can't have that name"}
	}
	if len(data) > calMaxObjectSize {
		return "", false, &calError{code: http.StatusRequestEntityTooLarge, msg: "the " + c.on.item + " is too big", cond: xname{c.on.ns, "max-resource-size"}}
	}
	if !utf8.ValidString(data) {
		return "", false, &calError{code: http.StatusUnsupportedMediaType, msg: c.on.an + " must be UTF-8 text", cond: xname{c.on.ns, c.on.badText}}
	}
	obj, err := c.on.read(c, name, data)
	if err != nil {
		return "", false, err
	}
	etag = calETag(data)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback()
	var oldETag, oldUID string
	err = tx.QueryRowContext(ctx, c.on.sql(`SELECT etag, uid FROM {items} WHERE {id} = ? AND name = ?`), c.ID, name).Scan(&oldETag, &oldUID)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	switch {
	case opts.ifNoneMatch && exists:
		return "", false, c.on.exists
	case opts.ifMatch != "" && (!exists || (opts.ifMatch != "*" && strings.Trim(opts.ifMatch, `"`) != oldETag)):
		return "", false, c.on.changed
	}
	var other string
	if tx.QueryRowContext(ctx, c.on.sql(`SELECT name FROM {items} WHERE {id} = ? AND uid = ? AND name != ?`), c.ID, obj.uid, name).Scan(&other) == nil {
		return "", false, &calError{code: http.StatusForbidden, msg: "another " + c.on.item + " in this " + c.on.set + " has the same UID", cond: xname{c.on.ns, "no-uid-conflict"}}
	}
	if !exists {
		var n int
		tx.QueryRowContext(ctx, c.on.sql(`SELECT COUNT(*) FROM {items} WHERE {id} = ?`), c.ID).Scan(&n)
		if n >= calMaxObjects {
			return "", false, &calError{code: http.StatusInsufficientStorage, msg: fmt.Sprintf("%s holds at most %d %ss", c.on.a, calMaxObjects, c.on.item)}
		}
	}
	var sync int64
	if err := tx.QueryRowContext(ctx, c.on.sql(`UPDATE {sets} SET sync = sync + 1 WHERE id = ? RETURNING sync`), c.ID).Scan(&sync); err != nil {
		return "", false, err
	}
	now := time.Now().Unix()
	if exists {
		q := `UPDATE {items} SET uid = ?, component = ?, data = ?, etag = ?, modified = ?, sync = ?`
		for _, col := range c.on.more {
			q += ", " + col + " = ?"
		}
		args := append([]any{obj.uid, obj.part, data, etag, now, sync}, obj.more...)
		_, err = tx.ExecContext(ctx, c.on.sql(q+` WHERE {id} = ? AND name = ?`), append(args, c.ID, name)...)
	} else {
		q, marks := `INSERT INTO {items} ({id}, name, uid, component, data, etag, modified, sync`, `?, ?, ?, ?, ?, ?, ?, ?`
		for _, col := range c.on.more {
			q, marks = q+", "+col, marks+", ?"
		}
		_, err = tx.ExecContext(ctx, c.on.sql(q+`) VALUES (`+marks+`)`), append([]any{c.ID, name, obj.uid, obj.part, data, etag, now, sync}, obj.more...)...)
	}
	if err != nil {
		return "", false, err
	}
	tx.ExecContext(ctx, c.on.sql(`DELETE FROM {tombs} WHERE {id} = ? AND name = ?`), c.ID, name)
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	return etag, !exists, nil
}

// calDeleteObject removes an event, leaving a note for apps that sync by token.
func (s *Server) calDeleteObject(ctx context.Context, c *calendar, name, ifMatch string) error {
	if !c.writable() {
		return c.on.readOnly
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var etag string
	if err := tx.QueryRowContext(ctx, c.on.sql(`SELECT etag FROM {items} WHERE {id} = ? AND name = ?`), c.ID, name).Scan(&etag); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c.on.notFound
		}
		return err
	}
	if ifMatch != "" && ifMatch != "*" && strings.Trim(ifMatch, `"`) != etag {
		return c.on.changed
	}
	var sync int64
	if err := tx.QueryRowContext(ctx, c.on.sql(`UPDATE {sets} SET sync = sync + 1 WHERE id = ? RETURNING sync`), c.ID).Scan(&sync); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, c.on.sql(`DELETE FROM {items} WHERE {id} = ? AND name = ?`), c.ID, name); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, c.on.sql(`INSERT OR REPLACE INTO {tombs} ({id}, name, sync) VALUES (?, ?, ?)`), c.ID, name, sync); err != nil {
		return err
	}
	// Remember a bounded number of deletions: past that, the oldest are
	// forgotten and tokens from before them make the app start over.
	var n int64
	tx.QueryRowContext(ctx, c.on.sql(`SELECT COUNT(*) FROM {tombs} WHERE {id} = ?`), c.ID).Scan(&n)
	if n > calMaxTombstones {
		var cut int64
		tx.QueryRowContext(ctx, c.on.sql(`SELECT sync FROM {tombs} WHERE {id} = ? ORDER BY sync LIMIT 1 OFFSET ?`), c.ID, n-calMaxTombstones/2).Scan(&cut)
		tx.ExecContext(ctx, c.on.sql(`DELETE FROM {tombs} WHERE {id} = ? AND sync < ?`), c.ID, cut)
		tx.ExecContext(ctx, c.on.sql(`UPDATE {sets} SET sync_floor = MAX(sync_floor, ?) WHERE id = ?`), cut, c.ID)
	}
	return tx.Commit()
}

// calSyncToken is the calendar's sync token (a URI, as RFC 6578 wants).
func calSyncToken(c *calendar) string {
	return fmt.Sprintf("http://browsy.invalid/sync/%d-%d", c.ID, c.Sync)
}

// parseCalSyncToken reads a token for calendar c: 0 for "" (from the start).
func parseCalSyncToken(c *calendar, tok string) (int64, error) {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return 0, nil
	}
	rest, ok := strings.CutPrefix(tok, "http://browsy.invalid/sync/")
	if !ok {
		return 0, errCalTooOld
	}
	id, n, ok := strings.Cut(rest, "-")
	cid, err1 := strconv.ParseInt(id, 10, 64)
	v, err2 := strconv.ParseInt(n, 10, 64)
	if !ok || err1 != nil || err2 != nil || cid != c.ID || v < c.SyncFloor || v > c.Sync {
		return 0, errCalTooOld
	}
	return v, nil
}

// calChanges is what changed after token since: events changed (or added)
// and names deleted.
func (s *Server) calChanges(ctx context.Context, c *calendar, since int64) (changed []calObject, deleted []string, err error) {
	rows, err := s.DB.QueryContext(ctx, c.on.sql(`SELECT name, etag, modified FROM {items} WHERE {id} = ? AND sync > ? ORDER BY sync`), c.ID, since)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var o calObject
		var mod int64
		if err := rows.Scan(&o.Name, &o.ETag, &mod); err != nil {
			rows.Close()
			return nil, nil, err
		}
		o.Modified = time.Unix(mod, 0)
		changed = append(changed, o)
	}
	rows.Close()
	if since == 0 {
		return changed, nil, nil
	}
	rows, err = s.DB.QueryContext(ctx, c.on.sql(`SELECT name FROM {tombs} WHERE {id} = ? AND sync > ? ORDER BY sync`), c.ID, since)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, nil, err
		}
		deleted = append(deleted, n)
	}
	return changed, deleted, rows.Err()
}
