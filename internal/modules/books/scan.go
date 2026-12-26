package books

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/db"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/cespare/xxhash/v2"
)

// Formats, best first: the first one a book has gives it its cover and,
// where files disagree, its details.
var formats = []string{"epub", "pdf", "m4b"}

var exts = []string{".epub", ".pdf", ".m4b", ".opf"}

const sidecarName = "metadata.opf"

// A book whose files are gone keeps its shelves and typed details this long,
// in case they come back (from the trash, or a disk set up again).
const keepMissing = 90 * 24 * time.Hour

func formatOf(p string) string {
	return strings.TrimPrefix(strings.ToLower(path.Ext(p)), ".")
}

// stemOf is a path without its extension: "Dune" for "Dune.epub".
func stemOf(p string) string {
	p = strings.TrimSuffix(p, path.Ext(p))
	if e := path.Ext(p); strings.EqualFold(e, ".kepub") {
		p = strings.TrimSuffix(p, e)
	}
	return p
}

type folder struct {
	ID   int64  `json:"id"`
	Disk string `json:"disk"`
	Path string `json:"path"`
	// Incoming: new books are dropped here, and moved to the library from it.
	Incoming bool `json:"incoming,omitempty"`
}

// holds: the folder has the file or folder at path in it.
func (f folder) holds(disk, p string) bool {
	return f.Disk == disk && (f.Path == "" || p == f.Path || strings.HasPrefix(p, f.Path+"/"))
}

// folderOf is the closest of the library's folders that a file is in.
func folderOf(all []folder, disk, p string) (best folder, ok bool) {
	for _, f := range all {
		if f.holds(disk, p) && (!ok || len(f.Path) > len(best.Path)) {
			best, ok = f, true
		}
	}
	return best, ok
}

func (l *library) folders(ctx context.Context) ([]folder, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, disk, path, incoming FROM books_folders ORDER BY disk, path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []folder{}
	for rows.Next() {
		var f folder
		if err := rows.Scan(&f.ID, &f.Disk, &f.Path, &f.Incoming); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// look syncs the library if the index of one of its disks changed.
func (l *library) look(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dirty.Swap(false) {
		l.seen = nil
	}
	folders, err := l.folders(ctx)
	if err == nil {
		now := map[string]int64{}
		same := l.seen != nil
		for _, f := range folders {
			v := l.IndexVersion(f.Disk)
			now[f.Disk] = v
			if old, ok := l.seen[f.Disk]; !ok || old != v {
				same = false
			}
		}
		if same {
			return
		}
		if err = l.sync(ctx, folders); err == nil {
			l.seen = now
		}
	}
	if err != nil && ctx.Err() == nil {
		slog.Warn("books: sync", "err", err)
	}
}

type place struct{ disk, path string }

type known struct {
	id, book, size, mtime, sidecar int64
	missing                        bool
	meta                           Meta
}

// sync makes the library match the file index.
func (l *library) sync(ctx context.Context, folders []folder) error {
	present := map[place]module.File{}
	sidecars := map[place]int64{} // folder → mtime of its metadata.opf
	own := map[place]int64{}      // book without extension → mtime of the .opf with its name
	perFolder := map[place]int{}  // folder and format → files
	crowded := map[place]bool{}   // folders with more than one book: whose is the metadata.opf?
	for _, f := range folders {
		files, err := l.Files(ctx, f.Disk, f.Path, exts)
		if err != nil {
			return err
		}
		for _, x := range files {
			at := place{x.Disk, x.Path}
			if _, dup := present[at]; dup {
				continue // library folders inside one another
			}
			dir := place{x.Disk, path.Dir(x.Path)}
			if formatOf(x.Path) == "opf" {
				if path.Base(x.Path) == sidecarName {
					sidecars[dir] = x.MTime
				} else {
					own[place{x.Disk, stemOf(x.Path)}] = x.MTime
				}
				continue
			}
			present[at] = x
			k := place{x.Disk, dir.path + "/" + formatOf(x.Path)}
			if perFolder[k]++; perFolder[k] > 1 {
				crowded[dir] = true
			}
		}
	}

	have := map[place]known{}
	rows, err := l.DB().QueryContext(ctx, `SELECT id, book_id, disk, path, size, mtime, sidecar, missing_since IS NOT NULL, meta FROM books_files`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k known
		var at place
		var meta string
		if err := rows.Scan(&k.id, &k.book, &at.disk, &at.path, &k.size, &k.mtime, &k.sidecar, &k.missing, &meta); err != nil {
			rows.Close()
			return err
		}
		json.Unmarshal([]byte(meta), &k.meta)
		have[at] = k
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err // an incomplete list would look like new files
	}

	// Gone first, so that a file moved outside Browsy is known when it is
	// found at its new place.
	now := time.Now().Unix()
	for at, k := range have {
		if _, ok := present[at]; !ok && !k.missing {
			if _, err := l.DB().ExecContext(ctx, `UPDATE books_files SET missing_since = ? WHERE id = ?`, now, k.id); err != nil {
				return err
			}
		}
	}

	type job struct {
		file    module.File
		sidecar int64
		old     *known
	}
	var jobs []job
	for at, x := range present {
		dir := place{at.disk, path.Dir(at.path)}
		j := job{file: x}
		if m := own[place{at.disk, stemOf(at.path)}]; m != 0 {
			j.sidecar = m
		} else if !crowded[dir] {
			j.sidecar = sidecars[dir]
		}
		if k, ok := have[at]; ok {
			if k.size == x.Size && k.mtime == x.MTime && k.sidecar == j.sidecar {
				if k.missing { // back from the trash
					if _, err := l.DB().ExecContext(ctx, `UPDATE books_files SET missing_since = NULL WHERE id = ?`, k.id); err != nil {
						return err
					}
				}
				continue
			}
			j.old = &k
		}
		jobs = append(jobs, j)
	}
	// In order, so that who comes first doesn't change from run to run.
	sort.Slice(jobs, func(a, b int) bool {
		x, y := jobs[a].file, jobs[b].file
		return x.Disk < y.Disk || (x.Disk == y.Disk && x.Path < y.Path)
	})
	l.done.Store(0)
	l.todo.Store(int64(len(jobs)))
	defer l.todo.Store(0)
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := l.take(ctx, j.file, j.sidecar, j.old); err != nil {
			return err
		}
		l.done.Add(1)
	}
	return l.tidyUp(ctx)
}

// take reads one new or changed file into the library.
func (l *library) take(ctx context.Context, f module.File, sidecar int64, old *known) error {
	print, own, meta, err := l.read(f, sidecar)
	if err != nil {
		// Not readable now (gone again, no permission): left as it is, and
		// tried again when something on the disk changes.
		slog.Debug("books: skip", "disk", f.Disk, "path", f.Path, "err", err)
		return nil
	}
	mj, _ := json.Marshal(meta)
	oj, _ := json.Marshal(own)
	var id, book int64
	if old == nil {
		if id, book, err = l.movedFrom(ctx, print, formatOf(f.Path)); err != nil {
			return err
		}
	}
	tx, err := l.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if old == nil {
		if id != 0 {
			if _, err := tx.Exec(`UPDATE books_files SET disk = ?, path = ?, size = ?, mtime = ?, sidecar = ?, meta = ?, own = ?, missing_since = NULL WHERE id = ?`,
				f.Disk, f.Path, f.Size, f.MTime, sidecar, mj, oj, id); err != nil {
				return err
			}
			if err := rebuild(tx, book); err != nil {
				return err
			}
			return tx.Commit()
		}
		if book, err = bookFor(tx, meta, formatOf(f.Path)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO books_files(book_id, disk, path, format, size, mtime, sidecar, print, meta, own) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			book, f.Disk, f.Path, formatOf(f.Path), f.Size, f.MTime, sidecar, print, mj, oj); err != nil {
			return err
		}
		if err := rebuild(tx, book); err != nil {
			return err
		}
		return tx.Commit()
	}

	book = old.book
	if matchKey(old.meta) != matchKey(meta) {
		// It says it is another book now. If it shares this one with other
		// files, it leaves them. Not if that is what the library calls this
		// one: then its details were written to the file.
		var others int
		if err := tx.QueryRow(`SELECT count(*) FROM books_files WHERE book_id = ?1 AND id != ?2 AND NOT EXISTS (SELECT 1 FROM books_books WHERE id = ?1 AND match = ?3)`, book, old.id, matchKey(meta)).Scan(&others); err != nil {
			return err
		}
		if others > 0 {
			if book, err = bookFor(tx, meta, formatOf(f.Path)); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`UPDATE books_files SET book_id = ?, size = ?, mtime = ?, sidecar = ?, print = ?, meta = ?, own = ?, missing_since = NULL WHERE id = ?`,
		book, f.Size, f.MTime, sidecar, print, mj, oj, old.id); err != nil {
		return err
	}
	for _, b := range []int64{old.book, book} {
		if err := rebuild(tx, b); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// movedFrom finds the same file known at a place where it no longer is: it
// moved, and keeps its book. The index can list a file at both places for a
// while (a scan adds what is new first and drops what is gone at its end),
// so for one not known to be missing the disk has the last word.
func (l *library) movedFrom(ctx context.Context, print, format string) (id, book int64, err error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT id, book_id, disk, path, missing_since IS NOT NULL FROM books_files
		WHERE print = ? AND format = ? ORDER BY missing_since IS NULL, missing_since DESC, id LIMIT 50`, print, format)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var at place
		var missing bool
		if err := rows.Scan(&id, &book, &at.disk, &at.path, &missing); err != nil {
			return 0, 0, err
		}
		if !missing {
			f, err := l.Open(at.disk, at.path)
			if err == nil {
				f.Close()
			}
			missing = errors.Is(err, fs.ErrNotExist)
		}
		if missing {
			return id, book, nil
		}
	}
	return 0, 0, rows.Err()
}

// read gets a file's fingerprint, what it says itself, and its details: with
// the .opf next to it, and what can't be read guessed from its name.
func (l *library) read(f module.File, sidecar int64) (print string, own, m Meta, err error) {
	r, err := l.Open(f.Disk, f.Path)
	if err != nil {
		return "", own, m, err
	}
	defer r.Close()
	if print, err = fingerprint(r, f.Size); err != nil {
		return "", own, m, err
	}
	if sidecar != 0 {
		m = l.readSidecar(f)
	}
	own = func() (own Meta) {
		// A crafted file that crashes a reader is logged and skipped.
		defer func() {
			if p := recover(); p != nil {
				slog.Error("books: reader crashed", "disk", f.Disk, "path", f.Path, "panic", p)
				own = Meta{}
			}
		}()
		var err error
		switch formatOf(f.Path) {
		case "epub":
			own, err = readEPUB(r, f.Size)
		case "m4b":
			own, err = readM4B(r, f.Size)
		}
		if err != nil {
			slog.Debug("books: details", "disk", f.Disk, "path", f.Path, "err", err)
		}
		return own
	}()
	own.tidy()
	m.fill(own)
	guess := fromName(f.Path)
	if m.Title != "" && key(m.Title) != key(guess.Title) {
		guess.Authors = nil // the name is about something else
	}
	m.fill(guess)
	m.tidy()
	if m.Title == "" {
		m.Title = path.Base(f.Path)
	}
	return print, own, m, nil
}

func (l *library) readSidecar(f module.File) Meta {
	r, err := l.Open(f.Disk, stemOf(f.Path)+".opf")
	if err != nil {
		r, err = l.Open(f.Disk, path.Join(path.Dir(f.Path), sidecarName))
	}
	if err != nil {
		return Meta{}
	}
	defer r.Close()
	m, err := readOPF(r)
	if err != nil {
		return Meta{}
	}
	m.tidy()
	return m
}

// fingerprint tells a file by its size, start and end.
func fingerprint(r io.ReaderAt, size int64) (string, error) {
	const part = 64 << 10
	h := xxhash.New()
	for _, off := range []int64{0, max(0, size-part)} {
		if _, err := io.Copy(h, io.NewSectionReader(r, off, part)); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%d-%016x", size, h.Sum64()), nil
}

// bookFor finds the book a new file belongs to, or makes one. A second file
// of the same format is another edition (or a copy): a book of its own.
func bookFor(tx *sql.Tx, m Meta, format string) (int64, error) {
	k := matchKey(m)
	if k != "" {
		var id int64
		err := tx.QueryRow(`SELECT id FROM books_books b WHERE match = ? AND NOT EXISTS
			(SELECT 1 FROM books_files f WHERE f.book_id = b.id AND f.format = ?) ORDER BY id LIMIT 1`, k, format).Scan(&id)
		if err == nil || !errors.Is(err, sql.ErrNoRows) {
			return id, err
		}
	}
	res, err := tx.Exec(`INSERT INTO books_books(match, title, sort_title) VALUES (?, '', '')`, k)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// rebuild sets a book's details from its files, unless someone typed them.
func rebuild(tx *sql.Tx, book int64) error {
	var edited bool
	if err := tx.QueryRow(`SELECT edited FROM books_books WHERE id = ?`, book).Scan(&edited); err != nil || edited {
		return err
	}
	rows, err := tx.Query(`SELECT format, meta FROM books_files WHERE book_id = ? ORDER BY missing_since IS NOT NULL, id`, book)
	if err != nil {
		return err
	}
	by := map[string][]Meta{}
	for rows.Next() {
		var f, mj string
		var m Meta
		if err := rows.Scan(&f, &mj); err != nil {
			rows.Close()
			return err
		}
		json.Unmarshal([]byte(mj), &m)
		by[f] = append(by[f], m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var m Meta
	for _, f := range formats {
		for _, x := range by[f] {
			m.fill(x)
		}
	}
	if m.Title == "" {
		return nil // no files left: tidyUp removes it
	}
	return save(tx, book, m, false)
}

// save writes a book's details.
func save(tx *sql.Tx, book int64, m Meta, edited bool) error {
	if _, err := tx.Exec(`UPDATE books_books SET match = ?, title = ?, sort_title = ?, series = ?, series_sort = ?, series_index = ?, year = ?,
		language = ?, publisher = ?, description = ?, isbn = ?, edited = ? WHERE id = ?`,
		matchKey(m), m.Title, sortTitle(m.Title, m.Language), m.Series, fold(m.Series), m.SeriesIndex, m.Year,
		m.Language, m.Publisher, m.Description, m.ISBN, edited, book); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM books_book_authors WHERE book_id = ?`, book); err != nil {
		return err
	}
	var names []string
	for i, a := range m.Authors {
		// Of two spellings the one typed by someone stays, else the longer
		// in bytes: the one with its accents and spaces. A name filed by its
		// book ("Queirós, Eça de") beats our guess.
		if _, err := tx.Exec(`INSERT INTO books_authors(name, key, sort) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET sort = CASE WHEN ? THEN excluded.sort ELSE sort END,
				name = CASE WHEN ? OR length(CAST(excluded.name AS BLOB)) > length(CAST(name AS BLOB)) THEN excluded.name ELSE name END`,
			a.Name, key(a.Name), sortName(a), a.Sort != "", edited); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO books_book_authors(book_id, author_id, pos)
			SELECT ?, id, ? FROM books_authors WHERE key = ?`, book, i, key(a.Name)); err != nil {
			return err
		}
		names = append(names, a.Name)
	}
	if _, err := tx.Exec(`DELETE FROM books_fts WHERE rowid = ?`, book); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO books_fts(rowid, title, authors, series, isbn) VALUES (?, ?, ?, ?, ?)`,
		book, m.Title, strings.Join(names, " "), m.Series, m.ISBN)
	return err
}

// tidyUp forgets files missing for long, books without files and authors
// without books.
func (l *library) tidyUp(ctx context.Context) error {
	if _, err := l.DB().ExecContext(ctx, `DELETE FROM books_files WHERE missing_since < ?`, time.Now().Add(-keepMissing).Unix()); err != nil {
		return err
	}
	for _, q := range []string{
		`DELETE FROM books_books WHERE NOT EXISTS (SELECT 1 FROM books_files f WHERE f.book_id = books_books.id)`,
		`DELETE FROM books_authors WHERE NOT EXISTS (SELECT 1 FROM books_book_authors a WHERE a.author_id = books_authors.id)`,
	} {
		if _, err := l.DB().ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// moved keeps library folders and files that Browsy renames or moves.
func (l *library) moved(fromDisk, from, toDisk, to string) {
	cut := utf8.RuneCountInString(from) + 1 // substr counts characters
	under, uargs := db.Under("path", from)
	for _, t := range []string{"books_folders", "books_files"} {
		if _, err := l.DB().Exec(`UPDATE OR IGNORE `+t+` SET disk = ?, path = ? || substr(path, ?) WHERE disk = ? AND `+under,
			append([]any{toDisk, to, cut, fromDisk}, uargs...)...); err != nil {
			slog.Warn("books: follow a move", "err", err)
		}
	}
}
