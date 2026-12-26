package api

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Room for a chunk is taken a step at a time as its bytes arrive, not for
// the whole chunk before it is read: a chunk sent a byte now and then holds
// back one step, not its declared length. Each step is checked and taken
// under s.quota.reserve, so chunks written side by side can't together go
// past the disk's free space or a space limit. What is taken is given back
// once what arrived is recorded.

const chunkStep = 1 << 20

// Chunk requests running at once. A request waiting for its upload's lock
// counts too, so a queue of them can't grow without end.
const (
	maxChunksPerLink = 16 // through one upload link
	maxChunksPerAddr = 4  // through upload links, from one address (crowdIP)
	maxChunksPerUser = 8  // a person's own uploads
)

var (
	errNoDiskRoom    = errors.New("not enough free space on the disk")
	errUploadDropped = errors.New("the upload was cancelled")
	errLinkFull      = errors.New("the upload link takes no more")
)

// roomError is a step of room that could not be taken.
type roomError struct{ err error }

func (e *roomError) Error() string { return e.err.Error() }
func (e *roomError) Unwrap() error { return e.err }

// roomHold is the room one chunk has taken so far.
type roomHold struct {
	s        *Server
	diskKeys []string // s.writing keys counting room taken and not yet written
	holdKeys []string // s.writing keys counting room taken, written or not, until release
	// check, under s.quota.reserve, reports whether n more bytes fit, with
	// what is taken now (this hold's own room included) counted.
	check func(n int64) error
	// quota, if set, takes n more bytes of a space limit (outside the lock).
	quota func(n int64) (done func(kept int64), err error)

	reserved, written int64
	dones             []func(int64)
}

// take takes n more bytes of room.
func (h *roomHold) take(n int64) error {
	h.s.quota.reserve.Lock()
	if err := h.check(n); err != nil {
		h.s.quota.reserve.Unlock()
		return err
	}
	h.s.writing.adjust(n, h.diskKeys...)
	h.s.writing.adjust(n, h.holdKeys...)
	h.s.quota.reserve.Unlock()
	h.reserved += n
	if h.quota != nil {
		done, err := h.quota(n)
		if err != nil {
			return err
		}
		h.dones = append(h.dones, done)
	}
	return nil
}

// wrote records n bytes now on the disk: the disk counts them itself.
func (h *roomHold) wrote(n int64) {
	h.written += n
	h.s.writing.adjust(-n, h.diskKeys...)
}

// release gives back all the room taken. It may be called more than once.
func (h *roomHold) release() {
	h.s.writing.adjust(-(h.reserved - h.written), h.diskKeys...)
	h.s.writing.adjust(-h.reserved, h.holdKeys...)
	for _, d := range h.dones {
		d(0)
	}
	h.reserved, h.written, h.dones = 0, 0, nil
}

// copyRoom copies up to limit bytes from src to dst, taking room for them
// a step at a time before they are read. stopped, when it turns true, ends
// the copy with errUploadDropped. A step refused ends it with a roomError.
func copyRoom(dst io.Writer, src io.Reader, limit int64, h *roomHold, stopped func() bool) (int64, error) {
	buf := make([]byte, 32<<10)
	var n, left int64 // copied; room taken and not yet used
	for n < limit {
		if stopped != nil && stopped() {
			return n, errUploadDropped
		}
		if left == 0 {
			step := min(chunkStep, limit-n)
			if err := h.take(step); err != nil {
				return n, &roomError{err}
			}
			left = step
		}
		m, rerr := src.Read(buf[:min(int64(len(buf)), left)])
		if m > 0 {
			wn, werr := dst.Write(buf[:m])
			n += int64(wn)
			left -= int64(wn)
			h.wrote(int64(wn))
			if werr != nil {
				return n, werr
			}
		}
		if rerr == io.EOF {
			return n, nil
		}
		if rerr != nil {
			if stopped != nil && stopped() {
				return n, errUploadDropped
			}
			return n, rerr
		}
	}
	return n, nil
}

// activeChunk is a chunk being written to an upload now. stop ends it, for
// an upload that is dropped meanwhile: its body stops being read, and the
// room it holds is given back.
type activeChunk struct {
	rc      *http.ResponseController
	stopped atomic.Bool
	mu      sync.Mutex
	over    bool // the request is done: its connection may serve another

	group   string       // the upload link's slot key, for link uploads
	started time.Time    // when the request came
	got     atomic.Int64 // bytes read from its body so far
	slow    atomic.Bool  // stopped for being too slow (stopSlowChunk), not dropped
}

// countReader counts what is read into n.
type countReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c countReader) Read(p []byte) (int, error) {
	m, err := c.r.Read(p)
	c.n.Add(int64(m))
	return m, err
}

// A link's chunk slots held by chunks sent very slowly (a byte now and
// then keeps a request alive) would keep everyone else out. When they are
// all taken, the slowest that has run a while below slowChunkRate makes
// room.
const slowChunkRate = 16 << 10 // bytes a second

var slowChunkAfter = 30 * time.Second

// stopSlowChunk stops the slowest chunk of the group that runs below
// slowChunkRate, and reports whether there was one.
func (s *Server) stopSlowChunk(group string, now time.Time) bool {
	var slow *activeChunk
	var slowRate float64
	s.uploadActive.Range(func(_, v any) bool {
		a := v.(*activeChunk)
		el := now.Sub(a.started)
		if a.group != group || a.stopped.Load() || el < slowChunkAfter {
			return true
		}
		if rate := float64(a.got.Load()) / el.Seconds(); rate < slowChunkRate && (slow == nil || rate < slowRate) {
			slow, slowRate = a, rate
		}
		return true
	})
	if slow == nil {
		return false
	}
	slow.slow.Store(true)
	slow.stop()
	return true
}

func (a *activeChunk) stop() {
	a.stopped.Store(true)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.over {
		a.rc.SetReadDeadline(time.Now())
	}
}

func (a *activeChunk) end() {
	a.mu.Lock()
	a.over = true
	a.mu.Unlock()
}

// stopChunk ends the chunk being written to the upload with this id, if any.
func (s *Server) stopChunk(id string) {
	if a, ok := s.uploadActive.Load(id); ok {
		a.(*activeChunk).stop()
	}
}

// slotCounter counts requests running now by key.
type slotCounter struct {
	mu sync.Mutex
	n  map[string]int
}

type slot struct {
	key string
	max int
}

// take counts one more request under every slot's key, or none when any
// of them is full.
func (c *slotCounter) take(slots ...slot) (done func(), ok bool) {
	done, full := c.takeOr(slots...)
	return done, full == ""
}

// takeOr is take, saying which key was full when it can't.
func (c *slotCounter) takeOr(slots ...slot) (done func(), full string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	for _, sl := range slots {
		if c.n[sl.key] >= sl.max {
			return nil, sl.key
		}
	}
	for _, sl := range slots {
		c.n[sl.key]++
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			for _, sl := range slots {
				if c.n[sl.key]--; c.n[sl.key] <= 0 {
					delete(c.n, sl.key)
				}
			}
		})
	}, ""
}
