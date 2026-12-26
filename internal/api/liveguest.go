package api

// Edit links: someone with the link to a text file, and no account, edits it
// live beside everyone else who has it open. They give a name, shown with
// their cursor as a guest. Their saves go under the link owner's account,
// with the guest's name in the activity log, and the owner's limits apply.
// The link lets them edit only while its owner may change the file.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/GatoSerio/browsy/internal/auth"
)

// canEditLink checks that a link to disk/rel may let people edit it: a
// text file the user may change. It answers when not.
func (s *Server) canEditLink(w http.ResponseWriter, r *http.Request, disk, rel, abs string) bool {
	if s.accessAt(userFrom(r), disk, rel) != Write {
		fail(w, http.StatusForbidden, "you can make edit links only to files you may change")
		return false
	}
	if _, _, err := readLiveText(abs); err != nil {
		fail(w, http.StatusBadRequest, "only text files (up to 2 MB) can be edited through a link")
		return false
	}
	return true
}

// linkEditable says whether a usable link (from liveShare) lets people edit now.
func (s *Server) linkEditable(sh *share) bool {
	return sh.CanEdit && !sh.IsDir && sh.owner != nil && s.accessAt(sh.owner, sh.Disk, sh.Path) == Write
}

// A guest's name and id travel in a header, signed so that no one can take
// another guest's place (or a name on another link).
const guestHeader = "X-Browsy-Guest"

func (s *Server) guestToken(sh *share, id int64, name string) string {
	return strconv.FormatInt(-id, 10) + "." + base64.RawURLEncoding.EncodeToString([]byte(name)) + "." + s.guestMAC(sh, id, name)
}

func (s *Server) guestMAC(sh *share, id int64, name string) string {
	m := hmac.New(sha256.New, s.shareSecret())
	m.Write([]byte("guest|" + strconv.FormatInt(sh.ID, 10) + "|" + strconv.FormatInt(id, 10) + "|" + name))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) guestFrom(r *http.Request, sh *share) (id int64, name string, ok bool) {
	parts := strings.Split(r.Header.Get(guestHeader), ".")
	if len(parts) != 3 {
		return 0, "", false
	}
	n, err := strconv.ParseInt(parts[0], 10, 64)
	b, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || err2 != nil || n <= 0 {
		return 0, "", false
	}
	id, name = -n, string(b)
	if !hmac.Equal([]byte(parts[2]), []byte(s.guestMAC(sh, id, name))) {
		return 0, "", false
	}
	return id, name, true
}

// guestName tidies the name a guest gives.
func guestName(n string) string {
	n = strings.Join(strings.FieldsFunc(n, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if rs := []rune(n); len(rs) > 40 {
		n = string(rs[:40])
	}
	if n == "" {
		n = "Guest"
	}
	return n
}

// shareWho is who a guest on a link is, and what the link lets them do.
// With mint, a guest without a (valid) token gets a new one, named name.
func (s *Server) shareWho(w http.ResponseWriter, r *http.Request, mint bool, name string) (who liveWho, sh *share, token string, ok bool) {
	sh, ok = s.openShare(w, r)
	if !ok {
		return who, nil, "", false
	}
	if sh.IsDir {
		fail(w, http.StatusNotFound, "not found")
		return who, nil, "", false
	}
	id, gname, known := s.guestFrom(r, sh)
	if !known {
		if !mint {
			fail(w, http.StatusUnauthorized, "open the link again")
			return who, nil, "", false
		}
		id = -(1 + rand.Int64N(1<<52))
	}
	if mint {
		gname = guestName(name)
	}
	who = liveWho{
		person: &auth.User{ID: id, Username: gname},
		editor: sh.owner,
		guest:  gname,
		access: func(d *liveDoc) Access {
			if d.disk != sh.Disk || d.rel != sh.Path {
				return NoAccess
			}
			if s.linkEditable(sh) {
				return Write
			}
			return Read
		},
	}
	return who, sh, s.guestToken(sh, id, gname), true
}

func (s *Server) shareLiveOpen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Client string `json:"client"`
		Name   string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	who, sh, token, ok := s.shareWho(w, r, true, req.Name)
	if !ok {
		return
	}
	root, abs, ok := s.shareResolve(w, sh, "")
	if !ok {
		return
	}
	s.liveOpenAs(w, who, sh.Disk, relTo(root, abs), root, abs, req.Client, map[string]any{"guestToken": token, "name": who.guest})
}

// guestLive wraps a live handler for guests on a link.
func (s *Server) guestLive(h func(http.ResponseWriter, *http.Request, liveWho)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if who, _, _, ok := s.shareWho(w, r, false, ""); ok {
			h(w, r, who)
		}
	}
}
