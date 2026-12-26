package api

import (
	"context"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/photometa"
)

// H5: Office previews run a few at a time, each within a time limit: when
// all slots stay busy, a preview gives up instead of waiting forever.
func TestDosOfficePreviewSlots(t *testing.T) {
	e, admin, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "a.docx"), []byte("not a zip"))
	old := officeTimeout
	officeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { officeTimeout = old })
	for range cap(officeSlots) {
		officeSlots <- struct{}{}
	}
	start := time.Now()
	code, _ := admin.do("GET", "/api/fs/office?"+q("media", "a.docx"), nil)
	for range cap(officeSlots) {
		<-officeSlots
	}
	if code != 503 || time.Since(start) > 5*time.Second {
		t.Fatalf("preview with no free slot = %d after %v", code, time.Since(start))
	}
	// With a free slot it runs (and this file is no document).
	if code, _ := admin.do("GET", "/api/fs/office?"+q("media", "a.docx"), nil); code != 422 {
		t.Fatalf("preview = %d", code)
	}
}

// H5: a background task that crashes is logged and started again, instead
// of taking the server down.
func TestDosBackgroundTaskRestarts(t *testing.T) {
	old := restartDelay
	restartDelay = 10 * time.Millisecond
	t.Cleanup(func() { restartDelay = old })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var runs atomic.Int32
	again := make(chan struct{})
	goSafe(ctx, "test", func(ctx context.Context) {
		if runs.Add(1) == 1 {
			panic("crafted file")
		}
		close(again)
		<-ctx.Done()
	})
	select {
	case <-again:
	case <-time.After(5 * time.Second):
		t.Fatal("task not started again")
	}
}

// H5: a photo whose reader crashes is skipped.
func TestDosPhotoReaderPanic(t *testing.T) {
	e, _, _ := ncEnv(t)
	writeFile(t, filepath.Join(e.disks, "media", "a.jpg"), []byte("jpeg"))
	old := readPhotoInfo
	readPhotoInfo = func(io.ReaderAt, int64) (*photometa.Info, error) { panic("crafted file") }
	t.Cleanup(func() { readPhotoInfo = old })
	srv := srvOf(e)
	p := srv.permsFor(&auth.User{ID: userID(t, e, "paulo"), Username: "paulo", Role: "admin"})
	m := readPhotoMeta(filepath.Join(e.disks, "media"), "media", index.Hit{Path: "a.jpg", Size: 4}, p)
	if m == nil || m.size != 4 {
		t.Fatalf("meta = %+v", m)
	}
}
