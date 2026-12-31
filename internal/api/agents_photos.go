package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/index"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/photometa"
)

// Photos for AI agents: by when they were taken, by occasion, and what a
// photo says of itself. Where one was taken may be somebody's home, so it is
// only told to keys that may see pictures.

const (
	mostPhotos   = 50000 // looked through at once
	mostDetailed = 20
)

func (s *Server) photoTools() []module.Tool {
	which := func() module.Schema {
		return module.Page(module.Schema{
			"folder":   module.Text("Such as media/Photos, or a disk. The folders in it count too."),
			"from":     module.Text("Taken on this day or later: 2024-01-31."),
			"to":       module.Text("Taken on this day or before."),
			"tag":      module.Text("With this tag of the person's: an album."),
			"favorite": module.Schema{"type": "boolean", "description": "Only the person's favourites."},
		})
	}
	return []module.Tool{
		{Name: "photos", Title: "Photos by when they were taken", Args: module.Object(which(), "folder"), Do: s.tellPhotos,
			About: "Lists the photos in a folder, the last ones taken first. fromFile means that the photo doesn't say when, and the day is the file's. If notReadYet isn't 0, ask again in a moment for the rest."},
		{Name: "occasions", Title: "Photos by occasion", Args: module.Object(which(), "folder"), Do: s.tellOccasions,
			About: "Groups the photos in a folder by occasion, such as a trip or a party: a day and a half without photos ends one. Tells the days, how many there are, the folders they are in and a few of them. Good for naming folders and making albums."},
		{Name: "photo", Title: "All a photo says of itself", Do: s.tellPhoto,
			About: "Tells what the camera wrote in up to 20 photos: when, camera, lens, exposure, size and description.",
			Args:  module.Object(module.Schema{"files": module.List(module.Text("Its disk and path, such as media/Photos/beach.jpg."), "Which ones.")}, "files")},
		{Name: "favorites", Title: "The person's favourite files", Do: s.tellFavorites,
			About: "Lists the files and folders the person marked as favourites, the last ones first.", Args: module.Object(module.Page(module.Schema{}))},
	}
}

type toldPhoto struct {
	File     string    `json:"file"`
	Taken    string    `json:"taken"`
	FromFile bool      `json:"fromFile,omitempty"`
	At       []float64 `json:"at,omitempty"` // latitude and longitude
	Tags     []string  `json:"tags,omitempty"`
	Colour   string    `json:"colour,omitempty"`
	Favorite bool      `json:"favorite,omitempty"`
}

type somePhotos struct {
	list          []toldPhoto // the last ones taken first
	limit, offset int
	notes         map[string]any
}

func (x *somePhotos) page(n int) (from, to int) {
	from = min(x.offset, n)
	to = min(from+x.limit, n)
	x.notes["total"], x.notes["more"] = n, to < n
	return from, to
}

func (s *Server) photosAsked(r *http.Request, args json.RawMessage) (*somePhotos, error) {
	var a struct {
		Folder, From, To, Tag string
		Favorite              bool
		Limit, Offset         int
	}
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	for _, d := range []string{a.From, a.To} {
		if _, err := time.Parse(time.DateOnly, d); d != "" && err != nil {
			return nil, module.Refused("write days like 2024-01-31")
		}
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
	ctx, u := r.Context(), userFrom(r)
	all, err := s.photosIn(ctx, u, disk, root, rel, time.Local, mostPhotos)
	if err != nil {
		return nil, err
	}
	var tagged map[string]bool
	if t := cleanTag(a.Tag); t != "" {
		if tagged, err = s.pathsTagged(r, disk, t); err != nil {
			return nil, err
		}
	}
	loved := s.favoritePaths(ctx, u)
	out := &somePhotos{limit: module.HowMany(a.Limit), offset: max(a.Offset, 0), notes: map[string]any{"notReadYet": all.Pending}}
	if all.More {
		out.notes["notAll"] = "Only the 50000 files that changed last were looked at. Ask for a smaller folder."
	}
	for _, p := range all.Photos {
		at := path.Join(rel, p.Name)
		file, day := path.Join(disk, at), p.Taken[:min(len(p.Taken), 10)]
		if a.From != "" && day < a.From || a.To != "" && day > a.To || a.Favorite && !loved[file] || tagged != nil && !tagged[at] {
			continue
		}
		t := toldPhoto{File: file, Taken: p.Taken, FromFile: !p.Exact, Favorite: loved[file]}
		if agentFrom(r).Pictures && p.Lat != nil && p.Lon != nil {
			t.At = []float64{*p.Lat, *p.Lon}
		}
		out.list = append(out.list, t)
	}
	return out, nil
}

func (s *Server) pathsTagged(r *http.Request, disk, tag string) (map[string]bool, error) {
	rows, err := s.DB.QueryContext(r.Context(), `SELECT path FROM file_tags WHERE user_id = ? AND disk = ? AND tag = ?`, userFrom(r).ID, disk, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out[p] = true
	}
	return out, rows.Err()
}

func (s *Server) tellPhotos(r *http.Request, args json.RawMessage) (any, error) {
	x, err := s.photosAsked(r, args)
	if err != nil {
		return nil, err
	}
	from, to := x.page(len(x.list))
	page := append([]toldPhoto{}, x.list[from:to]...)
	refs := make([]hitRef, len(page))
	for i := range page {
		t := &page[i]
		disk, rel := diskAnd(t.File)
		refs[i] = hitRef{disk: disk, path: rel, tags: &t.Tags, label: &t.Colour}
	}
	s.addHitTags(r.Context(), userFrom(r), refs)
	x.notes["photos"] = page
	return x.notes, nil
}

func (s *Server) tellOccasions(r *http.Request, args json.RawMessage) (any, error) {
	x, err := s.photosAsked(r, args)
	if err != nil {
		return nil, err
	}
	type occasion struct {
		From    string    `json:"from"`
		To      string    `json:"to"`
		Photos  int       `json:"photos"`
		Folders []string  `json:"folders"` // at most 5
		Some    []string  `json:"some"`
		At      []float64 `json:"at,omitempty"` // of the first that says
	}
	ps := make([]timelinePhoto, len(x.list))
	for i, p := range x.list {
		ps[i].Taken = p.Taken
	}
	events, out := groupEvents(ps), []occasion{}
	from, to := x.page(len(events))
	for _, e := range events[from:to] {
		o := occasion{From: e.From, To: e.To, Photos: e.Count}
		for i, p := range x.list[e.Start : e.Start+e.Count] {
			if dir := path.Dir(p.File); len(o.Folders) < 5 && !slices.Contains(o.Folders, dir) {
				o.Folders = append(o.Folders, dir)
			}
			if i%max(e.Count/3, 1) == 0 && len(o.Some) < 3 {
				o.Some = append(o.Some, p.File)
			}
			if o.At == nil {
				o.At = p.At
			}
		}
		out = append(out, o)
	}
	x.notes["occasions"] = out
	return x.notes, nil
}

func (s *Server) tellPhoto(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ Files []string }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	if len(a.Files) == 0 || len(a.Files) > mostDetailed {
		return nil, module.Refused("ask for 1 to 20 photos")
	}
	type told struct {
		File string `json:"file"`
		Why  string `json:"why,omitempty"` // there is nothing to tell
		*photometa.Info
	}
	out := []told{}
	for _, f := range a.Files {
		info, err := s.photoSays(r, f)
		t := told{File: f, Info: info}
		if err != nil {
			t.Why = err.Error()
		}
		out = append(out, t)
	}
	return map[string]any{"photos": out}, nil
}

func (s *Server) photoSays(r *http.Request, file string) (*photometa.Info, error) {
	disk, rel := diskAnd(file)
	w := &module.Kept{}
	root, abs, ok := s.resolve(w, r, disk, rel, Read)
	if !ok {
		return nil, w.Why()
	}
	if index.Kind(path.Base(abs), false) != "image" || fsx.IsInternal(relTo(root, abs)) {
		return nil, module.Refused("it isn't a photo")
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, module.Refused("there is no such file")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, module.Refused("there is no such file")
	}
	info, err := readPhotoInfo(f, st.Size())
	if err != nil {
		return nil, module.Refused("the photo says nothing of itself")
	}
	if !agentFrom(r).Pictures {
		info.Latitude, info.Longitude, info.Altitude, info.ImgDirection = nil, nil, nil, nil
	}
	info.Description = shortText(strings.TrimSpace(info.Description), 500)
	return info, nil
}

func (s *Server) tellFavorites(r *http.Request, args json.RawMessage) (any, error) {
	var a struct{ Limit, Offset int }
	if err := module.Args(args, &a); err != nil {
		return nil, err
	}
	all := s.placeList(r.Context(), userFrom(r), `SELECT disk, path, '', created_at FROM favorites WHERE user_id = ? ORDER BY created_at DESC, rowid DESC`, 500)
	limit, from := module.HowMany(a.Limit), min(max(a.Offset, 0), len(all))
	out := []toldFile{}
	for _, p := range all[from:min(from+limit, len(all))] {
		t := toldFile{File: path.Join(p.Disk, p.Path), Kind: index.Kind(p.Name, p.IsDir), Changed: dayOf(p.MTime)}
		if !p.IsDir {
			t.Bytes = &p.Size
		}
		out = append(out, t)
	}
	return map[string]any{"files": out, "total": len(all), "more": from+len(out) < len(all)}, nil
}
