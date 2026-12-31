package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const exportify = "\ufeffTrack URI,ISRC,Track Name,Album Name,Artist Name(s),Release Date,Duration (ms),Added At\n"

func zipFiles(files ...string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		w, _ := z.Create(files[i])
		w.Write([]byte(files[i+1]))
	}
	z.Close()
	return b.Bytes()
}

// sendFiles sends them as a page does: name, contents, name, contents…
func (m *musicEnv) sendFiles(c *client, want int, files ...string) (b bringing) {
	m.t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for i := 0; i < len(files); i += 2 {
		p, _ := w.CreateFormFile("file", files[i])
		p.Write([]byte(files[i+1]))
	}
	w.Close()
	code, out := c.do("POST", "/api/m/music/bring/spotify", body.Bytes(), "Content-Type", w.FormDataContentType())
	if code != want {
		m.t.Fatalf("%d %s", code, out)
	}
	json.Unmarshal(out, &b)
	return b
}

func TestMusicSpotify(t *testing.T) {
	m := newMusic(t, false)
	lists := func() string {
		var s string
		m.s.DB.QueryRow(`SELECT group_concat(x, '; ') FROM (SELECT p.name || ': ' || group_concat(s.title, ', ' ORDER BY i.pos) x FROM music_playlists p JOIN music_playlist_songs i ON i.playlist_id = p.id JOIN music_songs s ON s.id = i.song_id GROUP BY p.id ORDER BY p.name)`).Scan(&s)
		return s
	}
	for _, f := range [][]string{{"x.zip", "PK\x03\x04no"}, {"x.zip", string(zipFiles("a.txt", "x"))}, {"x.csv", "a,b\n1,2\n"}, {"x.json", `{"a":1}`}, {"x.mp3", "ID3"}, {}} {
		m.sendFiles(m.ana, 400, f...)
	}
	m.ana.ok("POST", "/api/m/music/bring/spotify", []byte("x"), 400)

	// As Exportify makes them. A song is known by its number, its length, or
	// its album; another recording of it isn't the same one.
	b := m.sendFiles(m.admin, 200, "spotify_playlists.zip", string(zipFiles(
		"Verão_2024.csv", exportify+
			"spotify:track:1,,Onda,Mar,Bia Sol,2001,100400,2024-01-02T03:04:05Z\n"+
			"spotify:track:2,,Sal - 2011 Remaster,Best of,Rui Lua;Bia Sol,2011,121000,\n"+
			"spotify:track:3,PTABC2400001,Purr (Live),Elsewhere,Os Gatos,2011,99000,\n"+
			"spotify:track:4,,Onda,Ao vivo,Bia Sol,2011,250000,\n"+
			"spotify:track:5,,\"Not, here\",X,Nobody,2011,250000,\n",
		"Verão_2024_.csv", exportify+"spotify:track:1,,Onda,Mar,Bia Sol,2001,100400,\n",
		"Liked_Songs.csv", exportify+"spotify:track:3,PTABC2400001,Purr,Milk,The Cats,1999,60000,2024-01-02T03:04:05Z\n",
		"Empty.csv", exportify,
		"saved_albums.csv", "Album URI,Album Name,Album Artist Name(s)\nx,y,z\n")))
	if p := b.Plan; b.Step != "ready" || p.Songs != 5 || p.Found != 3 || p.Starred != 1 || p.Missing != 2 || len(p.Playlists) != 2 || p.Playlists[0].Name != "Verão 2024" || p.Playlists[0].Found != 3 || p.Playlists[1].Name != "Verão 2024 2" {
		t.Fatalf("%+v", b)
	}
	if lists() != "" {
		t.Fatal("written before they said so")
	}
	m.admin.ok("POST", "/api/m/music/bring/save", nil, 200)
	if got := lists(); got != "Verão 2024: Onda, Sal, Purr; Verão 2024 2: Onda" {
		t.Fatal(got)
	}
	if s := m.rita.ok("getStarred2").Starred2; songTitles(s.Song) != "Purr" || s.Song[0].Starred != "2024-01-02T03:04:05Z" {
		t.Fatalf("%+v", s)
	}
	// Another time, with one more in it.
	b = m.sendFiles(m.admin, 200, "Verão_2024.csv", exportify+"spotify:track:1,,Onda,Mar,Bia Sol,2001,100400,\n")
	if len(b.Plan.Playlists) != 1 || b.Plan.Playlists[0].State != "update" {
		t.Fatalf("%+v", b)
	}

	// As Spotify gives them, without lengths; other files of theirs aren't
	// read. Someone who doesn't see a folder doesn't get its songs.
	track := func(title, artist, album string) string {
		return fmt.Sprintf(`{"track":{"trackName":%q,"artistName":%q,"albumName":%q,"trackUri":"spotify:track:%s"},"episode":null,"localTrack":null,"addedDate":"2024-01-01"}`, title, artist, album, title)
	}
	b = m.sendFiles(m.ana, 200, "my_spotify_data.zip", string(zipFiles(
		"Spotify Account Data/Playlist1.json", `{"playlists":[{"name":"Mix","lastModifiedDate":"2024-01-01","items":[`+strings.Join([]string{
			track("Onda", "Bia Sol", "The best"), track("Sal (feat. Rui Lua)", "Bia Sol", "MAR"), track("Onda - Ao vivo", "Bia Sol", "X"), track("Chegada", "Nova", "Y"),
			`{"track":null,"episode":{"episodeName":"x"},"localTrack":null}`, `{"track":null,"localTrack":{"uri":"spotify:local:The+Cats:Milk:Purr:60"}}`}, ",")+`]}]}`,
		"Spotify Account Data/YourLibrary.json", `{"tracks":[{"artist":"The Cats","album":"Milk","track":"Purr","uri":"spotify:track:p"}],"albums":[]}`,
		"Spotify Account Data/Payments.json", `not even that`)))
	if p := b.Plan; p.Starred != 1 || len(p.Playlists) != 1 || p.Playlists[0].Songs != 5 || p.Playlists[0].Found != 3 || p.Missing != 2 {
		t.Fatalf("%+v", b)
	}
	m.ana.ok("POST", "/api/m/music/bring/save", nil, 200)
	if got := lists(); !strings.HasPrefix(got, "Mix: Onda, Sal, Purr;") {
		t.Fatal(got)
	}
}

func TestMusicWave(t *testing.T) {
	m := newMusic(t, false)
	wave := func(c *client, id string, want int) (w []int) {
		t.Helper()
		var x struct{ Wave []int }
		json.Unmarshal(c.ok("GET", "/api/m/music/songs/"+id+"/wave", nil, want), &x)
		return x.Wave
	}
	all := m.rita.all()
	wave(m.ana, all["Chegada"].ID, 404) // not one they see
	wave(m.admin, "999", 404)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		if w := wave(m.admin, all["Onda"].ID, 200); w == nil || len(w) != 0 {
			t.Fatal(w)
		}
		t.Skip("no ffmpeg")
	}
	loud := filepath.Join(m.music, "Real", "loud.wav")
	os.MkdirAll(filepath.Dir(loud), 0o755)
	// Quiet, then twice as loud, then nothing.
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "aevalsrc=sin(400*t)*(0.4*lt(t\\,1)+0.8*between(t\\,1\\,2)):d=3:s=8000", "-metadata", "title=Loud", "-metadata", "artist=Lab", loud).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	m.s.Index.RefreshDir(t.Context(), "media", "Music")
	soon(t, "loud", func() bool {
		var n int
		m.s.DB.QueryRow(`SELECT count(*) FROM music_songs WHERE path LIKE '%loud.wav'`).Scan(&n)
		return n == 1
	})
	var id string
	m.s.DB.QueryRow(`SELECT id FROM music_songs WHERE path LIKE '%loud.wav'`).Scan(&id)
	for range 2 { // made, and then kept
		w := wave(m.admin, id, 200)
		if len(w) != 300 || w[50] < 120 || w[50] > 135 || w[150] < 245 || w[250] > 3 {
			t.Fatal(w)
		}
	}
	var n int
	if m.s.DB.QueryRow(`SELECT count(*) FROM music_waves`).Scan(&n); n != 1 {
		t.Fatal(n)
	}
	// The song's file changed: so did its wave.
	m.s.DB.Exec(`UPDATE music_waves SET ctime = 1, wave = x'00'`)
	if w := wave(m.admin, id, 200); len(w) != 300 {
		t.Fatal(w)
	}
}
