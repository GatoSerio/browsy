package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/mediatags"
)

type tInside struct {
	Songs []struct {
		ID, Path, State, Stamp string
		Changes                []struct{ Field, From, To string }
	}
	Total, Others int
	Done          int
	Failed        []struct{ ID, Error string }
}

func (c *client) inside(ids ...string) (out tInside) {
	c.e.t.Helper()
	if err := json.Unmarshal(c.ok("POST", "/api/m/music/inside/look", map[string]any{"songs": ids}, 200), &out); err != nil {
		c.e.t.Fatal(err)
	}
	return out
}

func (c *client) writeInside(list tInside) (out tInside) {
	c.e.t.Helper()
	songs := []map[string]string{}
	for _, s := range list.Songs {
		songs = append(songs, map[string]string{"id": s.ID, "stamp": s.Stamp})
	}
	if err := json.Unmarshal(c.ok("POST", "/api/m/music/inside", map[string]any{"songs": songs}, 200), &out); err != nil {
		c.e.t.Fatal(err)
	}
	return out
}

// aged makes the library's files look as if nobody had written to them for
// an hour, and has them read again.
func (m *musicEnv) aged(t *testing.T) {
	t.Helper()
	then := time.Now().Add(-time.Hour)
	for _, dir := range []string{m.music, m.raw} {
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				os.Chtimes(p, then, then)
			}
			return err
		})
	}
	if err := m.s.Index.ScanDisk(t.Context(), "media"); err != nil {
		t.Fatal(err)
	}
	m.rita.ok("startScan")
	soon(t, "read again", func() bool {
		var n int
		m.s.DB.QueryRow(`SELECT count(*) FROM music_songs WHERE missing_since IS NULL AND mtime != ?`, then.Unix()).Scan(&n)
		return n == 0 && !m.rita.ok("getScanStatus").ScanStatus.Scanning
	})
}

func TestMusicInside(t *testing.T) {
	m := newMusic(t, true)
	purrFile, ondaFile := filepath.Join(m.music, "The Cats", "Milk", "03 - Purr.mp3"), filepath.Join(m.music, "Bia", "Mar", "01 Onda.mp3")
	info := func(p string) *mediatags.Info {
		b, _ := os.ReadFile(p)
		i, err := mediatags.Read(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	all := m.rita.all()
	purr, onda := all["Purr"], all["Onda"]
	if x := m.admin.inside(); x.Total != 0 {
		t.Fatalf("nothing was put right yet: %+v", x)
	}
	var pic struct{ ID string }
	json.Unmarshal(m.admin.ok("POST", "/api/m/music/covers?song="+purr.ID, []byte(jpegOf(t, color.RGBA{0, 200, 0, 255})), 200), &pic)
	m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"songs": []any{set(purr.ID, "title", "Ronrom", "year", "2001")}, "cover": pic.ID}, 200)
	m.admin.ok("PUT", "/api/m/music/edit", fixes(set(onda.ID, "album", "Oceano")), 200)

	// Only admins, and only what was looked at.
	m.ana.ok("POST", "/api/m/music/inside/look", map[string]any{}, 403)
	m.ana.ok("POST", "/api/m/music/inside", map[string]any{"songs": []any{}}, 403)
	if x := m.admin.inside(); x.Total != 2 || x.Songs[0].State != "arriving" {
		t.Fatalf("just written, perhaps still being copied: %+v", x)
	} else if r := m.admin.writeInside(x); r.Done != 0 || len(r.Failed) != 2 {
		t.Fatalf("%+v", r)
	}
	m.aged(t)
	list := m.admin.inside(purr.ID)
	if len(list.Songs) != 1 || list.Songs[0].State != "ready" || fmt.Sprint(list.Songs[0].Changes) != "[{title Purr Ronrom} {year 1999 2001} {cover  }]" {
		t.Fatalf("%+v", list)
	}
	old, _ := os.ReadFile(purrFile)
	stale := list
	stale.Songs = append(stale.Songs[:0:0], stale.Songs...)
	stale.Songs[0].Stamp = strings.Repeat("0", 16)
	if r := m.admin.writeInside(stale); r.Done != 0 || len(r.Failed) != 1 {
		t.Fatalf("%+v", r)
	}
	if b, _ := os.ReadFile(purrFile); !bytes.Equal(b, old) {
		t.Fatal("it was changed")
	}

	m.rita.ok("star", "id", purr.ID)
	if r := m.admin.writeInside(list); r.Done != 1 {
		t.Fatalf("%+v", r)
	}
	i := info(purrFile)
	if i.Title != "Ronrom" || i.Year != "2001" || i.BPM != 128 || i.ISRC != "PTABC2400001" || i.Artist != "The Cats" || !i.Picture {
		t.Fatalf("%+v", i)
	}
	// The same song, with its heart and cover; nothing is left to write.
	now := m.rita.all()["Ronrom"]
	if now.ID != purr.ID || now.Starred == "" || now.CoverArt == "" {
		t.Fatalf("%+v", now)
	}
	if e := m.admin.editLook(map[string]any{"songs": []string{purr.ID}}); len(e[0].Fixed) != 0 || !e[0].OwnCover {
		t.Fatalf("%+v", e)
	}
	if x := m.admin.inside(); x.Total != 1 || x.Songs[0].ID != onda.ID {
		t.Fatalf("%+v", x)
	}
	var h struct{ Inside int }
	json.Unmarshal(m.admin.ok("GET", "/api/m/music/health", nil, 200), &h)
	if h.Inside != 1 {
		t.Fatalf("%+v", h)
	}
	// The file as it was is among its versions.
	var size int64
	if m.s.DB.QueryRow(`SELECT size FROM versions WHERE path LIKE '%Purr.mp3'`).Scan(&size); size != int64(len(old)) {
		t.Fatal("no version", size)
	}
	// Browsy wrote it: it can be changed again at once.
	m.admin.ok("PUT", "/api/m/music/edit", fixes(set(purr.ID, "title", "Ronrom 2")), 200)
	if r := m.admin.writeInside(m.admin.inside(purr.ID)); r.Done != 1 || info(purrFile).Title != "Ronrom 2" {
		t.Fatalf("%+v", r)
	}

	// A tagger went over the other meanwhile: what was shown isn't written.
	list = m.admin.inside(onda.ID)
	songFile(t, ondaFile, 100, map[string]string{"TIT2": "Onda", "TPE1": "Bía Sol", "TALB": "Mar", "TBPM": "99"})
	if r := m.admin.writeInside(list); r.Done != 0 || len(r.Failed) != 1 || info(ondaFile).Album != "Mar" {
		t.Fatalf("%+v", r)
	}
}

func TestMusicCopies(t *testing.T) {
	m := newMusic(t, true)
	flac, _ := os.ReadFile("../mediatags/testdata/song.flac")
	flacAs := func(p string, set map[string]string) {
		var b bytes.Buffer
		if err := mediatags.Write(&b, bytes.NewReader(flac), int64(len(flac)), mediatags.Edit{Set: set}); err != nil {
			t.Fatal(err)
		}
		writeAt(t, p, b.Bytes())
	}
	fi, _ := mediatags.Read(bytes.NewReader(flac), int64(len(flac)))
	secs := max(int(fi.Duration), 1)
	dir := filepath.Join(m.music, "Dois", "Par")
	flacAs(filepath.Join(dir, "1.flac"), map[string]string{"title": "Gémeo", "artist": "Dois", "album": "Par", "albumArtist": "", "track": "1", "disc": ""})
	songFile(t, filepath.Join(dir, "1.mp3"), secs, map[string]string{"TIT2": "Gemeo", "TPE1": "Dois", "TALB": "Par", "TRCK": "1"})
	songFile(t, filepath.Join(dir, "2.mp3"), secs, map[string]string{"TIT2": "Gémeo", "TPE1": "Dois", "TALB": "Par", "TRCK": "2"})
	songFile(t, filepath.Join(m.music, "Best", "9.mp3"), secs, map[string]string{"TIT2": "Gémeo", "TPE1": "Dois", "TALB": "O melhor", "TRCK": "9"})
	songFile(t, filepath.Join(m.music, "Best", "8.mp3"), secs+60, map[string]string{"TIT2": "Gémeo", "TPE1": "Dois", "TALB": "O melhor", "TRCK": "8"})
	writeAt(t, filepath.Join(dir, "1.lrc"), []byte("la\n"))
	type file struct {
		ID, Format, Album, Path string
		Track, Audience         int
	}
	type group struct {
		Why, Key string
		Songs    []file
	}
	look := func() (out struct {
		Groups       []group
		Same, Albums int
	}) {
		t.Helper()
		if err := json.Unmarshal(m.admin.ok("GET", "/api/m/music/copies", nil, 200), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	soon(t, "9 songs", func() bool {
		var n int
		m.s.DB.QueryRow(`SELECT count(*) FROM music_songs WHERE missing_since IS NULL`).Scan(&n)
		return n == 9 && !m.rita.ok("getScanStatus").ScanStatus.Scanning
	})
	x := look()
	if x.Same != 1 || x.Albums != 1 || len(x.Groups[0].Songs) != 2 || x.Groups[0].Songs[0].Format != "FLAC" || x.Groups[0].Songs[1].Format != "MP3" || x.Groups[0].Songs[1].Track != 1 {
		t.Fatalf("the FLAC first, and the one of another place on the album apart: %+v", x)
	}
	best, worse := x.Groups[0].Songs[0], x.Groups[0].Songs[1]
	m.ana.ok("GET", "/api/m/music/copies", nil, 403)
	m.ana.ok("POST", "/api/m/music/copies/trash", map[string]any{"keep": best.ID, "trash": []string{worse.ID}}, 403)
	trash := func(status int, keep string, gone ...string) {
		t.Helper()
		m.admin.ok("POST", "/api/m/music/copies/trash", map[string]any{"key": x.Groups[0].Key, "keep": keep, "trash": gone}, status)
	}
	trash(400, best.ID)
	trash(400, best.ID, best.ID)
	trash(409, best.ID, worse.ID, m.rita.all()["Onda"].ID)

	// What people had in the MP3 passes to the FLAC.
	m.rita.ok("star", "id", worse.ID)
	m.rita.ok("scrobble", "id", worse.ID)
	m.bia.ok("setRating", "id", worse.ID, "rating", "4")
	m.rita.ok("createPlaylist", "name", "Um", "songId", worse.ID)
	m.rita.ok("createPlaylist", "name", "Os dois", "songId", best.ID, "songId", worse.ID)
	trash(200, best.ID, worse.ID)
	if failed := m.admin.worked("copies"); len(failed) != 0 {
		t.Fatal(failed)
	}
	if _, err := os.Stat(filepath.Join(dir, "1.mp3")); !os.IsNotExist(err) {
		t.Fatal("it is still there")
	}
	for _, n := range []string{"1.flac", "1.lrc", "2.mp3"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	s := m.rita.ok("getSong", "id", best.ID).Song
	if s.Starred == "" || s.PlayCount != 1 || m.bia.ok("getSong", "id", best.ID).Song.UserRating != 4 {
		t.Fatalf("%+v", s)
	}
	rows, err := m.s.DB.Query(`SELECT p.name, count(*) FROM music_playlists p JOIN music_playlist_songs s ON s.playlist_id = p.id WHERE s.song_id = ? GROUP BY p.id ORDER BY p.name`, best.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := ""
	for rows.Next() {
		var name string
		var n int
		rows.Scan(&name, &n)
		got += fmt.Sprint(name, n, ";")
	}
	if got != "Os dois1;Um1;" {
		t.Fatal(got)
	}

	// One on another album: both are wanted.
	x = look()
	if x.Same != 0 || x.Albums != 1 {
		t.Fatalf("%+v", x)
	}
	m.admin.ok("POST", "/api/m/music/names/apart", map[string]any{"kind": "copy", "names": x.Groups[0].Key}, 200)
	if x = look(); x.Albums != 0 {
		t.Fatalf("%+v", x)
	}

	// Two names of one file: neither goes.
	if err := os.Link(filepath.Join(dir, "2.mp3"), filepath.Join(dir, "2b.mp3")); err != nil {
		t.Skip(err)
	}
	soon(t, "a link", func() bool { return look().Same == 1 })
	x = look()
	m.admin.ok("POST", "/api/m/music/copies/trash", map[string]any{"best": true}, 200)
	if failed := m.admin.worked("copies"); !strings.Contains(failed[x.Groups[0].Key], "one file") {
		t.Fatal(failed)
	}
	if _, err := os.Stat(filepath.Join(dir, "2.mp3")); err != nil {
		t.Fatal(err)
	}
}
