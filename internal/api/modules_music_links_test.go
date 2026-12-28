package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image/color"
	"io"
	"mime"
	"net/http"
	"strings"
	"testing"
	"time"
)

type tLinked struct {
	Kind, Name, By string
	Songs          []tSong
}

// fetch asks as a stranger, or as c.
func (m *musicEnv) fetch(c *client, path string) (int, http.Header, []byte) {
	m.t.Helper()
	r, err := c.c.Get(m.ts.URL + path)
	if err != nil {
		m.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, r.Header, b
}

func (m *musicEnv) link(c *client, item string, more map[string]any) share {
	m.t.Helper()
	body := map[string]any{"module": "music", "path": item, "expiresDays": 30}
	for k, v := range more {
		body[k] = v
	}
	var sh share
	if err := json.Unmarshal(c.ok("POST", "/api/shares", body, 201), &sh); err != nil {
		m.t.Fatal(err)
	}
	return sh
}

func (m *musicEnv) linked(c *client, token string) (out tLinked) {
	m.t.Helper()
	code, _, b := m.fetch(c, "/api/s/"+token+"/m/")
	if err := json.Unmarshal(b, &out); code != 200 || err != nil {
		m.t.Fatalf("%d %s", code, b)
	}
	return out
}

func TestMusicLinks(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	onda, sal, purr, nova := all["Onda"], all["Sal"], all["Purr"], all["Chegada"]
	who := m.client()

	album := m.link(m.admin, onda.AlbumID, nil)
	if !strings.EqualFold(album.Name, "Mar – Bia Sol") && !strings.EqualFold(album.Name, "Mar – Bía Sol") {
		t.Fatalf("%+v", album)
	}
	got := m.linked(who, album.Token)
	if got.Kind != "album" || songTitles(got.Songs) != "Onda|Sal" {
		t.Fatalf("%+v", got)
	}
	// It says no more than what is shown.
	if _, _, b := m.fetch(who, "/api/s/"+album.Token+"/m/"); bytes.Contains(b, []byte("Bia/")) || bytes.Contains(b, []byte("path")) || bytes.Contains(b, []byte("disk")) {
		t.Fatalf("%s", b)
	}
	at := "/api/s/" + album.Token
	code, h, b := m.fetch(who, at+"/m/song/"+onda.ID)
	if code != 200 || h.Get("Content-Type") != "audio/mpeg" || h.Get("Content-Disposition") != "" || len(b) == 0 {
		t.Fatal(code, h)
	}
	_, h, _ = m.fetch(who, at+"/m/song/"+onda.ID+"?download=1")
	if _, p, _ := mime.ParseMediaType(h.Get("Content-Disposition")); p["filename"] != "Bía Sol - Mar - Onda.mp3" {
		t.Fatal(h)
	}
	// A chosen cover, as one from the files needs programs that aren't everywhere.
	var pic struct{ ID string }
	json.Unmarshal(m.admin.ok("POST", "/api/m/music/covers?song="+sal.ID, []byte(jpegOf(t, color.RGBA{0, 200, 0, 255})), 200), &pic)
	m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"cover": pic.ID, "songs": []map[string]any{{"id": onda.ID}, {"id": sal.ID}}}, 200)
	if code, h, b := m.fetch(who, at+"/m/cover/"+sal.ID+"?size=256"); code != 200 || h.Get("Content-Type") != "image/jpeg" || colorOf(t, b).G < 150 {
		t.Fatal(code, h)
	}
	// Nothing but its own songs, whatever is asked, and none of the ways of
	// a link to files.
	for _, p := range []string{"/m/song/" + purr.ID, "/m/cover/" + purr.ID, "/m/song/x", "/m/cover/artist", "/m/rest/getArtists", "/raw", "/raw?path=media", "/list", "/list?path=/", "/zip", "/thumb", "/tags", "/chapters", "/photo", "/office"} {
		if code, _, b := m.fetch(who, at+p); code != 404 {
			t.Errorf("%s: %d %s", p, code, b)
		}
	}
	code, h, b = m.fetch(who, at+"/m/zip")
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if code != 200 || err != nil || len(z.File) != 2 || !strings.HasSuffix(z.File[0].Name, "/01 Onda.mp3") || !strings.HasSuffix(z.File[1].Name, "/02 Sal.mp3") {
		t.Fatal(code, h, err)
	}
	m.fetch(who, at)
	var list []share
	json.Unmarshal(m.admin.ok("GET", "/api/shares?module=music&path="+onda.AlbumID, nil, 200), &list)
	if len(list) != 1 || list[0].Downloads != 2 || list[0].Views != 1 || list[0].Module != "music" {
		t.Fatalf("%+v", list)
	}

	// The other kinds.
	if x := m.linked(who, m.link(m.admin, onda.ID, nil).Token); x.Kind != "song" || x.Name != "Onda" || len(x.Songs) != 1 {
		t.Fatalf("%+v", x)
	}
	if x := m.linked(who, m.link(m.admin, artistOn(t, m.rita, sal.ID, 1), nil).Token); x.Kind != "artist" || x.Name != "Rui Lua" || songTitles(x.Songs) != "Sal" {
		t.Fatalf("%+v", x)
	}
	pl := m.rita.ok("createPlaylist", "name", "Verão", "songId", purr.ID, "songId", nova.ID).Playlist
	listed := m.link(m.admin, pl.ID, nil)
	if x := m.linked(who, listed.Token); x.Name != "Verão" || songTitles(x.Songs) != "Purr|Chegada" {
		t.Fatalf("%+v", x)
	}
	// What changes in it shows, and it goes with it.
	m.rita.ok("updatePlaylist", "playlistId", pl.ID, "songIdToAdd", onda.ID)
	if x := m.linked(who, listed.Token); songTitles(x.Songs) != "Purr|Chegada|Onda" {
		t.Fatalf("%+v", x)
	}
	m.rita.ok("deletePlaylist", "id", pl.ID)
	who.ok("GET", "/api/s/"+listed.Token, nil, 404)
	who.ok("GET", "/api/s/"+listed.Token+"/m/", nil, 404)

	// A password, and an end.
	locked := m.link(m.admin, onda.AlbumID, map[string]any{"password": "a-link-password"})
	for _, p := range []string{"/m/", "/m/song/" + onda.ID, "/m/zip"} {
		who.ok("GET", "/api/s/"+locked.Token+p, nil, 401)
	}
	if b := who.ok("GET", "/api/s/"+locked.Token, nil, 200); bytes.Contains(bytes.ToLower(b), []byte("mar")) {
		t.Fatalf("%s", b)
	}
	who.ok("POST", "/api/s/"+locked.Token+"/unlock", map[string]string{"password": "a-link-password"}, 200)
	m.linked(who, locked.Token)
	m.s.DB.Exec(`UPDATE shares SET expires_at = ? WHERE id = ?`, time.Now().Unix()-5, locked.ID)
	who.ok("GET", "/api/s/"+locked.Token+"/m/", nil, 404)
	m.admin.ok("PATCH", "/api/shares/"+jsonID(album.ID), map[string]any{"revoked": true}, 200)
	who.ok("GET", at+"/m/", nil, 404)

	m.admin.ok("POST", "/api/shares", map[string]any{"module": "music", "path": "al-nothing"}, 404)
	m.admin.ok("POST", "/api/shares", map[string]any{"module": "books", "path": "1"}, 404)
	m.admin.ok("POST", "/api/shares", map[string]any{"module": "music", "path": onda.ID, "canEdit": true}, 400)
}

func jsonID(n int64) string { b, _ := json.Marshal(n); return string(b) }

// A link shows only what the one who made it may show.
func TestMusicLinksAccess(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	onda, nova := all["Onda"], all["Chegada"]
	who := m.client()

	// Of a playlist everyone sees, only the songs bia can open.
	pl := m.rita.ok("createPlaylist", "name", "Todos", "songId", onda.ID, "songId", nova.ID).Playlist
	m.rita.ok("updatePlaylist", "playlistId", pl.ID, "public", "true")
	mine := m.link(m.ana, pl.ID, nil)
	if x := m.linked(who, mine.Token); songTitles(x.Songs) != "Onda" {
		t.Fatalf("%+v", x)
	}
	who.ok("GET", "/api/s/"+mine.Token+"/m/song/"+nova.ID, nil, 404)
	m.ana.ok("POST", "/api/shares", map[string]any{"module": "music", "path": nova.ID}, 404)

	// Another person doesn't manage it.
	m.admin.ok("POST", "/api/admin/users", map[string]any{"username": "eva", "password": "eva-password-1"}, 200)
	eva := m.client()
	eva.ok("POST", "/api/auth/login", map[string]string{"username": "eva", "password": "eva-password-1"}, 200)
	eva.ok("DELETE", "/api/shares/"+jsonID(mine.ID), nil, 404)

	// What someone only shared with her isn't hers to publish.
	m.s.DB.Exec(`UPDATE grants SET shared_by = 1 WHERE user_id = 2`)
	m.s.permsChanged()
	m.ana.ok("POST", "/api/shares", map[string]any{"module": "music", "path": onda.ID}, 403)
	m.bia.refused(50, "createShare", "id", onda.ID)
	who.ok("GET", "/api/s/"+mine.Token+"/m/", nil, 404)
	who.ok("GET", "/api/s/"+mine.Token, nil, 404)
	m.s.DB.Exec(`UPDATE grants SET shared_by = NULL WHERE user_id = 2`)
	m.s.permsChanged()
	m.linked(who, mine.Token)

	// It ends with her access.
	m.s.DB.Exec(`DELETE FROM grants WHERE user_id = 2`)
	m.s.permsChanged()
	who.ok("GET", "/api/s/"+mine.Token+"/m/song/"+onda.ID, nil, 404)
}

type tShares struct {
	Shares struct {
		Share []struct {
			ID, URL, Description, Expires string
			Entry                         []tSong
		}
	}
}

func (a musicApp) shares(method string, kv ...string) (out tShares) {
	a.e.t.Helper()
	a.ok(method, kv...)
	_, _, b := a.get("getShares")
	var x struct {
		R tShares `json:"subsonic-response"`
	}
	if err := json.Unmarshal(b, &x); err != nil {
		a.e.t.Fatal(err)
	}
	return x.R
}

// Music apps make links too.
func TestMusicLinksApps(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	onda, purr := all["Onda"], all["Purr"]
	who := m.client()
	l := m.rita.shares("createShare", "id", purr.ID, "id", onda.ID, "description", "Duas").Shares.Share
	if len(l) != 1 || l[0].Description != "Duas" || songTitles(l[0].Entry) != "Purr|Onda" {
		t.Fatalf("%+v", l)
	}
	if end, err := time.Parse(time.RFC3339, l[0].Expires); err != nil || end.Before(time.Now().Add(29*24*time.Hour)) || end.After(time.Now().Add(31*24*time.Hour)) {
		t.Fatal(l[0].Expires)
	}
	_, token, _ := strings.Cut(l[0].URL, "/s/")
	if x := m.linked(who, token); x.Kind != "songs" || songTitles(x.Songs) != "Purr|Onda" {
		t.Fatalf("%+v", x)
	}
	if l := m.rita.shares("updateShare", "id", l[0].ID, "expires", "0", "description", "Outras").Shares.Share; l[0].Expires != "" || l[0].Description != "Outras" {
		t.Fatalf("%+v", l)
	}
	if l := m.bia.shares("ping").Shares.Share; len(l) != 0 {
		t.Fatalf("%+v", l)
	}
	m.bia.refused(70, "deleteShare", "id", l[0].ID)
	m.bia.refused(70, "updateShare", "id", l[0].ID, "expires", "0")
	m.rita.refused(0, "createShare", "id", onda.ID, "expires", "1000")
	if l := m.rita.shares("deleteShare", "id", l[0].ID).Shares.Share; len(l) != 0 {
		t.Fatalf("%+v", l)
	}
	who.ok("GET", "/api/s/"+token, nil, 404)

	// An album whose name is put right keeps its links.
	album := m.link(m.admin, purr.AlbumID, nil)
	m.admin.ok("PUT", "/api/m/music/edit", map[string]any{"songs": []map[string]any{{"id": purr.ID, "set": map[string]any{"album": "Cream"}}}}, 200)
	if x := m.linked(who, album.Token); x.Name != "Cream" {
		t.Fatalf("%+v", x)
	}
}
