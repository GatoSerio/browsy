package api

import (
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/modules/music"
)

type tArtistPage struct {
	Artist                                               tSong
	Songs                                                int
	Albums, Singles, Compilations, Appears, Top, Similar []tSong
	Wikipedia                                            bool
}

func songNames(t *testing.T, c *client, q string) string {
	t.Helper()
	var s []tSong
	if err := json.Unmarshal(c.ok("GET", "/api/m/music/find/"+q, nil, 200), &s); err != nil {
		t.Fatal(err)
	}
	return songTitles(s)
}

func TestMusicFind(t *testing.T) {
	m := newMusic(t, false)
	for q, want := range map[string]string{
		"songs":                             "Chegada|Onda|Purr|Sal",
		"songs?genre=POP":                   "Onda|Sal",
		"songs?from=2000&to=2009":           "Onda|Sal",
		"songs?from=1990&to=1999":           "Purr",
		"songs?bpmFrom=120&bpmTo=140":       "Purr",
		"songs?sort=fastest&size=1":         "Purr",
		"songs?quality=lossless":            "",
		"songs?quality=low&sort=longest":    "Sal|Onda|Chegada|Purr",
		"songs?played=yes":                  "",
		"songs?sort=oldest&offset=1&size=2": "Onda|Sal",
		"songs?sort=nonsense'&genre=x'":     "",
		"albums?genre=rock":                 "Milk",
		"albums?sort=oldest&quality=lossy":  "Milk|MAR|[Unknown album]",
		"albums?played=yes":                 "",
		"albums?sort=recent":                "",
	} {
		if got := songNames(t, m.admin, q); !strings.EqualFold(got, want) {
			t.Errorf("%s: %q, not %q", q, got, want)
		}
	}
	// bia has only the folder Music.
	if got := songNames(t, m.ana, "songs"); got != "Onda|Purr|Sal" {
		t.Fatal(got)
	}
	purr := m.rita.all()["Purr"]
	m.rita.ok("scrobble", "id", purr.ID)
	if got := songNames(t, m.admin, "songs?played=yes"); got != "Purr" {
		t.Fatal(got)
	}
	if got := songNames(t, m.admin, "albums?played=never&sort=alphabeticalByName&from=1990&to=2010"); !strings.EqualFold(got, "Mar") {
		t.Fatal(got)
	}
	var by struct {
		Decades              []int
		BPM, Lossless, Lossy bool
	}
	json.Unmarshal(m.admin.ok("GET", "/api/m/music/find/by", nil, 200), &by)
	if fmt.Sprint(by) != "{[2000 1990] true false true}" {
		t.Fatal(by)
	}
}

func TestMusicEverything(t *testing.T) {
	m := newMusic(t, false)
	all := m.rita.all()
	var x struct {
		Disk, Path string
		Size       int64
		Song       tSong
		Info       struct{ Title, Codec string }
		Tags       []struct{ Name, Label, Value string }
		Pictures   []struct {
			Kind          string
			Width, Height int
		}
	}
	json.Unmarshal(m.ana.ok("GET", "/api/m/music/songs/"+all["Onda"].ID, nil, 200), &x)
	if x.Disk != "media" || x.Path != "Music/Bia/Mar/01 Onda.mp3" || x.Info.Codec != "MP3" || x.Song.Title != "Onda" || len(x.Tags) != 6 || len(x.Pictures) != 1 || x.Pictures[0].Kind != "Front cover" || x.Pictures[0].Width == 0 {
		t.Fatalf("%+v", x)
	}
	m.ana.ok("GET", "/api/m/music/songs/"+all["Chegada"].ID, nil, 404)
	m.ana.ok("GET", "/api/m/music/songs/x", nil, 404)
}

func (c *client) artistPage(id string) (p tArtistPage) {
	c.e.t.Helper()
	if err := json.Unmarshal(c.ok("GET", "/api/m/music/artists/"+id, nil, 200), &p); err != nil {
		c.e.t.Fatal(err)
	}
	return p
}

func TestMusicArtistPage(t *testing.T) {
	m := newMusic(t, true)
	add := func(p string, tags map[string]string) { songFile(t, filepath.Join(m.music, p), 200, tags) }
	bia := func(title, album, track string, more ...string) map[string]string {
		x := map[string]string{"TIT2": title, "TPE1": "Bia Sol", "TPE2": "Bia Sol", "TALB": album, "TRCK": track, "TCON": "Pop"}
		for i := 0; i < len(more); i += 2 {
			x[more[i]] = more[i+1]
		}
		return x
	}
	add("a/1.mp3", bia("Longe", "Grande", "3/12"))                                           // one song of a long album
	add("a/2.mp3", bia("Todas", "Tudo", "1/2", "TCMP", "1"))                                 // a compilation
	add("a/3.mp3", bia("Vivo", "Ao vivo", "1/2", "TXXX", "MusicBrainz Album Type\x00album")) // short, but says it is an album
	add("a/4.mp3", map[string]string{"TIT2": "Festa", "TPE1": "Bia Sol", "TPE2": "Various Artists", "TALB": "Hits", "TCON": "Pop"})
	add("a/5.mp3", map[string]string{"TIT2": "Outra", "TPE1": "Zoe", "TALB": "Z", "TCON": "Pop"})
	soon(t, "9 songs", func() bool { return len(m.rita.all()) == 9 })
	all := m.rita.all()
	m.rita.ok("scrobble", "id", all["Sal"].ID)
	p := m.admin.artistPage(all["Onda"].ArtistID)
	if p.Songs != 6 || songTitles(p.Albums) != "Ao vivo|Grande" || !strings.EqualFold(songTitles(p.Singles), "Mar") || songTitles(p.Compilations) != "Tudo" || songTitles(p.Appears) != "Hits" || songTitles(p.Top) != "Sal" || p.Wikipedia {
		t.Fatalf("%+v", p)
	}
	// Zoe also makes pop, Rui Lua is on a song; not The Cats, who rock, nor Various Artists.
	if s := songTitles(p.Similar); s != "Zoe|Rui Lua" {
		t.Fatal(s)
	}
	if p := m.ana.artistPage(all["Onda"].ArtistID); len(p.Top) != 0 {
		t.Fatalf("another person's plays: %+v", p.Top)
	}
	m.ana.ok("GET", "/api/m/music/artists/"+all["Chegada"].ArtistID, nil, 404)
	if _, _, b := m.rita.get("getAlbum", "id", all["Vivo"].AlbumID); !strings.Contains(string(b), `"releaseTypes":["album"]`) {
		t.Fatalf("%s", b)
	}
}

// fakeWiki is Wikidata, Wikipedia and Commons.
type fakeWiki struct {
	mu   sync.Mutex
	asks []string
	down bool
	busy int // seconds
}

func (f *fakeWiki) seen() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.asks, "\n")
}

func newWiki(t *testing.T, every time.Duration) *fakeWiki {
	f := &fakeWiki{}
	photo := jpegOf(t, color.RGBA{0, 200, 0, 255})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f.mu.Lock()
		f.asks = append(f.asks, r.URL.Path+" "+q.Get("action")+" "+q.Get("srsearch")+q.Get("titles")+q.Get("ids")+q.Get("entity")+" "+r.UserAgent())
		down, busy := f.down, f.busy
		f.mu.Unlock()
		if down {
			http.Error(w, "no", 500)
			return
		}
		if busy > 0 {
			w.Header().Set("Retry-After", fmt.Sprint(busy))
			http.Error(w, "no", 429)
			return
		}
		say := func(s string) { fmt.Fprint(w, s) }
		switch {
		case r.URL.Path == "/photo.jpg":
			say(photo)
		case q.Get("list") == "search" && strings.Contains(q.Get("srsearch"), "The Cats"):
			say(`{"query":{"search":[{"title":"Q1"},{"title":"Q2"},{"title":"Q3"},{"title":"Q4"},{"title":"P5"}]}}`)
		case q.Get("list") == "search":
			say(`{"query":{"search":[]}}`)
		case q.Get("action") == "wbgetentities" && q.Get("props") == "sitelinks":
			say(map[string]string{
				"Q2": `{"entities":{"Q2":{"sitelinks":{"ptwiki":{"title":"The Cats (banda)"},"enwiki":{"title":"Cats, The"}}}}}`,
				"Q3": `{"entities":{"Q3":{"sitelinks":{"enwiki":{"title":"Cats 3"}}}}}`,
				"Q4": `{"entities":{"Q4":{"sitelinks":[]}}}`,
			}[q.Get("ids")])
		case q.Get("action") == "wbgetentities":
			say(`{"entities":{
				"Q1":{"labels":{"en":{"value":"Cats and Dogs"}},"aliases":[],"descriptions":[],"sitelinks":{"a":{},"b":{},"c":{},"d":{}}},
				"Q2":{"labels":{"en":{"value":"Cats"}},"aliases":[],"descriptions":{"en":{"value":"rock band"},"pt":{"value":"banda de rock"}},"sitelinks":{"ptwiki":{"title":"The Cats (banda)"},"enwiki":{"title":"Cats, The"}}},
				"Q3":{"labels":{"en":{"value":"The Cats"}},"aliases":{},"descriptions":{"en":{"value":"another"}},"sitelinks":{"a":{}}},
				"Q4":{"labels":{"en":{"value":"The Kittens"}},"aliases":{"en":[{"value":"the cats"}]},"descriptions":[],"sitelinks":{"a":{},"b":{},"c":{}}}}}`)
		case q.Get("prop") == "extracts" && strings.HasPrefix(r.URL.Path, "/pt/"):
			say(`{"query":{"pages":[{"extract":"The Cats (; Lisboa, 1999) são uma banda.\n\n\nTocam <alto>."}]}}`)
		case q.Get("prop") == "extracts":
			say(`{"query":{"pages":[{"extract":"The Cats three."}]}}`)
		case q.Get("action") == "wbgetclaims" && q.Get("entity") == "Q2":
			say(`{"claims":{"P18":[{"rank":"normal","mainsnak":{"datavalue":{"value":"Old.jpg"}}},{"rank":"preferred","mainsnak":{"datavalue":{"value":"Cats.jpg"}}}]}}`)
		case q.Get("action") == "wbgetclaims":
			say(`{"claims":[]}`)
		case q.Get("prop") == "imageinfo" && q.Get("titles") == "File:Cats.jpg":
			say(`{"query":{"pages":[{"imageinfo":[{"thumburl":"` + srv.URL + `/photo.jpg","descriptionurl":"https://commons.wikimedia.org/wiki/File:Cats.jpg","extmetadata":{"Artist":{"value":"<a href=\"x\">Ana &amp; Rui</a>"},"LicenseShortName":{"value":"CC BY-SA 4.0"}}}]}]}}`)
		default:
			t.Errorf("asked %s", r.URL)
		}
	}))
	old := music.AskWikiAt(music.WikiAt{Data: srv.URL, Commons: srv.URL, Files: srv.URL, Pedia: srv.URL + "/{lang}", Every: every})
	t.Cleanup(func() { music.AskWikiAt(old); srv.Close() })
	return f
}

type tAbout struct {
	Known, Later                          bool
	Text, Page, Photo, PhotoBy, PhotoPage string
}

func (c *client) about(id string) (a tAbout) {
	c.e.t.Helper()
	json.Unmarshal(c.ok("GET", "/api/m/music/artists/"+id+"/about", nil, 200), &a)
	return a
}

func TestMusicWikipedia(t *testing.T) {
	wiki := newWiki(t, time.Hour) // one by itself, and no more
	m := newMusic(t, false)
	all := m.rita.all()
	cats, nova := all["Purr"].ArtistID, all["Chegada"].ArtistID
	// Off: nothing is asked.
	if a := m.ana.about(cats); a.Known || wiki.seen() != "" {
		t.Fatalf("%+v %s", a, wiki.seen())
	}
	m.ana.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": true, "lang": "pt"}, 403)
	m.admin.ok("GET", "/api/m/music/admin/artists/"+cats+"/who", nil, 403)
	m.admin.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": true, "lang": "evil.example/"}, 400)
	m.admin.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": true, "lang": "pt", "contact": "a\nb"}, 400)
	m.admin.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": true, "lang": "pt", "contact": "https://example.com"}, 200)

	a := m.ana.about(cats)
	if a.Text != "The Cats (Lisboa, 1999) são uma banda.\n\nTocam <alto>." || a.Page != "https://pt.wikipedia.org/wiki/The_Cats_%28banda%29" && a.Page != "https://pt.wikipedia.org/wiki/The_Cats_(banda)" || a.PhotoBy != "Ana & Rui, CC BY-SA 4.0" || a.Photo == "" {
		t.Fatalf("%+v", a)
	}
	if s := wiki.seen(); !strings.Contains(s, "Browsy (self-hosted file server; https://example.com)") || !strings.Contains(s, `"The Cats" haswbstatement:P434`) || strings.Contains(s, "bia") || strings.Contains(s, "rita") {
		t.Fatal(s)
	}
	// Asked once, for everyone and every app.
	n := strings.Count(wiki.seen(), "The Cats\"")
	m.admin.about(cats)
	_, _, b := m.bia.get("getArtistInfo2", "id", cats)
	if !strings.Contains(string(b), `"biography":"The Cats (Lisboa`) {
		t.Fatalf("%s", b)
	}
	if _, _, b := m.bia.get("getArtistInfo", "id", all["Purr"].ID, "f", "xml"); !strings.Contains(string(b), "<biography>The Cats (Lisboa, 1999) são uma banda.") || !strings.Contains(string(b), "&lt;alto&gt;") {
		t.Fatalf("%s", b)
	}
	if strings.Count(wiki.seen(), "The Cats\"") != n {
		t.Fatal(wiki.seen())
	}
	// The photo is the artist's picture everywhere, for those who see the artist.
	var cover string
	for _, i := range m.bia.ok("getArtists").Artists.Index {
		for _, x := range i.Artist {
			if x.ID == cats {
				cover = x.CoverArt
			}
		}
	}
	green := jpegOf(t, color.RGBA{0, 200, 0, 255})
	if code, h, b := m.bia.get("getCoverArt", "id", cover, "size", "256"); cover != a.Photo || code != 200 || string(b) != green || h.Get("Content-Type") != "image/jpeg" {
		t.Fatal(cover, a.Photo, code, h, len(b))
	}
	m.bia.get("getCoverArt", "id", cats)
	if strings.Count(wiki.seen(), "/photo.jpg") != 1 {
		t.Fatal(wiki.seen())
	}
	m.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": 2, "disk": "media", "path": "Music", "access": "none"}, 200)
	if code, h, b := m.bia.get("getCoverArt", "id", cover); code == 200 && strings.HasPrefix(h.Get("Content-Type"), "image/") {
		t.Fatal("a photo of an artist bia doesn't see", len(b))
	}
	m.ana.ok("GET", "/api/m/music/artists/"+cats+"/about", nil, 404)

	// Not them: an admin chooses another, or none.
	var who struct {
		Now   string
		Found []struct{ ID, Name, About string }
	}
	json.Unmarshal(m.admin.ok("GET", "/api/m/music/admin/artists/"+cats+"/who", nil, 200), &who)
	if who.Now != "Q2" || len(who.Found) != 3 || who.Found[0].About != "banda de rock" || who.Found[1].ID != "Q3" || who.Found[2].ID != "Q4" {
		t.Fatalf("%+v", who)
	}
	m.admin.ok("PUT", "/api/m/music/admin/artists/"+cats+"/who", map[string]string{"id": "Q3|Q4"}, 400)
	m.admin.ok("PUT", "/api/m/music/admin/artists/"+cats+"/who", map[string]string{"id": "Q3"}, 200)
	if a := m.admin.about(cats); a.Text != "The Cats three." || !strings.HasPrefix(a.Page, "https://en.") || a.Photo != "" {
		t.Fatalf("%+v", a)
	}
	// Another language keeps the choice.
	m.admin.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": true, "lang": "en"}, 200)
	if a := m.admin.about(cats); a.Text != "The Cats three." {
		t.Fatalf("%+v", a)
	}
	m.admin.ok("PUT", "/api/m/music/admin/artists/"+cats+"/who", map[string]string{"id": ""}, 200)
	if a := m.admin.about(cats); a.Known || a.Text != "" {
		t.Fatalf("%+v", a)
	}
	// When it doesn't answer there is nothing to show, and it is asked again
	// another time.
	soon(t, "all asked or resting", func() bool { m.admin.about(nova); return strings.Contains(wiki.seen(), `"Nova"`) })
	m.admin.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": false}, 200)
	if a := m.admin.about(cats); a.Known {
		t.Fatalf("%+v", a)
	}
	wiki.mu.Lock()
	wiki.down = true
	wiki.mu.Unlock()
	m.admin.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": true, "lang": "pt"}, 200)
	if a := m.admin.about(nova); a.Known || !a.Later {
		t.Fatalf("%+v", a)
	}
	m.admin.ok("GET", "/api/m/music/admin/artists/"+nova+"/who", nil, 502)
	// Told to wait, it asks nothing until then.
	wiki.mu.Lock()
	wiki.down, wiki.busy = false, 4
	wiki.mu.Unlock()
	if a := m.admin.about(nova); !a.Later {
		t.Fatalf("%+v", a)
	}
	wiki.mu.Lock()
	wiki.busy = 0
	before := len(wiki.asks)
	wiki.mu.Unlock()
	if a := m.admin.about(nova); !a.Later || strings.Count(wiki.seen(), "\n")+1 != before {
		t.Fatalf("%+v", a)
	}
	soon(t, "it to ask again", func() bool { return !m.admin.about(nova).Later })
}

// Turned on, the photos come without anyone opening the pages.
func TestMusicWikipediaByItself(t *testing.T) {
	wiki := newWiki(t, time.Millisecond)
	m := newMusic(t, false)
	m.admin.ok("PUT", "/api/m/music/admin/about", map[string]any{"on": true, "lang": "pt"}, 200)
	soon(t, "everyone asked about", func() bool {
		s := wiki.seen()
		return strings.Contains(s, `"The Cats"`) && strings.Contains(s, `"Nova"`) && (strings.Contains(s, `"Bia Sol"`) || strings.Contains(s, `"Bía Sol"`))
	})
	soon(t, "a photo", func() bool {
		return strings.HasPrefix(m.rita.ok("search3", "query", "cats").SearchResult3.Artist[0].CoverArt, "ar-")
	})
	time.Sleep(50 * time.Millisecond)
	if n := strings.Count(wiki.seen(), `"The Cats"`); n != 1 {
		t.Fatal(n, wiki.seen())
	}
}
