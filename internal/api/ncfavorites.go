package api

import (
	"encoding/xml"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Favorites from the Nextcloud apps: the star sets oc:favorite with
// PROPPATCH, and the Favorites view asks for them with REPORT
// oc:filter-files. They are the same favorites as in Browsy.

type ncPropertyUpdate struct {
	Set    []ncPatchProp `xml:"DAV: set>prop"`
	Remove []ncPatchProp `xml:"DAV: remove>prop"`
}

type ncPatchProp struct {
	Props []ncAnyProp `xml:",any"`
}

type ncAnyProp struct {
	XMLName xml.Name
	Value   string `xml:",chardata"`
}

// ncProppatch answers PROPPATCH itself: only oc:favorite can be changed,
// and it needs only read access (it is the person's own list).
func (s *Server) ncProppatch(w http.ResponseWriter, r *http.Request, u *auth.User, href, target string) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	var req ncPropertyUpdate
	if err != nil || xml.Unmarshal(body, &req) != nil {
		http.Error(w, "bad PROPPATCH", http.StatusBadRequest)
		return
	}
	disk, rel := splitDav(target)
	fi, ok := s.placeInfo(u, disk, rel)
	if disk == "" || !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var okNames, badNames []xml.Name
	apply := func(list []ncPatchProp, set bool) {
		for _, p := range list {
			for _, pr := range p.Props {
				if pr.XMLName.Space == ncNS && pr.XMLName.Local == "favorite" {
					on := set && strings.TrimSpace(pr.Value) != "0" && strings.TrimSpace(pr.Value) != ""
					if s.setFavorite(u, disk, rel, on) == nil {
						okNames = append(okNames, pr.XMLName)
						continue
					}
				}
				badNames = append(badNames, pr.XMLName)
			}
		}
	}
	apply(req.Set, true)
	apply(req.Remove, false)

	if fi.IsDir() && !strings.HasSuffix(href, "/") {
		href += "/"
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<d:multistatus xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns"><d:response><d:href>`)
	xml.EscapeText(&b, []byte(href))
	b.WriteString("</d:href>")
	for _, st := range []struct {
		names  []xml.Name
		status string
	}{{okNames, "200 OK"}, {badNames, "403 Forbidden"}} {
		if len(st.names) == 0 {
			continue
		}
		b.WriteString("<d:propstat><d:prop>")
		for _, n := range st.names {
			b.WriteString(xmlElem(n, ""))
		}
		b.WriteString("</d:prop><d:status>HTTP/1.1 " + st.status + "</d:status></d:propstat>")
	}
	b.WriteString("</d:response></d:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, b.String())
}

type ncFilterFiles struct {
	Prop  sqProp `xml:"DAV: prop"`
	Rules struct {
		Favorite string `xml:"http://owncloud.org/ns favorite"`
	} `xml:"http://owncloud.org/ns filter-rules"`
}

// ncReport answers REPORT oc:filter-files with the person's favorites.
// Other filters (tags, shares) aren't kept by Browsy: an empty list.
func (s *Server) ncReport(w http.ResponseWriter, r *http.Request, u *auth.User) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	var req ncFilterFiles
	if err != nil || xml.Unmarshal(body, &req) != nil || strings.TrimSpace(req.Rules.Favorite) != "1" {
		emptyReport(w)
		return
	}
	// The scope is the folder the REPORT was sent to: /remote.php/dav/files/<user>[/disk[/path]].
	scope := ""
	if _, rest, ok := strings.Cut(path.Clean(r.URL.Path), "/files/"); ok {
		if _, after, ok := strings.Cut(rest, "/"); ok {
			scope = after
		}
	}
	sDisk, sRel := s.ncSplit(u, scope)
	var hits []sqEntry
	for _, it := range s.placeList(r.Context(), u, `SELECT disk, path, '', created_at FROM favorites WHERE user_id = ? ORDER BY disk, path`, 1000) {
		if sDisk != "" && (it.Disk != sDisk || !covers(sRel, it.Path)) {
			continue
		}
		if it.Path == "" {
			continue // a whole disk: the apps list disks at the top already
		}
		// placeList checked access and resolved links already.
		hits = append(hits, sqEntry{disk: it.Disk, path: it.Path, name: it.Name, isDir: it.IsDir, size: it.Size, mtime: it.MTime.Unix(),
			ctype: contentType(it.Name, it.IsDir)})
	}
	want := propNames(req.Prop)
	if len(want) == 0 {
		want = []xml.Name{{Space: "DAV:", Local: "getetag"}, {Space: ncNS, Local: "fileid"}, {Space: ncNS, Local: "favorite"}}
	}
	s.ncSearchResponse(w, r, u, want, hits)
}
