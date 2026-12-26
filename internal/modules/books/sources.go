package books

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

// source is a place that knows about books. Admins choose which are asked.
type source struct {
	ID, Name string
	On       bool     // unless an admin says otherwise
	Region   string   // the usual one, where it has several
	Regions  []string // to choose from; none = any two-letter country
	Key      bool     // takes a key
	Contact  bool     // is kinder to programs that give a contact
	ask      func(ctx context.Context, q question, o options) ([]found, error)
}

type options struct {
	Lang   string // the book's, in two letters
	Audio  bool   // it is only an audiobook
	Region string
	Key    string
}

var sources = []source{
	{ID: "openlibrary", Name: "Open Library", On: true, ask: openLibrary},
	{ID: "google", Name: "Google Books", On: true, Key: true, ask: google},
	{ID: "goodreads", Name: "Goodreads", ask: goodreads},
	{ID: "apple", Name: "Apple Books", Region: "us", ask: apple},
	{ID: "audible", Name: "Audible", Region: "com", Regions: []string{"com", "co.uk", "es", "fr", "de", "it", "ca", "com.au", "com.br", "in", "co.jp"}, ask: audible},
	// Not for details: what a word means (words.go).
	{ID: dictionaryID, Name: "Wiktionary", On: true, Contact: true},
}

const dictionaryID = "wiktionary"

func sourceName(id string) string {
	for _, s := range sources {
		if s.ID == id {
			return s.Name
		}
	}
	return id
}

// chosen is how a source is set up here. Its key never leaves the server.
type chosen struct {
	source
	On                   bool
	Region, Key, Contact string
}

// sources are those that know about books.
func (l *library) sources(ctx context.Context) ([]chosen, error) {
	all, err := l.places(ctx)
	return slices.DeleteFunc(all, func(c chosen) bool { return c.ask == nil }), err
}

// places are all that may be asked something.
func (l *library) places(ctx context.Context) ([]chosen, error) {
	rows, err := l.DB().QueryContext(ctx, `SELECT name, value FROM books_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	set := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		set[k] = v
	}
	var out []chosen
	for _, s := range sources {
		c := chosen{source: s, On: s.On, Region: cmp.Or(set[s.ID+"_region"], s.Region), Key: set[s.ID+"_key"], Contact: set[s.ID+"_contact"]}
		if v, ok := set[s.ID+"_on"]; ok {
			c.On = v == "1"
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// lookupSources names those that would be asked, to say so before.
func (l *library) lookupSources(w http.ResponseWriter, r *http.Request) {
	all, err := l.sources(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	names := []string{}
	for _, s := range all {
		if s.On {
			names = append(names, s.Name)
		}
	}
	l.JSON(w, http.StatusOK, names)
}

type sourceInfo struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	On       bool     `json:"on"`
	Region   string   `json:"region,omitempty"`
	Regions  []string `json:"regions,omitempty"`
	TakesKey bool     `json:"takesKey,omitempty"`
	HasKey   bool     `json:"hasKey,omitempty"`

	TakesContact bool   `json:"takesContact,omitempty"`
	Contact      string `json:"contact,omitempty"`
}

func (l *library) settingsGet(w http.ResponseWriter, r *http.Request) {
	all, err := l.places(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	out := []sourceInfo{}
	for _, s := range all {
		out = append(out, sourceInfo{s.ID, s.Name, s.On, s.Region, s.Regions, s.source.Key, s.Key != "", s.source.Contact, s.Contact})
	}
	l.JSON(w, http.StatusOK, out)
}

// isContact: a web or e-mail address that fits in a comment of a header.
func isContact(s string) bool {
	if len(s) > 200 || strings.ContainsFunc(s, func(c rune) bool { return c <= ' ' || c > '~' || strings.ContainsRune(`()<>\";,`, c) }) {
		return false
	}
	if u, err := url.Parse(s); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
		return u.Host != "" && u.User == nil
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s
}

var countryRe = regexp.MustCompile(`^[a-z]{2}$`)

// settingsPut changes one source; what is left out stays.
func (l *library) settingsPut(w http.ResponseWriter, r *http.Request) {
	i := slices.IndexFunc(sources, func(s source) bool { return s.ID == chi.URLParam(r, "source") })
	if i < 0 {
		l.Fail(w, http.StatusNotFound, "no such source")
		return
	}
	s := sources[i]
	var req struct {
		On                   *bool
		Region, Key, Contact *string
	}
	if !l.Read(w, r, &req) {
		return
	}
	set := map[string]string{}
	did := map[string]any{"source": s.Name}
	if req.On != nil {
		set["on"] = "0"
		if *req.On {
			set["on"] = "1"
		}
		did["on"] = *req.On
	}
	if req.Region != nil {
		v := strings.ToLower(strings.TrimSpace(*req.Region))
		if s.Region == "" || len(s.Regions) > 0 && !slices.Contains(s.Regions, v) || len(s.Regions) == 0 && !countryRe.MatchString(v) {
			l.Fail(w, http.StatusBadRequest, "no such country: use its two letters, such as pt")
			return
		}
		set["region"], did["region"] = v, v
	}
	if req.Key != nil {
		v := strings.TrimSpace(*req.Key)
		if !s.Key || len(v) > 200 || strings.ContainsFunc(v, func(c rune) bool { return c <= ' ' || c > '~' }) {
			l.Fail(w, http.StatusBadRequest, "that doesn't look like a key")
			return
		}
		set["key"], did["key"] = v, v != ""
	}
	if req.Contact != nil {
		v := strings.TrimSpace(*req.Contact)
		if !s.Contact || v != "" && !isContact(v) {
			l.Fail(w, http.StatusBadRequest, "give a web address that starts with https://, or an e-mail address")
			return
		}
		set["contact"], did["contact"] = v, v != ""
	}
	for k, v := range set {
		if _, err := l.DB().ExecContext(r.Context(), `INSERT INTO books_settings(name, value) VALUES (?, ?) ON CONFLICT(name) DO UPDATE SET value = excluded.value`, s.ID+"_"+k, v); err != nil {
			l.Error(w, err)
			return
		}
	}
	l.Audit(r, "books_settings_changed", "", "", did)
	l.settingsGet(w, r)
}

// ---- Apple Books ----

func apple(ctx context.Context, q question, o options) ([]found, error) {
	v := url.Values{"country": {o.Region}, "limit": {"10"}}
	at := "/search"
	if q.ISBN != "" {
		at = "/lookup"
		v.Set("isbn", q.ISBN)
	} else {
		v.Set("term", strings.TrimSpace(q.Title+" "+q.Author))
		v.Set("media", "ebook")
		if o.Audio {
			v.Set("media", "audiobook")
		}
	}
	var out struct {
		Results []struct {
			Track       string `json:"trackName"`
			Collection  string `json:"collectionName"` // an audiobook's title
			Artist      string `json:"artistName"`
			Date        string `json:"releaseDate"`
			Description string `json:"description"`
			Art         string `json:"artworkUrl100"`
		} `json:"results"`
	}
	if err := askJSON(ctx, Sources.Apple+at+"?"+v.Encode(), "", &out); err != nil {
		return nil, err
	}
	var all []found
	for _, x := range out.Results {
		f := found{Title: cmp.Or(x.Track, x.Collection), Year: yearOf(x.Date), Description: html.UnescapeString(x.Description), ISBN: q.ISBN, // escaped twice
			Cover: imageID(strings.Replace(x.Art, "/100x100bb.", "/1200x1200bb.", 1))}
		for _, a := range splitAuthors(x.Artist, true) {
			f.Authors = append(f.Authors, a.Name)
		}
		all = append(all, f)
	}
	return all, nil
}

// ---- Audible ----

type nameOnly struct {
	Name string `json:"name"`
}

func namesOf(l []nameOnly) (out []string) {
	for _, n := range l {
		out = append(out, n.Name)
	}
	return out
}

// "Ana Silva - translator" is listed with the authors.
var roleRe = regexp.MustCompile(`\s[-–]\s[a-z][a-z /]*$`)

// audible asks by title and author always: its books have no ISBN to ask by.
func audible(ctx context.Context, q question, o options) ([]found, error) {
	if q.Title == "" && q.Author == "" {
		return nil, nil
	}
	v := url.Values{"num_results": {"10"}, "products_sort_by": {"Relevance"}, "image_sizes": {"500,1024"},
		"response_groups": {"contributors,media,product_attrs,product_desc,product_extended_attrs,series"}}
	if q.Title != "" {
		v.Set("title", q.Title)
	}
	if q.Author != "" {
		v.Set("author", q.Author)
	}
	var out struct {
		Products []struct {
			Title     string     `json:"title"`
			Subtitle  string     `json:"subtitle"`
			Authors   []nameOnly `json:"authors"`
			Narrators []nameOnly `json:"narrators"`
			Publisher string     `json:"publisher_name"`
			Summary   string     `json:"publisher_summary"`
			Date      string     `json:"release_date"`
			Language  string     `json:"language"`
			Series    []struct {
				Title    string `json:"title"`
				Sequence string `json:"sequence"`
			} `json:"series"`
			Images map[string]string `json:"product_images"`
		} `json:"products"`
	}
	if err := askJSON(ctx, strings.Replace(Sources.Audible, "{region}", o.Region, 1)+"/1.0/catalog/products?"+v.Encode(), "", &out); err != nil {
		return nil, err
	}
	var all []found
	for _, x := range out.Products {
		f := found{Title: x.Title, Narrator: strings.Join(namesOf(x.Narrators), ", "), Publisher: x.Publisher,
			Description: x.Summary, Year: yearOf(x.Date), Language: language(x.Language), Cover: imageID(cmp.Or(x.Images["1024"], x.Images["500"]))}
		for _, a := range namesOf(x.Authors) {
			if !roleRe.MatchString(a) {
				f.Authors = append(f.Authors, a)
			}
		}
		if x.Subtitle != "" {
			f.Title += ": " + x.Subtitle
		}
		if len(x.Series) > 0 {
			f.Series = x.Series[0].Title
			f.SeriesIndex, _ = strconv.ParseFloat(x.Series[0].Sequence, 64)
		}
		all = append(all, f)
	}
	return all, nil
}

// ---- Goodreads ----

// Goodreads gives no access to programs, so this reads what its site shows:
// one request for a search, or two, and one for the book that gets chosen. Its terms
// don't allow robots, which is why it is off until an admin turns it on. If
// it refuses us, that is its answer.

var goodreadsRe = regexp.MustCompile(`^\d{1,12}$`)

func goodreads(ctx context.Context, q question, _ options) ([]found, error) {
	if q.ISBN != "" || q.Title == "" || q.Author == "" {
		return goodreadsSearch(ctx, q, cmp.Or(q.ISBN, q.Title, q.Author))
	}
	// It looks for the words in titles, where an author's name finds books
	// about the book. So the title alone, unless that finds other people's.
	all, err := goodreadsSearch(ctx, q, q.Title)
	author := key(q.Author)
	if err != nil || slices.ContainsFunc(all, func(f found) bool {
		return slices.ContainsFunc(f.Authors, func(a string) bool { return key(a) == author })
	}) {
		return all, err
	}
	both, err := goodreadsSearch(ctx, q, q.Title+" "+q.Author)
	return append(both, all...), err
}

func goodreadsSearch(ctx context.Context, q question, text string) ([]found, error) {
	var out []struct {
		ID     string `json:"bookId"`
		Title  string `json:"title"`
		Image  string `json:"imageUrl"`
		Author struct {
			Name string `json:"name"`
		} `json:"author"`
	}
	if err := askJSON(ctx, Sources.Goodreads+"/book/auto_complete?"+url.Values{"format": {"json"}, "q": {text}}.Encode(), "", &out); err != nil {
		return nil, err
	}
	var all []found
	for _, x := range out {
		f := found{Title: x.Title, Authors: []string{x.Author.Name}, ISBN: q.ISBN, Cover: imageID(fullImage(x.Image))}
		f.seriesInTitle()
		if goodreadsRe.MatchString(x.ID) {
			f.More = "goodreads:" + x.ID
		}
		all = append(all, f)
	}
	return all, nil
}

// "The Fellowship of the Ring (The Lord of the Rings, #1)"
var titleSeriesRe = regexp.MustCompile(`^(.+?)\s*\(([^()]+?),?\s+#(\d+(?:\.\d+)?)\)$`)

func (f *found) seriesInTitle() {
	if m := titleSeriesRe.FindStringSubmatch(strings.TrimSpace(f.Title)); m != nil {
		f.Title, f.Series = m[1], m[2]
		f.SeriesIndex, _ = strconv.ParseFloat(m[3], 64)
	}
}

// "….jpg" from "…._SX50_.jpg": Amazon's pictures say their size so.
var imageSizeRe = regexp.MustCompile(`\._[A-Za-z0-9_,]+_\.(jpg|png)$`)

func fullImage(u string) string {
	if strings.Contains(u, "/nophoto/") {
		return ""
	}
	return imageSizeRe.ReplaceAllString(u, ".$1")
}

var nextDataRe = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__"[^>]*>(.*?)</script>`)

func goodreadsBook(ctx context.Context, id string) (found, error) {
	b, err := ask(ctx, Sources.Goodreads+"/book/show/"+id, "", maxAnswer)
	if err != nil {
		return found{}, err
	}
	m := nextDataRe.FindSubmatch(b)
	if m == nil {
		return found{}, errors.New("Goodreads' page has changed, or it wants a person")
	}
	var page struct {
		Props struct {
			PageProps struct {
				State map[string]json.RawMessage `json:"apolloState"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(m[1], &page); err != nil {
		return found{}, err
	}
	state := page.Props.PageProps.State
	type ref struct {
		Ref string `json:"__ref"`
	}
	type edge struct {
		Role string `json:"role"`
		Node ref    `json:"node"`
	}
	type book struct {
		LegacyID    json.Number `json:"legacyId"`
		Title       string      `json:"title"`
		Description string      `json:"description"`
		Image       string      `json:"imageUrl"`
		First       edge        `json:"primaryContributorEdge"`
		Others      []edge      `json:"secondaryContributorEdges"`
		Series      []struct {
			Position string `json:"userPosition"`
			Series   ref    `json:"series"`
		} `json:"bookSeries"`
		Details struct {
			Time      float64 `json:"publicationTime"` // milliseconds
			Publisher string  `json:"publisher"`
			ISBN      string  `json:"isbn"`
			ISBN13    string  `json:"isbn13"`
			Language  struct {
				Name string `json:"name"`
			} `json:"language"`
		} `json:"details"`
	}
	for k, raw := range state {
		var x book
		if !strings.HasPrefix(k, "Book:") || json.Unmarshal(raw, &x) != nil || x.LegacyID.String() != id || x.Title == "" {
			continue // others are only mentioned
		}
		f := found{Title: x.Title, Description: x.Description, Publisher: x.Details.Publisher, Language: language(x.Details.Language.Name),
			ISBN: cmp.Or(isbn13(x.Details.ISBN13), isbn13(x.Details.ISBN)), Cover: imageID(fullImage(x.Image))}
		if x.Details.Time != 0 {
			f.Year = time.UnixMilli(int64(x.Details.Time)).UTC().Year()
		}
		for _, e := range append([]edge{x.First}, x.Others...) {
			var who nameOnly
			if e.Role == "Author" && json.Unmarshal(state[e.Node.Ref], &who) == nil {
				f.Authors = append(f.Authors, who.Name)
			}
		}
		if len(x.Series) > 0 {
			var s struct {
				Title string `json:"title"`
			}
			if json.Unmarshal(state[x.Series[0].Series.Ref], &s) == nil {
				f.Series = s.Title
				f.SeriesIndex, _ = strconv.ParseFloat(x.Series[0].Position, 64)
			}
		}
		f.Source = sourceName("goodreads")
		f.tidy()
		return f, nil
	}
	return found{}, errors.New("Goodreads' page doesn't describe the book")
}

// ---- pictures ----

// imageID offers a picture at an address, if it is where the sources keep
// theirs: coverFrom fetches from nowhere else.
func imageID(address string) string {
	if address == "" || len(address) > 500 || !imageHost(address) {
		return ""
	}
	return "at:" + address
}

func imageHost(address string) bool {
	if Sources.Images != "" && strings.HasPrefix(address, Sources.Images+"/") {
		return true
	}
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.Port() != "" {
		return false
	}
	return within(u, "mzstatic.com", "media-amazon.com", "ssl-images-amazon.com", "gr-assets.com")
}

func within(u *url.URL, domains ...string) bool {
	h := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && slices.ContainsFunc(domains, func(d string) bool { return h == d || strings.HasSuffix(h, "."+d) })
}

// ---- the rest of a result ----

// more gets what a source tells apart, for the result that was chosen.
func more(ctx context.Context, id string) (found, error) {
	src, n, _ := strings.Cut(id, ":")
	switch {
	case src == "openlibrary" && workRe.MatchString(n):
		s, err := workDescription(ctx, n)
		return found{Source: sourceName(src), Authors: []string{}, Description: s}, err
	case src == "goodreads" && goodreadsRe.MatchString(n):
		return goodreadsBook(ctx, n)
	}
	return found{}, errMore
}

var errMore = errors.New("no such result")

func (l *library) lookupMore(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	src, _, _ := strings.Cut(id, ":")
	all, err := l.sources(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	if !slices.ContainsFunc(all, func(s chosen) bool { return s.ID == src && s.On }) {
		l.Fail(w, http.StatusBadRequest, "no such result")
		return
	}
	done, ok := l.asking(w, r)
	if !ok {
		return
	}
	defer done()
	f, err := more(r.Context(), id)
	switch {
	case errors.Is(err, errMore):
		l.Fail(w, http.StatusBadRequest, "no such result")
	case err != nil:
		slog.Warn("books: more details online", "source", src, "err", err)
		l.Fail(w, http.StatusBadGateway, fmt.Sprintf("%s didn't answer", sourceName(src)))
	default:
		l.JSON(w, http.StatusOK, f)
	}
}
