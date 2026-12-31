package movies

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// ---- what is in a film's file ----

var streamTypes = map[string]string{"video": "Video", "audio": "Audio", "subtitle": "Subtitle", "picture": "EmbeddedImage", "other": "Data"}

// Subtitles that are words; the others are pictures of them.
var textSubs = map[string]bool{"subrip": true, "ass": true, "ssa": true, "webvtt": true, "mov_text": true, "text": true}

// What people call the languages they are likeliest to meet.
var langShown = map[string]string{
	"por": "Português", "eng": "English", "spa": "Español", "fra": "Français", "deu": "Deutsch", "ita": "Italiano", "nld": "Nederlands",
	"jpn": "日本語", "kor": "한국어", "zho": "中文", "rus": "Русский", "swe": "Svenska", "dan": "Dansk", "nor": "Norsk", "fin": "Suomi", "pol": "Polski",
}

func shownLang(code string) string {
	if n := langShown[code]; n != "" {
		return n
	}
	return strings.ToUpper(code)
}

// shown is the line an app's menu has for a stream.
func shown(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " - ")
}

func flags(forced, deaf, isDefault bool) string {
	var out []string
	if forced {
		out = append(out, "Forced")
	}
	if deaf {
		out = append(out, "SDH")
	}
	if isDefault {
		out = append(out, "Default")
	}
	return strings.Join(out, ", ")
}

func streamOf(i int, s stream) obj {
	o := obj{
		"Index": i, "Type": streamTypes[s.Type], "Codec": s.Codec, "Title": s.Title, "Language": s.Lang, "IsDefault": s.Default, "IsForced": s.Forced,
		"IsHearingImpaired": s.Deaf, "IsInterlaced": s.Interlace, "IsExternal": false, "IsTextSubtitleStream": textSubs[s.Codec],
		"SupportsExternalStream": false, "VideoRange": "Unknown", "VideoRangeType": "Unknown", "AudioSpatialFormat": "None",
	}
	if s.Profile != "" {
		o["Profile"] = s.Profile
	}
	if s.Bitrate > 0 {
		o["BitRate"] = s.Bitrate
	}
	codec := strings.ToUpper(s.Codec)
	switch s.Type {
	case "video":
		o["Width"], o["Height"], o["AspectRatio"], o["Level"], o["BitDepth"], o["PixelFormat"] = s.Width, s.Height, s.Aspect, s.Level, s.Bits, s.Pixels
		if s.FPS > 0 {
			o["AverageFrameRate"], o["RealFrameRate"], o["ReferenceFrameRate"] = s.FPS, s.FPS, s.FPS
		}
		o["VideoRange"], o["VideoRangeType"] = "SDR", "SDR"
		if s.Range != "" {
			o["VideoRange"], o["VideoRangeType"] = "HDR", s.Range
		}
		o["DisplayTitle"] = shown(strconv.Itoa(s.Height)+"p "+codec, s.Range)
	case "audio":
		o["Channels"], o["ChannelLayout"], o["SampleRate"] = s.Channels, s.Layout, s.Rate
		if strings.Contains(s.Profile, "Atmos") {
			o["AudioSpatialFormat"] = "DolbyAtmos"
		} else if strings.Contains(s.Profile, "DTS:X") {
			o["AudioSpatialFormat"] = "DTSX"
		}
		o["DisplayTitle"] = shown(shownLang(s.Lang), s.Title, codec, s.Layout, flags(false, false, s.Default))
	case "subtitle":
		o["DeliveryMethod"] = "Embed"
		o["DisplayTitle"] = shown(shownLang(s.Lang), s.Title, flags(s.Forced, s.Deaf, s.Default), codec)
	}
	return o
}

// read is what is known to be in a film's file, and beside it.
func (f *film) read() (in inside, subs []subtitle, err error) {
	return in, subs, cmp.Or(json.Unmarshal([]byte(f.inside), &in), json.Unmarshal([]byte(f.subs), &subs))
}

// source describes a film's file, as it will be played. The place of a stream
// in the list is its number: apps count on it.
func (c *call) source(f *film) (obj, inside, error) {
	in, subs, err := f.read()
	if err != nil {
		return nil, in, err
	}
	streams := []obj{}
	audio, sub := -1, -1
	for i, s := range in.Streams {
		streams = append(streams, streamOf(i, s))
		if s.Type == "audio" && (audio < 0 || s.Default && !in.Streams[audio].Default) {
			audio = i
		}
		if s.Type == "subtitle" && s.Forced && sub < 0 {
			sub = i
		}
	}
	ticket := c.ticket(c.key)
	for i, s := range subs {
		n := len(in.Streams) + i
		ext := formatOf(s.Path)
		streams = append(streams, obj{
			"Index": n, "Type": "Subtitle", "Codec": subtitles[ext].codec, "Title": s.Title, "Language": s.Lang, "IsDefault": s.Default, "IsForced": s.Forced,
			"IsHearingImpaired": s.Deaf, "IsInterlaced": false, "IsExternal": true, "IsTextSubtitleStream": true, "SupportsExternalStream": true,
			"VideoRange": "Unknown", "VideoRangeType": "Unknown", "AudioSpatialFormat": "None", "Path": nameOf(s.Path), "DeliveryMethod": "External", "IsExternalUrl": false,
			"DeliveryUrl":  "/Videos/" + f.uid + "/" + f.uid + "/Subtitles/" + strconv.Itoa(n) + "/0/Stream." + ext + "?tag=" + ticket,
			"DisplayTitle": shown(shownLang(s.Lang), s.Title, flags(s.Forced, s.Deaf, s.Default), strings.ToUpper(ext)),
		})
	}
	o := obj{
		"Protocol": "File", "Id": f.uid, "Path": nameOf(f.path), "Type": "Default", "Container": formatOf(f.path), "Size": f.size, "Name": stem(nameOf(f.path)),
		"IsRemote": false, "ETag": ticket, "ReadAtNativeFramerate": false, "IgnoreDts": false, "IgnoreIndex": false, "GenPtsInput": false,
		"SupportsTranscoding": false, "SupportsDirectStream": false, "SupportsDirectPlay": true, "IsInfiniteStream": false, "RequiresOpening": false,
		"RequiresClosing": false, "RequiresLooping": false, "SupportsProbing": true, "VideoType": "VideoFile", "MediaStreams": streams,
		"MediaAttachments": []obj{}, "Formats": []string{}, "RequiredHttpHeaders": obj{}, "TranscodingSubProtocol": "http", "HasSegments": false,
	}
	if f.seconds > 0 {
		o["RunTimeTicks"] = ticks(f.seconds)
	}
	if in.Bitrate > 0 {
		o["Bitrate"] = in.Bitrate
	}
	if audio >= 0 {
		o["DefaultAudioStreamIndex"] = audio
	}
	if sub >= 0 {
		o["DefaultSubtitleStreamIndex"] = sub
	}
	return o, in, nil
}

// playbackInfo tells an app how to play a film: as it is. An app that tried
// that and couldn't asks again without it, and is told there is no other way.
func (c *call) playbackInfo() (any, error) {
	if song := c.songID(chi.URLParam(c.r, "id")); song != "" {
		s, err := c.song(song)
		if err != nil {
			return nil, err
		}
		o := c.songItem(s)
		return obj{"MediaSources": o["MediaSources"], "PlaySessionId": o["Id"]}, nil
	}
	f, err := c.film()
	if err != nil {
		return nil, err
	}
	var req struct {
		EnableDirectPlay                      *bool
		AudioStreamIndex, SubtitleStreamIndex *int
	}
	if c.r.Method == http.MethodPost {
		if err := readBody(c.r, &req); err != nil {
			return nil, err
		}
	}
	if _, ok, err := c.mayWatch(c.r); err != nil {
		return nil, err
	} else if !ok {
		return obj{"MediaSources": []obj{}, "PlaySessionId": f.uid, "ErrorCode": "NotAllowed"}, nil
	}
	o, in, err := c.source(f)
	if err != nil {
		return nil, err
	}
	if req.EnableDirectPlay != nil && !*req.EnableDirectPlay {
		o["SupportsDirectPlay"] = false
	}
	if i := req.AudioStreamIndex; i != nil && *i >= 0 && *i < len(in.Streams) && in.Streams[*i].Type == "audio" {
		o["DefaultAudioStreamIndex"] = *i
	}
	if i := req.SubtitleStreamIndex; i != nil {
		o["DefaultSubtitleStreamIndex"] = *i
	}
	return obj{"MediaSources": []obj{o}, "PlaySessionId": f.uid}, nil
}

// ---- the files ----

const maxSpeedTest = 100_000_000 // as in Jellyfin

// speedTest sends as many bytes as asked: some apps time that before a film.
func (c *call) speedTest() error {
	size := 100 << 10
	if s := c.q.Get("size"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxSpeedTest {
			return refused(http.StatusBadRequest)
		}
		size = n
	}
	c.w.Header().Set("Content-Type", "application/octet-stream")
	c.w.Header().Set("Content-Length", strconv.Itoa(size))
	// At random, so that nothing on the way can make it smaller.
	some := make([]byte, 64<<10)
	_, _ = rand.Read(some)
	for size > 0 {
		n, err := c.w.Write(some[:min(size, len(some))])
		if err != nil {
			break // it has gone
		}
		size -= n
	}
	return nil
}

// stream sends the film's file as it is, or the part asked for.
func (c *call) stream() error {
	f, err := c.film()
	if err != nil {
		return err
	}
	return c.sendFilm(c.w, c.r, f)
}

func (l *library) sendFilm(w http.ResponseWriter, req *http.Request, f *film) error {
	until, ok, err := l.mayWatch(req)
	if err != nil {
		return err
	}
	if !ok {
		return refused(http.StatusForbidden)
	}
	r, err := l.Open(f.disk, f.path)
	if err != nil {
		return notFound
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", video[formatOf(f.path)].kind)
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+strconv.FormatInt(st.ModTime().UnixNano(), 36)+"-"+strconv.FormatInt(st.Size(), 36)+`"`)
	var from io.ReadSeeker = r
	if !until.IsZero() {
		from = timed{r, until}
	}
	http.ServeContent(w, req, "", st.ModTime(), from)
	return nil
}

const maxSubtitle = 10 << 20

// subtitle sends one beside the film.
func (c *call) subtitle() error {
	f, err := c.film()
	if err != nil {
		return err
	}
	in, subs, err := f.read()
	if err != nil {
		return err
	}
	i, err := strconv.Atoi(chi.URLParam(c.r, "index"))
	if i -= len(in.Streams); err != nil || i < 0 || i >= len(subs) {
		return notFound
	}
	p := subs[i].Path
	if formatOf(p) != chi.URLParam(c.r, "ext") || !c.CanRead(c.r, f.disk, p) {
		return notFound
	}
	b, err := c.readSubtitle(f.disk, p)
	if err != nil {
		return err
	}
	c.w.Header().Set("Content-Type", subtitles[formatOf(p)].kind+"; charset=utf-8")
	c.w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(c.w, c.r, "", time.Time{}, bytes.NewReader(b))
	return nil
}

func (l *library) readSubtitle(disk, p string) ([]byte, error) {
	r, err := l.Open(disk, p)
	if err != nil {
		return nil, notFound
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxSubtitle))
	return inUTF8(b), err
}

// inUTF8: players take subtitles for UTF-8, and old ones are in the letters
// of Windows, where ã and ç come out wrong.
func inUTF8(b []byte) []byte {
	if bytes.HasPrefix(b, []byte{0xff, 0xfe}) || bytes.HasPrefix(b, []byte{0xfe, 0xff}) {
		if out, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().Bytes(b); err == nil {
			return out
		}
	}
	if utf8.Valid(b) {
		return b
	}
	out, err := charmap.Windows1252.NewDecoder().Bytes(b)
	if err != nil {
		return b
	}
	return out
}

// picture sends the poster, a frame of the film if it has none, or the
// picture behind it.
func (c *call) picture() error {
	if song := c.songID(chi.URLParam(c.r, "id")); song != "" {
		if chi.URLParam(c.r, "type") != "primary" {
			return notFound
		}
		c.Songs(c.r).SendPicture(c.w, c.r, song)
		return nil
	}
	f, err := c.any()
	if err == error(notFound) {
		p, _, err := c.personHere(chi.URLParam(c.r, "id"))
		if err != nil {
			return err
		}
		return c.sendPerson(p)
	}
	if err != nil {
		return err
	}
	if i := chi.URLParam(c.r, "index"); i != "" && i != "0" {
		return notFound
	}
	disk, p, size := f.disk, "", "600"
	switch chi.URLParam(c.r, "type") {
	case "primary":
		if disk, p, err = c.posterOf(f); err != nil {
			return err
		}
	case "backdrop":
		p, size = f.backdrop, "1600"
	}
	if p == "" {
		return notFound
	}
	return c.sendPicture(c.w, c.r, disk, p, size)
}

// posterOf is where to find a poster: a film without one shows a frame, and a
// series what its first episode does.
func (c *call) posterOf(f *film) (disk, p string, err error) {
	if p = cmp.Or(f.poster, f.path); p != "" || f.kind != "Series" {
		return f.disk, p, nil
	}
	first, err := c.filmsOf(c.r, `f.show_id = ?`, f.id)
	if err != nil || len(first) == 0 {
		return "", "", err
	}
	return first[0].disk, cmp.Or(first[0].poster, first[0].path), nil
}

func (l *library) sendPicture(w http.ResponseWriter, req *http.Request, disk, p, size string) error {
	w.Header().Del("Cache-Control")
	if isOnline(p) {
		wide := map[string]string{"600": "w500", "1600": "w1280"}
		return l.sendOnline(w, req, p, cmp.Or(wide[size], "w342"))
	}
	r := req.Clone(req.Context())
	r.URL.RawQuery = "size=" + size
	l.Thumb(w, r, disk, p)
	return nil
}

// ---- where they are in it ----

// A film left near its start wasn't begun, and one left in the credits was seen.
const (
	begun     = 0.03
	begunMost = 60 // seconds, however long the film is
	almost    = 0.92
)

type report struct {
	ItemID        string `json:"ItemId"`
	PositionTicks *int64
	Failed        bool
	IsPaused      bool
	IsMuted       bool
	VolumeLevel   *float64 // 0 to 100
}

// report is what an app says about what it plays; no film if it is a song.
func (c *call) report(over bool) (*film, *report, error) {
	var req report
	if err := readBody(c.r, &req); err != nil {
		return nil, nil, err
	}
	if song := c.songID(req.ItemID); song != "" {
		return nil, &req, c.hears(song, &req, over)
	}
	f, err := c.filmBy(req.ItemID)
	if err == nil {
		c.sees(f, &req, over)
	}
	return f, &req, err
}

// playing: the film began, or goes on. If the TV is turned off, this is the
// last that is heard of it.
func (c *call) playing() (any, error) {
	f, req, err := c.report(false)
	if err != nil || f == nil {
		return nil, err
	}
	return nil, c.setPlace(f, req.PositionTicks, false)
}

func (c *call) stopped() (any, error) {
	f, req, err := c.report(true)
	if err != nil || f == nil {
		return nil, err
	}
	if req.Failed {
		return nil, nil
	}
	return nil, c.setPlace(f, req.PositionTicks, true)
}

// setPlace keeps where someone is in a film. done: they stopped there.
func (c *call) setPlace(f *film, at *int64, done bool) error {
	return c.setPlaceAt(f, at, done, time.Now())
}

// setPlaceAt is setPlace for what a device without a connection kept until now.
func (c *call) setPlaceAt(f *film, at *int64, done bool, when time.Time) error {
	ctx, cancel := background(c.r)
	defer cancel()
	if when.Unix() < f.played { // something newer is known
		return nil
	}
	was := f.position
	f.place(at)
	f.played = when.Unix()
	if f.atEnd() {
		f.position, f.seen = 0, true
		if err := c.sawIt(ctx, f, when); err != nil {
			return err
		}
		if done {
			f.plays++
		}
	} else if done && f.position == 0 && was == 0 && f.plays == 0 {
		f.played = 0 // only looked in
	}
	return c.keep(ctx, f)
}

func (f *film) atEnd() bool { return f.seconds > 0 && f.position >= f.seconds*almost }

func (f *film) place(at *int64) {
	if at == nil || *at < 0 {
		return
	}
	s := float64(*at) / ticksPerSecond
	if f.seconds > 0 && s < min(f.seconds*begun, begunMost) || f.seconds == 0 && s < begunMost {
		s = 0
	}
	f.position = s
}
