package books

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/pgaskin/kepubify/v4/kepub"

	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Kobo's own reader wants EPUBs with marks added (KEPUB) for quick page
// turns, chapter progress and highlights. kepubify adds them, as a book is
// downloaded. It parses whatever is in the book, so it runs in a process of
// its own, with a limit on time, memory and output.

const convertTime = 2 * time.Minute

// kepub converts an EPUB. The file it returns is already deleted: closing
// it frees its space.
func (l *library) kepub(ctx context.Context, epub *os.File) (*os.File, error) {
	return l.convert(ctx, "kepub", epub)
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
	size, err := limited(3)
	if err != nil {
		return err
	}
	z, err := ziplimit.NewReader(os.Stdin, size)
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
