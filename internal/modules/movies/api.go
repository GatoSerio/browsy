package movies

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

// What the web app needs.

func (l *library) routes(r chi.Router) {
	r.Get("/films", l.webFilms)
	r.Post("/code", l.codeLook)
	r.Post("/code/connect", l.codeConnect)
	r.Post("/apps", l.newApp)
}

func (l *library) adminRoutes(r chi.Router) {
	r.Get("/folders", l.foldersList)
	r.Post("/folders", l.folderAdd)
	r.Delete("/folders/{id}", l.folderRemove)
	r.Get("/unknown", l.unknownList)
	l.onlineRoutes(r)
	r.Get("/people", l.hoursList)
	r.Put("/people/{id}/hours", l.hoursSet)
	r.Delete("/people/{id}/hours", l.hoursClear)
}

func (l *library) webFilms(w http.ResponseWriter, r *http.Request) {
	fs, err := l.filmsOf(r, isMovie)
	if err != nil {
		l.Error(w, err)
		return
	}
	folders, err := l.folders(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	films := []obj{}
	for _, f := range fs {
		o := obj{"id": f.uid, "title": f.title, "disk": f.disk, "path": f.path, "poster": f.poster, "seconds": f.seconds, "position": f.position, "seen": f.seen}
		if f.year > 0 {
			o["year"] = f.year
		}
		films = append(films, o)
	}
	l.JSON(w, http.StatusOK, obj{"films": films, "setUp": len(folders) > 0, "todo": l.todo.Load(), "reads": l.ffprobe != ""})
}

func (l *library) foldersList(w http.ResponseWriter, r *http.Request) {
	fs, err := l.folders(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	l.JSON(w, http.StatusOK, fs)
}

func (l *library) folderAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Disk string `json:"disk"`
		Path string `json:"path"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	p, ok := l.Folder(w, r, req.Disk, req.Path)
	if !ok {
		return
	}
	if _, err := l.DB().ExecContext(r.Context(), `INSERT OR IGNORE INTO movies_folders(disk, path) VALUES (?, ?)`, req.Disk, p); err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "movies_folder_added", req.Disk, p, nil)
	l.changed()
	l.foldersList(w, r)
}

func (l *library) folderRemove(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	var disk, p string
	err := l.DB().QueryRowContext(r.Context(), `DELETE FROM movies_folders WHERE id = ? RETURNING disk, path`, id).Scan(&disk, &p)
	if errors.Is(err, sql.ErrNoRows) {
		l.Fail(w, http.StatusNotFound, "no such folder")
		return
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "movies_folder_removed", disk, p, nil)
	l.changed()
	l.foldersList(w, r)
}

// typedCode is the code a person typed, if a TV shows it now.
func (l *library) typedCode(w http.ResponseWriter, r *http.Request) (code, bool) {
	var req struct {
		Code string `json:"code"`
	}
	if !l.Read(w, r, &req) {
		return code{}, false
	}
	typed := strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, req.Code)
	key := "user:" + strconv.FormatInt(l.User(r).ID, 10)
	done, ok := l.guesses.Begin(key)
	if !ok {
		l.Fail(w, http.StatusTooManyRequests, "too many wrong codes, try again in a while")
		return code{}, false
	}
	l.codes.mu.Lock()
	var found code
	c := l.codes.find(func(c *code) bool { return c.code == typed && c.key == "" })
	if c != nil {
		found = *c
	}
	l.codes.mu.Unlock()
	done(c == nil)
	if c == nil {
		l.Fail(w, http.StatusNotFound, "no TV shows that code now")
		return code{}, false
	}
	return found, true
}

// codeLook says what shows the code, for the person to be sure it is theirs.
func (l *library) codeLook(w http.ResponseWriter, r *http.Request) {
	if c, ok := l.typedCode(w, r); ok {
		l.JSON(w, http.StatusOK, obj{"device": c.device, "app": c.app, "ip": c.ip, "home": c.home})
	}
}

func (l *library) codeConnect(w http.ResponseWriter, r *http.Request) {
	c, ok := l.typedCode(w, r)
	if !ok {
		return
	}
	name := clean(shown(c.device, c.app), 60)
	for len(name) > 60 {
		name = string([]rune(name)[:len([]rune(name))-1])
	}
	if name == "" {
		name = "TV"
	}
	pw, ok := l.NewDevice(w, r, name)
	if !ok {
		return
	}
	l.codes.mu.Lock()
	defer l.codes.mu.Unlock()
	now := l.codes.find(func(o *code) bool { return o.secret == c.secret && o.key == "" })
	if now == nil { // it ran out just now
		l.Fail(w, http.StatusNotFound, "no TV shows that code now")
		return
	}
	now.key, now.user = pw, l.User(r)
	l.JSON(w, http.StatusOK, obj{"device": c.device})
}

// newApp makes a password for an app that can't show a code.
func (l *library) newApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	if pw, ok := l.NewDevice(w, r, req.Name); ok {
		l.JSON(w, http.StatusOK, obj{"username": l.User(r).Name, "password": pw})
	}
}

func (l *library) unknownList(w http.ResponseWriter, r *http.Request) {
	l.unknown.mu.Lock()
	defer l.unknown.mu.Unlock()
	type ask struct {
		What  string `json:"what"`
		Times int    `json:"times"`
	}
	out := []ask{}
	for k, n := range l.unknown.asks {
		out = append(out, ask{k, n})
	}
	slices.SortFunc(out, func(a, b ask) int { return strings.Compare(a.What, b.What) })
	l.JSON(w, http.StatusOK, out)
}
