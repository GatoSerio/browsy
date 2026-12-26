package api

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/thumbs"
	"github.com/GatoSerio/browsy/internal/xmlsafe"
)

// Nextcloud phone apps: previews (thumbnails) and WebDAV SEARCH, which the
// Media / Photos tabs use to list every photo and video, newest first.

// ---- content types ----

var extraTypes = map[string]string{
	"heic": "image/heic", "heif": "image/heif", "avif": "image/avif", "webp": "image/webp",
	"cr2": "image/x-canon-cr2", "cr3": "image/x-canon-cr3", "nef": "image/x-nikon-nef", "arw": "image/x-sony-arw",
	"dng": "image/x-adobe-dng", "raf": "image/x-fuji-raf", "orf": "image/x-olympus-orf", "rw2": "image/x-panasonic-rw2",
	"mov": "video/quicktime", "mkv": "video/x-matroska", "m4v": "video/x-m4v", "3gp": "video/3gpp", "mts": "video/mp2t",
	"m2ts": "video/mp2t", "ts": "video/mp2t", "avi": "video/x-msvideo", "wmv": "video/x-ms-wmv",
	"md": "text/markdown", "opus": "audio/ogg", "flac": "audio/flac", "m4a": "audio/mp4",
}

// contentType is the MIME type Nextcloud would report, from the name alone
// (never by reading the file).
func contentType(name string, isDir bool) string {
	if isDir {
		return "httpd/unix-directory"
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	if t, ok := extraTypes[ext]; ok {
		return t
	}
	if t := mime.TypeByExtension("." + ext); t != "" {
		t, _, _ = strings.Cut(t, ";")
		return t
	}
	switch index.Kind(name, false) {
	case "image":
		return "image/x-" + ext
	case "video":
		return "video/x-" + ext
	case "audio":
		return "audio/x-" + ext
	}
	return "application/octet-stream"
}

// ---- previews ----

// Nextcloud preview URLs:
//
//	/index.php/core/preview?fileId=N&x=W&y=H        (current apps)
//	/index.php/core/preview.png?file=/disk/path&x=W&y=H
//	/index.php/apps/files/api/v1/thumbnail/W/H/disk/path
func (s *Server) ncPreviewRoutes(r chi.Router) {
	r.Get("/index.php/core/preview", s.ncPreview)
	r.Get("/index.php/core/preview.png", s.ncPreview)
	r.Get("/index.php/apps/files/api/v1/thumbnail/{x}/{y}/*", s.ncPreview)
}

func (s *Server) ncPreview(w http.ResponseWriter, r *http.Request) {
	u, ok := s.ncAuth(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var disk, rel string
	switch {
	case q.Get("fileId") != "":
		id, _ := strconv.ParseInt(q.Get("fileId"), 10, 64)
		e, err := s.Index.Lookup(r.Context(), id, "", "")
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		disk, rel = e.Disk, e.Path
	case q.Get("file") != "":
		disk, rel = s.ncSplit(u, q.Get("file"))
	default:
		disk, rel = s.ncSplit(u, chi.URLParam(r, "*"))
	}
	size := 0
	for _, v := range []string{q.Get("x"), q.Get("y"), chi.URLParam(r, "x"), chi.URLParam(r, "y")} {
		if n, err := strconv.Atoi(v); err == nil && n > size {
			size = n
		}
	}
	fsys := &davFS{s: s, u: u, nc: true}
	_, _, abs, err := fsys.resolve("/"+disk+"/"+rel, Read, false)
	if disk == "" || rel == "" || err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Browsy keeps two sizes: grid thumbnails and large previews.
	px := 256
	if size > 256 {
		px = 1600
	}
	q.Set("size", strconv.Itoa(px))
	r.URL.RawQuery = q.Encode()
	s.serveThumb(w, r, abs)
}

// ---- SEARCH ----

// The subset of RFC 5323 basicsearch the Nextcloud apps send.
// sqProp collects the element names inside a <d:prop>, with namespaces
// resolved against the whole request.
type sqProp struct{ Names []xml.Name }

func (p *sqProp) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	depth := 0
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				p.Names = append(p.Names, t.Name)
			}
			depth++
		case xml.EndElement:
			if depth == 0 {
				return nil
			}
			depth--
		}
	}
}

type sqNode struct {
	XMLName  xml.Name
	Prop     *sqProp  `xml:"prop"`
	Literal  *string  `xml:"literal"`
	Children []sqNode `xml:",any"`
}

type searchRequest struct {
	Select struct {
		Prop sqProp `xml:"prop"`
	} `xml:"basicsearch>select"`
	Scopes []struct {
		Href  string `xml:"href"`
		Depth string `xml:"depth"`
	} `xml:"basicsearch>from>scope"`
	Where struct {
		Children []sqNode `xml:",any"`
	} `xml:"basicsearch>where"`
	Order []struct {
		Prop       sqProp    `xml:"prop"`
		Descending *struct{} `xml:"descending"`
	} `xml:"basicsearch>orderby>order"`
	Limit struct {
		N     string `xml:"nresults"`
		First string `xml:"firstresult"`
	} `xml:"basicsearch>limit"`
}

// propNames lists the elements inside a <d:prop>.
func propNames(p sqProp) []xml.Name { return p.Names }

type sqEntry struct {
	id          int64
	disk, path  string
	name        string
	isDir       bool
	size, mtime int64
	kind        string
	ctype       string
}

// value returns a property of an entry as a string or number, for comparisons.
func (e *sqEntry) value(n xml.Name) (str string, num float64, isNum bool) {
	switch n.Local {
	case "getcontenttype":
		return e.ctype, 0, false
	case "displayname":
		return e.name, 0, false
	case "getlastmodified", "creationdate", "upload_time", "last_activity":
		return "", float64(e.mtime), true
	case "getcontentlength", "size":
		if e.isDir {
			// A folder's size isn't known here. Nextcloud's is the total of
			// what it holds, so the iOS Recent query (not a folder, or size 0)
			// must not take every folder for an empty one.
			return "", 0, false
		}
		return "", float64(e.size), true
	case "fileid":
		return "", float64(e.id), true
	case "favorite", "is-encrypted", "hidden":
		return "", 0, true
	case "owner-id":
		return "", 0, false
	}
	if strings.Contains(n.Local, "date_time") || strings.Contains(n.Local, "date") {
		return "", float64(e.mtime), true // e.g. nc:metadata-photos-original_date_time
	}
	return "", 0, false
}

// parseLiteral reads a number, or a date as a unix time.
func parseLiteral(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return f, true
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, time.RFC1123, time.RFC1123Z, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return float64(t.Unix()), true
		}
	}
	return 0, false
}

// likeMatch implements SQL LIKE with % and _, case-insensitive. It keeps
// only the last % to go back to, so it runs in O(len(p)·len(s)) whatever
// the pattern (a recursive match is exponential on "%a%a%a%…b").
func likeMatch(pattern, s string) bool {
	p, v := []rune(strings.ToLower(pattern)), []rune(strings.ToLower(s))
	i, j := 0, 0
	star, mark := -1, 0
	for j < len(v) {
		switch {
		case i < len(p) && (p[i] == '_' || (p[i] != '%' && p[i] == v[j])):
			i++
			j++
		case i < len(p) && p[i] == '%':
			star, mark = i, j
			i++
		case star >= 0:
			mark++
			i, j = star+1, mark
		default:
			return false
		}
	}
	for i < len(p) && p[i] == '%' {
		i++
	}
	return i == len(p)
}

// Limits on a search's where-clause.
const (
	maxSearchLiteral = 256
	maxSearchNodes   = 100
	maxSearchDepth   = 10
)

// small reports whether a where-clause node, at depth, is within the
// limits; nodes counts the nodes seen so far.
func (n *sqNode) small(depth int, nodes *int) bool {
	*nodes++
	if depth > maxSearchDepth || *nodes > maxSearchNodes {
		return false
	}
	if n.Literal != nil && len(*n.Literal) > maxSearchLiteral {
		return false
	}
	for i := range n.Children {
		if !n.Children[i].small(depth+1, nodes) {
			return false
		}
	}
	return true
}

func (n *sqNode) firstProp() (xml.Name, bool) {
	if n.Prop == nil {
		return xml.Name{}, false
	}
	names := propNames(*n.Prop)
	if len(names) == 0 {
		return xml.Name{}, false
	}
	return names[0], true
}

// match evaluates a where-clause node.
func (n *sqNode) match(e *sqEntry) bool {
	switch n.XMLName.Local {
	case "and":
		for i := range n.Children {
			if !n.Children[i].match(e) {
				return false
			}
		}
		return true
	case "or":
		for i := range n.Children {
			if n.Children[i].match(e) {
				return true
			}
		}
		return len(n.Children) == 0
	case "not":
		return len(n.Children) == 1 && !n.Children[0].match(e)
	case "is-collection":
		return e.isDir
	case "eq", "like", "gt", "gte", "lt", "lte":
		name, ok := n.firstProp()
		if !ok || n.Literal == nil {
			return false
		}
		lit := *n.Literal
		str, num, isNum := e.value(name)
		if n.XMLName.Local == "like" {
			return !isNum && likeMatch(lit, str)
		}
		if !isNum {
			if n.XMLName.Local == "eq" {
				return strings.EqualFold(str, lit)
			}
			return false
		}
		want, ok := parseLiteral(lit)
		if !ok {
			return false
		}
		switch n.XMLName.Local {
		case "eq":
			return num == want
		case "gt":
			return num > want
		case "gte":
			return num >= want
		case "lt":
			return num < want
		case "lte":
			return num <= want
		}
	}
	return false
}

// kindHint returns the index kinds a node can match (for a fast SQL
// prefilter), or nil if it could match anything.
func (n *sqNode) kindHint() []string {
	switch n.XMLName.Local {
	case "and":
		for i := range n.Children {
			if k := n.Children[i].kindHint(); k != nil {
				return k
			}
		}
	case "or":
		var all []string
		for i := range n.Children {
			k := n.Children[i].kindHint()
			if k == nil {
				return nil
			}
			all = append(all, k...)
		}
		return all
	case "eq", "like":
		name, ok := n.firstProp()
		if !ok || name.Local != "getcontenttype" || n.Literal == nil {
			return nil
		}
		lit := strings.ToLower(*n.Literal)
		for _, k := range []string{"image", "video", "audio"} {
			if strings.HasPrefix(lit, k+"/") {
				return []string{k}
			}
		}
		if lit == "application/pdf" {
			return []string{"pdf"}
		}
	}
	return nil
}

// mtimeHint returns bounds on getlastmodified implied by the node.
func (n *sqNode) mtimeHint() (lo, hi int64) {
	lo, hi = -1<<62, 1<<62
	switch n.XMLName.Local {
	case "and":
		for i := range n.Children {
			l, h := n.Children[i].mtimeHint()
			lo, hi = max(lo, l), min(hi, h)
		}
	case "gt", "gte", "lt", "lte":
		name, ok := n.firstProp()
		if !ok || name.Local != "getlastmodified" || n.Literal == nil {
			return
		}
		v, ok := parseLiteral(*n.Literal)
		if !ok {
			return
		}
		switch n.XMLName.Local {
		case "gt", "gte":
			lo = int64(v) - 1
		default:
			hi = int64(v) + 1
		}
	}
	return
}

// Limits on the work one SEARCH may do. Each condition is tried on every
// file in the scope, so beyond the size of the where-clause, a search stops
// after ncSearchTimeout or once it has spent ncSearchBudget (the length of
// its literals times the length of the paths it compares them with, summed
// over the files it looked at), and answers with what it found so far. A
// user runs one search at a time; another waits up to ncSearchWait.
var (
	ncSearchTimeout = 10 * time.Second
	ncSearchBudget  = int64(4e9) // about two seconds of matching
	ncSearchWait    = 2 * time.Second
	ncSearchRunning = newKeyedSem(1)
)

// cost is the work matching the node against one file takes, per byte of
// the file's path: its literals' lengths, plus one per node.
func (n *sqNode) cost() int64 {
	c := int64(1)
	if n.Literal != nil {
		c += int64(len(*n.Literal))
	}
	for i := range n.Children {
		c += n.Children[i].cost()
	}
	return c
}

func (s *Server) ncSearch(w http.ResponseWriter, r *http.Request, u *auth.User) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req searchRequest
	// xmlsafe: deep nesting or many attributes would cost far more memory
	// than the body's size.
	dec := xml.NewDecoder(xmlsafe.NewReader(bytes.NewReader(body)))
	if err := dec.Decode(&req); err != nil || len(req.Scopes) == 0 {
		http.Error(w, "unsupported search", http.StatusBadRequest)
		return
	}
	// Each condition is tried on every file: keep the conditions small.
	nodes := 0
	for i := range req.Where.Children {
		if !req.Where.Children[i].small(1, &nodes) {
			http.Error(w, "search too complex", http.StatusBadRequest)
			return
		}
	}
	// Scope: /files/<user>[/disk[/path]]
	scope := strings.Trim(path.Clean("/"+req.Scopes[0].Href), "/")
	if i := strings.Index(scope, "files/"); i >= 0 {
		scope = scope[i+len("files/"):]
	}
	owner, under, _ := strings.Cut(scope, "/")
	if !strings.EqualFold(owner, u.Username) {
		http.Error(w, "this is not your folder", http.StatusForbidden)
		return
	}
	scopeDisk, scopeRel := s.ncSplit(u, under)
	shallow := strings.TrimSpace(req.Scopes[0].Depth) == "1"

	where := sqNode{XMLName: xml.Name{Local: "and"}, Children: req.Where.Children}
	limit, _ := strconv.Atoi(strings.TrimSpace(req.Limit.N))
	if limit <= 0 || limit > 10000 {
		limit = 10000
	}
	first, _ := strconv.Atoi(strings.TrimSpace(req.Limit.First))

	// Disks the user can read, that are mounted.
	var allowed []string
	list, _ := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	for _, d := range list {
		if d.Mounted && s.wholeDisk(u, d.Name) >= Read && (scopeDisk == "" || d.Name == scopeDisk) {
			allowed = append(allowed, d.Name)
		}
	}

	// SQL prefilter + order; exact matching happens in Go.
	q := `SELECT id, disk, path, name, is_dir, size, mtime, kind FROM files WHERE disk IN (` +
		strings.TrimSuffix(strings.Repeat("?,", max(len(allowed), 1)), ",") + `)`
	var args []any
	for _, d := range allowed {
		args = append(args, d)
	}
	if len(allowed) == 0 {
		args = append(args, "")
	}
	if scopeRel != "" {
		if shallow {
			q += ` AND parent = ?`
			args = append(args, scopeRel)
		} else {
			inside, iargs := db.Inside("path", scopeRel)
			q += ` AND ` + inside
			args = append(args, iargs...)
		}
	} else if shallow && scopeDisk != "" {
		q += ` AND parent = ''`
	}
	if kinds := where.kindHint(); kinds != nil {
		q += ` AND kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	if lo, hi := where.mtimeHint(); lo > -1<<62 || hi < 1<<62 {
		q += ` AND mtime > ? AND mtime < ?`
		args = append(args, lo, hi)
	}
	order := " ORDER BY mtime DESC, id DESC"
	if len(req.Order) > 0 {
		if names := propNames(req.Order[0].Prop); len(names) > 0 {
			col := map[string]string{"getlastmodified": "mtime", "displayname": "name", "getcontentlength": "size", "size": "size", "fileid": "id"}[names[0].Local]
			if strings.Contains(names[0].Local, "date") {
				col = "mtime"
			}
			if col != "" {
				dir := " ASC"
				if req.Order[0].Descending != nil {
					dir = " DESC"
				}
				order = " ORDER BY " + col + dir + ", id" + dir
			}
		}
	}
	q += order

	user := strconv.FormatInt(u.ID, 10)
	for wait := time.Now().Add(ncSearchWait); !ncSearchRunning.take(user); {
		if time.Now().After(wait) || r.Context().Err() != nil {
			http.Error(w, "another search is still running", http.StatusTooManyRequests)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer ncSearchRunning.done(user)
	ctx, cancel := context.WithTimeout(r.Context(), ncSearchTimeout)
	defer cancel()
	cost, budget := where.cost(), ncSearchBudget

	var hits []sqEntry
	skipped := 0
	const batch = 2000
scan:
	for offset := 0; len(hits) < limit; offset += batch {
		rows, err := s.DB.QueryContext(ctx, q+fmt.Sprintf(" LIMIT %d OFFSET %d", batch, offset), args...)
		if err != nil {
			if r.Context().Err() == nil && ctx.Err() != nil {
				break // out of time: answer with what was found
			}
			failErr(w, err)
			return
		}
		n := 0
		for rows.Next() && len(hits) < limit {
			if r.Context().Err() != nil {
				rows.Close()
				return // the client is gone
			}
			if budget <= 0 || ctx.Err() != nil {
				rows.Close()
				break scan // out of work or time: answer with what was found
			}
			n++
			var e sqEntry
			if err := rows.Scan(&e.id, &e.disk, &e.path, &e.name, &e.isDir, &e.size, &e.mtime, &e.kind); err != nil {
				continue
			}
			if fsx.IsInternal(e.path) {
				continue
			}
			e.ctype = contentType(e.name, e.isDir)
			budget -= cost * int64(len(e.path)+1)
			if !where.match(&e) {
				continue
			}
			if skipped < first {
				skipped++
				continue
			}
			hits = append(hits, e)
		}
		rows.Close()
		if n < batch {
			break
		}
	}
	s.ncSearchResponse(w, r, u, propNames(req.Select.Prop), hits)
}

// ncSearchResponse writes one <d:response> per hit with the asked-for props.
func (s *Server) ncSearchResponse(w http.ResponseWriter, r *http.Request, u *auth.User, want []xml.Name, hits []sqEntry) {
	fsys := &davFS{s: s, u: u, nc: true}
	ctx := r.Context()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns">`)
	for _, e := range hits {
		abs := filepath.Join(disks.Dir(s.Cfg.DisksRoot, e.disk), filepath.FromSlash(e.path))
		fi, err := os.Lstat(abs)
		if err != nil {
			continue // gone since it was indexed
		}
		props := fsys.searchProps(ctx, e, fi)
		href := "/remote.php/dav/files/" + u.Username + "/" + s.appPath(u, e.disk, e.path) // as seen from the top level
		if fi.IsDir() {
			href += "/"
		}
		b.WriteString("<d:response><d:href>")
		xml.EscapeText(&b, []byte((&url.URL{Path: href}).EscapedPath()))
		b.WriteString("</d:href>")
		var missing []xml.Name
		b.WriteString("<d:propstat><d:prop>")
		for _, n := range want {
			v, ok := props[n.Space+" "+n.Local]
			if !ok {
				missing = append(missing, n)
				continue
			}
			b.WriteString(xmlElem(n, v))
		}
		b.WriteString("</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>")
		if len(missing) > 0 {
			b.WriteString("<d:propstat><d:prop>")
			for _, n := range missing {
				b.WriteString(xmlElem(n, ""))
			}
			b.WriteString("</d:prop><d:status>HTTP/1.1 404 Not Found</d:status></d:propstat>")
		}
		b.WriteString("</d:response>")
	}
	b.WriteString("</d:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, b.String())
}

// xmlElem writes <prefix:local>inner</prefix:local>; inner is already XML.
func xmlElem(n xml.Name, inner string) string {
	prefix := map[string]string{"DAV:": "d", ncNS: "oc", "http://nextcloud.org/ns": "nc"}[n.Space]
	if prefix == "" {
		var b strings.Builder
		b.WriteString("<x:" + n.Local + ` xmlns:x="`)
		xml.EscapeText(&b, []byte(n.Space))
		b.WriteString(`">` + inner + "</x:" + n.Local + ">")
		return b.String()
	}
	if inner == "" {
		return "<" + prefix + ":" + n.Local + "/>"
	}
	return "<" + prefix + ":" + n.Local + ">" + inner + "</" + prefix + ":" + n.Local + ">"
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// searchProps builds the properties a search result can report, keyed by
// "namespace local". Values are XML.
func (f *davFS) searchProps(ctx context.Context, e sqEntry, fi os.FileInfo) map[string]string {
	out := map[string]string{}
	for k, p := range f.ncProps(ctx, e.disk, e.path, fi) {
		out[k.Space+" "+k.Local] = string(p.InnerXML)
	}
	out["DAV: displayname"] = esc(fi.Name())
	out["DAV: getlastmodified"] = esc(fi.ModTime().UTC().Format(http.TimeFormat))
	if fi.IsDir() {
		out["DAV: resourcetype"] = "<d:collection/>"
	} else {
		out["DAV: resourcetype"] = ""
		out["DAV: getcontentlength"] = strconv.FormatInt(fi.Size(), 10)
		out["DAV: getetag"] = esc(strongETag(fi))
	}
	out[ncNS+" owner-id"] = esc(f.u.Username)
	out[ncNS+" owner-display-name"] = esc(f.u.Username)
	out[ncNS+" share-types"] = ""
	return out
}

// ncNextcloudProps adds the properties shared by PROPFIND and SEARCH that
// the phone apps look at: content type and whether a preview exists.
func ncNextcloudProps(th *thumbs.Thumbs, name string, isDir bool) map[xml.Name]string {
	out := map[xml.Name]string{
		{Space: "DAV:", Local: "getcontenttype"}: esc(contentType(name, isDir)),
	}
	prev := "false"
	if !isDir && th != nil && th.Supported(name) {
		prev = "true"
	}
	out[xml.Name{Space: "http://nextcloud.org/ns", Local: "has-preview"}] = prev
	return out
}

// emptyReport answers REPORT (favorites, oc:filter-files): Browsy has no
// favorites, so the list is empty.
func emptyReport(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n"+`<d:multistatus xmlns:d="DAV:"></d:multistatus>`)
}
