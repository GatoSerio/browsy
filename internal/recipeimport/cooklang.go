package recipeimport

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Ingredient is one line of a recipe's ingredient list, taken apart.
type Ingredient struct {
	Qty  string // "2.5", "2-3", "1/2"
	Unit string
	Name string
	Note string // what follows a comma or sits in brackets
}

var vulgar = map[rune]string{'½': "1/2", '¼': "1/4", '¾': "3/4", '⅓': "1/3", '⅔': "2/3", '⅛': "1/8", '⅜': "3/8", '⅝': "5/8", '⅞': "7/8"}

const numPat = `(?:\d+/\d+|\d+(?:[.,]\d+)?(?:\s+\d+/\d+)?)`

var (
	qtyRE  = regexp.MustCompile(`^(` + numPat + `(?:\s*(?:-|–|to|a)\s*` + numPat + `)?)\s*`)
	unitRE = regexp.MustCompile(`(?i)^(kilograms?|kgs?|grams?|gr?s?|milligrams?|mg|millilit(?:re|er)s?|ml|centilit(?:re|er)s?|cl|decilit(?:re|er)s?|dl|lit(?:re|er)s?|l|teaspoons?|tsps?|tablespoons?|tbsps?|tbs|cups?|fl\.?\s?oz|fluid ounces?|ounces?|oz|pounds?|lbs?|pints?|quarts?|qt|gallons?|pinch(?:es)?|dash(?:es)?|cloves?|cans?|tins?|packages?|packets?|sticks?|slices?|bunch(?:es)?|sprigs?|handfuls?|leaves|heads?|stalks?|pieces?|colher(?:es)? de (?:sopa|chá|café)|chávenas?|xícaras?|dentes?|pitadas?|q\.?b\.?|c\. (?:sopa|chá))\.?(?:\s+|$)`)
	ofRE   = regexp.MustCompile(`(?i)^(of|de|da|do)\s+`)
)

// ParseIngredient takes "2 ½ cups plain flour, sifted" apart.
func ParseIngredient(line string) Ingredient {
	s := strings.TrimSpace(line)
	// "2½" and "2 ½" read as "2 1/2".
	var b strings.Builder
	for i, r := range s {
		if v, ok := vulgar[r]; ok {
			if i > 0 && unicode.IsDigit(rune(s[i-1])) {
				b.WriteByte(' ')
			}
			b.WriteString(v)
			continue
		}
		b.WriteRune(r)
	}
	s = strings.TrimSpace(b.String())
	s = strings.TrimLeft(s, "-•*· ")
	var ing Ingredient
	if m := qtyRE.FindStringSubmatch(s); m != nil {
		ing.Qty = normQty(m[1])
		s = s[len(m[0]):]
	}
	if ing.Qty != "" || unitRE.MatchString(s) {
		if m := unitRE.FindStringSubmatch(s); m != nil && !(strings.EqualFold(m[1], "l") && len(s) > len(m[0]) && ing.Qty == "") {
			ing.Unit = strings.TrimSuffix(strings.TrimSpace(m[1]), ".")
			s = s[len(m[0]):]
		}
	}
	s = ofRE.ReplaceAllString(strings.TrimSpace(s), "")
	// Notes: "(about 2)", ", finely chopped".
	if i := strings.IndexAny(s, "(,"); i > 0 {
		ing.Note = strings.Trim(strings.TrimSpace(s[i:]), "(), ")
		ing.Note = strings.ReplaceAll(strings.ReplaceAll(ing.Note, "(", ""), ")", "")
		s = s[:i]
	}
	ing.Name = strings.TrimSpace(s)
	if ing.Name == "" { // "Salt, to taste" was all note
		ing.Name, ing.Note = ing.Note, ""
	}
	return ing
}

// normQty writes a quantity as Cooklang reads it: "2 1/2" as 2.5, "2 to 3" as 2-3.
func normQty(q string) string {
	parts := regexp.MustCompile(`\s*(?:-|–|\bto\b|\ba\b)\s*`).Split(strings.TrimSpace(q), 2)
	for i, p := range parts {
		parts[i] = normNum(p)
	}
	return strings.Join(parts, "-")
}

func normNum(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), ",", ".")
	f := strings.Fields(p)
	if len(f) == 2 {
		w, err1 := strconv.ParseFloat(f[0], 64)
		n, d, ok := strings.Cut(f[1], "/")
		nn, err2 := strconv.ParseFloat(n, 64)
		dd, err3 := strconv.ParseFloat(d, 64)
		if ok && err1 == nil && err2 == nil && err3 == nil && dd != 0 {
			return strconv.FormatFloat(w+nn/dd, 'f', -1, 64)
		}
	}
	return p
}

// Cooklang writes the recipe as a .cook file. Ingredients are marked where a
// step first names them; those no step names are gathered in a first step.
func Cooklang(r *Recipe, imageFile string) string {
	var b strings.Builder
	b.WriteString("---\n")
	kv := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			b.WriteString(k + ": " + yamlValue(v) + "\n")
		}
	}
	kv("title", r.Name)
	kv("description", r.Description)
	kv("servings", r.Yield)
	kv("prep time", r.Prep)
	kv("cook time", r.Cook)
	kv("time", r.Total)
	if len(r.Tags) > 0 {
		b.WriteString("tags:\n")
		for _, t := range r.Tags {
			b.WriteString("  - " + yamlValue(t) + "\n")
		}
	}
	kv("author", r.Author)
	kv("source", r.URL)
	kv("image", imageFile)
	b.WriteString("---\n")

	ings := make([]Ingredient, len(r.Ingredients))
	used := make([]bool, len(ings))
	for i, l := range r.Ingredients {
		ings[i] = ParseIngredient(l)
	}

	var body strings.Builder
	for _, sec := range r.Instructions {
		if sec.Name != "" {
			body.WriteString("\n== " + safeText(sec.Name) + " ==\n")
		}
		for _, step := range sec.Steps {
			body.WriteString("\n" + markStep(safeText(step), ings, used) + "\n")
		}
	}
	var rest []string
	for i, ing := range ings {
		if !used[i] && ing.Name != "" {
			rest = append(rest, ref(ing, ing.Name))
		}
	}
	if len(rest) > 0 {
		b.WriteString("\n> Ingredients the steps don’t name are listed here.\n\nYou will need " + strings.Join(rest, ", ") + ".\n")
	}
	b.WriteString(body.String())
	return b.String()
}

// ref writes @name{qty%unit}(note).
func ref(ing Ingredient, shown string) string {
	name := strings.NewReplacer("{", "(", "}", ")", "@", "", "#", "", "~", "", "\n", " ").Replace(shown)
	amt := ""
	if ing.Qty != "" {
		amt = ing.Qty
		if ing.Unit != "" {
			amt += "%" + ing.Unit
		}
	} else if ing.Unit != "" {
		amt = ing.Unit
	}
	out := "@" + strings.TrimSpace(name) + "{" + amt + "}"
	if ing.Note != "" {
		out += "(" + strings.NewReplacer("(", "", ")", "").Replace(ing.Note) + ")"
	}
	return out
}

var (
	wordRE  = regexp.MustCompile(`[\p{L}\p{N}'-]+`)
	skipped = map[string]bool{"and": true, "or": true, "of": true, "fresh": true, "large": true, "small": true, "medium": true, "ground": true, "chopped": true, "e": true, "de": true, "the": true, "a": true}
)

// markStep marks, in one step, the ingredients it names that no earlier step did.
func markStep(step string, ings []Ingredient, used []bool) string {
	type hit struct{ at, end, i int }
	var hits []hit
	taken := func(a, e int) bool {
		for _, h := range hits {
			if a < h.end && e > h.at {
				return true
			}
		}
		return false
	}
	lower := strings.ToLower(step)
	if len(lower) != len(step) {
		lower = step
	}
	for i, ing := range ings {
		if used[i] || ing.Name == "" {
			continue
		}
		for _, cand := range candidates(ing.Name) {
			at, end := wordIndex(lower, cand)
			if at < 0 || taken(at, end) {
				continue
			}
			hits = append(hits, hit{at, end, i})
			used[i] = true
			break
		}
	}
	if len(hits) == 0 {
		return step
	}
	// Write from the end so the earlier positions stay right.
	for a := 0; a < len(hits); a++ {
		for c := a + 1; c < len(hits); c++ {
			if hits[c].at > hits[a].at {
				hits[a], hits[c] = hits[c], hits[a]
			}
		}
	}
	for _, h := range hits {
		ing := ings[h.i]
		shown := step[h.at:h.end]
		// The full name when the step says only its last word ("flour" for "plain flour").
		if strings.EqualFold(shown, ing.Name) || len(strings.Fields(ing.Name)) <= 4 {
			shown = ing.Name
		}
		step = step[:h.at] + ref(ing, shown) + step[h.end:]
	}
	return step
}

// candidates: the whole name, then its last word, then its longest word.
func candidates(name string) []string {
	n := strings.ToLower(strings.TrimSpace(name))
	out := []string{n}
	words := wordRE.FindAllString(n, -1)
	var keep []string
	for _, w := range words {
		if !skipped[w] && len([]rune(w)) >= 3 {
			keep = append(keep, w)
		}
	}
	if len(keep) > 1 {
		out = append(out, keep[len(keep)-1])
		long := keep[0]
		for _, w := range keep {
			if len(w) > len(long) {
				long = w
			}
		}
		if long != keep[len(keep)-1] {
			out = append(out, long)
		}
	}
	// "eggs" in the list, "egg" in the step, and the other way round.
	for _, c := range append([]string(nil), out...) {
		if strings.HasSuffix(c, "s") && len(c) > 3 {
			out = append(out, strings.TrimSuffix(c, "s"))
		}
	}
	return out
}

// wordIndex finds w in s as whole words (a plural s included); -1 when it is not there.
func wordIndex(s, w string) (int, int) {
	if w == "" {
		return -1, -1
	}
	from := 0
	for {
		i := strings.Index(s[from:], w)
		if i < 0 {
			return -1, -1
		}
		i += from
		end := i + len(w)
		before := i == 0 || !isWord(rune(s[i-1]))
		if end < len(s) && s[end] == 's' && (end+1 >= len(s) || !isWord(rune(s[end+1]))) {
			end++
		}
		if before && (end >= len(s) || !isWord(rune(s[end]))) {
			return i, end
		}
		from = i + 1
	}
}

func isWord(r rune) bool {
	return r == '-' || r == '\'' || unicode.IsLetter(r) || unicode.IsDigit(r) || r >= 0x80
}

// safeText keeps a step from reading as Cooklang markup.
func safeText(s string) string {
	s = strings.NewReplacer("@", " at ", "#", "no. ", "~", "about ", "{", "(", "}", ")", "--", "—", "[-", "[ -").Replace(s)
	s = strings.TrimLeft(s, ">=")
	return strings.TrimSpace(spaceRE.ReplaceAllString(s, " "))
}

// yamlValue quotes a value when plain YAML would read it otherwise.
func yamlValue(v string) string {
	v = strings.ReplaceAll(v, "\n", " ")
	if strings.ContainsAny(v, ":#'\"[]{}&*!|>%@`") || strings.HasPrefix(v, "-") || strings.HasPrefix(v, " ") {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
	}
	return v
}
