package thumbs

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"unicode"

	"github.com/GatoSerio/browsy/internal/xmlsafe"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Comics (.cbz) and e-books (.epub) are zip files; their thumbnail is the
// first page or the cover, taken out into a temporary file and then
// treated as any picture.

const maxCover = 50 << 20

var imageExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".avif": true, ".bmp": true}

func isBook(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".cbz", ".epub":
		return true
	}
	return false
}

// coverFile writes the cover of the comic or book at abs into dir and
// returns its path.
func coverFile(abs, name, dir string) (string, error) {
	// ziplimit refuses a central directory listing millions of entries,
	// which archive/zip would otherwise read into memory in full.
	z, err := ziplimit.OpenReader(abs)
	if err != nil {
		return "", err
	}
	defer z.Close()
	var f *zip.File
	if strings.EqualFold(path.Ext(name), ".epub") {
		f = epubCover(z.Reader)
	} else {
		f = firstPage(z.Reader)
	}
	if f == nil || f.UncompressedSize64 > maxCover {
		return "", ErrNoThumb
	}
	r, err := f.Open()
	if err != nil {
		return "", err
	}
	defer r.Close()
	out, err := os.CreateTemp(dir, "cover-*"+strings.ToLower(path.Ext(f.Name)))
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, io.LimitReader(r, maxCover))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(out.Name())
		return "", err
	}
	return out.Name(), nil
}

func firstPage(z *zip.Reader) *zip.File {
	var pages []*zip.File
	for _, f := range z.File {
		base := path.Base(f.Name)
		if imageExt[strings.ToLower(path.Ext(f.Name))] && !strings.HasPrefix(f.Name, "__MACOSX/") && !strings.HasPrefix(base, ".") {
			pages = append(pages, f)
		}
	}
	sort.Slice(pages, func(i, j int) bool { return naturalLess(pages[i].Name, pages[j].Name) })
	if len(pages) == 0 {
		return nil
	}
	return pages[0]
}

// naturalLess orders "page2" before "page10", ignoring case.
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		da, db := unicode.IsDigit(rune(a[0])), unicode.IsDigit(rune(b[0]))
		if da && db {
			na, nb := digits(a), digits(b)
			ta, tb := strings.TrimLeft(na, "0"), strings.TrimLeft(nb, "0")
			if len(ta) != len(tb) {
				return len(ta) < len(tb)
			}
			if ta != tb {
				return ta < tb
			}
			a, b = a[len(na):], b[len(nb):]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digits(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

func open(z *zip.Reader, name string) *zip.File {
	for _, f := range z.File {
		if strings.EqualFold(f.Name, name) {
			return f
		}
	}
	return nil
}

func readXML(f *zip.File, v any) error {
	if f == nil || f.UncompressedSize64 > 4<<20 {
		return errors.New("missing or too big")
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	// xmlsafe bounds nesting and attributes, which the decoder keeps in
	// memory as it goes.
	return xml.NewDecoder(xmlsafe.NewReader(io.LimitReader(r, 4<<20))).Decode(v)
}

// epubCover follows the book's package file to its cover picture.
func epubCover(z *zip.Reader) *zip.File {
	var container struct {
		Rootfiles []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if readXML(open(z, "META-INF/container.xml"), &container) != nil || len(container.Rootfiles) == 0 {
		return nil
	}
	opfPath := container.Rootfiles[0].Path
	var opf struct {
		Meta []struct {
			Name    string `xml:"name,attr"`
			Content string `xml:"content,attr"`
		} `xml:"metadata>meta"`
		Items []struct {
			ID    string `xml:"id,attr"`
			Href  string `xml:"href,attr"`
			Type  string `xml:"media-type,attr"`
			Props string `xml:"properties,attr"`
		} `xml:"manifest>item"`
	}
	if readXML(open(z, opfPath), &opf) != nil {
		return nil
	}
	coverID := ""
	for _, m := range opf.Meta {
		if m.Name == "cover" {
			coverID = m.Content
		}
	}
	pick := -1
	for i, it := range opf.Items {
		if !strings.HasPrefix(it.Type, "image/") {
			continue
		}
		switch {
		case strings.Contains(" "+it.Props+" ", " cover-image "):
			pick = i
		case it.ID == coverID && pick < 0:
			pick = i
		}
	}
	if pick < 0 {
		// Last resort: a picture called cover.
		for i, it := range opf.Items {
			if strings.HasPrefix(it.Type, "image/") && strings.Contains(strings.ToLower(it.ID+it.Href), "cover") {
				pick = i
				break
			}
		}
	}
	if pick < 0 {
		return nil
	}
	href := opf.Items[pick].Href
	if u, err := url.PathUnescape(href); err == nil {
		href = u
	}
	return open(z, path.Join(path.Dir(opfPath), href))
}
