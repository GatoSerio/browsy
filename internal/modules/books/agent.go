package books

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/module"
)

// What AI agents may do here (module.Tool): look, make the person's own
// shelves, and suggest details for books.

const suggestDetails = "details"

func (l *library) tools() []module.Tool {
	bookID := module.Schema{"type": "integer", "description": "A book's id."}
	shelfID := module.Schema{"type": "integer", "description": "A shelf's id."}
	set := module.Schema{}
	for _, f := range fieldOrder {
		set[f] = module.Schema{"type": "string", "description": map[string]string{"authors": "Several are written with ; between them. First name first.",
			"seriesIndex": "The book's number in the series.", "year": "Of the first edition.", "language": "Two letters: pt, en…", "isbn": "10 or 13 digits."}[f]}
	}
	return append([]module.Tool{
		{Name: "overview", Title: "The book library at a glance", Args: module.Object(module.Schema{}), Do: l.tellAll,
			About: "Tells how many books there are, how many lack something, the series and the shelves. Start here."},
		{Name: "find", Title: "Find books", Finds: true, Lately: map[string]module.Schema{"added": {"sort": "added"}}, About: "Lists books and what is known about each, but for descriptions. Everything asked for must fit.", Do: l.tellBooks,
			Args: module.Object(module.Page(module.Schema{
				"text":   module.Text("Words in the title, author, series or ISBN."),
				"author": module.Schema{"type": "integer", "description": "An author's id."},
				"series": module.Text("The name of a series."),
				"shelf":  shelfID,
				"format": module.OneOf("With a file of this kind.", formats...),
				"state":  module.OneOf("What the person did with it.", module.Names(narrowed)...),
				"lacks":  module.OneOf("What isn't known about it.", module.Names(lacks)...),
				"sort":   module.OneOf("In what order.", append(module.Names(orders), "stars")...),
			}))},
		{Name: "book", Title: "All about some books", About: "Tells everything known about up to 20 books, with their descriptions.", Do: l.tellBook,
			Args: module.Object(module.Schema{"ids": module.List(bookID, "Which books.")}, "ids")},
		{Name: "look", Title: "See the first pages of a book", Looks: true, Do: l.agentSees,
			About: "Shows a book's cover and what it begins with, where the title, author, year and ISBN are: pages of a PDF as pictures, four at a time, or the first words of an EPUB.",
			Args:  module.Object(module.Schema{"id": bookID, "page": module.Number("For a PDF: begin at this page.")}, "id")},
		{Name: "authors", Title: "Authors", Finds: true, About: "Lists authors and how many books there are by each.", Do: l.tellAuthors,
			Args: module.Object(module.Page(module.Schema{"text": module.Text("Part of the name.")}))},
		{Name: "make_shelf", Title: "Make a shelf", Writes: true, About: "Makes a new shelf of the person's own, at once. Nobody else sees it.", Do: l.agentMakes,
			Args: module.Object(module.Schema{"name": module.Text("Its name."), "books": module.List(bookID, "Its books.")}, "name", "books")},
		{Name: "change_shelf", Title: "Change a shelf", Writes: true, About: "Renames one of the person's own shelves, puts books on it or takes some off, at once. The books themselves stay in the library.", Do: l.agentChanges,
			Args: module.Object(module.Schema{"id": shelfID, "name": module.Text("A new name."), "add": module.List(bookID, "Books to put on it."), "remove": module.List(bookID, "Books to take off.")}, "id")},
		{Name: "suggest_details", Title: "Suggest details for books", Do: l.suggestBooks,
			About: "Suggests what Browsy should say about books: title, authors, series, year and so on. Nothing changes until the person says yes. The files aren't changed. An empty text takes a detail away.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"books": module.List(module.Object(module.Schema{"id": bookID, "set": module.Object(set), "why": module.Text("Only if this one has a reason of its own.")}, "id", "set"), "At most 500.")}, "title", "why", "books")},
	}, append(l.moreTools(), l.markTools()...)...)
}

func (l *library) suggests() map[string]module.Suggests {
	return map[string]module.Suggests{suggestDetails: {Do: l.takeDetails, Undo: l.undoDetails}, suggestName: {Do: l.takeName, Undo: l.undoName}}
}

// ---- looking ----

// lacks are conditions for books (alias b).
var lacks = map[string]string{
	"author":      `NOT EXISTS (SELECT 1 FROM books_book_authors x WHERE x.book_id = b.id)`,
	"year":        `b.year = 0`,
	"language":    `b.language = ''`,
	"publisher":   `b.publisher = ''`,
	"description": `b.description = ''`,
	"isbn":        `b.isbn = ''`,
}

func (l *library) tellAll(r *http.Request, _ json.RawMessage) (any, error) {
	cond, args, err := l.visible(r)
	if err != nil {
		return nil, err
	}
	count := func(more string) (n int, err error) {
		err = l.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM books_books b WHERE `+cond+more, args...).Scan(&n)
		return n, err
	}
	all, err := count("")
	if err != nil {
		return nil, err
	}
	without := map[string]int{}
	for name, c := range lacks {
		if without[name], err = count(` AND ` + c); err != nil {
			return nil, err
		}
	}
	series, err := l.seriesList(r)
	if err != nil {
		return nil, err
	}
	shelves, err := l.shelfList(r)
	return map[string]any{"books": all, "lacks": without, "series": series[:min(len(series), 500)], "shelves": shelves}, err
}

type toldBook struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	Authors     []string `json:"authors"`
	Series      string   `json:"series,omitempty"`
	SeriesIndex float64  `json:"seriesIndex,omitempty"`
	Year        int      `json:"year,omitempty"`
	Language    string   `json:"language,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	ISBN        string   `json:"isbn,omitempty"`
	Description string   `json:"description,omitempty"`
	Stars       int      `json:"stars,omitempty"`
	Want        bool     `json:"wantToRead,omitempty"`
	Read        bool     `json:"read,omitempty"`
	Percent     int      `json:"percentRead,omitempty"` // of the file read furthest, while it isn't finished
	Files       []string `json:"files"`
}

func (l *library) tellOf(ctx context.Context, b *bookInfo, all bool) (toldBook, error) {
	m, err := metaOf(ctx, l.DB(), b.ID)
	t := toldBook{ID: b.ID, Title: m.Title, Authors: []string{}, Series: m.Series, SeriesIndex: m.SeriesIndex, Year: m.Year, Language: m.Language, Publisher: m.Publisher, ISBN: m.ISBN, Stars: b.Stars, Want: b.Want}
	for _, a := range m.Authors {
		t.Authors = append(t.Authors, a.Name)
	}
	for _, f := range b.Files {
		t.Files = append(t.Files, path.Base(f.Path))
		if p := f.Place; p != nil && p.Finished {
			t.Read = true
		} else if p != nil {
			t.Percent = max(t.Percent, int(p.Progress*100))
		}
	}
	if all {
		t.Description = m.Description
	}
	return t, err
}

func (l *library) tellBooks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text, Series, Format, State, Lacks, Sort string
		Author, Shelf                            *int64
		Limit, Offset                            int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	for what, x := range map[string]struct {
		v  string
		ok bool
	}{"format": {a.Format, slices.Contains(formats, a.Format)}, "state": {a.State, narrowed[a.State] != ""}, "lacks": {a.Lacks, lacks[a.Lacks] != ""}, "sort": {a.Sort, orders[a.Sort] != "" || a.Sort == "stars"}} {
		if x.v != "" && !x.ok {
			return nil, module.Refused("there is no " + what + " " + strconv.Quote(x.v))
		}
	}
	limit := module.HowMany(a.Limit)
	f := filter{text: a.Text, author: -1, shelf: -1, series: a.Series, state: a.State, lacks: a.Lacks, sort: a.Sort, limit: int64(limit) + 1, offset: int64(max(a.Offset, 0))}
	if a.Author != nil {
		f.author = max(*a.Author, 0)
	}
	if a.Shelf != nil {
		f.shelf = max(*a.Shelf, 0)
	}
	if a.Format != "" {
		f.formats = []string{a.Format}
	}
	books, total, err := l.search(r, f)
	if err != nil {
		return nil, err
	}
	out, err := l.tellEach(r, books, false)
	page := module.Told("books", out, limit)
	page["total"] = total
	return page, err
}

func (l *library) tellEach(r *http.Request, books []*bookInfo, all bool) ([]toldBook, error) {
	out := []toldBook{}
	for _, b := range books {
		t, err := l.tellOf(r.Context(), b, all)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func (l *library) tellBook(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ IDs []int64 }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.IDs) == 0 || len(a.IDs) > 20 {
		return nil, module.Refused("ask for 1 to 20 books")
	}
	books, _, err := l.search(r, filter{author: -1, shelf: -1, ids: a.IDs, limit: 20})
	if err != nil {
		return nil, err
	}
	out, err := l.tellEach(r, books, true)
	return map[string]any{"books": out}, err
}

func (l *library) tellAuthors(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text          string
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	all, err := l.authorList(r)
	if err != nil {
		return nil, err
	}
	want := fold(a.Text)
	all = slices.DeleteFunc(all, func(c counted) bool { return !strings.Contains(fold(c.Name), want) })
	return module.Told("authors", all[min(max(a.Offset, 0), len(all)):], module.HowMany(a.Limit)), nil
}

// ---- shelves ----

const mostOnShelf = 2000 // books in one request

func (l *library) agentMakes(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Name  string
		Books []int64
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	name, err := shelfName(a.Name)
	if err != nil {
		return nil, err
	}
	user := l.User(r).ID
	var id int64
	err = l.change(r.Context(), func(tx *sql.Tx) error {
		var n, same int
		if err := tx.QueryRow(`SELECT count(*), coalesce(sum(name = ?), 0) FROM books_shelves WHERE user_id = ?`, name, user).Scan(&n, &same); err != nil {
			return err
		}
		if same > 0 {
			return module.Refused("there is a shelf with that name already")
		}
		if n >= maxShelves {
			return module.Refused("there are too many shelves")
		}
		if err := tx.QueryRow(`INSERT INTO books_shelves(user_id, name) VALUES (?, ?) RETURNING id`, user, name).Scan(&id); err != nil {
			return err
		}
		return l.putOn(tx, r, id, a.Books)
	})
	return map[string]any{"id": id, "name": name, "books": len(a.Books)}, err
}

func shelfName(s string) (string, error) {
	s = line(s)
	if s == "" || utf8.RuneCountInString(s) > 100 {
		return "", module.Refused("a shelf needs a name of up to 100 letters")
	}
	return s, nil
}

// putOn puts books on a shelf: only those the person sees.
func (l *library) putOn(tx *sql.Tx, r *http.Request, shelf int64, books []int64) error {
	if len(books) > mostOnShelf {
		return module.Refused("too many books at once")
	}
	cond, args, err := l.visible(r)
	if err != nil {
		return err
	}
	for _, id := range books {
		var one int
		err := tx.QueryRow(`SELECT 1 FROM books_books b WHERE b.id = ? AND `+cond, append([]any{id}, args...)...).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			return module.Refused("there is no book " + itoa(id))
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO books_shelf_books(shelf_id, book_id) VALUES (?, ?)`, shelf, id); err != nil {
			return err
		}
	}
	return nil
}

func (l *library) agentChanges(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		ID          int64
		Name        string
		Add, Remove []int64
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	user := l.User(r).ID
	var name string
	err := l.change(r.Context(), func(tx *sql.Tx) error {
		// Those everyone sees aren't the person's own, also for an admin.
		err := tx.QueryRow(`SELECT name FROM books_shelves WHERE id = ? AND user_id = ?`, a.ID, user).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return module.Refused("the person has no such shelf of their own")
		}
		if err != nil {
			return err
		}
		if a.Name != "" {
			if name, err = shelfName(a.Name); err != nil {
				return err
			}
			var same int
			if err := tx.QueryRow(`SELECT count(*) FROM books_shelves WHERE user_id = ? AND name = ? AND id != ?`, user, name, a.ID).Scan(&same); err != nil {
				return err
			}
			if same > 0 {
				return module.Refused("there is a shelf with that name already")
			}
			if _, err := tx.Exec(`UPDATE books_shelves SET name = ? WHERE id = ?`, name, a.ID); err != nil {
				return err
			}
		}
		ids, _ := json.Marshal(append([]int64{}, a.Remove...))
		if _, err := tx.Exec(`DELETE FROM books_shelf_books WHERE shelf_id = ? AND book_id IN (SELECT value FROM json_each(?))`, a.ID, string(ids)); err != nil {
			return err
		}
		return l.putOn(tx, r, a.ID, a.Add)
	})
	return map[string]any{"id": a.ID, "name": name}, err
}

// ---- suggesting details ----

var fieldOrder = []string{"title", "authors", "series", "seriesIndex", "year", "language", "publisher", "isbn", "description"}

const between = "; " // authors, in one text

// texts is what a book says, each detail as text.
func (m Meta) texts() map[string]string {
	names := []string{}
	for _, a := range m.Authors {
		names = append(names, a.Name)
	}
	out := map[string]string{"title": m.Title, "authors": strings.Join(names, between), "series": m.Series, "language": m.Language, "publisher": m.Publisher, "isbn": m.ISBN, "description": m.Description}
	if m.SeriesIndex != 0 {
		out["seriesIndex"] = strconv.FormatFloat(m.SeriesIndex, 'f', -1, 64)
	}
	if m.Year != 0 {
		out["year"] = strconv.Itoa(m.Year)
	}
	return out
}

// say changes one detail. An error if it can't be so.
func (m *Meta) say(field, v string) error {
	v = strings.TrimSpace(v)
	var err error
	switch field {
	case "title":
		if m.Title = v; line(v) == "" {
			return module.Refused("a book needs a title")
		}
	case "authors":
		m.Authors = nil
		for _, n := range strings.Split(v, ";") {
			m.Authors = append(m.Authors, Author{Name: n})
		}
	case "series":
		m.Series = v
	case "seriesIndex":
		m.SeriesIndex = 0
		if v != "" {
			if m.SeriesIndex, err = strconv.ParseFloat(strings.Replace(v, ",", ".", 1), 64); err != nil || !(m.SeriesIndex > 0 && m.SeriesIndex < 1e6) {
				return module.Refused("that number in the series isn't right")
			}
		}
	case "year":
		m.Year = 0
		if v != "" {
			if m.Year, err = strconv.Atoi(v); err != nil || m.Year < 1000 || m.Year > 2200 {
				return module.Refused("that year isn't right")
			}
		}
	case "language":
		m.Language = v
	case "publisher":
		m.Publisher = v
	case "isbn":
		if m.ISBN = isbn13(v); m.ISBN == "" && v != "" {
			return module.Refused("that ISBN isn't right: check its digits")
		}
	case "description":
		m.Description = v
	default:
		return module.Refused("there is no detail called " + strconv.Quote(field))
	}
	return nil
}

type asker interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
}

// metaOf is what a book says now, whoever asks.
func metaOf(ctx context.Context, q asker, id int64) (m Meta, err error) {
	if err = q.QueryRowContext(ctx, `SELECT title, series, series_index, year, language, publisher, description, isbn FROM books_books WHERE id = ?`, id).
		Scan(&m.Title, &m.Series, &m.SeriesIndex, &m.Year, &m.Language, &m.Publisher, &m.Description, &m.ISBN); err != nil {
		return m, err
	}
	rows, err := q.QueryContext(ctx, `SELECT a.name FROM books_book_authors x JOIN books_authors a ON a.id = x.author_id WHERE x.book_id = ? ORDER BY x.pos`, id)
	if err != nil {
		return m, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Author
		if err := rows.Scan(&a.Name); err != nil {
			return m, err
		}
		m.Authors = append(m.Authors, a)
	}
	return m, rows.Err()
}

func (l *library) suggestBooks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Books      []struct {
			ID  int64          `json:"id"`
			Set map[string]any `json:"set"`
			Why string         `json:"why"`
		} `json:"books"`
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Books) == 0 {
		return nil, module.Refused("say which books")
	}
	not, items := []module.NotSuggested{}, []module.Suggested{}
	seen := map[int64]bool{}
	for _, b := range a.Books {
		if seen[b.ID] {
			continue
		}
		seen[b.ID] = true
		it, why, err := l.suggestOne(r, b.ID, b.Set)
		if err != nil {
			return nil, err
		}
		if why != "" {
			not = append(not, module.NotSuggested{Key: itoa(b.ID), Why: why})
			continue
		}
		it.Why = b.Why
		items = append(items, it)
	}
	return l.hand(r, suggestDetails, a.Title, a.Why, items, not)
}

// suggestOne is what one book would say instead, or why not.
func (l *library) suggestOne(r *http.Request, id int64, set map[string]any) (it module.Suggested, not string, err error) {
	b, err := l.load(r, id)
	if errors.Is(err, sql.ErrNoRows) {
		return it, "there is no such book", nil
	}
	if err != nil {
		return it, "", err
	}
	if ok, err := l.canEdit(r, id); err != nil || !ok {
		return it, "the person can't change this book", err
	}
	was, err := metaOf(r.Context(), l.DB(), id)
	if err != nil {
		return it, "", err
	}
	m := was
	for f, v := range set {
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case float64: // a year, not in quotation marks
			s = strconv.FormatFloat(x, 'f', -1, 64)
		case nil:
			continue
		default:
			return it, f + ": write it as text", nil
		}
		if err := m.say(f, s); err != nil {
			return it, err.Error(), nil
		}
	}
	m.tidy()
	before, after := was.texts(), m.texts()
	for _, f := range fieldOrder {
		if before[f] != after[f] {
			it.Changes = append(it.Changes, module.Change{Field: f, From: before[f], To: after[f]})
		}
	}
	if len(it.Changes) == 0 {
		return it, "it says that already", nil
	}
	it.Key, it.Name, it.By = itoa(id), was.Title, strings.ReplaceAll(before["authors"], between, ", ")
	it.Disk, it.Path = b.Files[0].Disk, b.Files[0].Path
	return it, "", nil
}

const wasEdited = "edited" // by someone, before the suggestion was taken

func (l *library) takeDetails(r *http.Request, s module.Suggested) (string, error) {
	was, err := l.keepDetails(r, s)
	return was, l.noted(r, s, err)
}

func (l *library) undoDetails(r *http.Request, s module.Suggested, was string) error {
	return l.noted(r, s, l.unkeepDetails(r, s, was))
}

// noted puts a change in the log, if it was made.
func (l *library) noted(r *http.Request, s module.Suggested, err error) error {
	if err == nil {
		l.Audit(r, "book_details_changed", s.Disk, s.Path, map[string]any{"title": s.Name})
	}
	return err
}

func (l *library) keepDetails(r *http.Request, s module.Suggested) (was string, err error) {
	err = l.answer(r, s, false, func(tx *sql.Tx, id int64, m Meta) error {
		var edited bool
		if err := tx.QueryRow(`SELECT edited FROM books_books WHERE id = ?`, id).Scan(&edited); err != nil {
			return err
		}
		if edited {
			was = wasEdited
		}
		return save(tx, id, m, true)
	})
	return was, err
}

func (l *library) unkeepDetails(r *http.Request, s module.Suggested, was string) error {
	return l.answer(r, s, true, func(tx *sql.Tx, id int64, m Meta) error {
		if was != wasEdited {
			// Back to the files, if that is all it says.
			if _, err := tx.Exec(`UPDATE books_books SET edited = 0 WHERE id = ?`, id); err != nil {
				return err
			}
			if err := rebuild(tx, id); err != nil {
				return err
			}
			now, err := metaOf(r.Context(), tx, id)
			if err != nil {
				return err
			}
			if sameTexts(now, m) {
				return nil
			}
		}
		return save(tx, id, m, true)
	})
}

func sameTexts(a, b Meta) bool {
	x, y := a.texts(), b.texts()
	return !slices.ContainsFunc(fieldOrder, func(f string) bool { return x[f] != y[f] })
}

// answer gives keep what a book is to say: the suggestion taken, or undone.
func (l *library) answer(r *http.Request, s module.Suggested, undo bool, keep func(tx *sql.Tx, id int64, m Meta) error) error {
	id, _ := strconv.ParseInt(s.Key, 10, 64)
	if _, err := l.load(r, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = module.Refused("no such book")
		}
		return err
	}
	if ok, err := l.canEdit(r, id); err != nil || !ok {
		if err == nil {
			err = module.Refused("only people who can change the book's files can change its details")
		}
		return err
	}
	// Whole, also if the work is stopped meanwhile.
	ctx := context.WithoutCancel(r.Context())
	return l.change(ctx, func(tx *sql.Tx) error {
		m, err := metaOf(ctx, tx, id)
		if err != nil {
			return err
		}
		now := m.texts()
		for _, ch := range s.Changes {
			is, to := ch.From, ch.To
			if undo {
				is, to = to, is
			}
			if now[ch.Field] != is {
				return module.Refused("it was changed meanwhile, and says something else now")
			}
			if err := m.say(ch.Field, to); err != nil {
				return err
			}
		}
		m.tidy()
		if _, err := tx.Exec(`UPDATE books_books SET looked_up = 0 WHERE id = ?`, id); err != nil {
			return err
		}
		return keep(tx, id, m)
	})
}
