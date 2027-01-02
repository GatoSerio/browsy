package api

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A request whose body the handler doesn't read (browsers send "{}" with every
// POST) leaves its connection fit for the next one, also when the answer was
// long enough for the server to start sending it, and so to read the body
// itself, before the handler was done. The next request's context was over
// before it started, and the answer to it an empty 200.
func TestUnreadBodyLeavesTheConnectionUsable(t *testing.T) {
	ts := httptest.NewServer(bodyDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			io.WriteString(w, strings.Repeat("x", 100_000))
		} else if err := r.Context().Err(); err != nil {
			io.WriteString(w, err.Error())
		}
	})))
	defer ts.Close()
	for what, body := range map[string]string{
		"a length": "Content-Length: 2\r\n\r\n{}",
		"chunks":   "Transfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n0\r\n\r\n",
	} {
		t.Run(what, func(t *testing.T) {
			conn, err := net.Dial("tcp", ts.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			br := bufio.NewReader(conn)
			ask := func(req string) string {
				io.WriteString(conn, req)
				res, err := http.ReadResponse(br, nil)
				if err != nil {
					t.Fatal(err)
				}
				out, _ := io.ReadAll(res.Body)
				return string(out)
			}
			for range 20 {
				ask("POST / HTTP/1.1\r\nHost: x\r\n" + body)
				time.Sleep(time.Millisecond)
				if out := ask("GET / HTTP/1.1\r\nHost: x\r\n\r\n"); out != "" {
					t.Fatalf("the next request: %s", out)
				}
			}
		})
	}
}

// What a client hasn't sent of a body nobody reads isn't waited for.
func TestUnsentBodyIsNotWaitedFor(t *testing.T) {
	ts := httptest.NewServer(bodyDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "no")
	})))
	defer ts.Close()
	for what, head := range map[string]string{
		"a length": "Content-Length: 50000\r\n\r\n{",
		"chunks":   "Transfer-Encoding: chunked\r\n\r\n2\r\n{",
	} {
		t.Run(what, func(t *testing.T) {
			conn, err := net.Dial("tcp", ts.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			start := time.Now()
			conn.SetDeadline(start.Add(20 * time.Second))
			io.WriteString(conn, "POST / HTTP/1.1\r\nHost: x\r\n"+head)
			if out, err := io.ReadAll(conn); err != nil || !strings.HasSuffix(string(out), "no") {
				t.Fatalf("%v %q", err, out)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Fatalf("held for %s", d)
			}
		})
	}
}
