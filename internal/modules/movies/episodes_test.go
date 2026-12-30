package movies

import "testing"

func TestEpisodeOf(t *testing.T) {
	for p, want := range map[string]episode{
		"/Show (2010)/Season 1/Show.S01E02.Pilot.1080p.WEB-GRP.mkv": {"Show", 2010, 1, 2, 2, "Pilot", "Show (2010)", "Show (2010)/Season 1"},
		"/Show/Show 1x02.mkv":                                  {"Show", 0, 1, 2, 2, "", "Show", ""},
		"/Show/Show - 1x02-03 - Two Parts.mkv":                 {"Show", 0, 1, 2, 3, "Two Parts", "Show", ""},
		"/Show/Temporada 2/03 - O Regresso.mkv":                {"Show", 0, 2, 3, 3, "O Regresso", "Show", "Show/Temporada 2"},
		"/Show/2ª Temporada/Episódio 4.mp4":                    {"Show", 0, 2, 4, 4, "", "Show", "Show/2ª Temporada"},
		"/Show/Season 1/Episode 10 - Last.mkv":                 {"Show", 0, 1, 10, 10, "Last", "Show", "Show/Season 1"},
		"/Show/Season 1/103 - Third.mkv":                       {"Show", 0, 1, 3, 3, "Third", "Show", "Show/Season 1"},
		"/Show/S2/Show - 07.mkv":                               {"Show", 0, 2, 7, 7, "", "Show", "Show/S2"},
		"/Show/Specials/Making of.mkv":                         {"Show", 0, 0, 0, 0, "Making of", "Show", "Show/Specials"},
		"/Show/T01E05.mkv":                                     {"Show", 0, 1, 5, 5, "", "Show", ""},
		"/Show.Name.S03.1080p.WEB-GRP/Show.Name.S03E01E02.mkv": {"Show Name", 0, 3, 1, 2, "", "Show.Name.S03.1080p.WEB-GRP", "Show.Name.S03.1080p.WEB-GRP"},
		"/Show.Name.S03E04.720p-GRP/x.s03e04.mkv":              {"x", 0, 3, 4, 4, "", "", ""},
		"Show.Name.2019.S01E01-720p.mkv":                       {"Show Name", 2019, 1, 1, 1, "", "", ""},
		"/Show/Show S1 E4 - It's Here.mkv":                     {"Show", 0, 1, 4, 4, "It's Here", "Show", ""},
		"/The 100/Season 2/The.100.S02E01.mkv":                 {"The 100", 0, 2, 1, 1, "", "The 100", "The 100/Season 2"},
		"/24/Season 01/24 - S01E01 - 12-00 A.M.-1-00 A.M..mkv": {"24", 0, 1, 1, 1, "12-00 A.M.-1-00 A.M.", "24", "24/Season 01"},
	} {
		if got, ok := episodeOf(p); !ok || got != want {
			t.Errorf("%q: %v\n got %+v\nwant %+v", p, ok, got, want)
		}
	}
	for _, p := range []string{"/Film (2019)/Film.mkv", "Film.mkv", "/T2 Trainspotting (2017)/T2 Trainspotting.mkv", "/Star Wars Episode 4 (1977).mkv", "/Film/Film.1920x1080.mkv",
		"/Ocean's 8 (2018)/oceans8.x264.mkv", "/Se7en (1995)/Se7en.mkv", "/Apollo 13 (1995).mkv", "/The Seasons (2015)/film.mkv", "/Serie A/film.mkv"} {
		if got, ok := episodeOf(p); ok {
			t.Errorf("%q isn't an episode: %+v", p, got)
		}
	}
	if showKey("Allô, Allô!", 0) != showKey("allo allo", 0) || showKey("Show", 2010) == showKey("Show", 2020) {
		t.Error("showKey")
	}
}
