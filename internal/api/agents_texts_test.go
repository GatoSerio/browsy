package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentsTexts(t *testing.T) {
	e, admin, ana := filesEnv(t)
	media := filepath.Join(e.disks, "media")
	for p, b := range map[string]string{
		"Notes/Garden.md": "# Garden\r\nPlant tomatoes in May.\r\nWater [[Tools]] daily.\r\n", "Notes/Tools.md": "Spade", "Notes/.notes": "", "Private/Diary.md": "secret",
		"Scans/Ana.md": "Ana's", "Recipes/Soup.cook": "Boil @leeks{2} and @potatoes{300%g}.\n", "Recipes/Meal plan.md": "# Meal plan\n", "Recipes/pantry.conf": "[fridge]\nleeks = \"2\"\n",
	} {
		writeFile(t, filepath.Join(media, p), []byte(b))
	}
	srvOf(e).Cfg.ContentSearch = false
	if err := srvOf(e).Index.ScanDisk(t.Context(), "media"); err != nil {
		t.Fatal(err)
	}
	says := func(p string) string {
		b, _ := os.ReadFile(filepath.Join(media, p))
		return string(b)
	}
	a, _, _ := admin.agent("Claude", "notes", "recipes")
	n, _, _ := admin.agent("Notes", "notes")
	b, _, _ := ana.agent("Muse", "notes", "recipes")

	names := func(who tAgent, area string, args map[string]any) string {
		t.Helper()
		var l map[string]any
		who.gets(area+"_find", args, &l)
		out := []string{}
		for _, f := range l[area].([]any) {
			out = append(out, filepath.Base(f.(map[string]any)["file"].(string)))
		}
		return strings.Join(out, " ")
	}
	if s := names(a, "notes", map[string]any{"text": "garden"}); s != "Garden.md" {
		t.Fatal(s)
	}
	if s := names(a, "notes", map[string]any{}); len(strings.Fields(s)) != 6 {
		t.Fatal(s)
	}
	if s := names(b, "notes", map[string]any{}); s != "Ana.md" {
		t.Fatal(s)
	}
	if s := names(a, "recipes", map[string]any{"folder": "media/Recipes"}); len(strings.Fields(s)) != 4 || strings.Contains(s, "Garden") {
		t.Fatal(s)
	}

	var read struct {
		Text      string
		MayChange bool
		More      bool
	}
	if a.gets("notes_read", map[string]any{"file": "media/Notes/Garden.md", "from": 2}, &read); !strings.HasPrefix(read.Text, "Garden") || !read.MayChange || read.More {
		t.Fatalf("%+v", read)
	}
	a.no("notes_read", map[string]any{"file": "media/Scans/notes.txt"}, "isn’t a note")
	a.no("notes_read", map[string]any{"file": "media/Recipes/Soup.cook"}, "isn’t a note")
	a.no("recipes_read", map[string]any{"file": "media/Notes/Garden.md"}, "isn’t a recipe")
	b.no("notes_read", map[string]any{"file": "media/Private/Diary.md"}, "")
	os.Symlink(filepath.Join(media, "Scans/.env"), filepath.Join(media, "Notes/env.md"))
	a.no("notes_read", map[string]any{"file": "media/Notes/env.md"}, "")
	var links struct{ LinkedFrom []struct{ File string } }
	if a.gets("notes_links", map[string]any{"file": "media/Notes/Tools.md"}, &links); len(links.LinkedFrom) != 1 || links.LinkedFrom[0].File != "media/Notes/Garden.md" {
		t.Fatalf("%+v", links)
	}

	// New ones at once, over nothing.
	a.gets("notes_write", map[string]any{"file": "media/Notes/Ideas.md", "text": "One"}, nil)
	a.no("notes_write", map[string]any{"file": "media/Notes/Ideas.md", "text": "Two"}, "name already")
	a.no("notes_write", map[string]any{"file": "media/Nowhere/Ideas.md", "text": "Two"}, "no such folder")
	a.no("notes_write", map[string]any{"file": "media/Notes/run.sh", "text": "rm"}, "isn’t a note")
	a.no("recipes_write", map[string]any{"file": "media/Notes/Ideas2.md", "text": "Two"}, "isn’t a recipe")
	b.no("notes_write", map[string]any{"file": "media/Trips/x.md", "text": "Two"}, "read-only")
	a.gets("recipes_write", map[string]any{"file": "media/Recipes/Tea.cook", "text": "Boil @water{1%l}."}, nil)
	a.gets("notes_add", map[string]any{"file": "media/Notes/Garden.md", "text": "Prune roses.\nRest."}, nil)
	const garden = "# Garden\r\nPlant tomatoes in May.\r\nWater [[Tools]] daily.\r\nPrune roses.\r\nRest.\r\n"
	if s := says("Notes/Garden.md"); s != garden {
		t.Fatalf("%q", s)
	}
	if s := admin.ok("GET", "/api/fs/versions?disk=media&path=Notes/Garden.md", nil, 200); !strings.Contains(string(s), "size") {
		t.Fatal(string(s))
	}

	// Changes wait for a yes.
	var out tOut
	a.gets("notes_suggest_edits", map[string]any{"title": "Tidy", "why": "sure", "edits": []map[string]any{
		{"file": "media/Notes/Garden.md", "old": "in May.\nWater", "new": "in April.\nWater"},
		{"file": "media/Notes/Garden.md", "old": "Rest.\n", "new": ""},
		{"file": "media/Notes/Garden.md", "old": "e", "new": "a"},
		{"file": "media/Notes/Garden.md", "old": "cabbages", "new": "a"},
	}}, &out)
	if out.Suggested != 2 || len(out.LeftOut) != 2 || says("Notes/Garden.md") != garden {
		t.Fatalf("%+v", out)
	}
	items := admin.suggestion(admin.suggestions()[0].ID)
	if w := admin.answers("yes", items[0].ID, items[1].ID); len(w) != 0 {
		t.Fatal(w)
	}
	if s := says("Notes/Garden.md"); s != "# Garden\r\nPlant tomatoes in April.\r\nWater [[Tools]] daily.\r\nPrune roses.\r\n" {
		t.Fatalf("%q", s)
	}
	if w := admin.answers("undo", items[0].ID, items[1].ID); len(w) != 0 || says("Notes/Garden.md") != garden {
		t.Fatal(w, says("Notes/Garden.md"))
	}
	admin.answers("wait", items[0].ID)
	writeFile(t, filepath.Join(media, "Notes/Garden.md"), []byte("Nothing left"))
	if w := admin.answers("yes", items[0].ID); len(w) != 1 || says("Notes/Garden.md") != "Nothing left" {
		t.Fatal(w)
	}

	if s := strings.Join(n.tools(), " "); strings.Contains(s, "recipes_") || strings.Contains(s, "files_") {
		t.Fatal(s)
	}
}
