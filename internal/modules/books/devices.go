package books

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
)

// E-readers and reading apps, under /m/books (/kobo leads there): plain
// pages for an e-reader's own browser (kobo.go) and an OPDS catalog for
// apps such as KOReader (opds.go).
//
// Nobody types a password on an e-reader. Its first page shows a code; its
// owner types that in Browsy, on a phone or computer where they are logged
// in, and the e-reader then keeps an app password that opens only this.

const devicesAt = "/m/books"

func (l *library) deviceRoutes(r chi.Router) {
	r.Get("/", l.koboHome)
	r.Get("/pair", l.koboPair)
	r.Get("/book/{id}", l.koboBook)
	r.Get("/authors", l.koboNames)
	r.Get("/series", l.koboNames)
	r.Get("/shelves", l.koboNames)

	r.Get("/opds", l.opdsRoot)
	r.Get("/opds/", l.opdsRoot)
	r.Get("/opds/books", l.opdsBooks)
	r.Get("/opds/authors", l.opdsNames)
	r.Get("/opds/series", l.opdsNames)
	r.Get("/opds/shelves", l.opdsNames)
	r.Get("/opds/search.xml", l.opdsSearch)

	// Both: apps send their password along, e-readers their cookie.
	r.Get("/cover/{id}", l.cover)
	r.Get("/get/{id}/{format}/{name}", l.download)
	r.Head("/get/{id}/{format}/{name}", l.download)
}

// ---- connecting an e-reader ----

// pair is an e-reader waiting for its code to be typed.
type pair struct {
	code, secret string // shown on it; known only to it
	name         string
	ip, network  string
	home         bool
	until        time.Time
	password     string // once connected, until the e-reader fetches it
}

type pairs struct {
	mu  sync.Mutex
	all []*pair // oldest first
}

const (
	pairTime       = 15 * time.Minute
	maxPairs       = 5000
	maxNetworkPair = 5 // anyone can ask for a code: one network keeps its last few
	codeLetters    = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	codeLen        = 6
)

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func newCode() string {
	b := random(codeLen)
	for i := range b {
		b[i] = codeLetters[int(b[i])%len(codeLetters)]
	}
	return string(b)
}

func (p *pairs) prune() {
	now := time.Now()
	p.all = slices.DeleteFunc(p.all, func(x *pair) bool { return now.After(x.until) })
}

func (p *pairs) start(name, ip, network string, home bool) *pair {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune()
	n := 0
	for i := len(p.all) - 1; i >= 0; i-- {
		if p.all[i].network == network {
			if n++; n >= maxNetworkPair {
				p.all = slices.Delete(p.all, i, i+1)
			}
		}
	}
	if len(p.all) >= maxPairs {
		p.all = slices.Delete(p.all, 0, 1)
	}
	x := &pair{secret: hex.EncodeToString(random(16)), name: name, ip: ip, network: network, home: home, until: time.Now().Add(pairTime)}
	for x.code == "" || slices.ContainsFunc(p.all, func(o *pair) bool { return o.code == x.code }) {
		x.code = newCode()
	}
	p.all = append(p.all, x)
	return x
}

// byCode finds a waiting e-reader; call it with mu held.
func (p *pairs) byCode(typed string) *pair {
	p.prune()
	code := strings.Map(func(r rune) rune {
		if strings.ContainsRune(codeLetters, r) {
			return r
		}
		return -1
	}, strings.ToUpper(typed))
	for _, x := range p.all {
		if x.code == code && x.password == "" {
			return x
		}
	}
	return nil
}

// ask looks at the e-reader with this secret: what it is waiting with, and
// its password if it was connected, which is handed out once.
func (p *pairs) ask(secret string) (code, password string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune()
	for i, x := range p.all {
		if secret != "" && x.secret == secret {
			if x.password != "" {
				p.all = slices.Delete(p.all, i, i+1)
			}
			return x.code, x.password
		}
	}
	return "", ""
}

func isKobo(r *http.Request) bool { return strings.Contains(r.UserAgent(), "Kobo") }

const noCode = "no e-reader is waiting with that code: check it, or reload the page on the e-reader for a new one"

// deviceCheck says which e-reader shows a code, before it is let in.
func (l *library) deviceCheck(w http.ResponseWriter, r *http.Request) {
	var req struct{ Code string }
	if !l.Read(w, r, &req) {
		return
	}
	l.pairs.mu.Lock()
	defer l.pairs.mu.Unlock()
	x := l.pairs.byCode(req.Code)
	if x == nil {
		l.Fail(w, http.StatusNotFound, noCode)
		return
	}
	_, mine, _ := l.From(r)
	l.JSON(w, http.StatusOK, map[string]any{"name": x.name, "ip": x.ip, "outside": !x.home, "sameNetwork": x.network == mine})
}

func (l *library) deviceConnect(w http.ResponseWriter, r *http.Request) {
	var req struct{ Code string }
	if !l.Read(w, r, &req) {
		return
	}
	l.pairs.mu.Lock()
	defer l.pairs.mu.Unlock()
	x := l.pairs.byCode(req.Code)
	if x == nil {
		l.Fail(w, http.StatusNotFound, noCode)
		return
	}
	pw, ok := l.NewDevice(w, r, x.name)
	if !ok {
		return
	}
	x.password = pw
	l.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// devicePassword makes an app password to type in a reading app.
func (l *library) devicePassword(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name string }
	if !l.Read(w, r, &req) {
		return
	}
	if pw, ok := l.NewDevice(w, r, req.Name); ok {
		l.JSON(w, http.StatusOK, map[string]string{"username": l.User(r).Name, "password": pw})
	}
}

// ---- covers and files ----

func (l *library) device(w http.ResponseWriter, r *http.Request) (http.ResponseWriter, *http.Request, bool) {
	w, r, ok := l.Device(w, r)
	if !ok {
		l.AskPassword(w)
	}
	return w, r, ok
}

func (l *library) cover(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.device(w, r)
	if !ok {
		return
	}
	b, err := l.load(r, idParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	l.showCover(w, r, b)
}

var mimeTypes = map[string]string{"epub": "application/epub+zip", "azw3": "application/vnd.amazon.mobi8-ebook", "mobi": "application/x-mobipocket-ebook", "kepub": "application/epub+zip", "pdf": "application/pdf", "m4b": "audio/mp4", "mp3": "audio/mpeg",
	"cbz": "application/vnd.comicbook+zip", "cbr": "application/vnd.comicbook-rar", "zip": "application/zip"}

// asSent is the format a file goes out in: a folder of MP3s is a zip.
func asSent(b *bookInfo, format string) string {
	if format == "mp3" && slices.ContainsFunc(b.Files, func(f fileInfo) bool { return f.Format == format && f.Folder }) {
		return "zip"
	}
	return format
}

// fileURL is where a book's file is downloaded. Its end is the file's name:
// e-readers go by it.
func fileURL(b *bookInfo, format string) string {
	return fmt.Sprintf("%s/get/%d/%s/%s", devicesAt, b.ID, format, url.PathEscape(downloadName(b, format)))
}

// downloadName is plain letters only: e-readers trip over others.
func downloadName(b *bookInfo, format string) string {
	name := asciiName(b.Title)
	if len(b.Authors) > 0 {
		if a := asciiName(b.Authors[0].Name); a != "" && name != "" {
			name += " - " + a
		}
	}
	if name == "" {
		name = fmt.Sprintf("Book %d", b.ID)
	}
	if format == "kepub" {
		format = "kepub.epub" // what makes a Kobo use its own reader
	}
	return name + "." + asSent(b, format)
}

func asciiName(s string) string {
	var b strings.Builder
	for _, r := range s {
		low := fold(string(r))
		if low != "" && strings.ToLower(string(r)) != low && strings.ToUpper(string(r)) == string(r) {
			low = strings.ToUpper(low[:1]) + low[1:]
		} else if strings.ToLower(string(r)) == low {
			low = string(r)
		}
		for _, c := range low {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_', ", c) {
				b.WriteRune(c)
			} else if c < 128 {
				b.WriteByte(' ')
			}
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > 80 {
		out = strings.TrimSpace(out[:80])
	}
	return out
}

func (l *library) download(w http.ResponseWriter, r *http.Request) {
	w, r, ok := l.device(w, r)
	if !ok {
		return
	}
	b, err := l.load(r, idParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	l.sendBook(w, r, b, chi.URLParam(r, "format"), fileURL(&b.bookInfo, "epub"))
}

// sendBook answers with a book in a format. plain is where its EPUB is, for
// when it can't be converted for a Kobo.
func (l *library) sendBook(w http.ResponseWriter, r *http.Request, b *bookDetail, format, plain string) {
	var i int
	epub := format == "epub" || format == "kepub"
	if epub {
		i = asEPUB(b.Files)
	} else {
		i = slices.IndexFunc(b.Files, func(f fileInfo) bool { return f.Format == format })
	}
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	if b.Files[i].Folder {
		l.sendTracks(w, r, &b.Files[i], downloadName(&b.bookInfo, format))
		return
	}
	f, err := l.Open(b.Files[i].Disk, b.Files[i].Path)
	if err != nil {
		slog.Warn("books: download", "path", b.Files[i].Path, "err", err)
		http.Error(w, "This file can't be opened now.", http.StatusNotFound)
		return
	}
	defer f.Close()
	h := w.Header()
	head := func(format string) {
		h.Set("Content-Type", mimeTypes[format])
		h.Set("Content-Disposition", `attachment; filename="`+downloadName(&b.bookInfo, format)+`"`)
		h.Set("Cache-Control", "private, no-cache")
	}
	send := func(f *os.File) {
		size, err := f.Seek(0, io.SeekEnd)
		if err == nil {
			_, err = f.Seek(0, io.SeekStart)
		}
		if err != nil {
			l.Error(w, err)
			return
		}
		// Whole only: made anew each time, a second one could differ.
		head(format)
		h.Set("Accept-Ranges", "none")
		h.Set("Content-Length", fmt.Sprint(size))
		io.Copy(w, f)
	}
	changed := epub && b.Edited // the copy gets the details typed here
	made := epub && isKindle(b.Files[i].Format)
	if r.Method == http.MethodHead && (changed || made || format == "kepub") {
		head(format)
		return
	}
	if made {
		e, err := l.unmobi(r.Context(), f)
		if err != nil {
			slog.Warn("books: not made into an EPUB", "path", b.Files[i].Path, "err", err)
			http.Error(w, "This book couldn't be made into an EPUB. Try its own format.", http.StatusUnprocessableEntity)
			return
		}
		defer e.Close()
		f = e
	}
	if changed {
		if mine := l.detailed(r.Context(), b, f, b.Files[i].Path); mine != nil {
			defer mine.Close()
			f = mine
		} else {
			changed = false
		}
	}
	if format != "kepub" {
		if changed || made {
			send(f)
			return
		}
		head(format)
		st, err := f.Stat()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", st.ModTime(), f)
		return
	}
	k, err := l.kepub(r.Context(), f)
	if err != nil {
		if r.Context().Err() == nil {
			slog.Warn("books: not converted for Kobo, sent as it is", "path", path.Base(b.Files[i].Path), "err", err)
			http.Redirect(w, r, plain, http.StatusFound)
		}
		return
	}
	defer k.Close()
	send(k)
}

// detailed is a copy of an EPUB with the details typed in Browsy, or nil if
// it can't be made: then the file goes as it is.
func (l *library) detailed(ctx context.Context, b *bookDetail, f *os.File, name string) *os.File {
	cover, err := l.ownCover(ctx, b.ID)
	var mine *os.File
	if err == nil {
		mine, err = l.withDetails(ctx, f, b.meta(), cover)
	}
	if err != nil {
		slog.Warn("books: sent without the details typed in Browsy", "path", path.Base(name), "err", err)
		return nil
	}
	return mine
}

func (b *bookDetail) meta() Meta {
	m := Meta{Title: b.Title, Series: b.Series, SeriesIndex: b.SeriesIndex, Year: b.Year, Language: b.Language, Publisher: b.Publisher, Description: b.Description, ISBN: b.ISBN}
	for _, a := range b.Authors {
		m.Authors = append(m.Authors, Author{Name: a.Name})
	}
	return m
}
