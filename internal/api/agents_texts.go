package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/notes"
)

// What AI agents may do with what the person writes in Browsy (agents.go):
// notes and recipes, which are plain text files. They read them whole, write
// new ones, and suggest changes to those that are there.

const (
	notesArea    = "notes"
	recipesArea  = "recipes"
	suggestTexts = "texts"

	mostRead = 20000 // characters told at a time
	around   = 60    // bytes kept beside a change, to find it again
)

// writings is a kind of text file an agent can be let into.
type writings struct {
	area, one string
	named     []string // as index.Query
	is        func(name string) bool
	notThat   module.Refused // to another file
	about     map[string]string
}

var planName = regexp.MustCompile(`(?i)^meal[ _-]?plan\b.*\.(md|markdown)$`) // as web/src/lib/mealplan.ts

var (
	noteTexts = writings{area: notesArea, one: "note", named: []string{"%.md", "%.markdown"}, is: notes.IsNote, notThat: "that isn’t a note: its name ends in .md",
		about: map[string]string{
			"find":  "Lists the person's notes (Markdown files), the ones changed last first, or those with these words in their name or in what is written.",
			"read":  "Tells what is written in a note.",
			"write": "Makes a new note, at once. It never replaces one that is there. Notes are Markdown, and [[Name of another note]] links to it.",
		}}
	recipeTexts = writings{area: recipesArea, one: "recipe", named: []string{"%.cook", "meal_plan%", "mealplan%", "pantry.conf"},
		is: func(name string) bool {
			return strings.EqualFold(path.Ext(name), ".cook") || strings.EqualFold(name, "pantry.conf") || planName.MatchString(name)
		}, notThat: "that isn’t a recipe: its name ends in .cook, or it is a Meal plan.md or a pantry.conf",
		about: map[string]string{
			"find":  "Lists the person's recipes, the ones changed last first, or those with these words in their name or in what is written, such as an ingredient. Meal plan.md is what they plan to eat, and pantry.conf what they have at home.",
			"read":  "Tells what is written in a recipe, a meal plan or a pantry. Recipes are Cooklang: @flour{200%g} is an ingredient, #oven{} a thing used, ~{20%minutes} a time, and what is between --- at the top is about it: title, servings, tags, source.",
			"write": "Makes a new recipe, at once, in Cooklang. It never replaces one that is there. Write each step as a paragraph, with @name{amount%unit} at each ingredient, #tool{} and ~{20%minutes}, and at the top between --- lines title, servings, tags and source. For a week of meals make Meal plan.md beside the recipes: \"## Week of 2027-01-04\", \"### Monday\", and a line \"- Dinner: [Soup](Soup.cook), 4 servings\" for each.",
		}}
)

func (s *Server) textTools(w writings) []module.Tool {
	file := module.Text("Its disk and path, such as " + map[string]string{notesArea: "media/Notes/Garden.md.", recipesArea: "media/Recipes/Soup.cook."}[w.area])
	tools := []module.Tool{
		{Name: "find", Title: "Find " + w.area, About: w.about["find"], Finds: true, Lately: map[string]module.Schema{"changed": {}},
			Args: module.Object(module.Page(module.Schema{"text": module.Text("Words in the name or in what is written."), "folder": module.Text("Only inside this folder, such as media/Documents, or a whole disk.")})),
			Do:   func(r *http.Request, args json.RawMessage) (any, error) { return s.tellTexts(r, w, args) }},
		{Name: "read", Title: "Read a " + w.one, About: w.about["read"] + " A long one comes in parts.",
			Args: module.Object(module.Schema{"file": file, "from": module.Number("Leave out this many characters, to read on.")}, "file"),
			Do:   func(r *http.Request, args json.RawMessage) (any, error) { return s.tellText(r, w, args) }},
		{Name: "write", Title: "Write a new " + w.one, About: w.about["write"] + " Its folder has to be there. Say where you put it.", Writes: true,
			Args: module.Object(module.Schema{"file": file, "text": module.Text("All that is in it.")}, "file", "text"),
			Do:   func(r *http.Request, args json.RawMessage) (any, error) { return s.agentWrites(r, w, args) }},
		{Name: "suggest_edits", Title: "Suggest changes to " + w.area, Do: func(r *http.Request, args json.RawMessage) (any, error) { return s.suggestEdits(r, w, args) },
			About: "Suggests other words for a part of a " + w.one + " that is there. Nothing changes until the person says yes, and they can undo it. Keep each part short, so they see what changes: give several rather than a long one.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"edits": module.List(module.Object(module.Schema{"file": file,
					"old": module.Text("What it says now, letter by letter, long enough to be there only once."), "new": module.Text("What it would say instead. Empty takes it out."),
					"why": module.Text("Only if this one has a reason of its own.")}, "file", "old", "new"), "At most 500.")}, "title", "why", "edits")},
	}
	if w.area != notesArea {
		return tools
	}
	return append(tools,
		module.Tool{Name: "add", Title: "Add to a note", About: "Writes something at the end of a note that is there, at once. What it says already stays, and so does an earlier version of it.", Writes: true,
			Args: module.Object(module.Schema{"file": file, "text": module.Text("What to add.")}, "file", "text"), Do: s.agentAdds},
		module.Tool{Name: "links", Title: "What links to a note", About: "Tells which notes link to a note, with the line that does.",
			Args: module.Object(module.Schema{"file": file}, "file"), Do: s.tellLinks})
}

func (s *Server) textSuggests(w writings) map[string]module.Suggests {
	return map[string]module.Suggests{suggestTexts: {
		Do:   func(r *http.Request, x module.Suggested) (string, error) { return s.takeEdit(r, w, x) },
		Undo: func(r *http.Request, x module.Suggested, was string) error { return s.undoEdit(r, w, x, was) }}}
}

// ---- reading ----

type toldText struct {
	File    string   `json:"file"`
	Changed string   `json:"changed"`
	Bytes   int64    `json:"bytes"`
	Tags    []string `json:"tags,omitempty"`
	Says    string   `json:"says,omitempty"` // around the words looked for
}

func (s *Server) tellTexts(r *http.Request, w writings, args json.RawMessage) (any, error) {
	var a struct {
		Text, Folder  string
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	names, scopes, err := s.searchScopes(r)
	if err != nil {
		return nil, err
	}
	limit, offset := module.HowMany(a.Limit), max(a.Offset, 0)
	q := index.Query{Text: a.Text, TagUser: userFrom(r).ID, TagWords: true, Disks: names, Scopes: scopes, Named: w.named, Limit: min(limit+offset+1, 500)}
	if strings.TrimSpace(a.Text) == "" { // all of them: any page
		q.Limit, q.Offset, offset = limit+1, offset, 0
	}
	if a.Folder != "" {
		var disk string
		disk, q.In = diskAnd(a.Folder)
		if !slices.Contains(names, disk) {
			return nil, module.Refused("there is no such folder")
		}
		q.Disks = []string{disk}
	}
	// Those with the words in their name first, then those that say them.
	var hits []index.Hit
	there := map[string]int{}
	for _, q.Content = range []bool{false, true} {
		if q.Content && (strings.TrimSpace(a.Text) == "" || !s.Cfg.ContentSearch) {
			break
		}
		res, err := s.Index.Search(r.Context(), q)
		if err != nil {
			return nil, err
		}
		for _, h := range res.Hits {
			at := path.Join(h.Disk, h.Path)
			if i, ok := there[at]; ok {
				hits[i].Snippet = h.Snippet
			} else if w.is(h.Name) {
				there[at] = len(hits)
				hits = append(hits, h)
			}
		}
	}
	hits = hits[min(offset, len(hits)):]
	more := len(hits) > limit
	hits = hits[:min(len(hits), limit)]
	refs := make([]hitRef, len(hits))
	for i := range hits {
		refs[i] = hitRef{disk: hits[i].Disk, path: hits[i].Path, tags: &hits[i].Tags, label: &hits[i].Label}
	}
	s.addHitTags(r.Context(), userFrom(r), refs)
	out := []toldText{}
	for _, h := range hits {
		out = append(out, toldText{path.Join(h.Disk, h.Path), dayOf(h.MTime), h.Size, h.Tags, strings.NewReplacer("\x01", "", "\x02", "").Replace(h.Snippet)})
	}
	return map[string]any{w.area: out, "more": more}, nil
}

// theText reads a file an agent names, if it is of this kind and the person
// has this access to it.
func (s *Server) theText(r *http.Request, w writings, file string, need Access) (string, module.File, error) {
	var at module.File
	at.Disk, at.Path = diskAnd(file)
	k := &module.Kept{}
	root, abs, ok := s.resolve(k, r, at.Disk, at.Path, need)
	if !ok {
		return "", at, k.Why()
	}
	at.Path = relTo(root, abs)
	if !w.is(path.Base(abs)) {
		return "", at, w.notThat
	}
	info, err := os.Stat(abs)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", at, module.Refused("there is no such file")
	case err != nil:
		return "", at, err
	case !info.Mode().IsRegular():
		return "", at, asRefused(errNotPlain)
	case info.Size() > maxEditSize:
		return "", at, module.Refused("too big to read (over 2 MB)")
	}
	at.Size, at.MTime = info.Size(), info.ModTime().Unix()
	b, err := os.ReadFile(abs)
	if err == nil && !looksText(b) {
		err = module.Refused("not a text file")
	}
	return string(b), at, err
}

func (s *Server) tellText(r *http.Request, w writings, args json.RawMessage) (any, error) {
	var a struct {
		File string
		From int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	text, at, err := s.theText(r, w, a.File, Read)
	if err != nil {
		return nil, err
	}
	all := []rune(text)
	part := all[min(max(a.From, 0), len(all)):]
	return map[string]any{"file": path.Join(at.Disk, at.Path), "text": string(part[:min(len(part), mostRead)]), "characters": len(all), "more": len(part) > mostRead,
		"mayChange": s.accessAt(userFrom(r), at.Disk, at.Path) == Write}, nil
}

func (s *Server) tellLinks(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ File string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	disk, rel := diskAnd(a.File)
	ask := r.Clone(r.Context())
	q := ask.URL.Query()
	q.Set("disk", disk)
	q.Set("path", rel)
	ask.URL.RawQuery = q.Encode()
	k := &module.Kept{}
	s.notesBacklinks(k, ask)
	if err := k.Why(); err != nil {
		return nil, err
	}
	var said struct {
		Root      string
		Backlinks []backlink
		Truncated bool
	}
	if err := json.Unmarshal(k.Body.Bytes(), &said); err != nil {
		return nil, err
	}
	type told struct {
		File  string   `json:"file"`
		Lines []string `json:"lines"`
	}
	out := []told{}
	for _, b := range said.Backlinks {
		t := told{File: path.Join(disk, said.Root, b.Path)}
		for _, l := range b.Lines {
			t.Lines = append(t.Lines, l.Text)
		}
		out = append(out, t)
	}
	return map[string]any{"linkedFrom": out, "more": said.Truncated}, nil
}

// ---- writing ----

func (s *Server) agentWrites(r *http.Request, w writings, args json.RawMessage) (any, error) {
	var a struct{ File, Text string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	disk, rel := diskAnd(a.File)
	switch {
	case rel == "" || !w.is(path.Base(rel)):
		return nil, w.notThat
	case strings.TrimSpace(a.Text) == "":
		return nil, module.Refused("there is nothing to write")
	}
	if err := s.saveText(r, module.File{Disk: disk, Path: rel}, true, a.Text); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = module.Refused("there is no such folder")
		}
		return nil, asRefused(err)
	}
	return map[string]string{"made": path.Join(disk, rel)}, nil
}

func (s *Server) agentAdds(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ File, Text string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Text) == "" {
		return nil, module.Refused("there is nothing to write")
	}
	text, at, err := s.theText(r, noteTexts, a.File, Write)
	if err != nil {
		return nil, err
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	added := strings.TrimRight(a.Text, "\n") + "\n"
	return map[string]string{"addedTo": path.Join(at.Disk, at.Path)}, asRefused(s.saveText(r, at, false, linesLike(text+added, text)))
}

// linesLike ends the lines of t as those of a file do.
func linesLike(t, file string) string {
	t = strings.ReplaceAll(t, "\r\n", "\n")
	if strings.Contains(file, "\r\n") {
		t = strings.ReplaceAll(t, "\n", "\r\n")
	}
	return t
}

// saveText makes a file, or puts text in one that is as it was read. What it
// said before stays as a version.
func (s *Server) saveText(r *http.Request, at module.File, fresh bool, text string) error {
	if len(text) > maxEditSize {
		return module.Refused("too big to save here (over 2 MB)")
	}
	if !looksText([]byte(text)) {
		return module.Refused("not a text file")
	}
	was, did := &at, "edit"
	if fresh {
		was, did = nil, "newfile"
	}
	err := moduleHost{s, filesArea}.Save(r, at.Disk, at.Path, was, strings.NewReader(text), int64(len(text)))
	switch {
	case errors.Is(err, module.ErrChanged):
		return module.Refused("the file changed meanwhile")
	case err != nil:
		return err
	}
	s.audit(r, did, at.Disk, at.Path, map[string]int{"size": len(text)})
	return nil
}

// ---- changes, once the person says yes ----

func (s *Server) suggestEdits(r *http.Request, w writings, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Edits      []struct{ File, Old, New, Why string }
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Edits) > mostSuggested {
		return nil, module.Refused("suggest at most 500 things at a time")
	}
	not, items := []module.NotSuggested{}, []module.Suggested{}
	for _, e := range a.Edits {
		text, at, err := s.theText(r, w, e.File, Write)
		if err == nil {
			_, err = oneChange(text, e.Old, e.New)
		}
		if err == nil && (utf8.RuneCountInString(e.Old) > mostRead || utf8.RuneCountInString(e.New) > mostRead) {
			err = module.Refused("that is too long to look at: suggest smaller parts")
		}
		var no module.Refused
		if errors.As(err, &no) {
			not = append(not, module.NotSuggested{Key: e.File, Why: string(no)})
			continue
		}
		if err != nil {
			return nil, err
		}
		name := path.Base(at.Path)
		items = append(items, module.Suggested{Key: path.Join(at.Disk, at.Path), Name: strings.TrimSuffix(name, path.Ext(name)), Disk: at.Disk, Path: at.Path, Why: e.Why,
			Changes: []module.Change{{Field: "text", From: e.Old, To: e.New}}})
	}
	n, more, err := moduleHost{s, w.area}.Suggest(r, suggestTexts, a.Title, a.Why, items)
	if err != nil {
		return nil, err
	}
	return map[string]any{"suggested": n, "leftOut": append(not, more...)}, nil
}

// edited is a text with one part of it changed, and what is around that part.
type edited struct {
	text   string
	Before string `json:"before"`
	After  string `json:"after"`
}

func oneChange(text, from, to string) (e edited, err error) {
	from, to = linesLike(from, text), linesLike(to, text)
	i := strings.Index(text, from)
	switch {
	case from == "":
		return e, module.Refused("say what it says now")
	case from == to:
		return e, module.Refused("it says that already")
	case i < 0:
		return e, module.Refused("it doesn’t say that, letter by letter")
	case strings.Contains(text[i+1:], from):
		return e, module.Refused("it says that more than once: give more of it")
	}
	after := text[i+len(from):]
	e.text = text[:i] + to + after
	e.Before, e.After = strings.ToValidUTF8(text[max(i-around, 0):i], ""), strings.ToValidUTF8(after[:min(len(after), around)], "")
	return e, nil
}

func (s *Server) takeEdit(r *http.Request, w writings, x module.Suggested) (string, error) {
	text, at, err := s.theText(r, w, path.Join(x.Disk, x.Path), Write)
	if err != nil {
		return "", err
	}
	e, err := oneChange(text, x.Changes[0].From, x.Changes[0].To)
	if err != nil {
		return "", module.Refused("it was changed meanwhile, and says something else now")
	}
	if err := s.saveText(r, at, false, e.text); err != nil {
		return "", asRefused(err)
	}
	b, err := json.Marshal(e)
	return string(b), err
}

func (s *Server) undoEdit(r *http.Request, w writings, x module.Suggested, was string) error {
	var e edited
	if err := json.Unmarshal([]byte(was), &e); err != nil {
		return err
	}
	text, at, err := s.theText(r, w, path.Join(x.Disk, x.Path), Write)
	if err != nil {
		return err
	}
	c := x.Changes[0]
	back, err := oneChange(text, e.Before+linesLike(c.To, text)+e.After, e.Before+linesLike(c.From, text)+e.After)
	if err != nil && c.To != "" { // what is beside it changed
		back, err = oneChange(text, c.To, c.From)
	}
	if err != nil {
		return module.Refused("it was changed meanwhile, and says something else now")
	}
	return asRefused(s.saveText(r, at, false, back.text))
}
