package books

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/module"
)

// What the person marked in their books, for AI agents: highlights, bookmarks
// and the notes on them (bookmarks.go). It is what they wrote and passages of
// what they read, so a key has to be let into it by itself, and Books alone
// doesn't show it.

const marksArea = "highlights"

const (
	mostMarkText = 100_000 // bytes of passages and notes in one answer
	mostNote     = 1000    // letters, as where the person writes one
)

func (l *library) markTools() []module.Tool {
	return []module.Tool{
		{Name: "highlights", Area: marksArea, Title: "Highlights, bookmarks and notes", Finds: true, Lately: map[string]module.Schema{"highlighted": {}}, Do: l.tellMarks,
			About: "Lists the passages the person highlighted in their books, their bookmarks, and the notes they wrote on them. Of one book in the order of the book, otherwise the newest first. If there is more, ask again with offset: an answer may hold fewer than limit when they are long.",
			Args: module.Object(module.Page(module.Schema{
				"text":   module.Text("Words in the passage or the note. All must be there."),
				"book":   module.Schema{"type": "integer", "description": "Only in this book, by its id."},
				"kind":   module.OneOf("Only these. noted: those with a note.", markKinds...),
				"colour": module.OneOf("Only highlights of this colour.", colours...),
			}))},
		{Name: "add_note", Area: marksArea, Title: "Write on a highlight or bookmark", Writes: true, Do: l.agentNotes,
			About: "Writes a note on one of the person's highlights or bookmarks, at once. What the note says already stays, and yours goes below it. Only when the person asks.",
			Args:  module.Object(module.Schema{"id": module.Schema{"type": "integer", "description": "The highlight or bookmark, from highlights."}, "text": module.Text("What to write, up to 1000 letters with what is there.")}, "id", "text")},
	}
}

var markKinds = []string{"highlight", "bookmark", "noted"}

type toldMark struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"` // "highlight" or "bookmark"
	Colour  string `json:"colour,omitempty"`
	Book    int64  `json:"book"`
	Title   string `json:"title"`
	Authors string `json:"authors,omitempty"`
	Where   string `json:"where"`
	Text    string `json:"text"` // the passage; of a bookmark, what is there
	Note    string `json:"note,omitempty"`
	Made    string `json:"made"`
}

// whereIn says where a mark is, as far as the server knows: an e-book's
// chapters have their names only in the reader.
func whereIn(format string, at int64) string {
	switch {
	case isAudio(format):
		return fmt.Sprintf("%d:%02d:%02d", at/3600, at/60%60, at%60)
	case format == "pdf":
		return "page " + itoa(at)
	case format == "cbz" || format == "cbr": // the comic reader counts from 0
		return "page " + itoa(at+1)
	}
	return "part " + itoa(at+1) + " of the file"
}

func (l *library) tellMarks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text, Kind, Colour string
		Book               *int64
		Limit, Offset      int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if a.Kind != "" && !slices.Contains(markKinds, a.Kind) {
		return nil, module.Refused("there is no kind " + strconv.Quote(a.Kind))
	}
	if a.Colour != "" && !slices.Contains(colours, a.Colour) {
		return nil, module.Refused("there is no colour " + strconv.Quote(a.Colour))
	}
	cond, may, err := l.Readable(r)
	if err != nil {
		return nil, err
	}
	more, order := "", `m.created_at DESC, m.id DESC`
	params := append([]any{l.User(r).ID}, may...)
	if a.Book != nil {
		more, order = ` AND b.id = ?`, `f.disk, f.path, m.at, m.frac, m.id`
		params = append(params, *a.Book)
	}
	switch a.Kind {
	case "highlight":
		more += ` AND m.colour != ''`
	case "bookmark":
		more += ` AND m.colour = ''`
	case "noted":
		more += ` AND m.note != ''`
	}
	if a.Colour != "" {
		more += ` AND m.colour = ?`
		params = append(params, a.Colour)
	}
	rows, err := l.DB().QueryContext(r.Context(), `SELECT m.id, m.colour, b.id, b.title, coalesce((SELECT group_concat(name, ', ') FROM (SELECT a.name FROM books_book_authors ba JOIN books_authors a ON a.id = ba.author_id WHERE ba.book_id = b.id ORDER BY ba.pos)), ''),
		f.format, m.at, m.label, m.note, m.created_at
		FROM books_bookmarks m JOIN books_files f ON f.id = m.file_id JOIN books_books b ON b.id = f.book_id
		WHERE m.user_id = ? AND f.missing_since IS NULL AND `+cond+more+` ORDER BY `+order, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	want := strings.Fields(fold(a.Text))
	limit, skip := module.HowMany(a.Limit), max(a.Offset, 0)
	out, total, size, full := []toldMark{}, 0, 0, false
	for rows.Next() {
		m, format := toldMark{Kind: "bookmark"}, ""
		var at, made int64
		if err := rows.Scan(&m.ID, &m.Colour, &m.Book, &m.Title, &m.Authors, &format, &at, &m.Text, &m.Note, &made); err != nil {
			return nil, err
		}
		if len(want) > 0 {
			in := fold(m.Text + "\n" + m.Note)
			if slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(in, w) }) {
				continue
			}
		}
		total++
		if total <= skip || full {
			continue
		}
		// One that doesn't fit ends the answer, so that offset goes on from it.
		if size += len(m.Text) + len(m.Note); len(out) == limit || len(out) > 0 && size > mostMarkText {
			full = true
			continue
		}
		if m.Colour != "" {
			m.Kind = "highlight"
		}
		m.Where, m.Made = whereIn(format, at), time.Unix(made, 0).Format(time.DateOnly)
		out = append(out, m)
	}
	return map[string]any{"highlights": out, "more": full, "total": total}, rows.Err()
}

func (l *library) agentNotes(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		ID   int64
		Text string
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	text := strings.TrimSpace(strings.ToValidUTF8(a.Text, ""))
	if text == "" {
		return nil, module.Refused("say what to write")
	}
	cond, may, err := l.Readable(r)
	if err != nil {
		return nil, err
	}
	var note string
	err = l.change(r.Context(), func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT m.note FROM books_bookmarks m JOIN books_files f ON f.id = m.file_id
			WHERE m.id = ? AND m.user_id = ? AND f.missing_since IS NULL AND `+cond, append([]any{a.ID, l.User(r).ID}, may...)...).Scan(&note)
		if errors.Is(err, sql.ErrNoRows) {
			return module.Refused("the person has no such highlight or bookmark")
		}
		if err != nil {
			return err
		}
		if note != "" {
			text = note + "\n" + text
		}
		// Never cut: what the person wrote would be what goes.
		if utf8.RuneCountInString(text) > mostNote || len(text) > maxNote {
			return module.Refused("the note would be too long, with what it says already: write less")
		}
		note = text
		_, err = tx.Exec(`UPDATE books_bookmarks SET note = ? WHERE id = ?`, note, a.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": a.ID, "note": note}, nil
}
