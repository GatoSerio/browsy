package api

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/vcard"
)

// What contacts have of their own in CardDAV (RFC 6352). The rest is as with
// calendars: caldav.go.

// readBookQuery reads the filter of an addressbook-query: whether a contact
// passes, and how many are wanted at most (0: all).
func readBookQuery(body *xnode) (match func(data string) bool, most int) {
	most, _ = strconv.Atoi(body.child(nsCardDAV, "limit").child(nsCardDAV, "nresults").textOr("0"))
	f := body.child(nsCardDAV, "filter")
	props := f.children(nsCardDAV, "prop-filter")
	if len(props) == 0 {
		return func(string) bool { return true }, most
	}
	return func(data string) bool {
		c, err := vcard.Parse(data)
		if err != nil {
			return false
		}
		return passes(f, len(props), func(i int) bool { return propPasses(props[i], c) })
	}, most
}

// passes is test="allof", or anyof as it is when nothing is said.
func passes(n *xnode, of int, one func(i int) bool) bool {
	all := strings.EqualFold(n.attr("test"), "allof")
	for i := range of {
		if one(i) != all {
			return !all
		}
	}
	return all
}

func propPasses(f *xnode, c *vcard.Card) bool {
	lines := c.Each(f.attr("name"))
	if f.child(nsCardDAV, "is-not-defined") != nil {
		return len(lines) == 0
	}
	texts, params := f.children(nsCardDAV, "text-match"), f.children(nsCardDAV, "param-filter")
	if len(texts)+len(params) == 0 {
		return len(lines) > 0
	}
	return passes(f, len(texts)+len(params), func(i int) bool {
		if i < len(texts) {
			return textPasses(texts[i], func(ok func(string) bool) bool {
				for _, l := range lines {
					if ok(l.Text()) {
						return true
					}
				}
				return false
			})
		}
		p := params[i-len(texts)]
		var values []string
		there := false
		for _, l := range lines {
			for _, q := range l.Params {
				if strings.EqualFold(q.Name, p.attr("name")) {
					there, values = true, append(values, q.Values...)
				}
			}
		}
		if p.child(nsCardDAV, "is-not-defined") != nil {
			return !there
		}
		t := p.child(nsCardDAV, "text-match")
		if t == nil {
			return there
		}
		return textPasses(t, func(ok func(string) bool) bool {
			for _, v := range values {
				if ok(v) {
					return true
				}
			}
			return false
		})
	})
}

func textPasses(t *xnode, any func(ok func(string) bool) bool) bool {
	want := strings.ToLower(t.Text)
	how := map[string]func(s, of string) bool{"equals": func(s, of string) bool { return s == of }, "starts-with": strings.HasPrefix, "ends-with": strings.HasSuffix}[t.attr("match-type")]
	if how == nil {
		how = strings.Contains
	}
	return any(func(s string) bool { return how(strings.ToLower(s), want) }) != (t.attr("negate-condition") == "yes")
}

// serveBookExport writes an address book as one .vcf file, or only some of
// its contacts.
func (s *Server) serveBookExport(w http.ResponseWriter, r *http.Request, c *calendar, only map[string]bool) {
	objs, err := s.calObjects(r.Context(), c, nil, nil, true)
	if err != nil {
		http.Error(w, "something went wrong", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+calSlugFrom(c.Name, "contacts")+`.vcf"`)
	w.Header().Set("Cache-Control", "private, no-store")
	if r.Method == http.MethodHead {
		return
	}
	for _, o := range objs {
		if only == nil || only[o.Name] {
			io.WriteString(w, strings.TrimRight(o.Data, "\r\n")+"\r\n")
		}
	}
}
