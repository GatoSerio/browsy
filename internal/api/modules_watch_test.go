package api

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GatoSerio/browsy/internal/modules/movies"
	"github.com/GatoSerio/browsy/internal/push"
)

const (
	seaFile  = "Films/The Sea (2001)/The.Sea.2001.1080p.mkv"
	boatFile = "Films/Barco (1999).mp4"
	oneFile  = "Films/Série/Série S01E01.mkv"
	secret   = "Private/Segredo (2010).mkv"
)

// old says a file wasn't changed just now.
func (m *moviesEnv) old(files ...string) {
	m.t.Helper()
	at := time.Now().Add(-time.Hour)
	for _, p := range files {
		if err := os.Chtimes(filepath.Join(m.dir, p), at, at); err != nil {
			m.t.Fatal(err)
		}
	}
	m.scan()
}

// long gives every film a length, once ffprobe said it has none.
func (m *moviesEnv) long() {
	m.t.Helper()
	if _, err := exec.LookPath("ffprobe"); err == nil {
		soon(m.t, "all read", func() bool { return m.count(`SELECT count(*) FROM movies_films WHERE probed = 0`) == 0 })
	}
	m.s.DB.Exec(`UPDATE movies_films SET seconds = 6000`)
}

// Stars, when things were seen, and the year.
func TestMoviesDiary(t *testing.T) {
	m := newMovies(t)
	m.long()
	sea, one := moviesAt+"/item/"+m.idOf(seaFile), moviesAt+"/item/"+m.idOf(oneFile)
	m.ana.ok("PUT", sea+"/stars", map[string]int{"stars": 11}, 400)
	m.ana.ok("PUT", sea+"/stars", map[string]int{"stars": 9}, 200)
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(secret)+"/stars", map[string]int{"stars": 9}, 404)

	// To the end: once, however many times it says so.
	for range 2 {
		m.ana.ok("PUT", sea+"/place", map[string]any{"at": 5990, "done": true}, 200)
	}
	type day struct{ ID, At int64 }
	days := read[[]day](m.ana, "/item/"+m.idOf(seaFile)+"/diary")
	if len(days) != 1 || time.Now().Unix()-days[0].At > 60 {
		t.Fatalf("%+v", days)
	}
	// By hand says nothing of when.
	m.ana.ok("PUT", one+"/seen", map[string]bool{"on": true}, 200)
	if d := read[[]day](m.ana, "/item/"+m.idOf(oneFile)+"/diary"); len(d) != 0 {
		t.Fatal(d)
	}
	m.ana.ok("POST", sea+"/diary", map[string]string{"day": "2099-01-01"}, 400)
	m.ana.ok("POST", sea+"/diary?zone=Europe/Lisbon", map[string]string{"day": "2020-03-04"}, 200)
	m.ana.ok("POST", one+"/diary?zone=Europe/Lisbon", map[string]string{"day": "2020-03-05"}, 200)

	type year struct {
		Year  int
		Years []int
		Films []struct {
			ID         int64
			Title, Day string
			Stars      int
			Again      bool
			Film       mCard
		}
		FilmsBy, EpisodesBy []int
		Seconds             []float64
		Days                int
		Shows               []struct {
			Title, ID string
			Episodes  int
		}
	}
	y := read[year](m.ana, "/year?year=2020&zone=Europe/Lisbon")
	if len(y.Films) != 1 || y.Films[0].Title != "O Mar" || y.Films[0].Day != "2020-03-04" || y.Films[0].Stars != 9 || y.Films[0].Film.ID == "" || y.FilmsBy[2] != 1 || y.EpisodesBy[2] != 1 ||
		y.Seconds[2] != 12000 || y.Days != 2 || len(y.Shows) != 1 || y.Shows[0].Title != "Série" || y.Shows[0].ID == "" || len(y.Years) != 2 {
		t.Fatalf("%+v", y)
	}
	if now := read[year](m.ana, "/year"); len(now.Films) != 1 || !now.Films[0].Again {
		t.Fatalf("%+v", now)
	}
	row := fmt.Sprint(moviesAt, "/diary/", y.Films[0].ID)
	m.admin.ok("PUT", row, map[string]string{"day": "2020-03-06"}, 404) // it isn't theirs
	m.admin.ok("DELETE", row, nil, 404)
	m.ana.ok("PUT", row+"?zone=Europe/Lisbon", map[string]string{"day": "2021-01-01"}, 200)
	if y := read[year](m.ana, "/year?year=2021&zone=Europe/Lisbon"); len(y.Films) != 1 || y.Films[0].Day != "2021-01-01" {
		t.Fatalf("%+v", y)
	}
	m.ana.ok("DELETE", row, nil, 200)

	// The film goes, and the year stays.
	os.RemoveAll(filepath.Join(m.dir, "Films/The Sea (2001)"))
	m.scan()
	m.s.DB.Exec(`DELETE FROM movies_films WHERE path = ?`, seaFile)
	if y := read[year](m.ana, "/year"); len(y.Films) != 1 || y.Films[0].Film.ID != "" || y.Films[0].Stars != 9 {
		t.Fatalf("%+v", y)
	}
	// Seen without a connection, and told of afterwards.
	then := time.Now().Add(-48 * time.Hour).Unix()
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(boatFile)+"/place", map[string]any{"at": 5990, "done": true, "when": then}, 200)
	if d := read[[]day](m.ana, "/item/"+m.idOf(boatFile)+"/diary"); len(d) != 1 || d[0].At != then {
		t.Fatalf("%+v, not %d", d, then)
	}
}

const someWords = "1\n00:00:01,000 --> 00:00:02,000\nOlá\n"

// Subtitles from a file, and from OpenSubtitles.
func TestMoviesSubtitles(t *testing.T) {
	var asked []string
	var login, taken, downloads int
	left := 5
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file.srt" {
			if r.Header.Get("Api-Key") != "" || r.Header.Get("Authorization") != "" {
				t.Error("the key went with the file")
			}
			io.WriteString(w, someWords)
			return
		}
		if r.Header.Get("Api-Key") != "good" {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/infos/languages":
			io.WriteString(w, `{"data":[]}`)
		case "/login":
			var in struct{ Username, Password string }
			if json.NewDecoder(r.Body).Decode(&in); in.Password != "pass" {
				w.WriteHeader(401)
				return
			}
			login++
			fmt.Fprintf(w, `{"token":"tok%d"}`, login)
		case "/subtitles":
			asked = append(asked, r.URL.RawQuery)
			io.WriteString(w, `{"data":[
				{"attributes":{"language":"en","download_count":900,"release":"Other","files":[{"file_id":1,"file_name":"x.srt"}]}},
				{"attributes":{"language":"pt-PT","download_count":3,"moviehash_match":true,"release":"The.Sea","uploader":{"name":"Zé"},"files":[{"file_id":2,"file_name":"y.srt"}]}},
				{"attributes":{"language":"pt-PT","download_count":7000,"ai_translated":true,"files":[{"file_id":3,"file_name":"z.srt"}]}},
				{"attributes":{"language":"en","files":[{"file_id":4},{"file_id":5}]}}]}`)
		case "/download":
			downloads++
			if r.Header.Get("Authorization") != fmt.Sprintf("Bearer tok%d", 2) { // the first one ran out
				w.WriteHeader(401)
				return
			}
			if left == 0 {
				w.WriteHeader(406)
				return
			}
			left--
			taken++
			fmt.Fprintf(w, `{"link":%q,"remaining":%d}`, srv.URL+"/file.srt", left)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	old := movies.LookForWordsAt(srv.URL)
	t.Cleanup(func() { movies.LookForWordsAt(old) })

	m := newMovies(t)
	at := moviesAt + "/item/" + m.idOf(boatFile)
	m.ana.ok("POST", at+"/words/file?lang=pt-PT", []byte(someWords), 400) // Ana only reads
	m.admin.ok("POST", at+"/words/file?lang=pt-PT", []byte("no such thing"), 400)
	m.admin.ok("POST", at+"/words/file?lang=xx", []byte(someWords), 400)
	m.admin.ok("POST", at+"/words/file?lang=..", []byte(someWords), 400)
	m.admin.ok("POST", at+"/words/file?lang=pt-PT", []byte(someWords), 200)
	m.admin.ok("POST", at+"/words/file?lang=pt-PT", []byte(someWords), 200) // and never replaces
	m.admin.ok("POST", at+"/words/file?lang=en&forced=1&deaf=1", []byte("WEBVTT\n\n00:01.000 --> 00:02.000\nHi\n"), 200)
	for _, p := range []string{"Films/Barco (1999).pt-PT.srt", "Films/Barco (1999).pt-PT.2.srt", "Films/Barco (1999).en.forced.sdh.vtt"} {
		if !m.isThere(p) {
			t.Error(p, "isn't there")
		}
	}
	if n := m.count(`SELECT json_array_length(subs) FROM movies_films WHERE path = ?`, boatFile); n != 3 {
		t.Fatal(n)
	}
	m.scan()
	if n := m.count(`SELECT json_array_length(subs) FROM movies_films WHERE path = ?`, boatFile); n != 3 {
		t.Fatal(n, "after a look")
	}
	inside := 0 // it has no streams, and those beside come after them
	m.ana.ok("DELETE", fmt.Sprint(at, "/words/", inside), nil, 400)
	m.admin.ok("DELETE", fmt.Sprint(at, "/words/", inside), nil, 200)
	if m.isThere("Films/Barco (1999).en.forced.sdh.vtt") {
		t.Fatal("still there")
	}
	m.admin.ok("DELETE", fmt.Sprint(at, "/words/", inside+2), nil, 404)

	type look struct {
		On, May bool
		Found   []struct {
			File     int64
			Lang, By string
			Same     bool
		}
	}
	if x := read[look](m.admin, "/item/"+m.idOf(boatFile)+"/words?lang=pt-PT"); x.On || !x.May {
		t.Fatalf("%+v", x)
	}
	m.ana.ok("PUT", moviesAt+"/admin/words", map[string]string{"key": "good"}, 403)
	m.admin.ok("PUT", moviesAt+"/admin/words", map[string]string{"key": "bad"}, 400)
	m.admin.ok("PUT", moviesAt+"/admin/words", map[string]string{"key": "good", "name": "rita"}, 400)
	m.admin.ok("PUT", moviesAt+"/admin/words", map[string]string{"key": "good", "name": "rita", "password": "no"}, 400)
	if b := m.admin.ok("PUT", moviesAt+"/admin/words", map[string]string{"key": "good", "name": "rita", "password": "pass"}, 200); bytes.Contains(b, []byte("pass")) || bytes.Contains(b, []byte("good")) {
		t.Fatalf("%s", b)
	}
	var kept string
	m.s.DB.QueryRow(`SELECT group_concat(value) FROM movies_settings`).Scan(&kept)
	if strings.Contains(kept, "pass") || strings.Contains(kept, "good") {
		t.Fatal(kept)
	}

	x := read[look](m.admin, "/item/"+m.idOf(boatFile)+"/words?lang=pt-PT,en")
	if len(x.Found) != 3 || x.Found[0].File != 2 || x.Found[0].Lang != "pt-PT" || x.Found[0].By != "Zé" || x.Found[2].File != 3 {
		t.Fatalf("%+v", x)
	}
	if asked[0] != "languages=en%2Cpt-pt&query=barco&year=1999" { // too small for a hash
		t.Fatal(asked)
	}
	take := map[string]any{"file": 2, "lang": "pt-PT"}
	m.ana.ok("POST", at+"/words", take, 400)
	var got struct{ Left int }
	json.Unmarshal(m.admin.ok("POST", at+"/words", take, 200), &got)
	if got.Left != 4 || login != 2 || downloads != 2 || !m.isThere("Films/Barco (1999).pt-PT.3.srt") {
		t.Fatal(got, login, downloads)
	}
	left = 0
	if b := m.admin.ok("POST", at+"/words", take, 400); !bytes.Contains(b, []byte("today")) {
		t.Fatalf("%s", b)
	}

	// An episode goes by its series and number, and a file by its hash.
	big := make([]byte, 200<<10)
	binary.LittleEndian.PutUint64(big, 5)
	binary.LittleEndian.PutUint64(big[len(big)-8:], 7)
	writeAt(t, filepath.Join(m.dir, "Films/Série/Série S02E03.mkv"), big)
	m.scan()
	soon(t, "the episode", func() bool { return m.count(`SELECT count(*) FROM movies_films WHERE season = 2`) == 1 })
	m.s.DB.Exec(`UPDATE movies_shows SET ids = '{"Tmdb":"77"}'`)
	read[look](m.admin, "/item/"+m.idOf("Films/Série/Série S02E03.mkv")+"/words?lang=pt-PT")
	if q := asked[len(asked)-1]; q != fmt.Sprintf("episode_number=3&languages=pt-pt&moviehash=%016x&parent_tmdb_id=77&season_number=2", len(big)+12) {
		t.Fatal(q)
	}
}

// What to see: by what was liked, and by what a film has.
func TestMoviesPicks(t *testing.T) {
	m := newMovies(t)
	m.add("Films/A (2001).mkv", "Films/B (2002).mkv", "Films/C (2003).mkv", "Films/D (2004).mkv", "Films/E (2005).mkv")
	soon(t, "all here", func() bool { return m.count(`SELECT count(*) FROM movies_films`) == 9 })
	set := func(p, genres string) { m.s.DB.Exec(`UPDATE movies_films SET genres = ? WHERE path = ?`, genres, p) }
	for _, p := range []string{"A (2001)", "B (2002)", "C (2003)", "D (2004)"} {
		set("Films/"+p+".mkv", `["Drama"]`)
	}
	set("Films/E (2005).mkv", `["Terror"]`)
	set(seaFile, `["Drama"]`)
	type row struct {
		Of    mCard
		Films []mCard
	}
	if x := read[[]row](m.ana, "/because"); len(x) != 0 {
		t.Fatalf("%+v", x)
	}
	m.long()
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(seaFile)+"/place", map[string]any{"at": 5990, "done": true}, 200)
	x := read[[]row](m.ana, "/because")
	if len(x) != 1 || x[0].Of.Title != "O Mar" || len(x[0].Films) != 4 || x[0].Films[0].Title != "A" {
		t.Fatalf("%+v", x)
	}
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(seaFile)+"/stars", map[string]int{"stars": 3}, 200)
	if x := read[[]row](m.ana, "/because"); len(x) != 0 { // they didn't like it
		t.Fatalf("%+v", x)
	}
	f := read[struct {
		Of map[string]struct{ Words []string }
	}](m.ana, "/facets")
	if w := f.Of[m.idOf(seaFile)].Words; len(w) != 1 || w[0] != "por" || len(f.Of) != 8 {
		t.Fatalf("%+v", f)
	}
}

// The episodes of the series someone follows, by day.
func TestMoviesCalendar(t *testing.T) {
	newMovieDB(t)
	m := newMovies(t)
	m.admin.ok("PUT", moviesAt+"/admin/online", map[string]string{"key": goodKey, "language": "pt-PT"}, 200)
	soon(t, "all asked", func() bool {
		return m.count(`SELECT count(*) FROM movies_online`) == 4 && m.count(`SELECT count(*) FROM movies_films WHERE beside = ''`) == 0
	})
	type day struct {
		Day, Show, Title, ID string
		Season, Episode      int
		Here, Seen           bool
	}
	const at = "/calendar?from=2015-01-01&to=2015-12-31"
	if x := read[[]day](m.ana, at); len(x) != 0 {
		t.Fatalf("%+v", x)
	}
	m.ana.ok("GET", moviesAt+"/calendar?from=x&to=2015-12-31", nil, 400)
	m.ana.ok("GET", moviesAt+"/calendar?from=2015-01-01&to=2025-12-31", nil, 400)
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(oneFile)+"/seen", map[string]bool{"on": true}, 200) // which is to follow it
	x := read[[]day](m.ana, at)
	if len(x) != 2 || x[0].Day != "2015-02-03" || !x[0].Here || !x[0].Seen || x[0].ID != m.idOf(oneFile) || x[1].Title != "Falta" || x[1].Here || x[1].Show != "Série" {
		t.Fatalf("%+v", x)
	}
	if x := read[[]day](m.ana, "/calendar?from=2099-01-01&to=2099-12-31"); len(x) != 2 || x[0].Season != 3 || x[1].Title != "Um Dia" {
		t.Fatalf("%+v", x)
	}
	if x := read[[]day](m.admin, at); len(x) != 0 {
		t.Fatalf("%+v", x)
	}
}

type tOrder struct {
	Pattern, Default string
	InPlace, Total   int
	Counts           map[string]int
	Moves            []struct{ ID, Title, Disk, From, To, State string }
}

func (x tOrder) to(from string) (string, string) {
	for _, m := range x.Moves {
		if m.From == from {
			return m.To, m.State
		}
	}
	return "", ""
}

// Those who follow a series hear when it is renewed.
func TestMoviesRenewed(t *testing.T) {
	var knocks atomic.Int32
	maker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { knocks.Add(1); w.WriteHeader(201) }))
	defer maker.Close()
	allowed := push.Allowed
	push.Allowed = func(at string) bool { return strings.HasPrefix(at, maker.URL) }
	t.Cleanup(func() { push.Allowed = allowed })
	newMovieDB(t)
	m := newMovies(t)
	set := func() {
		m.admin.ok("PUT", moviesAt+"/admin/online", map[string]string{"key": goodKey, "language": "pt-PT"}, 200)
	}
	asked := func() bool { return m.count(`SELECT count(*) FROM movies_online WHERE at > 0`) == 4 }
	set()
	soon(t, "all asked", asked)
	for c, name := range map[*client]string{m.ana: "ana", m.admin: "rita"} {
		c.ok("PUT", "/api/me/push", map[string]any{"endpoint": maker.URL + "/" + name, "keys": map[string]string{"p256dh": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4", "auth": "BTBZMqHH6r4Tts7J_aSIgg"}}, 200)
		c.ok("PUT", moviesAt+"/notices", map[string]any{"series": true, "lang": "pt"}, 200)
	}
	var show string
	m.s.DB.QueryRow(`SELECT uid FROM movies_shows`).Scan(&show)
	m.ana.ok("PUT", moviesAt+"/item/"+show+"/follow", map[string]bool{"on": true}, 200)
	again := func(change string) {
		t.Helper()
		if _, err := m.s.DB.Exec(`UPDATE movies_online SET at = 0` + change + ` WHERE kind = 'tv'`); err != nil {
			t.Fatal(err)
		}
		set()
		soon(t, "asked again", asked)
		time.Sleep(300 * time.Millisecond)
	}
	if again(""); knocks.Load() != 0 {
		t.Fatal("told of nothing")
	}
	if again(`, data = json_remove(data, '$.all.3', '$.next')`); knocks.Load() != 1 { // Ana, not Rita
		t.Fatal("told", knocks.Load(), "times")
	}
}

// Names and folders, as a pattern says.
func TestMoviesOrder(t *testing.T) {
	m := newMovies(t)
	m.add("Films/Série/poster.jpg", "Films/Série/Season 1/Série S01E02.mkv", "Films/Série/Season 1/Série S01E02.pt.srt", "Films/Série/Season 1/folder.jpg", "Films/Barco (1999).en.srt", "Films/Barco (1999)-poster.jpg", "Films/Novo (2020).mkv")
	soon(t, "all here", func() bool { return m.count(`SELECT count(*) FROM movies_films`) == 6 })
	all := []string{seaFile, boatFile, oneFile, "Films/Série/Season 1/Série S01E02.mkv", secret}
	m.old(all...)
	m.ana.ok("GET", moviesAt+"/admin/order", nil, 403)
	for _, bad := range []string{"{year}", "<{title}>", "{title", "{nothing}/{title}", "{title}<<a>>", "{title}}"} {
		m.admin.ok("GET", moviesAt+"/admin/order?pattern="+strings.NewReplacer("{", "%7B", "}", "%7D", "<", "%3C", ">", "%3E").Replace(bad), nil, 400)
	}
	soon(t, "the dates", func() bool {
		x := read[tOrder](m.admin, "/admin/order")
		return x.Counts["arriving"] == 1 && x.Counts["ready"] == 3
	})
	x := read[tOrder](m.admin, "/admin/order")
	const newSea, newBoat = "Films/O Mar (2001)/O Mar (2001).mkv", "Films/Barco (1999)/Barco (1999).mp4"
	if to, st := x.to(seaFile); to != newSea || st != "ready" {
		t.Fatal(to, st)
	}
	if _, st := x.to("Films/Novo (2020).mkv"); st != "arriving" {
		t.Fatal(st)
	}
	type done struct {
		Moved  int
		Failed []struct{ ID, Error string }
	}
	move := func(c *client, kind string, moves ...map[string]string) (d done) {
		t.Helper()
		json.Unmarshal(c.ok("POST", moviesAt+"/admin/order", map[string]any{"kind": kind, "moves": moves}, 200), &d)
		return d
	}
	seaID, boatID := m.idOf(seaFile), m.idOf(boatFile)
	m.ana.ok("PUT", moviesAt+"/item/"+seaID+"/stars", map[string]int{"stars": 8}, 200)
	d := move(m.admin, "films", map[string]string{"id": seaID, "to": newSea}, map[string]string{"id": boatID, "to": "Films/elsewhere.mp4"})
	if d.Moved != 1 || len(d.Failed) != 1 {
		t.Fatalf("%+v", d)
	}
	if d = move(m.admin, "films", map[string]string{"id": boatID, "to": newBoat}); d.Moved != 1 {
		t.Fatalf("%+v", d)
	}
	for _, p := range []string{newSea, "Films/O Mar (2001)/O Mar (2001).pt.srt", "Films/O Mar (2001)/O Mar (2001)-trailer.mkv", "Films/O Mar (2001)/poster.jpg", "Films/O Mar (2001)/fanart.jpg", "Films/O Mar (2001)/movie.nfo",
		newBoat, "Films/Barco (1999)/Barco (1999).en.srt", "Films/Barco (1999)/Barco (1999)-poster.jpg"} {
		if !m.isThere(p) {
			t.Error(p, "isn't there")
		}
	}
	if m.isThere("Films/The Sea (2001)") {
		t.Error("the old folder stayed")
	}
	// The same film, with what is known of it.
	soon(t, "it is found", func() bool {
		return m.count(`SELECT count(*) FROM movies_films WHERE uid = ? AND path = ? AND missing_since IS NULL`, seaID, newSea) == 1
	})
	if m.count(`SELECT stars FROM movies_marks WHERE stars > 0`) != 8 {
		t.Fatal("the stars went")
	}

	// Episodes, and what is of the whole series.
	m.s.DB.Exec(`UPDATE movies_shows SET title = 'A Série'`)
	var show string
	m.s.DB.QueryRow(`SELECT uid FROM movies_shows`).Scan(&show)
	m.ana.ok("PUT", moviesAt+"/item/"+show+"/favorite", map[string]bool{"on": true}, 200)
	x = read[tOrder](m.admin, "/admin/order?kind=episodes")
	var moves []map[string]string
	for _, y := range x.Moves {
		if y.State != "ready" {
			t.Fatalf("%+v", y)
		}
		moves = append(moves, map[string]string{"id": y.ID, "to": y.To})
	}
	if to, _ := x.to(oneFile); to != "Films/A Série/Season 01/A Série - S01E01.mkv" {
		t.Fatal(to)
	}
	if d := move(m.admin, "episodes", moves...); d.Moved != 2 {
		t.Fatalf("%+v", d)
	}
	for _, p := range []string{"Films/A Série/poster.jpg", "Films/A Série/Season 01/folder.jpg", "Films/A Série/Season 01/A Série - S01E02.pt.srt", "Films/A Série/Season 01/A Série - S01E02.mkv"} {
		if !m.isThere(p) {
			t.Error(p, "isn't there")
		}
	}
	if m.isThere("Films/Série") {
		t.Error("the old series stayed")
	}
	soon(t, "the same series", func() bool {
		return m.count(`SELECT count(*) FROM movies_shows`) == 1 && m.count(`SELECT count(*) FROM movies_films f JOIN movies_shows s ON s.id = f.show_id WHERE s.uid = ? AND f.path LIKE 'Films/A Série/%' AND f.missing_since IS NULL`, show) == 2
	})
	if m.count(`SELECT count(*) FROM movies_show_marks WHERE favorite`) != 1 {
		t.Fatal("the favourite went")
	}
	if x := read[tOrder](m.admin, "/admin/order?kind=episodes"); x.InPlace+x.Total != 2 {
		t.Fatalf("%+v", x)
	}
}

// Links for people without an account.
func TestMoviesLinks(t *testing.T) {
	m := newMovies(t)
	m.add("Films/Série/Série S01E02.mkv", "Films/Série/Série S02E01.mkv")
	soon(t, "all here", func() bool { return m.count(`SELECT count(*) FROM movies_films`) == 6 })
	who := m.client()
	link := func(c *client, item string) (sh share) {
		t.Helper()
		json.Unmarshal(c.ok("POST", "/api/shares", map[string]any{"module": "movies", "path": item, "expiresDays": 30}, 201), &sh)
		return sh
	}
	type shown struct {
		Name, Kind string
		Files      []struct {
			ID, Kind        string
			Season, Episode int
			File            struct{ Subtitles []struct{ N int } }
		}
	}
	open := func(token string) (x shown) {
		t.Helper()
		if err := json.Unmarshal(who.ok("GET", "/api/s/"+token+"/m/", nil, 200), &x); err != nil {
			t.Fatal(err)
		}
		return x
	}
	sea := link(m.admin, m.idOf(seaFile))
	if x := open(sea.Token); sea.Name != "O Mar" || x.Name != "O Mar" || len(x.Files) != 1 || len(x.Files[0].File.Subtitles) != 1 {
		t.Fatalf("%+v %+v", sea, x)
	}
	at := "/api/s/" + sea.Token + "/m"
	b := who.ok("GET", at+"/", nil, 200)
	for _, no := range []string{"Films/", "media", "rita", "seen", "stars", "favorite"} {
		if bytes.Contains(b, []byte(no)) {
			t.Errorf("it says %q: %s", no, b)
		}
	}
	if b := who.ok("GET", at+"/file/"+m.idOf(seaFile), nil, 200); string(b) != aFilm {
		t.Fatalf("%s", b)
	}
	who.ok("GET", at+"/file/"+m.idOf(seaFile)+"?download=1", nil, 200)
	if _, err := exec.LookPath("ffmpeg"); err == nil { // what makes the smaller picture
		who.ok("GET", at+"/picture/"+m.idOf(seaFile)+"/poster", nil, 200)
	}
	who.ok("GET", fmt.Sprint(at, "/subtitle/", m.idOf(seaFile), "/", open(sea.Token).Files[0].File.Subtitles[0].N), nil, 200)
	for _, p := range []string{"/file/" + m.idOf(boatFile), "/picture/" + m.idOf(boatFile) + "/poster", "/subtitle/" + m.idOf(boatFile) + "/0", "/live/" + m.idOf(boatFile), "/from/" + m.idOf(boatFile), "/file/x", "/all", "/item/" + m.idOf(seaFile), "/admin/order"} {
		if code, b := who.do("GET", at+p, nil); code != 404 {
			t.Errorf("%s: %d %s", p, code, b)
		}
	}

	var show string
	m.s.DB.QueryRow(`SELECT uid FROM movies_shows`).Scan(&show)
	if x := open(link(m.admin, show).Token); x.Name != "Série" || len(x.Files) != 3 {
		t.Fatalf("%+v", x)
	}
	type item struct {
		Seasons []struct{ ID string }
	}
	first := read[item](m.admin, "/item/"+show).Seasons[0].ID
	if x := open(link(m.admin, first).Token); len(x.Files) != 2 || x.Files[1].Episode != 2 {
		t.Fatalf("%+v", x)
	}
	m.admin.ok("POST", "/api/shares", map[string]any{"module": "movies", "path": "nothing"}, 404)
	if code, b := m.ana.do("POST", "/api/shares", map[string]any{"module": "movies", "path": m.idOf(secret)}); code < 400 {
		t.Fatalf("%s", b)
	}
	m.admin.ok("DELETE", "/api/shares/"+fmt.Sprint(sea.ID), nil, 200)
	who.ok("GET", at+"/file/"+m.idOf(seaFile), nil, 404)
}

// traktSite stands in for Trakt.
type traktSite struct {
	mu     sync.Mutex
	typed  bool
	status int // instead of an answer to what is sent
	short  int // logins that last this long
	logins int
	sent   []string
	secret string // what the app signs with, if it has one
}

func (s *traktSite) got() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.sent, "\n")
}

func newTrakt(t *testing.T) *traktSite {
	s := &traktSite{short: 86400}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		if r.Header.Get("trakt-api-key") != "app" || r.Header.Get("trakt-api-version") != "2" {
			w.WriteHeader(403)
			return
		}
		token := func() {
			s.logins++
			fmt.Fprintf(w, `{"access_token":"tok%d","refresh_token":"again%d","expires_in":%d,"created_at":%d}`, s.logins, s.logins, s.short, time.Now().Unix())
		}
		open := strings.HasPrefix(r.URL.Path, "/oauth/")
		if open != strings.HasPrefix(r.Host, "localhost") { // logins have an address of their own
			w.WriteHeader(404)
			return
		}
		if open && r.URL.Path != "/oauth/device/code" {
			var x map[string]string
			json.Unmarshal(b, &x)
			if got, ok := x["client_secret"]; x["client_id"] != "app" || got != s.secret || ok != (s.secret != "") {
				w.WriteHeader(401)
				return
			}
		}
		if !open && r.Header.Get("Authorization") != fmt.Sprintf("Bearer tok%d", s.logins) {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/oauth/device/code":
			io.WriteString(w, `{"device_code":"dev","user_code":"AB12CD34","verification_url":"https://trakt.tv/activate","expires_in":600,"interval":1}`)
		case "/oauth/device/token":
			if !s.typed {
				w.WriteHeader(400)
				return
			}
			token()
		case "/oauth/token":
			if !bytes.Contains(b, []byte(fmt.Sprintf(`"again%d"`, s.logins))) {
				w.WriteHeader(401)
				return
			}
			s.short = 86400
			token()
		case "/oauth/revoke":
			s.sent = append(s.sent, "revoked")
			io.WriteString(w, `{}`)
		case "/users/settings":
			io.WriteString(w, `{"user":{"username":"mia"}}`)
		case "/sync/watched/movies":
			w.Header().Set("X-Pagination-Page-Count", "2")
			w.Header().Set("X-Pagination-Limit", "1")
			if r.URL.Query().Get("page") == "1" {
				io.WriteString(w, `[{"plays":1,"last_watched_at":"2019-05-06T20:00:00.000Z","movie":{"title":"Barco","year":1999,"ids":{"tmdb":5}}}]`)
			} else if r.URL.Query().Get("page") == "2" {
				io.WriteString(w, `[{"plays":1,"last_watched_at":"2018-05-06T20:00:00.000Z","movie":{"title":"Not here","ids":{"tmdb":999}}}]`)
			} else {
				io.WriteString(w, `[]`)
			}
		case "/sync/watched/shows":
			io.WriteString(w, `[{"last_watched_at":"2017-01-02T00:00:00.000Z","show":{"title":"Série","ids":{"tmdb":77}},"seasons":[{"number":1,"episodes":[{"number":2,"last_watched_at":"2017-01-02T00:00:00.000Z"}]}]}]`)
		case "/sync/ratings/movies":
			io.WriteString(w, `[{"rating":7,"movie":{"title":"Barco","ids":{"tmdb":5}}}]`)
		case "/sync/ratings/shows":
			io.WriteString(w, `[]`)
		case "/sync/history", "/sync/ratings", "/sync/ratings/remove":
			if s.status != 0 {
				w.WriteHeader(s.status)
				return
			}
			s.sent = append(s.sent, r.URL.Path+" "+string(b))
			w.WriteHeader(201)
			io.WriteString(w, `{}`)
		default:
			w.WriteHeader(404)
		}
	}))
	was, login, every := movies.TraktAt, movies.TraktLogin, movies.SendEvery
	movies.TraktAt, movies.TraktLogin, movies.SendEvery = srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), 30*time.Millisecond
	t.Cleanup(func() { srv.Close(); movies.TraktAt, movies.TraktLogin, movies.SendEvery = was, login, every })
	return s
}

func TestMoviesTrakt(t *testing.T) {
	s := newTrakt(t)
	m := newMovies(t)
	m.add("Films/Série/Série S01E02.mkv")
	soon(t, "all here", func() bool { return m.count(`SELECT count(*) FROM movies_films`) == 5 })
	m.long()
	m.s.DB.Exec(`UPDATE movies_films SET ids = '{"Tmdb":"5"}' WHERE path = ?`, boatFile)
	m.s.DB.Exec(`UPDATE movies_shows SET ids = '{"Tmdb":"77"}'`)
	end := func(p string) {
		t.Helper()
		m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(p)+"/place", map[string]any{"at": 5990, "done": true}, 200)
	}
	end(seaFile) // before: it isn't sent unless asked

	const at = moviesAt + "/trakt"
	m.ana.ok("POST", at+"/connect", nil, 400) // an admin first
	m.ana.ok("PUT", moviesAt+"/admin/trakt", map[string]string{"id": "app", "secret": "shh"}, 403)
	m.admin.ok("PUT", moviesAt+"/admin/trakt", map[string]string{"id": "other", "secret": "shh"}, 400)
	m.admin.ok("PUT", moviesAt+"/admin/trakt", map[string]string{"secret": "shh"}, 400)
	m.admin.ok("PUT", moviesAt+"/admin/trakt", map[string]string{"id": "app"}, 200) // the newer ones have no secret
	if b := m.ana.ok("POST", at+"/connect", nil, 200); !bytes.Contains(b, []byte("AB12CD34")) || bytes.Contains(b, []byte("dev")) {
		t.Fatalf("%s", b)
	}
	check := func(want string) {
		t.Helper()
		soon(t, want, func() bool {
			b := m.ana.ok("POST", at+"/check", nil, 200)
			return bytes.Contains(b, []byte(`"`+want+`"`))
		})
	}
	check("waiting")
	s.mu.Lock()
	s.typed, s.short = true, 60 // which ends before the first thing is sent
	s.mu.Unlock()
	check("on")
	type state struct {
		App, On       bool
		Name, Problem string
	}
	if x := read[state](m.ana, "/trakt"); !x.App || !x.On || x.Name != "mia" || x.Problem != "" {
		t.Fatalf("%+v", x)
	}
	if x := read[state](m.admin, "/trakt"); x.On {
		t.Fatalf("%+v", x)
	}
	var kept string
	m.s.DB.QueryRow(`SELECT token FROM movies_trakt`).Scan(&kept)
	if kept == "" || strings.Contains(kept, "tok") {
		t.Fatal(kept)
	}

	end(oneFile)
	soon(t, "the episode", func() bool { return strings.Contains(s.got(), "/sync/history") })
	if got := s.got(); !strings.Contains(got, `"shows":[{"title":"Série","ids":{"tmdb":77},"seasons":[{"number":1,"episodes":[{"number":1,"watched_at":"20`) || strings.Contains(got, "movies") || s.logins != 2 {
		t.Fatal(got, s.logins)
	}
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(boatFile)+"/stars", map[string]int{"stars": 8}, 200)
	soon(t, "the stars", func() bool {
		return strings.Contains(s.got(), `/sync/ratings {"movies":[{"title":"Barco","year":1999,"ids":{"tmdb":5},"rating":8,"rated_at":"20`)
	})
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(boatFile)+"/stars", map[string]int{"stars": 0}, 200)
	soon(t, "none", func() bool { return strings.Contains(s.got(), "/sync/ratings/remove") })

	// What it doesn't take now waits.
	s.mu.Lock()
	s.status, s.sent = 503, nil
	s.mu.Unlock()
	end("Films/Série/Série S01E02.mkv")
	time.Sleep(200 * time.Millisecond)
	s.mu.Lock()
	s.status = 0
	s.mu.Unlock()
	soon(t, "in the end", func() bool { return strings.Contains(s.got(), `"number":2`) })

	// Both ways.
	m.s.DB.Exec(`DELETE FROM movies_diary WHERE episode = 2`)
	m.s.DB.Exec(`UPDATE movies_marks SET seen = 0, played = NULL WHERE film_id = (SELECT id FROM movies_films WHERE episode = 2)`)
	s.mu.Lock()
	s.sent = nil
	s.mu.Unlock()
	var x struct{ Brought, Stars, Sent int }
	json.Unmarshal(m.ana.ok("POST", at+"/sync", map[string]bool{"send": true, "bring": true}, 200), &x)
	if x.Brought != 2 || x.Stars != 1 || x.Sent != 2 { // the sea has a number in its nfo
		t.Fatalf("%+v %s", x, s.got())
	}
	if n := m.count(`SELECT count(*) FROM movies_diary WHERE at = unixepoch('2019-05-06 20:00:00') AND title = 'Barco'`); n != 1 {
		t.Fatal(n)
	}
	n := len(s.got())
	time.Sleep(200 * time.Millisecond)
	if len(s.got()) != n {
		t.Fatal("what was brought went back", s.got())
	}

	// A login it no longer takes.
	s.mu.Lock()
	s.status = 401
	s.mu.Unlock()
	end(boatFile)
	soon(t, "the problem", func() bool { return read[state](m.ana, "/trakt").Problem == "gone" })
	m.ana.ok("DELETE", at, nil, 200)
	if x := read[state](m.ana, "/trakt"); x.On {
		t.Fatalf("%+v", x)
	}

	// An older app, which signs with its secret.
	s.mu.Lock()
	s.status, s.secret, s.short, s.sent = 0, "shh", 60, nil
	s.mu.Unlock()
	m.admin.ok("PUT", moviesAt+"/admin/trakt", map[string]string{"id": "app", "secret": "shh"}, 200)
	m.ana.ok("POST", at+"/connect", nil, 200)
	check("on")
	m.ana.ok("DELETE", at, nil, 200)
	if s.got() != "revoked" {
		t.Fatal(s.got())
	}
}

func TestMoviesLetterboxd(t *testing.T) {
	m := newMovies(t)
	m.long()
	const at = moviesAt + "/letterboxd"
	m.ana.ok("POST", at, []byte("nothing"), 400)
	m.ana.ok("POST", at, []byte("PK\x03\x04 nothing"), 400)
	var z bytes.Buffer
	w := zip.NewWriter(&z)
	for name, body := range map[string]string{
		"diary.csv":         "Date,Name,Year,Letterboxd URI,Rating,Rewatch,Tags,Watched Date\n2020-01-03,Barco,1999,https://boxd.it/x,3.5,,,2020-01-02\n2020-01-03,\"Nada, Aqui\",1990,https://boxd.it/y,,,,2020-01-02\n",
		"deleted/diary.csv": "Date,Name,Year,Letterboxd URI,Rating,Rewatch,Tags,Watched Date\n2020-01-03,The Sea,2001,https://boxd.it/z,5,,,2020-01-02\n",
		"watched.csv":       "Date,Name,Year,Letterboxd URI\n2020-01-03,Barco,1999,https://boxd.it/x\n2020-01-03,Segredo,2010,https://boxd.it/s\n",
	} {
		f, _ := w.Create(name)
		io.WriteString(f, body)
	}
	w.Close()
	var x struct {
		Seen, Stars, Missing int
		MissingList          []struct{ Title string }
	}
	json.Unmarshal(m.ana.ok("POST", at, z.Bytes(), 200), &x)
	if x.Seen != 1 || x.Stars != 1 || x.Missing != 2 || x.MissingList[0].Title != "Nada, Aqui" { // Ana isn't told of the secret one
		t.Fatalf("%+v", x)
	}
	if json.Unmarshal(m.ana.ok("POST", at, z.Bytes(), 200), &x); x.Seen != 0 || x.Stars != 0 {
		t.Fatalf("%+v", x)
	}
	m.ana.ok("PUT", moviesAt+"/item/"+m.idOf(seaFile)+"/seen", map[string]bool{"on": true}, 200)
	want := "tmdbID,imdbID,Title,Year,Rating10,WatchedDate,Rewatch\n,,Barco,1999,7,2020-01-02,\n42,,O Mar,2001,,,\n"
	if got := string(m.ana.ok("GET", at+"?zone=Europe/Lisbon", nil, 200)); got != want {
		t.Fatalf("%q", got)
	}
}
