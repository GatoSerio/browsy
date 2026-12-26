package api

import (
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/thumbs"
)

// readableDisks lists the disks the user may read whole (every folder):
// for features over entire disks, like duplicates and similar images.
func (s *Server) readableDisks(r *http.Request) ([]string, error) {
	u := userFrom(r)
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		return nil, err
	}
	p := s.permsFor(u)
	var out []string
	for _, d := range list {
		if p.Tree(d.Name, "") >= Read {
			out = append(out, d.Name)
		}
	}
	return out, nil
}

// searchScopes lists every disk the user can read something on, with the
// folders they may read where that isn't the whole disk.
func (s *Server) searchScopes(r *http.Request) ([]string, map[string]index.Scope, error) {
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		return nil, nil, err
	}
	p := s.permsFor(userFrom(r))
	var names []string
	scopes := map[string]index.Scope{}
	for _, d := range list {
		if p.admin {
			names = append(names, d.Name)
			continue
		}
		allow, deny := p.Scope(d.Name)
		if len(allow) == 0 {
			continue
		}
		names = append(names, d.Name)
		scopes[d.Name] = index.Scope{Allow: allow, Deny: deny}
	}
	return names, scopes, nil
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	allowed, scopes, err := s.searchScopes(r)
	if err != nil {
		failErr(w, err)
		return
	}
	text, tags, label := searchTagTerms(qv.Get("q"))
	for _, t := range qv["tag"] {
		if t = cleanTag(t); t != "" {
			tags = append(tags, t)
		}
	}
	if l := qv.Get("label"); labelColors[l] {
		label = l
	}
	q := index.Query{
		Text:     text,
		TagUser:  userFrom(r).ID,
		Tags:     tags,
		Label:    label,
		TagWords: true,
		Content:  qv.Get("in") == "content",
		Disks:    allowed,
		Scopes:   scopes,
		Kind:     qv.Get("kind"),
		MinSize:  int64Param(qv.Get("minSize")),
		MaxSize:  int64Param(qv.Get("maxSize")),
		After:    int64Param(qv.Get("after")),
		Before:   int64Param(qv.Get("before")),
		Sort:     qv.Get("sort"),
		Limit:    int(int64Param(qv.Get("limit"))),
		Offset:   int(int64Param(qv.Get("offset"))),
	}
	if d := qv.Get("disk"); d != "" {
		q.Disks = nil
		for _, a := range allowed {
			if a == d {
				q.Disks = []string{d}
			}
		}
	}
	res, err := s.Index.Search(r.Context(), q)
	if err != nil {
		failErr(w, err)
		return
	}
	refs := make([]hitRef, len(res.Hits))
	for i := range res.Hits {
		h := &res.Hits[i]
		refs[i] = hitRef{disk: h.Disk, path: h.Path, tags: &h.Tags, label: &h.Label}
	}
	s.addHitTags(r.Context(), userFrom(r), refs)
	writeJSON(w, http.StatusOK, res)
}

func int64Param(v string) int64 {
	n, _ := strconv.ParseInt(v, 10, 64)
	if n < 0 {
		return 0
	}
	return n
}

func (s *Server) thumb(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	s.serveThumb(w, r, abs)
}

func (s *Server) serveThumb(w http.ResponseWriter, r *http.Request, abs string) {
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	size := int(int64Param(r.URL.Query().Get("size")))
	if size == 0 {
		size = 256
	}
	p, etag, err := s.Thumbs.Get(r.Context(), abs, info, size)
	if errors.Is(err, thumbs.ErrNoThumb) {
		w.Header().Set("Cache-Control", "private, max-age=3600")
		fail(w, http.StatusNotFound, "no thumbnail")
		return
	}
	if err != nil {
		failErr(w, err)
		return
	}
	f, err := os.Open(p)
	if err != nil {
		failErr(w, err)
		return
	}
	defer f.Close()
	thumbs.Touch(p)
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", `"`+etag+`"`)
	// The URL does not change when the file does, so revalidate; the ETag
	// makes that a cheap 304.
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, "", time.Time{}, f)
}

type indexInfo struct {
	Disks          []index.Status      `json:"disks"`
	Content        index.ContentStatus `json:"content"`
	Watching       bool                `json:"watching"`
	WatchedFolders int                 `json:"watchedFolders"`
	WatchLimit     bool                `json:"watchLimitReached"`
}

func (s *Server) indexStatus(w http.ResponseWriter, r *http.Request) {
	allowed, _, err := s.searchScopes(r)
	if err != nil {
		failErr(w, err)
		return
	}
	all, err := s.Index.Status(r.Context())
	if err != nil {
		failErr(w, err)
		return
	}
	ok := map[string]bool{}
	for _, d := range allowed {
		ok[d] = true
	}
	info := indexInfo{Disks: []index.Status{}}
	for _, st := range all {
		if ok[st.Disk] {
			info.Disks = append(info.Disks, st)
		}
	}
	info.Watching, info.WatchedFolders, info.WatchLimit = s.Index.WatchInfo()
	if s.Cfg.ContentSearch {
		if info.Content, err = s.Index.ContentStatus(r.Context(), allowed); err != nil {
			failErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) indexRescan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk string `json:"disk"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if _, ok := s.diskRoot(w, r, req.Disk, Read); !ok {
		return
	}
	s.Index.Rescan(s.bg, req.Disk)
	s.audit(r, "index_rescan", req.Disk, "", nil)
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
