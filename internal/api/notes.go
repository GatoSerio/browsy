package api

import (
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/GatoSerio/browsy/internal/fsx"
	"github.com/GatoSerio/browsy/internal/notes"
)

// Markdown notes linked with [[wiki links]]. A note's notes root is the
// nearest folder above it (that the person can read) holding a ".notes"
// file, or else the note's own folder. Notes are the .md files in the root
// and the folders inside it that the person may read, up to a limit, so a
// large disk is never walked whole.

const (
	notesMarker   = ".notes"
	notesMaxFiles = 5000
	notesMaxDirs  = 2000
	notesMaxDepth = 16
	notesMaxSize  = 1 << 20  // larger notes are listed but not read for links
	notesMaxRead  = 64 << 20 // bytes read for one backlinks answer
)

type noteEntry struct {
	Path  string    `json:"path"` // relative to the notes root
	Name  string    `json:"name"`
	Size  int64     `json:"size"`
	Mtime time.Time `json:"mtime"`
	abs   string
}

// noteLinks remembers each note's links by path, size and modification time.
var noteLinks = struct {
	sync.Mutex
	m map[string]noteLinksEntry
}{m: map[string]noteLinksEntry{}}

type noteLinksEntry struct {
	size  int64
	mtime int64
	links []notes.Link
}

func linksOf(n noteEntry, budget *int64) ([]notes.Link, bool) {
	key := n.abs
	noteLinks.Lock()
	c, ok := noteLinks.m[key]
	noteLinks.Unlock()
	if ok && c.size == n.Size && c.mtime == n.Mtime.UnixNano() {
		return c.links, true
	}
	if n.Size > notesMaxSize || *budget < n.Size {
		return nil, false
	}
	*budget -= n.Size
	f, err := os.Open(n.abs)
	if err != nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, notesMaxSize+1))
	f.Close()
	if err != nil || !looksText(b) {
		return nil, false
	}
	links := notes.Parse(string(b))
	noteLinks.Lock()
	if len(noteLinks.m) > 50000 {
		noteLinks.m = map[string]noteLinksEntry{}
	}
	noteLinks.m[key] = noteLinksEntry{size: n.Size, mtime: n.Mtime.UnixNano(), links: links}
	noteLinks.Unlock()
	return links, true
}

// notesRoot works out the notes root for a note or folder. It answers the
// root (disk-relative), its absolute path, the note's path relative to the
// root ("" for a folder) and whether a marker was found.
func (s *Server) notesRoot(w http.ResponseWriter, r *http.Request, disk, rel string) (rootRel, rootAbs, note string, marker, ok bool) {
	diskRoot, abs, ok := s.resolve(w, r, disk, rel, Read)
	if !ok {
		return
	}
	info, err := os.Stat(abs)
	if err != nil {
		failErr(w, err)
		return "", "", "", false, false
	}
	real := relTo(diskRoot, abs)
	start := real
	if !info.IsDir() {
		if !notes.IsNote(info.Name()) {
			fail(w, http.StatusBadRequest, "not a Markdown note")
			return "", "", "", false, false
		}
		start = parentOf(real)
	}
	p := s.permsFor(userFrom(r))
	rootRel = start
	for d := start; ; d = parentOf(d) {
		if p.At(disk, d) < Read {
			break
		}
		if dAbs, err := fsx.Resolve(diskRoot, d); err == nil && relTo(diskRoot, dAbs) == d {
			if st, err := os.Lstat(filepath.Join(dAbs, notesMarker)); err == nil && st.Mode().IsRegular() {
				rootRel, marker = d, true
				break
			}
		}
		if d == "" {
			break
		}
	}
	_, rootAbs, ok = s.resolve(w, r, disk, rootRel, Read)
	if !ok {
		return
	}
	if !info.IsDir() {
		note = strings.TrimPrefix(strings.TrimPrefix(real, rootRel), "/")
	}
	return rootRel, rootAbs, note, marker, true
}

func parentOf(rel string) string {
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return ""
}

// walkNotes lists the notes under rootAbs the person may read.
func (s *Server) walkNotes(r *http.Request, disk, rootRel, rootAbs string) (out []noteEntry, truncated bool) {
	p := s.permsFor(userFrom(r))
	type dir struct {
		rel, abs string // rel: to the notes root
		depth    int
	}
	queue := []dir{{"", rootAbs, 0}}
	dirs := 0
	for len(queue) > 0 && !truncated {
		d := queue[0]
		queue = queue[1:]
		if dirs++; dirs > notesMaxDirs {
			truncated = true
			break
		}
		diskRel := path.Join(rootRel, d.rel)
		readable := p.At(disk, diskRel) >= Read
		if !readable && !p.Traversable(disk, diskRel) {
			continue
		}
		list, err := os.ReadDir(d.abs)
		if err != nil {
			continue
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Name() < list[j].Name() })
		for _, e := range list {
			name := e.Name()
			// Hidden files and folders, Browsy's own and links are left out.
			if strings.HasPrefix(name, ".") || e.Type()&os.ModeSymlink != 0 || (diskRel == "" && fsx.IsInternal(name)) {
				continue
			}
			rel := path.Join(d.rel, name)
			if e.IsDir() {
				if d.depth+1 < notesMaxDepth {
					queue = append(queue, dir{rel, filepath.Join(d.abs, name), d.depth + 1})
				}
				continue
			}
			if !readable || !e.Type().IsRegular() || !notes.IsNote(name) || p.At(disk, path.Join(rootRel, rel)) < Read {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			if len(out) >= notesMaxFiles {
				truncated = true
				break
			}
			out = append(out, noteEntry{Path: rel, Name: name, Size: info.Size(), Mtime: info.ModTime().UTC(), abs: filepath.Join(d.abs, name)})
		}
	}
	return out, truncated
}

// notesList: GET /api/notes?disk=&path= (a note or a folder) lists the notes
// in its notes root.
func (s *Server) notesList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk := q.Get("disk")
	rootRel, rootAbs, note, marker, ok := s.notesRoot(w, r, disk, q.Get("path"))
	if !ok {
		return
	}
	list, truncated := s.walkNotes(r, disk, rootRel, rootAbs)
	writeJSON(w, http.StatusOK, map[string]any{
		"root":      rootRel,
		"marker":    marker,
		"note":      note,
		"notes":     list,
		"truncated": truncated,
	})
}

type backlink struct {
	Path  string         `json:"path"` // relative to the notes root
	Name  string         `json:"name"`
	Lines []backlinkLine `json:"lines"`
}

type backlinkLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// notesBacklinks: GET /api/notes/backlinks?disk=&path= lists the notes
// that link to a note, with the lines that do.
func (s *Server) notesBacklinks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	disk := q.Get("disk")
	rootRel, rootAbs, note, _, ok := s.notesRoot(w, r, disk, q.Get("path"))
	if !ok {
		return
	}
	if note == "" {
		fail(w, http.StatusBadRequest, "not a Markdown note")
		return
	}
	list, truncated := s.walkNotes(r, disk, rootRel, rootAbs)
	paths := make([]string, len(list))
	for i, n := range list {
		paths[i] = n.Path
	}
	budget := int64(notesMaxRead)
	out := []backlink{}
	for _, n := range list {
		if n.Path == note {
			continue
		}
		links, read := linksOf(n, &budget)
		if !read {
			if n.Size <= notesMaxSize && budget < n.Size {
				truncated = true
			}
			continue
		}
		var lines []backlinkLine
		for _, l := range links {
			if l.Target == "" {
				continue
			}
			if to, ok := notes.Resolve(l.Target, n.Path, paths); ok && to == note {
				if len(lines) == 0 || lines[len(lines)-1].Line != l.Line {
					lines = append(lines, backlinkLine{l.Line, l.Text})
				}
			}
		}
		if len(lines) > 0 {
			if len(lines) > 20 {
				lines = lines[:20]
			}
			out = append(out, backlink{Path: n.Path, Name: n.Name, Lines: lines})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"root": rootRel, "note": note, "backlinks": out, "truncated": truncated})
}
