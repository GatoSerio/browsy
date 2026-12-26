package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/extract"
)

// parseOffice reads a document for a preview (a variable for tests).
var parseOffice = extract.Office

// officeResult is a finished Office preview: the response to send, and
// how long it may be sent again for the same file (0: not at all).
type officeResult struct {
	code int
	body []byte // JSON
	ttl  time.Duration
}

func officeJSON(code int, v any, ttl time.Duration) officeResult {
	b, _ := json.Marshal(v)
	return officeResult{code: code, body: b, ttl: ttl}
}

func officeFail(code int, msg string, ttl time.Duration) officeResult {
	return officeJSON(code, apiError{Error: msg}, ttl)
}

func (o officeResult) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(o.code)
	w.Write(o.body)
	w.Write([]byte("\n"))
}

// officeKey names one version of a file.
func officeKey(abs string, info fs.FileInfo) string {
	return abs + "\x00" + strconv.FormatInt(info.Size(), 10) + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

// officeCache keeps recent previews, so asking again (or many visitors of
// one share asking at once) parses the file once.
type officeCache struct {
	mu       sync.Mutex
	m        map[string]*officeEntry
	bytes    int
	maxBytes int // all bodies together
	maxItems int
}

type officeEntry struct {
	done  chan struct{} // closed once res is set (or the entry dropped)
	res   officeResult
	until time.Time
}

var officePreviews = &officeCache{m: map[string]*officeEntry{}, maxBytes: 64 << 20, maxItems: 1000}

// do returns the cached preview for key, waits for one being made, or
// makes it with run. It reports false if ctx ends while waiting.
func (c *officeCache) do(ctx context.Context, key string, run func() officeResult) (officeResult, bool) {
	for {
		c.mu.Lock()
		e := c.m[key]
		if e != nil {
			select {
			case <-e.done:
				if time.Now().Before(e.until) {
					c.mu.Unlock()
					return e.res, true
				}
				c.drop(key, e)
				e = nil
			default:
			}
		}
		if e != nil { // being made by another request
			c.mu.Unlock()
			select {
			case <-e.done:
				continue
			case <-ctx.Done():
				return officeResult{}, false
			}
		}
		e = &officeEntry{done: make(chan struct{})}
		c.m[key] = e
		c.mu.Unlock()

		var res officeResult
		func() {
			defer func() {
				if p := recover(); p != nil {
					// Let waiters go (they run it themselves) before
					// passing the panic on.
					c.mu.Lock()
					delete(c.m, key)
					c.mu.Unlock()
					close(e.done)
					panic(p)
				}
			}()
			res = run()
		}()

		c.mu.Lock()
		if res.ttl > 0 && len(res.body) <= c.maxBytes/4 {
			e.res, e.until = res, time.Now().Add(res.ttl)
			c.bytes += len(res.body)
			c.evict()
		} else {
			delete(c.m, key) // waiters run it themselves
		}
		c.mu.Unlock()
		close(e.done)
		return res, true
	}
}

// drop removes a finished entry. The caller holds mu.
func (c *officeCache) drop(key string, e *officeEntry) {
	if c.m[key] == e {
		delete(c.m, key)
		c.bytes -= len(e.res.body)
	}
}

// evict removes expired entries, then the oldest, until within limits.
// The caller holds mu.
func (c *officeCache) evict() {
	now := time.Now()
	for k, e := range c.m {
		if isClosed(e.done) && !now.Before(e.until) {
			c.drop(k, e)
		}
	}
	for c.bytes > c.maxBytes || len(c.m) > c.maxItems {
		var oldest string
		var at time.Time
		for k, e := range c.m {
			if isClosed(e.done) && (oldest == "" || e.until.Before(at)) {
				oldest, at = k, e.until
			}
		}
		if oldest == "" {
			return
		}
		c.drop(oldest, c.m[oldest])
	}
}

func isClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// officeVisitors limits anonymous share visitors to one preview being made
// at a time per address.
var officeVisitors = newKeyedSem(1)
