package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// Throttle locks out a key (username or client IP) after too many failed
// logins within a window.
//
// Begin reserves a try before the slow password check, so parallel guesses
// count too. Keys come from visitors, so long ones are hashed, expired ones
// are swept, and the number kept is capped.
type Throttle struct {
	mu        sync.Mutex
	fails     map[string][]time.Time
	pending   map[string]int
	Max       int
	Window    time.Duration
	MaxKeys   int
	lastSweep time.Time
	nowFunc   func() time.Time
}

func NewThrottle(max int, window time.Duration) *Throttle {
	return &Throttle{fails: map[string][]time.Time{}, pending: map[string]int{}, Max: max, Window: window, MaxKeys: 50000, nowFunc: time.Now}
}

const maxKeyLen = 96

func normKey(k string) string {
	if len(k) <= maxKeyLen {
		return k
	}
	sum := sha256.Sum256([]byte(k))
	return k[:32] + "#" + hex.EncodeToString(sum[:16])
}

func (t *Throttle) recent(key string) []time.Time {
	cutoff := t.nowFunc().Add(-t.Window)
	list := t.fails[key]
	i := 0
	for i < len(list) && list[i].Before(cutoff) {
		i++
	}
	list = list[i:]
	if len(list) == 0 {
		delete(t.fails, key)
	} else {
		t.fails[key] = list
	}
	return list
}

// sweep drops expired keys now and then, and keys past MaxKeys.
func (t *Throttle) sweep() {
	now := t.nowFunc()
	if now.Sub(t.lastSweep) < time.Minute && len(t.fails) < t.MaxKeys {
		return
	}
	t.lastSweep = now
	for k := range t.fails {
		t.recent(k)
	}
	for k := range t.fails {
		if len(t.fails) < t.MaxKeys {
			break
		}
		delete(t.fails, k)
	}
}

func (t *Throttle) blocked(keys []string) bool {
	for _, k := range keys {
		if len(t.recent(k))+t.pending[k] >= t.Max {
			return true
		}
	}
	return false
}

// Blocked reports whether any of the keys is locked out.
func (t *Throttle) Blocked(keys ...string) bool {
	ks := make([]string, len(keys))
	for i, k := range keys {
		ks[i] = normKey(k)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.blocked(ks)
}

// Begin reserves a try for the keys, or reports false if any is locked
// out (counting tries still running). Call done exactly once, with whether
// the try failed.
func (t *Throttle) Begin(keys ...string) (done func(failed bool), ok bool) {
	ks := make([]string, len(keys))
	for i, k := range keys {
		ks[i] = normKey(k)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.blocked(ks) {
		return nil, false
	}
	for _, k := range ks {
		t.pending[k]++
	}
	var once sync.Once
	return func(failed bool) {
		once.Do(func() {
			t.mu.Lock()
			defer t.mu.Unlock()
			for _, k := range ks {
				if t.pending[k]--; t.pending[k] <= 0 {
					delete(t.pending, k)
				}
			}
			if failed {
				t.fail(ks)
			}
		})
	}, true
}

// BeginWait is Begin that, when the keys are only busy (tries in flight,
// not failures), waits a moment for a slot instead of refusing: apps such
// as the Nextcloud client send several requests at once, and a refusal
// there reads as a wrong password. Locked-out keys are refused at once.
func (t *Throttle) BeginWait(ctx context.Context, keys ...string) (done func(failed bool), ok bool) {
	for i := 0; ; i++ {
		if done, ok := t.Begin(keys...); ok {
			return done, true
		}
		if i >= 100 || t.lockedOut(keys) {
			return nil, false
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			return nil, false
		}
	}
}

// lockedOut: any key has too many recent failures, tries in flight aside.
func (t *Throttle) lockedOut(keys []string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, k := range keys {
		if len(t.recent(normKey(k))) >= t.Max {
			return true
		}
	}
	return false
}

func (t *Throttle) fail(keys []string) {
	t.sweep()
	now := t.nowFunc()
	for _, k := range keys {
		t.fails[k] = append(t.recent(k), now)
	}
}

func (t *Throttle) Fail(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	ks := make([]string, len(keys))
	for i, k := range keys {
		ks[i] = normKey(k)
	}
	t.fail(ks)
}

func (t *Throttle) Reset(keys ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, k := range keys {
		delete(t.fails, normKey(k))
	}
}
