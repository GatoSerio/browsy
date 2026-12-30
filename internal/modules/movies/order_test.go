package movies

import (
	"testing"
	"time"
)

func TestPatterns(t *testing.T) {
	val := map[string]string{"title": `Mar: "A/B" ?`, "year": "2001", "show": "..Série. ", "season": "01", "episode": "02-E03"}
	for _, x := range []struct{ kind, pattern, want string }{
		{orderFilms, `{title}< ({year})>/{title}`, "Mar - A-B (2001)/Mar - A-B"},
		{orderFilms, `{title}< [{quality}]>`, "Mar - A-B"},
		{orderFilms, `{collection}/{title}`, "Unknown/Mar - A-B"},
		{orderFilms, `/../{title}/ ./{title}.`, "Mar - A-B/Mar - A-B"},
		{orderEpisode, `{show}/Season {season}/{show} S{season}E{episode}`, "Série/Season 01/..Série. S01E02-E03"[:len("Série/Season 01/")] + "Série. S01E02-E03"},
	} {
		ps, err := parsePattern(x.kind, x.pattern)
		if err != nil {
			t.Fatal(x.pattern, err)
		}
		if got := fillPattern(ps, func(f string) string { return val[f] }); got != x.want {
			t.Errorf("%s: %q, want %q", x.pattern, got, x.want)
		}
	}
}

func TestSeriesNews(t *testing.T) {
	soon := time.Now().AddDate(0, 2, 0).Format(time.DateOnly)
	was := said{All: map[int]run{1: {}, 2: {}}, Next: coming{Season: 2, Episode: 4, Aired: soon}}
	with := func(f func(*said)) said {
		x := said{All: map[int]run{1: {}, 2: {}}, Next: was.Next}
		f(&x)
		return x
	}
	for _, x := range []struct {
		name string
		now  said
		want seriesChange
	}{
		{"nothing", was, seriesChange{}},
		{"ended", with(func(s *said) { s.Ended = true }), seriesChange{ended: true}},
		{"renewed", with(func(s *said) { s.All[3] = run{} }), seriesChange{season: 3}},
		{"a date", with(func(s *said) { s.Next = coming{Season: 3, Episode: 1, Aired: soon} }), seriesChange{begins: soon, first: 3}},
		{"a day in it", with(func(s *said) { s.Next.Episode = 5 }), seriesChange{}},
		{"long ago", with(func(s *said) { s.Next = coming{Season: 3, Episode: 1, Aired: "2001-01-01"} }), seriesChange{}},
	} {
		if got := seriesNews(was, x.now); got != x.want {
			t.Errorf("%s: %+v", x.name, got)
		}
	}
	if got := seriesNews(said{}, with(func(*said) {})); got != (seriesChange{}) {
		t.Errorf("of what wasn't known before: %+v", got)
	}
	if got := (seriesChange{begins: "2027-03-05", first: 3}).say("pt-PT"); got != "A temporada 3 começa a 5 de março de 2027" {
		t.Error(got)
	}
	if got := (seriesChange{begins: "2027-03-05", first: 3}).say("en"); got != "Season 3 starts on 5 March 2027" {
		t.Error(got)
	}
}
