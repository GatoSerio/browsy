package books

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/pgaskin/kepubify/v4/kepub"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Kobo's own reader wants EPUBs with marks added (KEPUB) for quick page
// turns, chapter progress and highlights. kepubify adds them, as a book is
// downloaded. It parses whatever is in the book, so it runs in a process of
// its own, with a limit on time, memory and output.

const kepubTime = 2 * time.Minute

// kepub converts an EPUB. The file it returns is already deleted: closing
// it frees its space.
func (l *library) kepub(ctx context.Context, epub *os.File) (*os.File, error) {
	select {
	case l.converting <- struct{}{}:
		defer func() { <-l.converting }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	dir, err := l.CacheDir()
	if err != nil {
		return nil, err
	}
	out, err := os.CreateTemp(dir, "kepub-*")
	if err != nil {
		return nil, err
	}
	os.Remove(out.Name())
	ctx, cancel := context.WithTimeout(ctx, kepubTime)
	defer cancel()
	cmd, err := module.Command(ctx, "books", "kepub")
	if err == nil {
		var said strings.Builder
		cmd.Stdin, cmd.Stdout, cmd.Stderr = epub, out, &capped{b: &said}
		if err = cmd.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && said.Len() > 0 {
				err = errors.New(strings.TrimSpace(said.String()))
			}
		}
	}
	if err != nil {
		out.Close()
		return nil, err
	}
	return out, nil
}

// capped keeps the start of what a command says.
type capped struct{ b *strings.Builder }

func (c *capped) Write(p []byte) (int, error) {
	if room := 300 - c.b.Len(); room > 0 {
		c.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

var errDRM = errors.New("the book is copy-protected")

// kepubCommand is the process: an EPUB on stdin, a KEPUB on stdout.
func kepubCommand() error {
	st, err := os.Stdin.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("stdin must be a file")
	}
	debug.SetMemoryLimit(512 << 20)
	for what, n := range map[int]uint64{syscall.RLIMIT_DATA: 1 << 30, syscall.RLIMIT_FSIZE: uint64(st.Size())*3 + 64<<20} {
		if err := syscall.Setrlimit(what, &syscall.Rlimit{Cur: n, Max: n}); err != nil {
			return fmt.Errorf("limits: %w", err)
		}
	}
	z, err := ziplimit.NewReader(os.Stdin, st.Size())
	if err != nil {
		return err
	}
	for _, f := range z.File {
		if strings.EqualFold(f.Name, "META-INF/rights.xml") {
			return errDRM // its pages are encrypted: nothing to mark
		}
	}
	return kepub.NewConverter().Convert(context.Background(), os.Stdout, z)
}
