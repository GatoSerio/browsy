package books

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// Sending a book by e-mail, which is how a Kindle takes them.

const (
	maxMailed   = 50 << 20 // what Amazon takes
	mailsPerDay = 30       // of a person: the mail account is the owner's
)

// Where people may send to: services that put a book on an e-reader. The
// mail goes out in the owner's name, so writing to just anyone is for admins.
var readerMail = []string{"kindle.com", "free.kindle.com", "kindle.cn", "pbsync.com"}

type mailer struct {
	mu   sync.Mutex
	sent map[int64][]time.Time // by person, the last day's
	busy map[int64]bool
}

// start counts one more, unless that is too many or one is on its way.
func (m *mailer) start(user int64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sent == nil {
		m.sent, m.busy = map[int64][]time.Time{}, map[int64]bool{}
	}
	if m.busy[user] {
		return "a book is being sent already: wait for it"
	}
	day := slices.DeleteFunc(m.sent[user], func(t time.Time) bool { return time.Since(t) > 24*time.Hour })
	if len(day) >= mailsPerDay {
		m.sent[user] = day
		return "that is enough books for one day"
	}
	m.sent[user], m.busy[user] = append(day, time.Now()), true
	return ""
}

func (m *mailer) end(user int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.busy, user)
}

func (l *library) mailAddress(r *http.Request) (string, error) {
	var a string
	err := l.DB().QueryRowContext(r.Context(), `SELECT address FROM books_mail WHERE user_id = ?`, l.User(r).ID).Scan(&a)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return a, err
}

func (l *library) mailGet(w http.ResponseWriter, r *http.Request) {
	a, err := l.mailAddress(r)
	if err != nil {
		l.Error(w, err)
		return
	}
	// From: a Kindle only takes books from addresses its owner approved.
	l.JSON(w, http.StatusOK, map[string]string{"address": a, "from": l.MailFrom(r.Context())})
}

func (l *library) mailPut(w http.ResponseWriter, r *http.Request) {
	var req struct{ Address string }
	if !l.Read(w, r, &req) {
		return
	}
	a := strings.TrimSpace(req.Address)
	var err error
	if a == "" {
		_, err = l.DB().ExecContext(r.Context(), `DELETE FROM books_mail WHERE user_id = ?`, l.User(r).ID)
	} else {
		if msg := l.mailRefused(r, a); msg != "" {
			l.Fail(w, http.StatusBadRequest, msg)
			return
		}
		_, err = l.DB().ExecContext(r.Context(), `INSERT INTO books_mail(user_id, address) VALUES (?, ?) ON CONFLICT(user_id) DO UPDATE SET address = excluded.address`, l.User(r).ID, a)
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.mailGet(w, r)
}

// mailRefused says why books can't go to an address.
func (l *library) mailRefused(r *http.Request, a string) string {
	p, err := mail.ParseAddress(a)
	if err != nil || p.Address != a || len(a) > 200 || strings.ContainsFunc(a, func(c rune) bool { return c <= ' ' || c > '~' || c == ',' || c == '"' }) {
		return "that isn't an e-mail address"
	}
	domain := strings.ToLower(a[strings.LastIndex(a, "@")+1:])
	if !l.User(r).Admin && !slices.Contains(readerMail, domain) {
		return "use your e-reader's own address, such as name@kindle.com"
	}
	return ""
}

func (l *library) mailSend(w http.ResponseWriter, r *http.Request) {
	var req struct{ Disk, Path string }
	if !l.Read(w, r, &req) {
		return
	}
	file, ok := l.fileAt(w, r, req.Disk, req.Path)
	if !ok {
		return
	}
	to, err := l.mailAddress(r)
	var book int64
	if err == nil {
		err = l.DB().QueryRowContext(r.Context(), `SELECT book_id FROM books_files WHERE id = ?`, file).Scan(&book)
	}
	var b *bookDetail
	if err == nil {
		b, err = l.load(r, book)
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	i := slices.IndexFunc(b.Files, func(f fileInfo) bool { return f.Disk == req.Disk && f.Path == req.Path })
	switch {
	case l.MailFrom(r.Context()) == "":
		l.Fail(w, http.StatusConflict, "e-mail isn't set up: an admin does that in Admin, Alerts")
		return
	case to == "":
		l.Fail(w, http.StatusConflict, "say first where your e-reader takes books, in E-readers")
		return
	case i < 0 || !slices.Contains([]string{"epub", "pdf", "azw3", "mobi"}, b.Files[i].Format):
		l.Fail(w, http.StatusBadRequest, "only EPUB, PDF, AZW3 and MOBI books can be sent")
		return
	case b.Files[i].Locked:
		l.Fail(w, http.StatusBadRequest, "this book is copy-protected: it can't be sent")
		return
	}
	// Someone who was an admin may have an address they can't have now.
	if msg := l.mailRefused(r, to); msg != "" {
		l.Fail(w, http.StatusBadRequest, msg)
		return
	}
	// It goes on if the person leaves the page.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Minute)
	defer cancel()
	f, err := l.Open(req.Disk, req.Path)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer f.Close()
	format := b.Files[i].Format
	if isKindle(format) { // Amazon takes EPUBs, but not its own old formats
		e, err := l.unmobi(ctx, f)
		if err != nil {
			slog.Warn("books: not made into an EPUB", "path", path.Base(req.Path), "err", err)
			l.Fail(w, http.StatusUnprocessableEntity, "this book couldn't be made into an EPUB, which is what Amazon takes")
			return
		}
		defer e.Close()
		f, format = e, "epub"
	}
	if format == "epub" && b.Edited {
		if mine := l.detailed(ctx, b, f, req.Path); mine != nil {
			defer mine.Close()
			f = mine
		}
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	if size > maxMailed {
		l.Fail(w, http.StatusRequestEntityTooLarge, "this book is over 50 MB, too big for e-mail: copy it by cable")
		return
	}
	me := l.User(r)
	if msg := l.mail.start(me.ID); msg != "" {
		l.Fail(w, http.StatusTooManyRequests, msg)
		return
	}
	defer l.mail.end(me.ID)
	err = l.Mail(ctx, to, b.Title, "Sent from Browsy.", &module.Attachment{Name: downloadName(&b.bookInfo, format), Type: mimeTypes[format], Data: f, Size: size})
	if errors.Is(err, module.ErrMailTooBig) {
		l.Fail(w, http.StatusRequestEntityTooLarge, "this book is too big for the mail server Browsy uses: copy it by cable")
		return
	}
	if err != nil {
		slog.Warn("books: not sent by e-mail", "path", path.Base(req.Path), "err", err)
		msg := "the mail server didn't take it: an admin can see why in the log"
		if me.Admin {
			msg = "the mail server didn't take it: " + clip(line(err.Error()), 300)
		}
		l.Fail(w, http.StatusBadGateway, msg)
		return
	}
	l.Audit(r.WithContext(ctx), "book_mailed", req.Disk, req.Path, map[string]any{"to": to})
	l.JSON(w, http.StatusOK, map[string]string{"to": to})
}
