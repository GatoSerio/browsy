package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/modules/movies"
	"github.com/GatoSerio/browsy/internal/push"
)

const moviesAt = "/api/m/movies"

// read asks for one thing and reads the answer.
func read[T any](c *client, at string) (v T) {
	c.e.t.Helper()
	b := c.ok("GET", moviesAt+at, nil, 200)
	if err := json.Unmarshal(b, &v); err != nil {
		c.e.t.Fatal(err, string(b))
	}
	return v
}

type mCard struct {
	ID, Kind, Title, What, Path, Picture string
	Season, Episode, Without, Of, By     int
	Size                                 int64
	Missing                              []struct {
		Season, All int
		Episodes    []int
	}
	Copies []mCard
	Want   bool
}

func (m *moviesEnv) add(files ...string) {
	m.t.Helper()
	for _, p := range files {
		writeAt(m.t, filepath.Join(m.dir, p), []byte("film "+p))
	}
	m.scan()
}

func (m *moviesEnv) scan() {
	m.t.Helper()
	if err := m.s.Index.ScanDisk(context.Background(), "media"); err != nil {
		m.t.Fatal(err)
	}
}

func (m *moviesEnv) count(q string, args ...any) (n int) {
	m.t.Helper()
	if err := m.s.DB.QueryRow(q, args...).Scan(&n); err != nil {
		m.t.Fatal(err)
	}
	return n
}

func (m *moviesEnv) idOf(path string) string {
	m.t.Helper()
	var id string
	if err := m.s.DB.QueryRow(`SELECT uid FROM movies_films WHERE path = ?`, path).Scan(&id); err != nil {
		m.t.Fatal(path, err)
	}
	return id
}

func (m *moviesEnv) isThere(p string) bool {
	_, err := os.Stat(filepath.Join(m.dir, p))
	return err == nil
}

func TestMoviesPeople(t *testing.T) {
	d := newMovieDB(t)
	m := newMovies(t)
	m.admin.ok("PUT", moviesAt+"/admin/online", map[string]string{"key": goodKey, "language": "pt-PT"}, 200)
	soon(t, "all asked", func() bool {
		return m.count(`SELECT count(*) FROM movies_online`) == 4 && m.count(`SELECT count(*) FROM movies_films WHERE beside = ''`) == 0
	})

	type item struct {
		People []struct {
			ID                       int
			Name, Job, Role, Picture string
		}
		Trailer, Released string
		Studios           []string
		Links             map[string]string
		Set               struct {
			ID    int
			Films []mCard
		}
		Coming struct {
			Season int
			Aired  string
		}
		Follow  bool
		Seasons []struct {
			Season, Count int
			Away          []struct {
				Episode      int
				Title, Aired string
			}
		}
	}
	boat := read[item](m.ana, "/item/"+m.idOf("Films/Barco (1999).mp4"))
	if len(boat.People) != 3 || boat.People[0].Job != "Director" || boat.People[1].Role != "Capitã" || boat.People[1].Picture == "" || boat.People[2].Picture != "" {
		t.Fatalf("%+v", boat.People)
	}
	if boat.Trailer != "trailer22" || boat.Released != "1999-05-05" || boat.Links["imdb"] != "tt5" || boat.Links["tmdb"] != "movie/5" || boat.Studios[0] != "Tejo Filmes" || boat.Set.ID != 3 || len(boat.Set.Films) != 1 {
		t.Fatalf("%+v", boat)
	}
	if more := read[[]struct{ Title string }](m.ana, "/sets/3/more"); len(more) != 1 || more[0].Title != "Barco Três" {
		t.Fatalf("%+v", more)
	}

	// Someone: what is here, and only when asked for, the rest.
	type who struct {
		Name string
		Here []struct {
			mCard
			As []struct{ Job, Role string }
		}
	}
	ines := read[who](m.ana, "/person/11")
	if ines.Name != "Inês Rio" || len(ines.Here) != 1 || len(ines.Here[0].As) != 2 || d.times("/person/") != 0 {
		t.Fatalf("%+v", ines)
	}
	type more struct {
		Bio, Born string
		Films     []struct{ Title, Role, Poster string }
	}
	for range 2 {
		if x := read[more](m.ana, "/person/11/more"); x.Bio != "Filma o mar." || x.Born != "1970-02-03" || len(x.Films) != 2 || x.Films[0].Title != "Muito Visto" || x.Films[0].Role != "Ela" {
			t.Fatalf("%+v", x)
		}
	}
	if d.times("/person/11") != 1 {
		t.Fatal("asked again")
	}
	m.ana.ok("GET", moviesAt+"/person/11/picture", nil, 200)
	m.ana.ok("GET", moviesAt+"/poster/muito.jpg", nil, 200)
	m.ana.ok("GET", moviesAt+"/poster/another.jpg", nil, 404)
	if ze := read[who](m.ana, "/person/12"); len(ze.Here) != 2 {
		t.Fatalf("%+v", ze)
	}
	m.admin.ok("PUT", "/api/admin/grants", map[string]any{"userId": 2, "disk": "media", "path": "Films", "access": "none"}, 200)
	m.ana.ok("GET", moviesAt+"/person/11", nil, 404)
	m.ana.ok("GET", moviesAt+"/person/11/picture", nil, 404)
	m.ana.ok("GET", moviesAt+"/sets/3/more", nil, 404)

	// The series: what is missing, and what is to come.
	var uid string
	m.s.DB.QueryRow(`SELECT uid FROM movies_shows`).Scan(&uid)
	s := read[item](m.admin, "/item/"+uid)
	if s.Coming.Season != 3 || s.Coming.Aired != "2099-01-02" || s.Follow || len(s.Seasons) != 3 || s.People[0].Job != "Creator" {
		t.Fatalf("%+v", s)
	}
	if a := s.Seasons[0].Away; len(a) != 2 || a[0].Title != "Falta" || a[1].Aired != "2099-02-10" || s.Seasons[1].Count != 8 {
		t.Fatalf("%+v", s.Seasons)
	}
	m.admin.ok("PUT", moviesAt+"/item/"+uid+"/favorite", map[string]bool{"on": true}, 200)
	type home struct {
		Soon, Want []mCard
	}
	if h := read[home](m.admin, "/home"); len(h.Soon) != 1 || len(h.Want) != 0 {
		t.Fatalf("%+v", h)
	}

	// The same for the TV.
	var x struct {
		People []struct {
			ID, Name, Type, Role, PrimaryImageTag string
		}
		Studios        []struct{ Name string }
		RemoteTrailers []struct{ URL string }
	}
	m.rita.get("/Items/"+m.idOf("Films/Barco (1999).mp4"), &x)
	if len(x.People) != 3 || x.People[1].Type != "Actor" || x.People[1].Role != "Capitã" || len(x.Studios) != 1 || !strings.HasSuffix(x.RemoteTrailers[0].URL, "trailer22") {
		t.Fatalf("%+v", x)
	}
	var p struct{ Name, Type string }
	if m.rita.get("/Items/"+x.People[1].ID, &p); p.Name != "Inês Rio" || p.Type != "Person" {
		t.Fatalf("%+v", p)
	}
	if code, _, _ := (tv{e: m.env}).ask("GET", "/Items/"+x.People[1].ID+"/Images/Primary?tag="+x.People[1].PrimaryImageTag, nil); code != 200 {
		t.Fatal(code)
	}
	var in tFilms
	m.rita.get("/Items?recursive=true&includeItemTypes=Movie,Series,Episode&personIds="+x.People[2].ID, &in)
	if in.TotalRecordCount != 2 {
		t.Fatalf("%+v", in)
	}
	if m.rita.get("/Persons?searchTerm=ines", &in); in.names() != "Inês Rio" {
		t.Fatal(in.names())
	}
}

func TestMoviesTidy(t *testing.T) {
	newMovieDB(t)
	m := newMovies(t)
	m.ana.ok("GET", moviesAt+"/admin/tidy", nil, 403)
	m.admin.ok("PUT", moviesAt+"/admin/online", map[string]string{"key": goodKey, "language": "pt-PT"}, 200)
	soon(t, "all asked", func() bool {
		return m.count(`SELECT count(*) FROM movies_online`) == 4 && m.count(`SELECT count(*) FROM movies_films WHERE beside = ''`) == 0
	})

	type list struct {
		All []mCard
		Of  int
	}
	of := func(lack string) []mCard { return read[list](m.admin, "/admin/tidy/"+lack+"?lang=pt").All }
	if l := of("found"); len(l) != 2 || l[1].Title != "Segredo" || l[0].Title != "O Mar" || l[0].Path != "media/Films/The Sea (2001)/The.Sea.2001.1080p.mkv" {
		t.Fatalf("%+v", l)
	}
	if l := of("episodes"); len(l) != 1 || len(l[0].Missing) != 2 || l[0].Missing[0].Episodes[0] != 2 || len(l[0].Missing[0].Episodes) != 1 || l[0].Missing[1].All != 8 {
		t.Fatalf("%+v", l)
	}
	if n := read[map[string]int](m.admin, "/admin/tidy?lang=pt"); n["found"] != 2 || n["episodes"] != 1 || n["one"] != 0 {
		t.Fatal(n)
	}
	m.admin.ok("POST", moviesAt+"/admin/fine", map[string]string{"what": of("episodes")[0].What}, 200)
	if l := of("episodes"); len(l) != 0 {
		t.Fatalf("%+v", l)
	}
	m.admin.ok("POST", moviesAt+"/admin/fine", map[string]string{"what": "nonsense"}, 400)
	m.admin.ok("GET", moviesAt+"/admin/tidy/nonsense", nil, 404)

	// The same film twice: the one that stays takes what people did with the other.
	m.add("Films/Barco 1999 720p.mkv", "Films/Barco 1999 720p.pt.srt", "Films/Barco 1999 720p-poster.jpg", "Films/Barco 1999 720p.2.mkv")
	soon(t, "the copies", func() bool { l := of("one"); return len(l) == 1 && len(l[0].Copies) == 3 })
	gone, stays := m.idOf("Films/Barco 1999 720p.mkv"), m.idOf("Films/Barco (1999).mp4")
	m.ana.ok("PUT", moviesAt+"/item/"+gone+"/favorite", map[string]bool{"on": true}, 200)
	m.ana.ok("PUT", moviesAt+"/item/"+gone+"/seen", map[string]bool{"on": true}, 200)
	m.ana.ok("POST", moviesAt+"/admin/copies", map[string]string{"keep": stays}, 403)
	m.admin.ok("POST", moviesAt+"/admin/copies", map[string]string{"keep": stays}, 200)
	if m.isThere("Films/Barco 1999 720p.mkv") || m.isThere("Films/Barco 1999 720p.pt.srt") || m.isThere("Films/Barco 1999 720p-poster.jpg") || !m.isThere("Films/Barco (1999).mp4") {
		t.Fatal("the wrong files went")
	}
	if n := m.count(`SELECT count(*) FROM movies_marks m JOIN movies_films f ON f.id = m.film_id WHERE f.uid = ? AND m.user_id = 2 AND m.seen AND m.favorite`, stays); n != 1 {
		t.Fatal("the marks were lost")
	}
	soon(t, "one", func() bool { return len(of("one")) == 0 })
}

func TestMoviesClean(t *testing.T) {
	m := newMovies(t)
	m.add("Films/Série/tvshow.nfo", "Films/Série/poster.jpg", "Films/Dois (2002)/Dois.mkv", "Films/Dois (2002)/Dois.pt.srt", "Films/Dois (2002)/fanart.jpg", "Films/Dois (2002)/notes.txt",
		"Films/Tres (2003)/Tres.mkv", "Films/Tres (2003)/poster.jpg", "Films/Quatro (2004).mkv")
	soon(t, "all here", func() bool { return m.count(`SELECT count(*) FROM movies_films WHERE missing_since IS NULL`) == 7 }) // and read
	mark := func(c *client, p, what string, on bool) {
		t.Helper()
		c.ok("PUT", moviesAt+"/item/"+m.idOf(p)+"/"+what, map[string]bool{"on": on}, 200)
	}
	const (
		two, three, four = "Films/Dois (2002)/Dois.mkv", "Films/Tres (2003)/Tres.mkv", "Films/Quatro (2004).mkv"
		episode          = "Films/Série/Série S01E01.mkv"
	)
	type clean struct {
		Films []mCard
		Kept  map[string]int
	}
	list := func() clean { return read[clean](m.admin, "/admin/clean?days=7") }
	if l := list(); len(l.Films) != 0 {
		t.Fatalf("%+v", l)
	}
	for _, p := range []string{two, three, four, episode} {
		mark(m.admin, p, "seen", true)
	}
	if l := list(); len(l.Films) != 4 || l.Films[0].By != 1 {
		t.Fatalf("%+v", l)
	}
	// What keeps one: a lock, somebody's favourite, someone who means to see it, or is seeing it.
	m.ana.ok("PUT", moviesAt+"/admin/item/"+m.idOf(three)+"/lock", map[string]bool{"on": true}, 403)
	m.admin.ok("PUT", moviesAt+"/admin/item/"+m.idOf(three)+"/lock", map[string]bool{"on": true}, 200)
	mark(m.ana, four, "favorite", true)
	if l := list(); len(l.Films) != 2 || l.Kept["locked"] != 1 || l.Kept["favorite"] != 1 {
		t.Fatalf("%+v", l)
	}
	mark(m.ana, two, "want", true)
	if l := list(); len(l.Films) != 1 || l.Kept["want"] != 1 {
		t.Fatalf("%+v", l)
	}
	type home struct{ Want []mCard }
	if h := read[home](m.ana, "/home"); len(h.Want) != 1 {
		t.Fatalf("%+v", h)
	}
	mark(m.ana, two, "seen", true) // which ends that
	m.ana.ok("POST", moviesAt+"/admin/clean", map[string]any{"ids": []string{m.idOf(two)}}, 403)
	m.admin.ok("POST", moviesAt+"/admin/clean?days=7", map[string]any{"ids": []string{m.idOf(two), m.idOf(three), m.idOf(four), m.idOf(episode)}}, 200)
	if failed := m.admin.moviesWorked("clean"); len(failed) != 0 {
		t.Fatal(failed)
	}
	for p, want := range map[string]bool{two: false, "Films/Dois (2002)/Dois.pt.srt": false, "Films/Dois (2002)/fanart.jpg": false, "Films/Dois (2002)/notes.txt": true, "Films/Série": false,
		three: true, "Films/Tres (2003)/poster.jpg": true, four: true} {
		if m.isThere(p) != want {
			t.Errorf("%s: there %v", p, !want)
		}
	}
	// An episode someone else in the middle of the series didn't get to yet.
	m.add("Films/Outra/Outra S01E01.mkv", "Films/Outra/Outra S01E02.mkv")
	soon(t, "the episodes", func() bool { return m.count(`SELECT count(*) FROM movies_films WHERE path LIKE 'Films/Outra%' AND missing_since IS NULL`) == 2 })
	mark(m.ana, "Films/Outra/Outra S01E01.mkv", "seen", true)
	mark(m.admin, "Films/Outra/Outra S01E01.mkv", "seen", true)
	mark(m.admin, "Films/Outra/Outra S01E02.mkv", "seen", true)
	if l := list(); len(l.Films) != 1 || l.Films[0].Episode != 1 || l.Kept["waiting"] != 1 {
		t.Fatalf("%+v", l)
	}
}

func TestMoviesNotices(t *testing.T) {
	was := movies.TellAfter
	movies.TellAfter = 1500 * time.Millisecond
	t.Cleanup(func() { movies.TellAfter = was })
	var knocks atomic.Int32
	status := http.StatusCreated
	maker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
			t.Error(r.Header)
		}
		knocks.Add(1)
		w.WriteHeader(status)
	}))
	defer maker.Close()
	allowed := push.Allowed
	push.Allowed = func(at string) bool { return strings.HasPrefix(at, maker.URL) }
	t.Cleanup(func() { push.Allowed = allowed })

	m := newMovies(t)
	device := func(at string) map[string]any {
		return map[string]any{"endpoint": at, "keys": map[string]string{"p256dh": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "auth": "BTBZMqHH6r4Tts7J_aSIgg"}}
	}
	m.ana.ok("PUT", "/api/me/push", device("https://192.168.1.1/x"), 400)
	m.ana.ok("PUT", "/api/me/push", device(maker.URL+"/ana"), 200)
	m.admin.ok("PUT", "/api/me/push", device(maker.URL+"/rita"), 200)
	m.ana.ok("PUT", moviesAt+"/notices", map[string]any{"episodes": true, "lang": "pt"}, 200)
	m.admin.ok("PUT", moviesAt+"/notices", map[string]any{"episodes": true, "lang": "pt"}, 200)
	time.Sleep(2 * time.Second)
	if knocks.Load() != 0 {
		t.Fatal("told of what was here already")
	}
	// Ana watches the series, Rita doesn't.
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf("Films/Série/Série S01E01.mkv")+"/seen", map[string]bool{"on": true}, 200)
	m.add("Films/Série/Série S01E02.mkv", "Films/Série/Série S01E03.mkv", "Films/Série/Série S01E01 2160p.mkv", "Films/Cinco (2005).mkv")
	soon(t, "a notice", func() bool { return knocks.Load() == 1 })
	time.Sleep(2 * time.Second)
	if knocks.Load() != 1 {
		t.Fatal("told", knocks.Load(), "times")
	}
	// Not after they said no, nor to a device that is gone.
	var show string
	m.s.DB.QueryRow(`SELECT uid FROM movies_shows`).Scan(&show)
	m.ana.ok("PUT", moviesAt+"/item/"+show+"/follow", map[string]bool{"on": false}, 200)
	m.admin.ok("PUT", moviesAt+"/item/"+show+"/follow", map[string]bool{"on": true}, 200)
	status = http.StatusGone
	m.add("Films/Série/Série S01E04.mkv")
	soon(t, "the second", func() bool { return knocks.Load() == 2 && m.count(`SELECT count(*) FROM push_devices`) == 1 })
	m.ana.ok("POST", "/api/auth/logout", nil, 200)
	if n := m.count(`SELECT count(*) FROM push_devices`); n != 0 {
		t.Fatal("still there after the logout")
	}
}

func (c *client) moviesWorked(kind string) map[string]string {
	c.e.t.Helper()
	return c.workedIn("movies", moviesAt+"/admin/work", kind)
}
