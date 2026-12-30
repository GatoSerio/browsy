package movies

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// episode is what a file's place and name say of the episode in it.
type episode struct {
	show          string
	year          int
	season        int
	first, last   int    // 0 if it doesn't say
	title         string // "" if it doesn't say
	dir, seasonIn string // the folders of its series and its season, "" if it has none
}

var (
	// S01E02, S01E02E03, S01E02-03, T1 E2, s01.ep02
	seasonEpisode = regexp.MustCompile(`(?i)(?:^|[\s._\[(-])[st](\d{1,4})[\s._-]{0,3}e(?:p|pisode)?[\s._]?(\d{1,4})(?:[\s._]?(?:-[\s._]?)?ep?(\d{1,4})|-(\d{1,2}))?(?:[^\d]|$)`)
	// 1x02, 1x02-03
	crossed = regexp.MustCompile(`(?i)(?:^|[\s._\[(-])(\d{1,2})x(\d{2,3})(?:-(?:\d{1,2}x)?(\d{2,3}))?(?:[^\d]|$)`)

	// The names of a season's folder.
	seasonDirs = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^(?:season|temporada|series?|série|staffel|saison|stagione)[\s._-]*(\d{1,4})(?:\D.*)?$`),
		regexp.MustCompile(`(?i)^(\d{1,2})[\s._-]*(?:ª|º|a|st|nd|rd|th)?[\s._-]*(?:season|temporada)(?:\W.*)?$`),
		regexp.MustCompile(`(?i)^[st](\d{1,3})$`),
	}
	specials = regexp.MustCompile(`(?i)^(?:specials?|especiais|especial)$`)
	// Show.S01.1080p, Show - Season 1: a folder with one season of it
	withSeason = regexp.MustCompile(`(?i)^(.+?)[\s._-]+\(?(?:[st]|season[\s._-]*|temporada[\s._-]*)(\d{1,2})\)?(?:[\s._-].*)?$`)

	// How a file in a season's folder says its number.
	numbers = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:^|[\s._-])(?:e|ep|episode|epis[oó]dio|cap[ií]tulo|chapter|part)[\s._-]*(\d{1,3})(?:\D|$)`),
		regexp.MustCompile(`^(\d{1,3})(?:[\s._-]|$)`),
		regexp.MustCompile(`[\s._]-[\s._](\d{1,3})(?:[\s._-]|$)`),
	}
)

func seasonOf(dir string) (int, bool) {
	if specials.MatchString(dir) {
		return 0, true
	}
	for _, re := range seasonDirs {
		if m := re.FindStringSubmatch(dir); m != nil {
			return atoi(m[1]), true
		}
	}
	return 0, false
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// episodeOf reads the place of a file inside the library's folder: ok is
// false for a film.
func episodeOf(p string) (e episode, ok bool) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	name := stem(parts[len(parts)-1])
	dirs := parts[:len(parts)-1]
	before, after := "", ""
	if m := seasonEpisode.FindStringSubmatchIndex(name); m != nil {
		group := func(i int) int {
			if m[2*i] < 0 {
				return 0
			}
			return atoi(name[m[2*i]:m[2*i+1]])
		}
		e.season, e.first, e.last, ok = group(1), group(2), max(group(3), group(4)), true
		before, after = name[:m[0]], name[lastOf(m):]
	} else if m := crossed.FindStringSubmatchIndex(name); m != nil {
		e.season, e.first, ok = atoi(name[m[2]:m[3]]), atoi(name[m[4]:m[5]]), true
		if m[6] >= 0 {
			e.last = atoi(name[m[6]:m[7]])
		}
		before, after = name[:m[0]], name[lastOf(m):]
	}
	if e.last <= e.first || e.last > e.first+20 {
		e.last = e.first
	}
	// Up from the file: past its season's folder, and one of its own.
	at := len(dirs)
	for at > 0 {
		n, season := seasonOf(dirs[at-1])
		if !season && !(ok && (seasonEpisode.MatchString(dirs[at-1]) || crossed.MatchString(dirs[at-1]))) {
			break
		}
		if season && e.seasonIn == "" {
			e.seasonIn = path.Join(dirs[:at]...)
			if !ok {
				e.season, ok = n, true
				e.first, before, after = numberIn(name, n)
				e.last = e.first
			}
		}
		at--
	}
	if !ok {
		return e, false
	}
	if at > 0 {
		e.dir = path.Join(dirs[:at]...)
		dir := dirs[at-1]
		if m := withSeason.FindStringSubmatch(dir); m != nil {
			dir = m[1]
			if e.seasonIn == "" {
				e.seasonIn = e.dir
			}
		}
		e.show, e.year = titleOf(dir)
	} else {
		e.show, e.year = titleOf(strings.TrimRight(before, " ._-[("))
	}
	e.title = episodeTitle(after)
	return e, true
}

// lastOf is where the last thing found in a match ends.
func lastOf(m []int) int {
	end := 0
	for i := 3; i < len(m); i += 2 {
		end = max(end, m[i])
	}
	return end
}

// numberIn finds the number of an episode that only its season's folder
// tells is one: "Episode 3", "03 - Title", "Show - 03", "103".
func numberIn(name string, season int) (n int, before, after string) {
	for _, re := range numbers {
		m := re.FindStringSubmatchIndex(name)
		if m == nil {
			continue
		}
		n = atoi(name[m[2]:m[3]])
		if n > 100 && n/100 == season {
			n %= 100
		}
		return n, name[:m[0]], name[m[3]:]
	}
	return 0, "", name
}

func episodeTitle(s string) string {
	s = strings.TrimLeftFunc(s, func(r rune) bool { return !isDigitOrLetter(r) && r != '(' && r != '¿' && r != '¡' })
	if at := quality.FindStringIndex("." + s); s == "" || at != nil && at[0] == 0 {
		return ""
	}
	if at := quality.FindStringIndex(s); at != nil {
		s = s[:at[0]]
	}
	if !strings.Contains(strings.TrimSpace(s), " ") {
		s = strings.NewReplacer(".", " ", "_", " ").Replace(s)
	}
	return strings.TrimRight(clean(s, 300), " -([{_")
}

// showKey is the same for all the names of one series.
func showKey(title string, year int) string {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, fold(title))
	if year > 0 {
		key += " " + strconv.Itoa(year)
	}
	return key
}

// Folders people keep only series in: there, every folder is one.
var showsDir = regexp.MustCompile(`(?i)^(?:tv|tv[\s._-]?shows?|shows|series|séries)$`)

// episodeIn reads the place of a file inside a folder of the library.
func episodeIn(folder, inside string) (episode, bool) {
	parts := strings.Split(strings.Trim(inside, "/"), "/")
	above, only := "", showsDir.MatchString(folder)
	for i, d := range parts[:len(parts)-1] {
		if showsDir.MatchString(d) {
			above, only = path.Join(parts[:i+1]...), true
			parts = parts[i+1:]
			break
		}
	}
	e, ok := episodeOf(path.Join(parts...))
	if !ok {
		if !only || len(parts) < 2 {
			return e, false
		}
		e = episode{season: 1, dir: parts[0]}
		e.show, e.year = titleOf(parts[0])
		var after string
		e.first, _, after = numberIn(stem(parts[len(parts)-1]), 1)
		e.last, e.title = e.first, episodeTitle(after)
	}
	if e.dir != "" {
		e.dir = path.Join(above, e.dir)
	}
	if e.seasonIn != "" {
		e.seasonIn = path.Join(above, e.seasonIn)
	}
	return e, true
}
