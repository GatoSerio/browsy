package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// What was seen in a Jellyfin comes here, and takes nothing away.
func TestMoviesBring(t *testing.T) {
	m := newMovies(t)
	m.s.DB.Exec(`UPDATE movies_films SET seconds = 6000`)
	out := false
	there := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		known := strings.Contains(r.Header.Get("Authorization"), `Token="tok"`)
		switch {
		case r.URL.Path == "/base/Users/AuthenticateByName":
			var in struct{ Username, Pw string }
			if json.NewDecoder(r.Body).Decode(&in); in.Username != "bia" || in.Pw != "there" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"AccessToken":"tok","User":{"Id":"u1"}}`))
		case known && r.URL.Path == "/base/Sessions/Logout":
			out = true
		case known && r.URL.Path == "/base/Items" && r.URL.Query().Get("userId") == "u1":
			w.Write([]byte(`{"Items":[
				{"Id":"s","Type":"Series","Name":"SERIE","ProviderIds":{"Tvdb":null},"UserData":{"IsFavorite":true}},
				{"Id":"a","Type":"Movie","Name":"The Sea","ProductionYear":2001,"ProviderIds":{"Tmdb":"42"},"Path":"/films/x.mkv","UserData":{"PlaybackPositionTicks":3000000000,"PlayCount":2,"LastPlayedDate":"2024-05-01T20:00:00.1234567Z"}},
				{"Id":"b","Type":"Movie","Name":"Barco","ProductionYear":1999,"UserData":{"Played":true,"IsFavorite":true,"PlayCount":1,"LastPlayedDate":"0001-01-01T00:00:00"}},
				{"Id":"c","Type":"Movie","Name":"Segredo","ProductionYear":2010,"UserData":{"Played":true}},
				{"Id":"d","Type":"Movie","Name":"Never seen","ProductionYear":2011,"UserData":{}},
				{"Id":"e","Type":"Episode","Name":"One","SeriesId":"s","SeriesName":"SERIE","ParentIndexNumber":1,"IndexNumber":1,"UserData":{"Played":true}},
				{"Id":"f","Type":"Episode","Name":"Pilot","SeriesId":"z","SeriesName":"Other","ParentIndexNumber":1,"IndexNumber":1,"Path":"/tv/Other/S01E01.mkv","UserData":{"Played":true}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer there.Close()
	const at = "/api/m/movies/bring"
	login := func(server, password string) map[string]string {
		return map[string]string{"server": server, "username": "bia", "password": password}
	}
	server := there.URL + "/base"
	m.ana.ok("POST", at, login(server, "there"), 403) // an admin first says which
	m.admin.ok("POST", at, login("ftp://x", "there"), 400)
	m.admin.ok("POST", at, login(server, "wrong"), 502)
	m.admin.ok("POST", at, login(there.URL, "there"), 502)
	m.admin.ok("POST", at, login(server+"/web/#/home", "there"), 200)
	m.ana.ok("POST", at+"/save", nil, 409)

	var plan struct{ Seen, Episodes, Going, Favorites, Missing int }
	json.Unmarshal(m.ana.ok("POST", at, login("http://elsewhere", "there"), 200), &plan)
	if plan.Seen != 1 || plan.Episodes != 1 || plan.Going != 1 || plan.Favorites != 2 || plan.Missing != 2 || !out { // the secret film is as if it weren't here
		t.Fatalf("%+v %v", plan, out)
	}
	marks := func() (s string) {
		if err := m.s.DB.QueryRow(`SELECT group_concat(x, ' ') FROM (SELECT f.title || ':' || k.seen || ':' || CAST(k.position AS INTEGER) || ':' || k.plays || ':' || k.favorite x
			FROM movies_marks k JOIN movies_films f ON f.id = k.film_id WHERE k.user_id = 2 ORDER BY f.path)`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	m.ana.ok("POST", at+"/save", nil, 200)
	got := marks()
	if !strings.Contains(got, "Barco:1:0:1:1") || !strings.Contains(got, "O Mar:0:300:2:0") || strings.Contains(got, "Segredo") || strings.Count(got, ":1:0:1:") != 2 {
		t.Fatal(got)
	}
	// Again brings nothing, and what is newer here stays.
	m.s.DB.Exec(`UPDATE movies_marks SET position = 900, played = ? WHERE position = 300`, time.Now().Unix())
	json.Unmarshal(m.ana.ok("POST", at, login("", "there"), 200), &plan)
	if plan.Seen+plan.Episodes+plan.Going+plan.Favorites != 0 {
		t.Fatalf("%+v", plan)
	}
	m.ana.ok("POST", at+"/save", nil, 200)
	if again := marks(); again != strings.Replace(got, ":300:", ":900:", 1) {
		t.Fatal(again)
	}
}
