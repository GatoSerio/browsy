package books

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Looking many books up, one after the other: the web app asks for each,
// shows what was found, and an admin chooses what to take.

type lacking struct {
	ID      int64    `json:"id"`
	Title   string   `json:"title"`
	Authors []string `json:"authors"`
	Missing []string `json:"missing"`
}

// refreshList is every book, with the details it hasn't got.
func (l *library) refreshList(w http.ResponseWriter, r *http.Request) {
	files, err := l.tidyFiles(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	silent := map[int64]bool{}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT id FROM books_books WHERE description = ''`)
	if err != nil {
		l.Error(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			l.Error(w, err)
			return
		}
		silent[id] = true
	}
	if err := rows.Err(); err != nil {
		l.Error(w, err)
		return
	}
	read := map[int64]bool{} // books with a file to read: an audiobook has no ISBN
	for _, f := range files {
		read[f.book] = read[f.book] || formatOf(f.path) != "m4b"
	}
	out := []lacking{}
	seen := map[int64]bool{}
	for _, f := range files {
		if seen[f.book] {
			continue
		}
		seen[f.book] = true
		m := f.meta
		x := lacking{ID: f.book, Title: m.Title, Authors: []string{}, Missing: []string{}}
		for _, a := range m.Authors {
			x.Authors = append(x.Authors, a.Name)
		}
		for _, d := range []struct {
			name string
			not  bool
		}{{"authors", len(m.Authors) == 0}, {"description", silent[f.book]}, {"year", m.Year == 0}, {"publisher", m.Publisher == ""},
			{"language", m.Language == ""}, {"isbn", m.ISBN == "" && read[f.book]}} {
			if d.not {
				x.Missing = append(x.Missing, d.name)
			}
		}
		out = append(out, x)
	}
	slices.SortStableFunc(out, func(a, b lacking) int { return strings.Compare(sortTitle(a.Title, ""), sortTitle(b.Title, "")) })
	l.JSON(w, http.StatusOK, out)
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

// pace is the least time between two books: the catalogues are free, and
// shared by many.
var pace = time.Second

// refreshAsk looks one book up.
func (l *library) refreshAsk(w http.ResponseWriter, r *http.Request) {
	b, ok := l.editable(w, r)
	if !ok {
		return
	}
	by, err := l.byHand(r, b.ID)
	if err != nil {
		l.Error(w, err)
		return
	}
	from, err := l.sources(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	from = slices.DeleteFunc(from, func(s chosen) bool { return !s.On })
	if len(from) == 0 {
		l.Fail(w, http.StatusConflict, "every place to look is turned off, under Library folders")
		return
	}
	// One at a time, whoever asks.
	select {
	case l.refreshing <- struct{}{}:
		defer func() { time.AfterFunc(pace, func() { <-l.refreshing }) }()
	case <-r.Context().Done():
		return
	case <-time.After(30 * time.Second):
		l.Fail(w, http.StatusServiceUnavailable, "someone else is looking many books up: try again later")
		return
	}
	m := b.metaOf()
	audio := !slices.ContainsFunc(b.Files, func(f fileInfo) bool { return f.Format != "m4b" })
	q := question{Title: clip(m.Title, 200), ISBN: m.ISBN}
	if len(m.Authors) > 0 {
		q.Author = clip(m.Authors[0].Name, 200)
	}
	all, failed := lookup(r.Context(), q, primary(m.Language), audio, from)
	good := surely(m, all)
	if len(good) == 0 && q.ISBN != "" && q.Author != "" && len(failed) < len(from) {
		q.ISBN = ""
		all, failed = lookup(r.Context(), q, primary(m.Language), audio, from)
		good = surely(m, all)
	}
	// Some tell the description apart.
	if m.Description == "" && !slices.ContainsFunc(good, func(f found) bool { return f.Description != "" }) {
		for i, f := range good {
			if f.More == "" {
				continue
			}
			if x, err := more(r.Context(), f.More); err == nil {
				x.tidy()
				good[i].Description = x.Description
			}
			break
		}
	}
	if r.Context().Err() != nil {
		return
	}
	l.JSON(w, http.StatusOK, map[string]any{"changes": suggest(m, by, audio, good), "found": len(good) > 0, "failed": failed, "silent": len(failed) == len(from)})
}

// refreshTake gives a book the details chosen among those suggested.
func (l *library) refreshTake(w http.ResponseWriter, r *http.Request) {
	b, ok := l.editable(w, r)
	if !ok {
		return
	}
	var req struct {
		Set         map[string]string `json:"set"` // field → text
		SeriesIndex float64           `json:"seriesIndex"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	by, err := l.byHand(r, b.ID)
	if err != nil {
		l.Error(w, err)
		return
	}
	m := b.metaOf()
	typed := false
	put := func(field string, p *string) {
		if v, ok := req.Set[field]; ok {
			typed = typed || by && *p != "" && *p != v
			*p = v
		}
	}
	put("publisher", &m.Publisher)
	put("language", &m.Language)
	put("description", &m.Description)
	put("isbn", &m.ISBN)
	if v, ok := req.Set["year"]; ok {
		y, _ := strconv.Atoi(v)
		typed = typed || by && m.Year != 0 && m.Year != y
		m.Year = y
	}
	if v, ok := req.Set["series"]; ok {
		typed = typed || by && m.Series != "" && (key(m.Series) != key(v) || m.SeriesIndex != 0 && m.SeriesIndex != req.SeriesIndex)
		m.Series, m.SeriesIndex = v, req.SeriesIndex
	}
	if v, ok := req.Set["authors"]; ok {
		typed = typed || by && len(m.Authors) > 0
		m.Authors = nil
		for _, a := range strings.Split(v, "\n") {
			m.Authors = append(m.Authors, Author{Name: a})
		}
	}
	if typed || by && req.Set["cover"] != "" && b.Cover != 0 {
		l.Fail(w, http.StatusConflict, "someone typed these details meanwhile: they stay")
		return
	}
	m.ISBN = isbn13(m.ISBN)
	m.tidy()
	var cover []byte
	if id := req.Set["cover"]; id != "" {
		if cover, err = coverFrom(r.Context(), id, true); err == nil {
			cover, err = asCover(cover)
		}
		if err != nil {
			slog.Warn("books: cover online", "err", err)
			l.Fail(w, http.StatusBadGateway, "that cover couldn't be fetched")
			return
		}
	}
	if !l.write(w, r, func(tx *sql.Tx) error {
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
	}) {
		return
	}
	if len(b.Files) == 0 {
		l.Error(w, errors.New("a book without files"))
		return
	}
	l.Audit(r, "book_details_changed", b.Files[0].Disk, b.Files[0].Path, map[string]any{"title": m.Title})
	w.WriteHeader(http.StatusNoContent)
}

func setCover(tx *sql.Tx, book int64, jpeg []byte) error {
	_, err := tx.Exec(`INSERT INTO books_covers(book_id, jpeg, set_at) VALUES (?, ?, ?)
		ON CONFLICT(book_id) DO UPDATE SET jpeg = excluded.jpeg, set_at = excluded.set_at`, book, jpeg, time.Now().UnixMilli())
	return err
}
