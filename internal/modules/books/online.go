package books

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Details and covers from catalogues on the internet: see sources. Only when
// someone asks for a book, and only its title, author or ISBN is sent. The web app
// never contacts them itself: covers come through here.

// Sources are the addresses asked. Tests change them.
var Sources = struct {
	OpenLibrary, OpenLibraryCovers, Google, GoogleCovers, Apple, Audible, Goodreads, Wiktionary string

	Images string // one more place pictures may come from, for tests
}{
	OpenLibrary: "https://openlibrary.org", OpenLibraryCovers: "https://covers.openlibrary.org",
	Google: "https://www.googleapis.com", GoogleCovers: "https://books.google.com",
	Apple: "https://itunes.apple.com", Audible: "https://api.audible.{region}", Goodreads: "https://www.goodreads.com",
	Wiktionary: "https://{lang}.wiktionary.org",
}

const (
	maxAnswer = 4 << 20
	maxImage  = 8 << 20
	maxPixels = 40_000_000
	coverWide = 800 // what a cover is kept at
	coverHigh = 1200
)

// found is a book as a source describes it.
type found struct {
	Source      string   `json:"source"`
	Title       string   `json:"title"`
	Authors     []string `json:"authors"`
	Series      string   `json:"series,omitempty"`
	SeriesIndex float64  `json:"seriesIndex,omitempty"`
	Year        int      `json:"year,omitempty"`
	Language    string   `json:"language,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Description string   `json:"description,omitempty"`
	ISBN        string   `json:"isbn,omitempty"`
	Narrator    string   `json:"narrator,omitempty"`
	Cover       string   `json:"cover,omitempty"` // for coverFrom
	More        string   `json:"more,omitempty"`  // for more, when there is more to ask
}

func (f *found) tidy() {
	m := Meta{Title: f.Title, Series: f.Series, SeriesIndex: f.SeriesIndex, Year: f.Year, Language: f.Language, Publisher: f.Publisher, Description: plain(f.Description)}
	for _, a := range f.Authors {
		m.Authors = append(m.Authors, Author{Name: a})
	}
	m.tidy()
	f.Title, f.Series, f.SeriesIndex, f.Year, f.Language, f.Publisher, f.Description = m.Title, m.Series, m.SeriesIndex, m.Year, m.Language, m.Publisher, m.Description
	f.Narrator = line(f.Narrator)
	f.Authors = []string{}
	for _, a := range m.Authors {
		f.Authors = append(f.Authors, a.Name)
	}
}

// ---- asking ----

var (
	errBusy     = errors.New("too many requests: try again later")
	errRedirect = errors.New("refused a redirect")
)

// onlineHost: sources hand us on to their own file servers, and to no others.
func onlineHost(u *url.URL) bool {
	return within(u, "openlibrary.org", "archive.org", "google.com", "googleapis.com", "googleusercontent.com", "apple.com", "goodreads.com", "wiktionary.org") || imageHost(u.String())
}

var online = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !onlineHost(r.URL) {
			return fmt.Errorf("%w to %s", errRedirect, r.URL.Host)
		}
		r.Header.Del("X-Goog-Api-Key")
		return nil
	},
}

func ask(ctx context.Context, address, key string, limit int64) ([]byte, error) {
	return askAs(ctx, "", address, key, limit)
}

// askAs is ask with a contact, if not "", for whoever runs the site to reach.
func askAs(ctx context.Context, contact, address, key string, limit int64) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "Browsy (self-hosted file server; book details)")
	if contact != "" {
		r.Header.Set("User-Agent", "Browsy (self-hosted file server; "+contact+")")
	}
	if key != "" { // not in the address, which ends up in errors and logs
		r.Header.Set("X-Goog-Api-Key", key)
	}
	res, err := online.Do(r)
	var late interface{ Timeout() bool }
	if err != nil && ctx.Err() == nil && !(errors.As(err, &late) && late.Timeout()) && !errors.Is(err, errRedirect) {
		res, err = online.Do(r) // a dropped connection: once more
	}
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusTooManyRequests, res.StatusCode == http.StatusForbidden: // Apple says it so
		return nil, errBusy
	case res.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s answered %d", res.Request.URL.Host, res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("the answer is too big")
	}
	return b, err
}

func askJSON(ctx context.Context, address, key string, v any) error {
	b, err := ask(ctx, address, key, maxAnswer)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

type question struct {
	Title  string `json:"title"`
	Author string `json:"author"`
	ISBN   string `json:"isbn"`
}

// ---- Open Library ----

type olDoc struct {
	Key            string    `json:"key"`
	Title          string    `json:"title"`
	Subtitle       string    `json:"subtitle"`
	Authors        []string  `json:"author_name"`
	Year           int       `json:"first_publish_year"`
	Languages      []string  `json:"language"`
	Publishers     []string  `json:"publisher"`
	Dates          []string  `json:"publish_date"`
	Cover          int64     `json:"cover_i"`
	ISBN           []string  `json:"isbn"`
	SeriesName     oneOrMore `json:"series_name"`
	SeriesPosition oneOrMore `json:"series_position"`
	Editions       struct {
		Docs []olDoc `json:"docs"`
	} `json:"editions"`
}

// oneOrMore reads a text, a number or a list of them.
type oneOrMore []string

func (o *oneOrMore) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	for _, x := range list {
		if x != nil {
			*o = append(*o, fmt.Sprint(x))
		}
	}
	return nil
}

func first[T any](l []T) (v T) {
	if len(l) > 0 {
		v = l[0]
	}
	return v
}

const olFields = "key,title,subtitle,author_name,first_publish_year,cover_i,series_name,series_position," +
	"editions,editions.key,editions.title,editions.subtitle,editions.language,editions.publisher,editions.publish_date,editions.cover_i,editions.isbn"

func openLibrary(ctx context.Context, q question, o options) ([]found, error) {
	v := url.Values{"fields": {olFields}, "limit": {"10"}}
	if o.Lang != "" {
		v.Set("lang", o.Lang) // which edition of each book to show
	}
	var text []string
	if q.ISBN != "" {
		text = append(text, "isbn:"+q.ISBN)
	} else {
		text = append(text, q.Title, q.Author)
	}
	v.Set("q", strings.TrimSpace(strings.Join(text, " ")))
	var out struct {
		Docs []olDoc `json:"docs"`
	}
	if err := askJSON(ctx, Sources.OpenLibrary+"/search.json?"+v.Encode(), "", &out); err != nil {
		return nil, err
	}
	var all []found
	for _, d := range out.Docs {
		f := found{Title: d.Title, Authors: d.Authors, Year: d.Year,
			Series: first(d.SeriesName), ISBN: q.ISBN}
		f.SeriesIndex, _ = strconv.ParseFloat(first(d.SeriesPosition), 64)
		if workRe.MatchString(d.Key) {
			f.More = "openlibrary:" + d.Key
		}
		cover := d.Cover
		// The edition in the reader's language, or with the ISBN asked for.
		if len(d.Editions.Docs) > 0 {
			e := d.Editions.Docs[0]
			f.Title, d.Subtitle = cmp.Or(e.Title, f.Title), e.Subtitle
			f.Publisher, f.Language = first(e.Publishers), language(first(e.Languages))
			f.Year = cmp.Or(yearOf(first(e.Dates)), f.Year)
			if e.Cover > 0 {
				cover = e.Cover
			}
			for _, n := range e.ISBN {
				if f.ISBN == "" {
					f.ISBN = isbn13(n)
				}
			}
		}
		if d.Subtitle != "" {
			f.Title += ": " + d.Subtitle
		}
		if cover > 0 {
			f.Cover = "ol:" + strconv.FormatInt(cover, 10)
		}
		all = append(all, f)
	}
	return all, nil
}

var workRe = regexp.MustCompile(`^/works/OL\d{1,12}W$`)

func workDescription(ctx context.Context, work string) (string, error) {
	if !workRe.MatchString(work) {
		return "", errors.New("not a work")
	}
	var v struct {
		Description json.RawMessage `json:"description"`
	}
	if err := askJSON(ctx, Sources.OpenLibrary+work+".json", "", &v); err != nil {
		return "", err
	}
	var s string
	if json.Unmarshal(v.Description, &s) != nil {
		var o struct{ Value string }
		json.Unmarshal(v.Description, &o)
		s = o.Value
	}
	return clip(plain(unmark(s)), maxAbout), nil
}

var (
	noteRe = regexp.MustCompile(`(?m)^\s*(\[[^\]\n]*\]:.*|[-*_]{3,})\s*$`) // [1]: http://…, and rules
	fromRe = regexp.MustCompile(`(?i)\(\[source\][^)\n]*\)+`)              // ([source][1])
	linkRe = regexp.MustCompile(`\[([^\]\n]*)\](\([^)\n]*\)|\[[^\]\n]*\])`)
	markRe = regexp.MustCompile(`\*{1,3}|_{2,3}`)
)

// unmark is Open Library's Markdown as text.
func unmark(s string) string {
	s = strings.ReplaceAll(clip(s, 4*maxAbout), "\r\n", "\n")
	s = fromRe.ReplaceAllString(noteRe.ReplaceAllString(s, ""), "")
	return markRe.ReplaceAllString(linkRe.ReplaceAllString(s, "$1"), "")
}

// ---- Google Books ----

func google(ctx context.Context, q question, o options) ([]found, error) {
	search := func(text string) ([]found, error) {
		var out struct {
			Items []struct {
				ID   string `json:"id"`
				Info struct {
					Title       string   `json:"title"`
					Subtitle    string   `json:"subtitle"`
					Authors     []string `json:"authors"`
					Publisher   string   `json:"publisher"`
					Date        string   `json:"publishedDate"`
					Description string   `json:"description"`
					IDs         []struct {
						ID string `json:"identifier"`
					} `json:"industryIdentifiers"`
					Language string            `json:"language"`
					Images   map[string]string `json:"imageLinks"`
				} `json:"volumeInfo"`
			} `json:"items"`
		}
		v := url.Values{"q": {text}, "maxResults": {"10"}, "printType": {"books"}}
		if err := askJSON(ctx, Sources.Google+"/books/v1/volumes?"+v.Encode(), o.Key, &out); err != nil {
			return nil, err
		}
		var all []found
		for _, x := range out.Items {
			i := x.Info
			f := found{Title: i.Title, Authors: i.Authors, Publisher: i.Publisher, Year: yearOf(i.Date),
				Description: i.Description, Language: language(i.Language)}
			if i.Subtitle != "" {
				f.Title += ": " + i.Subtitle
			}
			for _, n := range i.IDs {
				if f.ISBN == "" {
					f.ISBN = isbn13(n.ID)
				}
			}
			if len(i.Images) > 0 && volumeRe.MatchString(x.ID) {
				f.Cover = "gb:" + x.ID
			}
			all = append(all, f)
		}
		return all, nil
	}
	if q.ISBN != "" {
		return search("isbn:" + q.ISBN)
	}
	quoted := func(what, s string) string {
		if s = strings.TrimSpace(strings.ReplaceAll(s, `"`, " ")); s == "" {
			return ""
		}
		return what + `:"` + s + `"`
	}
	all, err := search(strings.TrimSpace(quoted("intitle", q.Title) + " " + quoted("inauthor", q.Author)))
	if err == nil && len(all) == 0 {
		all, err = search(strings.TrimSpace(q.Title + " " + q.Author))
	}
	return all, err
}

// ---- both ----

// language is a language's two-letter code: libraries use three.
func language(s string) string {
	s = strings.ToLower(line(s))
	s = s[strings.LastIndex(s, "/")+1:]
	if two, ok := threeLetters[s]; ok {
		return two
	}
	if two, ok := languageNames[strings.TrimSpace(strings.SplitN(strings.ReplaceAll(s, "_", " "), ";", 2)[0])]; ok {
		return two
	}
	return s
}

var languageNames = map[string]string{
	"portuguese": "pt", "brazilian portuguese": "pt-br", "english": "en", "spanish": "es", "castilian": "es", "spanish; castilian": "es", "french": "fr", "german": "de",
	"italian": "it", "dutch": "nl", "catalan": "ca", "galician": "gl", "latin": "la", "greek": "el", "russian": "ru", "ukrainian": "uk",
	"polish": "pl", "czech": "cs", "romanian": "ro", "hungarian": "hu", "finnish": "fi", "swedish": "sv", "norwegian": "no", "danish": "da",
	"turkish": "tr", "arabic": "ar", "hebrew": "he", "hindi": "hi", "chinese": "zh", "mandarin chinese": "zh", "japanese": "ja", "korean": "ko",
}

var threeLetters = map[string]string{
	"por": "pt", "eng": "en", "spa": "es", "fre": "fr", "fra": "fr", "ger": "de", "deu": "de", "ita": "it", "dut": "nl", "nld": "nl",
	"cat": "ca", "glg": "gl", "baq": "eu", "eus": "eu", "lat": "la", "gre": "el", "ell": "el", "rus": "ru", "ukr": "uk", "pol": "pl",
	"cze": "cs", "ces": "cs", "slo": "sk", "slk": "sk", "slv": "sl", "hrv": "hr", "srp": "sr", "bul": "bg", "rum": "ro", "ron": "ro",
	"hun": "hu", "fin": "fi", "swe": "sv", "nor": "no", "dan": "da", "ice": "is", "isl": "is", "est": "et", "lav": "lv", "lit": "lt",
	"tur": "tr", "ara": "ar", "heb": "he", "per": "fa", "fas": "fa", "hin": "hi", "chi": "zh", "zho": "zh", "jpn": "ja", "kor": "ko",
	"vie": "vi", "tha": "th", "ind": "id", "may": "ms", "msa": "ms", "gle": "ga", "wel": "cy", "cym": "cy", "und": "", "mul": "",
}

type unanswered struct {
	Source string `json:"source"`
	Busy   bool   `json:"busy"`
	Key    bool   `json:"key"` // a key of our own would help
}

// lookup asks the sources at once; one that fails only leaves its own out.
func lookup(ctx context.Context, q question, lang string, audio bool, from []chosen) ([]found, []unanswered) {
	answers := make([][]found, len(from))
	errs := make([]error, len(from))
	var wg sync.WaitGroup
	for i, s := range from {
		wg.Go(func() {
			answers[i], errs[i] = s.ask(ctx, q, options{Lang: lang, Audio: audio, Region: s.Region, Key: s.Key})
		})
	}
	wg.Wait()
	all, failed := []found{}, []unanswered{}
	for i, s := range from {
		if errs[i] != nil {
			slog.Warn("books: details online", "source", s.Name, "err", errs[i])
			failed = append(failed, unanswered{s.Name, errors.Is(errs[i], errBusy), s.source.Key && s.Key == ""})
		}
		for _, f := range answers[i] {
			f.Source = s.Name
			f.tidy()
			if f.Title != "" {
				all = append(all, f)
			}
		}
	}
	// The likeliest first: title and author alike, the book's language, and
	// the most to say.
	title, author := key2(q.Title), key(q.Author)
	points := func(f found) (n int) {
		if t := key2(f.Title); title != "" && t == title {
			n += 8
		} else if title != "" && (strings.HasPrefix(t, title) || strings.HasPrefix(title, t)) {
			n += 4
		}
		if author != "" && slices.ContainsFunc(f.Authors, func(a string) bool { return key(a) == author }) {
			n += 6
		}
		if lang != "" && f.Language != "" {
			if primary(f.Language) == lang {
				n += 3
			} else {
				n -= 2
			}
		}
		if f.Narrator != "" { // an audiobook
			if audio {
				n += 3
			} else {
				n -= 3
			}
		}
		for _, has := range []bool{f.Cover != "", f.Description != "" || f.More != "", f.ISBN != "", f.Publisher != ""} {
			if has {
				n++
			}
		}
		return n
	}
	slices.SortStableFunc(all, func(a, b found) int { return points(b) - points(a) })
	return all, failed
}

// key2 is a title to compare: without its subtitle.
func key2(title string) string {
	if t, _, ok := strings.Cut(title, ":"); ok && key(t) != "" {
		title = t
	}
	return key(title)
}

func primary(lang string) string {
	l, _, _ := strings.Cut(strings.ReplaceAll(lang, "_", "-"), "-")
	return language(l)
}

// ---- covers ----

var (
	volumeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	numberRe = regexp.MustCompile(`^\d{1,15}$`)
	errCover = errors.New("no such cover")
)

// coverFrom fetches a cover one of the sources offered.
func coverFrom(ctx context.Context, id string, large bool) ([]byte, error) {
	src, n, _ := strings.Cut(id, ":")
	switch {
	case src == "ol" && numberRe.MatchString(n):
		size := "M"
		if large {
			size = "L"
		}
		return ask(ctx, Sources.OpenLibraryCovers+"/b/id/"+n+"-"+size+".jpg", "", maxImage)
	case src == "at" && imageHost(n):
		return ask(ctx, n, "", maxImage)
	case src == "gb" && volumeRe.MatchString(n):
		v := url.Values{"id": {n}, "printsec": {"frontcover"}, "img": {"1"}, "zoom": {"1"}, "source": {"gbs_api"}}
		if large {
			v.Set("fife", "w800")
		}
		return ask(ctx, Sources.GoogleCovers+"/books/content?"+v.Encode(), "", maxImage)
	}
	return nil, errCover
}

// asCover makes a picture from elsewhere into a JPEG of our own, not bigger
// than a cover needs.
func asCover(b []byte) ([]byte, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if c.Width < 20 || c.Height < 20 || c.Width*c.Height > maxPixels { // 1×1 stands for "none"
		return nil, errCover
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	scale := min(1, coverWide/float64(c.Width), coverHigh/float64(c.Height))
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(c.Width)*scale)), max(1, int(float64(c.Height)*scale))))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85})
	return buf.Bytes(), err
}

// ---- API ----

// editable is find for changes: it answers unless the person may make them.
func (l *library) editable(w http.ResponseWriter, r *http.Request) (*bookDetail, bool) {
	b, ok := l.find(w, r)
	if ok && !b.CanEdit {
		l.Fail(w, http.StatusForbidden, "only people who can change the book's files can change its details")
		return nil, false
	}
	return b, ok
}

// asking keeps a few questions going at a time, and answers if it can't.
func (l *library) asking(w http.ResponseWriter, r *http.Request) (done func(), ok bool) {
	select {
	case l.asks <- struct{}{}:
		return func() { <-l.asks }, true
	case <-r.Context().Done():
	case <-time.After(20 * time.Second):
		l.Fail(w, http.StatusServiceUnavailable, "too many people are searching, try again in a moment")
	}
	return nil, false
}

func (l *library) lookup(w http.ResponseWriter, r *http.Request) {
	b, ok := l.editable(w, r)
	if !ok {
		return
	}
	var q question
	if !l.Read(w, r, &q) {
		return
	}
	typed := strings.TrimSpace(q.ISBN)
	q.Title, q.Author, q.ISBN = clip(line(q.Title), 200), clip(line(q.Author), 200), isbn13(q.ISBN)
	if typed != "" && q.ISBN == "" {
		l.Fail(w, http.StatusBadRequest, "that ISBN isn't right: check its digits")
		return
	}
	if q.ISBN == "" && key(q.Title+q.Author) == "" {
		l.Fail(w, http.StatusBadRequest, "type a title, an author or an ISBN")
		return
	}
	done, ok := l.asking(w, r)
	if !ok {
		return
	}
	defer done()
	from, err := l.sources(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	from = slices.DeleteFunc(from, func(s chosen) bool { return !s.On })
	audio := !slices.ContainsFunc(b.Files, func(f fileInfo) bool { return f.Format != "m4b" })
	all, failed := lookup(r.Context(), q, primary(b.Language), audio, from)
	l.JSON(w, http.StatusOK, map[string]any{"results": all, "failed": failed})
}

// lookupCover shows a cover on offer.
func (l *library) lookupCover(w http.ResponseWriter, r *http.Request) {
	done, ok := l.asking(w, r)
	if !ok {
		return
	}
	defer done()
	b, err := coverFrom(r.Context(), r.URL.Query().Get("id"), false)
	if err == nil {
		b, err = asCover(b)
	}
	if err != nil {
		l.Fail(w, http.StatusNotFound, "no cover")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(b)
}

// ownCover is the picture chosen for a book, if one was.
func (l *library) ownCover(ctx context.Context, book int64) ([]byte, error) {
	var b []byte
	err := l.DB().QueryRowContext(ctx, `SELECT jpeg FROM books_covers WHERE book_id = ?`, book).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return b, err
}

// showCover answers with a book's picture: the chosen one, or its file's.
func (l *library) showCover(w http.ResponseWriter, r *http.Request, b *bookDetail) {
	if b.Cover != 0 {
		jpg, err := l.ownCover(r.Context(), b.ID)
		if err != nil {
			l.Error(w, err)
			return
		}
		if jpg != nil {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("ETag", fmt.Sprintf(`"c%d"`, b.Cover))
			w.Header().Set("Cache-Control", "private, max-age=300")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(jpg))
			return
		}
	}
	if len(b.Files) == 0 {
		l.Fail(w, http.StatusNotFound, "no cover")
		return
	}
	l.Thumb(w, r, b.Files[0].Disk, b.Files[0].Path)
}

func (l *library) bookCover(w http.ResponseWriter, r *http.Request) {
	b, err := l.load(r, idParam(r, "id"))
	if err != nil {
		l.Fail(w, http.StatusNotFound, "no such book")
		return
	}
	l.showCover(w, r, b)
}
