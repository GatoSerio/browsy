package module

import "testing"

func TestCopyNamed(t *testing.T) {
	for name, want := range map[string]bool{
		"a/Emma.epub": false, "a/Emma (copy).epub": true, "Emma (copy 2).epub": true, "Emma - Copy.epub": true, "Emma copy 3.epub": true,
		"Emma (1).epub": true, "Emma (1815).epub": false, "Copy of Emma.epub": true, "Emma - cópia.epub": true, "Copycat.epub": false,
		"The Copy.epub": true, "Dune 2.epub": false,
	} {
		if got := CopyNamed(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
