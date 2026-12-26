package books

import (
	"bytes"
	"embed"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Pages for an e-reader's own browser: old engines, slow grey screens. So
// no script, no modern CSS, page by page instead of scrolling.

//go:embed kobo.html
var koboFS embed.FS

var koboPages = template.Must(template.New("").Funcs(template.FuncMap{
	"upper":   strings.ToUpper,
	"at":      func(p string) string { return devicesAt + p },
	"fileURL": fileURL,
	"number":  func(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) },
	"authors": func(as []authorRef) string {
		var names []string
		for _, a := range as {
			names = append(names, a.Name)
		}
		return strings.Join(names, ", ")
	},
}).ParseFS(koboFS, "kobo.html"))

const (
	koboBooks    = 12 // to a page
	koboNameRows = 30
)

// readable are the formats an e-reader opens: audiobooks aren't.
var readable = []string{"epub", "azw3", "mobi", "cbz", "cbr", "pdf"}

type koboPage struct {
	Tab, Title string
	Refresh    string // address to go to after a few seconds
	Query      string
	Heading    string
	Note       string
	Code       string

	Books []*bookInfo
	Names []counted
	Book  *bookDetail
	Kobo  bool
	EPUB  bool
	Other []string // formats

	Page, Pages int
	Prev, Next  string
}

func (l *library) koboShow(w http.ResponseWriter, name string, p koboPage) {
	var b bytes.Buffer
	if err := koboPages.ExecuteTemplate(&b, name, p); err != nil {
		l.Error(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	b.WriteTo(w)
}

// koboDevice is device for these pages: an unknown e-reader goes to its code.
func (l *library) koboDevice(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request, bool) {
	w, r, ok := l.Device(w, r)
	if !ok {
		if r.URL.Query().Has("connected") {
			l.koboShow(w, "message", koboPage{Title: "Not connected", Note: "This browser didn’t keep its connection. Allow cookies in its settings and try again."})
			return w, r, false
		}
		name := "E-reader"
		if isKobo(r) {
			name = "Kobo"
		}
		ip, network, home := l.From(r)
		x := l.pairs.start(name, ip, network, home)
		http.Redirect(w, r, devicesAt+"/pair?s="+x.secret, http.StatusFound)
	}
	return w, r, ok
}

func (l *library) koboPair(w http.ResponseWriter, r *http.Request) {
	secret := r.URL.Query().Get("s")
	code, password := l.pairs.ask(secret)
	switch {
	case password != "":
		l.KeepDevice(w, r, password)
		http.Redirect(w, r, devicesAt+"/?connected=1", http.StatusFound)
	case code != "":
		l.koboShow(w, "pair", koboPage{Title: "Connect this e-reader", Code: code[:3] + " " + code[3:], Refresh: devicesAt + "/pair?s=" + secret})
	default:
		l.koboShow(w, "message", koboPage{Title: "This code has ended", Note: "Codes last 15 minutes and work once."})
	}
}

// pageOf reads ?p= and fills in the page's neighbours.
func (p *koboPage) pageOf(r *http.Request, total, size int) {
	p.Pages = max(1, (total+size-1)/size)
	to := func(n int) string {
		q := r.URL.Query()
		q.Del("connected")
		q.Set("p", strconv.Itoa(n))
		return r.URL.Path + "?" + q.Encode()
	}
	if p.Page > 1 {
		p.Prev = to(p.Page - 1)
	}
	if p.Page < p.Pages {
		p.Next = to(p.Page + 1)
	}
}

func pageNumber(r *http.Request) int { return int(min(max(num(r, "p"), 1), math.MaxInt32/200)) }

func (l *library) koboHome(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.koboDevice(w, r)
	if !ok {
		return
	}
	f := filterOf(r)
	f.formats = readable
	p := koboPage{Tab: "new", Title: "Books", Query: f.text, Page: pageNumber(r)}
	switch {
	case f.author >= 0:
		p.Tab, f.sort = "authors", "author"
	case f.series != "":
		p.Tab, p.Heading, f.sort = "series", f.series, "series"
	case f.shelf >= 0:
		p.Tab, f.sort = "shelves", "title"
	case f.text != "" || f.sort == "title":
		p.Tab, f.sort = "titles", "title"
	default:
		f.sort = "added"
	}
	if f.author >= 0 || f.shelf >= 0 {
		p.Heading = r.URL.Query().Get("name")
	}
	f.limit, f.offset = koboBooks, int64(p.Page-1)*koboBooks
	books, total, err := l.search(r, f)
	if err != nil {
		l.Error(w, err)
		return
	}
	p.Books = books
	if len(books) == 0 {
		p.Note = "No books here."
	}
	p.pageOf(r, total, koboBooks)
	l.koboShow(w, "books", p)
}

// koboNames is the list of authors, series or shelves.
func (l *library) koboNames(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.koboDevice(w, r)
	if !ok {
		return
	}
	p := koboPage{Tab: path.Base(r.URL.Path), Page: pageNumber(r)}
	all, err := l.namesFor(r, p.Tab, readable...)
	if err != nil {
		l.Error(w, err)
		return
	}
	p.Title = strings.ToUpper(p.Tab[:1]) + p.Tab[1:]
	if len(all) == 0 {
		p.Note = "None yet."
		if p.Tab == "shelves" {
			p.Note = "You have no shelves yet. Make them in Browsy, on a phone or computer."
		}
	}
	p.pageOf(r, len(all), koboNameRows)
	p.Names = pageSlice(all, p.Page, koboNameRows)
	l.koboShow(w, "names", p)
}

func pageSlice[T any](all []T, page, size int) []T {
	from := min((page-1)*size, len(all))
	return all[from:min(from+size, len(all))]
}

// namesFor lists authors, series or shelves, without the empty ones.
func (l *library) namesFor(r *http.Request, kind string, formats ...string) ([]counted, error) {
	switch kind {
	case "authors":
		return l.authorList(r, formats...)
	case "series":
		return l.seriesList(r, formats...)
	}
	return l.shelfList(r, formats...)
}

// namedQuery is the part of an address that lists one name's books.
func namedQuery(kind string, c counted) string {
	switch kind {
	case "authors":
		return url.Values{"author": {strconv.FormatInt(c.ID, 10)}, "name": {c.Name}}.Encode()
	case "series":
		return url.Values{"series": {c.Name}}.Encode()
	}
	return url.Values{"shelf": {strconv.FormatInt(c.ID, 10)}, "name": {c.Name}}.Encode()
}

// NameURL is a name's address, for the page.
func (p koboPage) NameURL(c counted) string { return devicesAt + "/?" + namedQuery(p.Tab, c) }

func (p koboPage) AuthorURL(a authorRef) string {
	return devicesAt + "/?" + namedQuery("authors", counted{ID: a.ID, Name: a.Name})
}

func (p koboPage) SeriesURL(s string) string {
	return devicesAt + "/?" + namedQuery("series", counted{Name: s})
}

func (l *library) koboBook(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.koboDevice(w, r)
	if !ok {
		return
	}
	b, err := l.load(r, idParam(r, "id"))
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		l.koboShow(w, "message", koboPage{Title: "No such book", Note: "It may have been moved or deleted."})
		return
	}
	p := koboPage{Title: b.Title, Book: b, Kobo: isKobo(r)}
	p.EPUB = asEPUB(b.Files) >= 0
	for _, f := range b.Files {
		if f.Format != "epub" && slices.Contains(readable, f.Format) && !slices.Contains(p.Other, f.Format) {
			p.Other = append(p.Other, f.Format)
		}
	}
	l.koboShow(w, "book", p)
}

// Info is the part of a book its addresses are made from, for the page.
func (b *bookDetail) Info() *bookInfo { return &b.bookInfo }
