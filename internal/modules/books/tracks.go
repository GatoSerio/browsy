package books

import (
	"archive/zip"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/cespare/xxhash/v2"

	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/GatoSerio/browsy/internal/module"
)

// Audiobooks in MP3 are mostly a folder with a file for each chapter. Such
// a folder is one file of the library, whose path is the folder's; with
// the tracks in its "CD1", "CD2"… A folder's only MP3, one directly in a
// folder of the library, and files that each name another album are books
// of their own, as an M4B is.

type track struct {
	Path    string  `json:"path"` // in the folder
	Size    int64   `json:"size"`
	MTime   int64   `json:"mtime"`
	Seconds float64 `json:"seconds"`
	Title   string  `json:"title,omitempty"`
}

// extra is what is known of a file besides its details.
type extra struct {
	Rar     bool    `json:"rar,omitempty"`    // a comic, whatever its name says
	Locked  bool    `json:"locked,omitempty"` // a Kindle book that is copy-protected
	Tracks  []track `json:"tracks,omitempty"`
	Picture string  `json:"picture,omitempty"` // a folder's picture, or its track with one
	Since   int64   `json:"since,omitempty"`   // when its tracks were first as they are now
}

// folder: the book is a folder of tracks.
func (e *extra) folder() bool { return e != nil && len(e.Tracks) > 0 }

const maxTracks = 2000

func isAudio(format string) bool { return format == "m4b" || format == "mp3" }

var (
	discFolder = regexp.MustCompile(`(?i)^(cd|dis[ck]|disco|part|parte)[ _.-]*\d{1,3}$`)
	// "Dune (Disc 2)", "Dune - CD 2 of 9"
	discAtEnd = regexp.MustCompile(`(?i)[\s,:([_-]+(cd|dis[ck]|disco)[ _.-]*\d{1,3}(\s*(of|de|/)\s*\d{1,3})?\s*[)\]]?$`)
)

// opfOf is the .opf that is about one file only.
func opfOf(p string, folder bool) string {
	if folder {
		return path.Join(p, path.Base(p)+".opf")
	}
	return stemOf(p) + ".opf"
}

// homeOf is the folder a book is in: its own, if it is one.
func homeOf(p string, folder bool) string {
	if folder {
		return p
	}
	return dirOf(p)
}

// albumDir is the folder whose audiobook an MP3 may be a part of; ok is
// false for one directly in a folder of the library.
func albumDir(roots map[place]bool, f module.File) (dir place, ok bool) {
	dir = place{f.Disk, dirOf(f.Path)}
	if roots[dir] {
		return dir, false
	}
	if up := (place{f.Disk, dirOf(dir.path)}); discFolder.MatchString(path.Base(dir.path)) && !roots[up] {
		dir = up
	}
	return dir, true
}

func (e *extra) same(dir string, files []module.File, picture string) bool {
	if len(e.Tracks) != len(files) || picture != "" && e.Picture != picture {
		return false
	}
	by := map[string]track{}
	for _, t := range e.Tracks {
		by[t.Path] = t
	}
	for _, f := range files {
		if t, ok := by[inFolder(dir, f.Path)]; !ok || t.Size != f.Size || t.MTime != f.MTime {
			return false
		}
	}
	// Its picture is still there, if it was a picture.
	return picture != "" || !slices.Contains(folderPictures, strings.ToLower(e.Picture))
}

func inFolder(dir, p string) string { return strings.TrimPrefix(strings.TrimPrefix(p, dir), "/") }

// album is a folder of MP3s, read.
type album struct {
	extra extra
	print string
	own   Meta
	// apart: each file names an album of its own, so they are many books.
	apart bool
}

func (l *library) readAlbum(ctx context.Context, dir string, files []module.File, picture string) (*album, error) {
	if len(files) > maxTracks {
		return nil, fmt.Errorf("a folder with %d MP3 files", len(files))
	}
	type part struct {
		track
		tags  mediatags.Info
		print string
	}
	parts := make([]part, 0, len(files))
	for _, f := range files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		p := part{track: track{Path: inFolder(dir, f.Path), Size: f.Size, MTime: f.MTime}}
		r, err := l.Open(f.Disk, f.Path)
		if err != nil {
			return nil, err
		}
		if p.print, err = fingerprint(r, f.Size); err == nil {
			p.tags = tagsOf(r, f)
		}
		r.Close()
		if err != nil {
			return nil, err
		}
		if p.Seconds = p.tags.Duration; !(p.Seconds > 0 && p.Seconds < 1e6) {
			p.Seconds = float64(f.Size) / 16000 // 128 kbit/s
		}
		p.Title = line(p.tags.Title)
		parts = append(parts, p)
	}
	// By their numbers if every file has one of its own, else by name.
	numbered := true
	seen := map[string]bool{}
	for _, p := range parts {
		k := fmt.Sprint(path.Dir(p.Path), p.tags.Disc, " ", p.tags.Track)
		numbered = numbered && p.tags.Track > 0 && !seen[k]
		seen[k] = true
	}
	slices.SortStableFunc(parts, func(a, b part) int {
		c := natural(path.Dir(a.Path), path.Dir(b.Path))
		if numbered {
			c = cmp.Or(c, cmp.Compare(a.tags.Disc, b.tags.Disc), cmp.Compare(a.tags.Track, b.tags.Track))
		}
		return cmp.Or(c, natural(a.Path, b.Path))
	})
	out := &album{apart: true}
	albums, h, size := map[string]bool{}, xxhash.New(), int64(0)
	inside := ""
	for _, p := range parts {
		k := key(discAtEnd.ReplaceAllString(p.tags.Album, ""))
		out.apart = out.apart && k != "" && !albums[k]
		albums[k] = true
		out.extra.Tracks = append(out.extra.Tracks, p.track)
		if inside == "" && p.tags.Picture {
			inside = p.Path
		}
		io.WriteString(h, p.print+"\n")
		size += p.Size
		m := bookTags(p.tags)
		if p.tags.Album == "" {
			m.Title = "" // of the chapter
		}
		m.Title = discAtEnd.ReplaceAllString(m.Title, "")
		m.Duration = 0
		out.own.fill(m)
		out.own.Duration += p.Seconds
	}
	out.extra.Picture = cmp.Or(picture, inside)
	out.print = fmt.Sprintf("%d-%016x", size, h.Sum64())
	return out, nil
}

// tagsOf reads an MP3's tags, as far as it can.
func tagsOf(r io.ReaderAt, f module.File) (out mediatags.Info) {
	// A crafted file that crashes the reader is logged and has none.
	defer func() {
		if p := recover(); p != nil {
			slog.Error("books: reader crashed", "disk", f.Disk, "path", f.Path, "panic", p)
			out = mediatags.Info{}
		}
	}()
	i, err := mediatags.Read(r, f.Size)
	if err != nil {
		return out
	}
	if len(i.Comment) < 60 { // "LAME 3.99", "ripped by…": not about the book
		i.Comment = ""
	}
	return *i
}

// natural orders "2" before "10", ignoring case.
func natural(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	number := func(s string) (string, string) {
		rest := strings.TrimLeft(s, "0123456789")
		return strings.TrimLeft(s[:len(s)-len(rest)], "0"), rest
	}
	for a != "" && b != "" {
		if a[0] >= '0' && a[0] <= '9' && b[0] >= '0' && b[0] <= '9' {
			var x, y string
			x, a = number(a)
			y, b = number(b)
			if c := cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y)); c != 0 {
				return c
			}
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

// sendTracks answers with a folder of MP3s as one zip.
func (l *library) sendTracks(w http.ResponseWriter, r *http.Request, f *fileInfo, name string) {
	names := []string{}
	for _, t := range f.extra.Tracks {
		names = append(names, t.Path)
	}
	if p := f.extra.Picture; p != "" && !slices.Contains(names, p) {
		names = append(names, p)
	}
	for _, n := range names {
		if !l.CanRead(r, f.Disk, path.Join(f.Path, n)) {
			http.NotFound(w, r)
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "private, no-cache")
	if r.Method == http.MethodHead {
		return
	}
	z := zip.NewWriter(w)
	err := func() error {
		for _, n := range names {
			if err := r.Context().Err(); err != nil {
				return err
			}
			src, err := l.Open(f.Disk, path.Join(f.Path, n))
			if err != nil {
				return err
			}
			st, err := src.Stat()
			if err == nil {
				var to io.Writer
				// Not made smaller: sound and pictures already are.
				if to, err = z.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Store, Modified: st.ModTime()}); err == nil {
					_, err = io.Copy(to, src)
				}
			}
			src.Close()
			if err != nil {
				return err
			}
		}
		return z.Close()
	}()
	if err != nil {
		if r.Context().Err() == nil {
			slog.Warn("books: download", "path", f.Path, "err", err)
		}
		panic(http.ErrAbortHandler) // so that it isn't taken for whole
	}
}

// fileInfoAt is a file of the library that the person can read. If there
// is none, it has answered.
func (l *library) fileInfoAt(w http.ResponseWriter, r *http.Request) (b *bookDetail, f *fileInfo, ok bool) {
	q := r.URL.Query()
	id, ok := l.fileAt(w, r, q.Get("disk"), q.Get("path"))
	if !ok {
		return nil, nil, false
	}
	var book int64
	err := l.DB().QueryRowContext(r.Context(), `SELECT book_id FROM books_files WHERE id = ?`, id).Scan(&book)
	if err == nil {
		b, err = l.load(r, book)
	}
	if err == nil {
		i := slices.IndexFunc(b.Files, func(x fileInfo) bool { return x.Disk == q.Get("disk") && x.Path == q.Get("path") })
		if i >= 0 {
			return b, &b.Files[i], true
		}
		err = errors.New("a file that isn't in its book")
	}
	l.Error(w, err)
	return nil, nil, false
}

// folderGet downloads an audiobook that is a folder.
func (l *library) folderGet(w http.ResponseWriter, r *http.Request) {
	b, f, ok := l.fileInfoAt(w, r)
	if !ok {
		return
	}
	if !f.extra.folder() {
		l.Fail(w, http.StatusBadRequest, "that isn't a folder of tracks")
		return
	}
	l.sendTracks(w, r, f, downloadName(&b.bookInfo, "mp3"))
}
