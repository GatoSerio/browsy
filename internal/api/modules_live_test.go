package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the web app's player asks for.
func TestMoviesInBrowser(t *testing.T) {
	for _, p := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("no " + p)
		}
	}
	m := newMovies(t)
	at := filepath.Join(m.dir, "Films/Clip (2020).mkv")
	words := filepath.Join(t.TempDir(), "x.srt")
	os.WriteFile(words, []byte("1\n00:00:01,000 --> 00:00:02,000\nfirst\n\n2\n00:00:09,000 --> 00:00:10,000\nlater\n"), 0o600)
	if out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=s=320x180:r=10:d=30", "-f", "lavfi", "-i", "sine=d=30", "-i", words,
		"-c:v", "mpeg4", "-g", "20", "-c:a", "ac3", "-c:s", "srt", at).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if err := m.s.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	type web struct {
		ID, Title string
		File      struct {
			Audio, Subtitles []struct {
				N     int
				Codec string
			}
		}
	}
	var all struct{ Films, Shows []web }
	soon(t, "the clip", func() bool {
		json.Unmarshal(m.ana.ok("GET", "/api/m/movies/all", nil, 200), &all)
		return len(all.Films) == 3
	})
	var clip web
	for _, f := range all.Films {
		if f.Title == "Clip" {
			soon(t, "it read", func() bool {
				json.Unmarshal(m.ana.ok("GET", "/api/m/movies/item/"+f.ID, nil, 200), &clip)
				return len(clip.File.Audio) == 1
			})
		}
	}
	base := "/api/m/movies/item/" + clip.ID
	if a := clip.File.Audio[0]; a.Codec != "ac3" || a.N != 1 || len(clip.File.Subtitles) != 1 {
		t.Fatalf("%+v", clip)
	}
	if b := m.ana.ok("GET", base+"/from?at=5.5", nil, 200); strings.TrimSpace(string(b)) != `{"from":4}` {
		t.Fatalf("%s", b)
	}
	// A box a browser opens, with sound it plays, from there on.
	b := m.ana.ok("GET", base+"/live?at=4&audio=1&sound=aac", nil, 200)
	made := filepath.Join(t.TempDir(), "x.mp4")
	os.WriteFile(made, b, 0o600)
	out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name:format=duration", "-of", "csv=p=0", made).Output()
	if s := string(out); !strings.HasPrefix(s, "mpeg4\naac\n26") {
		t.Fatalf("%s", s)
	}
	if b := m.ana.ok("GET", base+"/subtitle/2?at=4", nil, 200); !bytes.HasPrefix(b, []byte("WEBVTT")) || bytes.Contains(b, []byte("first")) || !bytes.Contains(b, []byte("00:05")) {
		t.Fatalf("%s", b)
	}
	for _, p := range []string{"/live?audio=0", "/live?audio=9", "/subtitle/1", "/subtitle/9", "/picture/other"} {
		m.ana.ok("GET", base+p, nil, 404)
	}

	// In parts, for Safari.
	var set struct {
		List, ID string
		From     float64
	}
	json.Unmarshal(m.ana.ok("POST", base+"/parts?at=5&audio=1", nil, 200), &set)
	list := "/api/m/movies/" + set.List
	soon(t, "the parts", func() bool { return bytes.Contains(m.ana.ok("GET", list, nil, 200), []byte("#EXT-X-ENDLIST")) })
	if b := m.ana.ok("GET", list, nil, 200); set.From != 4 || !bytes.Contains(b, []byte("p0.m4s")) || !bytes.Contains(b, []byte("TIME-OFFSET=0")) {
		t.Fatalf("%s", b)
	}
	first := strings.Replace(list, "list.m3u8", "p0.m4s", 1)
	if b := m.ana.ok("GET", first, nil, 200); len(b) < 1000 {
		t.Fatal(len(b))
	}
	m.admin.ok("GET", first, nil, 404) // another person's
	m.ana.ok("GET", strings.Replace(list, "list.m3u8", "p99.m4s", 1), nil, 404)
	var again struct{ ID string }
	json.Unmarshal(m.ana.ok("POST", base+"/parts?at=0&audio=1&instead="+set.ID, nil, 200), &again)
	soon(t, "the ones before gone", func() bool {
		dirs, _ := filepath.Glob(filepath.Join(m.s.Cfg.DataDir, "cache/movies/parts-*"))
		return len(dirs) == 1 && strings.HasSuffix(dirs[0], again.ID)
	})

	// Not outside the hours an admin set.
	min := time.Now().UTC().Hour()*60 + time.Now().UTC().Minute()
	m.admin.ok("PUT", fmt.Sprintf("/api/m/movies/admin/people/%d/hours", userID(t, m.env, "bia")),
		map[string]any{"zone": "UTC", "spans": []any{map[string]any{"days": []int{0, 1, 2, 3, 4, 5, 6}, "from": (min + 600) % 1440, "to": (min + 660) % 1440}}}, 200)
	m.ana.ok("GET", base+"/live?audio=1", nil, 403)
	m.ana.ok("GET", base+"/file", nil, 403)
	m.ana.ok("POST", base+"/parts?audio=1", nil, 403)
	if b := m.ana.ok("GET", "/api/m/movies/home", nil, 200); !bytes.Contains(b, []byte(`"open":false,"shows"`)) || !bytes.Contains(b, []byte(`"until":`)) {
		t.Fatalf("%s", b)
	}
}

func TestMoviesWeb(t *testing.T) {
	m := newMovies(t)
	type card struct {
		ID, Title, Kind, Show string
		Position              float64
		Seen, Favorite        bool
		Seasons               []struct{ Episodes []struct{ ID string } }
		Next                  *struct{ Title string }
	}
	var all struct{ Films, Shows []card }
	json.Unmarshal(m.ana.ok("GET", "/api/m/movies/all", nil, 200), &all)
	if len(all.Films) != 2 || len(all.Shows) != 1 || all.Films[1].Title != "O Mar" {
		t.Fatalf("%+v", all)
	}
	sea := "/api/m/movies/item/" + all.Films[1].ID
	m.s.DB.Exec(`UPDATE movies_films SET seconds = 1000`)
	m.ana.ok("PUT", sea+"/place", map[string]any{"at": 300, "done": true}, 200)
	m.ana.ok("PUT", sea+"/favorite", map[string]any{"on": true}, 200)
	var home struct {
		GoOn, Next []card
		Open       bool
	}
	json.Unmarshal(m.ana.ok("GET", "/api/m/movies/home", nil, 200), &home)
	if len(home.GoOn) != 1 || home.GoOn[0].Position != 300 || !home.GoOn[0].Favorite || !home.Open {
		t.Fatalf("%+v", home)
	}
	var show card
	json.Unmarshal(m.ana.ok("GET", "/api/m/movies/item/"+all.Shows[0].ID, nil, 200), &show)
	if len(show.Seasons) != 1 || len(show.Seasons[0].Episodes) != 1 || show.Next == nil {
		t.Fatalf("%+v", show)
	}
	m.ana.ok("PUT", "/api/m/movies/item/"+all.Shows[0].ID+"/seen", map[string]any{"on": true}, 200)
	if b := m.ana.ok("GET", sea+"/file", nil, 200); string(b) != aFilm {
		t.Fatalf("%s", b)
	}
	if b := m.ana.ok("GET", sea+"/subtitle/0", nil, 200); !bytes.Contains(b, []byte("Olá, manhã")) {
		t.Fatalf("%s", b)
	}
	secret := m.rita.films("searchTerm=segredo").Items[0].ID
	for _, p := range []string{"", "/file", "/picture/poster", "/live", "/from", "/subtitle/0"} {
		m.ana.ok("GET", "/api/m/movies/item/"+secret+p, nil, 404)
	}
	m.ana.ok("PUT", "/api/m/movies/item/"+secret+"/seen", map[string]any{"on": true}, 404)
}
