package api

import (
	"context"
	"encoding/json"
	"image/color"
	"path/filepath"
	"testing"
)

func TestMoviesShows(t *testing.T) {
	m := newMovies(t)
	film := func(p, body string) { writeAt(t, filepath.Join(m.dir, p), []byte(body)) }
	jpg := string(jpegOf(t, color.RGBA{200, 0, 0, 255}))
	film("tv/The Bay (2010)/tvshow.nfo", `<tvshow><title>A Baía</title><year>2010</year><plot>Sal.</plot><genre>Drama</genre><uniqueid type="tmdb">7</uniqueid></tvshow>`)
	film("tv/The Bay (2010)/poster.jpg", jpg)
	film("tv/The Bay (2010)/fanart.jpg", jpg)
	film("tv/The Bay (2010)/season02-poster.jpg", jpg)
	film("tv/The Bay (2010)/Season 1/The.Bay.S01E01.mkv", "one")
	film("tv/The Bay (2010)/Season 1/The.Bay.S01E01.pt.srt", "1\n00:00:01,000 --> 00:00:02,000\nOlá\n")
	film("tv/The Bay (2010)/Season 1/The.Bay.S01E01.nfo", `<episodedetails><title>Pilot</title><plot>It begins.</plot><aired>2010-02-03</aired></episodedetails>`)
	film("tv/The Bay (2010)/Season 1/The.Bay.S01E02E03.Two.Parts.mkv", "two and three")
	film("tv/The Bay (2010)/Temporada 2/01 - Regresso.mkv", "four")
	film("tv/The Bay (2010)/Specials/Making.mkv", "special")
	film("tv/The Bay (2010)/Extras/Talk.mkv", "no")
	film("tv/Outer/Outer Part One.mkv", "no numbers")
	m.admin.ok("POST", "/api/m/movies/admin/folders", map[string]string{"disk": "media", "path": "tv"}, 200)
	if err := m.s.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	get := func(a tv, p string) (x tFilms) {
		t.Helper()
		a.get(p, &x)
		return x
	}
	is := func(p, want string) {
		t.Helper()
		if got := get(m.rita, p).names(); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
	const series = "/Items?recursive=true&includeItemTypes=Series&sortBy=SortName"
	soon(t, "3 series", func() bool { return get(m.rita, series).TotalRecordCount == 3 })
	is(series, "A Baía|Outer|Série")
	is("/UserViews", "Films|Films (TV)|Private|tv")
	view := get(m.rita, "/UserViews").Items[3]
	is("/Items?parentId="+view.ID, "A Baía|Outer")
	is("/Items?parentId="+view.ID+"&includeItemTypes=Movie&recursive=true", "")
	if got := m.rita.films("").TotalRecordCount; view.CollectionType != "tvshows" || got != 3 {
		t.Fatalf("%+v, %d films", view, got)
	}
	// Someone who may not read the folder sees nothing of it.
	if got := get(m.bia, series).names(); got != "Série" {
		t.Fatal(got)
	}

	bay := get(m.rita, series+"&searchTerm=baia").Items[0]
	if bay.ProductionYear != 2010 || bay.Overview != "Sal." || bay.ProviderIds["Tmdb"] != "7" || bay.ChildCount != 3 || bay.UserData.UnplayedItemCount != 4 || bay.UserData.Played || len(bay.BackdropImageTags) != 1 {
		t.Fatalf("%+v", bay)
	}
	m.bia.is(404, "GET", "/Items/"+bay.ID, nil)
	m.bia.is(404, "GET", "/Shows/"+bay.ID+"/Episodes", nil)
	m.bia.is(404, "POST", "/UserPlayedItems/"+bay.ID, nil)
	is("/Shows/"+bay.ID+"/Seasons", "Season 1|Season 2|Specials")
	is("/Items?parentId="+bay.ID, "Season 1|Season 2|Specials")
	seasons := get(m.rita, "/Shows/"+bay.ID+"/Seasons").Items
	if s := seasons[1]; s.IndexNumber != 2 || s.SeriesID != bay.ID || s.ImageTags["Primary"] == "" || seasons[0].ImageTags["Primary"] != "" || s.UserData.UnplayedItemCount != 1 {
		t.Fatalf("%+v", s)
	}
	is("/Shows/"+bay.ID+"/Episodes", "Pilot|Two Parts|Regresso|Making")
	is("/Shows/"+bay.ID+"/Episodes?seasonId="+seasons[1].ID, "Regresso")
	is("/Items?parentId="+seasons[0].ID, "Pilot|Two Parts")
	is("/Items?recursive=true&searchTerm=pilot", "Pilot")
	eps := get(m.rita, "/Shows/"+bay.ID+"/Episodes?season=1").Items
	is("/Shows/"+bay.ID+"/Episodes?startItemId="+eps[1].ID+"&limit=2", "Two Parts|Regresso")
	is("/Shows/"+bay.ID+"/Episodes?adjacentTo="+eps[1].ID, "Pilot|Two Parts|Regresso")
	if e := eps[0]; e.Type != "Episode" || e.SeriesName != "A Baía" || e.SeasonID != seasons[0].ID || *e.ParentIndexNumber != 1 || e.IndexNumber != 1 || e.Overview != "It begins." || e.PremiereDate[:10] != "2010-02-03" ||
		e.SeriesPrimaryImageTag == "" || e.ParentBackdropItemID != bay.ID || eps[1].IndexNumberEnd != 3 {
		t.Fatalf("%+v", e)
	}

	// An episode plays like a film.
	var play struct{ MediaSources []tSource }
	m.rita.get("/Items/"+eps[0].ID+"/PlaybackInfo", &play)
	if n := len(play.MediaSources[0].MediaStreams); n != 1 {
		t.Fatalf("%d subtitles", n)
	}
	if _, _, b := m.rita.ask("GET", "/Videos/"+eps[0].ID+"/stream", nil); string(b) != "one" {
		t.Fatalf("%s", b)
	}

	// What comes next.
	next := func(want string) {
		t.Helper()
		is("/Shows/NextUp", want)
	}
	next("")
	is("/Shows/NextUp?seriesId="+bay.ID, "Pilot")
	m.rita.is(200, "POST", "/UserPlayedItems/"+eps[0].ID, nil)
	next("Two Parts")
	m.s.DB.Exec(`UPDATE movies_films SET seconds = 1000 WHERE show_id IS NOT NULL`)
	m.rita.is(204, "POST", "/Sessions/Playing/Stopped", map[string]any{"ItemId": eps[1].ID, "PositionTicks": 3_000_000_000})
	is("/UserItems/Resume", "Two Parts")
	next("Two Parts")
	is("/Shows/NextUp?enableResumable=false", "")
	m.rita.is(200, "POST", "/UserPlayedItems/"+seasons[0].ID, nil)
	is("/UserItems/Resume", "")
	next("Regresso")
	if got := get(m.bia, "/Shows/NextUp").names(); got != "" {
		t.Fatal("another person's:", got)
	}
	m.rita.is(200, "POST", "/UserPlayedItems/"+bay.ID, nil)
	next("")
	is(series+"&isPlayed=true", "A Baía")
	var latest []tFilm
	if m.rita.get("/Items/Latest?parentId="+view.ID, &latest); len(latest) != 1 || latest[0].Name != "Outer" {
		t.Fatalf("%+v", latest)
	}
	m.rita.is(200, "DELETE", "/UserPlayedItems/"+bay.ID, nil)
	is(series+"&isPlayed=true", "")
	m.rita.is(200, "POST", "/UserFavoriteItems/"+bay.ID, nil)
	is("/Items?recursive=true&filters=IsFavorite", "A Baía")

	// The series stays the same one when its folder gets a season more.
	film("tv/The Bay (2010)/Season 3/The.Bay.S03E01.mkv", "new")
	if err := m.s.Index.ScanDisk(context.Background(), "media"); err != nil {
		t.Fatal(err)
	}
	soon(t, "a season more", func() bool { return get(m.rita, "/Shows/"+bay.ID+"/Seasons").TotalRecordCount == 4 })
	var one tFilm
	if _, _, b := m.rita.ask("GET", "/Items/"+bay.ID, nil); json.Unmarshal(b, &one) != nil || !one.UserData.IsFavorite {
		t.Fatalf("%s", b)
	}
}
