package music

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"

	"github.com/GatoSerio/browsy/internal/mediatags"
	"github.com/GatoSerio/browsy/internal/module"
)

// Writing what was put right inside the files, for an admin. Only what was
// shown first; the new file is compared with the old one before it takes its
// place, and the old one stays among its versions.

const (
	insideReady    = "ready"
	insideDenied   = "denied"
	insideArriving = "arriving" // changed just now: perhaps still being copied
	insideShown    = 500
	insideAtOnce   = 50
	arriving       = 60 // seconds
)

// tagged are the kinds of file that tags can be written in.
var tagged = []string{".mp3", ".flac", ".m4a", ".m4b", ".mp4"}

type insideChange struct {
	Field string `json:"field"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

type insideSong struct {
	ID      string         `json:"id"`
	Title   string         `json:"title"`
	Artist  string         `json:"artist"`
	Disk    string         `json:"disk"`
	Path    string         `json:"path"`
	Changes []insideChange `json:"changes"`
	State   string         `json:"state"`
	Stamp   string         `json:"stamp"` // of all this: what is written is what was shown

	id          int64
	size, mtime int64
	fixes       map[string]fix
	cover       string // to write; "" if it is there already, or none was chosen
}

func onlyAdmins(c *call) error {
	if !c.admin {
		return sayNo{http.StatusForbidden, "only admins can do this"}
	}
	return nil
}

// notInside is a condition for songs (f) with something put right (x) that
// their files don't say.
const notInside = `(x.fields != '{}' OR x.cover != '' AND x.cover != x.cover_in)`

// toWrite lists the songs whose files say something else than Browsy. ids
// are the ones to look at, or none for all. others counts files that differ
// and can't be written in.
func (c *call) toWrite(ids []int64) (out []*insideSong, others int, err error) {
	more, args := notInside, []any{}
	if len(ids) > 0 {
		more += ` AND f.id IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	w, args := c.where(more, args...)
	rows, err := c.DB().QueryContext(c.r.Context(), `SELECT f.id, f.disk, f.path, f.title, f.artist, f.size, f.mtime, x.fields, x.cover, x.cover_in
		FROM music_fixes x CROSS JOIN music_songs f ON f.id = x.song_id WHERE `+w+` ORDER BY f.sort_artist, f.sort_album, f.disc, f.track, f.id`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	now := time.Now().Unix()
	out = []*insideSong{}
	for rows.Next() {
		s := &insideSong{State: insideReady, Changes: []insideChange{}}
		var fixes, cover, in string
		if err := rows.Scan(&s.id, &s.Disk, &s.Path, &s.Title, &s.Artist, &s.size, &s.mtime, &fixes, &cover, &in); err != nil {
			return nil, 0, err
		}
		if !slices.Contains(tagged, strings.ToLower(path.Ext(s.Path))) {
			others++
			continue
		}
		json.Unmarshal([]byte(fixes), &s.fixes)
		s.ID = strconv.FormatInt(s.id, 10)
		if cover != in {
			s.cover = cover
		}
		for _, f := range fieldOrder {
			if x, ok := s.fixes[f]; ok {
				s.Changes = append(s.Changes, insideChange{f, x.Was, x.To})
			}
		}
		if s.cover != "" {
			s.Changes = append(s.Changes, insideChange{Field: "cover"})
		}
		switch {
		case !c.CanWrite(c.r, s.Disk, s.Path):
			s.State = insideDenied
		case s.mtime > now-arriving && s.mtime <= now+arriving && !c.wroteIt(s):
			s.State = insideArriving
		}
		b, _ := json.Marshal([]any{s.Disk, s.Path, s.size, s.mtime, fixes, s.cover})
		s.Stamp = fmt.Sprintf("%016x", xxhash.Sum64(b))
		out = append(out, s)
	}
	return out, others, rows.Err()
}

var fieldOrder = []string{"title", "artist", "album", "albumArtist", "genre", "year", "track", "disc", "kind", "bpm"}

// wroteIt: the last to change the file was Browsy, here. It isn't arriving.
func (l *library) wroteIt(s *insideSong) bool {
	v, ok := l.wrote.Load(place{s.Disk, s.Path})
	return ok && v == [2]int64{s.size, s.mtime}
}

func (c *call) insideLook() (any, error) {
	if err := onlyAdmins(c); err != nil {
		return nil, err
	}
	var req struct {
		Songs []string `json:"songs"` // none: all
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	if len(req.Songs) > mostEdited {
		return nil, sayNo{http.StatusBadRequest, fmt.Sprintf("at most %d songs at a time", mostEdited)}
	}
	var ids []int64
	for _, s := range req.Songs {
		n, err := c.songID(s)
		if err != nil {
			return nil, err
		}
		ids = append(ids, n)
	}
	all, others, err := c.toWrite(ids)
	if err != nil {
		return nil, err
	}
	shown := all
	if len(ids) == 0 {
		shown = all[:min(len(all), insideShown)]
	}
	ready := 0
	for _, s := range all {
		if s.State == insideReady {
			ready++
		}
	}
	return obj{"songs": shown, "total": len(all), "ready": ready, "others": others}, nil
}

// insideAll writes in the files of all songs with corrections, in the
// background: but for those in except, or only those in only.
func (c *call) insideAll() (any, error) {
	if err := onlyAdmins(c); err != nil {
		return nil, err
	}
	var req struct {
		Except []string `json:"except"`
		Only   []string `json:"only"`
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	if len(req.Only) > 10000 {
		return nil, apiError{0, "too many songs at once"}
	}
	var ids []int64
	for _, s := range req.Only {
		id, err := c.songID(s)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	all, _, err := c.toWrite(ids)
	if err != nil {
		return nil, err
	}
	not := map[string]bool{}
	for _, id := range req.Except {
		not[id] = true
	}
	steps := []step{}
	for _, s := range all {
		if s.State != insideReady || not[s.ID] {
			continue
		}
		id, stamp := s.id, s.Stamp
		steps = append(steps, step{s.ID, func(c *call) error {
			if err := onlyAdmins(c); err != nil {
				return err
			}
			err := c.insideOne(id, stamp)
			if err != nil && c.r.Context().Err() == nil {
				err = sayNo{http.StatusConflict, notWritten(err)}
			}
			return err
		}})
	}
	return obj{"n": c.queue(workInside, steps, nil)}, nil
}

// insideWrite writes in the files that insideLook showed.
func (c *call) insideWrite() (any, error) {
	if err := onlyAdmins(c); err != nil {
		return nil, err
	}
	var req struct {
		Songs []struct {
			ID    string `json:"id"`
			Stamp string `json:"stamp"`
		} `json:"songs"`
	}
	if err := c.read(&req); err != nil {
		return nil, err
	}
	if len(req.Songs) == 0 || len(req.Songs) > insideAtOnce {
		return nil, sayNo{http.StatusBadRequest, fmt.Sprintf("choose 1 to %d songs at a time", insideAtOnce)}
	}
	type failure struct {
		ID    string `json:"id"`
		Error string `json:"error"`
	}
	done, failed := 0, []failure{}
	for _, x := range req.Songs {
		id, err := c.songID(x.ID)
		if err != nil {
			return nil, err
		}
		err = c.insideOne(id, x.Stamp)
		if c.r.Context().Err() != nil {
			return nil, c.r.Context().Err()
		}
		if err != nil {
			failed = append(failed, failure{x.ID, notWritten(err)})
			continue
		}
		done++
	}
	return obj{"done": done, "failed": failed}, nil
}

var (
	errStale    = errors.New("changed since the list was made")
	errArriving = errors.New("still arriving")
)

func notWritten(err error) string {
	switch {
	case errors.Is(err, errStale), errors.Is(err, module.ErrChanged):
		return "It changed since the list was made"
	case errors.Is(err, errArriving):
		return "It changed just now: try again in a minute"
	case errors.Is(err, fs.ErrPermission):
		return "Browsy may not change it on the disk"
	case errors.Is(err, fs.ErrNotExist):
		return "The file isn’t there now"
	case errors.Is(err, module.ErrNoVersion):
		return "The file as it is now couldn’t be kept, so it wasn’t changed"
	case errors.Is(err, mediatags.ErrKind), errors.Is(err, mediatags.ErrNone):
		return "Details can’t be written in this kind of file"
	case errors.Is(err, mediatags.ErrOdd):
		return "Its details are kept in an unusual way, so it wasn’t changed"
	case errors.Is(err, mediatags.ErrDiffers):
		return "The result wasn’t as it should be, so it wasn’t changed"
	}
	return "It couldn’t be written; the file is as it was"
}

func (c *call) insideOne(id int64, stamp string) error {
	c.editing.Lock()
	defer c.editing.Unlock()
	all, _, err := c.toWrite([]int64{id})
	if err != nil {
		return err
	}
	if len(all) != 1 || all[0].Stamp != stamp {
		return errStale
	}
	s := all[0]
	switch s.State {
	case insideDenied:
		return fs.ErrPermission
	case insideArriving:
		return errArriving
	}
	was, err := c.keys(c.r.Context(), []int64{id})
	if err != nil {
		return err
	}
	if err := c.writeTags(s); err != nil {
		slog.Warn("music: write inside", "disk", s.Disk, "path", s.Path, "err", err)
		return err
	}
	// From here on the file has it, even if the person goes away.
	ctx, stop := context.WithTimeout(context.WithoutCancel(c.r.Context()), time.Minute)
	defer stop()
	c.Audit(c.r, "music_written", s.Disk, s.Path, nil)
	if s.cover != "" {
		if _, err := c.DB().ExecContext(ctx, `UPDATE music_fixes SET cover_in = cover WHERE song_id = ? AND cover = ?`, id, s.cover); err != nil {
			return err
		}
	}
	if err := c.redo(ctx, []int64{id}); err != nil {
		return err
	}
	now, err := c.keys(ctx, []int64{id})
	if err != nil {
		return err
	}
	return c.followMarks(ctx, []int64{id}, was, now)
}

func (c *call) writeTags(s *insideSong) error {
	ctx := c.r.Context()
	f, err := c.Open(s.Disk, s.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() != s.size || st.ModTime().Unix() != s.mtime {
		return errStale
	}
	e := mediatags.Edit{Set: map[string]string{}}
	info, err := mediatags.Read(f, st.Size())
	if err != nil {
		return err
	}
	for name, x := range s.fixes {
		if fields[name].get == nil || fields[name].get(info) != x.Was {
			return errStale
		}
		e.Set[name] = x.To
	}
	if s.cover != "" {
		err := c.DB().QueryRowContext(ctx, `SELECT jpeg FROM music_covers WHERE sum = ?`, s.cover).Scan(&e.Cover)
		if errors.Is(err, sql.ErrNoRows) {
			return errStale
		}
		if err != nil {
			return err
		}
	}
	dir, err := c.CacheDir()
	if err != nil {
		return err
	}
	out, err := os.CreateTemp(dir, "song-*")
	if err != nil {
		return err
	}
	defer out.Close()
	os.Remove(out.Name())
	if err := mediatags.Write(out, f, st.Size(), e); err != nil {
		return err
	}
	ost, err := out.Stat()
	if err != nil {
		return err
	}
	if err := mediatags.Same(f, st.Size(), out, ost.Size(), e); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := c.Save(c.r, s.Disk, s.Path, &module.File{Disk: s.Disk, Path: s.Path, Size: s.size, MTime: s.mtime}, out, ost.Size()); err != nil {
		return err
	}
	if g, err := c.Open(s.Disk, s.Path); err == nil {
		if st, err := g.Stat(); err == nil {
			c.wrote.Store(place{s.Disk, s.Path}, [2]int64{st.Size(), st.ModTime().Unix()})
		}
		g.Close()
	}
	return nil
}
