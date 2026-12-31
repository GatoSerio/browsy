package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/disks"
	"github.com/GatoSerio/browsy/internal/dupes"
	"github.com/GatoSerio/browsy/internal/extract"
	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/similar"
	"github.com/GatoSerio/browsy/internal/thumbs"
)

// What AI agents may do with files (agents.go): find them, change the
// person's own tags, and suggest names and folders. To an agent a file is its
// disk and path: "media/Photos/beach.jpg".

const (
	filesArea   = "files"
	suggestMove = "place"

	mostTagged = 200
	mostSeen   = 6
	beginsLong = 3000 // characters of a document
)

var fileKinds = []string{"folder", "image", "video", "audio", "pdf", "document", "text", "archive", "other"}

func (s *Server) filesTools() []module.Tool {
	file := module.Text("Its disk and path, such as media/Photos/beach.jpg.")
	return append([]module.Tool{
		{Name: "overview", Title: "The disks at a glance", Args: module.Object(module.Schema{}), Do: s.tellDisks,
			About: "Lists the disks the person sees, with the space on each and what fills it, and the person's tags. Start here."},
		{Name: "find", Title: "Find files", Do: s.tellFound, Finds: true, Lately: map[string]module.Schema{"changed": {"sort": "newest"}},
			About: "Lists files and folders by name, kind, place, size, date or tag, but not by what is in them. Everything asked for must fit.",
			Args: module.Object(module.Page(module.Schema{
				"text":    module.Text("Words in the name or path, or the first letters of a tag."),
				"folder":  module.Text("Only inside this folder, such as media/Photos, or a whole disk."),
				"kind":    module.OneOf("Only these.", fileKinds...),
				"tag":     module.Text("With this tag of the person's."),
				"from":    module.Text("Changed on this day or later: 2024-01-31."),
				"to":      module.Text("Changed on this day or before."),
				"minSize": module.Number("At least this many bytes."),
				"maxSize": module.Number("At most this many bytes."),
				"sort":    module.OneOf("In what order; what fits best first unless you say.", module.Names(fileOrders)...),
			}))},
		{Name: "folder", Title: "What is in a folder", Do: s.tellFolder,
			About: "Lists what is directly in a folder, by name. For a folder in it, tells how much it holds.",
			Args:  module.Object(module.Page(module.Schema{"folder": module.Text("Such as media/Photos, or a disk.")}), "folder")},
		{Name: "space", Title: "What fills a folder", Do: s.tellSpace,
			About: "Tells what takes the most space in a folder or a disk, the largest first, and how much each kind of file takes.",
			Args:  module.Object(module.Schema{"folder": module.Text("Such as media/Photos, or a disk.")}, "folder")},
		{Name: "duplicates", Title: "Files here twice", Do: s.tellTwice,
			About: "Lists files that are here more than once, as Browsy found when it last looked, those that waste most first. same: exactly the same. alike: pictures that look alike. You can't remove any: the person does, under Duplicates and Similar.",
			Args:  module.Object(module.Page(module.Schema{"what": module.OneOf("Which.", "same", "alike")}), "what")},
		{Name: "look", Title: "See some files", Looks: true, Do: s.agentSees,
			About: "Shows up to 6 files: a small picture of a photo, nine moments of a video, a page of a PDF, large enough to read, or a cover. For other documents and notes, the first words. Good for naming scans and photos.",
			Args: module.Object(module.Schema{"files": module.List(file, "Which ones."), "page": module.Number("For PDFs: this page, not the first."),
				"large": module.Schema{"type": "boolean", "description": "Photos in a larger size, to read what is written in them."}}, "files")},
		{Name: "tag", Title: "Tag files, and favourites", Writes: true, Do: s.agentTags,
			About: "Puts the person's own tags and colour on files and folders or among their favourites, or takes them off, at once. Nobody else sees them, and the files stay as they are. A tag also makes an album of photos from any folder: files_photos with that tag shows it.",
			Args: module.Object(module.Schema{"files": module.List(file, "At most 200."), "add": module.List(module.Text("A tag."), "Tags to put on."), "remove": module.List(module.Text("A tag."), "Tags to take off."),
				"colour": module.OneOf("Its colour, or none to take it off.", append(module.Names(labelColors), "none")...), "favorite": module.Schema{"type": "boolean"}}, "files")},
		{Name: "suggest_places", Title: "Suggest names and folders", Do: s.suggestPlaces,
			About: "Suggests another name or folder for files and folders. Nothing moves until the person says yes, and they can undo it. A folder moves with all that is in it, on the same disk. Folders that aren't there yet are made. Nothing is ever replaced.",
			Args: module.Object(module.Schema{"title": module.Text("What this is, in a few words, for the person."), "why": module.Text("Why, and how sure you are."),
				"files": module.List(module.Object(module.Schema{"file": file, "name": module.Text("Its new name, with the same ending."), "folder": module.Text("The folder it goes to, with its disk, such as media/Bills/2024."), "why": module.Text("Only if this one has a reason of its own.")}, "file"), "At most 500.")}, "title", "why", "files")},
	}, s.photoTools()...)
}

func (s *Server) filesSuggests() map[string]module.Suggests {
	return map[string]module.Suggests{suggestMove: {Do: s.takeMove, Undo: s.undoMove}}
}

// diskAnd takes "media/Photos/a.jpg" apart.
func diskAnd(file string) (disk, rel string) {
	disk, rel, _ = strings.Cut(strings.Trim(file, "/"), "/")
	return disk, cleanRel(rel)
}

// ---- looking ----

type toldFile struct {
	File    string   `json:"file"`
	Kind    string   `json:"kind"`
	Bytes   *int64   `json:"bytes,omitempty"` // of a folder: all in it, if known
	Files   int64    `json:"files,omitempty"` // in a folder
	Changed string   `json:"changed"`
	Tags    []string `json:"tags,omitempty"`
	Colour  string   `json:"colour,omitempty"`
}

func dayOf(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

func (s *Server) tellDisks(r *http.Request, _ json.RawMessage) (any, error) {
	ctx, u := r.Context(), userFrom(r)
	list, err := disks.List(s.Cfg.DisksRoot, s.Cfg.RequireMount)
	if err != nil {
		return nil, err
	}
	type kind struct {
		Kind  string `json:"kind"`
		Bytes int64  `json:"bytes"`
		Files int64  `json:"files"`
	}
	type disk struct {
		Disk      string   `json:"disk"`
		Bytes     uint64   `json:"bytes,omitempty"`
		Free      uint64   `json:"freeBytes,omitempty"`
		MayChange bool     `json:"mayChange"`
		Folders   []string `json:"onlyFolders,omitempty"` // when it isn't all open to them
		Kinds     []kind   `json:"kinds,omitempty"`
	}
	p, out := s.permsFor(u), []disk{}
	for _, d := range list {
		if !p.Visible(d.Name) {
			continue
		}
		t := disk{Disk: d.Name, MayChange: s.accessAt(u, d.Name, "") == Write}
		if s.wholeDisk(u, d.Name) >= Read {
			t.Bytes, t.Free = d.TotalBytes, d.FreeBytes
			has, err := s.Index.Usage(ctx, d.Name, "", 1)
			if err != nil {
				return nil, err
			}
			for _, k := range has.Kinds {
				t.Kinds = append(t.Kinds, kind{k.Kind, k.Size, k.Files})
			}
		} else if p.At(d.Name, "") < Read {
			t.Folders, _ = p.Scope(d.Name)
		}
		out = append(out, t)
	}
	tags, err := s.tagsUsed(ctx, u)
	return map[string]any{"disks": out, "tags": tags}, err
}

var fileOrders = map[string]string{"name": "name", "newest": "-mtime", "oldest": "mtime", "largest": "-size", "smallest": "size"}

func (s *Server) tellFound(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Text, Folder, Kind, Tag, From, To, Sort string
		MinSize, MaxSize                        int64
		Limit, Offset                           int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if a.Kind != "" && !slices.Contains(fileKinds, a.Kind) {
		return nil, module.Refused("there is no kind " + strconv.Quote(a.Kind))
	}
	if a.Sort != "" && fileOrders[a.Sort] == "" {
		return nil, module.Refused("there is no order " + strconv.Quote(a.Sort))
	}
	names, scopes, err := s.searchScopes(r)
	if err != nil {
		return nil, err
	}
	u := userFrom(r)
	q := index.Query{Text: a.Text, TagUser: u.ID, TagWords: true, Disks: names, Scopes: scopes, Kind: a.Kind, MinSize: a.MinSize, MaxSize: a.MaxSize,
		Sort: fileOrders[a.Sort], Limit: module.HowMany(a.Limit), Offset: max(a.Offset, 0)}
	if a.Folder != "" {
		var disk string
		disk, q.In = diskAnd(a.Folder)
		if !slices.Contains(names, disk) {
			return nil, module.Refused("there is no disk " + strconv.Quote(disk))
		}
		q.Disks = []string{disk}
	}
	if t := cleanTag(a.Tag); t != "" {
		q.Tags = []string{t}
	}
	for _, d := range []struct {
		day   string
		at    *int64
		after int
	}{{a.From, &q.After, 0}, {a.To, &q.Before, 1}} {
		if d.day == "" {
			continue
		}
		t, err := time.ParseInLocation(time.DateOnly, d.day, time.Local)
		if err != nil {
			return nil, module.Refused("write days like 2024-01-31")
		}
		*d.at = t.AddDate(0, 0, d.after).Unix()
	}
	res, err := s.Index.Search(r.Context(), q)
	if err != nil {
		return nil, err
	}
	refs := make([]hitRef, len(res.Hits))
	for i := range res.Hits {
		h := &res.Hits[i]
		refs[i] = hitRef{disk: h.Disk, path: h.Path, tags: &h.Tags, label: &h.Label}
	}
	s.addHitTags(r.Context(), u, refs)
	out := []toldFile{}
	for _, h := range res.Hits {
		t := toldFile{File: path.Join(h.Disk, h.Path), Kind: h.Kind, Changed: dayOf(h.MTime), Tags: h.Tags, Colour: h.Label}
		if !h.IsDir {
			t.Bytes = &h.Size
		}
		out = append(out, t)
	}
	return map[string]any{"files": out, "total": res.Total, "more": q.Offset+len(out) < res.Total}, nil
}

func (s *Server) tellFolder(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Folder        string
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	disk, rel := diskAnd(a.Folder)
	w := &module.Kept{}
	root, abs, ok := s.resolveTo(w, r, disk, rel, Read, true)
	if !ok {
		return nil, w.Why()
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return nil, module.Refused("there is no such folder")
	}
	rel = relTo(root, abs)
	u := userFrom(r)
	p := s.permsFor(u)
	all, err := entriesIn(p, disk, rel, abs)
	if err != nil {
		return nil, err
	}
	s.addFolderSizes(p, disk, rel, all)
	slices.SortFunc(all, func(a, b entry) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	tags, limit, out := s.tagsIn(r.Context(), u, disk, rel), module.HowMany(a.Limit), []toldFile{}
	from := min(max(a.Offset, 0), len(all))
	for _, e := range all[from:min(from+limit, len(all))] {
		t := toldFile{File: path.Join(disk, rel, e.Name), Kind: index.Kind(e.Name, e.IsDir), Changed: dayOf(e.MTime), Files: e.Files}
		if !e.IsDir || e.Sized {
			t.Bytes = &e.Size
		}
		if x := tags[e.Name]; x != nil {
			t.Tags, t.Colour = x.Tags, x.Label
		}
		out = append(out, t)
	}
	return map[string]any{"files": out, "total": len(all), "more": from+len(out) < len(all), "mayChange": s.accessAt(u, disk, rel) == Write}, nil
}

func (s *Server) tellSpace(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ Folder string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	disk, rel := diskAnd(a.Folder)
	w := &module.Kept{}
	root, abs, ok := s.resolve(w, r, disk, rel, Read)
	if !ok || !s.checkTree(w, r, disk, relTo(root, abs), Read) {
		return nil, w.Why()
	}
	use, err := s.Index.Usage(r.Context(), disk, relTo(root, abs), 50)
	if err != nil {
		return nil, err
	}
	return map[string]any{"bytes": use.Total.Size, "files": use.Total.Files, "largest": use.Children, "kinds": use.Kinds, "ready": use.Indexed}, nil
}

func (s *Server) tellTwice(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		What          string
		Limit, Offset int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	whole, err := s.readableDisks(r)
	if err != nil {
		return nil, err
	}
	if len(whole) == 0 {
		return nil, module.Refused("only for someone who can open a whole disk")
	}
	type group struct {
		Bytes int64    `json:"bytes"` // of each if they are the same, else of all
		Files []string `json:"files"`
	}
	out, total, limit, offset := []group{}, 0, module.HowMany(a.Limit), max(a.Offset, 0)
	told := map[string]any{}
	switch a.What {
	case "same":
		res, err := s.Dupes.Groups(r.Context(), dupes.Query{Disks: whole, Limit: limit, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, g := range res.Groups {
			x := group{Bytes: g.Size}
			for _, c := range g.Copies {
				x.Files = append(x.Files, path.Join(c.Disk, c.Path))
			}
			out = append(out, x)
		}
		total, told["wastedBytes"] = res.Total, res.Wasted
		if last := s.lastDupeScan(r.Context()); last != nil {
			told["looked"] = dayOf(last.StartedAt)
		} else {
			told["looked"] = "never: the person can start it, under Duplicates"
		}
	case "alike":
		res, err := s.Similar.Groups(r.Context(), similar.Query{Disks: whole, Threshold: 5, Limit: limit, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, g := range res.Groups {
			x := group{Bytes: g.Bytes}
			for _, i := range g.Images {
				x.Files = append(x.Files, path.Join(i.Disk, i.Path))
			}
			out = append(out, x)
		}
		total, told["pictures"], told["lookedAt"] = res.Total, res.Images, res.Hashed
	default:
		return nil, module.Refused("what is same or alike")
	}
	told["groups"], told["total"], told["more"] = out, total, offset+len(out) < total
	return told, nil
}

// ---- pictures ----

var noPictures = module.Refused("the person doesn't let you see pictures")

func (h moduleHost) Picture(r *http.Request, disk, rel string, page int) ([]byte, error) {
	return h.s.pictureOf(r, disk, rel, page, 600)
}

// pictureOf shows an agent a file, made as for the web app and kept with
// those.
func (s *Server) pictureOf(r *http.Request, disk, rel string, page, size int) ([]byte, error) {
	if a := agentFrom(r); a == nil || !a.Pictures {
		return nil, noPictures
	}
	w := &module.Kept{}
	_, abs, ok := s.resolve(w, r, disk, rel, Read)
	if !ok {
		return nil, w.Why()
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return nil, module.Refused("there is no such file")
	}
	var at string
	switch kind := index.Kind(info.Name(), false); {
	case kind == "video":
		at, err = s.Thumbs.Sheet(r.Context(), abs, info)
	case kind == "pdf":
		at, err = s.Thumbs.Page(r.Context(), abs, info, max(page, 1))
	default:
		at, _, err = s.Thumbs.Get(r.Context(), abs, info, size)
	}
	if errors.Is(err, thumbs.ErrNoThumb) {
		return nil, module.NoPicture
	}
	if err != nil {
		return nil, err
	}
	thumbs.Touch(at)
	return os.ReadFile(at)
}

// begins is the first text of a document or a note; "" if there is none.
// Settings and programs aren't told: they may hold passwords.
func (s *Server) begins(r *http.Request, disk, rel string) string {
	kind := index.Kind(path.Base(rel), false)
	if kind != "document" && !slices.Contains([]string{".txt", ".md", ".markdown"}, strings.ToLower(path.Ext(rel))) {
		return ""
	}
	_, abs, ok := s.resolve(&module.Kept{}, r, disk, rel, Read)
	if !ok {
		return ""
	}
	t, err := extract.Text(r.Context(), abs, path.Base(abs), kind)
	if err != nil {
		return ""
	}
	return shortText(t, beginsLong)
}

func (s *Server) agentSees(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Files []string
		Page  int
		Large bool
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Files) == 0 || len(a.Files) > mostSeen {
		return nil, module.Refused("ask for 1 to 6 files")
	}
	size := 600
	if a.Large {
		size = 1600
	}
	told, seen := []map[string]any{}, module.Seen{}
	for _, f := range a.Files {
		o := map[string]any{"file": f}
		disk, rel := diskAnd(f)
		b, err := s.pictureOf(r, disk, rel, a.Page, size)
		var no module.Refused
		switch {
		case errors.As(err, &no):
			o["picture"] = string(no)
			if t := s.begins(r, disk, rel); t != "" && no == module.NoPicture {
				o["begins"] = t
			}
		case err != nil:
			return nil, err
		default:
			seen.Pictures = append(seen.Pictures, b)
			o["picture"] = len(seen.Pictures)
		}
		told = append(told, o)
	}
	seen.Told = map[string]any{"files": told}
	return seen, nil
}

// ---- tags ----

func (s *Server) agentTags(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Files, Add, Remove []string
		Colour             string
		Favorite           *bool
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	var label *string
	if a.Colour != "" {
		if a.Colour != "none" && !labelColors[a.Colour] {
			return nil, module.Refused("there is no colour " + strconv.Quote(a.Colour))
		}
		c := strings.TrimSuffix(a.Colour, "none")
		label = &c
	}
	add, remove := cleanTags(a.Add), cleanTags(a.Remove)
	switch {
	case len(a.Files) == 0 || len(a.Files) > mostTagged:
		return nil, module.Refused("name 1 to 200 files")
	case len(add)+len(remove) == 0 && label == nil && a.Favorite == nil:
		return nil, module.Refused("say which tags or colour, or favorite")
	}
	not, n := []module.NotSuggested{}, 0
	for _, f := range a.Files {
		disk, rel := diskAnd(f)
		w := &module.Kept{}
		rel, ok := s.tagTarget(w, r, disk, rel)
		if !ok {
			not = append(not, module.NotSuggested{Key: f, Why: w.Why().Error()})
			continue
		}
		if len(add)+len(remove) > 0 || label != nil {
			if err := s.retag(r.Context(), userFrom(r), disk, rel, add, remove, label); err != nil {
				return nil, err
			}
		}
		if a.Favorite != nil {
			if err := s.setFavorite(userFrom(r), disk, rel, *a.Favorite); err != nil {
				return nil, err
			}
		}
		n++
	}
	return map[string]any{"changed": n, "leftOut": not}, nil
}

// ---- names and folders ----

func (s *Server) suggestPlaces(r *http.Request, args json.RawMessage) (any, error) {
	var a struct {
		Title, Why string
		Files      []struct{ File, Name, Folder, Why string }
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Files) == 0 || len(a.Files) > mostSuggested {
		return nil, module.Refused("name 1 to 500 files")
	}
	not, items := []module.NotSuggested{}, []module.Suggested{}
	seen, taken := map[string]bool{}, map[string]bool{}
	for _, f := range a.Files {
		disk, rel := diskAnd(f.File)
		key := path.Join(disk, rel)
		if seen[key] {
			continue
		}
		seen[key] = true
		x := module.Suggested{Key: key, Name: path.Base(rel), Disk: disk, Path: rel, Why: f.Why}
		if n := strings.TrimSpace(f.Name); n != "" && n != x.Name {
			x.Changes = append(x.Changes, module.Change{Field: "name", From: x.Name, To: n})
		}
		if f.Folder != "" {
			d, p := diskAnd(f.Folder)
			if from, to := path.Join(disk, parentDir(rel)), path.Join(d, p); from != to {
				x.Changes = append(x.Changes, module.Change{Field: "folder", From: from, To: to})
			}
		}
		toDisk, to := movesTo(x)
		m, err := s.planMove(r, x)
		if at := strings.ToLower(path.Join(toDisk, to)); err == nil && taken[at] {
			err = module.Refused("two of them would have the same name there")
		} else if err == nil {
			taken[at] = true
		}
		var no module.Refused
		if errors.As(err, &no) {
			not = append(not, module.NotSuggested{Key: key, Why: string(no)})
			continue
		}
		if err != nil {
			return nil, err
		}
		if m.opens {
			x.By = opensUp
		}
		if m.folder {
			x.Key += "/" // so the page can tell
		}
		items = append(items, x)
	}
	added := 0
	if len(items) > 0 {
		n, more, err := moduleHost{s, filesArea}.Suggest(r, suggestMove, a.Title, a.Why, items)
		if err != nil {
			return nil, err
		}
		added, not = n, append(not, more...)
	}
	return map[string]any{"suggested": added, "leftOut": not, "next": "The person answers in Browsy, under Suggestions."}, nil
}

// opensUp is said beside what more people could open where it goes.
const opensUp = "other people can open it there"

// movesTo is where a suggestion puts its file.
func movesTo(x module.Suggested) (disk, rel string) {
	disk, dir, name := x.Disk, parentDir(x.Path), path.Base(x.Path)
	for _, c := range x.Changes {
		switch c.Field {
		case "name":
			name = c.To
		case "folder":
			disk, dir = diskAnd(c.To)
		}
	}
	return disk, path.Join(dir, name)
}

type planned struct {
	disk, to string
	folder   bool   // it is one
	had      string // the lowest folder on the way that is there
	opens    bool   // more people could open it there
}

// planMove looks whether something can go where a suggestion puts it. A
// Refused says why not.
func (s *Server) planMove(r *http.Request, x module.Suggested) (planned, error) {
	u := userFrom(r)
	var m planned
	if x.Path == "" || fsx.IsInternal(x.Path) {
		return m, module.Refused("there is no such file")
	}
	w := &module.Kept{}
	root, dir, ok := s.resolve(w, r, x.Disk, parentDir(x.Path), Read)
	if !ok {
		return m, w.Why()
	}
	name := path.Base(x.Path)
	info, err := os.Lstat(filepath.Join(dir, name))
	if err != nil || relTo(root, dir) != parentDir(x.Path) || fsx.EntryName(dir, name) != name || s.accessAt(u, x.Disk, x.Path) < Read {
		return m, asRefused(fs.ErrNotExist)
	}
	if !s.checkAccess(w, r, x.Disk, parentDir(x.Path), Write) || !s.checkTree(w, r, x.Disk, x.Path, Write) {
		return m, w.Why()
	}
	m.disk, m.to = movesTo(x)
	m.folder = info.IsDir()
	switch {
	case m.disk == x.Disk && m.to == x.Path:
		return m, module.Refused("it is there already")
	case !m.folder && !info.Mode().IsRegular():
		return m, module.Refused("it isn’t a plain file")
	case m.folder && m.disk != x.Disk:
		return m, module.Refused("a folder stays on its disk")
	case m.folder && strings.HasPrefix(m.to, x.Path+"/"):
		return m, module.Refused("cannot put a folder inside itself")
	case m.folder && s.containsHomes(x.Disk, parentDir(x.Path)):
		return m, module.Refused("a person’s home folder stays where it is")
	case !m.folder && path.Ext(x.Path) != "" && !strings.EqualFold(path.Ext(m.to), path.Ext(x.Path)):
		return m, module.Refused("the ending of the name has to stay " + path.Ext(x.Path))
	}
	names := strings.Split(m.to, "/")
	for _, c := range x.Changes {
		if c.Field == "name" {
			names = append(names, c.To)
		}
	}
	for _, n := range names {
		if err := fsx.ValidName(n); err != nil {
			return m, module.Refused(err.Error())
		}
	}
	dst, ok := s.diskBase(w, r, m.disk)
	if !ok {
		return m, w.Why()
	}
	at := ""
	if dir, at, m.had, err = s.placeFor(u, dst, m.disk, m.to); err != nil {
		return m, asRefused(err)
	}
	m.to = at
	if s.nameClosed(u, m.disk, at) {
		return m, asRefused(errClosedName)
	}
	if di, err := os.Lstat(filepath.Join(dir, path.Base(at))); err == nil && !(os.SameFile(info, di) && strings.EqualFold(x.Path, at)) {
		return m, asRefused(fs.ErrExist)
	}
	m.opens, err = s.opensUp(r.Context(), x.Disk, parentDir(x.Path), m.disk, parentDir(at))
	return m, err
}

// opensUp: someone could open, or change, more in one folder than in another.
func (s *Server) opensUp(ctx context.Context, disk, dir, toDisk, toDir string) (bool, error) {
	h := moduleHost{s, filesArea}
	who := func(disk, dir string) (map[string]string, error) {
		a, err := h.Audience(ctx, disk, dir)
		out := map[string]string{}
		for x := range strings.FieldsSeq(a) {
			id, may, _ := strings.Cut(x, "=")
			out[id] = may
		}
		return out, err
	}
	was, err := who(disk, dir)
	if err != nil {
		return false, err
	}
	is, err := who(toDisk, toDir)
	for id, may := range is {
		if before, ok := was[id]; !ok || may > before {
			return true, err
		}
	}
	return false, err
}

// asRefused puts in words what a person can do something about.
func asRefused(err error) error {
	for of, say := range map[error]module.Refused{
		fs.ErrExist:      "something has that name already",
		fs.ErrNotExist:   "it isn’t there any more",
		fs.ErrPermission: "you have read-only access here",
		errClosedName:    module.Refused(errClosedName.Error()),
		errNotPlain:      "it isn’t a plain file",
		errOffline:       module.Refused(errOffline.Error()),
	} {
		if errors.Is(err, of) {
			return say
		}
	}
	if limitStatus(err) != 0 {
		return module.Refused(err.Error())
	}
	return err
}

func (s *Server) takeMove(r *http.Request, x module.Suggested) (string, error) {
	m, err := s.planMove(r, x)
	if err != nil {
		return "", err
	}
	if m.opens && x.By != opensUp {
		return "", module.Refused("other people can open that folder now")
	}
	return m.had, s.moveOne(r, x.Disk, x.Path, m)
}

// undoMove puts it back. had is the lowest folder that was there: those made
// for it go, if nothing else is in them.
func (s *Server) undoMove(r *http.Request, x module.Suggested, had string) error {
	disk, to := movesTo(x)
	back := module.Suggested{Disk: disk, Path: to, Changes: []module.Change{
		{Field: "name", To: path.Base(x.Path)}, {Field: "folder", To: path.Join(x.Disk, parentDir(x.Path))}}}
	m, err := s.planMove(r, back)
	if err != nil {
		return err
	}
	if err := s.moveOne(r, disk, to, m); err != nil {
		return err
	}
	moduleHost{s, filesArea}.RemoveEmpty(r, disk, parentDir(to), had)
	return nil
}

func (s *Server) moveOne(r *http.Request, disk, from string, m planned) error {
	var err error
	if m.folder {
		err = s.moveFolder(r, disk, from, m.to)
	} else {
		err = moduleHost{s, filesArea}.Move(r, disk, from, m.disk, m.to)
	}
	if err != nil {
		return asRefused(err)
	}
	if disk == m.disk && parentDir(from) == parentDir(m.to) {
		s.audit(r, "rename", disk, from, map[string]string{"to": path.Base(m.to)})
	} else {
		s.audit(r, "move", disk, parentDir(from), map[string]any{"names": []string{path.Base(from)}, "toDisk": m.disk, "toDir": parentDir(m.to)})
	}
	return nil
}

// moveFolder moves a folder on its disk, as planMove found it can go.
func (s *Server) moveFolder(r *http.Request, disk, from, to string) error {
	root, err := moduleHost{s, filesArea}.root(disk)
	if err != nil {
		return err
	}
	u := userFrom(r)
	src, err := fsx.Resolve(root, from)
	if err != nil {
		return err
	}
	dir, to, had, err := s.placeFor(u, root, disk, to)
	if err != nil {
		return err
	}
	if s.treeLandsClosed(u, src, disk, to) {
		return errClosedName
	}
	if !s.sameOwner(disk, from, disk, to) {
		if err := s.checkCopyQuota(r.Context(), u, src, disk, to); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := s.renameChecked(u, realRoot(root), src, filepath.Join(dir, path.Base(to)), disk, to); err != nil {
		removeEmpty(root, parentDir(to), had, nil)
		return err
	}
	s.moveGrants(disk, from, disk, to, u.IsAdmin())
	err = s.Index.Moved(r.Context(), disk, from, disk, to)
	s.changed(disk, parentDir(from))
	s.changed(disk, parentDir(to))
	return err
}
