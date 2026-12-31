package books

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/GatoSerio/browsy/internal/module/works"
)

// Putting the library's files in order: each one goes where a pattern says,
// inside its own library folder. Files in a folder for new books go to the
// library the same way. Nothing moves that wasn't shown first.

// tidyDefault gives "Arthur Conan Doyle/Sherlock Holmes/05. The Hound of the Baskervilles - Arthur Conan Doyle (1902).epub".
const tidyDefault = `<{author}/><{series}/><{seriesIndex}. >{title}< - {author}>< ({year})>`

const maxPattern = 300

// A part of a pattern: text, or a field. Parts with the same opt > 0 are
// left out together when one of their fields is empty.
type part struct {
	text, field string
	opt         int
}

var tidyFields = []string{"title", "author", "authors", "series", "seriesIndex", "year", "language", "publisher", "isbn"}

func parsePattern(s string) ([]part, error) {
	if len(s) > maxPattern {
		return nil, errors.New("that pattern is too long")
	}
	var out []part
	opt, in, title := 0, false, false
	for s != "" {
		i := strings.IndexAny(s, "{}<>")
		if i < 0 {
			i = len(s)
		}
		at := 0
		if in {
			at = opt
		}
		if i > 0 {
			out = append(out, part{text: s[:i], opt: at})
			s = s[i:]
			continue
		}
		switch s[0] {
		case '<':
			if in {
				return nil, errors.New("a < inside another isn't allowed")
			}
			opt++
			in = true
		case '>':
			if !in {
				return nil, errors.New("there is a > without its <")
			}
			in = false
		case '}':
			return nil, errors.New("there is a } without its {")
		case '{':
			name, rest, ok := strings.Cut(s[1:], "}")
			if !ok {
				return nil, errors.New("there is a { without its }")
			}
			if !slices.Contains(tidyFields, name) {
				return nil, fmt.Errorf("there is no {%s}: use %s", line(name), "{"+strings.Join(tidyFields, "}, {")+"}")
			}
			title = title || name == "title" && !in
			out = append(out, part{field: name, opt: at})
			s = "}" + rest
		}
		s = s[1:]
	}
	if in {
		return nil, errors.New("there is a < without its >")
	}
	if !title {
		return nil, errors.New("the pattern needs {title}, outside of < >")
	}
	return out, nil
}

// fillPattern fills a pattern in: a path without extension.
func fillPattern(ps []part, m Meta) string {
	val := func(field string) string {
		switch field {
		case "title":
			return m.Title
		case "author":
			if len(m.Authors) > 0 {
				return m.Authors[0].Name
			}
		case "authors":
			var names []string
			for _, a := range m.Authors {
				names = append(names, a.Name)
			}
			if len(names) > 3 {
				names = []string{names[0] + " and others"}
			}
			return strings.Join(names, ", ")
		case "series":
			return m.Series
		case "seriesIndex":
			if m.SeriesIndex > 0 {
				whole, rest, _ := strings.Cut(strconv.FormatFloat(m.SeriesIndex, 'f', -1, 64), ".")
				if rest != "" {
					rest = "." + rest
				}
				return fmt.Sprintf("%02s", whole) + rest // files list in their order
			}
		case "year":
			if m.Year > 0 {
				return strconv.Itoa(m.Year)
			}
		case "language":
			return m.Language
		case "publisher":
			return m.Publisher
		case "isbn":
			return m.ISBN
		}
		return ""
	}
	empty := map[int]bool{}
	for _, p := range ps {
		if p.field != "" && p.opt > 0 && asName(val(p.field)) == "" {
			empty[p.opt] = true
		}
	}
	var b strings.Builder
	for _, p := range ps {
		switch {
		case p.opt > 0 && empty[p.opt]:
		case p.field == "":
			b.WriteString(p.text)
		default:
			v := forName(val(p.field))
			if asName(v) == "" {
				v = "Unknown"
			}
			b.WriteString(v)
		}
	}
	var out []string
	for _, seg := range strings.Split(b.String(), "/") {
		if seg = asName(seg); seg != "" {
			out = append(out, seg)
		}
	}
	return strings.Join(out, "/")
}

// forName takes out of a detail what can't be in a file's name on some
// disk or computer.
func forName(s string) string {
	s = strings.ReplaceAll(line(s), ": ", " - ")
	return strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`/\:|`, r):
			return '-'
		case strings.ContainsRune(`*?"<>`, r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s), " ")
}

// asName makes one part of a path good for every kind of disk: no dot at
// its ends (hidden files, and Windows), not too long.
func asName(s string) string {
	s = norm.NFC.String(strings.Join(strings.Fields(forName(s)), " "))
	return strings.TrimRight(strings.TrimLeft(clip(strings.Trim(s, ". "), 180), ". "), ". ")
}

// With a book go the files with its name, and the picture and details of a
// folder that holds only that book.
var alongExts = []string{".opf", ".jpg", ".jpeg", ".png", ".webp", ".cue", ".nfo", ".txt", ".json", ".lrc", ".srt", ".mobi", ".azw", ".azw3", ".fb2"}

var folderPictures = []string{"cover.jpg", "cover.jpeg", "cover.png", "folder.jpg"}

const (
	stReady    = "ready"
	stAudience = "audience" // other people would see it
	stTaken    = "taken"    // something has that name
	stArriving = "arriving" // still being copied, perhaps
	stDenied   = "denied"   // the person may not change it
)

var states = []string{stReady, stAudience, stTaken, stArriving, stDenied}

type move struct {
	ID    int64  `json:"id"` // of the file
	Book  int64  `json:"book"`
	Title string `json:"title"`
	Disk  string `json:"disk"`
	From  string `json:"from"`
	To    string `json:"to"`
	// ToDisk is where it goes when that is another disk.
	ToDisk string `json:"toDisk"`
	Along  int    `json:"along"` // files that go with it
	// Tracks: it is a folder with this many MP3s, and so is To.
	Tracks int    `json:"tracks,omitempty"`
	State  string `json:"state"`

	base  folder // the library folder it goes in
	home  folder // the one it is in
	size  int64
	along [][2]string // from, to
	extra extra
}

type tidyAsk struct {
	Pattern string `json:"pattern"` // "" = the one saved
	// Incoming: the files in folders for new books; else those in the library.
	Incoming bool `json:"incoming"`
	// Folder is the library folder new books go to; 0 = the one saved.
	Folder int64 `json:"folder"`
}

func (l *library) setting(ctx context.Context, name string) string {
	var v string
	l.DB().QueryRowContext(ctx, `SELECT value FROM books_settings WHERE name = ?`, name).Scan(&v)
	return v
}

func (l *library) saveSetting(ctx context.Context, name, value string) error {
	_, err := l.DB().ExecContext(ctx, `INSERT INTO books_settings(name, value) VALUES (?, ?) ON CONFLICT(name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}

// tidyAsk fills in what ask leaves out.
func (l *library) tidyAsk(ctx context.Context, ask *tidyAsk, all []folder) {
	if ask.Pattern == "" {
		ask.Pattern = cmp.Or(l.setting(ctx, "tidy_pattern"), tidyDefault)
	}
	if ask.Folder == 0 {
		ask.Folder, _ = strconv.ParseInt(l.setting(ctx, "tidy_folder"), 10, 64)
	}
	library := func(f folder) bool { return !f.Incoming }
	if !slices.ContainsFunc(all, func(f folder) bool { return library(f) && f.ID == ask.Folder }) {
		ask.Folder = 0
		if i := slices.IndexFunc(all, library); i >= 0 {
			ask.Folder = all[i].ID
		}
	}
}

// moves works out what would move, and counts the files already in place.
func (l *library) moves(r *http.Request, ask tidyAsk, all []folder) (out []*move, inPlace int, err error) {
	ps, err := parsePattern(ask.Pattern)
	if err != nil {
		return nil, 0, err
	}
	ctx := r.Context()
	files, err := l.tidyFiles(ctx)
	if err != nil {
		return nil, 0, err
	}

	// What is on the disks now, ignoring case as some disks do.
	has := map[place]bool{}
	under := map[place]bool{} // folders with something in them
	fill := func(disk, p string) {
		for d := dirOf(p); d != "" && !under[place{disk, d}]; d = dirOf(d) {
			under[place{disk, d}] = true
		}
	}
	dirs := map[place][]string{} // folder → the files that could go along
	for _, f := range all {
		found, err := l.Files(ctx, f.Disk, f.Path, slices.Concat(exts, alongExts))
		if err != nil {
			return nil, 0, err
		}
		for _, x := range found {
			at := place{x.Disk, strings.ToLower(x.Path)}
			if has[at] {
				continue
			}
			has[at] = true
			fill(at.disk, at.path)
			if !slices.Contains(formats, formatOf(x.Path)) {
				d := place{x.Disk, dirOf(x.Path)}
				dirs[d] = append(dirs[d], x.Path)
			}
		}
	}
	booksIn := map[place]map[int64]bool{}
	for _, f := range files {
		d := place{f.disk, homeOf(f.path, f.extra.folder())}
		if booksIn[d] == nil {
			booksIn[d] = map[int64]bool{}
		}
		booksIn[d][f.book] = true
	}
	audience := map[place]string{}
	seenBy := func(disk, dir string) (string, error) {
		at := place{disk, dir}
		if a, ok := audience[at]; ok {
			return a, nil
		}
		a, err := l.Audience(ctx, disk, dir)
		audience[at] = a
		return a, err
	}

	now := time.Now().Unix()
	claimed := map[place]bool{} // files that go along with one already
	out = []*move{}
	for _, f := range files {
		home, ok := folderOf(all, f.disk, f.path)
		if !ok || home.Incoming != ask.Incoming {
			continue
		}
		base := home
		if home.Incoming {
			i := slices.IndexFunc(all, func(x folder) bool { return x.ID == ask.Folder })
			if i < 0 {
				continue
			}
			base = all[i]
		}
		rel := fillPattern(ps, f.meta)
		if asName(f.meta.Title) == "" { // only signs
			rel = path.Join(dirOf(rel), fmt.Sprintf("Book %d", f.book))
		}
		stem := path.Join(base.Path, rel)
		m := &move{ID: f.id, Book: f.book, Title: f.meta.Title, Disk: f.disk, From: f.path, ToDisk: base.Disk,
			State: stReady, base: base, home: home, size: f.size, Tracks: len(f.extra.Tracks), extra: f.extra}
		folder := f.extra.folder()
		switch {
		case folder:
			m.To = stem
		case f.format == "mp3":
			// Next to others it would be taken for a part of a book with them.
			stem = path.Join(stem, path.Base(stem))
			fallthrough
		default:
			m.To = stem + strings.ToLower(f.path[len(stemOf(f.path)):])
		}
		if m.Disk == m.ToDisk && (m.From == m.To || folder && strings.EqualFold(m.From, m.To)) {
			inPlace++
			continue
		}
		to := place{m.ToDisk, strings.ToLower(m.To)}
		sameButCase := m.Disk == m.ToDisk && strings.EqualFold(m.From, m.To)
		fromDir, toDir := homeOf(m.From, folder), homeOf(m.To, folder)
		a, err := seenBy(m.Disk, fromDir)
		if err != nil {
			return nil, 0, err
		}
		b, err := seenBy(m.ToDisk, toDir)
		if err != nil {
			return nil, 0, err
		}
		in, inOK := folderOf(all, m.ToDisk, m.To)
		switch {
		case !l.CanWrite(r, m.Disk, fromDir) || !l.CanWrite(r, m.ToDisk, toDir):
			m.State = stDenied
		case has[to] && !sameButCase, folder && under[to], !inOK || in.Incoming:
			m.State = stTaken
		case f.mtime > now-arriving && f.mtime <= now+arriving, folder && ask.Incoming && f.extra.Since > now-arriving && f.extra.Since <= now+arriving:
			m.State = stArriving
		case a != b:
			m.State = stAudience
		}
		out = append(out, m)
		if m.State == stTaken || m.State == stDenied {
			continue
		}
		has[to] = true
		fill(to.disk, to.path)
		alone := len(booksIn[place{f.disk, fromDir}]) == 1
		if folder {
			under[to] = true
			l.goesAlongFolder(m, dirs, has, claimed, alone)
			continue
		}
		l.goesAlong(m, stem, dirs, has, claimed, alone)
	}
	slices.SortStableFunc(out, func(a, b *move) int {
		return cmp.Or(slices.Index(states, a.State)-slices.Index(states, b.State), cmp.Compare(a.ToDisk, b.ToDisk), cmp.Compare(a.To, b.To))
	})
	return out, inPlace, nil
}

// dirOf is the folder a file is in; "" is the top of the disk.
func dirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

// arriving is how long a file must have been left alone before it is moved, in seconds.
const arriving = 60

// goesAlong finds the files that go with a book. alone: its folder has no other book.
func (l *library) goesAlong(m *move, stem string, dirs map[place][]string, has, claimed map[place]bool, alone bool) {
	dir := dirOf(m.From)
	add := func(from, to string) {
		at := place{m.ToDisk, strings.ToLower(to)}
		if claimed[place{m.Disk, from}] || has[at] {
			return
		}
		claimed[place{m.Disk, from}], has[at] = true, true
		m.along = append(m.along, [2]string{from, to})
		m.Along++
	}
	there := dirs[place{m.Disk, dir}]
	for _, p := range there {
		if stemOf(p) == stemOf(m.From) {
			add(p, stem+path.Ext(p))
		}
	}
	// The folder it goes to can hold other books: there, a picture or
	// details without a name would be anybody's.
	if !alone || dir == m.home.Path || (dir == dirOf(m.To) && m.Disk == m.ToDisk) {
		return
	}
	for _, p := range there {
		name := strings.ToLower(path.Base(p))
		if name == sidecarName || slices.Contains(folderPictures, name) {
			add(p, stem+strings.ToLower(path.Ext(p)))
		}
	}
}

// goesAlongFolder is goesAlong for a folder of MP3s: what is in it keeps
// its name, unless that was the folder's.
func (l *library) goesAlongFolder(m *move, dirs map[place][]string, has, claimed map[place]bool, alone bool) {
	in := map[string]bool{m.From: true}
	for _, t := range m.extra.Tracks {
		in[dirOf(path.Join(m.From, t.Path))] = true
	}
	for dir := range in {
		for _, p := range dirs[place{m.Disk, dir}] {
			to := path.Join(m.To, inFolder(m.From, p))
			if named := dir == m.From && stemOf(path.Base(p)) == path.Base(m.From); named {
				to = path.Join(m.To, path.Base(m.To)+path.Ext(p))
			} else if !alone {
				continue
			}
			at := place{m.ToDisk, strings.ToLower(to)}
			if claimed[place{m.Disk, p}] || has[at] {
				continue
			}
			claimed[place{m.Disk, p}], has[at] = true, true
			m.along = append(m.along, [2]string{p, to})
			m.Along++
		}
	}
}

type tidyFile struct {
	id, book, size, mtime int64
	disk, path, format    string
	extra                 extra
	meta                  Meta // of the book
}

// tidyFiles are the files of the library; or only some.
func (l *library) tidyFiles(ctx context.Context, only ...int64) ([]tidyFile, error) {
	some, args := someFiles(only)
	authors := map[int64][]Author{}
	rows, err := l.DB().QueryContext(ctx, `SELECT x.book_id, a.name FROM books_book_authors x JOIN books_authors a ON a.id = x.author_id
		WHERE x.book_id IN (SELECT f.book_id FROM books_files f WHERE f.missing_since IS NULL`+some+`) ORDER BY x.book_id, x.pos`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var a Author
		if err := rows.Scan(&id, &a.Name); err != nil {
			return nil, err
		}
		authors[id] = append(authors[id], a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	files, err := l.DB().QueryContext(ctx, `SELECT f.id, f.book_id, f.size, f.mtime, f.disk, f.path, f.format, f.extra, b.title, b.series, b.series_index, b.year, b.language, b.publisher, b.isbn
		FROM books_files f JOIN books_books b ON b.id = f.book_id WHERE f.missing_since IS NULL`+some+` ORDER BY f.disk, f.path`, args...)
	if err != nil {
		return nil, err
	}
	defer files.Close()
	var out []tidyFile
	for files.Next() {
		var f tidyFile
		m := &f.meta
		var more string
		if err := files.Scan(&f.id, &f.book, &f.size, &f.mtime, &f.disk, &f.path, &f.format, &more, &m.Title, &m.Series, &m.SeriesIndex, &m.Year, &m.Language, &m.Publisher, &m.ISBN); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(more), &f.extra)
		m.Authors = authors[f.book]
		out = append(out, f)
	}
	return out, files.Err()
}

// someFiles is a condition for only some files (f); none are all.
func someFiles(only []int64) (string, []any) {
	if len(only) == 0 {
		return "", nil
	}
	b, _ := json.Marshal(only)
	return ` AND f.id IN (SELECT value FROM json_each(?))`, []any{string(b)}
}

const tidyShown = 500

func (l *library) tidyPlan(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ask := tidyAsk{Pattern: q.Get("pattern"), Incoming: q.Get("incoming") == "1", Folder: num(r, "folder")}
	all, err := l.folders(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	l.tidyAsk(r.Context(), &ask, all)
	if _, err := parsePattern(ask.Pattern); err != nil {
		l.Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if ask.Incoming {
		l.lookIncoming(r.Context())
	}
	moves, inPlace, err := l.moves(r, ask, all)
	if err != nil {
		l.Error(w, err)
		return
	}
	counts := map[string]int{}
	for _, m := range moves {
		counts[m.State]++
	}
	l.JSON(w, http.StatusOK, map[string]any{
		"pattern": ask.Pattern, "default": tidyDefault, "fields": tidyFields, "folder": ask.Folder,
		"moves": moves[:min(len(moves), tidyShown)], "total": len(moves), "counts": counts, "inPlace": inPlace,
	})
}

// tidyMove moves files as tidyPlan showed. Where each goes is worked out once,
// and looked at again just before it moves.
func (l *library) tidyMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		tidyAsk
		picked
	}
	if !l.Read(w, r, &req) {
		return
	}
	ctx := r.Context()
	all, err := l.folders(ctx)
	if err != nil {
		l.Error(w, err)
		return
	}
	l.tidyAsk(ctx, &req.tidyAsk, all)
	if _, err := parsePattern(req.Pattern); err != nil {
		l.Fail(w, http.StatusBadRequest, err.Error())
		return
	}
	moves, _, err := l.moves(r, req.tidyAsk, all)
	if err != nil {
		l.Error(w, err)
		return
	}
	steps := []works.Step{}
	listed := map[int64]bool{}
	for _, m := range moves {
		listed[m.ID] = true
		if req.has(m.ID, m.State == stReady) {
			steps = append(steps, works.Step{Key: itoa(m.ID), Do: func(r *http.Request) error { return l.tidyOne(r, m) }})
		}
	}
	steps = req.gone(steps, func(id int64) bool { return listed[id] })
	if len(steps) > 0 { // the pattern was right
		if err := errors.Join(l.saveSetting(ctx, "tidy_pattern", req.Pattern), l.saveSetting(ctx, "tidy_folder", strconv.FormatInt(req.Folder, 10))); err != nil {
			slog.Warn("books: settings", "err", err)
		}
	}
	l.queue(w, r, workTidy, steps)
}

var saidState = map[string]works.Say{stTaken: "Something has that name already", stArriving: "It is still arriving", stDenied: saidDenied}

func (l *library) tidyOne(r *http.Request, m *move) error {
	if said := saidState[m.State]; said != "" {
		return said
	}
	// Not while the library is being read: it would see files half way.
	l.mu.Lock()
	defer l.mu.Unlock()
	now, err := l.tidyFiles(r.Context(), m.ID)
	if err != nil {
		return err
	}
	if len(now) == 0 || now[0].disk != m.Disk || now[0].path != m.From || now[0].size != m.size {
		return saidChanged
	}
	if err := l.moveBook(r, m); err != nil {
		if r.Context().Err() != nil {
			return err
		}
		slog.Warn("books: tidy", "disk", m.Disk, "path", m.From, "err", err)
		return works.Say(whyNot(err))
	}
	dirs := []string{}
	for _, t := range m.extra.Tracks {
		dirs = append(dirs, dirOf(path.Join(m.From, t.Path)))
	}
	for _, d := range append(dirs, homeOf(m.From, m.Tracks > 0)) {
		if d != m.home.Path {
			l.RemoveEmpty(r, m.Disk, d, m.home.Path)
		}
	}
	return nil
}

func whyNot(err error) string {
	switch {
	case errors.Is(err, fs.ErrExist):
		return "Something has that name already"
	case errors.Is(err, fs.ErrNotExist):
		return "It isn't there any more"
	case errors.Is(err, fs.ErrPermission):
		return "Browsy may not change it on the disk"
	case errors.Is(err, errGrowing):
		return "It is still arriving"
	}
	return "It couldn't be moved"
}

var errGrowing = errors.New("the file is still changing")

// moveFolder moves the tracks of a book that is a folder: all, or none.
func (l *library) moveFolder(r *http.Request, m *move) error {
	for _, t := range m.extra.Tracks {
		f, err := l.Open(m.Disk, path.Join(m.From, t.Path))
		if err != nil {
			return err
		}
		st, err := f.Stat()
		f.Close()
		if err != nil {
			return err
		}
		if st.Size() != t.Size {
			return errGrowing
		}
	}
	for i, t := range m.extra.Tracks {
		err := l.Move(r, m.Disk, path.Join(m.From, t.Path), m.ToDisk, path.Join(m.To, t.Path))
		if err == nil {
			continue
		}
		back := r.WithContext(context.WithoutCancel(r.Context()))
		for _, t := range m.extra.Tracks[:i] {
			if err := l.Move(back, m.ToDisk, path.Join(m.To, t.Path), m.Disk, path.Join(m.From, t.Path)); err != nil {
				slog.Error("books: tidy: a track couldn't be put back", "disk", m.ToDisk, "path", path.Join(m.To, t.Path), "err", err)
			}
		}
		return err
	}
	// Known at its new place at once: its tracks didn't take it along.
	if _, err := l.DB().ExecContext(context.WithoutCancel(r.Context()), `UPDATE OR IGNORE books_files SET disk = ?, path = ? WHERE id = ?`, m.ToDisk, m.To, m.ID); err != nil {
		slog.Warn("books: follow a move", "err", err)
	}
	return nil
}

func (l *library) moveOne(r *http.Request, m *move) error {
	f, err := l.Open(m.Disk, m.From)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	f.Close()
	if err != nil {
		return err
	}
	if st.Size() != m.size {
		return errGrowing
	}
	return l.Move(r, m.Disk, m.From, m.ToDisk, m.To)
}

func (l *library) moveBook(r *http.Request, m *move) error {
	move := l.moveOne
	if m.Tracks > 0 {
		move = l.moveFolder
	}
	if err := move(r, m); err != nil {
		return err
	}
	r = r.WithContext(context.WithoutCancel(r.Context())) // what goes with it goes too
	detail, _ := json.Marshal(map[string]string{"toDisk": m.ToDisk, "to": m.To})
	l.Audit(r, "books_tidied", m.Disk, m.From, json.RawMessage(detail))
	for _, x := range m.along {
		// The book is what matters: what can't go with it stays.
		if err := l.Move(r, m.Disk, x[0], m.ToDisk, x[1]); err != nil {
			slog.Warn("books: tidy", "disk", m.Disk, "path", x[0], "err", err)
		}
	}
	return nil
}

// lookIncoming reads the folders for new books again: on a network disk
// nothing tells that something arrived.
func (l *library) lookIncoming(ctx context.Context) {
	all, err := l.folders(ctx)
	if err != nil {
		return
	}
	for _, f := range all {
		if f.Incoming {
			if err := l.Look(ctx, f.Disk, f.Path); err != nil {
				slog.Debug("books: new books", "disk", f.Disk, "path", f.Path, "err", err)
			}
		}
	}
}
