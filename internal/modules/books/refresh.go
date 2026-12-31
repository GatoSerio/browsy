package books

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module/works"
)

// Looking many books up, one after the other. What is surely the same book is
// kept until an admin chooses what to take, and until then nothing changes.

const (
	lookAgain  = 30 * 24 * time.Hour // for what had nothing new
	foundShown = 100
)

// LookPace is the least time between two books: the catalogues are free, and
// shared by many. Tests shorten it.
var LookPace = time.Second

// lacking are the books that lack a detail, or all, by title.
func (l *library) lacking(ctx context.Context, every bool) ([]int64, error) {
	files, err := l.tidyFiles(ctx)
	if err != nil {
		return nil, err
	}
	silent := map[int64]bool{}
	rows, err := l.DB().QueryContext(ctx, `SELECT id FROM books_books WHERE description = ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		silent[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	read := map[int64]bool{} // books with a file to read: an audiobook has no ISBN
	for _, f := range files {
		read[f.book] = read[f.book] || !isAudio(f.format)
	}
	titles := map[int64]string{}
	out := []int64{}
	for _, f := range files {
		if _, seen := titles[f.book]; seen {
			continue
		}
		m := f.meta
		titles[f.book] = sortTitle(m.Title, "")
		if every || silent[f.book] || len(m.Authors) == 0 || m.Year == 0 || m.Publisher == "" || m.Language == "" || m.ISBN == "" && read[f.book] {
			out = append(out, f.book)
		}
	}
	slices.SortStableFunc(out, func(a, b int64) int { return strings.Compare(titles[a], titles[b]) })
	return out, nil
}

// toLook are the books to look up now. What was found and waits isn't asked
// again. rested are those left out because they were looked up lately; with
// again they aren't.
func (l *library) toLook(r *http.Request, every, again bool) (out []int64, rested int, err error) {
	all, err := l.lacking(r.Context(), every)
	if err != nil {
		return nil, 0, err
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT book_id, found != '[]' FROM books_looked WHERE user_id = ? AND (found != '[]' OR looked_at > ?)`,
		l.User(r).ID, time.Now().Add(-lookAgain).Unix())
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	lately := map[int64]bool{} // → waits
	for rows.Next() {
		var id int64
		var waits bool
		if err := rows.Scan(&id, &waits); err != nil {
			return nil, 0, err
		}
		lately[id] = waits
	}
	for _, id := range all {
		waits, was := lately[id]
		if was && !waits {
			rested++
		}
		if !was || again && !waits {
			out = append(out, id)
		}
	}
	return out, rested, rows.Err()
}

var errOff = works.Say("every place to look is turned off, under Library folders")

// lookAll looks up all that lacks something.
func (l *library) lookAll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Every bool `json:"every"` // also those that lack nothing
		Again bool `json:"again"` // also those looked up lately
	}
	if !l.Read(w, r, &req) {
		return
	}
	from, err := l.lookIn(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	if len(from) == 0 {
		l.Fail(w, http.StatusConflict, string(errOff))
		return
	}
	todo, _, err := l.toLook(r, req.Every, req.Again)
	if err != nil {
		l.Error(w, err)
		return
	}
	steps, rest := []works.Step{}, &works.Rests{}
	for _, id := range todo {
		steps = append(steps, works.Step{Key: itoa(id), Do: func(r *http.Request) error { return l.lookOne(r, id, rest) }})
	}
	l.queue(w, r, workLook, steps)
}

type suggestion struct {
	change
	SeriesIndex float64 `json:"seriesIndex,omitempty"`
	Source      string  `json:"source"`
	// Missing: the book has nothing there. Else it says something different.
	Missing bool `json:"missing"`
}

func (b *bookDetail) metaOf() Meta {
	m := Meta{Title: b.Title, Series: b.Series, SeriesIndex: b.SeriesIndex, Year: b.Year, Language: b.Language, Publisher: b.Publisher, Description: b.Description, ISBN: b.ISBN}
	for _, a := range b.Authors {
		m.Authors = append(m.Authors, Author{Name: a.Name})
	}
	return m
}

// surely are the results that are this book: its ISBN, or its title and an
// author, in its language.
func surely(b Meta, all []found) (out []found) {
	for _, f := range all {
		if b.Language != "" && f.Language != "" && primary(b.Language) != primary(f.Language) {
			continue
		}
		author := slices.ContainsFunc(f.Authors, func(a string) bool {
			return slices.ContainsFunc(b.Authors, func(x Author) bool { return key(x.Name) == key(a) })
		})
		if b.ISBN != "" && f.ISBN == b.ISBN || author && sameTitle(b.Title, f.Title) {
			out = append(out, f)
		}
	}
	return out
}

// suggest is what the results add to a book, or say differently. What was
// typed by hand is never contradicted.
func suggest(b Meta, byHand, audio bool, good []found) []suggestion {
	out := []suggestion{}
	add := func(field, from, to string, same bool, n float64, source string) {
		if to == "" || same || byHand && from != "" {
			return
		}
		out = append(out, suggestion{change{field, from, to}, n, source, from == ""})
	}
	// Publisher, year, ISBN and cover are of one edition: this one if its
	// ISBN is known, else all from the same result.
	var edition *found
	for i, f := range good {
		if (f.Narrator != "") == audio && (b.ISBN == "" || f.ISBN == b.ISBN) {
			edition = &good[i]
			break
		}
	}
	if len(b.Authors) == 0 && edition != nil {
		add("authors", "", strings.Join(edition.Authors, "\n"), false, 0, edition.Source)
	}
	for _, f := range good {
		if f.Series != "" {
			same := key(f.Series) == key(b.Series) && (f.SeriesIndex == 0 || f.SeriesIndex == b.SeriesIndex)
			m := Meta{Series: f.Series, SeriesIndex: f.SeriesIndex}
			if b.Series != "" && key(f.Series) == key(b.Series) && b.SeriesIndex == 0 && f.SeriesIndex != 0 {
				// Only its number is missing.
				out = append(out, suggestion{change{"series", inSeries(b), inSeries(Meta{Series: b.Series, SeriesIndex: f.SeriesIndex})}, f.SeriesIndex, f.Source, true})
			} else {
				add("series", inSeries(b), inSeries(m), same, f.SeriesIndex, f.Source)
			}
			break
		}
	}
	if edition != nil {
		add("publisher", b.Publisher, edition.Publisher, key(b.Publisher) == key(edition.Publisher), 0, edition.Source)
		add("year", yearText(b.Year), yearText(edition.Year), b.Year == edition.Year, 0, edition.Source)
		add("isbn", b.ISBN, edition.ISBN, b.ISBN == edition.ISBN, 0, edition.Source)
		add("language", b.Language, edition.Language, primary(b.Language) == primary(edition.Language), 0, edition.Source)
	}
	if b.Description == "" {
		for _, f := range good {
			if f.Description != "" {
				add("description", "", f.Description, false, 0, f.Source)
				break
			}
		}
	}
	if edition != nil && edition.Cover != "" {
		out = append(out, suggestion{change{Field: "cover", To: edition.Cover}, 0, edition.Source, false})
	}
	return out
}

func (l *library) byHand(r *http.Request, book int64) (bool, error) {
	var by bool
	err := l.DB().QueryRowContext(r.Context(), `SELECT edited = 1 AND looked_up = 0 FROM books_books WHERE id = ?`, book).Scan(&by)
	return by, err
}

// lookIn is where to look, those turned on.
func (l *library) lookIn(ctx context.Context) ([]chosen, error) {
	from, err := l.sources(ctx)
	return slices.DeleteFunc(from, func(s chosen) bool { return !s.On }), err
}

// theirs is a book, if it is still there and the person can change it.
func (l *library) theirs(r *http.Request, id int64) (*bookDetail, bool, error) {
	b, err := l.load(r, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	ok, err := l.canEdit(r, id)
	return b, ok && len(b.Files) > 0, err
}

func (l *library) lookOne(r *http.Request, id int64, rest *works.Rests) error {
	ctx := r.Context()
	b, ok, err := l.theirs(r, id)
	if err != nil || !ok {
		return err
	}
	by, err := l.byHand(r, id)
	if err != nil {
		return err
	}
	from, err := l.lookIn(ctx)
	if err != nil {
		return err
	}
	if len(from) == 0 {
		return works.Stop{Err: errOff}
	}
	began := time.Now()
	m := b.metaOf()
	audio := !slices.ContainsFunc(b.Files, func(f fileInfo) bool { return !isAudio(f.Format) })
	q := question{Title: clip(m.Title, 200), ISBN: m.ISBN}
	if len(m.Authors) > 0 {
		q.Author = clip(m.Authors[0].Name, 200)
	}
	all, failed := lookup(ctx, q, primary(m.Language), audio, from)
	good := surely(m, all)
	if len(good) == 0 && q.ISBN != "" && q.Author != "" && len(failed) < len(from) {
		q.ISBN = ""
		all, failed = lookup(ctx, q, primary(m.Language), audio, from)
		good = surely(m, all)
	}
	// Some tell the description apart.
	if m.Description == "" && !slices.ContainsFunc(good, func(f found) bool { return f.Description != "" }) {
		for i, f := range good {
			if f.More == "" {
				continue
			}
			if x, err := more(ctx, f.More); err == nil {
				x.tidy()
				good[i].Description = x.Description
			}
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(failed) == len(from) {
		return rest.Silent(ctx) // it is asked about the next time
	}
	rest.Answered()
	js, err := json.Marshal(suggest(m, by, audio, good))
	if err != nil {
		return err
	}
	if _, err := l.DB().ExecContext(ctx, `INSERT OR REPLACE INTO books_looked(user_id, book_id, found, known) VALUES (?, ?, ?, ?)`, l.User(r).ID, id, string(js), len(good) > 0); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
	case <-time.After(LookPace - time.Since(began)):
	}
	return nil
}

// waiting is a condition for a person's answers (k) about books that are there.
const waiting = `k.user_id = ? AND EXISTS (SELECT 1 FROM books_files f WHERE f.book_id = k.book_id AND f.missing_since IS NULL)`

type answer struct {
	ID      int64        `json:"id"`
	Book    int64        `json:"book"`
	Title   string       `json:"title"`
	Authors []string     `json:"authors"`
	Changes []suggestion `json:"changes"`
	Error   string       `json:"error,omitempty"` // why it couldn't be saved
}

func (l *library) answers(ctx context.Context, cond string, args ...any) ([]answer, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT k.id, k.book_id, k.found, k.error, b.title,
		(SELECT json_group_array(name) FROM (SELECT a.name FROM books_book_authors x JOIN books_authors a ON a.id = x.author_id WHERE x.book_id = b.id ORDER BY x.pos))
		FROM books_looked k JOIN books_books b ON b.id = k.book_id WHERE `+waiting+cond, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []answer{}
	for rows.Next() {
		var a answer
		var found, authors string
		if err := rows.Scan(&a.ID, &a.Book, &found, &a.Error, &a.Title, &authors); err != nil {
			return nil, err
		}
		if err := cmp.Or(json.Unmarshal([]byte(found), &a.Changes), json.Unmarshal([]byte(authors), &a.Authors)); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// lookedList is what was found and waits, and how many are still to look up.
// last is the newest answer there is: saving goes up to it.
func (l *library) lookedList(w http.ResponseWriter, r *http.Request) {
	ctx, me := r.Context(), l.User(r).ID
	after := num(r, "after")
	rows, err := l.answers(ctx, ` AND k.found != '[]' AND k.id > ? ORDER BY k.id LIMIT ?`, me, after, foundShown)
	if err != nil {
		l.Error(w, err)
		return
	}
	out := map[string]any{"rows": rows}
	if after == 0 {
		// chosen: those with something that the book lacks.
		var n, chosen, none, last int64
		err := l.DB().QueryRowContext(ctx, `SELECT coalesce(sum(k.found != '[]'), 0), coalesce(sum(instr(k.found, '"missing":true') > 0), 0), coalesce(sum(NOT k.known), 0), coalesce(max(k.id), 0)
			FROM books_looked k WHERE `+waiting, me).Scan(&n, &chosen, &none, &last)
		if err != nil {
			l.Error(w, err)
			return
		}
		todo, rested, err := l.toLook(r, r.URL.Query().Get("every") == "1", false)
		if err != nil {
			l.Error(w, err)
			return
		}
		unknown, err := l.answers(ctx, ` AND NOT k.known ORDER BY k.id DESC LIMIT ?`, me, foundShown)
		if err != nil {
			l.Error(w, err)
			return
		}
		out["n"], out["chosen"], out["none"], out["last"], out["todo"], out["rested"], out["unknown"] = n, chosen, none, last, len(todo), rested, unknown
	}
	l.JSON(w, http.StatusOK, out)
}

// lookedSave takes what was found, up to an answer the person knows of: what
// a book lacks, and not what it says differently, but for what was flipped.
func (l *library) lookedSave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Last    int64              `json:"last"`
		Flipped map[int64][]string `json:"flipped"` // answer → fields
	}
	if !l.Read(w, r, &req) {
		return
	}
	all, err := l.answers(r.Context(), ` AND k.found != '[]' AND k.id <= ? ORDER BY k.id`, l.User(r).ID, req.Last)
	if err != nil {
		l.Error(w, err)
		return
	}
	steps := []works.Step{}
	for _, a := range all {
		take := slices.DeleteFunc(a.Changes, func(c suggestion) bool { return c.Missing == slices.Contains(req.Flipped[a.ID], c.Field) })
		if len(take) > 0 {
			steps = append(steps, works.Step{Key: itoa(a.ID), Do: func(r *http.Request) error { return l.saveFound(r, a.ID, a.Book, take) }})
		}
	}
	l.queue(w, r, workSave, steps)
}

// lookedForget lets go of what was found and wasn't taken.
func (l *library) lookedForget(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Last int64 `json:"last"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	if _, err := l.DB().ExecContext(r.Context(), `UPDATE books_looked SET found = '[]', error = '' WHERE user_id = ? AND id <= ?`, l.User(r).ID, req.Last); err != nil {
		l.Error(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (l *library) saveFound(r *http.Request, answer, book int64, take []suggestion) error {
	err := l.give(r, book, take)
	if err != nil && r.Context().Err() != nil {
		return err
	}
	// What is done is done, even if the person stops it now.
	ctx := context.WithoutCancel(r.Context())
	if err != nil {
		err = works.Say(l.works.Why(err))
		_, dbErr := l.DB().ExecContext(ctx, `UPDATE books_looked SET error = ? WHERE id = ?`, err.Error(), answer)
		return cmp.Or(dbErr, err)
	}
	_, err = l.DB().ExecContext(ctx, `UPDATE books_looked SET found = '[]', error = '' WHERE id = ?`, answer)
	return err
}

// give gives a book the details chosen among those suggested. One that isn't
// as it was then stays: someone changed it meanwhile.
func (l *library) give(r *http.Request, book int64, cs []suggestion) error {
	b, ok, err := l.theirs(r, book)
	if err != nil {
		return err
	}
	if !ok {
		return works.Say("only people who can change the book's files can change its details")
	}
	by, err := l.byHand(r, b.ID)
	if err != nil {
		return err
	}
	m := b.metaOf()
	was := map[string]string{"authors": nameList(m.Authors), "series": inSeries(m), "year": yearText(m.Year), "publisher": m.Publisher, "language": m.Language, "isbn": m.ISBN, "description": m.Description}
	online := ""
	for _, c := range cs {
		if c.From != was[c.Field] || by && (c.From != "" && !c.Missing || c.Field == "cover" && b.Cover != 0) {
			return works.Say("someone typed these details meanwhile: they stay")
		}
		switch c.Field {
		case "authors":
			m.Authors = nil
			for _, a := range strings.Split(c.To, "\n") {
				m.Authors = append(m.Authors, Author{Name: a})
			}
		case "series":
			m.Series, m.SeriesIndex = c.To, c.SeriesIndex
			if c.SeriesIndex != 0 {
				m.Series = c.To[:strings.LastIndex(c.To, ", ")]
			}
		case "year":
			m.Year, _ = strconv.Atoi(c.To)
		case "publisher":
			m.Publisher = c.To
		case "language":
			m.Language = c.To
		case "isbn":
			m.ISBN = isbn13(c.To)
		case "description":
			m.Description = c.To
		case "cover":
			online = c.To
		}
	}
	m.tidy()
	var cover []byte
	if online != "" {
		if cover, err = l.coverFrom(r.Context(), online, true); err == nil {
			cover, err = asCover(cover)
		}
		if err != nil {
			slog.Warn("books: cover online", "err", err)
			return works.Say("that cover couldn't be fetched")
		}
	}
	if err := l.change(r.Context(), func(tx *sql.Tx) error {
		if cover != nil {
			if err := setCover(tx, b.ID, cover); err != nil {
				return err
			}
		}
		if err := save(tx, b.ID, m, true); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE books_books SET looked_up = ? WHERE id = ?`, !by, b.ID)
		return err
	}); err != nil {
		return err
	}
	l.Audit(r, "book_details_changed", b.Files[0].Disk, b.Files[0].Path, map[string]any{"title": m.Title})
	return nil
}

func setCover(tx *sql.Tx, book int64, jpeg []byte) error {
	_, err := tx.Exec(`INSERT INTO books_covers(book_id, jpeg, set_at) VALUES (?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET jpeg = excluded.jpeg, set_at = excluded.set_at`, book, jpeg, time.Now().UnixMilli())
	return err
}
