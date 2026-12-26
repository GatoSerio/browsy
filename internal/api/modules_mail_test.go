package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/GatoSerio/browsy/internal/config"
)

// mailServer takes mail on this machine and hands over each message. It says
// it takes up to limit bytes; with refuse, it turns them down at the end.
func mailServer(t *testing.T, limit *int, refuse *bool) (port int, got chan [2]string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan [2]string, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				in := bufio.NewReader(c)
				say := func(s string) { io.WriteString(c, s+"\r\n") }
				say("220 test")
				to := ""
				for {
					s, err := in.ReadString('\n')
					if err != nil {
						return
					}
					switch s = strings.TrimSpace(s); {
					case strings.HasPrefix(s, "EHLO"):
						say("250-test")
						say("250 SIZE " + strconv.Itoa(*limit))
					case strings.HasPrefix(s, "RCPT"):
						to = s
						say("250 ok")
					case s == "DATA":
						say("354 go on")
						var b strings.Builder
						for {
							s, err := in.ReadString('\n')
							if err != nil {
								return
							}
							if s == ".\r\n" {
								break
							}
							b.WriteString(strings.TrimPrefix(s, "."))
						}
						if *refuse {
							say("554 no thanks")
							continue
						}
						got <- [2]string{to, b.String()}
						say("250 ok")
					case s == "QUIT":
						say("221 bye")
						return
					default:
						say("250 ok")
					}
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, got
}

func TestBooksMailAndSharedShelves(t *testing.T) {
	limit, refuse := 0, false
	port, got := mailServer(t, &limit, &refuse)
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"books"} })
	s := srvOf(e)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lib := filepath.Join(e.disks, "media", "Livros")
	os.MkdirAll(filepath.Join(lib, "ana"), 0o755)
	realEPUB(t, filepath.Join(lib, "ana", "maias.epub"), "Os Maias: Episódios", "Eça", nil)
	realEPUB(t, filepath.Join(lib, "emma.epub"), "Emma", "Jane Austen", nil)
	bookFile(t, filepath.Join(lib, "ana", "x.m4b"), "", "", "")
	admin, ana := e.client(), e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	var made struct{ ID int64 }
	json.Unmarshal(admin.ok("POST", "/api/admin/users", map[string]any{"username": "ana", "password": "ana-password-1"}, 200), &made)
	admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": made.ID, "disk": "media", "path": "Livros/ana", "access": "read"}, 200)
	ana.ok("POST", "/api/auth/login", map[string]string{"username": "ana", "password": "ana-password-1"}, 200)
	s.startModules(ctx)
	s.Index.ScanDisk(ctx, "media")
	admin.ok("POST", "/api/m/books/admin/folders", map[string]string{"disk": "media", "path": "Livros"}, 200)
	soon(t, "books", func() bool { return len(admin.books("format=epub")) == 2 })
	ids := map[string]int64{}
	for _, b := range admin.books("") {
		ids[b.Title] = b.ID
	}
	emma, maias := ids["Emma"], ids["Os Maias: Episódios"]

	// ---- shelves everyone sees ----
	const shelves = "/api/m/books/shelves"
	type shelf struct {
		ID     int64
		Name   string
		Books  int
		Shared bool
	}
	list := func(c *client) (out []shelf) { json.Unmarshal(c.ok("GET", shelves, nil, 200), &out); return }
	ana.ok("POST", shelves, map[string]any{"name": "Club", "shared": true}, 403)
	var club, own shelf
	json.Unmarshal(admin.ok("POST", shelves, map[string]any{"name": "Club", "shared": true}, 200), &club)
	admin.ok("POST", shelves, map[string]any{"name": "CLUB", "shared": true}, 409)
	json.Unmarshal(ana.ok("POST", shelves, map[string]any{"name": "Club"}, 200), &own) // her own may have the name
	at := fmt.Sprintf("%s/%d", shelves, club.ID)
	admin.ok("PUT", fmt.Sprintf("%s/books/%d", at, emma), nil, 200)
	if l := list(ana); len(l) != 1 || l[0].Shared {
		t.Fatalf("a shelf with nothing for ana: %+v", l)
	}
	admin.ok("PUT", fmt.Sprintf("%s/books/%d", at, maias), nil, 200)
	if l := list(ana); len(l) != 2 || !l[1].Shared || l[1].Books != 1 {
		t.Fatalf("%+v", l)
	}
	if l := list(admin); len(l) != 1 || l[0].Books != 2 {
		t.Fatalf("%+v", l)
	}
	if b := ana.books(fmt.Sprintf("shelf=%d", club.ID)); len(b) != 1 || b[0].ID != maias {
		t.Fatalf("%+v", b)
	}
	ana.ok("DELETE", fmt.Sprintf("%s/books/%d", at, maias), nil, 404)
	ana.ok("PATCH", at, map[string]any{"name": "Mine now"}, 404)
	ana.ok("PATCH", at, map[string]any{"shared": false}, 403)
	ana.ok("DELETE", at, nil, 404)
	admin.ok("PATCH", fmt.Sprintf("%s/%d", shelves, own.ID), map[string]any{"shared": true}, 404) // ana's
	admin.ok("PATCH", at, map[string]any{"name": "Book club"}, 200)
	admin.ok("PATCH", at, map[string]any{"shared": false}, 200)
	if l := list(ana); len(l) != 1 {
		t.Fatalf("%+v", l)
	}
	admin.ok("PATCH", at, map[string]any{"shared": true}, 200)
	if l := list(ana); len(l) != 2 || l[1].Name != "Book club" {
		t.Fatalf("%+v", l)
	}

	// ---- by e-mail ----
	const send = "/api/m/books/mail/send"
	file := func(p string) map[string]string { return map[string]string{"disk": "media", "path": "Livros/" + p} }
	ana.ok("POST", send, file("ana/maias.epub"), 409) // not set up
	admin.ok("PUT", "/api/admin/alerts", map[string]any{"smtpHost": "127.0.0.1", "smtpPort": port, "mailFrom": "browsy@example.org"}, 200)
	ana.ok("POST", send, file("ana/maias.epub"), 409) // no address
	for _, a := range []string{"friend@example.org", "x@evil.org\r\nBcc: y@z.org", "a@kindle.com, b@example.org", "Ana <a@kindle.com>", "a@notkindle.com", "kindle.com"} {
		ana.ok("PUT", "/api/m/books/mail", map[string]string{"address": a}, 400)
	}
	if b := string(ana.ok("PUT", "/api/m/books/mail", map[string]string{"address": "ana_1@kindle.com"}, 200)); !strings.Contains(b, "browsy@example.org") {
		t.Fatal(b)
	}
	ana.ok("POST", send, file("emma.epub"), 404)
	ana.ok("POST", send, file("ana/x.m4b"), 400)
	ana.ok("POST", send, file("ana/maias.epub"), 200)
	m := <-got
	if m[0] != "RCPT TO:<ana_1@kindle.com>" {
		t.Fatal(m[0])
	}
	msg, err := mail.ReadMessage(strings.NewReader(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	_, par, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	parts := multipart.NewReader(msg.Body, par["boundary"])
	if p, err := parts.NextPart(); err != nil {
		t.Fatal(err, p)
	}
	p, err := parts.NextPart()
	if err != nil || p.FileName() != "Os Maias Episodios - Eca.epub" {
		t.Fatal(err, p.FileName())
	}
	sent, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, p))
	disk, _ := os.ReadFile(filepath.Join(lib, "ana", "maias.epub"))
	if err != nil || !bytes.Equal(sent, disk) {
		t.Fatalf("%v: %d bytes of %d", err, len(sent), len(disk))
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Fatal(err)
	}
	for _, l := range strings.Split(m[1], "\r\n") {
		if len(l) > 200 {
			t.Fatal("a line is too long")
		}
	}
	limit = 100
	ana.ok("POST", send, file("ana/maias.epub"), 413)
	limit, refuse = 0, true
	if b := string(ana.ok("POST", send, file("ana/maias.epub"), 502)); strings.Contains(b, "no thanks") {
		t.Fatal(b)
	}
	refuse = false
	// Only so many a day: three have counted.
	for range 27 {
		ana.ok("POST", send, file("ana/maias.epub"), 200)
		<-got
	}
	ana.ok("POST", send, file("ana/maias.epub"), 429)
	admin.ok("PUT", "/api/m/books/mail", map[string]string{"address": "friend@example.org"}, 200)
	admin.ok("POST", send, file("emma.epub"), 200)
	ana.ok("PUT", "/api/m/books/mail", map[string]string{"address": ""}, 200)

	// Her shelves go with her, not everyone's.
	admin.ok("DELETE", "/api/admin/users/"+itoa(made.ID), nil, 200)
	if l := list(admin); len(l) != 1 || l[0].Books != 2 {
		t.Fatalf("%+v", l)
	}
}
