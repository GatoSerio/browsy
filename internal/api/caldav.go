package api

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/xmlsafe"
)

// CalDAV (RFC 4791), with sync-collection (RFC 6578) and the CalendarServer
// and Apple properties the iPhone, macOS, DAVx⁵ (Android), Thunderbird and
// eM Client use. Apps log in with the username and an app password, like
// the network drive. Addresses:
//
//	/.well-known/caldav             → /caldav/
//	/caldav/principals/<user>/      who you are, and where your calendars are
//	/caldav/calendars/<user>/       your calendars, and those shared with you
//	/caldav/calendars/<user>/<cal>/ one calendar; its events are <name>.ics in it
//
// No scheduling (invitations by email or between people) and no free-busy.

const caldavPrefix = "/caldav"

const (
	nsDAV    = "DAV:"
	nsCalDAV = "urn:ietf:params:xml:ns:caldav"
	nsCS     = "http://calendarserver.org/ns/"
	nsApple  = "http://apple.com/ns/ical/"
)

var xmlPrefixes = map[string]string{nsDAV: "d", nsCalDAV: "c", nsCS: "cs", nsApple: "a"}

type xname struct{ Space, Local string }

func (n xname) String() string {
	if p, ok := xmlPrefixes[n.Space]; ok {
		return p + ":" + n.Local
	}
	return n.Local
}

// ---- reading XML ----

type xnode struct {
	Name xname
	Attr []xml.Attr
	Kids []*xnode
	Text string
}

func (n *xnode) child(space, local string) *xnode {
	if n == nil {
		return nil
	}
	for _, k := range n.Kids {
		if k.Name.Space == space && k.Name.Local == local {
			return k
		}
	}
	return nil
}

func (n *xnode) children(space, local string) []*xnode {
	var out []*xnode
	if n == nil {
		return out
	}
	for _, k := range n.Kids {
		if k.Name.Space == space && k.Name.Local == local {
			out = append(out, k)
		}
	}
	return out
}

func (n *xnode) attr(name string) string {
	for _, a := range n.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

var errXMLTooBig = errors.New("caldav: request too big")

// parseXMLBody reads a small XML request (1 MB at most, through xmlsafe).
// An empty body gives nil.
func parseXMLBody(w http.ResponseWriter, r *http.Request) (*xnode, error) {
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	d := xml.NewDecoder(xmlsafe.NewReader(body))
	var stack []*xnode
	var root *xnode
	nodes := 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if nodes++; nodes > 20000 {
				return nil, errXMLTooBig
			}
			n := &xnode{Name: xname{t.Name.Space, t.Name.Local}, Attr: t.Attr}
			if len(stack) == 0 {
				if root != nil {
					return nil, errors.New("caldav: two root elements")
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.Kids = append(p.Kids, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				if len(top.Text)+len(t) <= 64<<10 {
					top.Text += string(t)
				}
			}
		}
	}
	return root, nil
}

// ---- writing XML ----

func xmlEscape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

type propVal struct {
	name  xname
	inner string // escaped XML inside the element
}

type msResponse struct {
	href    string
	found   []propVal
	missing []xname // asked for, not here: 404
	failed  []xname // PROPPATCH: refused (403)
	ignored []xname // PROPPATCH: not done, because another failed (424)
	status  int     // a status for the whole response instead of props (deleted, not found)
}

func writeMultistatus(w http.ResponseWriter, resps []msResponse, syncToken string) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<d:multistatus xmlns:d="DAV:" xmlns:c="` + nsCalDAV + `" xmlns:cs="` + nsCS + `" xmlns:a="` + nsApple + `">`)
	for _, r := range resps {
		b.WriteString("<d:response><d:href>" + xmlEscape(r.href) + "</d:href>")
		if r.status != 0 {
			b.WriteString("<d:status>HTTP/1.1 " + strconv.Itoa(r.status) + " " + http.StatusText(r.status) + "</d:status>")
		}
		propstat := func(props []propVal, names []xname, code int) {
			if len(props) == 0 && len(names) == 0 {
				return
			}
			b.WriteString("<d:propstat><d:prop>")
			for _, p := range props {
				writeElem(&b, p.name, p.inner)
			}
			for _, n := range names {
				writeElem(&b, n, "")
			}
			b.WriteString("</d:prop><d:status>HTTP/1.1 " + strconv.Itoa(code) + " " + http.StatusText(code) + "</d:status></d:propstat>")
		}
		if r.status == 0 {
			propstat(r.found, nil, http.StatusOK)
			propstat(nil, r.missing, http.StatusNotFound)
			propstat(nil, r.failed, http.StatusForbidden)
			propstat(nil, r.ignored, http.StatusFailedDependency)
		}
		b.WriteString("</d:response>")
	}
	if syncToken != "" {
		b.WriteString("<d:sync-token>" + xmlEscape(syncToken) + "</d:sync-token>")
	}
	b.WriteString("</d:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, b.String())
}

func writeElem(b *strings.Builder, n xname, inner string) {
	tag := n.String()
	attr := ""
	if _, ok := xmlPrefixes[n.Space]; !ok {
		tag = "x:" + n.Local
		attr = ` xmlns:x="` + xmlEscape(n.Space) + `"`
	}
	if inner == "" {
		b.WriteString("<" + tag + attr + "/>")
		return
	}
	b.WriteString("<" + tag + attr + ">" + inner + "</" + tag + ">")
}

func caldavError(w http.ResponseWriter, code int, cond, msg string) {
	if cond == "" {
		http.Error(w, msg, code)
		return
	}
	ns := nsCalDAV
	if cond == "valid-sync-token" {
		ns = nsDAV
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?>`+"\n"+`<d:error xmlns:d="DAV:"><x:%s xmlns:x="%s"/><d:responsedescription>%s</d:responsedescription></d:error>`,
		cond, ns, xmlEscape(msg))
}

func caldavFail(w http.ResponseWriter, err error) {
	var ce *calError
	if errors.As(err, &ce) {
		caldavError(w, ce.code, ce.cond, ce.msg)
		return
	}
	code, msg := calErrCode(err)
	http.Error(w, msg, code)
}

// ---- addresses ----

type cdPath struct {
	kind string // root, principals, principal, calendars, home, calendar, object
	user string
	cal  string
	obj  string
}

func pathEsc(s string) string { return url.PathEscape(s) }

func principalHref(user string) string { return caldavPrefix + "/principals/" + pathEsc(user) + "/" }
func homeHref(user string) string      { return caldavPrefix + "/calendars/" + pathEsc(user) + "/" }
func calHref(user, seg string) string  { return homeHref(user) + pathEsc(seg) + "/" }
func objHref(user, seg, name string) string {
	return homeHref(user) + pathEsc(seg) + "/" + pathEsc(name)
}

// parseCalDAVPath reads an address below /caldav (decoded). ok is false for
// anything that isn't one of ours.
func parseCalDAVPath(p string) (cdPath, bool) {
	rest, ok := strings.CutPrefix(p, caldavPrefix)
	if !ok || (rest != "" && rest[0] != '/') {
		return cdPath{}, false
	}
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return cdPath{kind: "root"}, true
	}
	parts := strings.Split(rest, "/")
	for _, s := range parts {
		if s == "" || s == "." || s == ".." {
			return cdPath{}, false
		}
	}
	switch {
	case parts[0] == "principals" && len(parts) == 1:
		return cdPath{kind: "principals"}, true
	case parts[0] == "principals" && len(parts) == 2:
		return cdPath{kind: "principal", user: parts[1]}, true
	case parts[0] == "calendars" && len(parts) == 1:
		return cdPath{kind: "calendars"}, true
	case parts[0] == "calendars" && len(parts) == 2:
		return cdPath{kind: "home", user: parts[1]}, true
	case parts[0] == "calendars" && len(parts) == 3:
		return cdPath{kind: "calendar", user: parts[1], cal: parts[2]}, true
	case parts[0] == "calendars" && len(parts) == 4:
		return cdPath{kind: "object", user: parts[1], cal: parts[2], obj: parts[3]}, true
	}
	return cdPath{}, false
}

// hrefPath is the decoded path of an href from a request (a path or a
// whole URL).
func hrefPath(h string) string {
	h = strings.TrimSpace(h)
	if u, err := url.Parse(h); err == nil {
		return u.Path
	}
	return ""
}

// ---- handler ----

func (s *Server) caldavRoutes(r interface {
	Handle(string, http.Handler)
	HandleFunc(string, http.HandlerFunc)
}) {
	h := http.HandlerFunc(s.serveCalDAV)
	r.Handle(caldavPrefix, h)
	r.Handle(caldavPrefix+"/*", h)
	// Apps find the server from the address alone (RFC 6764).
	r.HandleFunc("/.well-known/caldav", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, caldavPrefix+"/", http.StatusMovedPermanently)
	})
}

func (s *Server) serveCalDAV(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		caldavOptions(w)
		return
	}
	u, ok := s.davUser(r)
	if !ok {
		davUnauthorized(w)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), userKey, u))
	p, ok := parseCalDAVPath(r.URL.Path)
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Only your own principal and calendars (shared ones appear in them).
	if p.user != "" {
		if !strings.EqualFold(p.user, u.Username) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		p.user = u.Username
	}
	switch r.Method {
	case "PROPFIND":
		s.caldavPropfind(w, r, u, p)
	case "PROPPATCH":
		s.caldavProppatch(w, r, u, p)
	case "REPORT":
		s.caldavReport(w, r, u, p)
	case http.MethodGet, http.MethodHead:
		s.caldavGet(w, r, u, p)
	case http.MethodPut:
		s.caldavPut(w, r, u, p)
	case http.MethodDelete:
		s.caldavDelete(w, r, u, p)
	case "MKCALENDAR", "MKCOL":
		s.caldavMkcalendar(w, r, u, p)
	default:
		w.Header().Set("Allow", caldavAllow)
		http.Error(w, "not supported here", http.StatusMethodNotAllowed)
	}
}

const caldavAllow = "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, PROPPATCH, REPORT, MKCALENDAR, MKCOL"

func caldavOptions(w http.ResponseWriter) {
	w.Header().Set("DAV", "1, 3, calendar-access, extended-mkcol")
	w.Header().Set("Allow", caldavAllow)
	w.WriteHeader(http.StatusOK)
}

// ---- properties ----

func privileges(writable bool) string {
	p := "<d:privilege><d:read/></d:privilege><d:privilege><d:read-current-user-privilege-set/></d:privilege>"
	if writable {
		p += "<d:privilege><d:write/></d:privilege><d:privilege><d:write-content/></d:privilege><d:privilege><d:write-properties/></d:privilege>" +
			"<d:privilege><d:bind/></d:privilege><d:privilege><d:unbind/></d:privilege>"
	}
	return p
}

func hrefElem(h string) string { return "<d:href>" + xmlEscape(h) + "</d:href>" }

func reports(names ...string) string {
	var b strings.Builder
	for _, n := range names {
		b.WriteString("<d:supported-report><d:report>" + n + "</d:report></d:supported-report>")
	}
	return b.String()
}

// propsOf gives a resource's properties; calendar-data only when wanted
// (it is the event itself).
type propSet map[xname]string

func (s *Server) principalProps(ctx context.Context, u *auth.User) propSet {
	addr := hrefElem(principalHref(u.Username))
	if u.Email != "" {
		addr = hrefElem("mailto:"+u.Email) + addr
	}
	return propSet{
		{nsDAV, "resourcetype"}:                 "<d:principal/>",
		{nsDAV, "displayname"}:                  xmlEscape(u.Username),
		{nsDAV, "current-user-principal"}:       hrefElem(principalHref(u.Username)),
		{nsDAV, "principal-URL"}:                hrefElem(principalHref(u.Username)),
		{nsDAV, "principal-collection-set"}:     hrefElem(caldavPrefix + "/principals/"),
		{nsDAV, "owner"}:                        hrefElem(principalHref(u.Username)),
		{nsDAV, "current-user-privilege-set"}:   privileges(false),
		{nsDAV, "supported-report-set"}:         "",
		{nsCalDAV, "calendar-home-set"}:         hrefElem(homeHref(u.Username)),
		{nsCalDAV, "calendar-user-address-set"}: addr,
		{nsCalDAV, "calendar-user-type"}:        "INDIVIDUAL",
	}
}

func (s *Server) collectionProps(u *auth.User, name string, writable bool) propSet {
	return propSet{
		{nsDAV, "resourcetype"}:               "<d:collection/>",
		{nsDAV, "displayname"}:                xmlEscape(name),
		{nsDAV, "current-user-principal"}:     hrefElem(principalHref(u.Username)),
		{nsDAV, "owner"}:                      hrefElem(principalHref(u.Username)),
		{nsDAV, "current-user-privilege-set"}: privileges(writable),
		{nsDAV, "supported-report-set"}:       reports("<d:sync-collection/>"),
		{nsDAV, "principal-collection-set"}:   hrefElem(caldavPrefix + "/principals/"),
	}
}

func (s *Server) calendarProps(u *auth.User, c *calendar) propSet {
	name := c.Name
	if c.Access != "owner" {
		name = c.Name + " (" + c.Owner + ")"
	}
	var comps strings.Builder
	for _, k := range c.Components {
		comps.WriteString(`<c:comp name="` + xmlEscape(k) + `"/>`)
	}
	ps := propSet{
		{nsDAV, "resourcetype"}:                        "<d:collection/><c:calendar/>",
		{nsDAV, "displayname"}:                         xmlEscape(name),
		{nsDAV, "current-user-principal"}:              hrefElem(principalHref(u.Username)),
		{nsDAV, "owner"}:                               hrefElem(principalHref(c.Owner)),
		{nsDAV, "current-user-privilege-set"}:          privileges(c.writable()),
		{nsDAV, "supported-report-set"}:                reports("<c:calendar-query/>", "<c:calendar-multiget/>", "<d:sync-collection/>"),
		{nsDAV, "sync-token"}:                          xmlEscape(calSyncToken(c)),
		{nsCS, "getctag"}:                              strconv.FormatInt(c.Sync, 10),
		{nsCalDAV, "supported-calendar-component-set"}: comps.String(),
		{nsCalDAV, "supported-calendar-data"}:          `<c:calendar-data content-type="text/calendar" version="2.0"/>`,
		{nsCalDAV, "max-resource-size"}:                strconv.Itoa(calMaxObjectSize),
		{nsCalDAV, "calendar-description"}:             xmlEscape(c.Description),
		{nsApple, "calendar-order"}:                    strconv.FormatInt(c.Order, 10),
	}
	if c.Color != "" {
		ps[xname{nsApple, "calendar-color"}] = xmlEscape(c.Color)
	}
	return ps
}

var calDataName = xname{nsCalDAV, "calendar-data"}

func objectProps(o *calObject) propSet {
	ps := propSet{
		{nsDAV, "resourcetype"}:    "",
		{nsDAV, "getetag"}:         xmlEscape(`"` + o.ETag + `"`),
		{nsDAV, "getcontenttype"}:  "text/calendar; charset=utf-8",
		{nsDAV, "getlastmodified"}: o.Modified.UTC().Format(http.TimeFormat),
	}
	if o.Data != "" {
		ps[xname{nsDAV, "getcontentlength"}] = strconv.Itoa(len(o.Data))
		ps[calDataName] = xmlEscape(o.Data)
	}
	return ps
}

// propRequest is what a PROPFIND or REPORT asks for.
type propRequest struct {
	all   bool // allprop (or no body)
	names bool // propname
	props []xname
}

func readPropRequest(n *xnode) propRequest {
	if n == nil || n.child(nsDAV, "allprop") != nil {
		return propRequest{all: true}
	}
	if n.child(nsDAV, "propname") != nil {
		return propRequest{names: true}
	}
	var pr propRequest
	for _, k := range n.child(nsDAV, "prop").Kids {
		pr.props = append(pr.props, k.Name)
	}
	if len(pr.props) == 0 {
		pr.all = true
	}
	return pr
}

func (pr propRequest) wants(n xname) bool {
	if pr.all || pr.names {
		return n != calDataName
	}
	for _, p := range pr.props {
		if p == n {
			return true
		}
	}
	return false
}

func (pr propRequest) respond(href string, ps propSet) msResponse {
	resp := msResponse{href: href}
	switch {
	case pr.names:
		for n := range ps {
			if n != calDataName {
				resp.found = append(resp.found, propVal{name: n})
			}
		}
	case pr.all:
		for n, v := range ps {
			if n != calDataName {
				resp.found = append(resp.found, propVal{n, v})
			}
		}
	default:
		for _, n := range pr.props {
			if v, ok := ps[n]; ok {
				resp.found = append(resp.found, propVal{n, v})
			} else {
				resp.missing = append(resp.missing, n)
			}
		}
	}
	return resp
}

func depthOne(r *http.Request) bool {
	d := strings.TrimSpace(r.Header.Get("Depth"))
	return d != "0" // 1, infinity or none: one level (never the whole tree)
}

func (s *Server) caldavPropfind(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	body, err := parseXMLBody(w, r)
	if err != nil {
		http.Error(w, "that request isn't valid XML", http.StatusBadRequest)
		return
	}
	pr := readPropRequest(body)
	ctx := r.Context()
	var resps []msResponse
	switch p.kind {
	case "root", "principals", "calendars":
		href := caldavPrefix + "/"
		switch p.kind {
		case "principals":
			href = caldavPrefix + "/principals/"
		case "calendars":
			href = caldavPrefix + "/calendars/"
		}
		ps := s.collectionProps(u, "Browsy", false)
		resps = append(resps, pr.respond(href, ps))
		if depthOne(r) && p.kind == "principals" {
			resps = append(resps, pr.respond(principalHref(u.Username), s.principalProps(ctx, u)))
		}
	case "principal":
		resps = append(resps, pr.respond(principalHref(u.Username), s.principalProps(ctx, u)))
	case "home":
		cals, err := s.calendars(ctx, u)
		if err != nil {
			caldavFail(w, err)
			return
		}
		resps = append(resps, pr.respond(homeHref(u.Username), s.collectionProps(u, u.Username, true)))
		if depthOne(r) {
			for i := range cals {
				resps = append(resps, pr.respond(calHref(u.Username, cals[i].homeSegment()), s.calendarProps(u, &cals[i])))
			}
		}
	case "calendar":
		c, err := s.calendarInHome(ctx, u, p.cal)
		if err != nil {
			caldavFail(w, err)
			return
		}
		resps = append(resps, pr.respond(calHref(u.Username, p.cal), s.calendarProps(u, c)))
		if depthOne(r) {
			objs, err := s.calObjects(ctx, c.ID, nil, nil, pr.wants(calDataName) || pr.wants(xname{nsDAV, "getcontentlength"}))
			if err != nil {
				caldavFail(w, err)
				return
			}
			for i := range objs {
				resps = append(resps, pr.respond(objHref(u.Username, p.cal, objs[i].Name), objectProps(&objs[i])))
			}
		}
	case "object":
		c, err := s.calendarInHome(ctx, u, p.cal)
		if err != nil {
			caldavFail(w, err)
			return
		}
		o, err := s.calObject(ctx, c.ID, p.obj)
		if err != nil {
			caldavFail(w, err)
			return
		}
		if !pr.wants(calDataName) && !pr.wants(xname{nsDAV, "getcontentlength"}) {
			o.Data = ""
		}
		resps = append(resps, pr.respond(objHref(u.Username, p.cal, p.obj), objectProps(o)))
	}
	writeMultistatus(w, resps, "")
}

// caldavProppatch renames and recolours a calendar.
func (s *Server) caldavProppatch(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	body, err := parseXMLBody(w, r)
	if err != nil || body == nil || body.Name != (xname{nsDAV, "propertyupdate"}) {
		http.Error(w, "expected a propertyupdate", http.StatusBadRequest)
		return
	}
	href := r.URL.Path
	var c *calendar
	if p.kind == "calendar" {
		if c, err = s.calendarInHome(r.Context(), u, p.cal); err != nil {
			caldavFail(w, err)
			return
		}
		href = calHref(u.Username, p.cal)
	}
	var name, color, desc *string
	var order *int64
	var done, failed []xname
	for _, op := range body.Kids {
		remove := op.Name == (xname{nsDAV, "remove"})
		if !remove && op.Name != (xname{nsDAV, "set"}) {
			continue
		}
		for _, prop := range op.child(nsDAV, "prop").Kids {
			v := strings.TrimSpace(prop.Text)
			if remove {
				v = ""
			}
			ok := c != nil && c.Access == "owner"
			switch prop.Name {
			case xname{nsDAV, "displayname"}:
				if v == "" {
					ok = false
				}
				name = &v
			case xname{nsApple, "calendar-color"}:
				color = &v
			case xname{nsCalDAV, "calendar-description"}:
				desc = &v
			case xname{nsApple, "calendar-order"}:
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil && v != "" {
					ok = false
				}
				order = &n
			case xname{nsCalDAV, "calendar-timezone"}, xname{nsCalDAV, "schedule-calendar-transp"}:
				// Apps send these when making a calendar; Browsy keeps times
				// as each event says them, so they change nothing.
				ok = c != nil && c.writable()
			default:
				ok = false
			}
			if ok {
				done = append(done, prop.Name)
			} else {
				failed = append(failed, prop.Name)
			}
		}
	}
	resp := msResponse{href: href}
	if len(failed) > 0 {
		resp.failed, resp.ignored = failed, done
		writeMultistatus(w, []msResponse{resp}, "")
		return
	}
	if c != nil && (name != nil || color != nil || desc != nil || order != nil) {
		if err := s.calUpdate(r.Context(), c, name, color, desc, order); err != nil {
			resp.failed = done
			writeMultistatus(w, []msResponse{resp}, "")
			return
		}
	}
	for _, n := range done {
		resp.found = append(resp.found, propVal{name: n})
	}
	writeMultistatus(w, []msResponse{resp}, "")
}

func (s *Server) caldavMkcalendar(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	if p.kind != "calendar" {
		caldavError(w, http.StatusForbidden, "calendar-collection-location-ok", "calendars can only be made in your calendar home")
		return
	}
	body, err := parseXMLBody(w, r)
	if err != nil {
		http.Error(w, "that request isn't valid XML", http.StatusBadRequest)
		return
	}
	name, color := p.cal, ""
	if body != nil {
		for _, set := range body.children(nsDAV, "set") {
			prop := set.child(nsDAV, "prop")
			if rt := prop.child(nsDAV, "resourcetype"); rt != nil && rt.child(nsCalDAV, "calendar") == nil {
				http.Error(w, "only calendars can be made here", http.StatusForbidden)
				return
			}
			if n := prop.child(nsDAV, "displayname"); n != nil && strings.TrimSpace(n.Text) != "" {
				name = strings.TrimSpace(n.Text)
			}
			if c := prop.child(nsApple, "calendar-color"); c != nil {
				color = strings.TrimSpace(c.Text)
			}
		}
	} else if r.Method == "MKCOL" {
		http.Error(w, "use MKCALENDAR", http.StatusForbidden)
		return
	}
	if !calColorRe.MatchString(color) {
		color = ""
	}
	c, err := s.calCreate(r.Context(), u, name, color, p.cal)
	if err != nil {
		caldavFail(w, err)
		return
	}
	s.audit(r, "calendar_created", "", "", map[string]any{"calendar": c.Name, "via": "caldav"})
	w.Header().Set("Location", calHref(u.Username, c.Slug))
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) caldavGet(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	ctx := r.Context()
	switch p.kind {
	case "object":
		c, err := s.calendarInHome(ctx, u, p.cal)
		if err != nil {
			caldavFail(w, err)
			return
		}
		o, err := s.calObject(ctx, c.ID, p.obj)
		if err != nil {
			caldavFail(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
		w.Header().Set("ETag", `"`+o.ETag+`"`)
		w.Header().Set("Last-Modified", o.Modified.UTC().Format(http.TimeFormat))
		w.Header().Set("Content-Length", strconv.Itoa(len(o.Data)))
		if r.Method == http.MethodGet {
			io.WriteString(w, o.Data)
		}
	case "calendar":
		c, err := s.calendarInHome(ctx, u, p.cal)
		if err != nil {
			caldavFail(w, err)
			return
		}
		s.serveCalendarExport(w, r, c)
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "This is Browsy's calendar server: add it to a calendar app with your username and an app password.\n")
	}
}

func (s *Server) caldavPut(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	if p.kind != "object" {
		http.Error(w, "events go inside a calendar", http.StatusMethodNotAllowed)
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "text/calendar") {
		caldavError(w, http.StatusUnsupportedMediaType, "supported-calendar-data", "send events as text/calendar")
		return
	}
	c, err := s.calendarInHome(r.Context(), u, p.cal)
	if err != nil {
		caldavFail(w, err)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, calMaxObjectSize+1))
	if err != nil || len(data) > calMaxObjectSize {
		caldavError(w, http.StatusRequestEntityTooLarge, "max-resource-size", "the event is too big")
		return
	}
	opts := calPutOpts{ifMatch: strings.TrimSpace(r.Header.Get("If-Match")), ifNoneMatch: strings.TrimSpace(r.Header.Get("If-None-Match")) == "*"}
	etag, created, err := s.calPut(r.Context(), c, p.obj, string(data), opts)
	if err != nil {
		caldavFail(w, err)
		return
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	if created {
		w.WriteHeader(http.StatusCreated)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) caldavDelete(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	ctx := r.Context()
	switch p.kind {
	case "object":
		c, err := s.calendarInHome(ctx, u, p.cal)
		if err != nil {
			caldavFail(w, err)
			return
		}
		if err := s.calDeleteObject(ctx, c, p.obj, strings.TrimSpace(r.Header.Get("If-Match"))); err != nil {
			caldavFail(w, err)
			return
		}
	case "calendar":
		c, err := s.calendarInHome(ctx, u, p.cal)
		if err != nil {
			caldavFail(w, err)
			return
		}
		if err := s.calDelete(ctx, c); err != nil {
			caldavFail(w, err)
			return
		}
		s.audit(r, "calendar_deleted", "", "", map[string]any{"calendar": c.Name, "via": "caldav"})
	default:
		http.Error(w, "that can't be deleted", http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- REPORT ----

func (s *Server) caldavReport(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	body, err := parseXMLBody(w, r)
	if err != nil || body == nil {
		http.Error(w, "that request isn't valid XML", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	switch body.Name {
	case xname{nsCalDAV, "calendar-multiget"}, xname{nsCalDAV, "calendar-query"}, xname{nsDAV, "sync-collection"}:
	default:
		// principal-property-search, expand-property and the like: nothing
		// to find here (no other people's principals, no proxies).
		writeMultistatus(w, nil, "")
		return
	}
	if p.kind != "calendar" {
		http.Error(w, "ask a calendar", http.StatusForbidden)
		return
	}
	c, err := s.calendarInHome(ctx, u, p.cal)
	if err != nil {
		caldavFail(w, err)
		return
	}
	pr := readPropRequest(body)
	withData := pr.wants(calDataName) || pr.wants(xname{nsDAV, "getcontentlength"})
	href := func(name string) string { return objHref(u.Username, p.cal, name) }
	var resps []msResponse
	switch body.Name.Local {
	case "calendar-multiget":
		hrefs := body.children(nsDAV, "href")
		if len(hrefs) > 5000 {
			http.Error(w, "ask for at most 5000 events at once", http.StatusForbidden)
			return
		}
		for _, h := range hrefs {
			hp, ok := parseCalDAVPath(hrefPath(h.Text))
			if !ok || hp.kind != "object" || !strings.EqualFold(hp.user, u.Username) || hp.cal != p.cal {
				resps = append(resps, msResponse{href: strings.TrimSpace(h.Text), status: http.StatusNotFound})
				continue
			}
			o, err := s.calObject(ctx, c.ID, hp.obj)
			if err != nil {
				resps = append(resps, msResponse{href: href(hp.obj), status: http.StatusNotFound})
				continue
			}
			if !withData {
				o.Data = ""
			}
			resps = append(resps, pr.respond(href(o.Name), objectProps(o)))
		}
		writeMultistatus(w, resps, "")
	case "calendar-query":
		comp, from, to, uid := readCalQuery(body.child(nsCalDAV, "filter"))
		objs, err := s.calObjects(ctx, c.ID, from, to, true)
		if err != nil {
			caldavFail(w, err)
			return
		}
		for i := range objs {
			o := &objs[i]
			if (comp != "" && o.Component != comp) || (uid != "" && o.UID != uid) {
				continue
			}
			if !withData {
				o.Data = ""
			}
			resps = append(resps, pr.respond(href(o.Name), objectProps(o)))
		}
		writeMultistatus(w, resps, "")
	case "sync-collection":
		since, err := parseCalSyncToken(c, body.child(nsDAV, "sync-token").textOr(""))
		if err != nil {
			caldavFail(w, err)
			return
		}
		changed, deleted, err := s.calChanges(ctx, c, since)
		if err != nil {
			caldavFail(w, err)
			return
		}
		for i := range changed {
			o := &changed[i]
			if withData {
				full, err := s.calObject(ctx, c.ID, o.Name)
				if err != nil {
					continue
				}
				o = full
			}
			resps = append(resps, pr.respond(href(o.Name), objectProps(o)))
		}
		for _, n := range deleted {
			resps = append(resps, msResponse{href: href(n), status: http.StatusNotFound})
		}
		writeMultistatus(w, resps, calSyncToken(c))
	}
}

func (n *xnode) textOr(def string) string {
	if n == nil {
		return def
	}
	return strings.TrimSpace(n.Text)
}

// readCalQuery reads the parts of a calendar-query filter Browsy uses: the
// kind of component, a time range, and a UID to look for. Other conditions
// are left out, so the answer may hold more than asked (apps filter again).
func readCalQuery(f *xnode) (comp string, from, to *time.Time, uid string) {
	cal := f.child(nsCalDAV, "comp-filter")
	if cal == nil || !strings.EqualFold(cal.attr("name"), "VCALENDAR") {
		return "", nil, nil, ""
	}
	inner := cal.child(nsCalDAV, "comp-filter")
	if inner == nil {
		return "", nil, nil, ""
	}
	comp = strings.ToUpper(inner.attr("name"))
	if tr := inner.child(nsCalDAV, "time-range"); tr != nil {
		if t, err := time.Parse("20060102T150405Z", tr.attr("start")); err == nil {
			from = &t
		}
		if t, err := time.Parse("20060102T150405Z", tr.attr("end")); err == nil {
			to = &t
		}
	}
	for _, pf := range inner.children(nsCalDAV, "prop-filter") {
		if strings.EqualFold(pf.attr("name"), "UID") {
			uid = pf.child(nsCalDAV, "text-match").textOr("")
		}
	}
	return comp, from, to, uid
}
