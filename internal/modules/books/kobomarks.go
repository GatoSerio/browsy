package books

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/pgaskin/kepubify/v4/kepub"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// A Kobo opens a book at one of the marks that kepubify put in its text,
// about one to a sentence. With only a percentage it opens the first page.
// So a place in Browsy's reader, so many characters into a chapter, is sent
// as the mark there.

// koboMark is one mark, and how much of the chapter's text comes before it.
type koboMark struct {
	ID   string `json:"id"`
	From int    `json:"from"` // characters, as the reader counts them (web/src/lib/bookText.ts)
}

type koboMarks struct {
	Length int        `json:"length"`
	Marks  []koboMark `json:"marks"`
}

// at is the mark that holds a part of the chapter. nil: it has none.
func (m *koboMarks) at(frac float64) *koboMark {
	if len(m.Marks) == 0 {
		return nil
	}
	to, i := int(math.Round(frac*float64(m.Length))), 0
	for to > 0 && i+1 < len(m.Marks) && m.Marks[i+1].From <= to {
		i++
	}
	return &m.Marks[i]
}

// frac is how far into the chapter a mark is.
func (m *koboMarks) frac(id string) (float64, bool) {
	for _, x := range m.Marks {
		if x.ID == id && m.Length > 0 {
			return float64(x.From) / float64(m.Length), true
		}
	}
	return 0, false
}

// koboMarksCommand is the process: a chapter on stdin, its marks on stdout.
func koboMarksCommand() error {
	if _, err := limited(3); err != nil {
		return err
	}
	m, err := marksOf(os.Stdin)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(m)
}

func marksOf(r io.Reader) (*koboMarks, error) {
	pr, pw := io.Pipe()
	defer pr.Close()
	go func() { pw.CloseWithError(kepub.NewConverter().TransformContent(pw, r)) }()
	doc, err := html.Parse(pr)
	if err != nil {
		return nil, err
	}
	m := &koboMarks{Marks: []koboMark{}}
	var walk func(n *html.Node, in string, depth int)
	walk = func(n *html.Node, in string, depth int) {
		if depth > 2000 {
			return
		}
		mark := func() {
			if in != "" && (len(m.Marks) == 0 || m.Marks[len(m.Marks)-1].ID != in) {
				m.Marks = append(m.Marks, koboMark{in, m.Length})
			}
		}
		switch n.Type {
		case html.TextNode:
			if strings.TrimSpace(n.Data) != "" {
				mark()
				for _, c := range n.Data {
					m.Length += utf16.RuneLen(c)
				}
			}
			return
		case html.ElementNode:
			switch n.DataAtom {
			case atom.Head, atom.Script, atom.Style, atom.Video, atom.Audio:
				return
			case atom.Img:
				mark()
				return
			case atom.Span:
				var class, id string
				for _, a := range n.Attr {
					switch a.Key {
					case "class":
						class = a.Val
					case "id":
						id = a.Val
					}
				}
				if class == "koboSpan" && id != "" {
					in = id
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, in, depth+1)
		}
	}
	walk(doc, "", 0)
	return m, nil
}

// asBook opens a file as an EPUB.
func (l *library) asBook(ctx context.Context, f *fileInfo) (*os.File, error) {
	src, err := l.Open(f.Disk, f.Path)
	if err != nil || !isKindle(f.Format) {
		return src, err
	}
	defer src.Close()
	return l.unmobi(ctx, src)
}

// marksIn finds the marks of a chapter, as in the copy a Kobo gets.
func (l *library) marksIn(ctx context.Context, epub *os.File, c chapter) (*koboMarks, error) {
	size, err := epub.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	z, err := ziplimit.NewReader(epub, size)
	if err != nil {
		return nil, err
	}
	for _, f := range z.File {
		if strings.EqualFold(f.Name, "META-INF/rights.xml") {
			return nil, errDRM // it went without marks
		}
	}
	in, err := zipFile(z, c.path)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	dir, err := l.CacheDir()
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, "chapter-*")
	if err != nil {
		return nil, err
	}
	defer tmp.Close()
	os.Remove(tmp.Name())
	const most = 32 << 20
	if n, err := io.Copy(tmp, io.LimitReader(in, most+1)); err != nil {
		return nil, err
	} else if n > most {
		return nil, errors.New("the chapter is too long")
	}
	out, err := l.convert(ctx, "kobomarks", tmp)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var m koboMarks
	return &m, json.NewDecoder(out).Decode(&m)
}

const standsFinished = "finished"

func standsAt(at int64, mark string) string { return strconv.FormatInt(at, 10) + " " + mark }

// koboPlace is a place as a Kobo is told of it, and as it is noted here.
// nil: it can't be said in a way that Kobos understand.
func (l *library) koboPlace(ctx context.Context, uuid string, f *fileInfo) (object, string, error) {
	p := f.Place
	when := koboTime(time.UnixMilli(p.Updated))
	status, stands := "Reading", standsFinished
	at := object{"LastModified": when, "ProgressPercent": 100}
	if p.Finished {
		status = "Finished"
	} else {
		epub, err := l.asBook(ctx, f)
		if err != nil {
			return nil, "", err
		}
		defer epub.Close()
		cs, err := chaptersOf(epub)
		if err != nil {
			return nil, "", err
		}
		if p.At < 0 || p.At >= int64(len(cs)) {
			return nil, "", nil
		}
		c := cs[p.At]
		m, err := l.marksIn(ctx, epub, c)
		if err != nil {
			return nil, "", err
		}
		mark := m.at(p.Frac)
		if mark == nil {
			return nil, "", nil
		}
		at["ProgressPercent"] = min(99, max(1, int(math.Round(p.Progress*100))))
		at["ContentSourceProgressPercent"] = int(math.Round(p.Frac * 100))
		at["Location"] = object{"Value": mark.ID, "Type": "KoboSpan", "Source": c.path}
		stands = standsAt(p.At, mark.ID)
	}
	return object{
		"EntitlementId":     uuid,
		"Created":           when,
		"LastModified":      when,
		"PriorityTimestamp": when,
		"StatusInfo":        object{"LastModified": when, "Status": status, "TimesStartedReading": 1},
		"Statistics":        object{"LastModified": when},
		"CurrentBookmark":   at,
	}, stands, nil
}

const koboPlacesOnce = 40 // in one answer: each takes a moment to find

// koboPlaces adds to news the places the Kobo doesn't know, read on in
// Browsy or on another Kobo. It gives the number the answer goes by now.
func (l *library) koboPlaces(r *http.Request, k *kobo, had, seq int64, news []any) ([]any, int64, bool, error) {
	_, _, books, err := l.koboWants(r)
	if err != nil {
		return nil, 0, false, err
	}
	place := map[int64]*fileInfo{}
	for _, b := range books {
		if i := asEPUB(b.Files); i >= 0 && b.Files[i].Place != nil && (b.Files[i].Place.Finished || b.Files[i].Place.Progress > 0) {
			place[b.ID] = &b.Files[i]
		}
	}
	items, err := l.koboItems(r.Context(), k)
	if err != nil {
		return nil, 0, false, err
	}
	// Those told of in this same answer take their place with them.
	in := map[string]object{}
	for _, n := range news {
		for _, v := range n.(object) {
			if e, ok := v.(object)["BookEntitlement"].(object); ok && e["IsRemoved"] == false {
				in[e["Id"].(string)] = v.(object)
			}
		}
	}
	type change struct {
		x      *koboItem
		at     int64
		stands string // "": nothing to send
	}
	var changes []change
	sending, more := 0, false
	for _, x := range items {
		f := place[x.of]
		if x.shelf || x.state != koboThere || f == nil || f.Place.Updated <= x.place && x.placeSeq <= had {
			continue
		}
		if len(changes) == koboPlacesOnce {
			more = sending > 0
			break
		}
		state, stands, err := l.koboPlace(r.Context(), x.uuid, f)
		if r.Context().Err() != nil {
			return nil, 0, false, r.Context().Err()
		}
		if err != nil {
			slog.Warn("books: a place wasn't sent to a Kobo", "book", x.of, "err", err)
		}
		if x.placeSeq <= had && (x.sent == "" && stands == x.stands || x.sent != "" && stands == x.sent) {
			stands = "" // it is there already
		}
		changes = append(changes, change{x, f.Place.Updated, stands})
		if stands == "" {
			continue
		}
		sending++
		if e := in[x.uuid]; e != nil {
			e["ReadingState"] = state
		} else {
			news = append(news, object{"ChangedReadingState": object{"ReadingState": state}})
		}
	}
	if len(changes) == 0 {
		return news, seq, false, nil
	}
	tx, err := l.DB().BeginTx(r.Context(), nil)
	if err != nil {
		return nil, 0, false, err
	}
	defer tx.Rollback()
	if sending > 0 {
		if err := tx.QueryRow(`UPDATE books_kobos SET seq = seq + 1 WHERE id = ? RETURNING seq`, k.id).Scan(&seq); err != nil {
			return nil, 0, false, err
		}
	}
	for _, c := range changes {
		if c.stands == "" {
			_, err = tx.Exec(`UPDATE books_kobo_items SET place = ?, place_seq = 0 WHERE id = ?`, c.at, c.x.id)
		} else {
			_, err = tx.Exec(`UPDATE books_kobo_items SET place = ?, place_seq = ?, sent = ? WHERE id = ?`, c.at, seq, c.stands, c.x.id)
		}
		if err != nil {
			return nil, 0, false, err
		}
	}
	return news, seq, more, tx.Commit()
}
