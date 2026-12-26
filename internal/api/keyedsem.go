package api

import "sync"

// keyedSem caps how much work runs at once per key (a user, an address).
type keyedSem struct {
	mu  sync.Mutex
	n   map[string]int
	max int
}

func newKeyedSem(max int) *keyedSem {
	return &keyedSem{n: map[string]int{}, max: max}
}

// take reserves a turn for key, or reports false when key has max running.
func (k *keyedSem) take(key string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.n[key] >= k.max {
		return false
	}
	k.n[key]++
	return true
}

func (k *keyedSem) done(key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.n[key] <= 1 {
		delete(k.n, key)
		return
	}
	k.n[key]--
}
