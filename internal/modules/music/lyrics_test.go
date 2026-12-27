package music

import (
	"strings"
	"testing"
)

func TestLongLyrics(t *testing.T) {
	for name, s := range map[string]string{
		"one line at many times": strings.Repeat("[00:01]", 101) + strings.Repeat("é", 1_000_000),
		"word by word":           strings.Repeat("[00:01]", 101) + strings.Repeat("<00:01>", 140_000),
		"many lines":             strings.Repeat("[00:01][00:02][00:03]la\n", 200_000),
		"without times":          strings.Repeat(strings.Repeat("x", 5000)+"\n", 5000),
	} {
		lines, _ := parseLyrics(s)
		size := 0
		for _, l := range lines {
			size += len(l.text)
		}
		if len(lines) > mostLines+101 || size > longestWords+101*longestLine {
			t.Errorf("%s: %d lines, %d bytes", name, len(lines), size)
		}
	}
	lines, synced := parseLyrics("[00:01.00][00:03]First <00:01.50>line\n[00:02]Second")
	if !synced || len(lines) != 3 || lines[0].text != "First line" || lines[1].text != "Second" || lines[2].at != 3000 {
		t.Fatal(lines, synced)
	}
}
