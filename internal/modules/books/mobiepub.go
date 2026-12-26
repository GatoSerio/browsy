package books

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The pages and the package of the EPUB that a Kindle book becomes.

func unescape(s string) string { return html.UnescapeString(s) }

// clean is text as XML can have it.
func clean(s string) string {
	return html.EscapeString(strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff {
			return -1
		}
		return r
	}, s))
}

var namedEntity = regexp.MustCompile(`&[A-Za-z][A-Za-z0-9]*;`)

// asXHTML is a page of a new book. It is XHTML already, unless whoever made
// it was careless.
func asXHTML(s string) string {
	s = namedEntity.ReplaceAllStringFunc(s, func(e string) string {
		switch e {
		case "&amp;", "&lt;", "&gt;", "&quot;", "&apos;":
			return e
		}
		return clean(unescape(e))
	})
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		if _, err := d.Token(); errors.Is(err, io.EOF) {
			return s
		} else if err != nil {
			break
		}
	}
	return oldXHTML(s, nil, nil)
}

var (
	goodName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)
	goodSize = regexp.MustCompile(`^-?\d{1,4}(\.\d+)?(em|px|pt|%)?$`)
)

// oldXHTML writes a page of an old book as XHTML. link and picture say where
// a place in the text, and a picture, are now.
func oldXHTML(s string, link, picture func(string) string) string {
	var w strings.Builder
	w.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<html xmlns="http://www.w3.org/1999/xhtml"><head><title></title>`)
	doc, err := xhtml.Parse(strings.NewReader(s))
	if err != nil {
		w.WriteString("</head><body></body></html>")
		return w.String()
	}
	var walk func(n *xhtml.Node)
	inside := func(n *xhtml.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	var body *xhtml.Node
	var find func(n *xhtml.Node)
	find = func(n *xhtml.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.DataAtom == atom.Body:
				body = c
			case c.DataAtom == atom.Link:
				walk(c)
			case c.DataAtom == atom.Html || c.DataAtom == atom.Head:
				find(c)
			}
		}
	}
	walk = func(n *xhtml.Node) {
		if n.Type == xhtml.TextNode {
			w.WriteString(clean(n.Data))
			return
		}
		if n.Type != xhtml.ElementNode || n.DataAtom == atom.Script || n.DataAtom == atom.Style || n.Data == "guide" {
			return
		}
		if !goodName.MatchString(n.Data) { // Mobipocket's own
			inside(n)
			return
		}
		w.WriteString("<" + n.Data)
		if n.Data == "svg" {
			w.WriteString(` xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"`)
		}
		attr := func(k, v string) { w.WriteString(" " + k + `="` + clean(v) + `"`) }
		style, src := "", ""
		block := n.DataAtom == atom.P || n.DataAtom == atom.Div || n.DataAtom == atom.Blockquote || n.DataAtom == atom.Li
		for _, a := range n.Attr {
			k := strings.ToLower(a.Key)
			switch {
			case k == "filepos" && link != nil:
				if h := link(strings.TrimSpace(a.Val)); h != "" {
					attr("href", h)
				}
			case k == "recindex" && picture != nil:
				src = a.Val
			case (k == "hirecindex" || k == "lowrecindex") && picture != nil:
				if src == "" {
					src = a.Val
				}
			case block && (k == "height" || k == "width") && goodSize.MatchString(a.Val):
				// Space before it, and of its first line.
				what := map[string]string{"height": "margin-top", "width": "text-indent"}[k]
				v := a.Val
				if v[len(v)-1] <= '9' {
					v += "px"
				}
				style += what + ":" + v + ";"
			case block && k == "align" && goodName.MatchString(a.Val):
				style += "text-align:" + strings.ToLower(a.Val) + ";"
			case k == "style":
				style += a.Val
			case strings.HasPrefix(k, "on") || strings.HasPrefix(k, "xmlns"):
			case a.Namespace == "xlink" && goodName.MatchString(a.Key):
				attr("xlink:"+a.Key, a.Val)
			case a.Namespace == "" && goodName.MatchString(a.Key):
				attr(a.Key, a.Val)
			}
		}
		if src != "" {
			if name := picture(src); name != "" {
				attr("src", name)
			}
		}
		if style != "" {
			attr("style", style)
		}
		switch n.DataAtom {
		case atom.Br, atom.Hr, atom.Img, atom.Input, atom.Col, atom.Wbr, atom.Area, atom.Base, atom.Embed, atom.Link, atom.Meta, atom.Param, atom.Source, atom.Track:
			w.WriteString("/>")
			return
		}
		w.WriteString(">")
		inside(n)
		w.WriteString("</" + n.Data + ">")
	}
	find(doc)
	w.WriteString("</head>")
	if body == nil {
		w.WriteString("<body></body>")
	} else {
		walk(body)
	}
	w.WriteString("</html>\n")
	return w.String()
}

func (e *rebuilt) write(w io.Writer) error {
	z := zip.NewWriter(w)
	add := func(name string, b []byte, method uint16) error {
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err == nil {
			_, err = f.Write(b)
		}
		return err
	}
	if err := add("mimetype", []byte("application/epub+zip"), zip.Store); err != nil {
		return err
	}
	if err := add("META-INF/container.xml", []byte(`<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`), zip.Deflate); err != nil {
		return err
	}
	cover := ""
	if n := e.cover(); n >= 0 {
		cover = e.picture(n)
	}
	m := e.meta()
	m.tidy()
	var o, manifest strings.Builder
	o.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<package xmlns="http://www.idpf.org/2007/opf" version="2.0" unique-identifier="id"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">`)
	id := m.ISBN
	if id == "" {
		id = "kindle-" + key(m.Title)
	}
	if m.Title == "" {
		m.Title = "Untitled"
	}
	if m.Language == "" {
		m.Language = "und"
	}
	fmt.Fprintf(&o, `<dc:identifier id="id">%s</dc:identifier><dc:title>%s</dc:title><dc:language>%s</dc:language>`, clean(id), clean(m.Title), clean(m.Language))
	for _, a := range m.Authors {
		fmt.Fprintf(&o, `<dc:creator opf:role="aut">%s</dc:creator>`, clean(a.Name))
	}
	if m.Publisher != "" {
		fmt.Fprintf(&o, `<dc:publisher>%s</dc:publisher>`, clean(m.Publisher))
	}
	if m.Description != "" {
		fmt.Fprintf(&o, `<dc:description>%s</dc:description>`, clean(m.Description))
	}
	if m.Year > 0 {
		fmt.Fprintf(&o, `<dc:date>%04d</dc:date>`, m.Year)
	}
	for _, name := range sortedKeys(e.files) {
		n := e.files[name]
		ext := path.Ext(name)[1:]
		fmt.Fprintf(&manifest, `<item id="%s" href="%s" media-type="%s"/>`, strings.TrimSuffix(name, "."+ext), name, mediaTypes[ext])
		method, b := zip.Store, []byte(nil)
		if n < 0 {
			method, b = zip.Deflate, []byte(e.decode(e.flows[-n]))
		} else {
			b, _ = e.resource(n)
		}
		if err := add("OEBPS/"+name, b, method); err != nil {
			return err
		}
	}
	if cover != "" {
		fmt.Fprintf(&o, `<meta name="cover" content="%s"/>`, strings.TrimSuffix(cover, path.Ext(cover)))
	}
	o.WriteString(`</metadata><manifest><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>`)
	o.WriteString(manifest.String())
	spine := ""
	for i, p := range e.pages {
		name := pageName(i)
		fmt.Fprintf(&o, `<item id="p%d" href="%s" media-type="application/xhtml+xml"/>`, i+1, name)
		spine += fmt.Sprintf(`<itemref idref="p%d"/>`, i+1)
		if err := add("OEBPS/"+name, []byte(p), zip.Deflate); err != nil {
			return err
		}
	}
	o.WriteString(`</manifest><spine toc="ncx">` + spine + "</spine></package>\n")
	if err := add("OEBPS/content.opf", []byte(o.String()), zip.Deflate); err != nil {
		return err
	}
	if err := add("OEBPS/toc.ncx", []byte(e.ncx(id, m.Title)), zip.Deflate); err != nil {
		return err
	}
	return z.Close()
}

func (e *rebuilt) ncx(id, title string) string {
	var o strings.Builder
	fmt.Fprintf(&o, `<?xml version="1.0" encoding="utf-8"?>`+"\n"+`<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1"><head><meta name="dtb:uid" content="%s"/></head><docTitle><text>%s</text></docTitle><navMap>`, clean(id), clean(title))
	toc := e.toc
	if len(toc) == 0 { // one is needed
		toc = []tocLine{{label: title, href: pageName(0)}}
	}
	open := 0
	for i, t := range toc {
		// An entry can be at most one deeper than the last.
		for ; open > min(t.depth, open); open-- {
			o.WriteString("</navPoint>")
		}
		fmt.Fprintf(&o, `<navPoint id="n%d" playOrder="%d"><navLabel><text>%s</text></navLabel><content src="%s"/>`, i+1, i+1, clean(t.label), clean(t.href))
		open++
	}
	o.WriteString(strings.Repeat("</navPoint>", open) + "</navMap></ncx>\n")
	return o.String()
}

// ---- in the library ----

// readKindle gets a Kindle book's details, and keeps its cover.
func (l *library) readKindle(r io.ReaderAt, size int64, print string) (m Meta, locked bool, err error) {
	b, err := openMobi(r, size)
	if err != nil {
		return m, false, err
	}
	if _, err := l.keepKindleCover(b, print); err != nil {
		slog.Debug("books: cover", "err", err)
	}
	return b.meta(), b.locked(), nil
}

func (l *library) keepKindleCover(m *mobi, print string) (name string, err error) {
	defer func() { // the picture can be anything
		if p := recover(); p != nil {
			err = fmt.Errorf("picture: %v", p)
		}
	}()
	b, err := m.coverPicture()
	if err != nil {
		return "", err
	}
	return l.saveCover(b, print)
}

// unmobi makes an EPUB of a Kindle book. The file it returns is already
// deleted, as in convert.
func (l *library) unmobi(ctx context.Context, f *os.File) (*os.File, error) {
	return l.convert(ctx, "unmobi", f)
}

// asEPUB is which of a book's files goes out as an EPUB: one that is, or
// else a Kindle one that can be made into it. -1: none.
func asEPUB(files []fileInfo) int {
	if i := slices.IndexFunc(files, func(f fileInfo) bool { return f.Format == "epub" }); i >= 0 {
		return i
	}
	return slices.IndexFunc(files, func(f fileInfo) bool { return isKindle(f.Format) && !f.Locked })
}

// unmobiCommand is the process: a Kindle book on stdin, an EPUB on stdout.
func unmobiCommand() error {
	size, err := limited(20) // the text is compressed again, but not as well
	if err != nil {
		return err
	}
	return mobiToEPUB(os.Stdin, size, os.Stdout)
}
