package api

import (
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
)

// Speed limits (limits.go: rateDown, rateUp). One pace per person and
// direction, shared by all their requests: ten downloads at once together
// go no faster than one. Bursts of up to a second's worth pass at once.

type pacer struct {
	mu   sync.Mutex
	next time.Time // when the bytes already let through are paid for
}

// wait blocks until n more bytes may pass at rate bytes a second.
func (p *pacer) wait(ctx context.Context, n int, rate int64) error {
	if rate <= 0 || n <= 0 {
		return nil
	}
	p.mu.Lock()
	now := time.Now()
	if p.next.Before(now.Add(-time.Second)) {
		p.next = now.Add(-time.Second) // allow a second's burst after a pause
	}
	p.next = p.next.Add(time.Duration(float64(n) / float64(rate) * float64(time.Second)))
	d := p.next.Sub(now)
	p.mu.Unlock()
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type userPacers struct{ down, up pacer }

// paceChunk keeps each wait short, so the pace stays smooth.
const paceChunk = 32 << 10

// throttle applies the person's speed limits to the response and the
// request body. Without limits it returns them unchanged.
func (s *Server) throttle(w http.ResponseWriter, r *http.Request, u *auth.User) (http.ResponseWriter, *http.Request) {
	l := s.limitsFor(r.Context(), u.ID)
	if l.RateDown <= 0 && l.RateUp <= 0 {
		return w, r
	}
	v, _ := s.pacers.LoadOrStore(u.ID, &userPacers{})
	ps := v.(*userPacers)
	if l.RateDown > 0 {
		w = &paceWriter{ResponseWriter: w, ctx: r.Context(), p: &ps.down, rate: l.RateDown}
	}
	if l.RateUp > 0 && r.Body != nil && r.Body != http.NoBody {
		r2 := *r
		r2.Body = &paceReader{rc: r.Body, ctx: r.Context(), p: &ps.up, rate: l.RateUp}
		r = &r2
	}
	return w, r
}

type paceWriter struct {
	http.ResponseWriter
	ctx  context.Context
	p    *pacer
	rate int64
}

func (w *paceWriter) Write(b []byte) (int, error) {
	done := 0
	for done < len(b) {
		n := min(len(b)-done, paceChunk)
		if err := w.p.wait(w.ctx, n, w.rate); err != nil {
			return done, err
		}
		m, err := w.ResponseWriter.Write(b[done : done+n])
		done += m
		if err != nil {
			return done, err
		}
	}
	return done, nil
}

// ReadFrom keeps io.Copy (http.ServeContent) going through Write.
func (w *paceWriter) ReadFrom(r io.Reader) (int64, error) {
	return io.CopyBuffer(writerOnly{w}, r, make([]byte, paceChunk))
}

type writerOnly struct{ io.Writer }

func (w *paceWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *paceWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type paceReader struct {
	rc   io.ReadCloser
	ctx  context.Context
	p    *pacer
	rate int64
}

func (r *paceReader) Read(b []byte) (int, error) {
	if len(b) > paceChunk {
		b = b[:paceChunk]
	}
	n, err := r.rc.Read(b)
	if n > 0 {
		if werr := r.p.wait(r.ctx, n, r.rate); werr != nil {
			return n, werr
		}
	}
	return n, err
}

func (r *paceReader) Close() error { return r.rc.Close() }
