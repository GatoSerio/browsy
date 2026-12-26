package books

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// An OPDS 1.2 catalog: how reading apps (KOReader, Moon+ Reader, Librera…)
// browse and download from a library. They log in with an app password.

const (
	opdsAt     = devicesAt + "/opds"
	opdsSize   = 50 // entries to a page
	navType    = "application/atom+xml;profile=opds-catalog;kind=navigation"
	acqType    = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	searchType = "application/opensearchdescription+xml"
)

type atomFeed struct {
	XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string   `xml:"id"`
	Title   string   `xml:"title"`
	Updated string   `xml:"updated"`
	Author  atomName `xml:"author"`
	Links   []atomLink
	Entries []atomEntry
}

type atomName struct {
	Name string `xml:"name"`
}

type atomLink struct {
	XMLName xml.Name `xml:"link"`
	Rel     string   `xml:"rel,attr,omitempty"`
	Href    string   `xml:"href,attr"`
	Type    string   `xml:"type,attr"`
	Title   string   `xml:"title,attr,omitempty"`
	Length  int64    `xml:"length,attr,omitempty"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type atomEntry struct {
	XMLName xml.Name   `xml:"entry"`
	ID      string     `xml:"id"`
	Title   string     `xml:"title"`
	Updated string     `xml:"updated"`
	Authors []atomName `xml:"author"`
	Issued  string     `xml:"http://purl.org/dc/terms/ issued,omitempty"`
	Content *atomText  `xml:"content"`
	Links   []atomLink
}

func stamp(unix int64) string { return time.Unix(unix, 0).UTC().Format(time.RFC3339) }

func (l *library) feed(w http.ResponseWriter, r *http.Request, kind, title string, f atomFeed) {
	f.ID, f.Title, f.Author = "urn:browsy:books:"+r.URL.RequestURI(), title, atomName{"Browsy"}
	f.Updated = time.Now().UTC().Format(time.RFC3339)
	f.Links = append([]atomLink{
		{Rel: "self", Href: r.URL.RequestURI(), Type: kind},
		{Rel: "start", Href: opdsAt, Type: navType},
		{Rel: "search", Href: opdsAt + "/search.xml", Type: searchType},
		// Apps that don't read the description take the address itself.
		{Rel: "search", Href: opdsAt + "/books?q={searchTerms}", Type: "application/atom+xml"},
	}, f.Links...)
	sendXML(w, kind+";charset=utf-8", f)
}

func sendXML(w http.ResponseWriter, kind string, v any) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, xml.Header)
	xml.NewEncoder(w).Encode(v)
}

func navEntry(title, about, href, kind string) atomEntry {
	return atomEntry{ID: "urn:browsy:books:" + href, Title: title, Updated: stamp(0), Content: &atomText{"text", about},
		Links: []atomLink{{Rel: "subsection", Href: href, Type: kind}}}
}

func (l *library) opdsRoot(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.device(w, r)
	if !ok {
		return
	}
	l.feed(w, r, navType, "Books", atomFeed{Entries: []atomEntry{
		navEntry("Newest", "The last books to come in", opdsAt+"/books?sort=added", acqType),
		navEntry("Titles", "Every book", opdsAt+"/books?sort=title", acqType),
		navEntry("Authors", "Books by author", opdsAt+"/authors", navType),
		navEntry("Series", "Books by series", opdsAt+"/series", navType),
		navEntry("Shelves", "Yours, and those everyone sees", opdsAt+"/shelves", navType),
	}})
}

// neighbours links a page to the ones around it.
func neighbours(r *http.Request, page, total int, kind string) []atomLink {
	var out []atomLink
	add := func(rel string, n int) {
		q := r.URL.Query()
		q.Set("p", strconv.Itoa(n))
		out = append(out, atomLink{Rel: rel, Href: r.URL.Path + "?" + q.Encode(), Type: kind})
	}
	if page > 1 {
		add("previous", page-1)
	}
	if page*opdsSize < total {
		add("next", page+1)
	}
	return out
}

func (l *library) opdsNames(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.device(w, r)
	if !ok {
		return
	}
	kind := path.Base(r.URL.Path)
	all, err := l.namesFor(r, kind)
	if err != nil {
		l.Error(w, err)
		return
	}
	page := pageNumber(r)
	f := atomFeed{Links: neighbours(r, page, len(all), navType)}
	for _, c := range pageSlice(all, page, opdsSize) {
		about := fmt.Sprintf("%d books", c.Books)
		if c.Books == 1 {
			about = "1 book"
		}
		f.Entries = append(f.Entries, navEntry(c.Name, about, opdsAt+"/books?"+namedQuery(kind, c), acqType))
	}
	l.feed(w, r, navType, strings.ToUpper(kind[:1])+kind[1:], f)
}

func (l *library) opdsBooks(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.device(w, r)
	if !ok {
		return
	}
	q := filterOf(r)
	page := pageNumber(r)
	q.limit, q.offset = opdsSize, int64(page-1)*opdsSize
	title := "Books"
	switch {
	case q.series != "":
		q.sort, title = "series", q.series
	case q.author >= 0 || q.shelf >= 0:
		if n := r.URL.Query().Get("name"); n != "" {
			title = line(n)
		}
	case q.text != "":
		title = "Search: " + line(q.text)
	}
	books, total, err := l.search(r, q)
	if err != nil {
		l.Error(w, err)
		return
	}
	about, err := l.descriptions(r, books)
	if err != nil {
		l.Error(w, err)
		return
	}
	f := atomFeed{Links: neighbours(r, page, total, acqType)}
	for _, b := range books {
		e := atomEntry{ID: fmt.Sprintf("urn:browsy:book:%d", b.ID), Title: b.Title}
		var newest int64
		for _, a := range b.Authors {
			e.Authors = append(e.Authors, atomName{a.Name})
		}
		cover := fmt.Sprintf("%s/cover/%d", devicesAt, b.ID)
		e.Links = append(e.Links,
			atomLink{Rel: "http://opds-spec.org/image", Href: cover + "?size=1600", Type: "image/jpeg"},
			atomLink{Rel: "http://opds-spec.org/image/thumbnail", Href: cover, Type: "image/jpeg"})
		epub := asEPUB(b.Files)
		for i, x := range b.Files {
			newest = max(newest, x.MTime)
			if i == epub && x.Format != "epub" { // made as it is downloaded
				e.Links = append(e.Links, atomLink{Rel: "http://opds-spec.org/acquisition", Href: fileURL(b, "epub"), Type: mimeTypes["epub"]})
			}
			e.Links = append(e.Links, atomLink{Rel: "http://opds-spec.org/acquisition", Href: fileURL(b, x.Format), Type: mimeTypes[asSent(b, x.Format)], Length: x.Size})
			if i == epub {
				e.Links = append(e.Links, atomLink{Rel: "http://opds-spec.org/acquisition", Href: fileURL(b, "kepub"), Type: "application/kepub+zip", Title: "KEPUB"})
			}
		}
		e.Updated = stamp(newest)
		if b.Year > 0 {
			e.Issued = fmt.Sprintf("%04d", b.Year)
		}
		text := about[b.ID]
		if b.Series != "" {
			s := b.Series
			if b.SeriesIndex != 0 {
				s += ", book " + strconv.FormatFloat(b.SeriesIndex, 'f', -1, 64)
			}
			text = strings.TrimSpace(s + "\n\n" + text)
		}
		if text != "" {
			e.Content = &atomText{"text", text}
		}
		f.Entries = append(f.Entries, e)
	}
	l.feed(w, r, acqType, title, f)
}

func (l *library) descriptions(r *http.Request, books []*bookInfo) (map[int64]string, error) {
	out := map[int64]string{}
	if len(books) == 0 {
		return out, nil
	}
	var ids []any
	for _, b := range books {
		ids = append(ids, b.ID)
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT id, description FROM books_books WHERE id IN (?`+strings.Repeat(`,?`, len(ids)-1)+`)`, ids...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var s string
		if err := rows.Scan(&id, &s); err != nil {
			return nil, err
		}
		out[id] = s
	}
	return out, rows.Err()
}

// opdsSearch tells apps how to search.
func (l *library) opdsSearch(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.device(w, r)
	if !ok {
		return
	}
	type osURL struct {
		Type     string `xml:"type,attr"`
		Template string `xml:"template,attr"`
	}
	base := url.URL{Scheme: "http", Host: r.Host}
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		base.Scheme = "https"
	}
	sendXML(w, searchType, struct {
		XMLName     xml.Name `xml:"http://a9.com/-/spec/opensearch/1.1/ OpenSearchDescription"`
		ShortName   string
		Description string
		URL         osURL `xml:"Url"`
	}{ShortName: "Books", Description: "Search the books in Browsy", URL: osURL{acqType, base.String() + opdsAt + "/books?q={searchTerms}"}})
}
