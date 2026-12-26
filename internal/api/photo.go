package api

import (
	"errors"
	"net/http"
	"os"

	"github.com/GatoSerio/browsy/internal/photometa"
)

// ---- Photo details (EXIF): when, with what, and where ----

func (s *Server) fsPhoto(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, abs, ok := s.resolve(w, r, q.Get("disk"), q.Get("path"), Read)
	if !ok {
		return
	}
	servePhoto(w, abs, true)
}

// On a share link the place a photo was taken is left out: whoever has the
// link sees the photos, not where the owner was.
func (s *Server) sharePhoto(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.openShare(w, r)
	if !ok {
		return
	}
	_, abs, ok := s.shareResolve(w, sh, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	servePhoto(w, abs, false)
}

func servePhoto(w http.ResponseWriter, abs string, place bool) {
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
	info, err := photometa.Read(f, st.Size())
	if errors.Is(err, photometa.ErrNone) {
		info, err = &photometa.Info{}, nil
	}
	if err != nil {
		failErr(w, err)
		return
	}
	if !place {
		info.Latitude, info.Longitude, info.Altitude, info.ImgDirection = nil, nil, nil, nil
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	writeJSON(w, http.StatusOK, info)
}
