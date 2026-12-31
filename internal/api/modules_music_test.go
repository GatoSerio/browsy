package api

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image/color"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/music"
)

func init() { music.LookEvery = 30 * time.Millisecond }

// songFile makes an MP3 with room to spare in its tag, as taggers leave: a
// change of tags needn't change the file's size.
func songFile(t *testing.T, p string, seconds int, tags map[string]string) {
	t.Helper()
	var frames bytes.Buffer
	for id, v := range tags {
		frames.WriteString(id)
		if id == "APIC" {
			v = "\x00image/jpeg\x00\x03\x00" + v
		} else if id != "UFID" {
			v = "\x03" + v
		}
		binary.Write(&frames, binary.BigEndian, uint32(len(v)))
		frames.Write([]byte{0, 0})
		frames.WriteString(v)
	}
	n := 4096
	if frames.Len() > n {
		t.Fatal("tags too big")
	}
	b := append([]byte("ID3\x03\x00\x00"), byte(n>>21&0x7f), byte(n>>14&0x7f), byte(n>>7&0x7f), byte(n&0x7f))
	b = append(b, frames.Bytes()...)
	b = append(b, make([]byte, n-frames.Len())...)
	frame := make([]byte, 417) // 128 kbit/s, 44.1 kHz
	copy(frame, "\xff\xfb\x90\x00")
	for range seconds * 16000 / 417 {
		b = append(b, frame...)
	}
	writeAt(t, p, b)
}

// musicApp is a Subsonic app.
type musicApp struct {
	e              *env
	user, password string
}

func (a musicApp) get(method string, kv ...string) (int, http.Header, []byte) {
	a.e.t.Helper()
	q := url.Values{"u": {a.user}, "s": {"salt1"}, "v": {"1.16.1"}, "c": {"test"}, "f": {"json"}}
	sum := md5.Sum([]byte(a.password + "salt1"))
	q.Set("t", hex.EncodeToString(sum[:]))
	for i := 0; i < len(kv); i += 2 {
		if kv[i] == "f" {
			q.Set("f", kv[i+1])
			continue
		}
		q.Add(kv[i], kv[i+1])
	}
	r, err := http.Get(a.e.ts.URL + "/rest/" + method + "?" + q.Encode())
	if err != nil {
		a.e.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, r.Header, b
}

type tSong struct {
	ID, Title, Artist, Album, AlbumID, ArtistID, Path, CoverArt, Suffix, ContentType, Genre, Starred string
	Duration, BPM, PlayCount, UserRating, Track, SongCount, AlbumCount                               int
	Name                                                                                             string
	ISRC                                                                                             []string
	Song, Entry, Child                                                                               []tSong
	Value                                                                                            string
	Start                                                                                            int
	IsDir, Public, Readonly                                                                          bool
	Owner                                                                                            string
	ReplayGain                                                                                       struct{ TrackGain float64 }
}

type tAnswer struct {
	SimilarSongs2 struct{ Song []tSong }
	Status        string
	Error         struct {
		Code    int
		Message string
	}
	SearchResult3 struct{ Artist, Album, Song []tSong }
	Starred2      struct{ Artist, Album, Song []tSong }
	AlbumList2    struct{ Album []tSong }
	Album         tSong
	Song          tSong
	Artist        struct {
		Name  string
		Album []tSong
	}
	Artists struct {
		Index []struct {
			Name   string
			Artist []tSong
		}
	}
	Indexes struct {
		Index []struct {
			Name   string
			Artist []tSong
		}
	}
	Directory    tSong
	Genres       struct{ Genre []tSong }
	MusicFolders struct {
		MusicFolder []struct {
			ID   int64
			Name string
		}
	}
	Playlists struct{ Playlist []tSong }
	Playlist  tSong
	PlayQueue struct {
		Entry    []tSong
		Current  string
		Position int
	}
	Bookmarks struct {
		Bookmark []struct {
			Position int
			Entry    tSong
		}
	}
	NowPlaying struct{ Entry []tSong }
	LyricsList struct {
		StructuredLyrics []struct {
			Synced bool
			Line   []tSong
		}
	}
	ScanStatus struct {
		Scanning bool
		Count    int
	}
}

func (a musicApp) try(method string, kv ...string) (out tAnswer) {
	a.e.t.Helper()
	_, _, b := a.get(method, kv...)
	var x struct {
		R tAnswer `json:"subsonic-response"`
	}
	if err := json.Unmarshal(b, &x); err != nil {
		a.e.t.Fatalf("%s: %v in %.300s", method, err, b)
	}
	return x.R
}

func (a musicApp) ok(method string, kv ...string) tAnswer {
	a.e.t.Helper()
	out := a.try(method, kv...)
	if out.Status != "ok" {
		a.e.t.Fatalf("%s %v: %+v", method, kv, out.Error)
	}
	return out
}

func (a musicApp) refused(code int, method string, kv ...string) {
	a.e.t.Helper()
	if out := a.try(method, kv...); out.Status != "failed" || out.Error.Code != code {
		a.e.t.Fatalf("%s %v: want error %d, got %+v", method, kv, code, out)
	}
}

func (a musicApp) all() map[string]tSong {
	a.e.t.Helper()
	m := map[string]tSong{}
	for _, s := range a.ok("search3", "query", `""`, "songCount", "500").SearchResult3.Song {
		m[s.Title] = s
	}
	return m
}

func songTitles(ss []tSong) string {
	var out []string
	for _, s := range ss {
		if s.Title == "" {
			s.Title = s.Name
		}
		out = append(out, s.Title)
	}
	return strings.Join(out, "|")
}

func (c *client) musicApp(user string) musicApp {
	c.e.t.Helper()
	var x struct{ Username, Password string }
	json.Unmarshal(c.ok("POST", "/api/m/music/apps", map[string]string{"name": "phone"}, 200), &x)
	if x.Username != user {
		c.e.t.Fatal(x)
	}
	return musicApp{c.e, user, x.Password}
}

type musicEnv struct {
	*env
	s          *Server
	music, raw string
	admin, ana *client
	rita, bia  musicApp // rita is the admin, bia sees the folder Music only
}

func newMusic(t *testing.T, watch bool, also ...string) *musicEnv {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = append([]string{"music"}, also...) })
	m := &musicEnv{env: e, s: srvOf(e), music: filepath.Join(e.disks, "media", "Music"), raw: filepath.Join(e.disks, "media", "Music-raw")}
	red, blue := jpegOf(t, color.RGBA{200, 0, 0, 255}), jpegOf(t, color.RGBA{0, 0, 200, 255})
	songFile(t, filepath.Join(m.music, "Bia", "Mar", "01 Onda.mp3"), 100, map[string]string{"TIT2": "Onda", "TPE1": "Bía Sol", "TALB": "Mar", "TRCK": "1/2", "TCON": "Pop", "TYER": "2001", "APIC": red})
	songFile(t, filepath.Join(m.music, "Bia", "Mar", "02 Sal.mp3"), 120, map[string]string{"TIT2": "Sal", "TPE1": "Bia Sol; Rui Lua", "TALB": "MAR", "TPE2": "Bia Sol", "TRCK": "2/2", "TCON": "Pop", "TYER": "2001", "APIC": red})
	songFile(t, filepath.Join(m.music, "The Cats", "Milk", "03 - Purr.mp3"), 60, map[string]string{"TIT2": "Purr", "TPE1": "The Cats", "TALB": "Milk", "TCON": "Rock", "TYER": "1999", "TBPM": "128", "TSRC": "PTABC2400001"})
	writeAt(t, filepath.Join(m.music, "The Cats", "Milk", "folder.jpg"), []byte(blue))
	writeAt(t, filepath.Join(m.music, "The Cats", "Milk", "03 - Purr.lrc"), []byte("[ti:x]\n[offset:500]\n[00:02.50]Second\n[00:01.00][00:03]First\n"))
	songFile(t, filepath.Join(m.raw, "Nova - Chegada.mp3"), 90, nil)

	m.admin, m.ana = e.client(), e.client()
	m.admin.ok("POST", "/api/setup", map[string]string{"username": "rita", "password": "a-long-password"}, 200)
	m.admin.ok("POST", "/api/admin/users", map[string]any{"username": "bia", "password": "bia-password-1"}, 200)
	m.ana.ok("POST", "/api/auth/login", map[string]string{"username": "bia", "password": "bia-password-1"}, 200)
	m.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": 2, "disk": "media", "path": "Music", "access": "read"}, 200)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := m.s.Index.ScanDisk(ctx, "media"); err != nil {
		t.Fatal(err)
	}
	if watch {
		go m.s.Index.Run(ctx)
	}
	m.s.startModules(ctx)
	m.admin.ok("POST", "/api/m/music/admin/folders", map[string]string{"disk": "media", "path": "Music"}, 200)
	m.admin.ok("POST", "/api/m/music/admin/folders", map[string]string{"disk": "media", "path": "Music-raw"}, 200)
	m.rita, m.bia = m.admin.musicApp("rita"), m.ana.musicApp("bia")
	soon(t, "4 songs", func() bool { return len(m.rita.all()) == 4 })
	soon(t, "at rest", func() bool { return !m.rita.ok("getScanStatus").ScanStatus.Scanning })
	return m
}

func TestMusicBrowse(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	purr, onda, sal, nova := all["Purr"], all["Onda"], all["Sal"], all["Chegada"]
	if purr.BPM != 128 || purr.Path != "The Cats/Milk/03 - Purr.mp3" || len(purr.ISRC) != 1 || purr.Duration != 60 || purr.ContentType != "audio/mpeg" {
		t.Fatalf("%+v", purr)
	}
	if nova.Artist != "Nova" || nova.Album != "[Unknown album]" {
		t.Fatalf("named after its file: %+v", nova)
	}
	for id, want := range map[string]string{onda.ID: "Bía Sol - Mar - Onda.mp3", sal.ID: "Bia Sol, Rui Lua - MAR - Sal.mp3", nova.ID: "Nova - Chegada.mp3"} {
		_, h, _ := m.rita.get("download", "id", id)
		if kind, names, err := mime.ParseMediaType(h.Get("Content-Disposition")); err != nil || kind != "attachment" || names["filename"] != want {
			t.Fatalf("%q isn't called %q", h.Get("Content-Disposition"), want)
		}
	}
	// The same album and artist, written in two ways; one picture for both.
	if onda.AlbumID != sal.AlbumID || onda.ArtistID != sal.ArtistID || onda.CoverArt != sal.CoverArt || onda.CoverArt == "" {
		t.Fatalf("%+v\n%+v", onda, sal)
	}
	if al := m.rita.ok("getAlbum", "id", onda.AlbumID).Album; al.SongCount != 2 || songTitles(al.Song) != "Onda|Sal" || al.Duration != 220 {
		t.Fatalf("%+v", al)
	}
	var names []string
	for _, i := range m.rita.ok("getArtists").Artists.Index {
		names = append(names, i.Name+":"+songTitles(i.Artist))
	}
	if got := strings.Join(names, " "); got != "B:Bia Sol C:The Cats N:Nova" && got != "B:Bía Sol C:The Cats N:Nova" {
		t.Fatal(got)
	}
	// Someone who is only on a song is found by it.
	if a := m.rita.ok("getArtist", "id", "ar-"+strings.TrimPrefix(artistOn(t, m.rita, sal.ID, 1), "ar-")).Artist; a.Name != "Rui Lua" || songTitles(a.Album) != "MAR" && songTitles(a.Album) != "Mar" {
		t.Fatalf("%+v", a)
	}
	for list, want := range map[string]string{"alphabeticalByName": "[Unknown album]|MAR|Milk", "byYear": "Milk|MAR", "starred": "", "frequent": "", "byGenre": "MAR"} {
		if got := songTitles(m.rita.ok("getAlbumList2", "type", list, "genre", "pop", "fromYear", "1990", "toYear", "2010").AlbumList2.Album); !strings.EqualFold(got, want) && !strings.EqualFold(got, "Mar|Milk|[Unknown album]") {
			t.Fatalf("%s: %q", list, got)
		}
	}
	if g := m.rita.ok("getGenres").Genres.Genre; len(g) != 2 || g[0].Value != "Pop" || g[0].SongCount != 2 || g[0].AlbumCount != 1 {
		t.Fatalf("%+v", g)
	}
	if r := m.rita.ok("search3", "query", "sol MAR").SearchResult3; len(r.Song) != 2 || len(r.Album) != 1 || len(r.Artist) != 0 {
		t.Fatalf("%+v", r)
	}
	if r := m.rita.ok("search3", "query", "bía", "songCount", "1").SearchResult3; len(r.Artist) != 1 || len(r.Song) != 1 {
		t.Fatalf("%+v", r)
	}
	// By folder.
	root := m.rita.ok("getIndexes").Indexes.Index
	if len(root) != 2 || root[0].Name != "B" || root[1].Name != "C" {
		t.Fatalf("%+v", root)
	}
	dir := m.rita.ok("getMusicDirectory", "id", root[0].Artist[0].ID).Directory
	if len(dir.Child) != 1 || !dir.Child[0].IsDir || dir.Child[0].Title != "Mar" {
		t.Fatalf("%+v", dir)
	}
	if d := m.rita.ok("getMusicDirectory", "id", dir.Child[0].ID).Directory; songTitles(d.Child) != "Onda|Sal" {
		t.Fatalf("%+v", d)
	}
	// Lyrics from the file beside it, in order and moved by the offset.
	ly := m.rita.ok("getLyricsBySongId", "id", purr.ID).LyricsList.StructuredLyrics
	if len(ly) != 1 || !ly[0].Synced || len(ly[0].Line) != 3 || ly[0].Line[0].Start != 500 || ly[0].Line[1].Value != "Second" || ly[0].Line[2].Start != 2500 {
		t.Fatalf("%+v", ly)
	}
	// Everything as XML too, well formed.
	for _, q := range [][]string{{"ping"}, {"getArtists"}, {"getAlbum", "id", onda.AlbumID}, {"getGenres"}, {"getLyricsBySongId", "id", purr.ID}, {"getUser"}, {"getSong", "id", "999"}, {"getOpenSubsonicExtensions"}} {
		_, h, b := m.rita.get(q[0], append(q[1:], "f", "xml")...)
		d := xml.NewDecoder(bytes.NewReader(b))
		for {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: %v in %s", q[0], err, b)
			}
		}
		if !strings.Contains(h.Get("Content-Type"), "xml") || !bytes.Contains(b, []byte(`<subsonic-response`)) {
			t.Fatalf("%s", b)
		}
	}
	_, _, b := m.rita.get("getLyricsBySongId", "id", purr.ID, "f", "xml")
	if !bytes.Contains(b, []byte(`<line start="2000">Second</line>`)) {
		t.Fatalf("%s", b)
	}
}

func artistOn(t *testing.T, a musicApp, id string, i int) string {
	t.Helper()
	_, _, b := a.get("getSong", "id", id)
	var x struct {
		R struct {
			Song struct{ Artists []struct{ ID string } }
		} `json:"subsonic-response"`
	}
	json.Unmarshal(b, &x)
	return x.R.Song.Artists[i].ID
}

func TestMusicAccess(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	nova := all["Chegada"].ID
	if got := m.bia.all(); len(got) != 3 || got["Chegada"].ID != "" {
		t.Fatalf("%v", got)
	}
	if f := m.bia.ok("getMusicFolders").MusicFolders.MusicFolder; len(f) != 1 || f[0].Name != "Music" {
		t.Fatalf("%+v", f)
	}
	// What they can't read isn't there, however they ask.
	for _, q := range [][]string{{"getSong", "id", nova}, {"stream", "id", nova}, {"download", "id", nova}, {"getCoverArt", "id", nova}, {"getLyricsBySongId", "id", nova},
		{"star", "id", nova}, {"setRating", "id", nova, "rating", "5"}, {"scrobble", "id", nova}, {"createBookmark", "id", nova, "position", "1"},
		{"createPlaylist", "name", "x", "songId", nova}, {"getAlbum", "id", all["Chegada"].AlbumID}, {"getArtist", "id", all["Chegada"].ArtistID},
		{"star", "albumId", all["Chegada"].AlbumID}, {"getSimilarSongs2", "id", nova}} {
		m.bia.refused(70, q[0], q[1:]...)
	}
	m.bia.refused(50, "startScan", "fullScan", "true")
	m.bia.refused(50, "getUser", "username", "rita")
	m.bia.ok("startScan")

	// A shared playlist shows each person the songs they can read.
	pl := m.rita.ok("createPlaylist", "name", "Mix", "songId", nova, "songId", all["Purr"].ID).Playlist
	m.bia.refused(70, "getPlaylist", "id", pl.ID)
	m.rita.ok("updatePlaylist", "playlistId", pl.ID, "public", "true")
	p := m.bia.ok("getPlaylist", "id", pl.ID).Playlist
	if songTitles(p.Entry) != "Purr" || p.SongCount != 1 || !p.Readonly || p.Owner != "rita" {
		t.Fatalf("%+v", p)
	}
	m.bia.refused(50, "deletePlaylist", "id", pl.ID)
	m.bia.refused(50, "updatePlaylist", "playlistId", pl.ID, "name", "Mine")
	m.bia.refused(50, "createPlaylist", "playlistId", pl.ID, "songId", all["Purr"].ID)

	// A folder left out of one's own library.
	var fs []struct {
		ID     int64
		Name   string
		Hidden bool
	}
	json.Unmarshal(m.admin.ok("GET", "/api/m/music/folders", nil, 200), &fs)
	if len(fs) != 2 {
		t.Fatal(fs)
	}
	m.admin.ok("PUT", fmt.Sprintf("/api/m/music/folders/%d", fs[0].ID), map[string]bool{"hidden": true}, 200)
	if got := m.rita.all(); len(got) != 1 {
		t.Fatalf("%v", got)
	}
	if got := m.bia.all(); len(got) != 3 {
		t.Fatal("one person's choice changed another's library")
	}
	m.admin.ok("PUT", fmt.Sprintf("/api/m/music/folders/%d", fs[0].ID), map[string]bool{"hidden": false}, 200)
	if got := m.rita.ok("search3", "query", "", "songCount", "50", "musicFolderId", fmt.Sprint(fs[1].ID)).SearchResult3.Song; songTitles(got) != "Chegada" {
		t.Fatal(songTitles(got))
	}

	// Access taken away counts at once.
	m.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": 2, "disk": "media", "path": "Music/The Cats", "access": "none"}, 200)
	if got := m.bia.all(); len(got) != 2 {
		t.Fatalf("%v", got)
	}
	m.admin.ok("PATCH", "/api/admin/users/2", map[string]any{"disabled": true}, 200)
	m.bia.refused(40, "ping")
}

func TestMusicLogin(t *testing.T) {
	m := newMusic(t, false)
	raw := func(q string) (out tAnswer) {
		t.Helper()
		r, err := http.Get(m.ts.URL + "/rest/ping.view?f=json&c=x&" + q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		var x struct {
			R tAnswer `json:"subsonic-response"`
		}
		json.NewDecoder(r.Body).Decode(&x)
		return x.R
	}
	pw := m.bia.password
	for _, q := range []string{"u=bia&p=" + pw, "u=bia&p=enc:" + hex.EncodeToString([]byte(pw)), "apiKey=" + pw} {
		if a := raw(q); a.Status != "ok" {
			t.Fatalf("%s: %+v", q, a)
		}
	}
	for q, code := range map[string]int{
		"u=bia&p=bia-password-1": 40, // the account's own password isn't for apps
		"u=rita&p=" + pw:         40, "u=bia&t=00&s=x": 40, "u=bia": 10, "": 10, "apiKey=nope": 44, "u=bia&apiKey=" + pw: 43, "u=nobody&p=x": 40,
	} {
		if a := raw(q); a.Error.Code != code {
			t.Fatalf("%s: %+v", q, a)
		}
	}
	// POST with a form, as OpenSubsonic apps do.
	r, err := http.PostForm(m.ts.URL+"/rest/ping", url.Values{"u": {"bia"}, "p": {pw}, "f": {"json"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if !strings.Contains(string(b), `"ok"`) || r.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("%s", b)
	}
	// A browser's login isn't one here, nor does the music password open files.
	res, err := m.admin.c.Get(m.ts.URL + "/rest/getArtists?f=json")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if !strings.Contains(string(b), `"failed"`) {
		t.Fatalf("%s", b)
	}
	req, _ := http.NewRequest("PROPFIND", m.ts.URL+"/dav/", nil)
	req.SetBasicAuth("bia", pw)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 401 {
		t.Fatal(res, err)
	}
	// The password can be read back only with the key beside the database.
	var sealed string
	m.s.DB.QueryRow(`SELECT sealed FROM app_passwords WHERE user_id = 2`).Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, pw) {
		t.Fatal(sealed)
	}
	if st, err := os.Stat(filepath.Join(m.s.Cfg.DataDir, "apps.key")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatal(st, err)
	}
	// Revoked in Account: over.
	var list []struct {
		ID    int64
		Scope string
	}
	json.Unmarshal(m.ana.ok("GET", "/api/me/app-passwords", nil, 200), &list)
	if len(list) != 1 || list[0].Scope != "music" {
		t.Fatal(list)
	}
	m.ana.ok("DELETE", fmt.Sprintf("/api/me/app-passwords/%d", list[0].ID), nil, 200)
	m.bia.refused(40, "ping")
	// The web app changes things with POST only.
	m.ana.ok("GET", "/api/m/music/rest/ping", nil, 200)
	m.ana.ok("GET", "/api/m/music/rest/star?id=1", nil, 405)
}

func TestMusicMarks(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	a, b, c := all["Onda"].ID, all["Sal"].ID, all["Purr"].ID
	m.rita.ok("star", "id", a, "albumId", all["Purr"].AlbumID, "artistId", all["Purr"].ArtistID)
	m.rita.ok("setRating", "id", a, "rating", "4")
	m.rita.ok("scrobble", "id", a)
	m.rita.ok("scrobble", "id", a, "time", "1000000000000")
	m.rita.ok("scrobble", "id", b, "submission", "false")
	s := m.rita.ok("getSong", "id", a).Song
	if s.Starred == "" || s.UserRating != 4 || s.PlayCount != 2 {
		t.Fatalf("%+v", s)
	}
	if s := m.bia.ok("getSong", "id", a).Song; s.Starred != "" || s.UserRating != 0 || s.PlayCount != 0 {
		t.Fatalf("another's marks: %+v", s)
	}
	st := m.rita.ok("getStarred2").Starred2
	if songTitles(st.Song) != "Onda" || songTitles(st.Album) != "Milk" || len(st.Artist) != 1 {
		t.Fatalf("%+v", st)
	}
	if n := m.rita.ok("getNowPlaying").NowPlaying.Entry; songTitles(n) != "Sal" {
		t.Fatalf("%+v", n)
	}
	if n := m.bia.ok("getNowPlaying").NowPlaying.Entry; len(n) != 0 {
		t.Fatalf("%+v", n)
	}
	if l := m.rita.ok("getAlbumList2", "type", "frequent").AlbumList2.Album; len(l) != 1 || l[0].PlayCount != 2 {
		t.Fatalf("%+v", l)
	}
	m.rita.ok("unstar", "id", a)
	if st := m.rita.ok("getStarred2").Starred2; len(st.Song) != 0 {
		t.Fatalf("%+v", st)
	}

	pl := m.rita.ok("createPlaylist", "name", "Run", "songId", a, "songId", b, "songId", a).Playlist
	m.rita.ok("updatePlaylist", "playlistId", pl.ID, "songIndexToRemove", "0", "songIdToAdd", c, "comment", "x")
	if p := m.rita.ok("getPlaylist", "id", pl.ID).Playlist; songTitles(p.Entry) != "Sal|Onda|Purr" || p.SongCount != 3 {
		t.Fatalf("%+v", p)
	}
	m.rita.ok("createPlaylist", "playlistId", pl.ID, "songId", c)
	if p := m.rita.ok("getPlaylists").Playlists.Playlist; len(p) != 1 || p[0].SongCount != 1 || p[0].Name != "Run" {
		t.Fatalf("%+v", p)
	}
	m.rita.ok("deletePlaylist", "id", pl.ID)
	m.rita.refused(70, "getPlaylist", "id", pl.ID)

	m.rita.ok("savePlayQueue", "id", a, "id", b, "id", c, "current", b, "position", "4200")
	if q := m.rita.ok("getPlayQueue").PlayQueue; songTitles(q.Entry) != "Onda|Sal|Purr" || q.Current != b || q.Position != 4200 {
		t.Fatalf("%+v", q)
	}
	m.rita.ok("createBookmark", "id", c, "position", "9000")
	if x := m.rita.ok("getBookmarks").Bookmarks.Bookmark; len(x) != 1 || x[0].Position != 9000 || x[0].Entry.Title != "Purr" {
		t.Fatalf("%+v", x)
	}
	m.rita.ok("deleteBookmark", "id", c)
	if x := m.rita.ok("getBookmarks").Bookmarks.Bookmark; len(x) != 0 {
		t.Fatalf("%+v", x)
	}
}

func TestMusicStream(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	id := all["Onda"].ID
	want, _ := os.ReadFile(filepath.Join(m.music, "Bia", "Mar", "01 Onda.mp3"))
	if code, h, b := m.rita.get("stream", "id", id); code != 200 || !bytes.Equal(b, want) || h.Get("Content-Type") != "audio/mpeg" || h.Get("Accept-Ranges") != "bytes" {
		t.Fatal(code, h, len(b))
	}
	if code, _, b := m.rita.get("stream", "id", id, "format", "raw", "maxBitRate", "64"); code != 200 || !bytes.Equal(b, want) {
		t.Fatal(code, len(b))
	}
	if code, _, b := m.rita.get("stream", "id", id, "maxBitRate", "128"); code != 200 || !bytes.Equal(b, want) {
		t.Fatal(code, len(b)) // it is that small already
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	code, _, b := m.rita.get("getCoverArt", "id", all["Onda"].CoverArt, "size", "300")
	if code != 200 || !bytes.HasPrefix(b, []byte("\xff\xd8")) {
		t.Fatalf("%d %.200s", code, b)
	}
	// This is the picture beside the song: another one.
	if code, _, x := m.rita.get("getCoverArt", "id", all["Purr"].CoverArt, "size", "300"); code != 200 || !bytes.HasPrefix(x, []byte("\xff\xd8")) || bytes.Equal(x, b) {
		t.Fatalf("%d %.200s", code, x)
	}
	m.rita.refused(70, "getCoverArt", "id", all["Chegada"].ID)

	real := filepath.Join(m.music, "Real", "tone.flac")
	os.MkdirAll(filepath.Dir(real), 0o755)
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=20", "-metadata", "title=Tone", "-metadata", "artist=Lab", real).CombinedOutput(); err != nil {
		t.Skip("this ffmpeg makes no FLAC: ", string(out))
	}
	m.s.Index.RefreshDir(context.Background(), "media", "Music")
	soon(t, "Tone", func() bool { return m.rita.all()["Tone"].ID != "" })
	tone := m.rita.all()["Tone"].ID
	code, h, small := m.rita.get("stream", "id", tone, "format", "mp3", "maxBitRate", "64")
	if code != 200 || h.Get("Content-Type") != "audio/mpeg" || len(small) < 120_000 || len(small) > 200_000 {
		t.Fatal(code, h, len(small))
	}
	if _, _, half := m.rita.get("stream", "id", tone, "format", "mp3", "maxBitRate", "64", "timeOffset", "10"); len(half) < 60_000 || len(half) > 100_000 {
		t.Fatal(len(half))
	}
	// Also when the song is small enough as it is: an app that asks to start
	// further on expects just that.
	if code, h, half := m.rita.get("stream", "id", tone, "maxBitRate", "320", "timeOffset", "10"); code != 200 || h.Get("Content-Type") != "audio/mpeg" || len(half) < 300_000 || len(half) > 500_000 {
		t.Fatal(code, h, len(half))
	}
	if code, h, b := m.rita.get("stream", "id", tone, "format", "opus"); code != 200 || h.Get("Content-Type") != "audio/ogg" || !bytes.HasPrefix(b, []byte("OggS")) {
		t.Fatal(code, h, len(b))
	}
}

// Other programs look after the same files: a tagger, a downloader, someone
// with a file manager. What people did with a song stays with it.
func TestMusicOthersWrite(t *testing.T) {
	m := newMusic(t, true)
	p := filepath.Join(m.music, "The Cats", "Milk", "03 - Purr.mp3")
	id := m.rita.all()["Purr"].ID
	m.rita.ok("star", "id", id)
	pl := m.rita.ok("createPlaylist", "name", "Keep", "songId", id).Playlist.ID
	same := func(what, title string) tSong {
		t.Helper()
		var s tSong
		soon(t, what, func() bool { s = m.rita.all()[title]; return s.ID == id })
		if s.Starred == "" || songTitles(m.rita.ok("getPlaylist", "id", pl).Playlist.Entry) != title {
			t.Fatalf("%s: lost its star or its playlist: %+v", what, s)
		}
		return s
	}

	// New tags written into the file, with its size and date as they were:
	// so do taggers that keep the date.
	st, _ := os.Stat(p)
	songFile(t, filepath.Join(m.disks, "new.mp3"), 60, map[string]string{"TIT2": "Purr", "TPE1": "The Cats", "TALB": "Milk", "TBPM": "174", "TXXX": "REPLAYGAIN_TRACK_GAIN\x00-7.25 dB"})
	b, _ := os.ReadFile(filepath.Join(m.disks, "new.mp3"))
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt(b, 0)
	f.Close()
	os.Chtimes(p, st.ModTime(), st.ModTime())
	if now, _ := os.Stat(p); now.Size() != st.Size() || !now.ModTime().Equal(st.ModTime()) {
		t.Fatal("the test isn't testing")
	}
	soon(t, "its new BPM", func() bool { return m.rita.all()["Purr"].BPM == 174 })
	if s := same("new tags", "Purr"); s.ReplayGain.TrackGain != -7.25 {
		t.Fatalf("%+v", s)
	}

	// Moved to another folder, as an organizer does.
	to := filepath.Join(m.raw, "Cats", "Purr.mp3")
	os.MkdirAll(filepath.Dir(to), 0o755)
	if err := os.Rename(p, to); err != nil {
		t.Fatal(err)
	}
	soon(t, "moved", func() bool { return m.rita.all()["Purr"].Path == "Cats/Purr.mp3" })
	same("moved", "Purr")
	if n := len(m.rita.all()); n != 4 {
		t.Fatal(n)
	}

	// Moved with new tags before anyone looked.
	to2 := filepath.Join(m.music, "Cats", "1.mp3")
	os.MkdirAll(filepath.Dir(to2), 0o755)
	songFile(t, filepath.Join(m.disks, "new.mp3"), 61, map[string]string{"TIT2": "Purr", "TPE1": "THE CATS", "TALB": "Milk", "TYER": "1998"})
	os.Rename(filepath.Join(m.disks, "new.mp3"), to2) // a better copy
	os.Remove(to)
	soon(t, "replaced", func() bool { return m.rita.all()["Purr"].Path == "Cats/1.mp3" })
	same("replaced", "Purr")

	// Renamed through Browsy.
	m.admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "Music", "from": "Cats", "to": "Gatos"}, 200)
	soon(t, "renamed", func() bool { return m.rita.all()["Purr"].Path == "Gatos/1.mp3" })
	same("renamed", "Purr")

	// Half a file: it keeps what was known, until it is whole again.
	whole, _ := os.ReadFile(filepath.Join(m.music, "Gatos", "1.mp3"))
	os.WriteFile(filepath.Join(m.music, "Gatos", "1.mp3"), []byte("junk junk junk"), 0o644)
	time.Sleep(2500 * time.Millisecond)
	same("damaged", "Purr")
	os.WriteFile(filepath.Join(m.music, "Gatos", "1.mp3"), whole, 0o644)

	// Gone, and back later.
	os.Rename(filepath.Join(m.music, "Gatos", "1.mp3"), filepath.Join(m.disks, "away.mp3"))
	if n := len(m.rita.all()); n != 4 {
		t.Fatalf("%d songs: %+v", n, m.rita.all())
	}
	soon(t, "gone", func() bool { return m.rita.all()["Purr"].ID == "" })
	if e := m.rita.ok("getPlaylist", "id", pl).Playlist; e.SongCount != 0 {
		t.Fatalf("%+v", e)
	}
	os.Rename(filepath.Join(m.disks, "away.mp3"), filepath.Join(m.music, "back.mp3"))
	same("back", "Purr")
}

// On a disk that can't tell, a downloader or tagger asks for a scan.
func TestMusicScanAsked(t *testing.T) {
	m := newMusic(t, false)
	p := filepath.Join(m.raw, "Nova - Chegada.mp3")
	st, _ := os.Stat(p)
	songFile(t, p, 90, map[string]string{"TIT2": "Chegada", "TPE1": "Nova", "TBPM": "90"})
	os.Chtimes(p, st.ModTime(), st.ModTime())
	time.Sleep(200 * time.Millisecond)
	if m.rita.all()["Chegada"].BPM != 0 {
		t.Fatal("seen without a watch?")
	}
	if !m.rita.ok("startScan").ScanStatus.Scanning {
		t.Fatal("not scanning")
	}
	soon(t, "its BPM", func() bool { return m.rita.all()["Chegada"].BPM == 90 })
	// Reading everything again changes nothing.
	before := m.rita.all()
	m.rita.ok("startScan", "fullScan", "true")
	soon(t, "at rest", func() bool { return !m.rita.ok("getScanStatus").ScanStatus.Scanning })
	after := m.rita.all()
	for k, s := range before {
		if after[k].ID != s.ID || after[k].CoverArt != s.CoverArt {
			t.Fatalf("%+v\n%+v", s, after[k])
		}
	}
}
