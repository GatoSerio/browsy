package books

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

func (l *library) routes(r chi.Router) {
	r.Get("/", l.list)
	r.Get("/status", l.status)
	r.Get("/home", l.home)
	r.Put("/places", l.placePut)
	r.Get("/files/cover", l.comicCover)
	r.Get("/files/pages", l.comicPages)
	r.Get("/files/zip", l.folderGet)
	r.Get("/year", l.year)
	r.Put("/goal", l.goalPut)
	r.Post("/finished", l.finishedPut)
	r.Put("/finished/{id}", l.finishedPut)
	r.Delete("/finished/{id}", l.finishedPut)
	r.Get("/bookmarks", l.bookmarks)
	r.Post("/bookmarks", l.bookmarkAdd)
	r.Patch("/bookmarks/{id}", l.bookmarkChange)
	r.Delete("/bookmarks/{id}", l.bookmarkChange)
	r.Get("/word", l.word)
	r.Get("/mail", l.mailGet)
	r.Put("/mail", l.mailPut)
	r.Post("/mail/send", l.mailSend)
	r.Put("/books/{id}/finished", l.finish)
	r.Put("/books/{id}/mine", l.mine)
	r.Delete("/books/{id}/place", l.finish)
	r.Get("/authors", l.authors)
	r.Get("/series", l.series)
	r.Get("/books/{id}", l.book)
	r.Patch("/books/{id}", l.edit)
	r.Delete("/books/{id}/edits", l.unedit)
	r.Get("/books/{id}/cover", l.bookCover)
	r.Post("/books/{id}/lookup", l.lookup)
	r.Get("/lookup/sources", l.lookupSources)
	r.Get("/lookup/more", l.lookupMore)
	r.Get("/lookup/cover", l.lookupCover)
	r.Post("/devices/check", l.deviceCheck)
	r.Post("/devices/connect", l.deviceConnect)
	r.Post("/devices/password", l.devicePassword)
	r.Get("/kobo/devices", l.koboDevices)
	r.Delete("/kobo/devices/{id}", l.koboUnlist)
	r.Get("/kobo/shelves", l.koboShelves)
	r.Put("/kobo/shelves/{id}", l.koboShelfSet)
	r.Delete("/kobo/shelves/{id}", l.koboShelfSet)
	r.Get("/shelves", l.shelves)
	r.Post("/shelves", l.shelfCreate)
	r.Patch("/shelves/{id}", l.shelfChange)
	r.Delete("/shelves/{id}", l.shelfDelete)
	r.Put("/shelves/{id}/books/{book}", l.shelfAdd)
	r.Delete("/shelves/{id}/books/{book}", l.shelfRemove)
}

func (l *library) adminRoutes(r chi.Router) {
	r.Get("/folders", l.foldersList)
	r.Post("/folders", l.folderAdd)
	r.Delete("/folders/{id}", l.folderRemove)
	r.Get("/tidy", l.tidyPlan)
	r.Post("/tidy", l.tidyMove)
	r.Get("/duplicates", l.doublesList)
	r.Post("/duplicates/trash", l.doublesTrash)
	r.Post("/duplicates/join", l.doublesJoin)
	r.Post("/duplicates/distinct", l.doublesDistinct)
	r.Get("/details", l.writePlan)
	r.Post("/details", l.writeDetails)
	r.Get("/lookup", l.lookedList)
	r.Post("/lookup", l.lookAll)
	r.Post("/lookup/save", l.lookedSave)
	r.Post("/lookup/forget", l.lookedForget)
	r.Get("/work", l.workNow)
	r.Get("/settings", l.settingsGet)
	r.Patch("/settings/{source}", l.settingsPut)
}

type authorRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type fileInfo struct {
	Disk     string  `json:"disk"`
	Path     string  `json:"path"`
	Format   string  `json:"format"`
	Size     int64   `json:"size"`
	MTime    int64   `json:"mtime"` // unix seconds
	Narrator string  `json:"narrator,omitempty"`
	Duration float64 `json:"duration,omitempty"` // seconds
	Place    *spot   `json:"place,omitempty"`    // where the person is in it
	fileLook
	Tracks []track `json:"tracks,omitempty"` // of a folder, when one book is asked for

	extra extra
}

// fileLook is what else the web app has to know to show a file.
type fileLook struct {
	Folder  bool   `json:"folder,omitempty"`    // a folder of MP3s
	Picture string `json:"picture,omitempty"`   // the file that has its picture, if another
	Convert bool   `json:"convert,omitempty"`   // one that only this module can open
	Locked  bool   `json:"protected,omitempty"` // and it can't: it is copy-protected
}

func (e *extra) look(p, format string) (f fileLook) {
	if e.folder() {
		f.Folder = true
		if e.Picture != "" {
			f.Picture = path.Join(p, e.Picture)
		} else {
			f.Picture = path.Join(p, e.Tracks[0].Path)
		}
	}
	f.Convert, f.Locked = e.Rar || format == "cbr" || isKindle(format), e.Locked
	return f
}

type bookInfo struct {
	ID          int64       `json:"id"`
	Title       string      `json:"title"`
	Authors     []authorRef `json:"authors"`
	Series      string      `json:"series,omitempty"`
	SeriesIndex float64     `json:"seriesIndex,omitempty"`
	Year        int         `json:"year,omitempty"`
	Cover       int64       `json:"cover,omitempty"` // when a picture was chosen for it; 0 = its file's own
	Stars       int         `json:"stars,omitempty"` // the person's own, 1 to 5
	Want        bool        `json:"want,omitempty"`  // they mean to read it
	Files       []fileInfo  `json:"files"`           // those the person can read, best for a cover first
}

type bookDetail struct {
	bookInfo
	Language    string  `json:"language,omitempty"`
	Publisher   string  `json:"publisher,omitempty"`
	Description string  `json:"description,omitempty"`
	ISBN        string  `json:"isbn,omitempty"`
	Edited      bool    `json:"edited"`
	CanEdit     bool    `json:"canEdit"`
	Shelves     []int64 `json:"shelves"` // that it is on: the person's own and everyone's
}

// visible is the condition for books (alias b) with a file the person can
// read, of one of the formats if any are given.
func (l *library) visible(r *http.Request, formats ...string) (string, []any, error) {
	cond, args, err := l.Readable(r)
	if len(formats) > 0 {
		cond += ` AND f.format IN (?` + strings.Repeat(`,?`, len(formats)-1) + `)`
		for _, f := range formats {
			args = append(args, f)
		}
	}
	return `EXISTS (SELECT 1 FROM books_files f WHERE f.book_id = b.id AND f.missing_since IS NULL AND ` + cond + `)`, args, err
}

// idParam is a number in the address; 0, which nothing has, if it isn't one.
func idParam(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return n
}

func num(r *http.Request, name string) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return max(n, 0)
}

// words is an FTS5 query: each word typed starts one in the book's details.
func words(text string) string {
	var out []string
	for _, w := range strings.Fields(text) {
		if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			out = append(out, `"`+strings.ReplaceAll(w, `"`, `""`)+`"*`)
		}
	}
	return strings.Join(out, " ")
}

const firstAuthor = `(SELECT a.sort FROM books_book_authors x JOIN books_authors a ON a.id = x.author_id WHERE x.book_id = b.id ORDER BY x.pos LIMIT 1)`

var orders = map[string]string{
	"title":  `b.sort_title, b.id`,
	"author": firstAuthor + ` IS NULL, ` + firstAuthor + `, b.series_sort, b.series_index, b.sort_title, b.id`,
	"added":  `b.added_at DESC, b.id DESC`,
	"year":   `b.year DESC, b.sort_title, b.id`,
	"series": `b.series_index, b.sort_title, b.id`,
}

// filter is what books to list. The zero value is all of them.
type filter struct {
	text          string
	formats       []string // with a file in one of these; none = any
	author, shelf int64    // -1 = any
	series        string
	ids           []int64 // one of these; none = any
	state         string  // a key of narrowed; "" = any
	lacks         string  // a key of lacks; "" = whatever they lack
	reading       bool    // state reading, the last read first
	sort          string
	limit, offset int64
}

func filterOf(r *http.Request) filter {
	q := r.URL.Query()
	f := filter{text: q.Get("q"), author: -1, shelf: -1, series: q.Get("series"), sort: q.Get("sort"), state: q.Get("state"), limit: num(r, "limit"), offset: num(r, "offset")}
	if q.Has("author") {
		f.author = num(r, "author")
	}
	if q.Has("shelf") {
		f.shelf = num(r, "shelf")
	}
	return f
}

func (l *library) list(w http.ResponseWriter, r *http.Request) {
	f := filterOf(r)
	if x := r.URL.Query().Get("format"); x != "" {
		f.formats = strings.Split(x, ",")
	}
	if f.limit == 0 || f.limit > 200 {
		f.limit = 60
	}
	books, total, err := l.search(r, f)
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, map[string]any{"books": books, "total": total})
}

// search lists the books the person can see, and how many there are in all.
func (l *library) search(r *http.Request, f filter) ([]*bookInfo, int, error) {
	out := []*bookInfo{}
	cond, args, err := l.visible(r, f.formats...)
	if err != nil {
		return nil, 0, err
	}
	where := []string{cond}
	add := func(c string, x ...any) {
		where = append(where, c)
		args = append(args, x...)
	}
	if strings.TrimSpace(f.text) != "" {
		m := words(f.text)
		if m == "" { // only punctuation typed
			return out, 0, nil
		}
		add(`b.id IN (SELECT rowid FROM books_fts WHERE books_fts MATCH ?)`, m)
	}
	if f.author >= 0 {
		add(`b.id IN (SELECT book_id FROM books_book_authors WHERE author_id = ?)`, f.author)
	}
	if f.series != "" {
		add(`b.series_sort = ?`, fold(f.series))
	}
	if len(f.ids) > 0 {
		list, err := json.Marshal(f.ids)
		if err != nil {
			return nil, 0, err
		}
		add(`b.id IN (SELECT value FROM json_each(?))`, string(list))
	}
	if f.shelf >= 0 {
		add(`b.id IN (SELECT sb.book_id FROM books_shelf_books sb JOIN books_shelves s ON s.id = sb.shelf_id WHERE s.id = ? AND (s.user_id = ? OR s.user_id IS NULL))`,
			f.shelf, l.User(r).ID)
	}
	order, ok := orders[f.sort]
	if !ok {
		order = orders["title"]
	}
	var by []any
	if cond, ok := narrowed[f.state]; ok {
		add(cond, repeated(cond, l.User(r).ID)...)
	}
	if cond, ok := lacks[f.lacks]; ok {
		add(cond)
	}
	if f.sort == "stars" {
		order, by = starsOf+` DESC, b.sort_title, b.id`, []any{l.User(r).ID}
	}
	if f.reading {
		add(readingNow, l.User(r).ID)
		order, by = lastRead, []any{l.User(r).ID}
	}
	from := ` FROM books_books b WHERE ` + strings.Join(where, " AND ")
	var total int
	if err := l.DB().QueryRowContext(r.Context(), `SELECT count(*)`+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT b.id, b.title, b.series, b.series_index, b.year, COALESCE((SELECT c.set_at FROM books_covers c WHERE c.book_id = b.id), 0)`+from+` ORDER BY `+order+` LIMIT ? OFFSET ?`,
		slices.Concat(args, by, []any{f.limit, f.offset})...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		b := &bookInfo{}
		if err := rows.Scan(&b.ID, &b.Title, &b.Series, &b.SeriesIndex, &b.Year, &b.Cover); err != nil {
			return nil, 0, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, l.complete(r, out)
}

// complete adds the authors and the files the person can read.
func (l *library) complete(r *http.Request, books []*bookInfo) error {
	if len(books) == 0 {
		return nil
	}
	by := map[int64]*bookInfo{}
	ids := make([]any, 0, len(books))
	for _, b := range books {
		b.Authors, b.Files = []authorRef{}, []fileInfo{}
		by[b.ID] = b
		ids = append(ids, b.ID)
	}
	in := `(?` + strings.Repeat(`,?`, len(ids)-1) + `)`
	rows, err := l.DB().QueryContext(r.Context(), `SELECT x.book_id, a.id, a.name FROM books_book_authors x JOIN books_authors a ON a.id = x.author_id
		WHERE x.book_id IN `+in+` ORDER BY x.pos`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var a authorRef
		if err := rows.Scan(&id, &a.ID, &a.Name); err != nil {
			return err
		}
		by[id].Authors = append(by[id].Authors, a)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	mine, err := l.DB().QueryContext(r.Context(), `SELECT book_id, stars, want FROM books_mine WHERE user_id = ? AND book_id IN `+in, append([]any{l.User(r).ID}, ids...)...)
	if err != nil {
		return err
	}
	defer mine.Close()
	for mine.Next() {
		var id int64
		var stars int
		var want bool
		if err := mine.Scan(&id, &stars, &want); err != nil {
			return err
		}
		by[id].Stars, by[id].Want = stars, want
	}
	if err := mine.Err(); err != nil {
		return err
	}
	cond, args, err := l.Readable(r)
	if err != nil {
		return err
	}
	files, err := l.DB().QueryContext(r.Context(), `SELECT f.book_id, f.disk, f.path, f.format, f.size, f.mtime, f.meta, f.extra, p.at, p.frac, p.progress, p.finished, p.updated_at
		FROM books_files f LEFT JOIN books_places p ON p.file_id = f.id AND p.user_id = ?
		WHERE f.book_id IN `+in+` AND f.missing_since IS NULL AND `+cond+` ORDER BY f.id`, slices.Concat([]any{l.User(r).ID}, ids, args)...)
	if err != nil {
		return err
	}
	defer files.Close()
	for files.Next() {
		var id int64
		var f fileInfo
		var mj, xj string
		var m Meta
		var at, updated sql.NullInt64
		var frac, progress sql.NullFloat64
		var finished sql.NullBool
		if err := files.Scan(&id, &f.Disk, &f.Path, &f.Format, &f.Size, &f.MTime, &mj, &xj, &at, &frac, &progress, &finished, &updated); err != nil {
			return err
		}
		if updated.Valid {
			f.Place = &spot{at.Int64, frac.Float64, progress.Float64, finished.Bool, updated.Int64}
		}
		json.Unmarshal([]byte(mj), &m)
		json.Unmarshal([]byte(xj), &f.extra)
		f.fileLook = f.extra.look(f.Path, f.Format)
		f.Narrator, f.Duration = m.Narrator, m.Duration
		by[id].Files = append(by[id].Files, f)
	}
	for _, b := range books {
		slices.SortStableFunc(b.Files, func(x, y fileInfo) int { return slices.Index(formats, x.Format) - slices.Index(formats, y.Format) })
	}
	return files.Err()
}

// find loads the book in the address, if the person can see it. If not, it
// has answered.
func (l *library) find(w http.ResponseWriter, r *http.Request) (*bookDetail, bool) {
	b, err := l.load(r, idParam(r, "id"))
	if err == nil {
		b.CanEdit, err = l.canEdit(r, b.ID)
	}
	if err == nil {
		b.Shelves, err = l.shelvesOf(r, b.ID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		l.Fail(w, http.StatusNotFound, "no such book")
		return nil, false
	}
	if err != nil {
		l.Error(w, err)
		return nil, false
	}
	return b, true
}

// load reads a book's details; sql.ErrNoRows if the person can't see it.
func (l *library) load(r *http.Request, id int64) (*bookDetail, error) {
	cond, args, err := l.visible(r)
	if err != nil {
		return nil, err
	}
	b := &bookDetail{Shelves: []int64{}}
	err = l.DB().QueryRowContext(r.Context(), `SELECT b.id, b.title, b.series, b.series_index, b.year, b.language, b.publisher, b.description, b.isbn, b.edited,
		COALESCE((SELECT c.set_at FROM books_covers c WHERE c.book_id = b.id), 0)
		FROM books_books b WHERE b.id = ? AND `+cond, append([]any{id}, args...)...).
		Scan(&b.ID, &b.Title, &b.Series, &b.SeriesIndex, &b.Year, &b.Language, &b.Publisher, &b.Description, &b.ISBN, &b.Edited, &b.Cover)
	if err != nil {
		return nil, err
	}
	if err := l.complete(r, []*bookInfo{&b.bookInfo}); err != nil {
		return nil, err
	}
	for i := range b.Files {
		b.Files[i].Tracks = b.Files[i].extra.Tracks
	}
	return b, nil
}

// canEdit: everyone sees the same details, so changing them takes the
// right to change every file of the book.
func (l *library) canEdit(r *http.Request, book int64) (bool, error) {
	rows, err := l.DB().QueryContext(r.Context(), `SELECT disk, path FROM books_files WHERE book_id = ? AND missing_since IS NULL`, book)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	ok := true
	for rows.Next() {
		var disk, path string
		if err := rows.Scan(&disk, &path); err != nil {
			return false, err
		}
		ok = ok && l.CanWrite(r, disk, path)
	}
	return ok, rows.Err()
}

func (l *library) shelvesOf(r *http.Request, book int64) ([]int64, error) {
	rows, err := l.DB().QueryContext(r.Context(), `SELECT s.id FROM books_shelves s JOIN books_shelf_books x ON x.shelf_id = s.id
		WHERE (s.user_id = ? OR s.user_id IS NULL) AND x.book_id = ? ORDER BY s.id`, l.User(r).ID, book)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (l *library) book(w http.ResponseWriter, r *http.Request) {
	if b, ok := l.find(w, r); ok {
		l.JSON(w, http.StatusOK, b)
	}
}

// edit replaces a book's details with what someone typed.
func (l *library) edit(w http.ResponseWriter, r *http.Request) {
	b, ok := l.editable(w, r)
	if !ok {
		return
	}
	var req struct {
		Title       string   `json:"title"`
		Authors     []string `json:"authors"`
		Series      string   `json:"series"`
		SeriesIndex float64  `json:"seriesIndex"`
		Year        int      `json:"year"`
		Language    string   `json:"language"`
		Publisher   string   `json:"publisher"`
		Description string   `json:"description"`
		ISBN        string   `json:"isbn"`
		Cover       string   `json:"cover"` // "" as it is, "file" the file's own, or one from lookup
	}
	if !l.Read(w, r, &req) {
		return
	}
	m := Meta{Title: req.Title, Series: req.Series, SeriesIndex: req.SeriesIndex, Year: req.Year,
		Language: req.Language, Publisher: req.Publisher, Description: req.Description, ISBN: isbn13(req.ISBN)}
	for _, a := range req.Authors {
		m.Authors = append(m.Authors, Author{Name: a})
	}
	m.tidy()
	if m.Title == "" {
		l.Fail(w, http.StatusBadRequest, "a book needs a title")
		return
	}
	if m.ISBN == "" && strings.TrimSpace(req.ISBN) != "" {
		l.Fail(w, http.StatusBadRequest, "that ISBN isn't right: check its digits")
		return
	}
	if m.Year != req.Year {
		l.Fail(w, http.StatusBadRequest, "that year isn't right")
		return
	}
	var cover []byte
	if req.Cover != "" && req.Cover != "file" {
		var err error
		if cover, err = l.coverFrom(r.Context(), req.Cover, true); err == nil {
			cover, err = asCover(cover)
		}
		if err != nil {
			slog.Warn("books: cover online", "err", err)
			l.Fail(w, http.StatusBadGateway, "that cover couldn't be fetched: choose another, or save without it")
			return
		}
	}
	if !l.write(w, r, func(tx *sql.Tx) error {
		if req.Cover == "file" {
			if _, err := tx.Exec(`DELETE FROM books_covers WHERE book_id = ?`, b.ID); err != nil {
				return err
			}
		}
		if cover != nil {
			if err := setCover(tx, b.ID, cover); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE books_books SET looked_up = 0 WHERE id = ?`, b.ID); err != nil {
			return err
		}
		return save(tx, b.ID, m, true)
	}) {
		return
	}
	l.Audit(r, "book_details_changed", b.Files[0].Disk, b.Files[0].Path, map[string]any{"title": m.Title})
	l.book(w, r)
}

// unedit goes back to what the files say.
func (l *library) unedit(w http.ResponseWriter, r *http.Request) {
	b, ok := l.editable(w, r)
	if !ok {
		return
	}
	if !l.write(w, r, func(tx *sql.Tx) error {
		for _, q := range []string{`UPDATE books_books SET edited = 0, looked_up = 0 WHERE id = ?`, `DELETE FROM books_covers WHERE book_id = ?`} {
			if _, err := tx.Exec(q, b.ID); err != nil {
				return err
			}
		}
		return rebuild(tx, b.ID)
	}) {
		return
	}
	l.Audit(r, "book_details_reset", b.Files[0].Disk, b.Files[0].Path, nil)
	l.book(w, r)
}

func (l *library) change(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := l.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *library) write(w http.ResponseWriter, r *http.Request, fn func(*sql.Tx) error) bool {
	err := l.change(r.Context(), fn)
	if err != nil {
		l.Error(w, err)
	}
	return err == nil
}

type counted struct {
	ID     int64  `json:"id,omitempty"`
	Name   string `json:"name"`
	Books  int    `json:"books"`
	Shared bool   `json:"shared,omitempty"` // a shelf everyone sees
}

func (l *library) count(r *http.Request, query string, args ...any) ([]counted, error) {
	rows, err := l.DB().QueryContext(r.Context(), query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []counted{}
	for rows.Next() {
		var c counted
		if err := rows.Scan(&c.ID, &c.Name, &c.Books); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// The authors, series and shelves with books the person can see, of the
// formats if any are given.

func (l *library) authorList(r *http.Request, formats ...string) ([]counted, error) {
	cond, args, err := l.visible(r, formats...)
	if err != nil {
		return nil, err
	}
	return l.count(r, `SELECT a.id, a.name, count(*) FROM books_authors a JOIN books_book_authors x ON x.author_id = a.id JOIN books_books b ON b.id = x.book_id
		WHERE `+cond+` GROUP BY a.id ORDER BY a.sort, a.id`, args...)
}

func (l *library) seriesList(r *http.Request, formats ...string) ([]counted, error) {
	cond, args, err := l.visible(r, formats...)
	if err != nil {
		return nil, err
	}
	return l.count(r, `SELECT 0, min(b.series), count(*) FROM books_books b WHERE b.series != '' AND `+cond+` GROUP BY b.series_sort ORDER BY b.series_sort`, args...)
}

func (l *library) shelfList(r *http.Request, formats ...string) ([]counted, error) {
	cond, args, err := l.visible(r, formats...)
	if err != nil {
		return nil, err
	}
	mine, err := l.count(r, `SELECT s.id, s.name, (SELECT count(*) FROM books_shelf_books x JOIN books_books b ON b.id = x.book_id WHERE x.shelf_id = s.id AND `+cond+`)
		FROM books_shelves s WHERE s.user_id = ? ORDER BY s.name, s.id`, append(slices.Clone(args), l.User(r).ID)...)
	if err != nil {
		return nil, err
	}
	all, err := l.count(r, `SELECT s.id, s.name, (SELECT count(*) FROM books_shelf_books x JOIN books_books b ON b.id = x.book_id WHERE x.shelf_id = s.id AND `+cond+`)
		FROM books_shelves s WHERE s.user_id IS NULL ORDER BY s.name, s.id`, args...)
	for _, c := range all {
		// One whose books the person can't open is none of their business.
		if c.Books > 0 || l.User(r).Admin {
			c.Shared = true
			mine = append(mine, c)
		}
	}
	return mine, err
}

func (l *library) names(w http.ResponseWriter, out []counted, err error) {
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, out)
}

func (l *library) authors(w http.ResponseWriter, r *http.Request) {
	out, err := l.authorList(r)
	l.names(w, out, err)
}

// status says whether there is a library and whether it is being read.
func (l *library) status(w http.ResponseWriter, r *http.Request) {
	var folders int
	if err := l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_folders`).Scan(&folders); err != nil {
		l.Error(w, err)
		return
	}
	arrived := 0
	if l.User(r).Admin {
		if err := l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_files f WHERE f.missing_since IS NULL AND
			(SELECT d.incoming FROM books_folders d WHERE d.disk = f.disk AND (d.path = '' OR substr(f.path, 1, length(d.path) + 1) = d.path || '/')
			ORDER BY length(d.path) DESC LIMIT 1)`).Scan(&arrived); err != nil {
			l.Error(w, err)
			return
		}
	}
	todo := l.todo.Load()
	l.JSON(w, http.StatusOK, map[string]any{
		"setUp": folders > 0, "reading": todo > 0 || l.dirty.Load(), "todo": todo, "done": min(l.done.Load(), todo), "arrived": arrived,
	})
}

// ---- shelves: each person's own, and everyone's ----

// changes is the condition for the shelves (alias s) the person may change:
// their own, and for admins everyone's.
func (l *library) changes(r *http.Request) (string, []any) {
	u := l.User(r)
	return `(s.user_id = ? OR (? AND s.user_id IS NULL))`, []any{u.ID, u.Admin}
}

func (l *library) shelves(w http.ResponseWriter, r *http.Request) {
	out, err := l.shelfList(r)
	l.names(w, out, err)
}

const maxShelves = 200

type shelfAsk struct {
	Name   *string
	Shared *bool // everyone's; only admins say
}

// readShelf reads a new or changed shelf. If it can't, it has answered.
func (l *library) readShelf(w http.ResponseWriter, r *http.Request) (ask shelfAsk, ok bool) {
	if !l.Read(w, r, &ask) {
		return ask, false
	}
	if ask.Name != nil {
		name := line(*ask.Name)
		if name == "" || utf8.RuneCountInString(name) > 100 {
			l.Fail(w, http.StatusBadRequest, "a shelf needs a name of up to 100 letters")
			return ask, false
		}
		ask.Name = &name
	}
	if ask.Shared != nil && !l.User(r).Admin {
		l.Fail(w, http.StatusForbidden, "only admins look after the shelves everyone sees")
		return ask, false
	}
	return ask, true
}

// owner is whose a shelf is, as kept: nil for everyone's.
func (l *library) owner(r *http.Request, shared bool) any {
	if shared {
		return nil
	}
	return l.User(r).ID
}

// shelfTaken answers when there is a shelf with that name already.
func (l *library) shelfTaken(w http.ResponseWriter, r *http.Request, name string, owner any, but int64) bool {
	var n int
	if err := l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_shelves WHERE user_id IS ? AND name = ? AND id != ?`, owner, name, but).Scan(&n); err != nil {
		l.Error(w, err)
		return true
	}
	if n > 0 {
		l.Fail(w, http.StatusConflict, "there is a shelf with that name already")
	}
	return n > 0
}

func (l *library) shelfCreate(w http.ResponseWriter, r *http.Request) {
	ask, ok := l.readShelf(w, r)
	if !ok {
		return
	}
	if ask.Name == nil {
		l.Fail(w, http.StatusBadRequest, "a shelf needs a name of up to 100 letters")
		return
	}
	shared := ask.Shared != nil && *ask.Shared
	owner := l.owner(r, shared)
	if l.shelfTaken(w, r, *ask.Name, owner, 0) {
		return
	}
	var n int
	if err := l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_shelves WHERE user_id IS ?`, owner).Scan(&n); err != nil {
		l.Error(w, err)
		return
	}
	if n >= maxShelves {
		l.Fail(w, http.StatusBadRequest, "there are too many shelves")
		return
	}
	res, err := l.DB().ExecContext(r.Context(), `INSERT INTO books_shelves(user_id, name) VALUES (?, ?)`, owner, *ask.Name)
	if err != nil {
		l.Error(w, err)
		return
	}
	id, _ := res.LastInsertId()
	l.JSON(w, http.StatusOK, counted{ID: id, Name: *ask.Name, Shared: shared})
}

// shelfDone answers after a change to one of the person's shelves.
func (l *library) shelfDone(w http.ResponseWriter, res sql.Result, err error) {
	if err != nil {
		l.Error(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		l.Fail(w, http.StatusNotFound, "no such shelf")
		return
	}
	l.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// shelfChange renames a shelf, or makes it everyone's or the admin's own.
func (l *library) shelfChange(w http.ResponseWriter, r *http.Request) {
	ask, ok := l.readShelf(w, r)
	if !ok {
		return
	}
	id := idParam(r, "id")
	cond, args := l.changes(r)
	var name string
	var shared bool
	err := l.DB().QueryRowContext(r.Context(), `SELECT s.name, s.user_id IS NULL FROM books_shelves s WHERE s.id = ? AND `+cond, append([]any{id}, args...)...).Scan(&name, &shared)
	if errors.Is(err, sql.ErrNoRows) {
		l.Fail(w, http.StatusNotFound, "no such shelf")
		return
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	if ask.Name != nil {
		name = *ask.Name
	}
	if ask.Shared != nil {
		shared = *ask.Shared
	}
	owner := l.owner(r, shared)
	if l.shelfTaken(w, r, name, owner, id) {
		return
	}
	res, err := l.DB().ExecContext(r.Context(), `UPDATE books_shelves AS s SET name = ?, user_id = ? WHERE s.id = ? AND `+cond, append([]any{name, owner, id}, args...)...)
	l.shelfDone(w, res, err)
}

func (l *library) shelfDelete(w http.ResponseWriter, r *http.Request) {
	cond, args := l.changes(r)
	res, err := l.DB().ExecContext(r.Context(), `DELETE FROM books_shelves AS s WHERE s.id = ? AND `+cond, append([]any{idParam(r, "id")}, args...)...)
	l.shelfDone(w, res, err)
}

// canFill answers unless the person may put books on the shelf.
func (l *library) canFill(w http.ResponseWriter, r *http.Request, shelf int64) bool {
	cond, args := l.changes(r)
	var n int
	if err := l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_shelves s WHERE s.id = ? AND `+cond, append([]any{shelf}, args...)...).Scan(&n); err != nil {
		l.Error(w, err)
		return false
	}
	if n == 0 {
		l.Fail(w, http.StatusNotFound, "no such shelf")
	}
	return n > 0
}

func (l *library) shelfAdd(w http.ResponseWriter, r *http.Request) {
	shelf, book := idParam(r, "id"), idParam(r, "book")
	if !l.canFill(w, r, shelf) {
		return
	}
	cond, args, err := l.visible(r)
	if err != nil {
		l.Error(w, err)
		return
	}
	var n int
	if err := l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_books b WHERE b.id = ? AND `+cond, append([]any{book}, args...)...).Scan(&n); err != nil {
		l.Error(w, err)
		return
	}
	if n == 0 {
		l.Fail(w, http.StatusNotFound, "no such book")
		return
	}
	if _, err := l.DB().ExecContext(r.Context(), `INSERT OR IGNORE INTO books_shelf_books(shelf_id, book_id) VALUES (?, ?)`, shelf, book); err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (l *library) shelfRemove(w http.ResponseWriter, r *http.Request) {
	shelf := idParam(r, "id")
	if !l.canFill(w, r, shelf) {
		return
	}
	if _, err := l.DB().ExecContext(r.Context(), `DELETE FROM books_shelf_books WHERE shelf_id = ? AND book_id = ?`, shelf, idParam(r, "book")); err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- the library's folders (admins) ----

func (l *library) foldersList(w http.ResponseWriter, r *http.Request) {
	fs, err := l.folders(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, fs)
}

func (l *library) folderAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk string `json:"disk"`
		Path string `json:"path"`
		// For new books, to be put in the library from there.
		Incoming bool `json:"incoming"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	p, ok := l.Folder(w, r, req.Disk, req.Path)
	if !ok {
		return
	}
	var is bool
	err := l.DB().QueryRowContext(r.Context(), `INSERT INTO books_folders(disk, path, incoming) VALUES (?, ?, ?)
		ON CONFLICT(disk, path) DO UPDATE SET incoming = incoming RETURNING incoming`, req.Disk, p, req.Incoming).Scan(&is)
	if err != nil {
		l.Error(w, err)
		return
	}
	if is != req.Incoming {
		l.Fail(w, http.StatusConflict, "that folder is already in use here: new books need a folder of their own, which may be inside the library")
		return
	}
	l.Audit(r, "books_folder_added", req.Disk, p, map[string]any{"incoming": is})
	l.changed()
	l.foldersList(w, r)
}

func (l *library) folderRemove(w http.ResponseWriter, r *http.Request) {
	var disk, p string
	err := l.DB().QueryRowContext(r.Context(), `DELETE FROM books_folders WHERE id = ? RETURNING disk, path`, idParam(r, "id")).Scan(&disk, &p)
	if errors.Is(err, sql.ErrNoRows) {
		l.Fail(w, http.StatusNotFound, "no such folder")
		return
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "books_folder_removed", disk, p, nil)
	l.changed()
	l.foldersList(w, r)
}
