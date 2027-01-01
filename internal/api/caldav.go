package api

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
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
// Contacts come by the same door (CardDAV, RFC 6352), so an app that asks for
// both needs one address and one login:
//
//	/.well-known/carddav               → /carddav/, which answers as /caldav/ does
//	/caldav/addressbooks/<user>/       your address books, and those shared with you
//	/caldav/addressbooks/<user>/<book>/ one; its contacts are <name>.vcf in it
//
// No scheduling (invitations by email or between people) and no free-busy.

const (
	caldavPrefix  = "/caldav"
	carddavPrefix = "/carddav" // the same, as apps for contacts are told it
)

const (
	nsDAV    = "DAV:"
	nsCalDAV = "urn:ietf:params:xml:ns:caldav"
	nsCS     = "http://calendarserver.org/ns/"
	nsApple  = "http://apple.com/ns/ical/"

	nsCardDAV = "urn:ietf:params:xml:ns:carddav"
)

var xmlPrefixes = map[string]string{nsDAV: "d", nsCalDAV: "c", nsCS: "cs", nsApple: "a", nsCardDAV: "card"}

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
	b.WriteString(`<d:multistatus xmlns:d="DAV:" xmlns:c="` + nsCalDAV + `" xmlns:cs="` + nsCS + `" xmlns:a="` + nsApple + `" xmlns:card="` + nsCardDAV + `">`)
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

func caldavError(w http.ResponseWriter, code int, cond xname, msg string) {
	if cond == (xname{}) {
		http.Error(w, msg, code)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?>`+"\n"+`<d:error xmlns:d="DAV:"><x:%s xmlns:x="%s"/><d:responsedescription>%s</d:responsedescription></d:error>`,
		cond.Local, cond.Space, xmlEscape(msg))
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
	kind string // root, principals, principal, homes, home, set, item
	on   *shelf // for the last four
	user string
	set  string // a calendar or an address book
	item string
}

func pathEsc(s string) string { return url.PathEscape(s) }

func principalHref(user string) string { return caldavPrefix + "/principals/" + pathEsc(user) + "/" }
func (on *shelf) homeHref(user string) string {
	return caldavPrefix + "/" + on.home + "/" + pathEsc(user) + "/"
}
func (on *shelf) setHref(user, seg string) string { return on.homeHref(user) + pathEsc(seg) + "/" }
func (on *shelf) itemHref(user, seg, name string) string {
	return on.setHref(user, seg) + pathEsc(name)
}

// parseCalDAVPath reads an address below /caldav (decoded). ok is false for
// anything that isn't one of ours.
func parseCalDAVPath(p string) (cdPath, bool) {
	rest, ok := strings.CutPrefix(p, caldavPrefix)
	if !ok {
		rest, ok = strings.CutPrefix(p, carddavPrefix)
	}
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
	if parts[0] == "principals" {
		switch len(parts) {
		case 1:
			return cdPath{kind: "principals"}, true
		case 2:
			return cdPath{kind: "principal", user: parts[1]}, true
		}
		return cdPath{}, false
	}
	for _, on := range []*shelf{calendarShelf, bookShelf} {
		if parts[0] == on.home && len(parts) <= 4 {
			parts = append(parts, "", "", "")
			kind := []string{"homes", "home", "set", "item"}[len(parts)-4]
			return cdPath{kind: kind, on: on, user: parts[1], set: parts[2], item: parts[3]}, true
		}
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
	r.Handle(carddavPrefix, h)
	r.Handle(carddavPrefix+"/*", h)
	r.HandleFunc("/.well-known/carddav", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, carddavPrefix+"/", http.StatusMovedPermanently)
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
		s.caldavMake(w, r, u, p)
	default:
		w.Header().Set("Allow", caldavAllow)
		http.Error(w, "not supported here", http.StatusMethodNotAllowed)
	}
}

const caldavAllow = "OPTIONS, GET, HEAD, PUT, DELETE, PROPFIND, PROPPATCH, REPORT, MKCALENDAR, MKCOL"

func caldavOptions(w http.ResponseWriter) {
	w.Header().Set("DAV", "1, 3, calendar-access, addressbook, extended-mkcol")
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
		{nsCalDAV, "calendar-home-set"}:         hrefElem(calendarShelf.homeHref(u.Username)),
		{nsCardDAV, "addressbook-home-set"}:     hrefElem(bookShelf.homeHref(u.Username)),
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

func (s *Server) setProps(u *auth.User, c *calendar) propSet {
	name := c.Name
	if c.Access != "owner" {
		name = c.Name + " (" + c.Owner + ")"
	}
	if c.on == bookShelf {
		return propSet{
			{nsDAV, "resourcetype"}:                 "<d:collection/><card:addressbook/>",
			{nsDAV, "displayname"}:                  xmlEscape(name),
			{nsDAV, "current-user-principal"}:       hrefElem(principalHref(u.Username)),
			{nsDAV, "owner"}:                        hrefElem(principalHref(c.Owner)),
			{nsDAV, "current-user-privilege-set"}:   privileges(c.writable()),
			{nsDAV, "supported-report-set"}:         reports("<card:addressbook-query/>", "<card:addressbook-multiget/>", "<d:sync-collection/>"),
			{nsDAV, "sync-token"}:                   xmlEscape(calSyncToken(c)),
			{nsCS, "getctag"}:                       strconv.FormatInt(c.Sync, 10),
			{nsCardDAV, "supported-address-data"}:   `<card:address-data-type content-type="text/vcard" version="3.0"/><card:address-data-type content-type="text/vcard" version="4.0"/>`,
			{nsCardDAV, "max-resource-size"}:        strconv.Itoa(calMaxObjectSize),
			{nsCardDAV, "addressbook-description"}: xmlEscape(c.Description),
		}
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

// isData: the event or the contact itself, given only when asked for by name.
func isData(n xname) bool {
	return n == xname{nsCalDAV, "calendar-data"} || n == xname{nsCardDAV, "address-data"}
}

func (on *shelf) contentType() string {
	if on == bookShelf {
		return "text/vcard; charset=utf-8"
	}
	return "text/calendar; charset=utf-8"
}

func (on *shelf) itemProps(o *calObject) propSet {
	ps := propSet{
		{nsDAV, "resourcetype"}:    "",
		{nsDAV, "getetag"}:         xmlEscape(`"` + o.ETag + `"`),
		{nsDAV, "getcontenttype"}:  on.contentType(),
		{nsDAV, "getlastmodified"}: o.Modified.UTC().Format(http.TimeFormat),
	}
	if o.Data != "" {
		ps[xname{nsDAV, "getcontentlength"}] = strconv.Itoa(len(o.Data))
		ps[on.dataName()] = xmlEscape(o.Data)
	}
	return ps
}

func (on *shelf) dataName() xname {
	if on == bookShelf {
		return xname{nsCardDAV, "address-data"}
	}
	return xname{nsCalDAV, "calendar-data"}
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
		return !isData(n)
	}
	for _, p := range pr.props {
		if p == n {
			return true
		}
	}
	return false
}

// wantsText: the answer needs the events or contacts themselves.
func (pr propRequest) wantsText(on *shelf) bool {
	return pr.wants(on.dataName()) || pr.wants(xname{nsDAV, "getcontentlength"})
}

func (pr propRequest) respond(href string, ps propSet) msResponse {
	resp := msResponse{href: href}
	switch {
	case pr.names:
		for n := range ps {
			if !isData(n) {
				resp.found = append(resp.found, propVal{name: n})
			}
		}
	case pr.all:
		for n, v := range ps {
			if !isData(n) {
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
	case "root", "principals", "homes":
		href := caldavPrefix + "/"
		switch {
		case p.kind == "principals":
			href = caldavPrefix + "/principals/"
		case p.kind == "homes":
			href = caldavPrefix + "/" + p.on.home + "/"
		case strings.HasPrefix(r.URL.Path, carddavPrefix):
			href = carddavPrefix + "/" // an answer is about what was asked
		}
		ps := s.collectionProps(u, "Browsy", false)
		resps = append(resps, pr.respond(href, ps))
		if depthOne(r) && p.kind == "principals" {
			resps = append(resps, pr.respond(principalHref(u.Username), s.principalProps(ctx, u)))
		}
	case "principal":
		resps = append(resps, pr.respond(principalHref(u.Username), s.principalProps(ctx, u)))
	case "home":
		sets, err := s.shelved(ctx, p.on, u)
		if err != nil {
			caldavFail(w, err)
			return
		}
		resps = append(resps, pr.respond(p.on.homeHref(u.Username), s.collectionProps(u, u.Username, true)))
		if depthOne(r) {
			for i := range sets {
				resps = append(resps, pr.respond(p.on.setHref(u.Username, sets[i].homeSegment()), s.setProps(u, &sets[i])))
			}
		}
	case "set":
		c, err := s.setInHome(ctx, p.on, u, p.set)
		if err != nil {
			caldavFail(w, err)
			return
		}
		resps = append(resps, pr.respond(p.on.setHref(u.Username, p.set), s.setProps(u, c)))
		if depthOne(r) {
			objs, err := s.calObjects(ctx, c, nil, nil, pr.wantsText(p.on))
			if err != nil {
				caldavFail(w, err)
				return
			}
			for i := range objs {
				resps = append(resps, pr.respond(p.on.itemHref(u.Username, p.set, objs[i].Name), p.on.itemProps(&objs[i])))
			}
		}
	case "item":
		c, err := s.setInHome(ctx, p.on, u, p.set)
		if err != nil {
			caldavFail(w, err)
			return
		}
		o, err := s.calObject(ctx, c, p.item)
		if err != nil {
			caldavFail(w, err)
			return
		}
		if !pr.wantsText(p.on) {
			o.Data = ""
		}
		resps = append(resps, pr.respond(p.on.itemHref(u.Username, p.set, p.item), p.on.itemProps(o)))
	}
	writeMultistatus(w, resps, "")
}

// caldavProppatch renames and recolours a calendar, or renames an address book.
func (s *Server) caldavProppatch(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	body, err := parseXMLBody(w, r)
	if err != nil || body == nil || body.Name != (xname{nsDAV, "propertyupdate"}) {
		http.Error(w, "expected a propertyupdate", http.StatusBadRequest)
		return
	}
	href := r.URL.Path
	var c *calendar
	if p.kind == "set" {
		if c, err = s.setInHome(r.Context(), p.on, u, p.set); err != nil {
			caldavFail(w, err)
			return
		}
		href = p.on.setHref(u.Username, p.set)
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
			case xname{nsCalDAV, "calendar-description"}, xname{nsCardDAV, "addressbook-description"}:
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

// caldavMake makes a calendar, or an address book.
func (s *Server) caldavMake(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	if p.kind != "set" {
		caldavError(w, http.StatusForbidden, xname{nsCalDAV, "calendar-collection-location-ok"}, "calendars can only be made in your calendar home")
		return
	}
	if p.on == bookShelf && r.Method == "MKCALENDAR" {
		http.Error(w, "calendars go with the calendars", http.StatusForbidden)
		return
	}
	body, err := parseXMLBody(w, r)
	if err != nil {
		http.Error(w, "that request isn't valid XML", http.StatusBadRequest)
		return
	}
	name, color := p.set, ""
	var parts []string
	if body != nil {
		for _, set := range body.children(nsDAV, "set") {
			prop := set.child(nsDAV, "prop")
			if rt := prop.child(nsDAV, "resourcetype"); rt != nil && rt.child(p.on.ns, map[bool]string{true: "addressbook", false: "calendar"}[p.on == bookShelf]) == nil {
				http.Error(w, "only calendars and address books can be made here, each in its place", http.StatusForbidden)
				return
			}
			if n := prop.child(nsDAV, "displayname"); n != nil && strings.TrimSpace(n.Text) != "" {
				name = strings.TrimSpace(n.Text)
			}
			if c := prop.child(nsApple, "calendar-color"); c != nil {
				color = strings.TrimSpace(c.Text)
			}
			// A list of tasks (iPhone's Reminders) holds no events.
			for _, k := range prop.child(nsCalDAV, "supported-calendar-component-set").children(nsCalDAV, "comp") {
				if c := strings.ToUpper(k.attr("name")); slices.Contains(p.on.parts, c) && !slices.Contains(parts, c) {
					parts = append(parts, c)
				}
			}
		}
	} else if r.Method == "MKCOL" {
		http.Error(w, "use MKCALENDAR", http.StatusForbidden)
		return
	}
	if !calColorRe.MatchString(color) {
		color = ""
	}
	c, err := s.calCreate(r.Context(), p.on, u, name, color, p.set, parts)
	if err != nil {
		caldavFail(w, err)
		return
	}
	s.auditSet(r, c, "created", "caldav")
	w.Header().Set("Location", p.on.setHref(u.Username, c.Slug))
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) caldavGet(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	ctx := r.Context()
	switch p.kind {
	case "item":
		c, err := s.setInHome(ctx, p.on, u, p.set)
		if err != nil {
			caldavFail(w, err)
			return
		}
		o, err := s.calObject(ctx, c, p.item)
		if err != nil {
			caldavFail(w, err)
			return
		}
		w.Header().Set("Content-Type", p.on.contentType())
		w.Header().Set("ETag", `"`+o.ETag+`"`)
		w.Header().Set("Last-Modified", o.Modified.UTC().Format(http.TimeFormat))
		w.Header().Set("Content-Length", strconv.Itoa(len(o.Data)))
		if r.Method == http.MethodGet {
			io.WriteString(w, o.Data)
		}
	case "set":
		c, err := s.setInHome(ctx, p.on, u, p.set)
		if err != nil {
			caldavFail(w, err)
			return
		}
		if p.on == bookShelf {
			s.serveBookExport(w, r, c, nil)
			return
		}
		s.serveCalendarExport(w, r, c)
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "This is Browsy's server for calendars and contacts: add it to an app for them with your username and an app password.\n")
	}
}

func (s *Server) caldavPut(w http.ResponseWriter, r *http.Request, u *auth.User, p cdPath) {
	if p.kind != "item" {
		http.Error(w, "events go inside a calendar, and contacts inside an address book", http.StatusMethodNotAllowed)
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), p.on.contentType()[:strings.Index(p.on.contentType(), ";")]) &&
		!(p.on == bookShelf && strings.HasPrefix(strings.ToLower(ct), "text/x-vcard")) {
		caldavError(w, http.StatusUnsupportedMediaType, xname{p.on.ns, p.on.badText}, "send events as text/calendar, and contacts as text/vcard")
		return
	}
	c, err := s.setInHome(r.Context(), p.on, u, p.set)
	if err != nil {
		caldavFail(w, err)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, calMaxObjectSize+1))
	if err != nil || len(data) > calMaxObjectSize {
		caldavError(w, http.StatusRequestEntityTooLarge, xname{p.on.ns, "max-resource-size"}, "the "+p.on.item+" is too big")
		return
	}
	opts := calPutOpts{ifMatch: strings.TrimSpace(r.Header.Get("If-Match")), ifNoneMatch: strings.TrimSpace(r.Header.Get("If-None-Match")) == "*"}
	etag, created, err := s.calPut(r.Context(), c, p.item, string(data), opts)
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
	case "item":
		c, err := s.setInHome(ctx, p.on, u, p.set)
		if err != nil {
			caldavFail(w, err)
			return
		}
		if err := s.calDeleteObject(ctx, c, p.item, strings.TrimSpace(r.Header.Get("If-Match"))); err != nil {
			caldavFail(w, err)
			return
		}
	case "set":
		c, err := s.setInHome(ctx, p.on, u, p.set)
		if err != nil {
			caldavFail(w, err)
			return
		}
		if err := s.calDelete(ctx, c); err != nil {
			caldavFail(w, err)
			return
		}
		s.auditSet(r, c, "deleted", "caldav")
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
	case xname{nsCalDAV, "calendar-multiget"}, xname{nsCalDAV, "calendar-query"}, xname{nsDAV, "sync-collection"},
		xname{nsCardDAV, "addressbook-multiget"}, xname{nsCardDAV, "addressbook-query"}:
	default:
		// principal-property-search, expand-property and the like: nothing
		// to find here (no other people's principals, no proxies).
		writeMultistatus(w, nil, "")
		return
	}
	if p.kind != "set" {
		http.Error(w, "ask a calendar or an address book", http.StatusForbidden)
		return
	}
	c, err := s.setInHome(ctx, p.on, u, p.set)
	if err != nil {
		caldavFail(w, err)
		return
	}
	pr := readPropRequest(body)
	withData := pr.wantsText(p.on)
	href := func(name string) string { return p.on.itemHref(u.Username, p.set, name) }
	var resps []msResponse
	switch body.Name.Local {
	case "calendar-multiget", "addressbook-multiget":
		hrefs := body.children(nsDAV, "href")
		if len(hrefs) > 5000 {
			http.Error(w, "ask for at most 5000 at once", http.StatusForbidden)
			return
		}
		for _, h := range hrefs {
			hp, ok := parseCalDAVPath(hrefPath(h.Text))
			if !ok || hp.kind != "item" || hp.on != p.on || !strings.EqualFold(hp.user, u.Username) || hp.set != p.set {
				resps = append(resps, msResponse{href: strings.TrimSpace(h.Text), status: http.StatusNotFound})
				continue
			}
			o, err := s.calObject(ctx, c, hp.item)
			if err != nil {
				resps = append(resps, msResponse{href: href(hp.item), status: http.StatusNotFound})
				continue
			}
			if !withData {
				o.Data = ""
			}
			resps = append(resps, pr.respond(href(o.Name), p.on.itemProps(o)))
		}
		writeMultistatus(w, resps, "")
	case "calendar-query":
		comp, from, to, uid := readCalQuery(body.child(nsCalDAV, "filter"))
		objs, err := s.calObjects(ctx, c, from, to, true)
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
			resps = append(resps, pr.respond(href(o.Name), p.on.itemProps(o)))
		}
		writeMultistatus(w, resps, "")
	case "addressbook-query":
		objs, err := s.calObjects(ctx, c, nil, nil, true)
		if err != nil {
			caldavFail(w, err)
			return
		}
		match, most := readBookQuery(body)
		for i := range objs {
			o := &objs[i]
			if !match(o.Data) {
				continue
			}
			if most > 0 && len(resps) == most { // there are more
				resps = append(resps, msResponse{href: p.on.setHref(u.Username, p.set), status: http.StatusInsufficientStorage})
				break
			}
			if !withData {
				o.Data = ""
			}
			resps = append(resps, pr.respond(href(o.Name), p.on.itemProps(o)))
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
				full, err := s.calObject(ctx, c, o.Name)
				if err != nil {
					continue
				}
				o = full
			}
			resps = append(resps, pr.respond(href(o.Name), p.on.itemProps(o)))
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
