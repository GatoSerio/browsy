package api

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/auth"
	"github.com/GatoSerio/browsy/internal/module"
	"github.com/GatoSerio/browsy/internal/module/works"
	"github.com/GatoSerio/browsy/internal/modules/music"
)

// worked waits until the queue has done the work of a kind, and gives what
// failed.
func (c *client) worked(kind string) map[string]string {
	c.e.t.Helper()
	return c.workedIn("music", "/api/m/music/work", kind)
}

func (c *client) workedIn(id, at, kind string) map[string]string {
	c.e.t.Helper()
	var out struct {
		N      int
		Failed map[string]string
	}
	soon(c.e.t, kind+" done", func() bool {
		var jobs []struct{ Type, Status string }
		json.Unmarshal(c.ok("GET", "/api/jobs", nil, 200), &jobs)
		for _, j := range jobs {
			if j.Type == "m:"+id+":"+kind && (j.Status == "queued" || j.Status == "running") {
				return false
			}
		}
		out.Failed = nil
		json.Unmarshal(c.ok("GET", at+"?kind="+kind, nil, 200), &out)
		return out.N == 0
	})
	return out.Failed
}

type tFound struct {
	Rows, Unknown []struct {
		ID, Key, Title, Artist, Error string
		Found                         []struct{ Field, Value, Source string }
	}
	N, None, Lacking int
	Last             string
}

func (c *client) found(lack string) (out tFound) {
	c.e.t.Helper()
	if err := json.Unmarshal(c.ok("GET", "/api/m/music/found?lack="+lack, nil, 200), &out); err != nil {
		c.e.t.Fatal(err)
	}
	return out
}

// What lacks something is looked up in the background, and waits to be saved.
func TestMusicLookAll(t *testing.T) {
	img := strings.Repeat("ab", 16)
	var asked, silent atomic.Int32
	hold := make(chan struct{}, 100)
	var held atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if held.Load() {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		if silent.Load() > 0 {
			w.WriteHeader(500)
			return
		}
		switch p := r.URL.Path; {
		case p == "/ws/2/release":
			fmt.Fprint(w, `{"releases":[]}`)
		case p == "/search/album" && strings.Contains(r.URL.RawQuery, "Junto"):
			// The first is only like it.
			fmt.Fprint(w, `{"data":[{"id":7,"title":"Junto ao mar","nb_tracks":2,"md5_image":"`+img+`","artist":{"name":"Cats"}},{"id":8,"title":"Junto (Remastered 2011)","nb_tracks":2,"md5_image":"`+img+`","artist":{"name":"The Cats"}}]}`)
		case p == "/search/album":
			fmt.Fprint(w, `{"data":[]}`)
		case p == "/album/8":
			fmt.Fprint(w, `{"id":8,"title":"Junto","release_date":"2001-05-05","artist":{"name":"Cats"},"genres":{"data":[{"name":"Fado"}]}}`)
		case p == "/album/8/tracks":
			fmt.Fprint(w, `{"data":[]}`)
		case strings.HasPrefix(p, "/images/cover/"+img):
			w.Write([]byte(jpegOf(t, color.RGBA{0, 200, 0, 255})))
		case p == "/api/search":
			fmt.Fprint(w, `[{"trackName":"Um","artistName":"Cats","duration":900,"syncedLyrics":"[00:01.00] a"},{"trackName":"Um","artistName":"Cats","duration":0,"plainLyrics":"lá lá"}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	old := music.LookupAt(music.LookAt{Brainz: srv.URL, Covers: srv.URL, Deezer: srv.URL, DeezerImages: srv.URL, Lyrics: srv.URL, Gap: time.Millisecond})
	rest := works.Rest
	works.Rest = time.Millisecond
	t.Cleanup(func() { works.Rest = rest; music.LookupAt(old); srv.Close() })

	m := newMusic(t, true)
	dir := filepath.Join(m.music, "a")
	songFile(t, filepath.Join(dir, "1.mp3"), 50, map[string]string{"TIT2": "Um", "TPE1": "Cats", "TALB": "Junto"})
	songFile(t, filepath.Join(dir, "2.mp3"), 50, map[string]string{"TIT2": "Dois", "TPE1": "Cats", "TALB": "Junto", "TCON": "Rock"})
	songFile(t, filepath.Join(m.music, "b", "1.mp3"), 50, map[string]string{"TIT2": "Só", "TPE1": "Ninguém", "TALB": "Nada", "TYER": "1999"})
	soon(t, "3 more songs", func() bool {
		all := m.rita.all()
		return all["Um"].ID != "" && all["Dois"].ID != "" && all["Só"].ID != ""
	})

	look := func(lack string, again bool) int {
		t.Helper()
		var out struct{ N int }
		json.Unmarshal(m.admin.ok("POST", "/api/m/music/look", map[string]any{"lack": lack, "again": again}, 200), &out)
		return out.N
	}
	row := func(f tFound, title string) string {
		for _, r := range f.Rows {
			if r.Title == title {
				return fmt.Sprint(r.Artist, r.Found)
			}
		}
		return ""
	}
	m.ana.ok("POST", "/api/m/music/look", map[string]any{"lack": "genre"}, 403)
	m.admin.ok("POST", "/api/m/music/look", map[string]any{"lack": "names"}, 400)
	if look("genre", false) == 0 {
		t.Fatal("nothing to look up")
	}
	if failed := m.admin.worked("look-albums"); len(failed) != 0 {
		t.Fatal(failed)
	}
	f := m.admin.found("genre")
	if got := row(f, "Junto"); got != "Cats[{cover dz:"+img+" Deezer} {year 2001 Deezer} {genre Fado Deezer}]" {
		t.Fatalf("%q %+v", got, f)
	}
	unknown := ""
	for _, u := range f.Unknown {
		unknown += u.Title + " "
	}
	if !strings.Contains(unknown, "Nada") || strings.Contains(unknown, "Junto") || f.None != len(f.Unknown) {
		t.Fatalf("%+v", f)
	}
	// Someone else's answers aren't theirs.
	if o := m.ana.found("genre"); o.N != 0 || o.None != 0 {
		t.Fatalf("%+v", o)
	}
	// Nothing is asked twice, unless they say so.
	n := asked.Load()
	if got := look("genre", false); got != 0 || asked.Load() != n {
		t.Fatal(got)
	}
	if got := look("genre", true); got != f.None {
		t.Fatal(got, f.None)
	}
	m.admin.worked("look-albums")

	// Nothing has changed yet. Saving fills in only what is missing, and not
	// what they don't want.
	if x := m.rita.all()["Um"]; x.Genre != "" {
		t.Fatalf("%+v", x)
	}
	f = m.admin.found("genre")
	not := map[string][]string{}
	for _, r := range f.Rows {
		if r.Title == "Junto" {
			not[r.ID] = []string{"year"}
		}
	}
	m.admin.ok("POST", "/api/m/music/found/save", map[string]any{"lack": "genre", "last": f.Last, "except": not}, 200)
	if failed := m.admin.worked("save"); len(failed) != 0 {
		t.Fatal(failed)
	}
	all := m.rita.all()
	if all["Um"].Genre != "Fado" || all["Dois"].Genre != "Rock" {
		t.Fatalf("%+v %+v", all["Um"], all["Dois"])
	}
	if e := m.admin.editLook(map[string]any{"songs": []string{all["Um"].ID, all["Dois"].ID}}); !e[0].OwnCover || !e[1].OwnCover || e[0].Now["year"] != "" {
		t.Fatalf("%+v", e)
	}
	if got := row(m.admin.found("genre"), "Junto") + row(m.admin.found("year"), "Junto"); got != "" {
		t.Fatal(got)
	}

	// Lyrics, which go beside the song.
	look("lyrics", false)
	m.admin.worked("look-lyrics")
	f = m.admin.found("lyrics")
	if got := row(f, "Um"); got != "Cats[{lyrics lá lá LRCLIB}]" {
		t.Fatalf("%q %+v", got, f)
	}
	m.admin.ok("POST", "/api/m/music/found/save", map[string]any{"lack": "lyrics", "last": f.Last}, 200)
	if failed := m.admin.worked("save"); len(failed) != 0 {
		t.Fatal(failed)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "1.lrc")); err != nil || string(b) != "lá lá\n" {
		t.Fatal(string(b), err)
	}

	// When nobody answers it rests, and what wasn't asked is asked later.
	silent.Store(1)
	if look("genre", true) == 0 {
		t.Fatal("nothing to look up")
	}
	m.admin.worked("look-albums")
	silent.Store(0)
	if row(m.admin.found("genre"), "Nada") != "" {
		t.Fatal("found?")
	}

	// It can be stopped, and started again at once.
	held.Store(true)
	first := look("genre", true)
	n = asked.Load()
	soon(t, "it asks", func() bool { return asked.Load() > n })
	var jobs []struct{ ID, Type, Status string }
	json.Unmarshal(m.admin.ok("GET", "/api/jobs", nil, 200), &jobs)
	for _, j := range jobs {
		if j.Type == "m:music:look-albums" && j.Status == "running" {
			m.ana.ok("DELETE", "/api/jobs/"+j.ID, nil, 404)
			m.admin.do("DELETE", "/api/jobs/"+j.ID, nil)
		}
	}
	if second := look("genre", true); second != first {
		t.Fatal(first, second)
	}
	held.Store(false)
	close(hold)
	m.admin.worked("look-albums")

	// Who loses the right to log in, loses the work too.
	m.admin.ok("GET", "/api/m/music/work?kind=x", nil, 400)
}

// Many at once, and only for who may still do it.
func TestMusicWork(t *testing.T) {
	m := newMusic(t, true)
	for i, name := range []string{"Um", "Dois", "Três"} {
		for _, q := range []string{"a", "b"} {
			songFile(t, filepath.Join(m.music, "Par", fmt.Sprint(i, q, ".mp3")), 50, map[string]string{"TIT2": name, "TPE1": "Par", "TALB": "Par", "TRCK": fmt.Sprint(i + 1)})
		}
	}
	type list struct {
		Same   int
		Easy   struct{ Groups, Songs, Size int }
		Groups []struct {
			Key   string
			Songs []struct{ ID, Title string }
		}
	}
	look := func() (out list) {
		json.Unmarshal(m.admin.ok("GET", "/api/m/music/copies", nil, 200), &out)
		return out
	}
	soon(t, "3 twice", func() bool { return look().Same == 3 && !m.rita.ok("getScanStatus").ScanStatus.Scanning })
	x := look()
	if x.Easy.Groups != 3 || x.Easy.Songs != 3 || x.Easy.Size == 0 {
		t.Fatalf("%+v", x)
	}
	best := func(c *client, status int, except ...string) (out struct{ N int }) {
		t.Helper()
		json.Unmarshal(c.ok("POST", "/api/m/music/copies/trash", map[string]any{"best": true, "except": except}, status), &out)
		return out
	}
	best(m.ana, 403)
	if got := best(m.admin, 200, x.Groups[1].Key); got.N != 2 {
		t.Fatal(got)
	}
	if failed := m.admin.worked("copies"); len(failed) != 0 {
		t.Fatal(failed)
	}
	if after := look(); after.Same != 1 || after.Groups[0].Key != x.Groups[1].Key {
		t.Fatalf("%+v", after)
	}

	// Corrections, in all files but those left out.
	all := m.rita.all()
	songs := []any{}
	for _, n := range []string{"Um", "Dois", "Onda"} {
		songs = append(songs, map[string]any{"id": all[n].ID, "set": map[string]any{"genre": "Novo"}})
	}
	m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"songs": songs}, 200)
	inside := func() (out struct {
		Total, Ready int
		Songs        []struct{ ID, State string }
	}) {
		json.Unmarshal(m.admin.ok("POST", "/api/m/music/inside/look", map[string]any{}, 200), &out)
		return out
	}
	// A file that changed in the last minute is left for later.
	m.aged(t)
	soon(t, "3 to write", func() bool { return inside().Ready == 3 })
	m.ana.ok("POST", "/api/m/music/inside/all", map[string]any{}, 403)
	m.admin.ok("POST", "/api/m/music/inside/all", map[string]any{"except": []string{all["Onda"].ID}}, 200)
	if failed := m.admin.worked("inside"); len(failed) != 0 {
		t.Fatal(failed)
	}
	if left := inside(); left.Total != 1 || left.Songs[0].ID != all["Onda"].ID {
		t.Fatalf("%+v", left)
	}
	m.admin.ok("POST", "/api/m/music/inside/all", map[string]any{"only": []string{all["Onda"].ID}}, 200)
	m.admin.worked("inside")
	if left := inside(); left.Total != 0 {
		t.Fatalf("%+v", left)
	}
}

// Work ends for someone who can't log in any more.
func TestWorkOfWhoLeft(t *testing.T) {
	m := newMusic(t, false)
	h := moduleHost{s: m.s, id: "music"}
	var r *http.Request
	req := httptest.NewRequest("GET", "/", nil)
	begun, gone, ended := make(chan bool), make(chan bool), make(chan error, 2)
	r = req.WithContext(context.WithValue(req.Context(), userKey, &auth.User{ID: 2, Username: "bia"}))
	h.Queue(r, "a", "x", "Look up lyrics", func(w module.Work) error {
		if as, err := w.Request(); err != nil || userFrom(as).Username != "bia" {
			t.Error(err)
		}
		begun <- true
		<-gone
		_, err := w.Request()
		ended <- err
		return err
	})
	<-begun
	// Another lane doesn't wait for this one, and the same one does.
	other, same := make(chan bool), make(chan bool, 1)
	h.Queue(r, "b", "x", "Look up lyrics", func(module.Work) error { close(other); return nil })
	h.Queue(r, "a", "x", "Look up lyrics", func(module.Work) error { same <- true; return nil })
	<-other
	select {
	case <-same:
		t.Fatal("two at once in one lane")
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := m.s.DB.Exec(`UPDATE users SET disabled = 1 WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	close(gone)
	if err := <-ended; err == nil {
		t.Fatal("went on")
	}
	<-same
}
