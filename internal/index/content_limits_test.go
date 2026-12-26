package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file whose reader crashes or hangs is skipped; the batch goes on.
func TestContentReaderPanicAndTimeout(t *testing.T) {
	ix, root := setup(t)
	os.WriteFile(filepath.Join(root, "media", "Docs", "more.txt"), []byte("more"), 0o644)
	ctx := context.Background()
	if err := ix.ScanDisk(ctx, "media"); err != nil {
		t.Fatal(err)
	}
	oldFn, oldT := readTextFn, readTimeout
	t.Cleanup(func() { readTextFn, readTimeout = oldFn, oldT })
	readTimeout = 50 * time.Millisecond
	calls := 0
	readTextFn = func(ctx context.Context, abs, name, kind string) (string, error) {
		calls++
		if calls == 1 {
			panic("crafted file")
		}
		<-ctx.Done() // hangs until the per-file timeout
		return "", ctx.Err()
	}
	start := time.Now()
	n, err := ix.contentBatch(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 || calls < 2 {
		t.Fatalf("handled %d files, %d reads", n, calls)
	}
	if el := time.Since(start); el > 5*time.Second {
		t.Fatalf("took %v", el)
	}
}
