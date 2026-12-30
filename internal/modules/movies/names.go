package movies

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var (
	aYear   = regexp.MustCompile(`(?:19|20)\d\d`)
	idTag   = regexp.MustCompile(`(?i)[\[{(]\s*(?:tmdb|imdb|tvdb)(?:id)?[-=: ][^\]})]*[\]})]`)
	quality = regexp.MustCompile(`(?i)[\s._\[(-](?:480p|576p|720p|1080[pi]|2160p|4k|uhd|blu-?ray|bd-?rip|br-?rip|web-?dl|web-?rip|hdtv|dvd-?rip|remux|[xh]\.?26[45]|hevc|xvid|hdr10|imax|proper|repack)(?:[\s._\])-]|$)`)
	extra   = regexp.MustCompile(`(?i)(?:^|[\s._-])(?:trailer|sample|featurette|deleted|behindthescenes|interview|scene|short)\d*$`)
	article = regexp.MustCompile(`(?i)^(?:the|an?|os?|as|el|la|le|les|los|las|il|der|die|das)\s+(\S.*)$`)
)

// Folders with what comes with a film.
var extraDirs = map[string]bool{
	"extras": true, "extra": true, "trailers": true, "trailer": true, "featurettes": true, "behind the scenes": true,
	"deleted scenes": true, "interviews": true, "scenes": true, "shorts": true, "sample": true, "samples": true,
	"bdmv": true, "video_ts": true, "certificate": true,
}

var anIDTag = regexp.MustCompile(`(?i)[\[{(]\s*(tmdb|imdb)(?:id)?[-=: ]\s*((?:tt)?\d{1,12})\s*[\]})]`)

// idIn reads a "{tmdb-1234}" or "[imdbid-tt1234]" in a name.
func idIn(name string) (kind, id string) {
	m := anIDTag.FindStringSubmatch(name)
	if m == nil {
		return "", ""
	}
	return map[string]string{"tmdb": "Tmdb", "imdb": "Imdb"}[strings.ToLower(m[1])], m[2]
}

func stem(p string) string { return strings.TrimSuffix(p, path.Ext(p)) }

func dirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func isDigitOrLetter(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// titleOf reads a name like "Some.Film.2019.1080p.BluRay" or
// "Some Film (2019) {tmdb-1}". year is 0 if it says none.
func titleOf(name string) (title string, year int) {
	name = idTag.ReplaceAllString(name, "")
	cut := len(name)
	// The last year is the film's: others are in its title (2001, 1917). One
	// at the start always is.
	for _, at := range aYear.FindAllStringIndex(name, -1) {
		before, after := []rune(name[:at[0]]), []rune(name[at[1]:])
		if len(strings.TrimFunc(string(before), func(r rune) bool { return !isDigitOrLetter(r) })) == 0 ||
			isDigitOrLetter(before[len(before)-1]) || len(after) > 0 && isDigitOrLetter(after[0]) {
			continue
		}
		if y, _ := strconv.Atoi(name[at[0]:at[1]]); y <= time.Now().Year()+1 {
			year, cut = y, at[0]
		}
	}
	if at := quality.FindStringIndex(name); at != nil && at[0] > 0 && at[0] < cut {
		cut = at[0]
	}
	title = name[:cut]
	if !strings.Contains(strings.TrimSpace(title), " ") {
		title = strings.NewReplacer(".", " ", "_", " ").Replace(title)
	}
	title = strings.TrimRight(clean(title, 300), " -([{._")
	if title == "" {
		title = clean(name, 300)
	}
	return title, year
}

func clean(s string, most int) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, ""), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > most {
		s = string(r[:most])
	}
	return s
}

// fold is s without capitals and accents, to sort and search by.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFD.String(s))
}

func sortTitle(s string) string {
	s = strings.TrimLeftFunc(fold(s), func(r rune) bool { return !isDigitOrLetter(r) })
	if m := article.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return s
}
