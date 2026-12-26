package books

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Writing the library's details to the disk: in an .opf next to each book,
// or inside the EPUBs. Only where they say something else, only what was
// shown first, and the file as it was stays among its versions.

type change struct {
	Field string `json:"field"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

func nameList(as []Author) string {
	var out []string
	for _, a := range as {
		out = append(out, a.Name)
	}
	return strings.Join(out, "\n")
}

func inSeries(m Meta) string {
	if m.Series == "" || m.SeriesIndex == 0 {
		return m.Series
	}
	return m.Series + ", " + strconv.FormatFloat(m.SeriesIndex, 'f', -1, 64)
}

func yearText(y int) string {
	if y == 0 {
		return ""
	}
	return strconv.Itoa(y)
}

// differences is what writing want over have would change. An .opf can't
// say that a detail is empty: the file's own would show through.
func differences(have, want Meta, inside bool) (out []change) {
	add := func(field, from, to string, same bool) {
		if same || to == "" && (!inside || field == "language" || field == "isbn") {
			return // a book keeps its language, and an identifier may be what it is known by
		}
		out = append(out, change{field, clip(from, 300), clip(to, 300)})
	}
	plainly := func(field, from, to string) { add(field, from, to, from == to) }
	plainly("title", have.Title, want.Title)
	plainly("authors", nameList(have.Authors), nameList(want.Authors))
	plainly("series", inSeries(have), inSeries(want))
	plainly("year", yearText(have.Year), yearText(want.Year))
	plainly("language", have.Language, want.Language)
	plainly("publisher", have.Publisher, want.Publisher)
	plainly("isbn", have.ISBN, want.ISBN)
	add("description", have.Description, want.Description, key(have.Description) == key(plain(want.Description)))
	return out
}

type written struct {
	ID      int64    `json:"id"` // of the file
	Book    int64    `json:"book"`
	Title   string   `json:"title"`
	Disk    string   `json:"disk"`
	Path    string   `json:"path"`
	To      string   `json:"to"` // the file that is written
	Changes []change `json:"changes"`
	State   string   `json:"state"` // ready, arriving or denied
	Stamp   string   `json:"stamp"` // of all this: what is written is what was shown

	size, mtime int64
	want        Meta
	cover       int64
}

// toWrite lists the files whose details, or .opf, say something else than
// the library. others counts files that differ and can't be written inside.
func (l *library) toWrite(r *http.Request, inside bool) (out []*written, others int, err error) {
	ctx := r.Context()
	files, err := l.tidyFiles(ctx)
	if err != nil {
		return nil, 0, err
	}
	about := map[int64]string{}
	covers := map[int64]int64{}
	rows, err := l.DB().QueryContext(ctx, `SELECT b.id, b.description, COALESCE((SELECT c.set_at FROM books_covers c WHERE c.book_id = b.id), 0) FROM books_books b`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, cover int64
		var d string
		if err := rows.Scan(&id, &d, &cover); err != nil {
			return nil, 0, err
		}
		about[id], covers[id] = d, cover
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	type said struct {
		meta, own Meta
		format    string
		coverIn   int64
	}
	says := map[int64]said{}
	frows, err := l.DB().QueryContext(ctx, `SELECT id, format, meta, own, cover_in FROM books_files WHERE missing_since IS NULL AND sidecar >= 0`)
	if err != nil {
		return nil, 0, err
	}
	defer frows.Close()
	for frows.Next() {
		var id int64
		var s said
		var meta, own string
		if err := frows.Scan(&id, &s.format, &meta, &own, &s.coverIn); err != nil {
			return nil, 0, err
		}
		json.Unmarshal([]byte(meta), &s.meta)
		json.Unmarshal([]byte(own), &s.own)
		says[id] = s
	}
	if err := frows.Err(); err != nil {
		return nil, 0, err
	}
	now := time.Now().Unix()
	out = []*written{}
	for _, f := range files {
		s, ok := says[f.id]
		if !ok {
			continue
		}
		x := &written{ID: f.id, Book: f.book, Title: f.meta.Title, Disk: f.disk, Path: f.path, To: opfOf(f.path, f.extra.folder()), State: stReady,
			size: f.size, mtime: f.mtime, want: f.meta}
		x.want.Description = about[f.book]
		have := s.meta
		if inside {
			have, x.To = s.own, f.path
		}
		x.Changes = differences(have, x.want, inside)
		if inside && s.format == "epub" && covers[f.book] != 0 && covers[f.book] != s.coverIn {
			x.cover = covers[f.book]
			x.Changes = append(x.Changes, change{Field: "cover"})
		}
		if len(x.Changes) == 0 {
			continue
		}
		if inside && s.format != "epub" {
			others++
			continue
		}
		switch {
		case !l.CanWrite(r, f.disk, x.To) || !l.CanWrite(r, f.disk, homeOf(f.path, f.extra.folder())):
			x.State = stDenied
		case inside && f.mtime > now-arriving && f.mtime <= now+arriving:
			x.State = stArriving
		}
		b, _ := json.Marshal([]any{x.To, x.want, x.cover, have, f.size, f.mtime})
		x.Stamp = fmt.Sprintf("%016x", xxhash.Sum64(b))
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b *written) int {
		return cmp.Or(slices.Index(states, a.State)-slices.Index(states, b.State), cmp.Compare(sortTitle(a.Title, a.want.Language), sortTitle(b.Title, b.want.Language)))
	})
	return out, others, nil
}

func (l *library) writePlan(w http.ResponseWriter, r *http.Request) {
	all, others, err := l.toWrite(r, r.URL.Query().Get("inside") == "1")
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, map[string]any{"files": all[:min(len(all), tidyShown)], "total": len(all), "others": others})
}

// writeDetails writes the files that writePlan showed.
func (l *library) writeDetails(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Inside bool `json:"inside"`
		// TrashOPF: once a book has its details inside, the .opf with its
		// name goes to the trash.
		TrashOPF bool `json:"trashOpf"`
		Files    []struct {
			ID    int64  `json:"id"`
			Stamp string `json:"stamp"`
		} `json:"files"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	if len(req.Files) == 0 || len(req.Files) > 100 {
		l.Fail(w, http.StatusBadRequest, "choose 1 to 100 files at a time")
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	all, _, err := l.toWrite(r, req.Inside)
	if err != nil {
		l.Error(w, err)
		return
	}
	type failure struct {
		ID    int64  `json:"id"`
		Error string `json:"error"`
	}
	done, failed := 0, []failure{}
	for _, f := range req.Files {
		i := slices.IndexFunc(all, func(x *written) bool { return x.ID == f.ID })
		if i < 0 || all[i].Stamp != f.Stamp {
			failed = append(failed, failure{f.ID, "It changed since the list was made"})
			continue
		}
		x := all[i]
		switch x.State {
		case stArriving:
			failed = append(failed, failure{f.ID, "It is still arriving"})
			continue
		case stDenied:
			failed = append(failed, failure{f.ID, "You can't change it"})
			continue
		}
		if req.Inside {
			err = l.writeInside(r, x)
		} else {
			err = l.writeOPF(r, x)
		}
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			slog.Warn("books: write details", "disk", x.Disk, "path", x.To, "err", err)
			failed = append(failed, failure{f.ID, notWritten(err)})
			continue
		}
		done++
		l.Audit(r, "book_details_written", x.Disk, x.To, map[string]string{"title": x.Title})
		if req.Inside && req.TrashOPF {
			if err := l.trashOPF(r, x); err != nil {
				slog.Warn("books: write details", "disk", x.Disk, "path", stemOf(x.Path)+".opf", "err", err)
			}
		}
	}
	l.changed()
	l.JSON(w, http.StatusOK, map[string]any{"done": done, "failed": failed})
}

var errNotSame = errors.New("the new file doesn't read as it should")

func notWritten(err error) string {
	switch {
	case errors.Is(err, errDRM):
		return "It is protected against changes (DRM)"
	case errors.Is(err, errGrowing), errors.Is(err, module.ErrChanged):
		return "It changed since the list was made"
	case errors.Is(err, fs.ErrPermission):
		return "Browsy may not change it on the disk"
	case errors.Is(err, module.ErrNoVersion):
		return "The file as it is now couldn't be kept, so it wasn't changed"
	case errors.Is(err, errNotSame):
		return "The result didn't read well, so the book wasn't changed"
	}
	return "It couldn't be written; the file is as it was"
}

const emptyOPF = `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf"></metadata></package>
`

// writeOPF writes the .opf with the book's name. One that is there keeps
// what else it says; Calibre's metadata.opf is never touched.
func (l *library) writeOPF(r *http.Request, x *written) error {
	src := []byte(emptyOPF)
	var was *module.File
	f, err := l.Open(x.Disk, x.To)
	switch {
	case err == nil:
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		if st.Size() > maxOPF {
			return errors.New("the .opf is too big")
		}
		if src, err = io.ReadAll(io.LimitReader(f, maxOPF)); err != nil {
			return err
		}
		was = &module.File{Size: st.Size(), MTime: st.ModTime().Unix()}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	out, err := editOPF(src, x.want, false)
	if err != nil {
		return err
	}
	got, err := readOPF(bytes.NewReader(out))
	if err != nil {
		return err
	}
	got.tidy()
	if len(differences(got, x.want, false)) > 0 {
		return errNotSame
	}
	return l.Save(r, x.Disk, x.To, was, bytes.NewReader(out), int64(len(out)))
}

func (l *library) writeInside(r *http.Request, x *written) error {
	f, err := l.Open(x.Disk, x.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() != x.size || st.ModTime().Unix() != x.mtime {
		return errGrowing
	}
	var cover []byte
	if x.cover != 0 {
		if cover, err = l.ownCover(r.Context(), x.Book); err != nil {
			return err
		}
	}
	out, err := l.withDetails(r.Context(), f, x.want, cover)
	if err != nil {
		return err
	}
	defer out.Close()
	ost, err := out.Stat()
	if err != nil {
		return err
	}
	if err := sameBook(r.Context(), f, st.Size(), out, ost.Size(), x.want); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := l.Save(r, x.Disk, x.Path, &module.File{Size: x.size, MTime: x.mtime}, out, ost.Size()); err != nil {
		return err
	}
	if x.cover != 0 {
		_, err = l.DB().ExecContext(r.Context(), `UPDATE books_files SET cover_in = ? WHERE id = ?`, x.cover, x.ID)
	}
	return err
}

// sameBook checks a rewritten EPUB: all that the old one has but its details
// is there, unchanged and whole, and it says what it should.
func sameBook(ctx context.Context, old *os.File, oldSize int64, now *os.File, nowSize int64, want Meta) error {
	list := func(r io.ReaderAt, size int64) (map[string]*zip.File, error) {
		z, err := ziplimit.NewReader(r, size)
		if err != nil {
			return nil, err
		}
		out := map[string]*zip.File{}
		for _, f := range z.File {
			if !strings.HasSuffix(f.Name, "/") {
				out[f.Name] = f
			}
		}
		return out, nil
	}
	a, err := list(old, oldSize)
	if err != nil {
		return err
	}
	b, err := list(now, nowSize)
	if err != nil {
		return err
	}
	changed := 0
	for name, f := range a {
		g := b[name]
		if g == nil {
			return fmt.Errorf("%w: %s is missing", errNotSame, name)
		}
		if f.CRC32 != g.CRC32 || f.UncompressedSize64 != g.UncompressedSize64 {
			if !strings.HasSuffix(name, coverName) {
				changed++ // the package file
			}
		}
		// To its end, where its checksum is compared.
		rc, err := g.Open()
		if err != nil {
			return err
		}
		n, err := io.Copy(io.Discard, io.LimitReader(rc, int64(g.UncompressedSize64)+1))
		rc.Close()
		if err != nil || uint64(n) != g.UncompressedSize64 {
			return fmt.Errorf("%w: %s isn't whole", errNotSame, name)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if changed > 1 {
		return errNotSame
	}
	got, err := readEPUB(now, nowSize)
	if err != nil {
		return err
	}
	got.tidy()
	if d := differences(got, want, true); len(d) > 0 {
		return fmt.Errorf("%w: %s", errNotSame, d[0].Field)
	}
	return nil
}

// trashOPF sends the .opf with a book's name to the trash, unless another
// file of the library has that name too.
func (l *library) trashOPF(r *http.Request, x *written) error {
	files, err := l.tidyFiles(r.Context())
	if err != nil {
		return err
	}
	for _, f := range files {
		if f.id != x.ID && f.disk == x.Disk && stemOf(f.path) == stemOf(x.Path) {
			return nil
		}
	}
	err = l.Trash(r, x.Disk, stemOf(x.Path)+".opf")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
