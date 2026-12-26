package api

import (
	"context"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/auth"
)

// The apps' "Deleted files" screen: Nextcloud's trash bin over WebDAV, on
// Browsy's trash. Items show where the user may change the folder they came
// from, as in the web app.
//
//	PROPFIND /remote.php/dav/trashbin/<user>/trash       list
//	MOVE     .../trash/<item> → .../restore/<item>       restore
//	DELETE   .../trash/<item>                            delete for good
//	DELETE   .../trash                                   empty the trash
//
// An item is named as in Nextcloud, "<name>.d<deletion time>", with
// Browsy's ID after it so two deletions in the same second stay apart.

func ncTrashName(t trashItem) string {
	return fmt.Sprintf("%s.d%d.%s", t.Name, t.DeletedAt.Unix(), t.ID)
}

// ncTrashFileID is a stable synthetic file ID for a trash item.
func ncTrashFileID(t trashItem) int64 {
	h := fnv.New32a()
	h.Write([]byte(t.ID))
	return ncSyntheticBase + 1<<40 + int64(h.Sum32())
}

func (s *Server) ncTrash(w http.ResponseWriter, r *http.Request, u *auth.User, base string) {
	r = r.WithContext(context.WithValue(r.Context(), userKey, u))
	rest := strings.Trim(strings.TrimPrefix(path.Clean(r.URL.Path), base), "/")
	section, item, _ := strings.Cut(rest, "/")
	items, err := s.trashItems(r, nil)
	if err != nil {
		failErr(w, err)
		return
	}
	find := func(name string) (trashItem, bool) {
		for _, t := range items {
			if ncTrashName(t) == name {
				return t, true
			}
		}
		return trashItem{}, false
	}
	root := func(t trashItem) (string, bool) {
		f := &davFS{s: s, u: u}
		rt, err := f.root(t.Disk)
		return rt, err == nil && s.treeAccess(u, t.Disk, t.OriginalPath) == Write
	}

	switch {
	case r.Method == "PROPFIND" && section == "" && item == "":
		io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		var b strings.Builder
		ncTrashStart(&b)
		ncTrashFolder(&b, base+"/")
		if strings.TrimSpace(r.Header.Get("Depth")) != "0" {
			ncTrashFolder(&b, base+"/trash/")
			ncTrashFolder(&b, base+"/restore/")
		}
		ncTrashEnd(w, &b)

	case r.Method == "PROPFIND" && section == "trash":
		io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		var b strings.Builder
		ncTrashStart(&b)
		if item == "" {
			ncTrashFolder(&b, base+"/trash/")
			if strings.TrimSpace(r.Header.Get("Depth")) != "0" {
				for _, t := range items {
					ncTrashEntry(&b, base, s.appPath(u, t.Disk, t.OriginalPath), t)
				}
			}
		} else {
			t, ok := find(item)
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			ncTrashEntry(&b, base, s.appPath(u, t.Disk, t.OriginalPath), t) // what is inside a deleted folder is not listed
		}
		ncTrashEnd(w, &b)

	case r.Method == "PROPFIND" && section == "restore" && item == "":
		var b strings.Builder
		ncTrashStart(&b)
		ncTrashFolder(&b, base+"/restore/")
		ncTrashEnd(w, &b)

	case r.Method == "MOVE" && section == "trash" && item != "":
		d, err := url.Parse(r.Header.Get("Destination"))
		if err != nil || !strings.HasPrefix(strings.ToLower(d.Path), strings.ToLower(base+"/restore/")) {
			http.Error(w, "items can only be restored", http.StatusForbidden)
			return
		}
		t, ok := find(item)
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		rt, ok := root(t)
		if !ok {
			http.Error(w, "you can't change the folder it came from", http.StatusForbidden)
			return
		}
		if _, err := s.restoreFromTrash(r, rt, t); err != nil {
			failErr(w, err)
			return
		}
		w.WriteHeader(http.StatusCreated)

	case r.Method == "DELETE" && section == "trash":
		var del []trashItem
		if item == "" {
			del = items // empty the trash: what this user may delete
		} else {
			t, ok := find(item)
			if !ok {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			del = []trashItem{t}
		}
		for _, t := range del {
			rt, ok := root(t)
			if !ok {
				if item != "" {
					http.Error(w, "you can't change the folder it came from", http.StatusForbidden)
					return
				}
				continue
			}
			if err := s.purgeTrashItem(rt, t); err != nil {
				failErr(w, err)
				return
			}
		}
		s.audit(r, "trash_purge", "", "", map[string]any{"count": len(del), "all": item == "", "via": "Nextcloud app"})
		w.WriteHeader(http.StatusNoContent)

	case r.Method == "OPTIONS":
		w.Header().Set("Allow", "OPTIONS, PROPFIND, MOVE, DELETE")
		w.Header().Set("DAV", "1, 2")

	default:
		http.Error(w, "not supported in the trash", http.StatusMethodNotAllowed)
	}
}

func ncTrashStart(b *strings.Builder) {
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<d:multistatus xmlns:d="DAV:" xmlns:s="http://sabredav.org/ns" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns">`)
}

func ncTrashEnd(w http.ResponseWriter, b *strings.Builder) {
	b.WriteString("</d:multistatus>")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	io.WriteString(w, b.String())
}

func ncTrashFolder(b *strings.Builder, href string) {
	b.WriteString("<d:response><d:href>" + xmlEsc(ncHrefEscape(href)) + "</d:href><d:propstat><d:prop>")
	b.WriteString("<d:resourcetype><d:collection/></d:resourcetype><oc:permissions>GD</oc:permissions>")
	b.WriteString("</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
}

func ncTrashEntry(b *strings.Builder, base, where string, t trashItem) {
	id := ncTrashFileID(t)
	href := base + "/trash/" + ncTrashName(t)
	if t.IsDir {
		href += "/"
	}
	b.WriteString("<d:response><d:href>" + xmlEsc(ncHrefEscape(href)) + "</d:href><d:propstat><d:prop>")
	b.WriteString("<nc:trashbin-filename>" + xmlEsc(t.Name) + "</nc:trashbin-filename>")
	b.WriteString("<nc:trashbin-original-location>" + xmlEsc(where) + "</nc:trashbin-original-location>")
	b.WriteString("<nc:trashbin-deletion-time>" + strconv.FormatInt(t.DeletedAt.Unix(), 10) + "</nc:trashbin-deletion-time>")
	b.WriteString("<nc:trashbin-deleted-by-id>" + xmlEsc(t.DeletedBy) + "</nc:trashbin-deleted-by-id>")
	b.WriteString("<nc:trashbin-deleted-by-display-name>" + xmlEsc(t.DeletedBy) + "</nc:trashbin-deleted-by-display-name>")
	b.WriteString("<d:getlastmodified>" + t.DeletedAt.UTC().Format(http.TimeFormat) + "</d:getlastmodified>")
	b.WriteString("<oc:id>" + ncID(id) + "</oc:id><oc:fileid>" + strconv.FormatInt(id, 10) + "</oc:fileid>")
	b.WriteString("<oc:permissions>GD</oc:permissions><nc:has-preview>false</nc:has-preview>")
	if t.IsDir {
		b.WriteString("<d:resourcetype><d:collection/></d:resourcetype><d:getcontenttype>httpd/unix-directory</d:getcontenttype>")
	} else {
		ct := mime.TypeByExtension(path.Ext(t.Name))
		if ct == "" {
			ct = "application/octet-stream"
		}
		b.WriteString("<d:resourcetype/><d:getcontenttype>" + xmlEsc(ct) + "</d:getcontenttype>")
		b.WriteString("<d:getcontentlength>" + strconv.FormatInt(t.Size, 10) + "</d:getcontentlength>")
	}
	b.WriteString("<oc:size>" + strconv.FormatInt(t.Size, 10) + "</oc:size>")
	b.WriteString("</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
}

// ncHrefEscape percent-escapes each path segment.
func ncHrefEscape(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

func xmlEsc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}
