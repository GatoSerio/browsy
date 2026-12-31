package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/config"
	"github.com/GatoSerio/browsy/internal/modules/movies"
)

func init() { movies.LookEvery = 30 * time.Millisecond }

// tv is the Jellyfin app on a TV.
type tv struct {
	short bool // has only Browsy's address, without /jellyfin
	bare  bool // says who it is as Swiftfin does
	e     *env
	token string
}

// server is the address, as the app was given it.
func (a tv) server() string {
	if a.short {
		return a.e.ts.URL
	}
	return a.e.ts.URL + "/jellyfin"
}

func (a tv) ask(method, path string, body any, head ...string) (int, http.Header, []byte) {
	a.e.t.Helper()
	var in io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.server()+path, in)
	if err != nil {
		a.e.t.Fatal(err)
	}
	about := `MediaBrowser Client="Jellyfin+for+Android+TV", Version="0.20.3", DeviceId="abc", Device="Sala+TV"`
	if a.token != "" {
		about += `, Token="` + a.token + `"`
	}
	if a.bare {
		about = "MediaBrowser Version=1.7.2, Client=Swiftfin iOS, Token=" + a.token + ", Device=iPhone (Ana), DeviceId=iOS_1B-2"
		if a.token == "" {
			about = "MediaBrowser DeviceId=iOS_1B-2, Device=iPhone (Ana), Client=Swiftfin iOS, Version=1.7.2"
		}
	}
	req.Header.Set("Authorization", about)
	for i := 0; i < len(head); i += 2 {
		req.Header.Set(head[i], head[i+1])
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		a.e.t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, r.Header, b
}

func (a tv) get(path string, into any) {
	a.e.t.Helper()
	code, _, b := a.ask("GET", path, nil)
	if err := json.Unmarshal(b, into); code != 200 || err != nil {
		a.e.t.Fatalf("%s: %d %.300s", path, code, b)
	}
}

func (a tv) is(want int, method, path string, body any) {
	a.e.t.Helper()
	if code, _, b := a.ask(method, path, body); code != want {
		a.e.t.Fatalf("%s %s: %d, want %d: %.300s", method, path, code, want, b)
	}
}

type tFilm struct {
	ID, Name, Type, Overview, CollectionType, ParentID, OfficialRating string
	ProductionYear                                                     int
	CommunityRating                                                    float64
	RunTimeTicks                                                       int64
	Genres, BackdropImageTags                                          []string
	ProviderIds, ImageTags                                             map[string]string
	UserData                                                           struct {
		PlaybackPositionTicks int64
		Played, IsFavorite    bool
		PlayCount             int
		UnplayedItemCount     int
	}
	MediaSources                                []tSource
	SeriesID, SeriesName, SeasonID, SeasonName  string
	SeriesPrimaryImageTag, ParentBackdropItemID string
	IndexNumber, IndexNumberEnd, ChildCount     int
	ParentIndexNumber                           *int
	PremiereDate                                string
}

type tSource struct {
	ID, ETag, Container        string
	SupportsDirectPlay         bool
	DefaultAudioStreamIndex    int
	DefaultSubtitleStreamIndex *int
	MediaStreams               []struct {
		Index                                                            int
		Type, Codec, Language, DeliveryMethod, DeliveryURL, DisplayTitle string
		IsExternal                                                       bool
	}
}

type tFilms struct {
	Items            []tFilm
	TotalRecordCount int
}

func (a tv) films(query string) tFilms {
	a.e.t.Helper()
	var x tFilms
	a.get("/Items?recursive=true&includeItemTypes=Movie&"+query, &x)
	return x
}

func (x tFilms) names() string {
	var out []string
	for _, f := range x.Items {
		out = append(out, f.Name)
	}
	return strings.Join(out, "|")
}

// withCode logs a TV in with the code it shows.
func (c *client) withCode() tv {
	c.e.t.Helper()
	a := tv{e: c.e}
	var q struct {
		Secret, Code  string
		Authenticated bool
	}
	_, _, b := a.ask("POST", "/QuickConnect/Initiate", nil)
	if json.Unmarshal(b, &q); len(q.Code) != 6 || q.Secret == "" || q.Authenticated {
		c.e.t.Fatalf("%s", b)
	}
	a.is(401, "POST", "/Users/AuthenticateWithQuickConnect", map[string]string{"Secret": q.Secret})
	typed := q.Code[:3] + " " + q.Code[3:]
	if b := c.ok("POST", "/api/m/movies/code", map[string]string{"code": typed}, 200); !bytes.Contains(b, []byte(`"device":"Sala TV"`)) {
		c.e.t.Fatalf("%s", b)
	}
	c.ok("POST", "/api/m/movies/code/connect", map[string]string{"code": typed}, 200)
	a.get("/QuickConnect/Connect?secret="+q.Secret, &q)
	if !q.Authenticated {
		c.e.t.Fatal("still waiting")
	}
	var in struct {
		AccessToken string
		User        struct{ ID, Name string }
	}
	if _, _, b = a.ask("POST", "/Users/AuthenticateWithQuickConnect", map[string]string{"Secret": q.Secret}); json.Unmarshal(b, &in) != nil || in.AccessToken == "" || len(in.User.ID) != 32 {
		c.e.t.Fatalf("%s", b)
	}
	a.is(401, "POST", "/Users/AuthenticateWithQuickConnect", map[string]string{"Secret": q.Secret}) // only once
	c.ok("POST", "/api/m/movies/code", map[string]string{"code": q.Code}, 404)
	a.token = in.AccessToken
	return a
}

type moviesEnv struct {
	*env
	s          *Server
	dir        string
	admin, ana *client
	rita, bia  tv // rita is the admin; bia sees the folder Films only
}

const aFilm = "not really a film, but long enough to ask for a part of it"

func newMovies(t *testing.T) *moviesEnv {
	e := newEnvWith(t, func(c *config.Config) { c.Modules = []string{"movies"} })
	m := &moviesEnv{env: e, s: srvOf(e), dir: filepath.Join(e.disks, "media")}
	film := func(p, body string) { writeAt(t, filepath.Join(m.dir, p), []byte(body)) }
	film("Films/The Sea (2001)/The.Sea.2001.1080p.mkv", aFilm)
	film("Films/The Sea (2001)/The.Sea.2001.1080p.pt.srt", "1\n00:00:01,000 --> 00:00:02,000\nOl\xe1, manh\xe3\n")
	film("Films/The Sea (2001)/The.Sea.2001.1080p-trailer.mkv", "trailer")
	film("Films/The Sea (2001)/poster.jpg", string(jpegOf(t, color.RGBA{200, 0, 0, 255})))
	film("Films/The Sea (2001)/fanart.jpg", string(jpegOf(t, color.RGBA{0, 0, 200, 255})))
	film("Films/The Sea (2001)/movie.nfo", `<?xml version="1.0" encoding="UTF-8"?><movie><title>O Mar</title><year>2001</year><plot>Água &amp; sal.</plot>`+
		`<genre>Drama</genre><genre>Comédia</genre><mpaa>M/12</mpaa><ratings><rating default="true" max="10"><value>7.5</value></rating></ratings><uniqueid type="tmdb">42</uniqueid></movie>
https://www.themoviedb.org/movie/42`)
	film("Films/Barco (1999).mp4", "another")
	film("Films/Série/Série S01E01.mkv", "an episode")
	film("Private/Segredo (2010).mkv", "a secret film")

	m.admin, m.ana = e.client(), e.client()
	m.admin.ok("POST", "/api/setup", map[string]string{"username": "rita", "password": "a-long-password"}, 200)
	m.admin.ok("POST", "/api/admin/users", map[string]any{"username": "bia", "password": "bia-password-1"}, 200)
	m.ana.ok("POST", "/api/auth/login", map[string]string{"username": "bia", "password": "bia-password-1"}, 200)
	m.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": 2, "disk": "media", "path": "Films", "access": "read"}, 200)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := m.s.Index.ScanDisk(ctx, "media"); err != nil {
		t.Fatal(err)
	}
	m.s.startModules(ctx)
	m.ana.ok("GET", "/api/m/movies/admin/folders", nil, 403)
	m.admin.ok("POST", "/api/m/movies/admin/folders", map[string]string{"disk": "media", "path": "Films"}, 200)
	m.admin.ok("POST", "/api/m/movies/admin/folders", map[string]string{"disk": "media", "path": "Private"}, 200)
	m.rita, m.bia = m.admin.withCode(), m.ana.withCode()
	soon(t, "3 films", func() bool { return m.rita.films("").TotalRecordCount == 3 })
	if _, err := exec.LookPath("ffprobe"); err == nil {
		soon(t, "all read", func() bool { // before a test says how long they are
			left := -1
			m.s.DB.QueryRow(`SELECT count(*) FROM movies_films WHERE probed = 0`).Scan(&left)
			return left == 0
		})
	}
	return m
}

// A file shows once all is known of it: an episode was a film without a name
// for a moment, and an app could play it as one.
func TestMoviesNotHalfThere(t *testing.T) {
	m := newMovies(t)
	for _, q := range []string{`CREATE TABLE half(path TEXT)`,
		`CREATE TRIGGER half_i AFTER INSERT ON movies_films WHEN NEW.missing_since IS NULL AND NEW.title = '' BEGIN INSERT INTO half VALUES (NEW.path); END`} {
		if _, err := m.s.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	writeAt(t, filepath.Join(m.dir, "Films/Série/Série S01E02.mkv"), []byte("the next one"))
	if err := m.s.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	soon(t, "the episode", func() bool {
		n := 0
		m.s.DB.QueryRow(`SELECT count(*) FROM movies_films WHERE path LIKE '%S01E02.mkv' AND show_id IS NOT NULL AND missing_since IS NULL`).Scan(&n)
		return n == 1
	})
	var half int
	if m.s.DB.QueryRow(`SELECT count(*) FROM half`).Scan(&half); half != 0 {
		t.Fatal(half)
	}
}

func TestMoviesOnTV(t *testing.T) {
	m := newMovies(t)
	var info struct{ ID, Version, ProductName string }
	tv{e: m.env}.get("/System/Info/Public", &info)
	if len(info.ID) != 32 || info.ProductName != "Jellyfin Server" {
		t.Fatalf("%+v", info)
	}
	var views tFilms
	m.rita.get("/UserViews", &views)
	if views.names() != "Films|Films (TV)|Private" || views.Items[0].CollectionType != "movies" || views.Items[0].Type != "CollectionFolder" {
		t.Fatalf("%+v", views)
	}
	// By name, without the article it has in the file's own name.
	if got := m.rita.films("sortBy=SortName").names(); got != "Barco|O Mar|Segredo" {
		t.Fatal(got)
	}
	for q, want := range map[string]string{
		"sortBy=ProductionYear,SortName&sortOrder=Descending,Ascending": "Segredo|O Mar|Barco",
		"parentId=" + views.Items[2].ID:                                 "Segredo",
		"searchTerm=ma":                                                 "O Mar",
		"startIndex=1&limit=1&sortBy=SortName":                          "O Mar",
		"genres=" + url.QueryEscape("Comédia"):                          "O Mar",
		"nameStartsWith=B":                                              "Barco",
		"filters=IsFavorite":                                            "",
	} {
		if got := m.rita.films(q).names(); got != want {
			t.Errorf("%s: %q, want %q", q, got, want)
		}
	}
	var none tFilms
	if m.rita.get("/Items?recursive=true&includeItemTypes=Series&searchTerm=mar", &none); none.TotalRecordCount != 0 {
		t.Fatal(none)
	}
	sea := m.rita.films("searchTerm=mar").Items[0]
	if sea.Overview != "Água & sal." || sea.ProductionYear != 2001 || sea.CommunityRating != 7.5 || sea.OfficialRating != "M/12" || sea.ProviderIds["Tmdb"] != "42" || len(sea.BackdropImageTags) != 1 {
		t.Fatalf("%+v", sea)
	}

	// Pictures, the film and its subtitles come without a login, but not
	// without the ticket.
	stranger := tv{e: m.env}
	var play struct{ MediaSources []tSource }
	_, _, b := m.rita.ask("POST", "/Items/"+sea.ID+"/PlaybackInfo", map[string]any{"EnableDirectPlay": true, "DeviceProfile": map[string]any{"Name": "x"}})
	if json.Unmarshal(b, &play); len(play.MediaSources) != 1 || !play.MediaSources[0].SupportsDirectPlay {
		t.Fatalf("%s", b)
	}
	src := play.MediaSources[0]
	at := "/Videos/" + sea.ID + "/stream?static=true&container=mkv&mediaSourceId=" + src.ID
	stranger.is(401, "GET", at, nil)
	stranger.is(401, "GET", at+"&tag="+src.ETag[:len(src.ETag)-2]+"xx", nil)
	code, h, b := stranger.ask("GET", at+"&tag="+src.ETag, nil, "Range", "bytes=4-9")
	if code != 206 || string(b) != aFilm[4:10] || h.Get("Content-Type") != "video/x-matroska" {
		t.Fatalf("%d %v %s", code, h, b)
	}
	stranger.is(401, "GET", "/Items?tag="+src.ETag, nil) // it opens nothing else
	sub := src.MediaStreams[len(src.MediaStreams)-1]
	if sub.Type != "Subtitle" || !sub.IsExternal || sub.Language != "por" || sub.Index != len(src.MediaStreams)-1 || sub.DeliveryMethod != "External" {
		t.Fatalf("%+v", sub)
	}
	if code, _, b := stranger.ask("GET", sub.DeliveryURL, nil); code != 200 || !strings.Contains(string(b), "Olá, manhã") {
		t.Fatalf("%d %s", code, b)
	}
	if _, err := exec.LookPath("ffmpeg"); err == nil {
		for _, p := range []string{"/Items/" + sea.ID + "/Images/Primary?maxWidth=300&tag=" + sea.ImageTags["Primary"], "/Items/" + sea.ID + "/Images/Backdrop/0?tag=" + sea.BackdropImageTags[0]} {
			if code, h, _ := stranger.ask("GET", p, nil); code != 200 || h.Get("Content-Type") != "image/jpeg" {
				t.Fatalf("%s: %d", p, code)
			}
		}
	}
	stranger.is(401, "GET", "/Items/"+sea.ID+"/Images/Primary", nil)

	// One that can't play it as it is, is told there is no other way.
	_, _, b = m.rita.ask("POST", "/Items/"+sea.ID+"/PlaybackInfo", map[string]any{"EnableDirectPlay": false})
	if json.Unmarshal(b, &play); play.MediaSources[0].SupportsDirectPlay {
		t.Fatalf("%s", b)
	}

	// How it shows its lists is kept, each person's own.
	var prefs struct{ SortBy string }
	m.rita.is(204, "POST", "/DisplayPreferences/x?client=tv", map[string]any{"SortBy": "DateCreated"})
	if m.rita.get("/DisplayPreferences/x?client=tv", &prefs); prefs.SortBy != "DateCreated" {
		t.Fatal(prefs)
	}
	if m.bia.get("/DisplayPreferences/x?client=tv", &prefs); prefs.SortBy != "SortName" {
		t.Fatal(prefs)
	}

	// What it doesn't know is told to an admin; not what strangers ask.
	m.rita.is(404, "GET", "/Artists/"+sea.ID+"/Something", nil)
	stranger.is(404, "GET", "/Wp-Admin", nil)
	if b := m.admin.ok("GET", "/api/m/movies/admin/unknown", nil, 200); !strings.Contains(string(b), `[{"what":"GET /artists/{id}/something","times":1}]`) {
		t.Fatalf("%s", b)
	}
}

func TestMoviesPlace(t *testing.T) {
	m := newMovies(t)
	sea := m.rita.films("searchTerm=mar").Items[0]
	if _, err := m.s.DB.Exec(`UPDATE movies_films SET seconds = 6000`); err != nil {
		t.Fatal(err)
	}
	at := func(s int64) map[string]any {
		return map[string]any{"ItemId": sea.ID[:8] + "-" + sea.ID[8:12] + "-" + sea.ID[12:16] + "-" + sea.ID[16:20] + "-" + sea.ID[20:], "PositionTicks": s * 10_000_000, "PlayMethod": "DirectPlay"}
	}
	going := func(a tv) string {
		var x tFilms
		a.get("/UserItems/Resume?mediaTypes=Video", &x)
		return x.names()
	}
	m.rita.is(204, "POST", "/Sessions/Playing", at(0))
	if got := going(m.rita); got != "" {
		t.Fatal(got)
	}
	m.rita.is(204, "POST", "/Sessions/Playing/Stopped", at(30)) // only looked in
	if got := going(m.rita); got != "" {
		t.Fatal(got)
	}
	m.rita.is(204, "POST", "/Sessions/Playing/Stopped", at(90)) // a minute is enough, in a long film too
	if got := going(m.rita); got != "O Mar" {
		t.Fatal(got)
	}
	m.rita.is(204, "POST", "/Sessions/Playing/Progress", at(1200))
	if got := going(m.rita); got != "O Mar" {
		t.Fatal(got)
	}
	if f := m.rita.films("ids=" + sea.ID).Items[0]; f.UserData.PlaybackPositionTicks != 12_000_000_000 || f.RunTimeTicks != 60_000_000_000 {
		t.Fatalf("%+v", f)
	}
	if got := going(m.bia); got != "" {
		t.Fatal("another person's place:", got)
	}
	m.rita.is(204, "POST", "/Sessions/Playing/Stopped", at(5800))
	if f := m.rita.films("ids=" + sea.ID).Items[0]; !f.UserData.Played || f.UserData.PlaybackPositionTicks != 0 || f.UserData.PlayCount != 1 || going(m.rita) != "" {
		t.Fatalf("%+v", f)
	}
	var latest []tFilm
	if m.rita.get("/Items/Latest?includeItemTypes=Movie", &latest); len(latest) != 2 {
		t.Fatal(latest)
	}
	m.rita.is(200, "DELETE", "/UserPlayedItems/"+sea.ID, nil)
	m.rita.is(200, "POST", "/UserFavoriteItems/"+sea.ID, nil)
	if got := m.rita.films("filters=IsFavorite,IsUnplayed").names(); got != "O Mar" {
		t.Fatal(got)
	}

	// The place stays when the file moves, in Browsy or not.
	m.rita.is(204, "POST", "/Sessions/Playing/Stopped", at(3000))
	m.admin.ok("POST", "/api/fs/rename", map[string]string{"disk": "media", "dir": "Films", "from": "The Sea (2001)", "to": "Mar (2001)"}, 200)
	soon(t, "moved", func() bool {
		x := m.rita.films("ids=" + sea.ID)
		return len(x.Items) == 1 && x.Items[0].UserData.PlaybackPositionTicks == 30_000_000_000
	})
}

func TestMoviesAccess(t *testing.T) {
	m := newMovies(t)
	secret := m.rita.films("searchTerm=segredo").Items[0]
	if got := m.bia.films("").names(); got != "Barco|O Mar" {
		t.Fatal(got)
	}
	var views tFilms
	if m.bia.get("/UserViews", &views); views.names() != "Films|Films (TV)" {
		t.Fatal(views.names())
	}
	for _, p := range []string{"/Items/" + secret.ID, "/Items/" + secret.ID + "/PlaybackInfo", "/Videos/" + secret.ID + "/stream", "/Items/" + secret.ID + "/Images/Primary", "/Items/" + secret.ParentID} {
		m.bia.is(404, "GET", p, nil)
	}
	m.bia.is(404, "POST", "/UserPlayedItems/"+secret.ID, nil)
	m.bia.is(404, "POST", "/Sessions/Playing", map[string]any{"ItemId": secret.ID})
	if b := m.ana.ok("GET", "/api/m/movies/all", nil, 200); strings.Contains(string(b), "Segredo") {
		t.Fatalf("%s", b)
	}

	// With a name and a password: one made for an app, not the person's own.
	nobody := tv{e: m.env}
	nobody.is(401, "POST", "/Users/AuthenticateByName", map[string]string{"Username": "bia", "Pw": "bia-password-1"})
	nobody.is(401, "POST", "/Users/AuthenticateByName", map[string]string{"Username": "bia", "Pw": ""})
	nobody.is(401, "GET", "/Items", nil)
	var app struct{ Username, Password string }
	json.Unmarshal(m.ana.ok("POST", "/api/m/movies/apps", map[string]string{"name": "tablet"}, 200), &app)
	nobody.is(401, "POST", "/Users/AuthenticateByName", map[string]string{"Username": "rita", "Pw": app.Password})
	nobody.is(200, "POST", "/Users/AuthenticateByName", map[string]string{"Username": app.Username, "Pw": app.Password})

	// Disconnected, the TV gets nothing more; nor does a ticket it had.
	barco := m.bia.films("searchTerm=barco&fields=MediaSources").Items[0]
	at := "/Videos/" + barco.ID + "/stream?tag=" + barco.MediaSources[0].ETag
	nobody.is(200, "GET", at, nil)
	var list []struct {
		ID   int64
		Name string
	}
	json.Unmarshal(m.ana.ok("GET", "/api/me/app-passwords", nil, 200), &list)
	for _, p := range list {
		if strings.HasPrefix(p.Name, "Sala TV") {
			m.ana.ok("DELETE", fmt.Sprintf("/api/me/app-passwords/%d", p.ID), nil, 200)
		}
	}
	m.bia.is(401, "GET", "/Items", nil)
	nobody.is(401, "GET", at, nil)
}

// Swiftfin, on an iPhone: its own way to say who it is, and what it asks.
func TestMoviesSwiftfin(t *testing.T) {
	m := newMovies(t)
	var q struct{ Secret, Code, DeviceName string }
	a := tv{e: m.env, bare: true}
	_, _, b := a.ask("POST", "/QuickConnect/Initiate", nil)
	if json.Unmarshal(b, &q); q.DeviceName != "iPhone (Ana)" {
		t.Fatalf("%s", b)
	}
	m.admin.ok("POST", "/api/m/movies/code/connect", map[string]string{"code": q.Code}, 200)
	var in struct {
		AccessToken string
		User        struct{ ID string }
	}
	_, _, b = a.ask("POST", "/Users/AuthenticateWithQuickConnect", map[string]string{"Secret": q.Secret})
	if json.Unmarshal(b, &in); in.AccessToken == "" {
		t.Fatalf("%s", b)
	}
	a.token = in.AccessToken
	var me struct{ ID string }
	if a.get("/Users/"+in.User.ID, &me); me.ID != in.User.ID {
		t.Fatal(me)
	}
	if x := a.films("sortBy=Name&sortOrder=Ascending&startIndex=0&limit=50&enableUserData=true"); x.TotalRecordCount != 3 {
		t.Fatalf("%+v", x)
	}
	var f struct {
		Genres, OfficialRatings []string
		Years                   []int
	}
	if a.get("/Items/Filters?includeItemTypes=Movie", &f); len(f.Years) == 0 || len(f.Genres) == 0 || len(f.OfficialRatings) != 1 {
		t.Fatalf("%+v", f)
	}
	if x := a.films("officialRatings=" + url.QueryEscape(f.OfficialRatings[0])); x.TotalRecordCount != 1 {
		t.Fatalf("%+v", x)
	}
	var f2 struct{ Genres []struct{ Name, ID string } }
	if a.get("/Items/Filters2?recursive=true", &f2); len(f2.Genres) != len(f.Genres) || f2.Genres[0].ID == "" {
		t.Fatalf("%+v", f2)
	}
	for _, p := range []string{"/Persons?limit=20", "/Studios"} {
		var none tFilms
		if a.get(p, &none); none.TotalRecordCount != 0 {
			t.Fatal(p, none)
		}
	}
	if st, _, b := a.ask("GET", "/Playback/BitrateTest?size=1000000", nil); st != 200 || len(b) != 1_000_000 {
		t.Fatal(st, len(b))
	}
	a.is(400, "GET", "/Playback/BitrateTest?size=900000000", nil)
	// The film itself, by a player that sends nothing but the address.
	id := a.films("limit=1").Items[0].ID
	stranger := tv{e: m.env, bare: true}
	stranger.is(401, "GET", "/Playback/BitrateTest", nil)
	stranger.is(401, "GET", "/Videos/"+id+"/stream?static=true", nil)
	if st, _, b := stranger.ask("GET", "/Videos/"+id+"/stream?static=true&ApiKey="+a.token, nil, "Range", "bytes=0-3"); st != 206 || len(b) != 4 {
		t.Fatal(st, len(b))
	}
}

// An app that was given only Browsy's address finds its server there, and a
// browser finds Browsy.
func TestMoviesAtRoot(t *testing.T) {
	m := newMovies(t)
	a := m.rita
	a.short = true
	var info struct{ ProductName string }
	for _, p := range []string{"/System/Info/Public", "/system/info/public", "//System/Info/Public"} {
		if a.get(p, &info); info.ProductName != "Jellyfin Server" {
			t.Fatal(p, info)
		}
	}
	id := a.films("limit=1").Items[0].ID
	if st, _, b := (tv{e: m.env, short: true}).ask("GET", "/Videos/"+id+"/stream?static=true&ApiKey="+a.token, nil, "Range", "bytes=0-3"); st != 206 || len(b) != 4 {
		t.Fatal(st, len(b))
	}
	a.is(204, "POST", "/Sessions/Capabilities/Full", map[string]any{})
	a.is(404, "GET", "/Movies/Recommendations", nil)
	a.is(404, "GET", "/Users/x/y/z", nil)
	bia := tv{e: m.env, short: true}
	bia.is(401, "GET", "/Items", nil)
	if st, _, b := bia.ask("GET", "/web/", nil); st != 200 || !strings.Contains(string(b), "url=/movies") {
		t.Fatal(st, string(b))
	}
	// A login in a browser is nothing here.
	m.admin.ok("GET", "/Items", nil, 401)

	for _, p := range []string{"/", "/movies", "/movies/i/3", "/files/media/Items", "/search", "/account", "/webs"} {
		if st, _, b := bia.ask("GET", p, nil); st != 200 || string(b) != "<html>" {
			t.Fatal(p, st, string(b))
		}
	}
	bia.is(405, "POST", "/movies", nil)
	bia.is(404, "GET", "/api/items", nil)

	// Without the module there is no such server.
	e := newEnv(t)
	if _, _, b := (tv{e: e, short: true}).ask("GET", "/System/Info/Public", nil); string(b) != "<html>" {
		t.Fatal(string(b))
	}
}

// The apps that show the server's own pages get Browsy's.
func TestMoviesWebApps(t *testing.T) {
	a := newMovies(t)
	c := &http.Client{} // no login
	for _, method := range []string{"HEAD", "GET"} {
		req, _ := http.NewRequest(method, a.ts.URL+"/jellyfin/", nil)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || res.Request.URL.Path != "/jellyfin/web/" || method == "GET" && !strings.Contains(string(b), "url=/movies") {
			t.Fatalf("%s: %d at %s: %s", method, res.StatusCode, res.Request.URL, b)
		}
	}
	res, err := c.Get(a.ts.URL + "/jellyfin/web/main.browsy.bundle.js")
	if err != nil || res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/javascript") {
		t.Fatal(res, err)
	}
	res.Body.Close()
}
