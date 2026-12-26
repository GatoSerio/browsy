package notes

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	text := "# Title\nSee [[Other Note]] and [[folder/Deep|the deep one]].\n" +
		"Inline `[[not a link]]` and ``[[nor this]]``.\n" +
		"```\n[[in code]]\n```\n" +
		"| a | [[Table\\|alias]] |\n" +
		"Heading link [[Other Note#Part two]] and [[#Local]] and ![[Embed]] and [[]] and [[broken\n"
	got := Parse(text)
	type tl struct {
		Target, Heading, Label string
		Line                   int
	}
	var short []tl
	for _, l := range got {
		short = append(short, tl{l.Target, l.Heading, l.Label, l.Line})
	}
	want := []tl{
		{"Other Note", "", "", 2},
		{"folder/Deep", "", "the deep one", 2},
		{"Table", "", "alias", 7},
		{"Other Note", "Part two", "", 8},
		{"", "Local", "", 8},
		{"Embed", "", "", 8},
	}
	if !reflect.DeepEqual(short, want) {
		t.Fatalf("got %+v\nwant %+v", short, want)
	}
	if got[0].Text != "See [[Other Note]] and [[folder/Deep|the deep one]]." {
		t.Errorf("text %q", got[0].Text)
	}
}

func TestResolve(t *testing.T) {
	notes := []string{
		"Index.md",
		"Projects/Garden.md",
		"Archive/Garden.md",
		"Archive/old/Garden.md",
		"Projects/Plan.markdown",
		"Daily/2026-12-11.md",
		"readme.txt",
	}
	cases := []struct{ target, from, want string }{
		{"index", "Daily/2026-12-11.md", "Index.md"},
		{"INDEX.md", "Daily/2026-12-11.md", "Index.md"},
		{"Garden", "Projects/Plan.markdown", "Projects/Garden.md"}, // same folder first
		{"Garden", "Index.md", "Archive/Garden.md"},                // then nearest the root, then by name
		{"Garden", "Archive/old/x.md", "Archive/old/Garden.md"},
		{"old/garden", "Index.md", "Archive/old/Garden.md"},
		{"archive/garden", "Projects/Plan.markdown", "Archive/Garden.md"},
		{"/Garden", "Index.md", ""}, // anchored: only from the root
		{"/Projects/Garden", "Index.md", "Projects/Garden.md"},
		{"plan", "Index.md", "Projects/Plan.markdown"},
		{"rden", "Index.md", ""}, // whole names only
		{"readme", "Index.md", ""},
		{"Missing", "Index.md", ""},
		{"../Index", "Daily/2026-12-11.md", "Index.md"},
		{"", "Index.md", "Index.md"},
	}
	for _, c := range cases {
		got, ok := Resolve(c.target, c.from, notes)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("Resolve(%q from %q) = %q %v, want %q", c.target, c.from, got, ok, c.want)
		}
	}
}
