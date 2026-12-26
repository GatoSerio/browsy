package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPhotoDetails(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	jpg, err := os.ReadFile("testdata/porto.jpg") // written by Pillow, with camera, exposure and GPS
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "porto.jpg"), jpg)
	writeFile(t, filepath.Join(e.disks, "media", "Trip", "notes.txt"), []byte("no photo here"))

	type info struct {
		Taken, Model, Exposure string
		ISO                    int
		Width                  int
		Latitude, Longitude    *float64
	}
	var got info
	json.Unmarshal(admin.ok("GET", "/api/fs/photo?"+q("media", "Trip/porto.jpg"), nil, 200), &got)
	if got.Model != "iPhone 15 Pro" || got.Taken != "2025-08-15T19:42:10" || got.Exposure != "1/120" || got.ISO != 80 || got.Width != 16 {
		t.Fatalf("photo: %+v", got)
	}
	if got.Latitude == nil || *got.Latitude != 41.147533 || got.Longitude == nil || *got.Longitude != -8.610067 {
		t.Fatalf("place: %v %v", got.Latitude, got.Longitude)
	}
	// A file without photo details answers with none, not an error.
	if out := string(admin.ok("GET", "/api/fs/photo?"+q("media", "Trip/notes.txt"), nil, 200)); out != "{}\n" && out != "{}" {
		t.Fatalf("text file: %q", out)
	}
	admin.ok("GET", "/api/fs/photo?"+q("media", "Trip/missing.jpg"), nil, 404)

	// A share link shows the camera but not where the photo was taken.
	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Trip"}, 201), &sh)
	var shared info
	json.Unmarshal(e.client().ok("GET", "/api/s/"+sh.Token+"/photo?path=porto.jpg", nil, 200), &shared)
	if shared.Model != "iPhone 15 Pro" || shared.Latitude != nil || shared.Longitude != nil {
		t.Fatalf("shared: %+v", shared)
	}
}

func TestMusicTags(t *testing.T) {
	e := newEnv(t)
	admin := e.client()
	admin.ok("POST", "/api/setup", map[string]string{"username": "paulo", "password": "a-long-password"}, 200)
	song, err := os.ReadFile("../mediatags/testdata/song.flac")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.disks, "media", "Music", "song.flac"), song)
	type info struct {
		Title, Artist, Codec string
		Track                int
		Picture              bool
	}
	var got info
	json.Unmarshal(admin.ok("GET", "/api/fs/tags?"+q("media", "Music/song.flac"), nil, 200), &got)
	if got.Title != "Canção do Mar" || got.Artist != "Dulce Pontes" || got.Track != 3 || got.Codec != "FLAC" || !got.Picture {
		t.Fatalf("tags: %+v", got)
	}
	var sh struct{ Token string }
	json.Unmarshal(admin.ok("POST", "/api/shares", map[string]any{"disk": "media", "path": "Music"}, 201), &sh)
	var shared info
	json.Unmarshal(e.client().ok("GET", "/api/s/"+sh.Token+"/tags?path=song.flac", nil, 200), &shared)
	if shared.Title != "Canção do Mar" {
		t.Fatalf("shared: %+v", shared)
	}
	e.client().ok("GET", "/api/fs/tags?"+q("media", "Music/song.flac"), nil, 401)
}
