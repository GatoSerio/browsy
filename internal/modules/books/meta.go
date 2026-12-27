package books

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"html"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/xmlsafe"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Author is a writer of a book. Sort is how the file files the name
// ("Queirós, Eça de"), if it says.
type Author struct {
	Name string `json:"name"`
	Sort string `json:"sort,omitempty"`
}

// Meta is what a file says about its book.
type Meta struct {
	Title       string   `json:"title"`
	Authors     []Author `json:"authors,omitempty"`
	Series      string   `json:"series,omitempty"`
	SeriesIndex float64  `json:"seriesIndex,omitempty"`
	Year        int      `json:"year,omitempty"`
	Language    string   `json:"language,omitempty"`
	Publisher   string   `json:"publisher,omitempty"`
	Description string   `json:"description,omitempty"`
	ISBN        string   `json:"isbn,omitempty"`
	Narrator    string   `json:"narrator,omitempty"`
	Duration    float64  `json:"duration,omitempty"` // seconds
}

const (
	maxText  = 500     // a title, a name…
	maxAbout = 20000   // a description
	maxOPF   = 4 << 20 // a package file
	maxNames = 20      // authors of one book
)

// fill takes from b what m doesn't say. A series and its number go together.
func (m *Meta) fill(b Meta) {
	str := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	str(&m.Title, b.Title)
	if len(m.Authors) == 0 {
		m.Authors = b.Authors
	}
	if m.Series == "" {
		m.Series, m.SeriesIndex = b.Series, b.SeriesIndex
	}
	if m.Year == 0 {
		m.Year = b.Year
	}
	str(&m.Language, b.Language)
	str(&m.Publisher, b.Publisher)
	str(&m.Description, b.Description)
	str(&m.ISBN, b.ISBN)
	str(&m.Narrator, b.Narrator)
	if m.Duration == 0 {
		m.Duration = b.Duration
	}
}

// tidy bounds and cleans every field: files come from anywhere.
func (m *Meta) tidy() {
	m.Title = line(m.Title)
	m.Series = line(m.Series)
	m.Language = language(m.Language)
	m.Publisher = line(m.Publisher)
	m.Narrator = line(m.Narrator)
	m.Description = clip(strings.TrimSpace(strings.ToValidUTF8(m.Description, "")), maxAbout)
	if m.Year < 1000 || m.Year > 2200 { // Calibre writes year 101 for "unknown"
		m.Year = 0
	}
	if !(m.SeriesIndex > 0 && m.SeriesIndex < 1e6) || m.Series == "" {
		m.SeriesIndex = 0
	}
	var as []Author
	seen := map[string]bool{}
	for _, a := range m.Authors {
		a.Name, a.Sort = line(a.Name), line(a.Sort)
		k := key(a.Name)
		if k == "" || k == "unknown" || seen[k] || len(as) >= maxNames {
			continue
		}
		seen[k] = true
		as = append(as, a)
	}
	m.Authors = as
}

// line is text on one line, without control characters, not too long.
func line(s string) string { return oneLine(s, maxText) }

func oneLine(s string, most int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return clip(strings.Join(strings.Fields(s), " "), most)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ---- EPUB ----

func readEPUB(r io.ReaderAt, size int64) (Meta, error) {
	z, err := ziplimit.NewReader(r, size)
	if err != nil {
		return Meta{}, err
	}
	f, err := zipFile(z, "META-INF/container.xml")
	if err != nil {
		return Meta{}, err
	}
	pkg, err := packagePath(f)
	f.Close()
	if err != nil {
		return Meta{}, err
	}
	if f, err = zipFile(z, pkg); err != nil {
		return Meta{}, err
	}
	defer f.Close()
	return readOPF(f)
}

// packagePath reads in META-INF/container.xml where the package file is.
func packagePath(container io.Reader) (string, error) {
	var c struct {
		Rootfiles []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := decodeXML(container, &c); err != nil {
		return "", err
	}
	if len(c.Rootfiles) == 0 {
		return "", errors.New("no package file")
	}
	return c.Rootfiles[0].Path, nil
}

func zipFile(z *zip.Reader, name string) (io.ReadCloser, error) {
	for _, f := range z.File {
		if strings.EqualFold(f.Name, name) {
			return f.Open()
		}
	}
	return nil, errors.New("missing " + name)
}

func decodeXML(r io.Reader, v any) error {
	return xml.NewDecoder(xmlsafe.NewReader(io.LimitReader(r, maxOPF))).Decode(v)
}

type opfText struct {
	ID     string `xml:"id,attr"`
	Role   string `xml:"role,attr"`
	FileAs string `xml:"file-as,attr"`
	Event  string `xml:"event,attr"`
	Text   string `xml:",chardata"`
}

// readOPF reads the details in a book's package file, also what Calibre
// keeps next to its books as metadata.opf.
func readOPF(r io.Reader) (Meta, error) {
	var p struct {
		Titles      []opfText `xml:"metadata>title"`
		Creators    []opfText `xml:"metadata>creator"`
		Languages   []string  `xml:"metadata>language"`
		Publishers  []string  `xml:"metadata>publisher"`
		Description []string  `xml:"metadata>description"`
		Dates       []opfText `xml:"metadata>date"`
		IDs         []opfText `xml:"metadata>identifier"`
		Meta        []struct {
			ID       string `xml:"id,attr"`
			Name     string `xml:"name,attr"`
			Content  string `xml:"content,attr"`
			Property string `xml:"property,attr"`
			Refines  string `xml:"refines,attr"`
			Text     string `xml:",chardata"`
		} `xml:"metadata>meta"`
	}
	if err := decodeXML(r, &p); err != nil {
		return Meta{}, err
	}
	// EPUB 3 says more about an element in <meta refines="#its-id">.
	refined := map[string]string{} // "#id property" → value
	for _, m := range p.Meta {
		if m.Refines != "" {
			refined[m.Refines+" "+m.Property] = strings.TrimSpace(m.Text)
		}
	}
	var out Meta
	if len(p.Titles) > 0 {
		out.Title = p.Titles[0].Text
	}
	var others []Author
	for _, c := range p.Creators {
		role, sort := c.Role, c.FileAs
		if c.ID != "" {
			if role == "" {
				role = refined["#"+c.ID+" role"]
			}
			if sort == "" {
				sort = refined["#"+c.ID+" file-as"]
			}
		}
		as := splitAuthors(c.Text, true)
		if len(as) == 1 {
			as[0].Sort = sort
		}
		if role == "" || role == "aut" {
			out.Authors = append(out.Authors, as...)
		} else {
			others = append(others, as...)
		}
	}
	if len(out.Authors) == 0 {
		out.Authors = others // an anthology may name only its editor
	}
	first := func(l []string) string {
		if len(l) == 0 {
			return ""
		}
		return l[0]
	}
	out.Language, out.Publisher = first(p.Languages), first(p.Publishers)
	out.Description = plain(first(p.Description))
	for _, d := range p.Dates {
		if y := yearOf(d.Text); y > 0 && (out.Year == 0 || d.Event == "publication") {
			out.Year = y
		}
	}
	for _, id := range p.IDs {
		if out.ISBN = isbn13(id.Text); out.ISBN != "" {
			break
		}
	}
	for _, m := range p.Meta {
		switch {
		case m.Name == "calibre:series":
			out.Series = m.Content
		case m.Name == "calibre:series_index":
			out.SeriesIndex, _ = strconv.ParseFloat(strings.TrimSpace(m.Content), 64)
		}
	}
	if out.Series == "" {
		for _, m := range p.Meta {
			if m.Property != "belongs-to-collection" || refined["#"+m.ID+" collection-type"] == "set" {
				continue
			}
			out.Series = m.Text
			out.SeriesIndex, _ = strconv.ParseFloat(refined["#"+m.ID+" group-position"], 64)
			break
		}
	}
	return out, nil
}

// ---- audiobooks ----

func readM4B(r io.ReaderAt, size int64) (Meta, error) {
	i, err := mediatags.Read(r, size)
	if err != nil {
		return Meta{}, err
	}
	return bookTags(*i), nil
}

// readMP3 reads an audiobook that is one MP3.
func readMP3(r io.ReaderAt, f module.File) Meta {
	m := bookTags(tagsOf(r, f))
	m.Title = discAtEnd.ReplaceAllString(m.Title, "")
	return m
}

// bookTags is what the tags of an audiobook say.
func bookTags(i mediatags.Info) Meta {
	// In audiobooks the album is the book; the title may be a part of it.
	m := Meta{Title: i.Album, Description: plain(i.Comment), Narrator: i.Composer, Duration: i.Duration, Year: yearOf(i.Year)}
	if m.Title == "" {
		m.Title = i.Title
	}
	by := i.AlbumArtist
	if by == "" {
		by = i.Artist
	}
	m.Authors = splitAuthors(by, false)
	return m
}

// ---- names ----

// fromName guesses from "Author - Title.pdf". Which side is the author is
// clear when a folder has that name; Calibre writes "Title - Author".
func fromName(p string) Meta {
	dir, base := path.Split(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	if !strings.Contains(stem, " ") {
		stem = strings.ReplaceAll(stem, "_", " ")
	}
	// The names tidying gives: "07. Title - Author (2023)".
	var m Meta
	if x := yearAtEnd.FindStringSubmatch(stem); x != nil && key(stem[:len(stem)-len(x[0])]) != "" {
		m.Year, _ = strconv.Atoi(x[1])
		stem = stem[:len(stem)-len(x[0])]
	}
	if x := numberAtStart.FindStringSubmatch(stem); x != nil {
		m.SeriesIndex, _ = strconv.ParseFloat(x[1], 64)
		stem = stem[len(x[0]):]
	}
	parts := strings.Split(strings.Trim(dir, "/"), "/")
	// "Author/Series/07. Title": the folder is the series.
	inSeries := func(as []Author) {
		if n := len(parts); m.SeriesIndex > 0 && n > 1 && len(as) > 0 && key(parts[n-2]) == key(as[0].Name) {
			m.Series = parts[n-1]
		}
	}
	a, b, ok := strings.Cut(stem, " - ")
	if !ok || key(a) == "" || key(b) == "" {
		m.Title = stem
		return m
	}
	if i := strings.LastIndex(stem, " - "); i > 0 {
		last := stem[i+3:]
		for _, d := range parts {
			if key(d) != "" && key(d) == key(last) && key(d) != key(a) {
				m.Title, m.Authors = stem[:i], []Author{{Name: d}}
				inSeries(m.Authors)
				return m
			}
		}
	}
	m.Title, m.Authors = b, splitAuthors(a, false)
	inSeries(m.Authors)
	return m
}

var (
	yearAtEnd     = regexp.MustCompile(`\s*\((1\d{3}|20\d{2})\)$`)
	numberAtStart = regexp.MustCompile(`^(\d{1,3}(?:\.\d+)?)\. `)
)

// splitAuthors reads "A & B", "A; B" and "Surname, Name". A comma between
// two whole names ("Neil Gaiman, Terry Pratchett") separates them too,
// unless the text is known to be about one person.
func splitAuthors(s string, one bool) []Author {
	var out []Author
	for _, part := range strings.FieldsFunc(strings.ReplaceAll(line(s), " and ", ";"), func(r rune) bool { return r == ';' || r == '&' }) {
		cs := strings.Split(part, ",")
		whole := !one || len(cs) > 2
		for i := range cs {
			cs[i] = strings.TrimSpace(cs[i])
			whole = whole && strings.Contains(cs[i], " ")
		}
		switch {
		case len(cs) == 2 && !whole && cs[0] != "" && cs[1] != "":
			out = append(out, Author{Name: cs[1] + " " + cs[0], Sort: cs[0] + ", " + cs[1]})
		case len(cs) > 1 && whole:
			for _, c := range cs {
				out = append(out, Author{Name: c})
			}
		default:
			if t := strings.TrimSpace(part); t != "" {
				out = append(out, Author{Name: t})
			}
		}
	}
	return out
}

// sortName files "Eça de Queirós" under Q.
func sortName(a Author) string {
	if a.Sort != "" {
		return fold(a.Sort)
	}
	w := strings.Fields(a.Name)
	if len(w) < 2 {
		return fold(a.Name)
	}
	return fold(w[len(w)-1] + ", " + strings.Join(w[:len(w)-1], " "))
}

var articles = map[string]string{
	"pt": "o a os as um uma", "en": "the a an", "es": "el la los las un una",
	"fr": "le la les un une", "de": "der die das ein eine", "it": "il lo la i gli le un una", "": "the",
}

// sortTitle files "O Crime do Padre Amaro" under C, if the book is in Portuguese.
func sortTitle(title, lang string) string {
	t := strings.TrimLeftFunc(fold(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(lang) >= 2 {
		lang = map[string]string{"por": "pt", "eng": "en", "spa": "es", "fra": "fr", "fre": "fr", "ger": "de", "deu": "de", "ita": "it"}[lang] + lang
		lang = lang[:2]
	}
	if first, rest, ok := strings.Cut(t, " "); ok && rest != "" {
		for _, a := range strings.Fields(articles[lang]) {
			if first == a {
				return rest
			}
		}
	}
	return t
}

// matchKey is the same for files of the same book.
func matchKey(m Meta) string {
	if len(m.Authors) == 0 || key(m.Title) == "" {
		return ""
	}
	return key(m.Title) + "|" + key(m.Authors[0].Name)
}

// key keeps a text's letters and digits, simplified.
func key(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, fold(s))
}

var plainLetters = map[rune]string{}

func init() {
	for to, from := range map[string]string{
		"a": "àáâãäåāăą", "c": "çćĉċč", "d": "ďđð", "e": "èéêëēĕėęě", "g": "ĝğġģ", "h": "ĥħ", "i": "ìíîïĩīĭįı",
		"j": "ĵ", "k": "ķ", "l": "ĺļľŀł", "n": "ñńņňŉ", "o": "òóôõöøōŏő", "r": "ŕŗř", "s": "śŝşšș", "t": "ţťŧț",
		"u": "ùúûüũūŭůűų", "w": "ŵ", "y": "ýÿŷ", "z": "źżž", "ss": "ß", "ae": "æ", "oe": "œ", "th": "þ",
	} {
		for _, r := range from {
			plainLetters[r] = to
		}
	}
}

// fold is s in lower case without accents (Latin letters).
func fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if to, ok := plainLetters[r]; ok {
			b.WriteString(to)
		} else if !unicode.Is(unicode.Mn, r) { // an accent written apart from its letter
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ---- values ----

var yearRe = regexp.MustCompile(`\b\d{4}\b`)

func yearOf(s string) int {
	n, _ := strconv.Atoi(yearRe.FindString(s))
	if n < 1000 {
		return 0
	}
	return n
}

// isbn13 finds a valid ISBN in s ("urn:isbn:972-0-04-683-X") and returns
// its 13 digits, or "".
func isbn13(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if i := strings.LastIndex(s, ":"); i >= 0 {
		s = s[i+1:]
	}
	s = strings.NewReplacer("-", "", " ", "", "ISBN", "").Replace(s)
	digit := func(i int) int { return int(s[i] - '0') }
	for i := range len(s) {
		if (s[i] < '0' || s[i] > '9') && !(s[i] == 'X' && i == 9 && len(s) == 10) {
			return ""
		}
	}
	check := func(d string) string { // the 13th digit
		n := 0
		for i := range 12 {
			n += int(d[i]-'0') * (1 + 2*(i%2))
		}
		return strconv.Itoa((10 - n%10) % 10)
	}
	switch len(s) {
	case 10:
		n := 0
		for i := range 9 {
			n += digit(i) * (10 - i)
		}
		if s[9] == 'X' {
			n += 10
		} else {
			n += digit(9)
		}
		if n%11 != 0 {
			return ""
		}
		s = "978" + s[:9]
		return s + check(s)
	case 13:
		if (s[:3] == "978" || s[:3] == "979") && s[12:] == check(s) {
			return s
		}
	}
	return ""
}

var (
	breakRe = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/li|/h[1-6])\b[^>]*>`)
	tagRe   = regexp.MustCompile(`<[^>]*>`)
	blankRe = regexp.MustCompile(`\s*\n\s*`)
)

// plain is a description without its HTML: it is only ever shown as text.
func plain(s string) string {
	s = clip(s, 4*maxAbout)
	s = tagRe.ReplaceAllString(breakRe.ReplaceAllString(s, "\n"), "")
	return strings.TrimSpace(blankRe.ReplaceAllString(html.UnescapeString(s), "\n"))
}
