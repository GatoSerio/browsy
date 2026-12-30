package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/GatoSerio/browsy/internal/modules/movies"
)

// movieDB stands in for The Movie Database.
type movieDB struct {
	mu    sync.Mutex
	asked []string
}

func (d *movieDB) times(what string) (n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.asked {
		if strings.Contains(a, what) {
			n++
		}
	}
	return n
}

const goodKey = "0123456789abcdef0123456789abcdef"

func newMovieDB(t *testing.T) *movieDB {
	d := &movieDB{}
	jpg := jpegOf(t, color.RGBA{0, 200, 0, 255})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		d.mu.Lock()
		d.asked = append(d.asked, r.URL.Path+"?"+q.Get("query")+"&"+q.Get("language"))
		d.mu.Unlock()
		if strings.HasPrefix(r.URL.Path, "/pictures/") {
			if q.Get("api_key") != "" {
				t.Error("the key went to the pictures")
			}
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte(jpg))
			return
		}
		if q.Get("api_key") != goodKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		en := q.Get("language") == "en-US"
		switch p := r.URL.Path; p {
		case "/configuration":
			fmt.Fprint(w, `{}`)
		case "/search/movie":
			fmt.Fprint(w, cmp.Or(map[string]string{
				"Barco":   `{"results":[{"id":9,"title":"Barco Dois","release_date":"2005-01-01"},{"id":5,"title":"O Barco","original_title":"Barco","release_date":"1999-05-05","overview":"x","poster_path":"/barco.jpg"}]}`,
				"Segredo": `{"results":[{"id":8,"title":"Outra Coisa","release_date":"1950-01-01"}]}`,
			}[q.Get("query")], `{}`))
		case "/movie/5":
			plot := ""
			if en {
				plot = "A boat."
			}
			fmt.Fprintf(w, `{"id":5,"title":"O Barco","release_date":"1999-05-05","overview":%q,"poster_path":"/barco.jpg","backdrop_path":"/../../etc/passwd","vote_average":7.25,"vote_count":10,"imdb_id":"tt5",
				"genres":[{"name":"Aventura"}],"release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"certification":"PG"}]},{"iso_3166_1":"PT","release_dates":[{"certification":""},{"certification":"M/12"}]}]}}`, plot)
		case "/movie/8":
			fmt.Fprint(w, `{"id":8,"title":"Outra Coisa","release_date":"1950-01-01","overview":"Escolhido.","poster_path":"/outra.jpg"}`)
		case "/search/tv":
			fmt.Fprint(w, `{"results":[{"id":77,"name":"Série","first_air_date":"2015-01-01"}]}`)
		case "/tv/77":
			name, plot := "Episódio 1", ""
			if en {
				name, plot = "The Start", "It starts."
			}
			fmt.Fprintf(w, `{"id":77,"name":"Série","first_air_date":"2015-01-01","overview":"Uma série.","poster_path":"/serie.jpg","content_ratings":{"results":[{"iso_3166_1":"US","rating":"TV-14"}]},
				"season/1":{"poster_path":"/s1.jpg","episodes":[{"episode_number":1,"name":%q,"overview":%q,"air_date":"2015-02-03","still_path":"/still.jpg"}]}}`, name, plot)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	old := movies.LookOnlineAt(movies.OnlineAt{API: srv.URL, Pictures: srv.URL + "/pictures"})
	t.Cleanup(func() { movies.LookOnlineAt(old); srv.Close() })
	return d
}

func TestMoviesOnline(t *testing.T) {
	d := newMovieDB(t)
	m := newMovies(t)
	m.ana.ok("GET", "/api/m/movies/admin/online", nil, 403)
	m.admin.ok("PUT", "/api/m/movies/admin/online", map[string]string{"key": "wrong"}, 400)
	m.admin.ok("PUT", "/api/m/movies/admin/online", map[string]string{"language": "../x"}, 400)
	if d.times("/search") != 0 {
		t.Fatal("asked without a key")
	}
	m.admin.ok("PUT", "/api/m/movies/admin/online", map[string]string{"key": goodKey, "language": "pt-PT"}, 200)
	barco := func() tFilm { return m.rita.films("searchTerm=barco").Items[0] }
	soon(t, "a description", func() bool { return barco().Overview != "" })
	b := barco()
	if b.Name != "O Barco" || b.Overview != "A boat." || b.OfficialRating != "M/12" || b.CommunityRating != 7.25 || b.ProviderIds["Imdb"] != "tt5" || len(b.BackdropImageTags) != 0 || b.Genres[0] != "Aventura" {
		t.Fatalf("%+v", b)
	}
	// What is beside the film goes first.
	soon(t, "all asked", func() bool { return d.times("/search/movie?Segredo") == 1 && d.times("/tv/77") == 3 })
	if sea := m.rita.films("searchTerm=mar").Items[0]; sea.Overview != "Água & sal." || d.times("Mar&") != 0 {
		t.Fatalf("%+v", sea)
	}
	at := "/Items/" + b.ID + "/Images/Primary?tag=" + b.ImageTags["Primary"]
	for range 2 {
		if code, h, _ := (tv{e: m.env}).ask("GET", at, nil); code != 200 || h.Get("Content-Type") != "image/jpeg" {
			t.Fatal(code, h)
		}
	}
	if n := d.times("/pictures/w500/barco.jpg"); n != 1 {
		t.Fatal("asked for the poster", n, "times")
	}

	var x tFilms
	soon(t, "the series", func() bool {
		m.rita.get("/Items?recursive=true&includeItemTypes=Episode", &x)
		return len(x.Items) == 1 && x.Items[0].Overview != ""
	})
	if e := x.Items[0]; e.Name != "The Start" || e.PremiereDate[:10] != "2015-02-03" || e.SeasonName != "Temporada 1" || e.SeriesPrimaryImageTag == "" {
		t.Fatalf("%+v", e)
	}

	// One it wasn't sure of, chosen by an admin.
	secret := m.rita.films("searchTerm=segredo").Items[0]
	if secret.Overview != "" {
		t.Fatalf("%+v", secret)
	}
	match := "/api/m/movies/admin/match/" + secret.ID
	var hits []struct{ ID, Year int }
	if json.Unmarshal(m.admin.ok("GET", match, nil, 200), &hits); len(hits) != 1 || hits[0].ID != 8 || hits[0].Year != 1950 {
		t.Fatal(hits)
	}
	m.ana.ok("PUT", match, map[string]int{"id": 8}, 403)
	m.admin.ok("PUT", match, map[string]int{"id": 8}, 200)
	soon(t, "the one chosen", func() bool { return m.rita.films("searchTerm=outra").TotalRecordCount == 1 })
	m.admin.ok("PUT", match, map[string]int{"id": 0}, 200)
	soon(t, "none", func() bool { return m.rita.films("searchTerm=segredo").TotalRecordCount == 1 })

	// The key is kept sealed, and nothing is asked twice.
	var kept string
	if m.s.DB.QueryRow(`SELECT value FROM movies_settings WHERE name = 'tmdb'`).Scan(&kept); kept == "" || strings.Contains(kept, goodKey) {
		t.Fatal(kept)
	}
	writeAt(t, filepath.Join(m.dir, "Films/Novo (2020).mkv"), []byte("new"))
	if err := m.s.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	soon(t, "the new one", func() bool { return d.times("/search/movie?Novo") == 1 })
	if d.times("/search/movie?Barco") != 1 || d.times("/search/movie?Segredo") != 2 {
		t.Fatal(d.asked)
	}
	m.admin.ok("PUT", "/api/m/movies/admin/online", map[string]string{"key": ""}, 200)
	if b := m.admin.ok("GET", "/api/m/movies/admin/online", nil, 200); !strings.Contains(string(b), `"on":false`) {
		t.Fatalf("%s", b)
	}
}
