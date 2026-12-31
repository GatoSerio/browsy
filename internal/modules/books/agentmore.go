package books

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/module"
)

// More for AI agents: where the person is in their books and series, what
// they mean to read, the same book more than once, the catalogues, and one
// way to write a name.

const (
	suggestName = "name"
	mostMarked  = 200
	mostNames   = 100
	mostWays    = 20
)

var nameFields = []string{"author", "series", "publisher"}

func (l *library) moreTools() []module.Tool {
	bookID := module.Schema{"type": "integer", "description": "A book's id."}
	name := module.Object(module.Schema{"kind": module.OneOf("What it names.", nameFields...), "from": module.List(module.Text("A name, exactly as it is written now."), "The ways to change."),
		"to": module.Text("The one way to write it."), "why": module.Text("Only if this one has a reason of its own.")}, "kind", "from", "to")
	return []module.Tool{
		{Name: "series", Title: "Series, and where the person is in them", Do: l.tellSeries,
			About: "Lists series with how many books are here, how many the person read, the numbers that are missing, and the book to read next.",
			Args:  module.Object(module.Page(module.Schema{"text": module.Text("Part of the name."), "state": module.OneOf("begun: some are read, and more are left. missing: numbers are missing.", "begun", "missing")}))},
		{Name: "history", Title: "What the person read", Lately: map[string]module.Schema{"read": {}}, Do: l.tellHistory,
			About: "Lists the books the person finished and when, the latest first, and how many they want to read this year.",
			Args:  module.Object(module.Page(module.Schema{"year": module.Number("Only those finished in this year.")}))},
		{Name: "mark", Title: "Change what to read, what was read, and stars", Writes: true, Do: l.agentMarks,
			About: "Puts books on the person's list of what they want to read or takes them off, says that they read them, or gives them stars, at once. Only as the person says. read false takes away the last time they finished it, and where they are in it.",
			Args: module.Object(module.Schema{"ids": module.List(bookID, "At most 200."), "wantToRead": module.Schema{"type": "boolean"}, "read": module.Schema{"type": "boolean", "description": "Whether they finished it, also as an audiobook."},
				"day": module.Text("With read: the day they finished it, such as 2024-01-31. Today unless you say."), "stars": module.Schema{"type": "integer", "minimum": 0, "maximum": 5, "description": "1 to 5, or 0 to take them away."}}, "ids")},
		{Name: "duplicates", Title: "The same book more than once", Do: l.tellDoubles,
			About: "Lists books that are here more than once, and why it seems so: identical files, the same isbn, the same title, or similar ones. For admins. You can't join or delete them: tell the person of Tidy up in Books.",
			Args:  module.Object(module.Page(module.Schema{}))},
		{Name: "look_up", Title: "Look in the catalogues", Do: l.agentLooks,
			About: "Asks the catalogues the library uses, such as Open Library, about a book, to be sure before you suggest details. Only its title and author, or its ISBN, are sent. Say title, author or isbn only to ask with others than the book has.",
			Args:  module.Object(module.Schema{"id": bookID, "title": module.Text("Another title."), "author": module.Text("Another author."), "isbn": module.Text("An ISBN.")}, "id")},
		{Name: "suggest_names", Title: "Suggest one way to write a name", Do: l.suggestNames,
			About: "Suggests to write an author, a series or a publisher in one way in every book that has it in another. Nothing changes until the person says yes. The files aren't changed.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"names": module.List(name, "At most 100.")}, "title", "why", "names")},
	}
}

// ---- looking ----

func (l *library) tellSeries(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text, State   string
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if a.State != "" && a.State != "begun" && a.State != "missing" {
		return nil, module.Refused("there is no state " + strconv.Quote(a.State))
	}
	all, err := l.seriesInfos(r)
	if err != nil {
		return nil, err
	}
	want := fold(a.Text)
	all = slices.DeleteFunc(all, func(s *seriesInfo) bool {
		return !strings.Contains(fold(s.Name), want) || a.State == "begun" && !(s.reading || s.Read > 0 && s.Next != 0) || a.State == "missing" && len(s.Missing) == 0
	})
	page := module.Told("series", all[min(max(a.Offset, 0), len(all)):], module.HowMany(a.Limit))
	page["total"] = len(all)
	return page, nil
}

func (l *library) tellHistory(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ Year, Limit, Offset int }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	me, now := l.User(r).ID, time.Now()
	type one struct {
		Day     string `json:"day"`
		Title   string `json:"title"`
		Authors string `json:"authors,omitempty"`
		ID      int64  `json:"id,omitempty"` // if it is here
	}
	from, to := int64(math.MinInt64), int64(math.MaxInt64)
	if a.Year > 0 {
		from, to = time.Date(a.Year, 1, 1, 0, 0, 0, 0, time.UTC).Unix(), time.Date(a.Year+1, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	}
	cond, may, err := l.visible(r)
	if err != nil {
		return nil, err
	}
	limit := module.HowMany(a.Limit)
	rows, err := l.DB().QueryContext(r.Context(), `SELECT at, title, authors, coalesce((SELECT b.id FROM books_books b WHERE b.id = book_id AND `+cond+`), 0) FROM books_finished
		WHERE user_id = ? AND at >= ? AND at < ? ORDER BY at DESC, id DESC LIMIT ? OFFSET ?`, append(may, me, from, to, limit+1, max(a.Offset, 0))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []one{}
	for rows.Next() {
		var x one
		var at int64
		if err := rows.Scan(&at, &x.Title, &x.Authors, &x.ID); err != nil {
			return nil, err
		}
		x.Day = time.Unix(at, 0).UTC().Format(time.DateOnly)
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	page := module.Told("books", out, limit)
	var goal, done int
	err = l.DB().QueryRowContext(r.Context(), `SELECT coalesce((SELECT books FROM books_goals WHERE user_id = ?1 AND year = ?2), 0), (SELECT count(*) FROM books_finished WHERE user_id = ?1 AND at >= ?3)`,
		me, now.Year(), time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.UTC).Unix()).Scan(&goal, &done)
	page["thisYear"] = map[string]int{"finished": done, "goal": goal}
	return page, err
}

func (l *library) agentMarks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		IDs              []int64
		WantToRead, Read *bool
		Day              string
		Stars            *int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	now := time.Now()
	at := now
	switch {
	case len(a.IDs) == 0 || len(a.IDs) > mostMarked:
		return nil, module.Refused("say which books, 1 to 200 at a time")
	case a.WantToRead == nil && a.Read == nil && a.Stars == nil:
		return nil, module.Refused("say what to change: wantToRead, read or stars")
	case a.Stars != nil && (*a.Stars < 0 || *a.Stars > 5):
		return nil, module.Refused("stars are from 0 (none) to 5")
	case a.Day != "" && (a.Read == nil || !*a.Read):
		return nil, module.Refused("a day goes with read")
	case a.Day != "" && a.Day != now.Format(time.DateOnly):
		day, err := time.ParseInLocation(time.DateOnly, a.Day, time.Local)
		if err != nil || day.Year() < 1900 || day.After(now) {
			return nil, module.Refused("the day is one that was, such as 2024-01-31")
		}
		at = day.Add(12 * time.Hour)
	}
	cond, may, err := l.visible(r)
	if err != nil {
		return nil, err
	}
	err = l.change(r.Context(), func(tx *sql.Tx) error {
		for _, id := range a.IDs {
			var one int
			err := tx.QueryRow(`SELECT 1 FROM books_books b WHERE b.id = ? AND `+cond, append([]any{id}, may...)...).Scan(&one)
			if errors.Is(err, sql.ErrNoRows) {
				return module.Refused("there is no book " + itoa(id))
			}
			if err != nil {
				return err
			}
			if a.WantToRead != nil || a.Stars != nil {
				if err := setMine(r.Context(), tx, l.User(r).ID, id, a.Stars, a.WantToRead); err != nil {
					return err
				}
			}
			if a.Read != nil {
				if err := setRead(r.Context(), tx, l.User(r).ID, id, *a.Read, at); err != nil {
					return err
				}
				if a.Day != "" { // once more, for one they had finished already
					if err := readAgain(r.Context(), tx, l.User(r).ID, id, at); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	return map[string]any{"done": len(a.IDs)}, err
}

// readAgain writes in the diary that they finished a book then, unless it says
// so of a day near it.
func readAgain(ctx context.Context, tx *sql.Tx, user, book int64, at time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO books_finished(user_id, book_id, title, authors, at)
		SELECT ?1, b.id, b.title, coalesce((SELECT group_concat(name, ', ') FROM (SELECT a.name FROM books_book_authors ba JOIN books_authors a ON a.id = ba.author_id WHERE ba.book_id = b.id ORDER BY ba.pos)), ''), ?3
		FROM books_books b WHERE b.id = ?2 AND NOT EXISTS (SELECT 1 FROM books_finished x WHERE x.user_id = ?1 AND (x.book_id = b.id OR x.title = b.title) AND abs(x.at - ?3) < 30 * 86400)`, user, book, at.Unix())
	return err
}

func (l *library) tellDoubles(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ Limit, Offset int }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if !l.User(r).Admin {
		return nil, module.Refused("only an admin can see those")
	}
	all, err := l.doubles(r.Context())
	if err != nil {
		return nil, err
	}
	type copyOf struct {
		Book    int64    `json:"book"`
		Title   string   `json:"title"`
		Authors []string `json:"authors"`
		Year    int      `json:"year,omitempty"`
		ISBN    string   `json:"isbn,omitempty"`
		File    string   `json:"file"`
		Bytes   int64    `json:"bytes"`
	}
	limit := module.HowMany(a.Limit)
	out := []map[string]any{}
	for _, g := range all[min(max(a.Offset, 0), len(all)):] {
		if len(out) > limit {
			break
		}
		files := []copyOf{}
		for _, d := range g.Files {
			files = append(files, copyOf{d.Book, d.Title, d.Authors, d.Year, d.ISBN, path.Join(d.Disk, d.Path), d.Size})
		}
		out = append(out, map[string]any{"why": g.Why, "files": files})
	}
	page := module.Told("groups", out, limit)
	page["total"] = len(all)
	return page, nil
}

func (l *library) agentLooks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		ID                  int64
		Title, Author, ISBN string
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	b, err := l.load(r, a.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, module.Refused("there is no such book")
	}
	if err != nil {
		return nil, err
	}
	if ok, err := l.canEdit(r, a.ID); err != nil || !ok {
		if err == nil {
			err = module.Refused("the person can't change this book")
		}
		return nil, err
	}
	q := question{Title: clip(line(a.Title), 200), Author: clip(line(a.Author), 200), ISBN: isbn13(a.ISBN)}
	if a.ISBN != "" && q.ISBN == "" {
		return nil, module.Refused("that ISBN isn't right: check its digits")
	}
	if q == (question{}) {
		q.Title, q.ISBN = clip(b.Title, 200), b.ISBN
		if len(b.Authors) > 0 {
			q.Author = clip(b.Authors[0].Name, 200)
		}
	}
	ctx, stop := context.WithTimeout(r.Context(), 20*time.Second)
	defer stop()
	done, err := l.asks.Take(ctx, l.Who(ctx))
	if err != nil {
		if r.Context().Err() == nil {
			err = module.Refused("too many people are searching, try again in a moment")
		}
		return nil, err
	}
	defer done()
	from, err := l.sources(r.Context())
	if err != nil {
		return nil, err
	}
	from = slices.DeleteFunc(from, func(s chosen) bool { return !s.On })
	if len(from) == 0 {
		return nil, module.Refused("an admin chose no catalogues for the library")
	}
	audio := !slices.ContainsFunc(b.Files, func(f fileInfo) bool { return !isAudio(f.Format) })
	all, failed := lookup(r.Context(), q, primary(b.Language), audio, from)
	all = all[:min(len(all), 8)]
	for i := range all {
		all[i].Cover, all[i].More, all[i].Description = "", "", clip(all[i].Description, 1000)
	}
	quiet := []string{}
	for _, f := range failed {
		quiet = append(quiet, f.Source)
	}
	return map[string]any{"asked": q, "found": all, "didNotAnswer": quiet}, nil
}

// ---- one way to write a name ----

// naming is a suggestion of one: every book with one of from says to.
type naming struct {
	field    string
	from     []string
	to       string
	fieldNow string // as texts and say call it
}

func namingOf(s module.Suggested) (n naming) {
	if len(s.Changes) == 1 {
		ch := s.Changes[0]
		n = naming{field: ch.Field, from: strings.Split(ch.From, between), to: ch.To, fieldNow: ch.Field}
		if n.field == "author" {
			n.fieldNow = "authors"
		}
	}
	return n
}

// in is a text with the name in it written so.
func (n naming) in(text string) string {
	if n.field != "author" {
		if slices.Contains(n.from, text) {
			return n.to
		}
		return text
	}
	names := []string{}
	for _, a := range strings.Split(text, between) {
		if slices.Contains(n.from, a) {
			a = n.to
		}
		if !slices.Contains(names, a) { // both ways in one book
			names = append(names, a)
		}
	}
	return strings.Join(names, between)
}

// booksNamed are those the person sees that have one of the names now.
func (l *library) booksNamed(r *http.Request, n naming) (ids []int64, err error) {
	cond, args, err := l.visible(r)
	if err != nil {
		return nil, err
	}
	where := map[string]string{
		"author":    `b.id IN (SELECT x.book_id FROM books_book_authors x JOIN books_authors a ON a.id = x.author_id WHERE a.name IN (SELECT value FROM json_each(?)))`,
		"series":    `b.series IN (SELECT value FROM json_each(?))`,
		"publisher": `b.publisher IN (SELECT value FROM json_each(?))`,
	}[n.field]
	if where == "" {
		return nil, nil
	}
	names, _ := json.Marshal(n.from)
	rows, err := l.DB().QueryContext(r.Context(), `SELECT b.id FROM books_books b WHERE `+cond+` AND `+where+` ORDER BY b.sort_title, b.id`, append(args, string(names))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (l *library) suggestNames(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Names      []struct {
			Kind, To, Why string
			From          []string
		}
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Names) == 0 || len(a.Names) > mostNames {
		return nil, module.Refused("suggest 1 to 100 names at a time")
	}
	not, items := []module.NotSuggested{}, []module.Suggested{}
	for _, x := range a.Names {
		key, to := x.Kind+" "+x.To, line(x.To)
		from := slices.DeleteFunc(slices.Clone(x.From), func(s string) bool { return s == to || strings.TrimSpace(s) == "" })
		slices.Sort(from)
		from = slices.Compact(from)
		if !slices.Contains(nameFields, x.Kind) || to == "" || strings.Contains(strings.Join(append(from, to), ""), ";") || len(from) == 0 || len(from) > mostWays {
			not = append(not, module.NotSuggested{Key: key, Why: "give a kind, 1 to 20 names to change, and one to write instead, without ;"})
			continue
		}
		it := module.Suggested{Key: key, Name: to, Why: x.Why, Changes: []module.Change{{Field: x.Kind, From: strings.Join(from, between), To: to}}}
		ids, err := l.booksNamed(r, namingOf(it))
		if err != nil {
			return nil, err
		}
		n := 0
		for _, id := range ids {
			ok, err := l.canEdit(r, id)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if n++; n == 1 {
				b, err := l.load(r, id)
				if err != nil {
					return nil, err
				}
				it.Disk, it.Path = b.Files[0].Disk, b.Files[0].Path
			}
		}
		if n == 0 {
			not = append(not, module.NotSuggested{Key: key, Why: "no book the person can change is written so"})
			continue
		}
		it.By = strconv.Itoa(n)
		items = append(items, it)
	}
	return l.hand(r, suggestName, a.Title, a.Why, items, not)
}

// hand keeps what is suggested, and tells the agent what was and wasn't.
func (l *library) hand(r *http.Request, kind, title, why string, items []module.Suggested, not []module.NotSuggested) (any, error) {
	added := 0
	if len(items) > 0 {
		n, more, err := l.Suggest(r, kind, title, why, items)
		if err != nil {
			return nil, err
		}
		added, not = n, append(not, more...)
	}
	return map[string]any{"suggested": added, "leftOut": not, "next": "The person answers in Browsy, under Suggestions."}, nil
}

// renamed is what one book said before a name in it was written another way.
type renamed struct {
	Text   string `json:"text"`
	Edited bool   `json:"edited,omitempty"` // by someone
}

func (l *library) takeName(r *http.Request, s module.Suggested) (string, error) {
	n := namingOf(s)
	ids, err := l.booksNamed(r, n)
	if err != nil {
		return "", err
	}
	was := map[string]renamed{}
	json.Unmarshal([]byte(s.Was), &was) // of an earlier go that stopped halfway
	done := maps.Clone(was)
	if done == nil {
		done = map[string]renamed{}
	}
	give := func(err error) (string, error) {
		b, _ := json.Marshal(done)
		return string(b), err
	}
	for _, id := range ids {
		if err := r.Context().Err(); err != nil {
			return give(err)
		}
		if ok, err := l.canEdit(r, id); err != nil || !ok {
			if err != nil {
				return give(err)
			}
			continue
		}
		m, err := metaOf(r.Context(), l.DB(), id)
		if err != nil {
			return give(err)
		}
		is := m.texts()[n.fieldNow]
		to := n.in(is)
		if to == is { // the names share an author's entry, which says so already
			continue
		}
		edited, err := l.takeOne(r, id, module.Change{Field: n.fieldNow, From: is, To: to})
		if err != nil {
			return give(err)
		}
		if _, ok := done[itoa(id)]; !ok {
			done[itoa(id)] = renamed{is, edited}
		}
	}
	if len(done) == 0 {
		return "", module.Refused("it was changed meanwhile, and says something else now")
	}
	l.Audit(r, "book_details_changed", "", "", map[string]any{"title": n.to, "books": len(done)})
	return give(nil)
}

// takeOne changes one detail of a book, and tells whether someone had typed
// its details before.
func (l *library) takeOne(r *http.Request, id int64, ch module.Change) (edited bool, err error) {
	was, err := l.keepDetails(r, module.Suggested{Key: itoa(id), Changes: []module.Change{ch}})
	return was == wasEdited, err
}

func (l *library) undoName(r *http.Request, s module.Suggested, was string) error {
	n := namingOf(s)
	had := map[string]renamed{}
	if err := json.Unmarshal([]byte(was), &had); err != nil {
		return fmt.Errorf("names before: %w", err)
	}
	for _, key := range slices.Sorted(maps.Keys(had)) {
		id, _ := strconv.ParseInt(key, 10, 64)
		if err := r.Context().Err(); err != nil {
			return err
		}
		if _, err := l.load(r, id); errors.Is(err, sql.ErrNoRows) {
			continue // it is gone
		}
		if ok, err := l.canEdit(r, id); err != nil || !ok {
			if err != nil {
				return err
			}
			continue
		}
		m, err := metaOf(r.Context(), l.DB(), id)
		if err != nil {
			return err
		}
		is, before := m.texts()[n.fieldNow], had[key]
		if is != n.in(before.Text) {
			continue // someone wrote something else since
		}
		how := ""
		if before.Edited {
			how = wasEdited
		}
		if err := l.unkeepDetails(r, module.Suggested{Key: key, Changes: []module.Change{{Field: n.fieldNow, From: before.Text, To: is}}}, how); err != nil {
			return err
		}
	}
	return nil
}
