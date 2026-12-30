package movies

import (
	"encoding/json"
	"testing"

	"github.com/GatoSerio/browsy/internal/module"
)

func TestTitleOf(t *testing.T) {
	for name, want := range map[string]struct {
		title string
		year  int
	}{
		"Some.Film.2019.1080p.BluRay.x264-GRP":                {"Some Film", 2019},
		"Some Film (2019)":                                    {"Some Film", 2019},
		"Some Film (2019) {tmdb-1234}":                        {"Some Film", 2019},
		"Some Film [2019] [imdbid-tt1234567]":                 {"Some Film", 2019},
		"2001.A.Space.Odyssey.1968.2160p.UHD":                 {"2001 A Space Odyssey", 1968},
		"1917 (2019)":                                         {"1917", 2019},
		"1917":                                                {"1917", 0},
		"Blade Runner 2049 (2017)":                            {"Blade Runner 2049", 2017},
		"Blade.Runner.2049.2017.1080p":                        {"Blade Runner 2049", 2017},
		"O Pátio das Cantigas":                                {"O Pátio das Cantigas", 0},
		"Dr. Strangelove (1964)":                              {"Dr. Strangelove", 1964},
		"some_film_720p_hdtv":                                 {"some film", 0},
		"Film.With.No.Year.WEB-DL.H.264":                      {"Film With No Year", 0},
		"Charlottes Web":                                      {"Charlottes Web", 0},
		"Mission - Impossible - Fallout (2018) - 2160p HDR10": {"Mission - Impossible - Fallout", 2018},
	} {
		if title, year := titleOf(name); title != want.title || year != want.year {
			t.Errorf("%q: %q %d, want %q %d", name, title, year, want.title, want.year)
		}
	}
}

func TestSortTitle(t *testing.T) {
	for in, want := range map[string]string{"The Thing": "thing", "O Pátio das Cantigas": "patio das cantigas", "A": "a", "Ágora": "agora", "...And Justice": "and justice", "Theory": "theory"} {
		if got := sortTitle(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestIsFilm(t *testing.T) {
	for p, want := range map[string]bool{
		"/Film (2019)/Film.mkv":              true,
		"Film.mkv":                           true,
		"/Film/Film-trailer.mkv":             false,
		"/Film/sample.mkv":                   false,
		"/Film/Extras/Making of.mkv":         false,
		"/Show/Season 1/Show.S01E02.mkv":     false,
		"/Show/Show 1x02.mkv":                false,
		"/Film/BDMV/STREAM/00001.m2ts":       false,
		"/Trailer Park Boys The Movie.mkv":   true,
		"/Ocean's 8 (2018)/oceans8.x264.mkv": true,
	} {
		if got := isFilm(p); got != want {
			t.Errorf("%q: %v", p, got)
		}
	}
}

func TestSubtitlesBeside(t *testing.T) {
	f := &found{File: module.File{Path: "Films/Film (2019).mkv"}}
	var files []module.File
	for _, n := range []string{"Film (2019).pt.srt", "Film (2019).pt-BR.forced.srt", "film (2019).eng.sdh.ass", "Film (2019).srt", "Film (2019) 2.srt", "Another.pt.srt", "Film (2019)b.srt", "Film (2019).Portuguese.srt"} {
		files = append(files, module.File{Path: "Films/" + n})
	}
	f.pairSubs(files)
	got, _ := json.Marshal(f.subs)
	want := `[{"path":"Films/Film (2019).pt.srt","lang":"por"},{"path":"Films/Film (2019).pt-BR.forced.srt","lang":"por","title":"pt-BR","forced":true},` +
		`{"path":"Films/film (2019).eng.sdh.ass","lang":"eng","deaf":true},{"path":"Films/Film (2019).srt"},{"path":"Films/Film (2019) 2.srt","title":"2"},{"path":"Films/Film (2019).Portuguese.srt","lang":"por"}]`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestInUTF8(t *testing.T) {
	for in, want := range map[string]string{"Ol\xe1, manh\xe3": "Olá, manhã", "Olá": "Olá", "\xff\xfeO\x00l\x00\xe1\x00": "Olá"} {
		if got := string(inUTF8([]byte(in))); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestReadProbe(t *testing.T) {
	in, seconds, err := readProbe([]byte(`{"streams":[
		{"codec_type":"video","codec_name":"hevc","width":3840,"height":2160,"pix_fmt":"yuv420p10le","color_transfer":"smpte2084","avg_frame_rate":"24000/1001","field_order":"unknown",
		 "side_data_list":[{"side_data_type":"DOVI configuration record","dv_bl_signal_compatibility_id":1}],"disposition":{"default":1}},
		{"codec_type":"audio","codec_name":"eac3","channels":6,"channel_layout":"5.1(side)","sample_rate":"48000","tags":{"language":"por","title":"Dobrado"},"disposition":{"default":1}},
		{"codec_type":"subtitle","codec_name":"subrip","tags":{"LANGUAGE":"und"},"disposition":{"forced":1}},
		{"codec_type":"attachment","codec_name":"ttf"},
		{"codec_type":"video","codec_name":"mjpeg","disposition":{"attached_pic":1}}],
		"chapters":[{"start_time":"61.5","tags":{"title":"Two"}}],"format":{"duration":"7200.5","bit_rate":"25000000"}}`))
	if err != nil || seconds != 7200.5 || in.Bitrate != 25_000_000 || len(in.Streams) != 5 || in.Chapters[0] != (chapter{61.5, "Two"}) {
		t.Fatalf("%+v %v %v", in, seconds, err)
	}
	v, a, s := in.Streams[0], in.Streams[1], in.Streams[2]
	if v.Range != "DOVIWithHDR10" || v.Bits != 10 || v.FPS < 23.97 || v.FPS > 23.98 || v.Interlace || a.Lang != "por" || a.Channels != 6 || s.Lang != "" || !s.Forced ||
		in.Streams[3].Type != "other" || in.Streams[4].Type != "picture" {
		t.Errorf("%+v", in.Streams)
	}
	if _, _, err := readProbe([]byte("x")); err == nil {
		t.Error("nonsense read")
	}
}
