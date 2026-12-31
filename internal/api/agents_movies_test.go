package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type tTold struct {
	ID, Kind, Title, File, Plot, Collection, Series string
	Year, TMDB, Episodes, Season, Episode, Unseen   int
	ToWatch, Favorite, Seen                         bool
	Genres, Cast                                    []string
	MadeBy                                          map[string][]string
	Missing                                         []struct{ Season, All int }
}

type tToldList struct {
	List  []tTold
	Total int
	More  bool
}

func (l tToldList) titles() string {
	out := []string{}
	for _, x := range l.List {
		out = append(out, x.Title)
	}
	return strings.Join(out, "|")
}

func TestAgentsMovies(t *testing.T) {
	d := newMovieDB(t)
	m := newMovies(t)
	m.admin.letAgentsIn()
	a, _, _ := m.admin.agent("Claude", "movies")
	b, _, _ := m.ana.agent("Muse", "movies")
	a.no("movies_look_up", map[string]any{"kind": "film", "text": "Barco"}, "no key")
	b.no("movies_look_up", map[string]any{"kind": "film", "text": "Barco"}, "only an admin")
	m.admin.ok("PUT", "/api/m/movies/admin/online", map[string]string{"key": goodKey, "language": "pt-PT"}, 200)
	find := func(a tAgent, args map[string]any) (out tToldList) {
		t.Helper()
		a.gets("movies_find", args, &out)
		return out
	}
	soon(t, "all known", func() bool {
		return find(a, map[string]any{"person": "foz"}).Total == 2 && d.times("/search/movie?Segredo") == 1
	})

	var all struct {
		Films, Series, Episodes   int
		ToTidy                    map[string]int
		MovieDatabase, MaySuggest bool
	}
	if a.gets("movies_overview", nil, &all); all.Films != 3 || all.Series != 1 || all.Episodes != 1 || !all.MovieDatabase || !all.MaySuggest || all.ToTidy["found"] != 2 || all.ToTidy["episodes"] != 1 {
		t.Fatalf("%+v", all)
	}
	if b.gets("movies_overview", nil, &all); all.Films != 2 || all.MaySuggest {
		t.Fatalf("%+v", all)
	}
	for _, x := range []struct {
		args map[string]any
		want string
	}{
		{nil, "O Barco|O Mar|Segredo|Série"},
		{map[string]any{"text": "ma"}, "O Mar"},
		{map[string]any{"kind": "series"}, "Série"},
		{map[string]any{"genre": "drama"}, "O Mar"},
		{map[string]any{"from": 2000, "to": 2005}, "O Mar"},
		{map[string]any{"person": "ines rio"}, "O Barco"},
		{map[string]any{"sort": "oldest", "limit": 1}, "O Barco"},
		{map[string]any{"state": "seen"}, ""},
		{map[string]any{"minutes": 1}, ""},
	} {
		if got := find(a, x.args); got.titles() != x.want {
			t.Fatalf("%v: %s, want %s", x.args, got.titles(), x.want)
		}
	}
	if got := find(b, nil).titles(); got != "O Barco|O Mar|Série" {
		t.Fatal(got)
	}
	a.no("movies_find", map[string]any{"state": "nonsense"}, "")
	a.no("movies_find", map[string]any{"sound": "nonsense"}, "letters")
	by := map[string]tTold{}
	for _, x := range find(a, nil).List {
		by[x.Title] = x
	}
	barco, segredo, serie := by["O Barco"], by["Segredo"], by["Série"]

	var one tToldList
	a.gets("movies_title", map[string]any{"ids": []string{barco.ID, serie.ID}}, &one)
	if x := one.List[0]; x.TMDB != 5 || x.Plot != "A boat." || x.Collection != "Barcos" || x.File != "Films/Barco (1999).mp4" || strings.Join(x.Cast, "|") != "Inês Rio (Capitã)|Zé Foz (Moço)" || x.MadeBy["director"][0] != "Inês Rio" {
		t.Fatalf("%+v", x)
	}
	if x := one.List[1]; x.Episodes != 1 || len(x.Missing) != 2 || x.Missing[1].All != 8 {
		t.Fatalf("%+v", x)
	}
	b.no("movies_title", map[string]any{"ids": []string{segredo.ID}}, "no film")
	var people struct {
		List []struct {
			Name   string
			Titles int
		}
	}
	if a.gets("movies_people", map[string]any{"job": "actor"}, &people); len(people.List) != 2 || people.List[0].Name != "Zé Foz" || people.List[0].Titles != 2 {
		t.Fatalf("%+v", people)
	}
	var eps tToldList
	if a.gets("movies_episodes", map[string]any{"series": serie.ID, "season": 1}, &eps); eps.Total != 1 || eps.List[0].Episode != 1 || eps.List[0].File != "Films/Série/Série S01E01.mkv" {
		t.Fatalf("%+v", eps)
	}
	var bad tToldList
	if a.gets("movies_to_tidy", map[string]any{"what": "found"}, &bad); bad.titles() != "O Mar|Segredo" {
		t.Fatalf("%+v", bad)
	}
	a.no("movies_to_tidy", map[string]any{"what": "words"}, "languages")
	a.gets("movies_to_tidy", map[string]any{"what": "words", "languages": []string{"pt"}}, nil)

	// The person's own lists, at once, and nobody else's.
	b.gets("movies_mark", map[string]any{"ids": []string{barco.ID, serie.ID}, "toWatch": true, "favorite": true}, nil)
	if got := find(b, map[string]any{"state": "toWatch"}).titles(); got != "O Barco|Série" {
		t.Fatal(got)
	}
	if got := find(a, map[string]any{"state": "toWatch"}).titles(); got != "" {
		t.Fatal(got)
	}
	b.gets("movies_mark", map[string]any{"ids": []string{barco.ID}, "toWatch": false}, nil)
	if got := find(b, map[string]any{"state": "favorite"}); got.titles() != "O Barco|Série" || got.List[0].ToWatch {
		t.Fatalf("%+v", got)
	}
	b.no("movies_mark", map[string]any{"ids": []string{segredo.ID}, "toWatch": true}, "no film")
	b.no("movies_mark", map[string]any{"ids": []string{barco.ID}}, "say what")
	m.ana.ok("PUT", "/api/m/movies/item/"+barco.ID+"/seen", map[string]bool{"on": true}, 200)
	if got := find(b, map[string]any{"state": "seen"}).titles(); got != "O Barco" {
		t.Fatal(got)
	}

	type result struct {
		Suggested int
		LeftOut   []struct{ ID, Why string }
	}
	suggest := func(a tAgent, tool, what string, of ...map[string]any) (out result) {
		t.Helper()
		a.gets(tool, map[string]any{"title": "Arrumar", "why": "Pelo nome", what: of}, &out)
		return out
	}
	last := func() tItem {
		t.Helper()
		all := m.admin.suggestion(m.admin.suggestions()[0].ID)
		return all[len(all)-1]
	}

	// Which film it is.
	var hits struct{ List []struct{ TMDB, Year int } }
	if a.gets("movies_look_up", map[string]any{"kind": "film", "text": "Segredo"}, &hits); len(hits.List) != 1 || hits.List[0].TMDB != 8 {
		t.Fatalf("%+v", hits)
	}
	b.no("movies_suggest_match", map[string]any{"title": "x", "why": "x", "titles": []map[string]any{{"id": barco.ID, "tmdb": 8}}}, "only an admin")
	r := suggest(a, "movies_suggest_match", "titles", map[string]any{"id": segredo.ID, "tmdb": 8}, map[string]any{"id": barco.ID, "tmdb": 5}, map[string]any{"id": serie.ID, "tmdb": 999}, map[string]any{"id": "x", "tmdb": 5})
	if r.Suggested != 1 || len(r.LeftOut) != 3 {
		t.Fatalf("%+v", r)
	}
	it := last()
	if it.Name != "Segredo" || it.Changes[0].Field != "movie" || it.Changes[0].From != "" || it.Changes[0].To != "Outra Coisa (1950) #8" {
		t.Fatalf("%+v", it)
	}
	about := func(id string) tTold {
		t.Helper()
		var x tToldList
		a.gets("movies_title", map[string]any{"ids": []string{id}}, &x)
		return x.List[0]
	}
	if no := m.admin.answers("yes", it.ID); len(no) != 0 {
		t.Fatal(no)
	}
	soon(t, "the other film", func() bool { x := about(segredo.ID); return x.TMDB == 8 && x.Plot == "Escolhido." })
	if no := m.admin.answers("undo", it.ID); len(no) != 0 {
		t.Fatal(no)
	}
	soon(t, "as it was", func() bool { x := about(segredo.ID); return x.TMDB == 0 && x.Plot == "" })

	// Its name and folder.
	b.no("movies_suggest_place", map[string]any{"title": "x", "why": "x", "files": []map[string]any{{"id": barco.ID, "to": "Films/x.mp4"}}}, "only an admin")
	r = suggest(a, "movies_suggest_place", "files",
		map[string]any{"id": barco.ID, "to": "Private/O Barco.mp4"},
		map[string]any{"id": segredo.ID, "to": "Private/../../x: y.avi"},
		map[string]any{"id": eps.List[0].ID, "to": "Films/Barco (1999).mkv"})
	if r.Suggested != 1 || len(r.LeftOut) != 2 || !strings.Contains(r.LeftOut[0].Why, "same library folder") || !strings.Contains(r.LeftOut[1].Why, "ending") {
		t.Fatalf("%+v", r)
	}
	if it := last(); len(it.Changes) != 3 || it.Changes[1].Field != "series" || it.Changes[1].To != "" || it.Changes[2].From != "S01E01" {
		t.Fatalf("%+v", it)
	}
	r = suggest(a, "movies_suggest_place", "files", map[string]any{"id": barco.ID, "to": "Films/Barco (1999)/../O Barco: 1999/O Barco (1999).mp4"}, map[string]any{"id": eps.List[0].ID, "to": "Films/Série (2015)/Season 2/Série - S02E03.mkv"})
	if r.Suggested != 2 {
		t.Fatalf("%+v", r)
	}
	two := m.admin.suggestion(m.admin.suggestions()[0].ID)
	if two[0].Changes[0].To != "Films/Barco (1999)/O Barco - 1999/O Barco (1999).mp4" || len(two[0].Changes) != 1 || two[1].Changes[1].To != "S02E03" {
		t.Fatalf("%+v", two)
	}
	there := func(p string) bool { _, err := os.Stat(filepath.Join(m.dir, p)); return err == nil }
	if no := m.admin.answers("yes", two[0].ID, two[1].ID); len(no) != 0 || !there(two[0].Changes[0].To) || !there(two[1].Changes[0].To) || there("Films/Barco (1999).mp4") || there("Films/Série") {
		t.Fatal(no)
	}
	soon(t, "the new number", func() bool {
		a.gets("movies_find", map[string]any{"kind": "series"}, &bad)
		if len(bad.List) != 1 {
			return false
		}
		a.gets("movies_episodes", map[string]any{"series": bad.List[0].ID}, &eps)
		return eps.Total == 1 && eps.List[0].Season == 2 && eps.List[0].Episode == 3
	})
	if x := about(barco.ID); x.File != two[0].Changes[0].To || !strings.Contains(find(b, map[string]any{"state": "seen"}).titles(), "Barco") {
		t.Fatalf("%+v", x)
	}
	// A yes to something that isn't so any more.
	if no := m.admin.answers("yes", it.ID); len(no) != 0 {
		t.Fatal(no)
	}
	old := m.admin.suggestion(m.admin.suggestions()[0].ID)
	if no := m.admin.answers("undo", two[0].ID, two[1].ID); len(no) != 0 || !there("Films/Barco (1999).mp4") || !there("Films/Série/Série S01E01.mkv") {
		t.Fatal(no, old)
	}
}
