// Package notes reads [[wiki links]] between Markdown notes and works out
// which note a link points to. The web app resolves links the same way
// (web/src/lib/wikilinks.ts); keep the two in step.
package notes

import (
	"path"
	"sort"
	"strings"
)

// Link is one [[target#heading|label]] in a note.
type Link struct {
	Target  string // "folder/Note", without heading or label
	Heading string
	Label   string
	Line    int    // 1-based
	Text    string // the line it is on, trimmed and shortened
}

// IsNote: the files that count as notes.
func IsNote(name string) bool {
	l := strings.ToLower(name)
	return strings.HasSuffix(l, ".md") || strings.HasSuffix(l, ".markdown")
}

// Stem is a note's name without its extension.
func Stem(name string) string {
	l := strings.ToLower(name)
	switch {
	case strings.HasSuffix(l, ".markdown"):
		return name[:len(name)-len(".markdown")]
	case strings.HasSuffix(l, ".md"):
		return name[:len(name)-len(".md")]
	}
	return name
}

const maxLineText = 240

// Parse finds the wiki links in a note, outside code blocks and inline code.
func Parse(text string) []Link {
	var out []Link
	fence := ""
	for i, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fence = t[:3]
			continue
		}
		for _, l := range parseLine(line) {
			l.Line = i + 1
			l.Text = shorten(t)
			out = append(out, l)
		}
	}
	return out
}

func parseLine(line string) []Link {
	var out []Link
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '`':
			// Skip inline code: up to the same number of backticks.
			n := 1
			for i+n < len(line) && line[i+n] == '`' {
				n++
			}
			ticks := strings.Repeat("`", n)
			end := strings.Index(line[i+n:], ticks)
			if end < 0 {
				i += n - 1
				continue
			}
			i += n + end + n - 1
		case strings.HasPrefix(line[i:], "[["):
			end := strings.Index(line[i+2:], "]]")
			if end < 0 {
				return out
			}
			inner := line[i+2 : i+2+end]
			if l, ok := ParseInner(inner); ok {
				out = append(out, l)
			}
			i += 2 + end + 1
		}
	}
	return out
}

// ParseInner reads "target#heading|label" (the text between [[ and ]]).
func ParseInner(inner string) (Link, bool) {
	if strings.ContainsAny(inner, "[]\n") {
		return Link{}, false
	}
	inner = strings.ReplaceAll(inner, `\|`, "|") // escaped inside tables
	var l Link
	target, label, _ := strings.Cut(inner, "|")
	target, heading, _ := strings.Cut(target, "#")
	l.Target = strings.TrimSpace(target)
	l.Heading = strings.TrimSpace(heading)
	l.Label = strings.TrimSpace(label)
	if l.Target == "" && l.Heading == "" {
		return Link{}, false
	}
	return l, true
}

func shorten(s string) string {
	if r := []rune(s); len(r) > maxLineText {
		return string(r[:maxLineText-1]) + "…"
	}
	return s
}

// Resolve finds the note a link target points to, among notes (paths
// relative to the notes root, with "/"), seen from the note at from. Names
// match without regard to case or the .md extension. "folder/Note" matches
// a note whose path ends that way; "/folder/Note" only from the root. When
// several match, the one in from's folder wins, then the one nearest the
// root, then the first by name. An empty target is the note itself.
func Resolve(target, from string, notes []string) (string, bool) {
	t := strings.TrimSpace(strings.ReplaceAll(target, "\\", "/"))
	if t == "" {
		return from, from != ""
	}
	anchored := strings.HasPrefix(t, "/")
	t = strings.ToLower(Stem(strings.Trim(path.Clean("/"+t), "/")))
	if t == "" || t == "." {
		return "", false
	}
	var cands []string
	for _, n := range notes {
		if !IsNote(n) {
			continue
		}
		s := strings.ToLower(Stem(n))
		if s == t || (!anchored && strings.HasSuffix(s, "/"+t)) {
			cands = append(cands, n)
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	dir := path.Dir(from)
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if sa, sb := path.Dir(a) == dir, path.Dir(b) == dir; sa != sb {
			return sa
		}
		if da, db := strings.Count(a, "/"), strings.Count(b, "/"); da != db {
			return da < db
		}
		return strings.ToLower(a) < strings.ToLower(b)
	})
	return cands[0], true
}
