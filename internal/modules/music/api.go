package music

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

// What the web app needs that music apps don't.

func (l *library) routes(r chi.Router) {
	web := l.webMethod(l.methods())
	r.Get("/rest/{method}", web)
	r.Head("/rest/{method}", web)
	r.Post("/rest/{method}", web)
	r.Get("/status", l.status)
	r.Get("/folders", l.myFolders)
	r.Put("/folders/{id}", l.showFolder)
	r.Post("/apps", l.newApp)
	r.Get("/bring", l.bringState)
	r.Post("/bring", l.bringStart)
	r.Post("/bring/save", l.bringSave)
	r.Post("/bring/spotify", l.bringSpotify)
	r.Delete("/bring", l.bringStop)
	r.Get("/find/songs", l.asJSON((*call).findSongs))
	r.Get("/find/albums", l.asJSON((*call).findAlbums))
	r.Get("/find/by", l.asJSON((*call).findBy))
	r.Get("/songs/{id}", l.asJSON((*call).everything))
	r.Get("/artists/{id}", l.asJSON((*call).artistPage))
	r.Get("/artists/{id}/about", l.asJSON((*call).artistAbout))
	r.Post("/edit/look", l.asJSON((*call).editLook))
	r.Put("/edit", l.asJSON((*call).editSave))
	r.Post("/covers", l.asJSON((*call).ownCover))
	r.Get("/songs/{id}/wave", l.asJSON((*call).wave))
	r.Get("/songs/{id}/lyrics", l.asJSON((*call).lyricsGet))
	r.Put("/songs/{id}/lyrics", l.asJSON((*call).lyricsPut))
	r.Get("/health", l.asJSON((*call).health))
	r.Put("/names", l.asJSON((*call).oneName))
	r.Post("/names/apart", l.asJSON((*call).apart))
	r.Post("/inside/look", l.asJSON((*call).insideLook))
	r.Post("/inside", l.asJSON((*call).insideWrite))
	r.Post("/inside/all", l.asJSON((*call).insideAll))
	r.Get("/work", l.asJSON((*call).workNow))
	r.Post("/look", l.asJSON((*call).look))
	r.Get("/found", l.asJSON((*call).foundList))
	r.Post("/found/save", l.asJSON((*call).foundSave))
	r.Get("/copies", l.asJSON((*call).copiesList))
	r.Post("/copies/trash", l.asJSON((*call).copiesTrash))
	r.Get("/lookup/places", l.asJSON((*call).lookupPlaces))
	r.Post("/lookup/albums", l.asJSON((*call).lookupAlbums))
	r.Post("/lookup/songs", l.asJSON((*call).lookupSongs))
	r.Post("/lookup/lyrics", l.asJSON((*call).lookupLyrics))
	r.Get("/lookup/more", l.asJSON((*call).lookupMore))
	r.Get("/lookup/cover", l.asJSON((*call).lookupCover))
	r.Get("/listening", l.listening)
	r.Put("/listening", l.showListening)
	r.Get("/smart", l.asJSON((*call).smartLists))
	r.Post("/smart", l.asJSON((*call).smartNew))
	r.Put("/smart/{id}", l.asJSON((*call).smartChange))
	r.Post("/smart/{id}/again", l.asJSON((*call).smartAgain))
	r.Delete("/smart/{id}", l.asJSON((*call).smartStop))
	r.Post("/device", l.asJSON((*call).onDevice))
	r.Post("/radio", l.asJSON((*call).radio))
	r.Get("/year", l.asJSON((*call).year))
	r.Get("/plays", l.plays)
	r.Delete("/plays", l.forgetPlays)
	r.Get("/most", l.mostPlayed)
	r.Put("/listenbrainz", l.brainzConnect)
	r.Delete("/listenbrainz", l.brainzDisconnect)
	r.Put("/listenbrainz/choices", l.brainzChoose)
}

func (l *library) adminRoutes(r chi.Router) {
	r.Get("/folders", l.foldersList)
	r.Post("/folders", l.folderAdd)
	r.Delete("/folders/{id}", l.folderRemove)
	r.Get("/places", l.placesGet)
	r.Put("/places", l.placesPut)
	r.Get("/about", l.aboutGet)
	r.Put("/about", l.aboutPut)
	r.Get("/artists/{id}/who", l.artistWho)
	r.Put("/artists/{id}/who", l.artistPick)
}

func (l *library) status(w http.ResponseWriter, r *http.Request) {
	folders, err := l.allFolders(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	l.ask.Lock()
	waiting := l.dirty
	l.ask.Unlock()
	todo := l.todo.Load()
	l.JSON(w, http.StatusOK, map[string]any{"setUp": len(folders) > 0, "reading": todo > 0 || waiting, "todo": todo, "done": min(l.done.Load(), todo)})
}

func (l *library) foldersList(w http.ResponseWriter, r *http.Request) {
	fs, err := l.allFolders(r.Context())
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
	if _, err := l.DB().ExecContext(r.Context(), `INSERT OR IGNORE INTO music_folders(disk, path) VALUES (?, ?)`, req.Disk, p); err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "music_folder_added", req.Disk, p, nil)
	l.changed(false, false)
	l.foldersList(w, r)
}

func (l *library) folderRemove(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	var disk, p string
	err := l.DB().QueryRowContext(r.Context(), `DELETE FROM music_folders WHERE id = ? RETURNING disk, path`, id).Scan(&disk, &p)
	if errors.Is(err, sql.ErrNoRows) {
		l.Fail(w, http.StatusNotFound, "no such folder")
		return
	}
	if err != nil {
		l.Error(w, err)
		return
	}
	l.Audit(r, "music_folder_removed", disk, p, nil)
	l.changed(false, false)
	l.foldersList(w, r)
}

type myFolder struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Disk   string `json:"disk"`
	Path   string `json:"path"`
	Hidden bool   `json:"hidden"`
}

// myFolders lists the folders with songs the person can read, and whether
// they want each in their library.
func (l *library) myFolders(w http.ResponseWriter, r *http.Request) {
	cond, args, err := l.Readable(r)
	if err != nil {
		l.Error(w, err)
		return
	}
	all, err := l.allFolders(r.Context())
	if err != nil {
		l.Error(w, err)
		return
	}
	out := []myFolder{}
	for _, f := range all {
		var some, hidden bool
		if err := l.DB().QueryRowContext(r.Context(), `SELECT EXISTS (SELECT 1 FROM music_songs f WHERE f.missing_since IS NULL AND f.folder_id = ? AND (`+cond+`)),
			EXISTS (SELECT 1 FROM music_hidden WHERE user_id = ? AND folder_id = ?)`, append(append([]any{f.ID}, args...), l.User(r).ID, f.ID)...).Scan(&some, &hidden); err != nil {
			l.Error(w, err)
			return
		}
		if some {
			out = append(out, myFolder{f.ID, f.name(), f.Disk, f.Path, hidden})
		}
	}
	l.JSON(w, http.StatusOK, out)
}

func (l *library) showFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hidden bool `json:"hidden"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	q := `DELETE FROM music_hidden WHERE user_id = ? AND folder_id = ?`
	if req.Hidden {
		q = `INSERT OR IGNORE INTO music_hidden(user_id, folder_id) SELECT ?, id FROM music_folders WHERE id = ?`
	}
	if _, err := l.DB().ExecContext(r.Context(), q, l.User(r).ID, id); err != nil {
		l.Error(w, err)
		return
	}
	l.myFolders(w, r)
}

// newApp makes the person a password for a music app.
func (l *library) newApp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !l.Read(w, r, &req) {
		return
	}
	if pw, ok := l.NewApp(w, r, req.Name); ok {
		l.JSON(w, http.StatusOK, map[string]string{"username": l.User(r).Name, "password": pw})
	}
}
