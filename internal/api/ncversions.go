package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/auth"
)

// The apps' Versions list: Nextcloud's versions over WebDAV, on Browsy's
// kept versions (versions.go).
//
//	PROPFIND /remote.php/dav/versions/<user>/versions/<fileid>       list
//	GET      .../versions/<fileid>/<version>                         open
//	MOVE     .../versions/<fileid>/<version> → .../restore/target    restore

func (s *Server) ncVersions(w http.ResponseWriter, r *http.Request, u *auth.User, base string) {
	r = r.WithContext(context.WithValue(r.Context(), userKey, u))
	parts := strings.Split(strings.Trim(strings.TrimPrefix(path.Clean(r.URL.Path), base), "/"), "/")
	if parts[0] == "" {
		parts = nil
	}
	if r.Method == "PROPFIND" && len(parts) <= 1 {
		href := base + "/"
		if len(parts) == 1 {
			href += parts[0] + "/"
		}
		var b strings.Builder
		ncTrashStart(&b)
		ncTrashFolder(&b, href)
		ncTrashEnd(w, &b)
		return
	}
	if len(parts) < 2 || parts[0] != "versions" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	e, err := s.Index.Lookup(r.Context(), id, "", "")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	need := Read
	if r.Method == "MOVE" {
		need = Write
	}
	f := &davFS{s: s, u: u}
	name := "/" + path.Join(e.Disk, e.Path)
	_, root, abs, err := f.resolve(name, need, false)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			http.Error(w, "you can't change this file", http.StatusForbidden)
		} else {
			http.Error(w, "not found", http.StatusNotFound)
		}
		return
	}
	rel := relTo(root, abs)
	if !s.fileThere(e.Disk, rel) { // versions show only for a file that is there
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	folder := base + "/versions/" + parts[1]

	switch {
	case r.Method == "PROPFIND" && len(parts) == 2:
		io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		list, err := s.fileVersions(r.Context(), e.Disk, rel)
		if err != nil {
			failErr(w, err)
			return
		}
		var b strings.Builder
		ncTrashStart(&b)
		ncTrashFolder(&b, folder+"/")
		if strings.TrimSpace(r.Header.Get("Depth")) != "0" {
			ct := mime.TypeByExtension(path.Ext(rel))
			if ct == "" {
				ct = "application/octet-stream"
			}
			for _, v := range list {
				b.WriteString("<d:response><d:href>" + xmlEsc(ncHrefEscape(folder+"/"+v.ID)) + "</d:href><d:propstat><d:prop>")
				b.WriteString("<d:getlastmodified>" + v.Created.Format(http.TimeFormat) + "</d:getlastmodified>")
				b.WriteString("<d:getcontentlength>" + strconv.FormatInt(v.Size, 10) + "</d:getcontentlength>")
				b.WriteString("<d:getcontenttype>" + xmlEsc(ct) + "</d:getcontenttype>")
				b.WriteString(`<d:getetag>"` + xmlEsc(v.ID) + `"</d:getetag><d:resourcetype/>`)
				b.WriteString("<nc:version-author>" + xmlEsc(v.By) + "</nc:version-author><nc:version-label></nc:version-label>")
				b.WriteString("<nc:has-preview>false</nc:has-preview>")
				b.WriteString("</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>")
			}
		}
		ncTrashEnd(w, &b)

	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && len(parts) == 3:
		file, ok := s.version(e.Disk, rel, parts[2])
		if !ok {
			http.Error(w, "no such version", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Security-Policy", fileCSP)
		serveFileAs(w, r, file, path.Base(rel), true)

	case r.Method == "MOVE" && len(parts) == 3:
		d, err := url.Parse(r.Header.Get("Destination"))
		if err != nil || !strings.HasPrefix(strings.ToLower(d.Path), strings.ToLower(base+"/restore/")) {
			http.Error(w, "versions can only be restored", http.StatusForbidden)
			return
		}
		switch err := s.restoreVersion(r, u, e.Disk, root, abs, parts[2]); {
		case errors.Is(err, errNoVersion):
			http.Error(w, "no such version", http.StatusNotFound)
		case errors.Is(err, errFolderThere):
			http.Error(w, "a folder has that name now", http.StatusConflict)
		case err != nil:
			failErr(w, err)
		default:
			w.WriteHeader(http.StatusCreated)
		}

	default:
		http.Error(w, "not supported for versions", http.StatusMethodNotAllowed)
	}
}
