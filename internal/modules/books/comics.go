package books

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nwaples/rardecode/v2"

	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Comics are pictures in a zip (CBZ) or a RAR (CBR), with their details in
// a ComicInfo.xml if whoever made them cared. A RAR is unpacked in a
// process of its own, with limits, into a zip that isn't kept.

const (
	maxPicture = 100 << 20 // a page
	maxInComic = 10000
)

var pageExts = []string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".bmp"}

func isPage(name string) bool {
	base := path.Base(name)
	return slices.Contains(pageExts, strings.ToLower(path.Ext(base))) && !strings.HasPrefix(name, "__MACOSX/") && !strings.HasPrefix(base, ".")
}

func isInfo(name string) bool { return strings.EqualFold(path.Base(name), "ComicInfo.xml") }

func isRar(r io.ReaderAt) bool {
	head := make([]byte, 6)
	n, _ := r.ReadAt(head, 0)
	return n == 6 && string(head) == "Rar!\x1a\x07"
}

// readComic reads a comic's ComicInfo.xml, if it has one.
func readComic(z *zip.Reader) (Meta, error) {
	i := slices.IndexFunc(z.File, func(f *zip.File) bool { return isInfo(f.Name) })
	if i < 0 {
		return Meta{}, nil
	}
	f, err := z.File[i].Open()
	if err != nil {
		return Meta{}, err
	}
	defer f.Close()
	var c struct {
		Title, Series, Number, Volume, Summary   string
		Year, Writer, Penciller, Publisher, GTIN string
		LanguageISO                              string
	}
	if err := decodeXML(f, &c); err != nil {
		return Meta{}, err
	}
	number := func(s string) float64 {
		n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || !(n > 0 && n < 1000) { // a volume is often a year
			return 0
		}
		return n
	}
	m := Meta{Title: line(c.Title), Series: line(c.Series), Publisher: c.Publisher, Language: c.LanguageISO, Description: plain(c.Summary), ISBN: isbn13(c.GTIN), Year: yearOf(c.Year)}
	n, v := number(c.Number), number(c.Volume)
	if m.SeriesIndex = n; n == 0 {
		m.SeriesIndex = v
	}
	if m.Title == "" && m.Series != "" {
		switch text := strconv.FormatFloat(m.SeriesIndex, 'f', -1, 64); {
		case n > 0:
			m.Title = m.Series + " #" + text
		case v > 0:
			m.Title = m.Series + ", vol. " + text
		default:
			m.Title = m.Series
		}
	}
	who := c.Writer
	if strings.TrimSpace(who) == "" {
		who = c.Penciller
	}
	for _, name := range strings.Split(who, ",") {
		m.Authors = append(m.Authors, Author{Name: name})
	}
	return m, nil
}

var (
	inBrackets = regexp.MustCompile(`\s*[(\[]([^()\[\]]*)[)\]]`)
	justYear   = regexp.MustCompile(`^(1[89]\d\d|20\d\d)\b`)
	// "Saga 001", "Saga #12", "Saga v03", "Astérix - Tome 7"
	issueAtEnd = regexp.MustCompile(`(?i)^(.*\S?)[ _-]+(?:(?:#|v(?:ol(?:ume)?)?\.?|t(?:ome|omo)?\.?|n[.º°]?|issue|book)[ _]*(\d{1,4}(?:\.\d+)?)|(0\d{1,3}(?:\.\d+)?|\d{3}))$`)
)

// comicName guesses from "Saga 001 (2012) (Digital).cbz". What comes before
// a " - " is mostly the series: an author only if a folder has that name.
func comicName(p string) Meta {
	dir, base := path.Split(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	year := 0
	for _, x := range inBrackets.FindAllStringSubmatch(stem, -1) {
		if justYear.MatchString(x[1]) && year == 0 {
			year = yearOf(x[1])
		}
	}
	if s := inBrackets.ReplaceAllString(stem, ""); key(s) != "" {
		stem = strings.TrimSpace(s)
	}
	m := fromName(dir + stem + ".cbz")
	m.Year = max(m.Year, year)
	known := len(m.Authors) > 0 && slices.ContainsFunc(strings.Split(dir, "/"), func(d string) bool { return key(d) != "" && key(d) == key(m.Authors[0].Name) })
	if !known {
		m.Authors = nil
		m.Title = numberAtStart.ReplaceAllString(stem, "")
	}
	if m.Series == "" {
		m.SeriesIndex = 0
		if x := issueAtEnd.FindStringSubmatch(m.Title); x != nil && key(x[1]) != "" {
			m.Series = strings.TrimRight(x[1], " -_,")
			m.SeriesIndex, _ = strconv.ParseFloat(x[2]+x[3], 64)
		}
	}
	return m
}

// comic opens a comic as a zip, which out keeps: the file itself, or what
// was in the RAR. first: only its first page, and its details.
func (l *library) comic(ctx context.Context, f *os.File, first bool) (z *zip.Reader, out *os.File, err error) {
	out = f
	if isRar(f) {
		what := "unrar"
		if first {
			what = "unrar-first"
		}
		if out, err = l.convert(ctx, what, f); err != nil {
			return nil, nil, err
		}
	}
	st, err := out.Stat()
	if err == nil {
		z, err = ziplimit.NewReader(out, st.Size())
	}
	if err != nil && out != f {
		out.Close()
	}
	return z, out, err
}

// readComicFile gets a comic's details, and for one that the rest of
// Browsy can't make a picture of, its cover.
func (l *library) readComicFile(ctx context.Context, f *os.File, format, print string) (m Meta, rar bool, err error) {
	rar = isRar(f)
	z, zf, err := l.comic(ctx, f, true)
	if err != nil {
		return m, rar, err
	}
	if zf != f {
		defer zf.Close()
	}
	if rar || format == "cbr" {
		if _, err := l.keepCover(z, print); err != nil {
			slog.Debug("books: cover", "err", err)
		}
	}
	m, err = readComic(z)
	return m, rar, err
}

const coverPrefix = "cover-"

// keepCover makes the cover of a comic from its first page.
func (l *library) keepCover(z *zip.Reader, print string) (name string, err error) {
	defer func() { // the picture can be anything
		if p := recover(); p != nil {
			err = fmt.Errorf("picture: %v", p)
		}
	}()
	var page *zip.File
	for _, f := range z.File {
		if isPage(f.Name) && (page == nil || natural(f.Name, page.Name) < 0) {
			page = f
		}
	}
	if page == nil {
		return "", errCover
	}
	r, err := page.Open()
	if err != nil {
		return "", err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxPicture))
	if err != nil {
		return "", err
	}
	return l.saveCover(b, print)
}

// saveCover keeps a picture as a file's cover.
func (l *library) saveCover(b []byte, print string) (name string, err error) {
	if b, err = asCover(b); err != nil {
		return "", err
	}
	dir, err := l.CacheDir()
	if err != nil {
		return "", err
	}
	// Under its name only once it is whole.
	tmp, err := os.CreateTemp(dir, "making-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	name = filepath.Join(dir, coverPrefix+print+".jpg")
	if err == nil {
		err = os.Rename(tmp.Name(), name)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return name, err
}

// showComicCover answers with the cover of a file Browsy itself can't show.
func (l *library) showComicCover(w http.ResponseWriter, r *http.Request, f *fileInfo) {
	var print string
	if err := l.DB().QueryRowContext(r.Context(), `SELECT print FROM books_files WHERE disk = ? AND path = ?`, f.Disk, f.Path).Scan(&print); err != nil {
		l.Error(w, err)
		return
	}
	dir, err := l.CacheDir()
	if err != nil {
		l.Error(w, err)
		return
	}
	made, err := os.Open(filepath.Join(dir, coverPrefix+print+".jpg"))
	if err != nil {
		var name string
		if name, err = l.makeCover(r.Context(), f, print); err == nil {
			made, err = os.Open(name)
		}
	}
	if err != nil {
		w.Header().Set("Cache-Control", "private, max-age=3600")
		l.Fail(w, http.StatusNotFound, "no cover")
		return
	}
	defer made.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", `"`+print+`"`)
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, "", time.Time{}, made)
}

func fileThere(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

func (l *library) makeCover(ctx context.Context, f *fileInfo, print string) (string, error) {
	done, err := l.covering.Take(ctx, l.Who(ctx))
	if err != nil {
		return "", err
	}
	defer done()
	if dir, err := l.CacheDir(); err == nil { // made while this one waited
		if name := filepath.Join(dir, coverPrefix+print+".jpg"); fileThere(name) {
			return name, nil
		}
	}
	src, err := l.Open(f.Disk, f.Path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	if isKindle(f.Format) {
		st, err := src.Stat()
		if err != nil {
			return "", err
		}
		m, err := openMobi(src, st.Size())
		if err != nil {
			return "", err
		}
		return l.keepKindleCover(m, print)
	}
	z, zf, err := l.comic(ctx, src, true)
	if err != nil {
		return "", err
	}
	if zf != src {
		defer zf.Close()
	}
	return l.keepCover(z, print)
}

// forgetCovers removes covers of files that aren't in the library any more.
func (l *library) forgetCovers(ctx context.Context) error {
	dir, err := l.CacheDir()
	if err != nil {
		return err
	}
	all, err := filepath.Glob(filepath.Join(dir, coverPrefix+"*.jpg"))
	if err != nil || len(all) == 0 {
		return err
	}
	rows, err := l.DB().QueryContext(ctx, `SELECT print FROM books_files WHERE format IN ('cbz', 'cbr', 'azw3', 'mobi')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return err
		}
		used[coverPrefix+p+".jpg"] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, name := range all {
		if !used[filepath.Base(name)] {
			os.Remove(name)
		}
	}
	return nil
}

func (l *library) comicCover(w http.ResponseWriter, r *http.Request) {
	if _, f, ok := l.fileInfoAt(w, r); ok {
		l.showFileCover(w, r, f)
	}
}

// showFileCover answers with the picture a file has.
func (l *library) showFileCover(w http.ResponseWriter, r *http.Request, f *fileInfo) {
	switch {
	case f.Convert:
		l.showComicCover(w, r, f)
	case f.Picture != "":
		l.Thumb(w, r, f.Disk, f.Picture)
	default:
		l.Thumb(w, r, f.Disk, f.Path)
	}
}

// comicPages answers with a comic as a zip, or a Kindle book as an EPUB, for
// the reader.
func (l *library) comicPages(w http.ResponseWriter, r *http.Request) {
	_, f, ok := l.fileInfoAt(w, r)
	if !ok {
		return
	}
	if f.Format != "cbz" && f.Format != "cbr" && !isKindle(f.Format) {
		l.Fail(w, http.StatusBadRequest, "that isn't a comic, nor a Kindle book")
		return
	}
	src, err := l.Open(f.Disk, f.Path)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer src.Close()
	kind := "application/zip"
	var z *os.File
	if isKindle(f.Format) {
		kind = mimeTypes["epub"]
		z, err = l.unmobi(r.Context(), src)
	} else {
		_, z, err = l.comic(r.Context(), src, false)
	}
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		slog.Warn("books: not opened", "path", f.Path, "err", err)
		msg := "this book couldn't be opened: the file may be damaged"
		switch {
		case strings.Contains(err.Error(), errLocked.Error()):
			msg = "this comic is protected with a password"
		case strings.Contains(err.Error(), errDRM.Error()):
			msg = "this book is copy-protected: it opens only in the Kindle it was bought for"
		}
		l.Fail(w, http.StatusUnprocessableEntity, msg)
		return
	}
	if z != src {
		defer z.Close()
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", time.Time{}, z)
}

// convert runs one of the module's commands on a file. What it returns is
// already deleted: closing it frees its space.
func (l *library) convert(ctx context.Context, command string, src *os.File) (*os.File, error) {
	done, err := l.converting.Take(ctx, l.Who(ctx))
	if err != nil {
		return nil, err
	}
	defer done()
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	dir, err := l.CacheDir()
	if err != nil {
		return nil, err
	}
	out, err := os.CreateTemp(dir, command+"-*")
	if err != nil {
		return nil, err
	}
	os.Remove(out.Name())
	ctx, cancel := context.WithTimeout(ctx, convertTime)
	defer cancel()
	cmd, err := module.Command(ctx, "books", command)
	if err == nil {
		var said strings.Builder
		cmd.Stdin, cmd.Stdout, cmd.Stderr = src, out, &capped{b: &said}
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

// limited is the start of a command: its file on stdin, and what it may use.
func limited(times uint64) (size int64, err error) {
	st, err := os.Stdin.Stat()
	if err != nil {
		return 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, errors.New("stdin must be a file")
	}
	debug.SetMemoryLimit(512 << 20)
	for what, n := range map[int]uint64{syscall.RLIMIT_DATA: 1 << 30, syscall.RLIMIT_FSIZE: uint64(st.Size())*times + 64<<20} {
		if err := syscall.Setrlimit(what, &syscall.Rlimit{Cur: n, Max: n}); err != nil {
			return 0, fmt.Errorf("limits: %w", err)
		}
	}
	return st.Size(), nil
}

var errLocked = errors.New("locked with a password")

// unrarCommand is the process: a RAR on stdin, a zip of its pages on stdout.
func unrarCommand(first bool) error {
	if _, err := limited(4); err != nil {
		return err
	}
	return unrar(os.Stdin, os.Stdout, first)
}

func unrar(in io.ReadSeeker, out io.Writer, first bool) error {
	each := func(fn func(h *rardecode.FileHeader, r io.Reader) (more bool, err error)) error {
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return err
		}
		r, err := rardecode.NewReader(in, rardecode.MaxDictionarySize(256<<20))
		for n := 0; err == nil; n++ {
			var h *rardecode.FileHeader
			if h, err = r.Next(); err != nil {
				break
			}
			if n > maxInComic {
				return errors.New("too many files in it")
			}
			if h.IsDir || h.LinkType != rardecode.LinkTypeNone || !isPage(h.Name) && !isInfo(h.Name) {
				continue
			}
			if h.Encrypted {
				return errLocked
			}
			more, err := fn(h, r)
			if err != nil || !more {
				return err
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case errors.Is(err, rardecode.ErrArchiveEncrypted), errors.Is(err, rardecode.ErrArchivedFileEncrypted):
			return errLocked
		}
		return err
	}
	page, left := "", -1 // the only files wanted, if not all
	if first {
		left = 0
		if err := each(func(h *rardecode.FileHeader, _ io.Reader) (bool, error) {
			if isInfo(h.Name) {
				left++
			} else if page == "" || natural(h.Name, page) < 0 {
				page = h.Name
			}
			return true, nil
		}); err != nil && page == "" {
			return err
		}
		if page != "" {
			left++
		}
	}
	z := zip.NewWriter(out)
	pages := 0
	err := each(func(h *rardecode.FileHeader, r io.Reader) (bool, error) {
		if first && h.Name != page && !isInfo(h.Name) {
			return true, nil
		}
		var b bytes.Buffer
		n, err := io.Copy(&b, io.LimitReader(r, maxPicture+1))
		if err != nil {
			return false, err
		}
		if n > maxPicture {
			return false, errors.New("a page is too big")
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: h.Name, Method: zip.Store})
		if err == nil {
			_, err = w.Write(b.Bytes())
		}
		if !isInfo(h.Name) {
			pages++
		}
		left--
		return left != 0, err
	})
	// Of a damaged file, what could be read; not of a locked one.
	if err != nil && (pages == 0 || errors.Is(err, errLocked)) {
		return err
	}
	return z.Close()
}
