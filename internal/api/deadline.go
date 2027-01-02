package api

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// Request bodies must keep coming. The server has no overall read timeout
// (uploads and downloads can take hours), so a client could otherwise open
// connections and send a body one byte a minute. Every body gets a read
// deadline when the request starts:
//
//   - Uploads (uploadRoute) may take as long as they like, but must not
//     stall: the deadline moves bodyIdle ahead each time data arrives.
//   - Anything else must arrive within bodyTotal, plus time for a large
//     declared length at slowBodyRate. A chunked body (no length) is held
//     to bodyTotal.
//
// Once the body is read the server lifts the deadline, so a slow handler or
// a long download is not cut off. A body the handler left unread is not
// read on: the connection is closed instead.

var (
	bodyTotal = 30 * time.Second
	bodyIdle  = 2 * time.Minute
	// unreadGrace is how long the rest of a body nobody read may take.
	unreadGrace = time.Second
)

const (
	smallBodyMax = 1 << 20
	slowBodyRate = 64 << 10 // bytes a second allowed for a large non-upload body
	slowBodyMax  = 16 << 20 // past this, a non-upload body gets no more time
)

// uploadRoute reports whether a request sends a file's contents, which may
// take a long time on a slow connection.
func uploadRoute(r *http.Request) bool {
	p := r.URL.Path
	switch r.Method {
	case http.MethodPut:
		// Sync clients, WebDAV and the Nextcloud apps (also their chunks).
		return p == "/api/sync/file" || strings.HasPrefix(p, davPrefix+"/") || strings.HasPrefix(p, "/remote.php/")
	case http.MethodPatch:
		// Resumable uploads: a person's, and through an upload link.
		return strings.HasPrefix(p, "/api/uploads/") || (strings.HasPrefix(p, "/api/u/") && strings.Contains(p, "/files/"))
	case http.MethodPost:
		return p == "/api/fs/save-new" || p == "/api/speedtest/up"
	}
	return false
}

type deadlineBody struct {
	io.ReadCloser
	rc     *http.ResponseController
	upload bool
	length int64 // the declared length, -1 if chunked
	n      int64
	done   bool
}

// finished reports whether the whole body was read. From then on the
// server reads the connection itself (for the next request) and handles
// its deadline.
func (b *deadlineBody) finished() bool {
	return b.done || (b.length >= 0 && b.n >= b.length)
}

// closed reports whether the server read the rest itself, as it does before it
// starts sending an answer, and closed the body. It is then waiting for the
// next request on the connection: a deadline would end that wait, and with it
// the context of every request that comes after.
func (b *deadlineBody) closed() bool {
	_, err := b.ReadCloser.Read(nil)
	return errors.Is(err, http.ErrBodyReadAfterClose)
}

func (b *deadlineBody) Read(p []byte) (int, error) {
	if b.finished() {
		return b.ReadCloser.Read(p)
	}
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	if err != nil {
		b.done = true
		return n, err
	}
	if b.upload && n > 0 && !b.finished() {
		b.rc.SetReadDeadline(time.Now().Add(bodyIdle))
	}
	return n, err
}

func bodyDeadline(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body == nil || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		rc := http.NewResponseController(w)
		b := &deadlineBody{ReadCloser: r.Body, rc: rc, upload: uploadRoute(r), length: r.ContentLength}
		switch {
		case b.upload:
			rc.SetReadDeadline(time.Now().Add(bodyIdle))
		case r.ContentLength > smallBodyMax:
			extra := time.Duration(min(r.ContentLength, slowBodyMax)/slowBodyRate) * time.Second
			rc.SetReadDeadline(time.Now().Add(bodyTotal + extra))
		default:
			rc.SetReadDeadline(time.Now().Add(bodyTotal))
		}
		r.Body = b
		next.ServeHTTP(w, r)
		switch {
		case b.finished():
		case b.length < 0 || r.Header.Get("Expect") != "":
			// Asking it whether it is closed (below) could wait for data, or
			// tell the client to send it: a moment is enough for both.
			rc.SetReadDeadline(time.Now().Add(unreadGrace))
		case b.closed():
		default:
			// What is left would be read (and dropped) to keep the
			// connection: what is buffered still is, then it is closed.
			rc.SetReadDeadline(time.Now())
		}
	})
}
