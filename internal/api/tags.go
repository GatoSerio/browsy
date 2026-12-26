package api

import (
	"errors"
	"net/http"
	"os"

	"github.com/GatoSerio/browsy/internal/mediatags"
)

// ---- Music tags: title, artist, album, track, lyrics ----

func (s *Server) fsTags(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	serveTags(w, abs)
}

func (s *Server) shareTags(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	_, abs, ok := s.shareResolve(w, sh, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	serveTags(w, abs)
}

func serveTags(w http.ResponseWriter, abs string) {
	f, err := os.Open(abs)
	if err != nil {
		failErr(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		fail(w, http.StatusNotFound, "not found")
		return
	}
	info, err := mediatags.Read(f, st.Size())
	if errors.Is(err, mediatags.ErrNone) {
		info, err = &mediatags.Info{}, nil
	}
	if err != nil {
		failErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, info)
}
