package api

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Opening the app or a Nextcloud app must not wait for a home folder to be
// measured (every file read; many seconds on a big or sleeping disk), and
// requests that need the measure at once share one.
func TestHomeSizeDoesNotWait(t *testing.T) {
	v := s6Setup(t)
	srv := srvOf(v.e)
	release := make(chan struct{})
	var walks atomic.Int32
	old := measureHome
	measureHome = func(dir string) int64 {
		walks.Add(1)
		<-release
		return old(dir)
	}
	t.Cleanup(func() { measureHome = old })
	// Forget what setup measured.
	srv.quota.mu.Lock()
	srv.quota.init()
	delete(srv.quota.use, "ana")
	srv.quota.mu.Unlock()

	// The account page answers while the measure runs.
	start := time.Now()
	v.ana.ok("GET", "/api/me", nil, 200)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("/api/me waited %v for the home folder to be measured", d)
	}
	// Limit checks wait for the real figure, all for the same measure.
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() { defer wg.Done(); srv.homeUsed(context.Background(), "ana") }()
	}
	time.Sleep(200 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := walks.Load(); n != 1 {
		t.Errorf("home folder measured %d times at once, want 1", n)
	}
	// Measured now: shown at once, with the files in it.
	used, ok := srv.homeShown(context.Background(), "ana")
	if !ok || used < int64(len("trip")) {
		t.Errorf("homeShown = %d, %v", used, ok)
	}
}
