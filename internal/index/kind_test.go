package index

import "testing"

func TestKind(t *testing.T) {
	for name, want := range map[string]string{
		"Notes.md":        "text",
		"Tiramisu.cook":   "text", // Cooklang recipes: previewed as recipes, edited, searched by content
		"Pancakes.COOK":   "text",
		"photo.jpg":       "image",
		"archive.tar.gz":  "archive",
		"no-extension":    "other",
		"Makefile":        "text",
		"Dockerfile":      "text",
		".gitignore":      "text",
		"init.lua":        "text",
		"fix.patch":       "text",
		"clip.ts":         "text", // TypeScript wins over MPEG-TS, as before
		"cookbook.cookie": "other",
		"Dune.m4b":        "audio", // audiobooks
		"Live.mka":        "audio",
	} {
		if got := Kind(name, false); got != want {
			t.Errorf("Kind(%q) = %q, want %q", name, got, want)
		}
	}
}
