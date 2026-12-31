package books

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// What a book looks like and begins with, for agents whose key may see that.

const (
	pagesAtOnce = 4
	openingLong = 4000 // characters: the title and copyright pages, and a little more
	openingRead = 1 << 20
)

func (l *library) agentSees(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		ID   int64
		Page int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	books, _, err := l.search(r, filter{author: -1, shelf: -1, ids: []int64{a.ID}, limit: 1})
	if err != nil {
		return nil, err
	}
	if len(books) == 0 {
		return nil, module.Refused("there is no such book")
	}
	files := books[0].Files
	of := func(format string) int {
		return slices.IndexFunc(files, func(f fileInfo) bool { return f.Format == format })
	}
	i := of("epub")
	if n := of("pdf"); n >= 0 && (i < 0 || a.Page > 0) {
		i = n
	}
	f := files[max(i, 0)]
	told, seen := map[string]any{"id": a.ID, "file": path.Base(f.Path)}, module.Seen{}
	first, last := 0, 0 // its cover
	if f.Format == "pdf" {
		first = max(a.Page, 1)
		last = first + pagesAtOnce - 1
		told["firstPage"] = first
	}
	for p := first; p <= last; p++ {
		b, err := l.Picture(r, f.Disk, f.Path, p)
		var no module.Refused
		if errors.As(err, &no) {
			break // after the last page, or no cover
		}
		if err != nil {
			return nil, err
		}
		seen.Pictures = append(seen.Pictures, b)
	}
	if f.Format == "epub" {
		told["begins"] = l.opening(f)
	}
	if told["pictures"] = len(seen.Pictures); len(seen.Pictures) == 0 && told["begins"] == nil {
		return nil, module.NoPicture
	}
	seen.Told = told
	return seen, nil
}

// opening is the first text of an EPUB; "" if it can't be read.
func (l *library) opening(f fileInfo) string {
	epub, err := l.Open(f.Disk, f.Path)
	if err != nil {
		return ""
	}
	defer epub.Close()
	chapters, err := chaptersOf(epub)
	if err != nil {
		return ""
	}
	st, err := epub.Stat()
	if err != nil {
		return ""
	}
	z, err := ziplimit.NewReader(epub, st.Size())
	if err != nil {
		return ""
	}
	var out strings.Builder
	for _, c := range chapters[:min(len(chapters), 10)] {
		page, err := zipFile(z, c.path)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(page, openingRead))
		page.Close()
		_, body, ok := strings.Cut(string(b), "<body")
		if !ok {
			continue
		}
		if t := plain("<body" + body); t != "" {
			out.WriteString(t + "\n\n")
		}
		if out.Len() >= openingLong {
			break
		}
	}
	return clip(strings.TrimSpace(out.String()), openingLong)
}
