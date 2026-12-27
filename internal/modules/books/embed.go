package books

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/beevik/etree"

	"github.com/GatoSerio/browsy/internal/xmlsafe"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Details typed in Browsy are written into the copy of an EPUB that an
// e-reader downloads. The file on the disk stays as it is.

// withDetails is a copy of an EPUB with the book's details, and its cover if
// one is given. The file it returns is already deleted, as in kepub.
func (l *library) withDetails(ctx context.Context, epub *os.File, m Meta, cover []byte) (*os.File, error) {
	st, err := epub.Stat()
	if err != nil {
		return nil, err
	}
	dir, err := l.CacheDir()
	if err != nil {
		return nil, err
	}
	out, err := os.CreateTemp(dir, "epub-*")
	if err != nil {
		return nil, err
	}
	os.Remove(out.Name())
	if err = rewriteEPUB(ctx, out, epub, st.Size(), m, cover); err == nil {
		_, err = out.Seek(0, io.SeekStart)
	}
	if err != nil {
		out.Close()
		return nil, err
	}
	return out, nil
}

const coverName = "browsy-cover.jpg"

func rewriteEPUB(ctx context.Context, w io.Writer, r io.ReaderAt, size int64, m Meta, cover []byte) error {
	z, err := ziplimit.NewReader(r, size)
	if err != nil {
		return err
	}
	f, err := zipFile(z, "META-INF/container.xml")
	if err != nil {
		return err
	}
	pkg, err := packagePath(f)
	f.Close()
	if err != nil {
		return err
	}
	at := slices.IndexFunc(z.File, func(f *zip.File) bool { return strings.EqualFold(f.Name, pkg) })
	if at < 0 {
		return errors.New("missing " + pkg)
	}
	for _, f := range z.File {
		if strings.EqualFold(f.Name, "META-INF/rights.xml") {
			return errDRM
		}
	}
	if f, err = z.File[at].Open(); err != nil {
		return err
	}
	opf, err := io.ReadAll(xmlsafe.NewReader(io.LimitReader(f, maxOPF)))
	f.Close()
	if err != nil {
		return err
	}
	if opf, err = editOPF(opf, m, len(cover) > 0); err != nil {
		return err
	}
	// Entries can lie on top of one another, so that a small file has far
	// more to copy than it is big.
	left := uint64(size)
	for _, f := range z.File {
		if f.CompressedSize64 > left {
			return errors.New("the file has more in it than fits")
		}
		left -= f.CompressedSize64
	}
	coverPath := path.Join(path.Dir(z.File[at].Name), coverName)
	out := zip.NewWriter(w)
	for i, f := range z.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		switch {
		case i == at:
			var fw io.Writer
			if fw, err = out.CreateHeader(&zip.FileHeader{Name: f.Name, Method: zip.Deflate, Modified: f.Modified}); err == nil {
				_, err = fw.Write(opf)
			}
		case len(cover) > 0 && f.Name == coverPath:
		case strings.HasSuffix(f.Name, "/"): // folders needn't be listed, and some are written wrongly
		default:
			err = out.Copy(f)
		}
		if err != nil {
			return err
		}
	}
	if len(cover) > 0 {
		fw, err := out.CreateHeader(&zip.FileHeader{Name: coverPath, Method: zip.Store})
		if err != nil {
			return err
		}
		if _, err := fw.Write(cover); err != nil {
			return err
		}
	}
	return out.Close()
}

var encodingRe = regexp.MustCompile(`(?i)^[^>]*\bencoding\s*=\s*["']([^"']+)["']`)

// editOPF puts the details in a package file, leaving the rest of it alone.
func editOPF(opf []byte, m Meta, cover bool) ([]byte, error) {
	if x := encodingRe.FindSubmatch(opf[:min(len(opf), 200)]); bytes.HasPrefix(bytes.TrimPrefix(opf, []byte("\ufeff")), []byte("<?xml")) && x != nil &&
		!strings.EqualFold(string(x[1]), "utf-8") {
		return nil, errors.New("the package file is not UTF-8")
	}
	doc := etree.NewDocument()
	if err := doc.ReadFromBytes(bytes.TrimPrefix(opf, []byte("\ufeff"))); err != nil {
		return nil, err
	}
	root := doc.Root()
	if root == nil {
		return nil, errors.New("empty package file")
	}
	md, manifest := child(root, "metadata"), child(root, "manifest")
	if md == nil || manifest == nil && cover {
		return nil, errors.New("the package file has no metadata")
	}
	if len(md.Child) > maxDetails {
		return nil, errors.New("the package file has too many details")
	}
	e := opfEdit{md: md, v3: strings.HasPrefix(root.SelectAttrValue("version", ""), "3")}
	for _, c := range md.ChildElements() {
		if c.Tag == "title" || c.Tag == "language" || c.Tag == "identifier" {
			e.dc = c.Space
		}
	}
	if e.dc == "" {
		e.dc = "dc"
	}
	if md.SelectAttr("xmlns:"+e.dc) == nil && root.SelectAttr("xmlns:"+e.dc) == nil {
		md.CreateAttr("xmlns:"+e.dc, "http://purl.org/dc/elements/1.1/")
	}
	uid := root.SelectAttrValue("unique-identifier", "")

	// What it says already stays as it is written: a description may have
	// more to it than its text, and an author the name to sort by.
	was, err := readOPF(bytes.NewReader(opf))
	if err != nil {
		return nil, err
	}
	was.tidy()
	if line(was.Title) != m.Title {
		e.set("title", m.Title)
	}
	if nameList(was.Authors) != nameList(m.Authors) {
		e.drop(func(c *etree.Element) bool {
			return c.Tag == "creator" && slices.Contains([]string{"", "aut"}, e.role(c))
		})
		for _, a := range m.Authors {
			e.add("creator", a.Name)
		}
	}
	if m.Language != "" && m.Language != was.Language { // a book must have one
		e.set("language", m.Language)
	}
	e.set("publisher", m.Publisher)
	if key(was.Description) != key(plain(m.Description)) {
		e.set("description", m.Description)
	}
	if d := e.first("date"); d == nil || yearOf(d.Text()) != m.Year {
		year := ""
		if m.Year > 0 {
			year = strconv.Itoa(m.Year)
		}
		e.set("date", year)
	}
	has := false
	e.drop(func(c *etree.Element) bool {
		if c.Tag != "identifier" {
			return false
		}
		n := isbn13(c.Text())
		has = has || n != "" && n == m.ISBN
		return n != "" && n != m.ISBN && (uid == "" || c.SelectAttrValue("id", "") != uid)
	})
	if m.ISBN != "" && !has {
		// First, as readers take the first one they find.
		c := etree.NewElement("identifier")
		c.Space = e.dc
		c.SetText("urn:isbn:" + m.ISBN)
		md.InsertChildAt(0, c)
	}
	if inSeries(was) != inSeries(m) {
		e.drop(func(c *etree.Element) bool {
			n := c.SelectAttrValue("name", "")
			return c.Tag == "meta" && (n == "calibre:series" || n == "calibre:series_index" || c.SelectAttrValue("property", "") == "belongs-to-collection")
		})
		if m.Series != "" {
			n := ""
			if m.SeriesIndex > 0 {
				n = strconv.FormatFloat(m.SeriesIndex, 'f', -1, 64)
			}
			e.meta("name", "calibre:series", "content", m.Series)
			if n != "" {
				e.meta("name", "calibre:series_index", "content", n)
			}
			if e.v3 {
				e.meta("property", "belongs-to-collection", "id", "browsy-series").SetText(m.Series)
				e.meta("refines", "#browsy-series", "property", "collection-type").SetText("series")
				if n != "" {
					e.meta("refines", "#browsy-series", "property", "group-position").SetText(n)
				}
			}
		}
	}
	if cover {
		had := 0
		for _, it := range manifest.ChildElements() {
			if it.SelectAttrValue("id", "") == "browsy-cover" {
				if had++; had > 10 { // ours is there once
					return nil, errors.New("the package file is odd")
				}
				manifest.RemoveChild(it)
				continue
			}
			if p := it.SelectAttr("properties"); p != nil && slices.Contains(strings.Fields(p.Value), "cover-image") {
				p.Value = strings.Join(slices.DeleteFunc(strings.Fields(p.Value), func(s string) bool { return s == "cover-image" }), " ")
				if p.Value == "" {
					it.RemoveAttr("properties")
				}
			}
		}
		it := manifest.CreateElement("item")
		it.Space = manifest.Space
		it.CreateAttr("id", "browsy-cover")
		it.CreateAttr("href", coverName)
		it.CreateAttr("media-type", "image/jpeg")
		if e.v3 {
			it.CreateAttr("properties", "cover-image")
		}
		e.drop(func(c *etree.Element) bool { return c.Tag == "meta" && c.SelectAttrValue("name", "") == "cover" })
		e.meta("name", "cover", "content", "browsy-cover")
	}
	return doc.WriteToBytes()
}

func child(e *etree.Element, tag string) *etree.Element {
	for _, c := range e.ChildElements() {
		if c.Tag == tag {
			return c
		}
	}
	return nil
}

type opfEdit struct {
	md *etree.Element
	dc string // the prefix of title, creator…
	v3 bool
	// roles are what "meta" elements say about others: id → role.
	roles map[string]string
}

func (e *opfEdit) first(tag string) *etree.Element { return child(e.md, tag) }

func (e *opfEdit) role(c *etree.Element) string {
	if r := c.SelectAttrValue("role", ""); r != "" {
		return r
	}
	if r := c.SelectAttrValue("opf:role", ""); r != "" {
		return r
	}
	if e.roles == nil {
		e.roles = map[string]string{}
		for _, m := range e.md.ChildElements() {
			id, ok := strings.CutPrefix(m.SelectAttrValue("refines", ""), "#")
			if _, known := e.roles[id]; ok && !known && m.Tag == "meta" && m.SelectAttrValue("property", "") == "role" {
				e.roles[id] = strings.TrimSpace(m.Text())
			}
		}
	}
	return e.roles[cmp.Or(c.SelectAttrValue("id", ""), "#")] // no id has a #
}

// drop removes elements, and what refines them.
func (e *opfEdit) drop(which func(*etree.Element) bool) {
	gone := map[string]bool{}
	var out []*etree.Element
	for _, c := range e.md.ChildElements() {
		if which(c) {
			out = append(out, c)
			if id := c.SelectAttrValue("id", ""); id != "" {
				gone["#"+id] = true
			}
		}
	}
	for _, c := range e.md.ChildElements() {
		if c.Tag == "meta" && gone[c.SelectAttrValue("refines", "")] {
			out = append(out, c)
		}
	}
	for _, c := range out {
		if c.Parent() != nil {
			e.md.RemoveChild(c)
		}
	}
}

func (e *opfEdit) add(tag, text string) {
	c := e.md.CreateElement(tag)
	c.Space = e.dc
	c.SetText(text)
}

// set leaves one element with this text; none if it is empty.
func (e *opfEdit) set(tag, text string) {
	keep := e.first(tag)
	e.drop(func(c *etree.Element) bool { return c.Tag == tag && (c != keep || text == "") })
	switch {
	case text == "":
	case keep == nil:
		e.add(tag, text)
	default:
		for i := len(keep.Child) - 1; i >= 0; i-- { // the first ones last: each moves those after it
			keep.RemoveChildAt(i)
		}
		keep.SetText(text)
	}
}

func (e *opfEdit) meta(attrs ...string) *etree.Element {
	c := e.md.CreateElement("meta")
	c.Space = e.md.Space
	for i := 0; i+1 < len(attrs); i += 2 {
		c.CreateAttr(attrs[i], attrs[i+1])
	}
	return c
}
