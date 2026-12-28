package music

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/GatoSerio/browsy/internal/mediatags"
)

type source struct {
	id       int64
	at       place
	bitrate  int
	duration float64
	lrc      string
}

// source finds a song's file, if the person sees it.
func (c *call) source(id string) (s source, err error) {
	if s.id, err = c.songID(id); err != nil {
		return s, err
	}
	w, args := c.where(`f.id = ?`, s.id)
	err = c.DB().QueryRowContext(c.r.Context(), `SELECT f.disk, f.path, f.bitrate, f.duration, f.lrc FROM music_songs f WHERE `+w, args...).Scan(&s.at.disk, &s.at.path, &s.bitrate, &s.duration, &s.lrc)
	if errors.Is(err, sql.ErrNoRows) {
		err = errUnknown
	}
	return s, err
}

func (c *call) download() (obj, error) {
	s, err := c.source(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	var title, artist, album string
	if err := c.DB().QueryRowContext(c.r.Context(), `SELECT title, artist, album FROM music_songs WHERE id = ?`, s.id).Scan(&title, &artist, &album); err != nil {
		return nil, err
	}
	c.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": savedAs(shown(artist), album, title) + strings.ToLower(path.Ext(s.at.path))}))
	o, err := c.whole(s)
	if err != nil {
		c.w.Header().Del("Content-Disposition") // the answer is what went wrong
	}
	return o, err
}

// savedAs is what a downloaded song is called, without its extension:
// "Artist - Album - Title", leaving out what isn't known. What a disk or
// Windows doesn't take in a name becomes a space or goes.
func savedAs(parts ...string) string {
	var out []string
	for _, p := range parts {
		p = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
				return ' '
			}
			return r
		}, strings.ToValidUTF8(p, ""))
		p = strings.Join(strings.Fields(p), " ")
		// Disks take 255 bytes for the whole name.
		if len(p) > 75 {
			p = strings.TrimSpace(strings.ToValidUTF8(p[:75], ""))
		}
		if p != "" && p != unknownAlbum && p != unknownArtist {
			out = append(out, p)
		}
	}
	return strings.TrimLeft(strings.Join(out, " - "), ".")
}

// whole sends the file as it is.
func (c *call) whole(s source) (obj, error) {
	f, err := c.Open(s.at.disk, s.at.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	h := c.w.Header()
	h.Set("Content-Type", audio[formatOf(s.at.path)])
	// Private, but kept: apps come back for more of the same song.
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+strconv.FormatInt(s.id, 36)+"-"+strconv.FormatInt(stampOf(st).ctime, 36)+`"`)
	http.ServeContent(c.w, c.r, "", st.ModTime(), f)
	return sent, nil
}

// How each kind of file is given to ffmpeg. It is never left to guess: some
// formats make it open other files.
var demuxers = map[string]string{"mp3": "mp3", "flac": "flac", "m4a": "mov", "aac": "aac", "ogg": "ogg", "oga": "ogg", "opus": "ogg", "wav": "wav"}

type encoder struct {
	args []string
	kind string
	rate int // kbit/s, when the app doesn't say
}

var encoders = map[string]encoder{
	"mp3":  {[]string{"-c:a", "libmp3lame", "-f", "mp3"}, "audio/mpeg", 192},
	"opus": {[]string{"-c:a", "libopus", "-f", "ogg"}, "audio/ogg", 128},
	"aac":  {[]string{"-c:a", "aac", "-f", "adts"}, "audio/aac", 160},
}

// stream sends a song to be played: as it is, or smaller if the app asks
// (on mobile data), or in another format.
func (c *call) stream() (obj, error) {
	s, err := c.source(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	have := formatOf(s.at.path)
	want := strings.ToLower(c.q.Get("format"))
	most := c.num("maxBitRate", 0, 320)
	fits := most == 0 || s.bitrate > 0 && s.bitrate <= most
	if t, err := strconv.ParseFloat(c.q.Get("timeOffset"), 64); err == nil && t > 0 && (most > 0 || want != "") {
		fits = false // only a converted one can start further on
	}
	if want == "ogg" || want == "oga" {
		want = "opus"
	}
	if want == "raw" || c.ffmpeg == "" || fits && (want == "" || want == have || encoders[want].kind == "") {
		return c.whole(s)
	}
	enc, ok := encoders[want]
	if !ok {
		enc = encoders["mp3"]
	}
	rate := enc.rate
	if most > 0 {
		rate = max(most, 32)
	}
	done, ok := c.making.Try(c.user.ID)
	if !ok {
		return c.whole(s) // busy: bigger, but it plays
	}
	defer done()
	c.w.Header().Set("Content-Type", enc.kind)
	c.w.Header().Set("Accept-Ranges", "none")
	c.w.Header().Set("Cache-Control", "no-store")
	if c.r.Method == http.MethodHead {
		return sent, nil
	}
	f, err := c.Open(s.at.disk, s.at.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	args := []string{"-v", "error", "-nostdin", "-threads", "1"}
	if t, err := strconv.ParseFloat(c.q.Get("timeOffset"), 64); err == nil && t > 0 && t < 1e6 {
		args = append(args, "-ss", strconv.FormatFloat(t, 'f', 3, 64))
	}
	args = append(args, "-protocol_whitelist", "file", "-f", demuxers[have], "-i", "file:/proc/self/fd/3",
		"-map", "0:a:0", "-map_metadata", "-1", "-b:a", strconv.Itoa(rate)+"k", "-ac", "2")
	args = append(append(args, enc.args...), "pipe:1")
	cmd := exec.CommandContext(c.r.Context(), c.ffmpeg, args...)
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var said bytes.Buffer
	cmd.Stderr = &limitWriter{&said, 2000}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	n, copyErr := io.Copy(c.w, out)
	if copyErr != nil {
		cmd.Process.Kill()
	}
	err = cmd.Wait()
	if err != nil && c.r.Context().Err() == nil && copyErr == nil {
		slog.Warn("music: not converted", "path", s.at.path, "err", err, "ffmpeg", said.String())
		if n == 0 {
			c.w.Header().Del("Accept-Ranges")
			return c.whole(s)
		}
		panic(http.ErrAbortHandler) // half a song mustn't look like a whole one
	}
	return sent, nil
}

type limitWriter struct {
	b    *bytes.Buffer
	most int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	l.b.Write(p[:min(len(p), max(l.most-l.b.Len(), 0))])
	return len(p), nil
}

// coverArt sends the picture of a song, album, artist or playlist.
func (c *call) coverArt() (obj, error) {
	id := c.q.Get("id")
	more, args := "", []any{}
	switch {
	case id == "":
		return nil, errMissing
	case strings.HasPrefix(id, "al-"):
		more, args = `f.album_key = ?`, []any{id[3:]}
	case strings.HasPrefix(id, "ar-"):
		id, _, _ = strings.Cut(id, "_")
		if ok, err := c.photo(id[3:]); ok || err != nil {
			return sent, err
		}
		more, args = `f.id IN (SELECT song_id FROM music_artists WHERE key = ? AND album = 1)`, []any{id[3:]}
	case strings.HasPrefix(id, "pl-"):
		n, err := playlistID(id)
		if err != nil {
			return nil, err
		}
		more, args = `f.id IN (SELECT s.song_id FROM music_playlist_songs s JOIN music_playlists p ON p.id = s.playlist_id WHERE p.id = ? AND (p.user_id = ? OR p.public))`, []any{n, c.user.ID}
	default:
		song, _, _ := strings.Cut(id, "_")
		n, err := c.songID(song)
		if err != nil {
			return nil, err
		}
		// The song itself, or one of the album with the same picture that
		// the person sees.
		more, args = `f.id = ? OR f.art = ?`, []any{n, n}
	}
	w, all := c.where(`f.art > 0 AND (`+more+`)`, args...)
	var at place
	var cover string
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT f.disk, f.path, f.cover FROM music_songs f WHERE `+w+` ORDER BY f.art = f.id DESC, f.id LIMIT 1`, all...).Scan(&at.disk, &at.path, &cover)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errUnknown
	}
	if err != nil {
		return nil, err
	}
	if chosen(cover) {
		return c.chosenCover(cover[1:])
	}
	if cover != "" {
		at.path = cover
	}
	size := "1600"
	switch n := c.num("size", 0, 4000); {
	case n > 0 && n <= 256:
		size = "256"
	case n > 0 && n <= 600:
		size = "600"
	}
	r := c.r.Clone(c.r.Context())
	r.URL.RawQuery = "size=" + size
	c.Thumb(c.w, r, at.disk, at.path)
	return sent, nil
}

// ---- lyrics ----

type lyricLine struct {
	at   int // ms; -1 if it has no time
	text string
}

const maxLyrics = 1 << 20

// words finds a song's lyrics: the file beside it, or its tags.
func (c *call) words(s source) (string, error) {
	if s.lrc != "" && c.CanRead(c.r, s.at.disk, s.lrc) {
		if b, err := openPlain(c.library, s.at.disk, s.lrc, maxLyrics); err == nil {
			if t := strings.TrimSpace(textOf(b)); t != "" {
				return t, nil
			}
		}
	}
	f, err := c.Open(s.at.disk, s.at.path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	info, err := mediatags.Read(f, st.Size())
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(info.Lyrics), nil
}

// textOf decodes a text file: UTF-8, UTF-16 with a mark, or Latin-1.
func textOf(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF) {
		little := b[0] == 0xFF
		var u []uint16
		for i := 2; i+1 < len(b); i += 2 {
			if little {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			}
		}
		return string(utf16.Decode(u))
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if utf8.Valid(b) {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, x := range b {
		r[i] = rune(x)
	}
	return string(r)
}

var (
	lrcTime = regexp.MustCompile(`^\s*\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	lrcNote = regexp.MustCompile(`^\s*\[([a-zA-Z#]+):(.*)\]\s*$`)
	lrcWord = regexp.MustCompile(`<\d{1,3}:\d{1,2}(?:[.:]\d{1,3})?>`)
)

// What a song's words can have. A line of an .lrc is shown at each of its
// times, so a small file could make a very long answer.
const (
	mostLines    = 5000
	longestLine  = 1000
	longestWords = 1 << 20
)

// parseLyrics reads the lines, with the times of an .lrc if it has them.
func parseLyrics(s string) (lines []lyricLine, synced bool) {
	offset, size := 0, 0
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if len(lines) >= mostLines || size > longestWords {
			break
		}
		if m := lrcNote.FindStringSubmatch(l); m != nil && lrcTime.FindString(l) == "" {
			if strings.EqualFold(m[1], "offset") {
				offset, _ = strconv.Atoi(strings.TrimSpace(m[2]))
			}
			continue
		}
		var times []int
		for {
			m := lrcTime.FindStringSubmatch(l)
			if m == nil || len(times) > 100 {
				break
			}
			min, _ := strconv.Atoi(m[1])
			sec, _ := strconv.Atoi(m[2])
			ms, _ := strconv.Atoi((m[3] + "000")[:3])
			times = append(times, (min*60+sec)*1000+ms)
			l = l[len(m[0]):]
		}
		if len(times) > 0 {
			synced = true
			l = lrcWord.ReplaceAllString(l, "")
		} else {
			times = append(times, -1)
		}
		text := strings.ToValidUTF8(strings.TrimSpace(l[:min(len(l), longestLine)]), "")
		for _, t := range times {
			lines = append(lines, lyricLine{t, text})
			size += len(text)
		}
	}
	if synced {
		lines = slices.DeleteFunc(lines, func(l lyricLine) bool { return l.at < 0 })
		for i := range lines { // a positive offset shows them sooner
			lines[i].at = max(lines[i].at-offset, 0)
		}
		slices.SortStableFunc(lines, func(a, b lyricLine) int { return a.at - b.at })
	}
	return lines, synced
}

func (c *call) lyricsByID() (obj, error) {
	s, err := c.source(c.q.Get("id"))
	if err != nil {
		return nil, err
	}
	text, err := c.words(s)
	if err != nil {
		return nil, err
	}
	sets := []obj{}
	if text != "" {
		lines, synced := parseLyrics(text)
		out := []obj{}
		for _, l := range lines {
			o := obj{"value": l.text}
			if synced {
				o["start"] = l.at
			}
			out = append(out, o)
		}
		sets = append(sets, obj{"lang": "xxx", "synced": synced, "line": out})
	}
	return obj{"lyricsList": obj{"structuredLyrics": sets}}, nil
}

// lyrics is the older way: by artist and title, without times.
func (c *call) lyrics() (obj, error) {
	artist, title := fold(c.q.Get("artist")), fold(c.q.Get("title"))
	found := obj{"lyrics": obj{}}
	if title == "" {
		return found, nil
	}
	w, args := c.where(`f.sort_title = ? AND instr(f.find, ?) > 0`, title, artist)
	var id int64
	err := c.DB().QueryRowContext(c.r.Context(), `SELECT f.id FROM music_songs f WHERE `+w+` ORDER BY f.lrc = '', f.id LIMIT 1`, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return found, nil
	}
	if err != nil {
		return nil, err
	}
	s, err := c.source(strconv.FormatInt(id, 10))
	if err != nil {
		return nil, err
	}
	text, err := c.words(s)
	if err != nil || text == "" {
		return found, err
	}
	lines, _ := parseLyrics(text)
	var plain []string
	for _, l := range lines {
		plain = append(plain, l.text)
	}
	return obj{"lyrics": obj{"artist": c.q.Get("artist"), "title": c.q.Get("title"), "value": strings.TrimSpace(strings.Join(plain, "\n"))}}, nil
}
