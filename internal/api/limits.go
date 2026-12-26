package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Limits an admin sets on a person or, as defaults for its members, on a
// group. A field left out (nil) is not set there:
//
//   - a person's own value wins;
//   - otherwise the most generous value among their groups applies;
//   - otherwise there is no limit (and sharing is allowed).
//
// Admins only get the limits set on them directly, and never lose sharing:
// a group default can't slow down or lock out the people who manage Browsy.
type Limits struct {
	Quota        *int64 `json:"quota,omitempty"`        // bytes their home folder may use; 0 = no limit
	MaxFile      *int64 `json:"maxFile,omitempty"`      // largest file they may upload or make, bytes; 0 = any
	RateDown     *int64 `json:"rateDown,omitempty"`     // download speed, bytes a second; 0 = any
	RateUp       *int64 `json:"rateUp,omitempty"`       // upload speed, bytes a second; 0 = any
	SharePeople  *bool  `json:"sharePeople,omitempty"`  // may share with people and groups
	ShareLinks   *bool  `json:"shareLinks,omitempty"`   // may make public share links
	LinkPassword *bool  `json:"linkPassword,omitempty"` // their share links need a password
	LinkMaxDays  *int64 `json:"linkMaxDays,omitempty"`  // their share links expire within this many days; 0 = any
}

// Effective is what applies to a person, with where each value came from.
type Effective struct {
	Quota        int64             `json:"quota"`
	MaxFile      int64             `json:"maxFile"`
	RateDown     int64             `json:"rateDown"`
	RateUp       int64             `json:"rateUp"`
	SharePeople  bool              `json:"sharePeople"`
	ShareLinks   bool              `json:"shareLinks"`
	LinkPassword bool              `json:"linkPassword"`
	LinkMaxDays  int64             `json:"linkMaxDays"`
	From         map[string]string `json:"from"` // field → "" (their own) or the group's name; absent = default
}

func parseLimits(s string) Limits {
	var l Limits
	if s != "" {
		_ = json.Unmarshal([]byte(s), &l)
	}
	return l
}

func (l Limits) json() string {
	b, _ := json.Marshal(l)
	return string(b)
}

// validate refuses negative sizes and speeds.
func (l Limits) validate() error {
	for _, v := range []*int64{l.Quota, l.MaxFile, l.RateDown, l.RateUp, l.LinkMaxDays} {
		if v != nil && *v < 0 {
			return errors.New("limits can't be negative")
		}
	}
	if l.LinkMaxDays != nil && *l.LinkMaxDays > 36500 {
		return errors.New("links can last at most 100 years")
	}
	return nil
}

// merge applies an update: a field sent replaces the one stored; clear
// lists fields to unset (back to the groups' value).
func (l Limits) merge(up Limits, clear []string) Limits {
	set := func(dst **int64, v *int64) {
		if v != nil {
			*dst = v
		}
	}
	setB := func(dst **bool, v *bool) {
		if v != nil {
			*dst = v
		}
	}
	set(&l.Quota, up.Quota)
	set(&l.MaxFile, up.MaxFile)
	set(&l.RateDown, up.RateDown)
	set(&l.RateUp, up.RateUp)
	setB(&l.SharePeople, up.SharePeople)
	setB(&l.ShareLinks, up.ShareLinks)
	setB(&l.LinkPassword, up.LinkPassword)
	set(&l.LinkMaxDays, up.LinkMaxDays)
	for _, f := range clear {
		switch f {
		case "quota":
			l.Quota = nil
		case "maxFile":
			l.MaxFile = nil
		case "rateDown":
			l.RateDown = nil
		case "rateUp":
			l.RateUp = nil
		case "sharePeople":
			l.SharePeople = nil
		case "shareLinks":
			l.ShareLinks = nil
		case "linkPassword":
			l.LinkPassword = nil
		case "linkMaxDays":
			l.LinkMaxDays = nil
		}
	}
	return l
}

// limitsUpdate is how the admin API takes limits: the fields to set, and
// the fields to unset.
type limitsUpdate struct {
	Set   Limits   `json:"set"`
	Clear []string `json:"clear"`
}

// roomier is the more generous of two sizes where 0 means no limit.
func roomier(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	return max(a, b)
}

// resolve combines a person's own limits with their groups'.
func resolve(own Limits, admin bool, groups []namedLimits) Effective {
	e := Effective{SharePeople: true, ShareLinks: true, From: map[string]string{}}
	num := func(key string, mine *int64, pick func(Limits) *int64, dst *int64) {
		if mine != nil {
			*dst, e.From[key] = *mine, ""
			return
		}
		if admin {
			return
		}
		found := false
		for _, g := range groups {
			v := pick(g.Limits)
			if v == nil {
				continue
			}
			if !found {
				*dst, e.From[key], found = *v, g.Name, true
			} else if r := roomier(*dst, *v); r != *dst {
				*dst, e.From[key] = r, g.Name
			}
		}
	}
	// generous: true wins for permissions; for "needs a password", false wins.
	flag := func(key string, mine *bool, pick func(Limits) *bool, dst *bool, generous bool) {
		if mine != nil {
			*dst, e.From[key] = *mine, ""
			return
		}
		found := false
		for _, g := range groups {
			v := pick(g.Limits)
			if v == nil {
				continue
			}
			if !found {
				*dst, e.From[key], found = *v, g.Name, true
			} else if *v == generous && *dst != generous {
				*dst, e.From[key] = *v, g.Name
			}
		}
	}
	num("quota", own.Quota, func(l Limits) *int64 { return l.Quota }, &e.Quota)
	num("maxFile", own.MaxFile, func(l Limits) *int64 { return l.MaxFile }, &e.MaxFile)
	num("rateDown", own.RateDown, func(l Limits) *int64 { return l.RateDown }, &e.RateDown)
	num("rateUp", own.RateUp, func(l Limits) *int64 { return l.RateUp }, &e.RateUp)
	if admin {
		// Admins can always share; their own link rules don't bind them either.
		return e
	}
	flag("sharePeople", own.SharePeople, func(l Limits) *bool { return l.SharePeople }, &e.SharePeople, true)
	flag("shareLinks", own.ShareLinks, func(l Limits) *bool { return l.ShareLinks }, &e.ShareLinks, true)
	flag("linkPassword", own.LinkPassword, func(l Limits) *bool { return l.LinkPassword }, &e.LinkPassword, false)
	num("linkMaxDays", own.LinkMaxDays, func(l Limits) *int64 { return l.LinkMaxDays }, &e.LinkMaxDays)
	return e
}

type namedLimits struct {
	Name   string
	Limits Limits
}

type limitsEntry struct {
	gen int64
	at  time.Time
	eff Effective
}

// limitsFor is what applies to a person. Kept for a few seconds; a change
// to anyone's limits or groups drops it (permsChanged).
func (s *Server) limitsFor(ctx context.Context, uid int64) Effective {
	gen := atomic.LoadInt64(&s.permsGen)
	if v, ok := s.limitsCache.Load(uid); ok {
		e := v.(*limitsEntry)
		if e.gen == gen && time.Since(e.at) < 5*time.Second {
			return e.eff
		}
	}
	var own, role string
	if err := s.DB.QueryRowContext(ctx, `SELECT limits, role FROM users WHERE id = ?`, uid).Scan(&own, &role); err != nil {
		return resolve(Limits{}, false, nil)
	}
	var groups []namedLimits
	if rows, err := s.DB.QueryContext(ctx, `SELECT g.name, g.limits FROM groups g JOIN group_members m ON m.group_id = g.id
		WHERE m.user_id = ? AND g.limits != '{}' ORDER BY g.name`, uid); err == nil {
		for rows.Next() {
			var n, l string
			if rows.Scan(&n, &l) == nil {
				groups = append(groups, namedLimits{n, parseLimits(l)})
			}
		}
		rows.Close()
	}
	eff := resolve(parseLimits(own), role == "admin", groups)
	s.limitsCache.Store(uid, &limitsEntry{gen: gen, at: time.Now(), eff: eff})
	return eff
}

func (s *Server) myLimits(r *http.Request) Effective {
	return s.limitsFor(r.Context(), userFrom(r).ID)
}

// ---- the largest file ----

// sizeError: a file is bigger than the person may upload or make.
type sizeError struct{ Max int64 }

func (e *sizeError) Error() string {
	return fmt.Sprintf("files can be at most %s for you", humanBytes(e.Max))
}

// checkFileSize refuses a file of n bytes over the person's largest-file
// limit (nil when it fits or there is none).
func (s *Server) checkFileSize(ctx context.Context, u *auth.User, n int64) error {
	if m := s.limitsFor(ctx, u.ID).MaxFile; m > 0 && n > m {
		return &sizeError{m}
	}
	return nil
}

// fileRoom is how many bytes one file of theirs may hold; -1 = any.
func (s *Server) fileRoom(ctx context.Context, u *auth.User) int64 {
	if m := s.limitsFor(ctx, u.ID).MaxFile; m > 0 {
		return m
	}
	return -1
}

// checkWrite is checkFileSize and checkQuota for n new bytes at rel.
func (s *Server) checkWrite(ctx context.Context, u *auth.User, disk, rel string, n int64) error {
	if err := s.checkFileSize(ctx, u, n); err != nil {
		return err
	}
	return s.checkQuota(ctx, u, disk, rel, n)
}

// writeRoom is how many bytes one file written at rel may hold, by both the
// owner's space limit and the writer's largest-file limit (-1: any), with
// the error to give past it.
func (s *Server) writeRoom(ctx context.Context, u *auth.User, disk, rel string) (int64, error) {
	room, qe := s.quotaRoom(ctx, u, disk, rel)
	if fr := s.fileRoom(ctx, u); fr >= 0 && (room < 0 || fr < room) {
		return fr, &sizeError{fr}
	}
	if room < 0 {
		return -1, nil
	}
	return room, qe
}

// limitStatus is the HTTP status for a write refused by a limit: 507 for
// space, 413 for a file too big; 0 for any other error.
func limitStatus(err error) int {
	var se *sizeError
	if errors.As(err, &se) {
		return http.StatusRequestEntityTooLarge
	}
	if _, ok := isQuota(err); ok {
		return http.StatusInsufficientStorage
	}
	return 0
}

// drainRefused reads (and drops) what is left of an upload refused by a
// limit. The client is still sending it: answering without reading closes
// the connection, and the Nextcloud client then sees "connection closed"
// (and tries again) instead of "not enough space" or "file too big".
func drainRefused(r *http.Request) {
	if r.Body != nil {
		io.Copy(io.Discard, io.LimitReader(r.Body, 4<<30))
	}
}

// ---- share link rules ----

// checkLinkRules applies the person's share link rules to a link being
// made or changed. expires is the unix time it ends (0 = never); it may be
// set to the longest allowed when none was asked for.
func (s *Server) checkLinkRules(ctx context.Context, u *auth.User, hasPassword bool, expires *int64) error {
	l := s.limitsFor(ctx, u.ID)
	if !l.ShareLinks {
		return errLinksOff
	}
	if l.LinkPassword && !hasPassword {
		return errors.New("your share links need a password")
	}
	if l.LinkMaxDays > 0 {
		latest := time.Now().Add(time.Duration(l.LinkMaxDays) * 24 * time.Hour).Unix()
		if *expires == 0 {
			*expires = latest
		} else if *expires > latest+60 {
			return fmt.Errorf("your share links can last at most %d days", l.LinkMaxDays)
		}
	}
	return nil
}

// failLinkRule answers a share link refused by the person's rules.
func failLinkRule(w http.ResponseWriter, err error) {
	if errors.Is(err, errLinksOff) {
		fail(w, http.StatusForbidden, err.Error())
		return
	}
	fail(w, http.StatusBadRequest, err.Error())
}

// linkExpiry turns an expiry as stored (nil or unix seconds) into a number.
func linkExpiry(v any) int64 {
	if n, ok := v.(int64); ok {
		return n
	}
	return 0
}

// storedExpiry is linkExpiry the other way: 0 is stored as NULL.
func storedExpiry(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

var (
	errLinksOff  = errors.New("share links are turned off for you")
	errPeopleOff = errors.New("sharing with people is turned off for you")
)
