package api

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/gzip"
)

// The web app's files, and compression.
//
// The app is compressed when it is built (web/scripts/compress.mjs puts
// app.js.br and app.js.gz next to app.js), so serving it small costs no CPU.
// Long JSON lists are compressed as they are sent (gzipJSON).

// accepts reports whether the client takes a content encoding.
func accepts(r *http.Request, enc string) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), enc) {
			continue
		}
		q := strings.ReplaceAll(params, " ", "")
		return q != "q=0" && !strings.HasPrefix(q, "q=0.0")
	}
	return false
}

var encodings = []struct{ name, ext string }{{"br", ".br"}, {"gzip", ".gz"}}

// spaHandler serves static files and falls back to index.html for client-side routes.
func spaHandler(web fs.FS) http.Handler {
	var etags sync.Map // file → ETag: they never change while Browsy runs
	etag := func(name string, f io.ReadSeeker) string {
		if v, ok := etags.Load(name); ok {
			return v.(string)
		}
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			return ""
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return ""
		}
		tag := `"` + base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:12]) + `"`
		etags.Store(name, tag)
		return tag
	}
	open := func(name string) (fs.File, io.ReadSeeker) {
		f, err := web.Open(name)
		if err != nil {
			return nil, nil
		}
		st, err := f.Stat()
		rs, ok := f.(io.ReadSeeker)
		if err != nil || st.IsDir() || !ok {
			f.Close()
			return nil, nil
		}
		return f, rs
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/")
		f, content := open(p)
		if f == nil {
			p = "index.html"
			if f, content = open(p); f == nil {
				http.NotFound(w, r)
				return
			}
		}
		defer func() { f.Close() }()
		h := w.Header()
		h.Add("Vary", "Accept-Encoding")
		file := p
		for _, e := range encodings {
			if !accepts(r, e.name) {
				continue
			}
			if cf, cc := open(p + e.ext); cf != nil {
				f.Close()
				f, content, file = cf, cc, p+e.ext
				h.Set("Content-Encoding", e.name)
				break
			}
		}
		ct := mime.TypeByExtension(path.Ext(p))
		if ct == "" {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		if strings.HasPrefix(p, "assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			// Asked about every time; unchanged, the answer is a short 304.
			h.Set("Cache-Control", "no-cache")
		}
		if tag := etag(file, content); tag != "" {
			h.Set("ETag", tag)
		}
		http.ServeContent(w, r, p, time.Time{}, content)
	})
}

// gzipMinSize: a shorter answer fits in a packet or two either way.
const gzipMinSize = 2048

var gzipWriters = sync.Pool{New: func() any {
	zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return zw
}}

// gzipJSON compresses a handler's JSON answer when it is long. It is for
// lists (folders, search results, photos), which shrink about ten times.
// Never put it on answers holding a secret next to something the request
// chose: the compressed length could give the secret away (BREACH).
func gzipJSON(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")
		if !accepts(r, "gzip") || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipWriter{ResponseWriter: w}
		defer gw.close()
		next.ServeHTTP(gw, r)
	})
}

type gzipWriter struct {
	http.ResponseWriter
	status  int
	started bool
	zw      *gzip.Writer
}

func (w *gzipWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status // sent with the first bytes, once it is known how
	}
}

// Write decides on the first call: json.Encoder writes a whole value at once.
func (w *gzipWriter) Write(b []byte) (int, error) {
	if !w.started {
		h := w.Header()
		if len(b) >= gzipMinSize && h.Get("Content-Encoding") == "" && strings.HasPrefix(h.Get("Content-Type"), "application/json") {
			h.Set("Content-Encoding", "gzip")
			h.Del("Content-Length")
			w.zw = gzipWriters.Get().(*gzip.Writer)
			w.zw.Reset(w.ResponseWriter)
		}
		w.start()
	}
	if w.zw != nil {
		return w.zw.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *gzipWriter) start() {
	w.started = true
	if w.status != 0 {
		w.ResponseWriter.WriteHeader(w.status)
	}
}

func (w *gzipWriter) close() {
	if !w.started {
		w.start()
	}
	if w.zw != nil {
		_ = w.zw.Close()
		w.zw.Reset(io.Discard) // don't keep the connection
		gzipWriters.Put(w.zw)
	}
}

func (w *gzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
