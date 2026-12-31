package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAgentsPhotos(t *testing.T) {
	e, admin, ana := filesEnv(t)
	media := filepath.Join(e.disks, "media")
	put := func(p string, b []byte) { writeFile(t, filepath.Join(media, p), b) }
	put("Trips/Rome/a.jpg", exifJPEG("2024:05:01 10:00:00", fp(41.9), fp(12.5)))
	put("Trips/Rome/b.jpg", exifJPEG("2024:05:02 18:30:00", nil, nil))
	put("Trips/Porto/c.jpg", exifJPEG("2024:06:10 09:00:00", nil, nil))
	put("Trips/Porto/plain.jpg", []byte("\xFF\xD8\xFF\xD9"))
	old := time.Date(2020, 1, 2, 12, 0, 0, 0, time.Local)
	os.Chtimes(filepath.Join(media, "Trips/Porto/plain.jpg"), old, old)
	put("Private/home.jpg", exifJPEG("2024:07:01 10:00:00", fp(1), fp(1)))
	if err := srvOf(e).Index.ScanDisk(t.Context(), "media"); err != nil {
		t.Fatal(err)
	}
	a, id, _ := admin.agent("Claude", "files")
	b, _, _ := ana.agent("Muse", "files")

	photos := func(who tAgent, args map[string]any) (string, []toldPhoto) {
		t.Helper()
		var l struct{ Photos []toldPhoto }
		who.gets("files_photos", args, &l)
		names := []string{}
		for _, p := range l.Photos {
			names = append(names, strings.TrimSuffix(filepath.Base(p.File), ".jpg"))
		}
		return strings.Join(names, " "), l.Photos
	}
	a.gets("files_tag", map[string]any{"files": []string{"media/Trips/Rome/a.jpg", "media/Trips/Porto/c.jpg"}, "add": []string{"Best"}, "favorite": true}, nil)
	a.gets("files_tag", map[string]any{"files": []string{"media/Trips/Porto/c.jpg"}, "favorite": false}, nil)
	for _, x := range []struct {
		who  tAgent
		args map[string]any
		want string
	}{
		{a, map[string]any{"folder": "media"}, "home c b a plain"},
		{b, map[string]any{"folder": "media/Trips"}, "c b a plain"},
		{a, map[string]any{"folder": "media", "from": "2024-05-02", "to": "2024-06-10"}, "c b"},
		{a, map[string]any{"folder": "media", "tag": "best"}, "c a"},
		{a, map[string]any{"folder": "media", "favorite": true}, "a"},
		{b, map[string]any{"folder": "media/Trips", "tag": "best"}, ""}, // somebody else's
		{a, map[string]any{"folder": "media", "limit": 2, "offset": 1}, "c b"},
	} {
		if got, _ := photos(x.who, x.args); got != x.want {
			t.Fatalf("%v: %q, want %q", x.args, got, x.want)
		}
	}
	b.no("files_photos", map[string]any{"folder": "media/Private"}, "")
	a.no("files_photos", map[string]any{"folder": "media", "from": "May"}, "2024-01-31")
	if s, _ := b.use("files_photos", map[string]any{"folder": "media"}); strings.Contains(s, "home.jpg") {
		t.Fatal(s)
	}

	var o struct {
		Total     int
		Occasions []struct {
			From, To      string
			Photos        int
			Folders, Some []string
		}
	}
	a.gets("files_occasions", map[string]any{"folder": "media/Trips"}, &o)
	if o.Total != 3 || o.Occasions[1].Photos != 2 || o.Occasions[1].From != "2024-05-01T10:00:00" || o.Occasions[1].Folders[0] != "media/Trips/Rome" || len(o.Occasions[1].Some) != 2 {
		t.Fatalf("%+v", o)
	}

	// Where: only for a key that may see pictures.
	rome := map[string]any{"files": []string{"media/Trips/Rome/a.jpg", "media/Scans/notes.txt"}}
	says := func(who tAgent) (l struct {
		Photos []struct {
			Taken, Why string
			Latitude   *float64
		}
	}) {
		who.gets("files_photo", rome, &l)
		return l
	}
	_, l := photos(a, map[string]any{"folder": "media/Trips/Rome"})
	if p := says(a).Photos; p[0].Latitude != nil || p[0].Taken != "2024-05-01T10:00:00" || p[1].Why == "" || l[1].At != nil || !l[1].Favorite || l[1].Tags[0] != "Best" {
		t.Fatalf("%+v %+v", p, l)
	}
	admin.ok("PUT", "/api/me/agents/"+itoa(id), map[string]any{"areas": []string{"files"}, "pictures": true}, 200)
	if _, l = photos(a, map[string]any{"folder": "media/Trips/Rome"}); says(a).Photos[0].Latitude == nil || len(l[1].At) != 2 {
		t.Fatalf("%+v", l)
	}
	if s, ok := b.use("files_photo", map[string]any{"files": []string{"media/Private/home.jpg"}}); !ok || strings.Contains(s, "2024") {
		t.Fatal(s)
	}

	var f struct{ Files []struct{ File string } }
	if a.gets("files_favorites", nil, &f); len(f.Files) != 1 || f.Files[0].File != "media/Trips/Rome/a.jpg" {
		t.Fatal(f)
	}
	var web []struct{ Path string }
	if json.Unmarshal(admin.ok("GET", "/api/favorites", nil, 200), &web); len(web) != 1 {
		t.Fatal(web)
	}
}
