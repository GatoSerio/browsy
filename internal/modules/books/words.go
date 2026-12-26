package books

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// What a word means, from Wiktionary, in the language the person wants it
// explained in. Asked only when someone asks, and only the word is sent.

// Each Wiktionary lays its pages out its own way: these are read right.
var wiktionaries = []string{"en", "pt"}

// What those call the languages books are most often in.
var languageIn = map[string][2]string{
	"en": {"English", "Inglês"}, "pt": {"Portuguese", "Português"}, "es": {"Spanish", "Espanhol"}, "fr": {"French", "Francês"},
	"de": {"German", "Alemão"}, "it": {"Italian", "Italiano"}, "nl": {"Dutch", "Holandês"}, "ca": {"Catalan", "Catalão"},
	"gl": {"Galician", "Galego"}, "la": {"Latin", "Latim"}, "pl": {"Polish", "Polonês"}, "sv": {"Swedish", "Sueco"},
	"da": {"Danish", "Dinamarquês"}, "fi": {"Finnish", "Finlandês"}, "ro": {"Romanian", "Romeno"}, "ru": {"Russian", "Russo"},
}

type sense struct {
	Kind     string   `json:"kind"` // "Noun", as Wiktionary says it
	Meanings []string `json:"meanings"`
}

type entry struct {
	Word     string  `json:"word"`     // as it was found
	Language string  `json:"language"` // the word's, by name
	Senses   []sense `json:"senses"`
	// Base is the word this one is a form of: "casa" for "casas".
	Base string `json:"base,omitempty"`
	Page string `json:"page"` // to read more
}

const (
	maxWord     = 60
	maxPage     = 6 << 20
	maxSenses   = 8
	maxMeanings = 6
	keepWords   = 500
	keepWordFor = 24 * time.Hour
)

var errNoWord = errors.New("no such word")

type heardWord struct {
	entries []entry
	at      time.Time
}

type dictionary struct {
	mu    sync.Mutex
	known map[string]heardWord
}

func (l *library) word(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	word := strings.TrimFunc(norm1(q.Get("word")), func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsDigit(c) })
	if word == "" || len([]rune(word)) > maxWord || strings.ContainsAny(word, "#<>[]{}|/\\") {
		l.Fail(w, http.StatusBadRequest, "choose a word")
		return
	}
	in := q.Get("in")
	if !slices.Contains(wiktionaries, in) {
		l.Fail(w, http.StatusBadRequest, "there is no dictionary in that language here")
		return
	}
	on, contact, err := l.dictionary(r.Context())
	if err != nil || !on {
		if err != nil {
			l.Error(w, err)
			return
		}
		l.Fail(w, http.StatusForbidden, "an admin has turned the dictionary off")
		return
	}
	of := primary(q.Get("of")) // the book's language
	k := in + " " + of + " " + word
	l.dict.mu.Lock()
	x, ok := l.dict.known[k]
	l.dict.mu.Unlock()
	if !ok || time.Since(x.at) > keepWordFor {
		done, ok := l.asking(w, r)
		if !ok {
			return
		}
		defer done()
		es, err := lookUp(r.Context(), contact, word, of, in)
		if err != nil && !errors.Is(err, errNoWord) {
			if r.Context().Err() == nil {
				var at *url.Error // which has the word in it
				if errors.As(err, &at) {
					err = at.Err
				}
				slog.Warn("books: dictionary", "err", err)
				msg := "Wiktionary didn't answer"
				if errors.Is(err, errBusy) {
					msg = "Wiktionary takes no more questions for now"
				}
				l.Fail(w, http.StatusBadGateway, msg)
			}
			return
		}
		x = heardWord{es, time.Now()}
		l.dict.mu.Lock()
		if l.dict.known == nil || len(l.dict.known) >= keepWords {
			l.dict.known = map[string]heardWord{}
		}
		l.dict.known[k] = x
		l.dict.mu.Unlock()
	}
	if len(x.entries) == 0 {
		l.Fail(w, http.StatusNotFound, "Wiktionary doesn't have “"+word+"”")
		return
	}
	l.JSON(w, http.StatusOK, x.entries)
}

// norm1 is a text from a book on one line, without soft hyphens.
func norm1(s string) string {
	return line(strings.Map(func(r rune) rune {
		switch r {
		case '\u00ad', '\u200b':
			return -1
		case '’':
			return '\''
		}
		return r
	}, clip(s, 1000)))
}

// dictionary says whether it may be asked, and the contact to give.
func (l *library) dictionary(ctx context.Context) (on bool, contact string, err error) {
	all, err := l.places(ctx)
	for _, c := range all {
		if c.ID == dictionaryID {
			on, contact = c.On, c.Contact
		}
	}
	return on, contact, err
}

// lookUp asks for a word as it is written, and in small letters, as it may
// have started a sentence: Lisboa is a city and lisboa a lettuce, so both are
// shown. What is in the book's language wins over the rest.
func lookUp(ctx context.Context, contact, word, of, in string) ([]entry, error) {
	tries := []string{word}
	if low := strings.ToLower(word); low != word {
		tries = append(tries, low)
	}
	want := key(languageIn[of][slices.Index(wiktionaries, in)])
	var own, other []entry
	try := func(w string) error {
		es, err := askWord(ctx, contact, w, in)
		if errors.Is(err, errNoWord) {
			return nil
		}
		for _, e := range es {
			if want != "" && key(e.Language) == want {
				own = append(own, e)
			} else if len(other) < 3 {
				other = append(other, e)
			}
		}
		return err
	}
	for _, w := range tries {
		if err := try(w); err != nil {
			return nil, err
		}
	}
	// Not every plural has its page.
	if one, ok := strings.CutSuffix(tries[len(tries)-1], "s"); ok && len(own)+len(other) == 0 && len(one) > 2 {
		if err := try(one); err != nil {
			return nil, err
		}
	}
	if len(own) > 0 {
		return own, nil
	}
	if len(other) == 0 {
		return nil, errNoWord
	}
	return other, nil
}

func askWord(ctx context.Context, contact, word, in string) ([]entry, error) {
	base := strings.ReplaceAll(Sources.Wiktionary, "{lang}", in)
	v := url.Values{"action": {"parse"}, "page": {word}, "prop": {"text"}, "redirects": {"1"}, "format": {"json"}, "formatversion": {"2"},
		"disableeditsection": {"1"}, "disabletoc": {"1"}, "disablelimitreport": {"1"}}
	b, err := askAs(ctx, contact, base+"/w/api.php?"+v.Encode(), "", maxPage)
	if errors.Is(err, errBusy) { // it asks for a second's rest
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(1500 * time.Millisecond):
		}
		b, err = askAs(ctx, contact, base+"/w/api.php?"+v.Encode(), "", maxPage)
	}
	if err != nil {
		return nil, err
	}
	var x struct {
		Parse struct {
			Title string `json:"title"`
			Text  string `json:"text"`
		} `json:"parse"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &x); err != nil {
		return nil, err
	}
	switch x.Error.Code {
	case "":
	case "missingtitle", "invalidtitle", "pagecannotexist":
		return nil, errNoWord
	default:
		return nil, errors.New("Wiktionary answered " + clip(line(x.Error.Code), 50))
	}
	title := cmp.Or(line(x.Parse.Title), word)
	es, err := readEntries([]byte(x.Parse.Text))
	for i := range es {
		es[i].Word = title
		es[i].Page = "https://" + in + ".wiktionary.org/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
	}
	return es, err
}

// readEntries reads a page: a heading for each language, under it one for
// each kind of word, and in each a numbered list of meanings.
func readEntries(page []byte) ([]entry, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, err
	}
	// The languages have the highest headings of the page: h1 or h2.
	top := topHeading(doc, 0)

	var all []entry
	kind := ""
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		if depth > 200 {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			switch c.DataAtom {
			case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
				t := line(textOf(c, 0))
				if c.Data == top {
					all = append(all, entry{Language: clip(t, 60), Senses: []sense{}})
					kind = ""
				} else {
					kind = clip(t, 60)
				}
			case atom.Ol:
				if hasClass(c, "references") || len(all) == 0 {
					continue
				}
				e := &all[len(all)-1]
				s := sense{Kind: kind, Meanings: []string{}}
				for li := c.FirstChild; li != nil && len(s.Meanings) < maxMeanings; li = li.NextSibling {
					if li.DataAtom != atom.Li || hasClass(li, "mw-empty-elt") {
						continue
					}
					if t := clip(line(textOf(li, 0)), 600); key(t) != "" {
						s.Meanings = append(s.Meanings, strings.TrimRight(t, " :"))
						if e.Base == "" {
							e.Base = formOf(li, 0)
						}
						if m := formRe.FindStringSubmatch(t); e.Base == "" && m != nil {
							e.Base = m[1]
						}
					}
				}
				if len(s.Meanings) > 0 && len(e.Senses) < maxSenses {
					e.Senses = append(e.Senses, s)
				}
			case atom.Table, atom.Style, atom.Script:
			default:
				walk(c, depth+1)
			}
		}
	}
	walk(doc, 0)
	all = slices.DeleteFunc(all, func(e entry) bool { return len(e.Senses) == 0 })
	if len(all) == 0 {
		return nil, errNoWord
	}
	return all, nil
}

// formRe finds the word that this one is a form of, where the page doesn't
// mark it: "terceira pessoa do singular ... do verbo fazer".
var formRe = regexp.MustCompile(`(?i)^(?:\([^)]*\) *)?(?:plural|feminino|masculino|diminutivo|aumentativo|superlativo|particípio|gerúndio|infinitivo|(?:primeira|segunda|terceira)[ ,].*pessoa)\b.* d[eoa] (?:verbo )?([\p{L}-]{2,60})[.:;]?$`)

func topHeading(n *html.Node, depth int) string {
	best := ""
	for c := n.FirstChild; c != nil && depth <= 200; c = c.NextSibling {
		t := ""
		switch c.DataAtom {
		case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
			t = c.Data
		default:
			t = topHeading(c, depth+1)
		}
		if t != "" && (best == "" || t < best) {
			best = t
		}
	}
	return best
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, class ...string) bool {
	return slices.ContainsFunc(strings.Fields(attr(n, "class")), func(c string) bool { return slices.Contains(class, c) })
}

// textOf is what an element says, without examples, quotations, notes and
// what isn't shown.
func textOf(n *html.Node, depth int) string {
	if depth > 100 {
		return ""
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.TextNode:
			b.WriteString(c.Data)
		case c.Type != html.ElementNode:
		case slices.Contains([]atom.Atom{atom.Ul, atom.Ol, atom.Dl, atom.Style, atom.Script, atom.Table, atom.Sup, atom.Figure}, c.DataAtom),
			hasClass(c, "mw-editsection", "HQToggle", "nyms", "nyms-toggle", "maintenance-line", "noprint", "reference", "previewonly"),
			strings.Contains(strings.ReplaceAll(attr(c, "style"), " ", ""), "display:none"):
		case c.DataAtom == atom.Br:
			b.WriteByte(' ')
		default:
			b.WriteString(textOf(c, depth+1))
		}
	}
	return b.String()
}

// formOf is the word that a meaning such as "plural of casa" names.
func formOf(n *html.Node, depth int) string {
	if depth > 20 {
		return ""
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if hasClass(c, "form-of-definition-link") {
			return clip(line(textOf(c, 0)), maxWord)
		}
		if t := formOf(c, depth+1); t != "" {
			return t
		}
	}
	return ""
}
