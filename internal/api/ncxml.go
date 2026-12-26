package api

import (
	"encoding/xml"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// The webdav package writes its multistatus answers with a "D:" prefix and
// declares the ownCloud and Nextcloud properties inline, as
// <permissions xmlns="http://owncloud.org/ns">. That is valid XML, but the
// Nextcloud iOS app (older NextcloudKit versions) looks properties up by
// their literal names, "d:response", "oc:id", and so finds no files at all.
// For the Nextcloud apps PROPFIND answers are rewritten on the fly with the
// prefixes Nextcloud itself uses, declared once on the root element.

var ncPrefixes = []struct{ ns, prefix string }{
	{"DAV:", "d"},
	{"http://sabredav.org/ns", "s"},
	{"http://owncloud.org/ns", "oc"},
	{"http://nextcloud.org/ns", "nc"},
	{"http://open-collaboration-services.org/ns", "x1"},
	{"http://open-cloud-mesh.org/ns", "x2"},
}

// ncPrefixWriter passes a 207 Multi-Status body through ncRewritePrefixes;
// anything else goes out unchanged. finish must be called once the handler
// is done writing.
type ncPrefixWriter struct {
	http.ResponseWriter
	pw   *io.PipeWriter
	done chan struct{}
	set  bool
}

func newNCPrefixWriter(w http.ResponseWriter) *ncPrefixWriter {
	return &ncPrefixWriter{ResponseWriter: w}
}

func (p *ncPrefixWriter) WriteHeader(code int) {
	if !p.set {
		p.set = true
		if code == http.StatusMultiStatus {
			p.Header().Del("Content-Length")
			pr, pw := io.Pipe()
			p.pw, p.done = pw, make(chan struct{})
			out := p.ResponseWriter
			go func() {
				defer close(p.done)
				if err := ncRewritePrefixes(out, pr); err != nil {
					pr.CloseWithError(err) // unblock the handler; the answer is cut short
				}
			}()
		}
	}
	p.ResponseWriter.WriteHeader(code)
}

func (p *ncPrefixWriter) Write(b []byte) (int, error) {
	if !p.set {
		p.WriteHeader(http.StatusOK)
	}
	if p.pw != nil {
		return p.pw.Write(b)
	}
	return p.ResponseWriter.Write(b)
}

func (p *ncPrefixWriter) finish() {
	if p.pw != nil {
		p.pw.Close()
		<-p.done
	}
}

// ncRewritePrefixes copies an XML document from src to dst with the
// namespace prefixes of ncPrefixes, declared on the root element.
func ncRewritePrefixes(dst io.Writer, src io.Reader) error {
	known := map[string]string{}
	for _, p := range ncPrefixes {
		known[p.ns] = p.prefix
	}
	var b strings.Builder
	flush := func() error {
		if b.Len() == 0 {
			return nil
		}
		_, err := io.WriteString(dst, b.String())
		b.Reset()
		return err
	}
	// name gives an element or attribute its prefix; an unknown namespace
	// gets one declared on the element that uses it.
	extra := 0
	name := func(n xml.Name, decls *[]string) string {
		if n.Space == "" {
			return n.Local
		}
		p, ok := known[n.Space]
		if !ok {
			extra++
			p = "x" + strconv.Itoa(len(ncPrefixes)+extra)
			*decls = append(*decls, " xmlns:"+p+`="`+xmlEsc(n.Space)+`"`)
		}
		return p + ":" + n.Local
	}
	dec := xml.NewDecoder(src)
	root := true
	open := false     // a start tag waits for its ">" or "/>"
	var tags []string // open elements, as written
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if _, isEnd := tok.(xml.EndElement); open && !isEnd {
			b.WriteString(">")
			open = false
		}
		switch t := tok.(type) {
		case xml.ProcInst:
			if t.Target == "xml" {
				b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
			}
		case xml.StartElement:
			var decls []string
			tag := name(t.Name, &decls)
			tags = append(tags, tag)
			b.WriteString("<" + tag)
			if root {
				for _, p := range ncPrefixes {
					b.WriteString(" xmlns:" + p.prefix + `="` + p.ns + `"`)
				}
				root = false
			}
			var attrs []string
			for _, a := range t.Attr {
				if a.Name.Space == "xmlns" || (a.Name.Space == "" && a.Name.Local == "xmlns") {
					continue
				}
				attrs = append(attrs, " "+name(a.Name, &decls)+`="`+xmlEsc(a.Value)+`"`)
			}
			b.WriteString(strings.Join(decls, ""))
			b.WriteString(strings.Join(attrs, ""))
			open = true
		case xml.EndElement:
			tag := tags[len(tags)-1]
			tags = tags[:len(tags)-1]
			if open {
				b.WriteString("/>")
				open = false
			} else {
				b.WriteString("</" + tag + ">")
			}
		case xml.CharData:
			xml.EscapeText(&b, t)
		}
		if b.Len() > 32<<10 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}
