package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/modules/music"
)

type tEdit struct {
	ID         string
	Now, Fixed map[string]string
	Cover      string
	OwnCover   bool
	Words      bool
	Locked     bool
}

func (c *client) editLook(body map[string]any) []tEdit {
	c.e.t.Helper()
	var out []tEdit
	if err := json.Unmarshal(c.ok("POST", "/api/m/music/edit/look", body, 200), &out); err != nil {
		c.e.t.Fatal(err)
	}
	return out
}

func set(id string, kv ...any) map[string]any {
	f := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		f[kv[i].(string)] = kv[i+1]
	}
	return map[string]any{"id": id, "set": f}
}

func fixes(songs ...map[string]any) map[string]any { return map[string]any{"songs": songs} }

func TestMusicEdit(t *testing.T) {
	m := newMusic(t, true)
	all := m.rita.all()
	onda, sal, purr, nova := all["Onda"], all["Sal"], all["Purr"], all["Chegada"]
	const edit = "/api/m/music/edit"
	file := filepath.Join(m.music, "Bia", "Mar", "01 Onda.mp3")
	before, _ := os.ReadFile(file)

	// The album and artist have a heart; both get other names.
	m.rita.ok("star", "albumId", onda.AlbumID)
	m.rita.ok("star", "artistId", onda.ArtistID)
	var done struct {
		Songs  int
		Albums []string
	}
	json.Unmarshal(m.admin.ok("PUT", edit, fixes(
		set(onda.ID, "album", "  Mar   Alto ", "artist", "Bia do Sol;Zé", "albumArtist", "Bia do Sol", "year", "1998", "track", "7", "bpm", "99,5", "genre", "Fado;Pop", "kind", "EP"),
		set(sal.ID, "album", "Mar Alto", "albumArtist", "Bia do Sol", "artist", "Bia do Sol; Rui Lua")), 200), &done)
	if done.Songs != 2 || len(done.Albums) != 1 || done.Albums[0] == onda.AlbumID {
		t.Fatalf("%+v", done)
	}
	now := m.rita.all()["Onda"]
	if now.ID != onda.ID || now.Album != "Mar Alto" || now.Artist != "Bia do Sol, Zé" || now.Track != 7 || now.BPM != 100 || now.AlbumID != done.Albums[0] {
		t.Fatalf("%+v", now)
	}
	st := m.rita.ok("getStarred2").Starred2
	if len(st.Album) != 1 || st.Album[0].ID != done.Albums[0] || len(st.Artist) != 1 || st.Artist[0].Name != "Bia do Sol" {
		t.Fatalf("hearts didn't follow: %+v", st)
	}
	if got := songNames(t, m.admin, "albums?genre=fado&from=1990&to=1999"); got != "Mar Alto" {
		t.Fatal(got)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Fatal("the file changed")
	}
	e := m.admin.editLook(map[string]any{"album": done.Albums[0]})
	if len(e) != 2 || e[1].ID != onda.ID || e[1].Now["artist"] != "Bia do Sol; Zé" || e[1].Fixed["album"] != "Mar" || e[1].Fixed["year"] != "2001" || e[1].Now["bpm"] != "99.5" || e[1].Now["kind"] != "ep" || e[1].Locked {
		t.Fatalf("%+v", e)
	}
	// Back to what the file says, one by one, or by writing the same.
	m.admin.ok("PUT", edit, fixes(set(onda.ID, "year", nil, "genre", "Pop")), 200)
	if e := m.admin.editLook(map[string]any{"songs": []string{onda.ID}}); e[0].Now["year"] != "2001" || len(e[0].Fixed) != 6 {
		t.Fatalf("%+v", e)
	}
	// A new reading of everything keeps it.
	m.rita.ok("startScan")
	soon(t, "at rest", func() bool { return !m.rita.ok("getScanStatus").ScanStatus.Scanning })
	if x := m.rita.all()["Onda"]; x.Album != "Mar Alto" {
		t.Fatalf("%+v", x)
	}
	// A tagger writes another album: the file is right. The rest stays.
	songFile(t, file, 100, map[string]string{"TIT2": "Onda", "TPE1": "Bía Sol", "TALB": "Maré", "TRCK": "1/2", "TCON": "Pop", "TYER": "2001"})
	soon(t, "the tagger's album", func() bool { x := m.rita.all()["Onda"]; return x.Album == "Maré" && x.Track == 7 })
	if e := m.admin.editLook(map[string]any{"songs": []string{onda.ID}}); e[0].Fixed["album"] != "" || len(e[0].Fixed) != 5 {
		t.Fatalf("%+v", e)
	}
	// Moved, it is still right.
	moved := filepath.Join(m.music, "Bia", "nova.mp3")
	if err := os.Rename(file, moved); err != nil {
		t.Fatal(err)
	}
	soon(t, "it moved", func() bool {
		x := m.rita.all()["Onda"]
		return x.ID == onda.ID && x.Path == "Bia/nova.mp3" && x.Track == 7
	})

	// Who may, and what.
	m.ana.ok("PUT", edit, fixes(set(purr.ID, "title", "x")), 403)
	m.ana.ok("PUT", edit, fixes(set(nova.ID, "title", "x")), 404)
	m.ana.ok("POST", "/api/m/music/edit/look", map[string]any{"songs": []string{nova.ID}}, 404)
	if e := m.ana.editLook(map[string]any{"songs": []string{purr.ID}}); !e[0].Locked {
		t.Fatal("bia only reads")
	}
	for _, bad := range []map[string]any{set(purr.ID, "title", " "), set(purr.ID, "year", "99"), set(purr.ID, "year", "abcd"), set(purr.ID, "track", "-1"), set(purr.ID, "path", "x"), set(purr.ID, "bpm", "NaN")} {
		m.admin.ok("PUT", edit, fixes(bad), 400)
	}
	m.admin.ok("PUT", edit, fixes(), 404)
	if x := m.rita.all()["Purr"]; x.Track != 0 || x.Album != "Milk" {
		t.Fatalf("%+v", x)
	}
}

func TestMusicOwnCover(t *testing.T) {
	m := newMusic(t, true)
	all := m.rita.all()
	purr, onda, sal := all["Purr"], all["Onda"], all["Sal"]
	green := []byte(jpegOf(t, color.RGBA{0, 200, 0, 255}))
	var pic struct{ ID string }
	json.Unmarshal(m.admin.ok("POST", "/api/m/music/covers?song="+purr.ID, green, 200), &pic)
	m.admin.ok("POST", "/api/m/music/covers?song="+purr.ID, []byte("no picture"), 400)
	m.ana.ok("POST", "/api/m/music/covers?song="+purr.ID, green, 403)
	put := func(cover string, want int, ids ...string) {
		t.Helper()
		b := map[string]any{"cover": cover, "songs": []any{}}
		for _, id := range ids {
			b["songs"] = append(b["songs"].([]any), map[string]any{"id": id})
		}
		m.admin.ok("PUT", "/api/m/music/edit", b, want)
	}
	isGreen := func(id string) bool {
		t.Helper()
		code, h, b := m.rita.get("getCoverArt", "id", id, "size", "200")
		if code != 200 || h.Get("Content-Type") != "image/jpeg" && h.Get("Content-Type") != "image/webp" {
			t.Fatal(code, h)
		}
		c := colorOf(t, b)
		return c.G > 150 && c.R < 100
	}
	put(pic.ID, 200, purr.ID, onda.ID, sal.ID)
	now := m.rita.all()
	if now["Purr"].CoverArt == purr.CoverArt || !isGreen(now["Purr"].CoverArt) || !isGreen(now["Onda"].CoverArt) || now["Onda"].CoverArt != now["Sal"].CoverArt {
		t.Fatalf("%+v", now)
	}
	// What is beside the song changes, and lyrics come: the chosen one stays.
	writeAt(t, filepath.Join(m.music, "The Cats", "Milk", "folder.jpg"), []byte(jpegOf(t, color.RGBA{200, 0, 200, 255})))
	m.rita.ok("startScan")
	soon(t, "at rest", func() bool { return !m.rita.ok("getScanStatus").ScanStatus.Scanning })
	if x := m.rita.all()["Purr"]; !isGreen(x.CoverArt) {
		t.Fatalf("%+v", x)
	}
	put("file", 200, purr.ID)
	back := m.rita.all()["Purr"]
	if e := m.admin.editLook(map[string]any{"songs": []string{purr.ID}}); back.CoverArt == "" || back.CoverArt == now["Purr"].CoverArt || e[0].OwnCover {
		t.Fatalf("%+v %+v", back, e)
	}
	// The files' own pictures are made smaller by ffmpeg, which may not be here.
	if _, err := exec.LookPath("ffmpeg"); err == nil && isGreen(back.CoverArt) {
		t.Fatalf("%+v", back)
	}
	put("own:"+strings.Repeat("0", 40), 400, purr.ID)
	put("own:../x", 502, purr.ID)
}

func TestMusicLyricsBeside(t *testing.T) {
	m := newMusic(t, true)
	all := m.rita.all()
	onda, purr := all["Onda"], all["Purr"]
	at := func(id string) string { return "/api/m/music/songs/" + id + "/lyrics" }
	m.admin.ok("PUT", at(onda.ID), map[string]string{"text": "[00:01.00] Olá\r\n[00:02.00] Mar"}, 200)
	b, err := os.ReadFile(filepath.Join(m.music, "Bia", "Mar", "01 Onda.lrc"))
	if err != nil || string(b) != "[00:01.00] Olá\n[00:02.00] Mar\n" {
		t.Fatal(string(b), err)
	}
	if e := m.admin.editLook(map[string]any{"songs": []string{onda.ID}}); !e[0].Words {
		t.Fatalf("%+v", e)
	}
	// One that is there is replaced, and kept as a version.
	m.admin.ok("PUT", at(purr.ID), map[string]string{"text": "Miau"}, 200)
	var v struct {
		Text, File string
		Beside     bool
	}
	json.Unmarshal(m.ana.ok("GET", at(purr.ID), nil, 200), &v)
	if v.Text != "Miau" || v.File != "03 - Purr.lrc" || !v.Beside {
		t.Fatalf("%+v", v)
	}
	var kept int
	m.s.DB.QueryRow(`SELECT count(*) FROM versions WHERE path LIKE '%Purr.lrc'`).Scan(&kept)
	if kept != 1 {
		t.Fatal("the old words weren't kept")
	}
	m.ana.ok("PUT", at(onda.ID), map[string]string{"text": "x"}, 403)
	m.admin.ok("PUT", at(onda.ID), map[string]string{"text": "  "}, 400)
}

func TestMusicHealth(t *testing.T) {
	m := newMusic(t, true)
	songFile(t, filepath.Join(m.music, "a", "1.mp3"), 50, map[string]string{"TIT2": "Um", "TPE1": "Cats", "TALB": "Junto", "TCON": "Rock"})
	songFile(t, filepath.Join(m.music, "a", "2.mp3"), 50, map[string]string{"TIT2": "Dois", "TPE1": "Rui e Ana", "TALB": "Junto", "TCON": "rock"})
	songFile(t, filepath.Join(m.music, "a", "3.mp3"), 50, map[string]string{"TIT2": "Três", "TPE1": "Rui & Ana", "TALB": "Junto", "TCON": "Rock", "TYER": "2000"})
	soon(t, "7 songs", func() bool { return len(m.rita.all()) == 7 })
	type health struct {
		Songs int
		Lacks map[string]int
		Ways  []struct {
			Kind, Names string
			Ways        []struct {
				Name  string
				Songs int
			}
		}
	}
	look := func(c *client) (h health) {
		t.Helper()
		if err := json.Unmarshal(c.ok("GET", "/api/m/music/health", nil, 200), &h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := look(m.admin)
	if h.Songs != 7 || fmt.Sprint(h.Lacks) != "map[cover:4 genre:1 lyrics:6 names:1 whole:3 year:3]" {
		t.Fatalf("%+v", h)
	}
	names := []string{}
	for _, w := range h.Ways {
		names = append(names, w.Kind+":"+w.Ways[0].Name+"="+w.Ways[1].Name)
	}
	if got := strings.Join(names, " "); got != "artist:Bia Sol=Bía Sol artist:Cats=The Cats artist:Rui & Ana=Rui e Ana genre:Rock=rock" {
		t.Fatal(got)
	}
	if h := look(m.ana); h.Songs != 6 || h.Lacks["names"] != 0 {
		t.Fatalf("%+v", h)
	}
	if got := songNames(t, m.admin, "albums?lacks=whole&sort=alphabeticalByArtist"); got != "Junto|Junto|Junto" {
		t.Fatal(got)
	}
	if got := songNames(t, m.admin, "songs?lacks=year"); got != "Chegada|Dois|Um" {
		t.Fatal(got)
	}
	one := map[string]any{"kind": "artist", "from": []string{"Rui e Ana"}, "to": "Rui & Ana"}
	m.ana.ok("PUT", "/api/m/music/names", one, 403)
	m.admin.ok("PUT", "/api/m/music/names", one, 200)
	m.admin.ok("PUT", "/api/m/music/names", map[string]any{"kind": "genre", "names": "rock", "from": []string{"rock"}, "to": "Rock"}, 200)
	m.admin.worked("names")
	m.ana.ok("POST", "/api/m/music/names/apart", map[string]string{"kind": "artist", "names": "cats"}, 403)
	m.admin.ok("POST", "/api/m/music/names/apart", map[string]string{"kind": "artist", "names": "cats"}, 200)
	if h := look(m.admin); len(h.Ways) != 1 || h.Ways[0].Ways[0].Name != "Bia Sol" {
		t.Fatalf("%+v", h)
	}
	if x := m.rita.all()["Dois"]; x.Artist != "Rui & Ana" {
		t.Fatalf("%+v", x)
	}
	m.admin.ok("PUT", "/api/m/music/names", map[string]any{"kind": "x", "from": []string{"rock"}, "to": "Rock"}, 400)
}

func TestMusicLookup(t *testing.T) {
	const rel, grp = "e59f9aa5-f70d-4ef0-894f-f86f23413391", "9f80bb6d-cf19-3015-8dfb-9fd7432b1c76"
	img := strings.Repeat("ab", 16)
	var busy, away atomic.Int32
	busy.Store(2)
	asked := make(chan string, 200)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, _ := url.QueryUnescape(r.URL.RawQuery)
		asked <- r.URL.Path + "?" + q
		say := func(s string) { fmt.Fprint(w, s) }
		release := `{"id":"` + rel + `","title":"Mar","date":"2003-02","country":"PT","artist-credit":[{"name":"Bia Sol"},{"name":"Rui"}],"release-group":{"id":"` + grp + `","first-release-date":"2001-01-02","primary-type":"Album","secondary-types":["Live"],"genres":[{"name":"rock","count":1},{"name":"new wave","count":4}]},"label-info":[{"label":{"name":"Casa"}}],"media":[{"position":1,"format":"CD","track-count":2,"tracks":[{"position":1,"id":"` + grp + `","recording":{"id":"` + rel + `"},"title":"Onda","length":100500,"artist-credit":[{"name":"Bia Sol","artist":{"id":"` + grp + `"}}]},{"position":2,"title":"Sal","length":120000}]}]}`
		switch p := r.URL.Path; {
		case strings.HasPrefix(p, "/ws/2/") && busy.Add(-1) >= 0:
			w.WriteHeader(503)
		case p == "/ws/2/release":
			if !strings.Contains(q, `release:"`) {
				say(`{"releases":[` + release + `]}`)
				return
			}
			say(`{"releases":[]}`)
		case p == "/ws/2/release/"+rel:
			say(release)
		case p == "/ws/2/recording":
			say(`{"recordings":[{"id":"` + rel + `","title":"Onda","length":100500,"first-release-date":"2001","artist-credit":[{"name":"Bia Sol"}],"releases":[{"id":"` + grp + `","title":"Hits","date":"1999","release-group":{"id":"` + grp + `","primary-type":"Album","secondary-types":["Compilation"]}},{"id":"` + rel + `","title":"Mar","date":"2003","release-group":{"id":"` + grp + `","primary-type":"Album"},"media":[{"position":2,"track":[{"number":"4","title":"Onda"}]}]}]},{"title":"Onda","length":null}]}`)
		case p == "/search/album" || p == "/search/track":
			if away.Load() > 0 {
				say(`{"error":{"type":"Exception","message":"Quota","code":4}}`)
				return
			}
			if p == "/search/album" {
				say(`{"data":[{"id":7,"title":"Outro","nb_tracks":9,"record_type":"compile","md5_image":"` + img + `","artist":{"name":"X"}},{"id":8,"title":"mar","nb_tracks":2,"record_type":"album","md5_image":"","artist":{"name":"Bia Sol"}}]}`)
				return
			}
			say(`{"data":[{"id":5,"title":"Onda","duration":101,"artist":{"name":"Bia Sol"},"album":{"id":8,"title":"Mar","md5_image":"` + img + `"}}]}`)
		case p == "/album/8":
			say(`{"id":8,"title":"Mar","release_date":"2001-05-05","nb_tracks":2,"record_type":"album","artist":{"name":"Bia Sol"},"genres":{"data":[{"name":"Fado"}]}}`)
		case p == "/album/8/tracks":
			say(`{"data":[{"id":5,"title":"Onda","duration":101,"track_position":1,"disk_number":1,"artist":{"name":"Bia Sol"}}]}`)
		case p == "/track/5":
			say(`{"id":5,"title":"Onda","duration":101,"track_position":1,"disk_number":1,"release_date":"2001-05-05","contributors":[{"name":"Bia Sol"},{"name":"Zé"}],"album":{"id":8}}`)
		case p == "/release/"+rel+"/front-1200", p == "/release/"+rel+"/front-250":
			w.WriteHeader(404)
		case p == "/release-group/"+grp+"/front-1200":
			http.Redirect(w, r, srv.URL+"/file.jpg", 307)
		case p == "/release-group/"+grp+"/front-250":
			http.Redirect(w, r, "http://127.0.0.1:1/private", 307)
		case p == "/file.jpg", p == "/images/cover/"+img+"/250x250-000000-80-0-0.jpg":
			w.Write([]byte(jpegOf(t, color.RGBA{0, 200, 0, 255})))
		case p == "/api/search":
			say(`[{"trackName":"Onda","artistName":"Bia Sol","albumName":"Ao vivo","duration":240,"plainLyrics":"a","syncedLyrics":"[00:01.00] a"},{"trackName":"Onda","artistName":"Bia Sol","albumName":"Mar","duration":100,"plainLyrics":"b","syncedLyrics":"[00:01.00] b"},{"trackName":"Onda","artistName":"Bia Sol","duration":100,"instrumental":true}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	old := music.LookupAt(music.LookAt{Brainz: srv.URL, Covers: srv.URL, Deezer: srv.URL, DeezerImages: srv.URL, Lyrics: srv.URL, Gap: time.Millisecond})
	t.Cleanup(func() { music.LookupAt(old); srv.Close() })

	m := newMusic(t, false)
	all := m.rita.all()
	onda := all["Onda"]
	type offer struct {
		ID, Source, Title, Artist, Album, AlbumArtist, Year, Genre, Kind, Track, Disc, Cover, Edition string
		Songs                                                                                         int
		Tracks                                                                                        []struct {
			Disc, Track   int
			Title, Artist string
			Brainz        map[string]any
		}
		Brainz map[string]any
	}
	var r struct {
		Results []offer
		Failed  []struct {
			Source string
			Busy   bool
		}
	}
	albums := map[string]any{"song": onda.ID, "artist": "Bia Sol; Rui", "album": `Ma"r`, "songs": 2}
	json.Unmarshal(m.admin.ok("POST", "/api/m/music/lookup/albums", albums, 200), &r)
	if len(r.Results) != 3 || len(r.Failed) != 0 || r.Results[2].Album != "Outro" || r.Results[2].Kind != "album; compilation" {
		t.Fatalf("%+v", r)
	}
	mb, dz := r.Results[0], r.Results[1]
	if mb.Source == "Deezer" {
		mb, dz = dz, mb
	}
	if mb.ID != "mb:"+rel || mb.AlbumArtist != "Bia Sol; Rui" || mb.Year != "2001" || mb.Kind != "album; live" || mb.Genre != "New Wave; Rock" || mb.Songs != 2 || mb.Edition != "CD, PT, 2003-02, Casa" || mb.Cover != "mb:"+rel+"/"+grp || dz.Cover != "" {
		t.Fatalf("%+v\n%+v", mb, dz)
	}
	var o offer
	more := func(id string) offer {
		t.Helper()
		o = offer{}
		json.Unmarshal(m.admin.ok("GET", "/api/m/music/lookup/more?song="+onda.ID+"&id="+url.QueryEscape(id), nil, 200), &o)
		return o
	}
	if more(mb.ID); len(o.Tracks) != 2 || o.Tracks[1].Title != "Sal" || o.Tracks[1].Track != 2 || o.Tracks[1].Disc != 1 || fmt.Sprint(o.Tracks[0].Brainz) != "map[artist_mbids:["+grp+"] recording_mbid:"+rel+" release_group_mbid:"+grp+" release_mbid:"+rel+" track_mbid:"+grp+"]" {
		t.Fatalf("%+v", o)
	}
	if more("dz:8"); len(o.Tracks) != 1 || o.Genre != "Fado" || o.Year != "2001" {
		t.Fatalf("%+v", o)
	}
	json.Unmarshal(m.admin.ok("POST", "/api/m/music/lookup/songs", map[string]any{"song": onda.ID, "title": "Onda", "artist": "Bia Sol", "album": "Mar", "seconds": 100}, 200), &r)
	if len(r.Results) != 3 || r.Results[0].Album != "Mar" || r.Results[1].Album != "Mar" {
		t.Fatalf("%+v", r)
	}
	for _, x := range r.Results {
		if x.Source == "MusicBrainz" && x.Album != "" && (x.Track != "4" || x.Disc != "2" || x.Year != "2003" || brainzOf(x.Brainz) != rel+" "+rel) {
			t.Fatalf("%+v", x)
		}
	}
	if more("dt:5"); o.Artist != "Bia Sol; Zé" || o.Track != "1" || o.Genre != "Fado" || o.Album != "Mar" {
		t.Fatalf("%+v", o)
	}
	// Covers: that of another edition, from where they are kept; nowhere else.
	m.admin.ok("GET", "/api/m/music/lookup/cover?large=1&id="+url.QueryEscape(mb.Cover), nil, 200)
	m.admin.ok("GET", "/api/m/music/lookup/cover?id="+url.QueryEscape(mb.Cover), nil, 404)
	m.admin.ok("GET", "/api/m/music/lookup/cover?id=dz:"+img, nil, 200)
	for _, bad := range []string{"dz:../x", "mb:x/y", "http://127.0.0.1", ""} {
		m.admin.ok("GET", "/api/m/music/lookup/cover?id="+url.QueryEscape(bad), nil, 404)
	}
	m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"cover": mb.Cover, "songs": []any{map[string]any{"id": onda.ID}}}, 200)
	if e := m.admin.editLook(map[string]any{"songs": []string{onda.ID}}); !e[0].OwnCover {
		t.Fatalf("%+v", e)
	}
	// Lyrics: those as long as the song first, and none without words.
	var l struct {
		Results []struct {
			Album, Text string
			Timed       bool
		}
	}
	words := map[string]any{"song": onda.ID, "title": "Onda", "artist": "Bia Sol", "seconds": 100}
	json.Unmarshal(m.admin.ok("POST", "/api/m/music/lookup/lyrics", words, 200), &l)
	if len(l.Results) != 2 || l.Results[0].Album != "Mar" || !l.Results[0].Timed || l.Results[0].Text != "[00:01.00] b" {
		t.Fatalf("%+v", l)
	}
	// One that says no is said so; the other's still show.
	away.Store(1)
	json.Unmarshal(m.admin.ok("POST", "/api/m/music/lookup/albums", albums, 200), &r)
	if len(r.Failed) != 1 || r.Failed[0].Source != "Deezer" || !r.Failed[0].Busy || len(r.Results) != 1 {
		t.Fatalf("%+v", r)
	}
	// Turned off by an admin, they aren't asked. Nor for who can't edit.
	m.ana.ok("POST", "/api/m/music/lookup/albums", albums, 403)
	m.ana.ok("PUT", "/api/m/music/admin/places", map[string]any{"id": "deezer", "on": false}, 403)
	for _, p := range []string{"deezer", "musicbrainz", "lrclib"} {
		m.admin.ok("PUT", "/api/m/music/admin/places", map[string]any{"id": p, "on": false}, 200)
	}
	for len(asked) > 0 {
		<-asked
	}
	m.admin.ok("POST", "/api/m/music/lookup/albums", albums, 200)
	m.admin.ok("POST", "/api/m/music/lookup/lyrics", words, 403)
	if len(asked) != 0 {
		t.Fatal(<-asked)
	}
	var p struct{ Edits bool }
	json.Unmarshal(m.admin.ok("GET", "/api/m/music/lookup/places", nil, 200), &p)
	if !p.Edits {
		t.Fatal("rita can edit")
	}
	json.Unmarshal(m.ana.ok("GET", "/api/m/music/lookup/places", nil, 200), &p)
	if p.Edits {
		t.Fatal("bia can't")
	}
}

// colorOf is the colour in the middle of a JPEG.
func colorOf(t *testing.T, b []byte) color.RGBA {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r, g, bl, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/2).RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(bl >> 8), 255}
}
