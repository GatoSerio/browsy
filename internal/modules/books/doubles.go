package books

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/GatoSerio/browsy/internal/module"
)

// The same book more than once: identical files, other copies or editions
// of it, and an e-book and audiobook that weren't recognised as one book.
// Someone chooses what stays; the rest goes to the trash, never further.

const (
	whyIdentical = "identical" // the same file
	whyISBN      = "isbn"
	whyTitle     = "title"   // and author
	whySimilar   = "similar" // one has a longer title
)

var whys = []string{whyIdentical, whyISBN, whyTitle, whySimilar}

type double struct {
	ID          int64    `json:"id"` // of the file
	Book        int64    `json:"book"`
	Title       string   `json:"title"`
	Authors     []string `json:"authors"`
	Series      string   `json:"series,omitempty"`
	SeriesIndex float64  `json:"seriesIndex,omitempty"`
	Year        int      `json:"year,omitempty"`
	Language    string   `json:"language,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	ISBN        string   `json:"isbn,omitempty"`
	Edited      bool     `json:"edited,omitempty"`
	Cover       int64    `json:"cover,omitempty"`
	Disk        string   `json:"disk"`
	Path        string   `json:"path"`
	Format      string   `json:"format"`
	Size        int64    `json:"size"`
	MTime       int64    `json:"mtime"`
	Narrator    string   `json:"narrator,omitempty"`
	Duration    float64  `json:"duration,omitempty"`
	Incoming    bool     `json:"incoming,omitempty"`
	// Same is a number that identical files share; 0 = no other is identical.
	Same int `json:"same,omitempty"`
	// Audience is a number that files the same people can open share.
	Audience int  `json:"audience"`
	Locked   bool `json:"locked,omitempty"` // can't be changed

	fileLook

	meta  Meta
	print string
	extra extra
}

func (d *double) home() string { return homeOf(d.Path, d.extra.folder()) }

type doubles struct {
	Why   string    `json:"why"`
	Files []*double `json:"files"`
	// Join: no two files have the same format, so they can be one book.
	Join bool `json:"join,omitempty"`
}

var noteInTitle = regexp.MustCompile(`\s*[(\[]([^()\[\]\d]*)[)\]]`)

// bareTitle leaves out notes such as "(Unabridged)"; "(Part 2)" stays.
func bareTitle(s string) string {
	if t := noteInTitle.ReplaceAllString(s, ""); key(t) != "" {
		return t
	}
	return s
}

// sameTitle: one may have a subtitle that the other doesn't.
func sameTitle(a, b string) bool {
	a, b = bareTitle(a), bareTitle(b)
	return key(a) == key(b) || key(a) == key2(b) || key2(a) == key(b)
}

// couldBe: nothing they say makes them different books.
func couldBe(a, b *double) bool {
	la, lb := primary(a.Language), primary(b.Language)
	return (la == "" || lb == "" || la == lb) && (a.SeriesIndex == 0 || b.SeriesIndex == 0 || a.SeriesIndex == b.SeriesIndex)
}

func (l *library) doubleFiles(ctx context.Context) ([]*double, error) {
	files, err := l.tidyFiles(ctx)
	if err != nil {
		return nil, err
	}
	type extra struct {
		print, format string
		narrator      string
		duration      float64
		edited        bool
		cover         int64
	}
	more := map[int64]extra{}
	rows, err := l.DB().QueryContext(ctx, `SELECT f.id, f.print, f.format, f.meta, b.edited, COALESCE((SELECT c.set_at FROM books_covers c WHERE c.book_id = b.id), 0)
		FROM books_files f JOIN books_books b ON b.id = f.book_id WHERE f.missing_since IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var x extra
		var mj string
		var m Meta
		if err := rows.Scan(&id, &x.print, &x.format, &mj, &x.edited, &x.cover); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(mj), &m)
		x.narrator, x.duration = m.Narrator, m.Duration
		more[id] = x
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	all, err := l.folders(ctx)
	if err != nil {
		return nil, err
	}
	var out []*double
	for _, f := range files {
		x, ok := more[f.id]
		if !ok {
			continue
		}
		home, _ := folderOf(all, f.disk, f.path)
		m := f.meta
		d := &double{ID: f.id, Book: f.book, Title: m.Title, Authors: []string{}, Series: m.Series, SeriesIndex: m.SeriesIndex, Year: m.Year,
			Language: m.Language, Publisher: m.Publisher, ISBN: m.ISBN, Edited: x.edited, Cover: x.cover, Disk: f.disk, Path: f.path, Format: x.format,
			Size: f.size, MTime: f.mtime, Narrator: x.narrator, Duration: x.duration, Incoming: home.Incoming, meta: m, print: x.print, extra: f.extra, fileLook: f.extra.look(f.path, x.format)}
		for _, a := range m.Authors {
			d.Authors = append(d.Authors, a.Name)
		}
		out = append(out, d)
	}
	return out, nil
}

// doubles finds the books that are there more than once.
func (l *library) doubles(ctx context.Context) ([]*doubles, error) {
	files, err := l.doubleFiles(ctx)
	if err != nil {
		return nil, err
	}
	distinct := map[[2]int64]bool{}
	rows, err := l.DB().QueryContext(ctx, `SELECT a, b FROM books_distinct`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p [2]int64
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, err
		}
		distinct[p] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Books that belong together point, in steps, to the same one.
	up := map[int64]int64{}
	var root func(int64) int64
	root = func(b int64) int64 {
		if p, ok := up[b]; ok && p != b {
			up[b] = root(p)
			return up[b]
		}
		return b
	}
	type link struct {
		a, b int64
		why  string
	}
	var links []link
	compare := func(why string, in map[string][]*double, same func(a, b *double) bool) {
		for k, ds := range in {
			if k == "" {
				continue
			}
			for i, a := range ds {
				for _, b := range ds[i+1:] {
					if a.Book == b.Book || distinct[[2]int64{min(a.Book, b.Book), max(a.Book, b.Book)}] || !same(a, b) {
						continue
					}
					links = append(links, link{a.Book, b.Book, why})
					up[root(a.Book)] = root(b.Book)
				}
			}
		}
	}
	prints, isbns, titles := map[string][]*double{}, map[string][]*double{}, map[string][]*double{}
	once := map[int64]bool{}
	for _, d := range files {
		prints[d.Format+d.print] = append(prints[d.Format+d.print], d)
		if once[d.Book] { // what follows is of the book, not the file
			continue
		}
		once[d.Book] = true
		if d.ISBN != "" {
			isbns[d.ISBN] = append(isbns[d.ISBN], d)
		}
		if len(d.Authors) > 0 {
			k := key2(bareTitle(d.Title)) + "|" + key(d.Authors[0])
			titles[k] = append(titles[k], d)
		}
	}
	// Two of one format in a book: one came back from the trash.
	inBook := map[[2]string]*double{}
	for _, d := range files {
		k := [2]string{strconv.FormatInt(d.Book, 10), d.Format}
		if inBook[k] != nil {
			links = append(links, link{d.Book, d.Book, whyTitle})
		}
		inBook[k] = d
	}
	compare(whyIdentical, prints, func(a, b *double) bool { return true })
	compare(whyISBN, isbns, couldBe)
	compare(whyTitle, titles, func(a, b *double) bool { return couldBe(a, b) && key(a.Title) == key(b.Title) })
	compare(whySimilar, titles, func(a, b *double) bool { return couldBe(a, b) && sameTitle(a.Title, b.Title) })

	by := map[int64]*doubles{}
	for _, x := range links {
		g := by[root(x.a)]
		if g == nil {
			g = &doubles{Why: x.why}
			by[root(x.a)] = g
		}
	}
	for _, d := range files {
		if g := by[root(d.Book)]; g != nil {
			g.Files = append(g.Files, d)
		}
	}
	out := []*doubles{}
	for id, g := range by {
		count, twins := map[string]int{}, map[string]int{}
		for _, d := range g.Files {
			count[d.Format]++
			twins[d.Format+d.print]++
		}
		g.Join = true
		allTwins, n, numbers := true, 0, map[string]int{}
		for _, d := range g.Files {
			k := d.Format + d.print
			g.Join = g.Join && count[d.Format] == 1
			if twins[k] > 1 {
				if numbers[k] == 0 {
					n++
					numbers[k] = n
				}
				d.Same = numbers[k]
			} else if count[d.Format] > 1 {
				allTwins = false
			}
		}
		// The weakest reason that holds them together, unless all are identical.
		if !allTwins || n == 0 {
			g.Why = ""
			for _, x := range links {
				if root(x.a) == id && x.why != whyIdentical && (g.Why == "" || slices.Index(whys, x.why) < slices.Index(whys, g.Why)) {
					g.Why = x.why
				}
			}
			g.Why = cmp.Or(g.Why, whyTitle)
		} else {
			g.Why = whyIdentical
		}
		// The one to keep of identical ones comes first.
		slices.SortStableFunc(g.Files, func(a, b *double) int {
			first := func(x, y bool) int {
				if x == y {
					return 0
				} else if x {
					return -1
				}
				return 1
			}
			return cmp.Or(cmp.Compare(slices.Index(formats, a.Format), slices.Index(formats, b.Format)), cmp.Compare(a.Same, b.Same),
				first(!a.Incoming, !b.Incoming), first(a.Edited, b.Edited),
				first(!module.CopyNamed(a.Path), !module.CopyNamed(b.Path)), cmp.Compare(a.Book, b.Book), cmp.Compare(a.ID, b.ID))
		})
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b *doubles) int {
		return cmp.Or(slices.Index(whys, a.Why)-slices.Index(whys, b.Why), strings.Compare(sortTitle(a.Files[0].Title, a.Files[0].Language), sortTitle(b.Files[0].Title, b.Files[0].Language)),
			cmp.Compare(a.Files[0].ID, b.Files[0].ID))
	})
	return out, nil
}

const doublesShown = 100

func (l *library) doublesList(w http.ResponseWriter, r *http.Request) {
	all, err := l.doubles(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	shown := all[:min(len(all), doublesShown)]
	numbers := map[string]int{}
	for _, g := range shown {
		for _, d := range g.Files {
			a, err := l.Audience(r.Context(), d.Disk, d.home())
			if err != nil {
				l.Error(w, err)
				return
			}
			if _, ok := numbers[a]; !ok {
				numbers[a] = len(numbers)
			}
			d.Audience = numbers[a]
			d.Locked = !l.CanWrite(r, d.Disk, d.Path) || !l.CanWrite(r, d.Disk, d.home())
		}
	}
	l.JSON(w, http.StatusOK, map[string]any{"groups": shown, "total": len(all)})
}

var errSame = errors.New("same file")

// doublesTrash keeps some files of a group and sends others to the trash.
// What people had in a book that goes, they have in the one that stays.
func (l *library) doublesTrash(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Keep  []int64 `json:"keep"`
		Trash []int64 `json:"trash"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ctx := r.Context()
	all, err := l.doubles(ctx)
	if err != nil {
		l.Error(w, err)
		return
	}
	stale := func() { l.Fail(w, http.StatusConflict, "these changed since the list was made: look at them again") }
	if len(req.Trash) == 0 || len(req.Keep) == 0 {
		l.Fail(w, http.StatusBadRequest, "choose what stays and what goes")
		return
	}
	var group *doubles
	for _, g := range all {
		if slices.ContainsFunc(g.Files, func(d *double) bool { return d.ID == req.Trash[0] }) {
			group = g
		}
	}
	if group == nil {
		stale()
		return
	}
	pick := func(ids []int64) (out []*double, ok bool) {
		for _, id := range ids {
			i := slices.IndexFunc(group.Files, func(d *double) bool { return d.ID == id })
			if i < 0 {
				return nil, false
			}
			out = append(out, group.Files[i])
		}
		return out, true
	}
	keep, ok1 := pick(req.Keep)
	gone, ok2 := pick(req.Trash)
	if !ok1 || !ok2 {
		stale()
		return
	}
	// Each that goes has one that stays, of its format, and really there.
	stays := map[int64]*double{}
	for _, d := range gone {
		if slices.Contains(req.Keep, d.ID) {
			l.Fail(w, http.StatusBadRequest, "a file can't both stay and go")
			return
		}
		for _, k := range keep {
			if k.Format == d.Format && (stays[d.ID] == nil || k.print == d.print) {
				stays[d.ID] = k
			}
		}
		k := stays[d.ID]
		if k == nil {
			l.Fail(w, http.StatusBadRequest, "one file of each format has to stay")
			return
		}
		switch err := l.really(ctx, k, d); {
		case errors.Is(err, errSame):
			l.Fail(w, http.StatusConflict, "these two are one file, seen in two places: taking one away could take both")
			return
		case errors.Is(err, errGrowing):
			stale()
			return
		case err != nil:
			slog.Warn("books: duplicates", "err", err)
			l.Fail(w, http.StatusConflict, "one of them can't be read now, so nothing was changed")
			return
		}
	}
	folders, err := l.folders(ctx)
	if err != nil {
		l.Error(w, err)
		return
	}
	for _, d := range gone {
		if err := l.trashBook(r, d); err != nil {
			slog.Warn("books: duplicates", "disk", d.Disk, "path", d.Path, "err", err)
			l.changed()
			l.Fail(w, http.StatusConflict, "“"+d.Path+"” couldn't be moved to the trash")
			return
		}
		k := stays[d.ID]
		l.Audit(r, "book_duplicate_trashed", d.Disk, d.Path, map[string]string{"keptDisk": k.Disk, "kept": k.Path})
		if !l.write(w, r, func(tx *sql.Tx) error { return handOver(tx, d, k) }) {
			return
		}
		l.trashAlong(r, d, folders)
	}
	l.changed()
	w.WriteHeader(http.StatusNoContent)
}

// really checks two files before one goes: both are there, are as they were
// when listed, aren't one file, and are identical if that is what was said.
func (l *library) really(ctx context.Context, keep, gone *double) error {
	if a, b := keep.tracks(), gone.tracks(); len(a) > 1 || len(b) > 1 {
		same := keep.print == gone.print
		if same && len(a) != len(b) {
			return errors.New("they only look identical")
		}
		// Each track with the one in its place, or with any to see that it
		// is there and isn't the same file.
		for i := range max(len(a), len(b)) {
			x, y := *a[i%len(a)], *b[i%len(b)]
			if !same {
				x.print, y.print = "a", "b"
			}
			if err := l.reallyOne(ctx, &x, &y); err != nil {
				return err
			}
		}
		return nil
	}
	return l.reallyOne(ctx, keep, gone)
}

// tracks are the files of a book: itself, or those in its folder.
func (d *double) tracks() []*double {
	if !d.extra.folder() {
		return []*double{d}
	}
	var out []*double
	for _, t := range d.extra.Tracks {
		out = append(out, &double{Disk: d.Disk, Path: path.Join(d.Path, t.Path), Size: t.Size, MTime: t.MTime})
	}
	return out
}

// trashBook sends a file to the trash, or each track of a folder.
func (l *library) trashBook(r *http.Request, d *double) error {
	for _, t := range d.tracks() {
		if err := l.Trash(r, t.Disk, t.Path); err != nil {
			return err
		}
	}
	return nil
}

func (l *library) reallyOne(ctx context.Context, keep, gone *double) error {
	var fs [2]*os.File
	var st [2]os.FileInfo
	for i, d := range []*double{keep, gone} {
		f, err := l.Open(d.Disk, d.Path)
		if err != nil {
			return err
		}
		defer f.Close()
		if st[i], err = f.Stat(); err != nil {
			return err
		}
		if st[i].Size() != d.Size || st[i].ModTime().Unix() != d.MTime {
			return errGrowing
		}
		fs[i] = f
	}
	if os.SameFile(st[0], st[1]) {
		return errSame
	}
	if keep.print != gone.print {
		return nil
	}
	const step = 1 << 20
	a, b := make([]byte, step), make([]byte, step)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err1 := io.ReadFull(fs[0], a)
		m, err2 := io.ReadFull(fs[1], b)
		if n != m || !bytes.Equal(a[:n], b[:m]) {
			return errors.New("they only look identical")
		}
		if err1 != nil || err2 != nil {
			if (err1 == io.EOF || err1 == io.ErrUnexpectedEOF) && (err2 == io.EOF || err2 == io.ErrUnexpectedEOF) {
				return nil
			}
			return cmp.Or(err1, err2)
		}
	}
}

// handOver gives the file that stays, and its book, what people had in the
// one that went to the trash.
func handOver(tx *sql.Tx, gone, keep *double) error {
	if _, err := tx.Exec(`UPDATE books_files SET missing_since = unixepoch() WHERE id = ?`, gone.ID); err != nil {
		return err
	}
	q := `INSERT INTO books_places(user_id, file_id, at, frac, progress, finished, updated_at)
		SELECT user_id, ?, at, frac, progress, finished, updated_at FROM books_places WHERE file_id = ?
		ON CONFLICT(user_id, file_id) DO UPDATE SET at = excluded.at, frac = excluded.frac, progress = excluded.progress,
			finished = excluded.finished, updated_at = excluded.updated_at WHERE excluded.updated_at > updated_at`
	if gone.print != keep.print {
		// Another edition has its chapters elsewhere: only that it was finished.
		q = `INSERT INTO books_places(user_id, file_id, at, frac, progress, finished, updated_at)
			SELECT user_id, ?, 0, 0, 1, 1, updated_at FROM books_places WHERE file_id = ? AND finished = 1 ON CONFLICT DO NOTHING`
	}
	if _, err := tx.Exec(q, keep.ID, gone.ID); err != nil {
		return err
	}
	if gone.print == keep.print {
		if _, err := tx.Exec(`UPDATE books_bookmarks SET file_id = ? WHERE file_id = ?`, keep.ID, gone.ID); err != nil {
			return err
		}
	}
	if gone.Book == keep.Book {
		return nil
	}
	if gone.print == keep.print && gone.Edited && !keep.Edited {
		if err := save(tx, keep.Book, gone.meta, true); err != nil {
			return err
		}
		if err := setText(tx, gone.Book, keep.Book); err != nil {
			return err
		}
	}
	return joinBooks(tx, gone.Book, keep.Book)
}

// setText copies the description, which isn't kept with the rest here.
func setText(tx *sql.Tx, from, to int64) error {
	_, err := tx.Exec(`UPDATE books_books SET description = (SELECT description FROM books_books WHERE id = ?) WHERE id = ?`, from, to)
	return err
}

// joinBooks moves a book's shelves, chosen cover and files to another book:
// the files whose format that one hasn't got.
func joinBooks(tx *sql.Tx, from, to int64) error {
	for _, q := range []string{
		`INSERT OR IGNORE INTO books_shelf_books(shelf_id, book_id, added_at) SELECT shelf_id, ?2, added_at FROM books_shelf_books WHERE book_id = ?1`,
		`INSERT INTO books_mine(user_id, book_id, stars, want) SELECT user_id, ?2, stars, want FROM books_mine WHERE book_id = ?1
			ON CONFLICT(user_id, book_id) DO UPDATE SET stars = CASE stars WHEN 0 THEN excluded.stars ELSE stars END, want = max(want, excluded.want)`,
		`UPDATE books_finished SET book_id = ?2 WHERE book_id = ?1`,
		`INSERT OR IGNORE INTO books_covers(book_id, jpeg, set_at) SELECT ?2, jpeg, set_at FROM books_covers WHERE book_id = ?1`,
		`UPDATE books_files SET book_id = ?2 WHERE book_id = ?1 AND missing_since IS NULL
			AND format NOT IN (SELECT format FROM books_files WHERE book_id = ?2 AND missing_since IS NULL)`,
	} {
		if _, err := tx.Exec(q, from, to); err != nil {
			return err
		}
	}
	if err := rebuild(tx, to); err != nil {
		return err
	}
	return rebuild(tx, from)
}

// trashAlong sends a book's picture and details after it, when no other
// book uses them.
func (l *library) trashAlong(r *http.Request, d *double, folders []folder) {
	home, ok := folderOf(folders, d.Disk, d.Path)
	if !ok {
		return
	}
	folder := d.extra.folder()
	dir := d.home()
	found, err := l.Files(r.Context(), d.Disk, dir, slices.Concat(exts, []string{".mobi", ".azw", ".azw3", ".fb2"}, pictureExts))
	if err != nil {
		return
	}
	var others, named bool
	var along []module.File
	for _, f := range found {
		if dirOf(f.Path) != dir || f.Path == d.Path || slices.ContainsFunc(d.extra.Tracks, func(t track) bool { return f.Path == path.Join(d.Path, t.Path) }) {
			continue
		}
		if e := "." + formatOf(f.Path); e != ".opf" && !slices.Contains(pictureExts, e) {
			others = true
			named = named || stemOf(f.Path) == strings.TrimSuffix(opfOf(d.Path, folder), ".opf")
			continue
		}
		along = append(along, f)
	}
	for _, f := range along {
		name := strings.ToLower(f.Path[strings.LastIndex(f.Path, "/")+1:])
		if stemOf(f.Path) == strings.TrimSuffix(opfOf(d.Path, folder), ".opf") && !named || !others && dir != home.Path && (name == sidecarName || slices.Contains(folderPictures, name)) {
			if err := l.Trash(r, f.Disk, f.Path); err != nil {
				slog.Warn("books: duplicates", "disk", f.Disk, "path", f.Path, "err", err)
			}
		}
	}
	if dir != home.Path {
		for _, t := range d.extra.Tracks {
			if disc := dirOf(path.Join(d.Path, t.Path)); disc != dir {
				l.RemoveEmpty(r, d.Disk, disc, home.Path)
			}
		}
		l.RemoveEmpty(r, d.Disk, dir, home.Path)
	}
}

var pictureExts = []string{".jpg", ".jpeg", ".png", ".webp"}

// groupOf reads the books in a request, which must be in one group.
func (l *library) groupOf(w http.ResponseWriter, r *http.Request) (*doubles, []int64, bool) {
	var req struct {
		Books []int64 `json:"books"`
	}
	if !l.Read(w, r, &req) {
		return nil, nil, false
	}
	all, err := l.doubles(r.Context())
	if err != nil {
		l.Error(w, err)
		return nil, nil, false
	}
	for _, g := range all {
		var in []int64
		for _, d := range g.Files {
			if !slices.Contains(in, d.Book) {
				in = append(in, d.Book)
			}
		}
		slices.Sort(in)
		slices.Sort(req.Books)
		if slices.Equal(in, req.Books) {
			return g, in, true
		}
	}
	l.Fail(w, http.StatusConflict, "these changed since the list was made: look at them again")
	return nil, nil, false
}

// doublesJoin makes one book of an e-book and its audiobook.
func (l *library) doublesJoin(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	g, _, ok := l.groupOf(w, r)
	if !ok {
		return
	}
	if !g.Join {
		l.Fail(w, http.StatusBadRequest, "one book can't have two files of the same format")
		return
	}
	to := g.Files[0]
	for _, d := range g.Files {
		if d.Edited && !to.Edited {
			to = d
		}
	}
	if !l.write(w, r, func(tx *sql.Tx) error {
		for _, d := range g.Files {
			if d.Book != to.Book {
				if err := joinBooks(tx, d.Book, to.Book); err != nil {
					return err
				}
			}
		}
		return nil
	}) {
		return
	}
	l.Audit(r, "books_joined", to.Disk, to.Path, map[string]string{"title": to.Title})
	l.changed()
	w.WriteHeader(http.StatusNoContent)
}

// doublesDistinct remembers that these aren't the same book.
func (l *library) doublesDistinct(w http.ResponseWriter, r *http.Request) {
	_, ids, ok := l.groupOf(w, r)
	if !ok {
		return
	}
	if l.write(w, r, func(tx *sql.Tx) error {
		for i, a := range ids {
			for _, b := range ids[i+1:] {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO books_distinct(a, b) VALUES (?, ?)`, a, b); err != nil {
					return err
				}
			}
		}
		return nil
	}) {
		w.WriteHeader(http.StatusNoContent)
	}
}
