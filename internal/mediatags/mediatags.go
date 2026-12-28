// Package mediatags reads the tags of music files: title, artist, album,
// track and disc numbers, year, genre, lyrics, whether there is cover art,
// and the length and quality of the audio. It reads MP3 (ID3v1 and ID3v2.2
// to 2.4), FLAC, Ogg Vorbis and Opus, MP4/M4A (AAC and ALAC) and WAV, with
// nothing but the standard library, and reads only the parts it needs.
//
// Files are read defensively: every offset is checked, loops are bounded,
// and a broken or hostile file gives an error or less information, never a
// panic or a long read.
package mediatags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Info is what a music file says about itself. Empty fields are left out.
type Info struct {
	Title       string  `json:"title,omitempty"`
	Artist      string  `json:"artist,omitempty"`
	Album       string  `json:"album,omitempty"`
	AlbumArtist string  `json:"albumArtist,omitempty"`
	Composer    string  `json:"composer,omitempty"`
	Genre       string  `json:"genre,omitempty"`
	Year        string  `json:"year,omitempty"`
	Track       int     `json:"track,omitempty"`
	TrackTotal  int     `json:"trackTotal,omitempty"`
	Disc        int     `json:"disc,omitempty"`
	DiscTotal   int     `json:"discTotal,omitempty"`
	Comment     string  `json:"comment,omitempty"`
	Lyrics      string  `json:"lyrics,omitempty"`
	Picture     bool    `json:"picture,omitempty"`  // has cover art
	Duration    float64 `json:"duration,omitempty"` // seconds
	Bitrate     int     `json:"bitrate,omitempty"`  // kbit/s
	SampleRate  int     `json:"sampleRate,omitempty"`
	Channels    int     `json:"channels,omitempty"`
	Bits        int     `json:"bits,omitempty"`
	Codec       string  `json:"codec,omitempty"` // "MP3", "FLAC", "AAC"…

	PictureSize int64   `json:"-"` // bytes: another cover is (nearly) never as big
	BPM         float64 `json:"bpm,omitempty"`
	ISRC        string  `json:"isrc,omitempty"`
	Compilation bool    `json:"compilation,omitempty"`
	ReleaseType string  `json:"releaseType,omitempty"` // "album", "single", "ep", "album; compilation"…
	// Loudness (ReplayGain): how much to turn the song up or down, in dB,
	// and its loudest sample. nil when the file doesn't say.
	TrackGain *float64 `json:"trackGain,omitempty"`
	TrackPeak *float64 `json:"trackPeak,omitempty"`
	AlbumGain *float64 `json:"albumGain,omitempty"`
	AlbumPeak *float64 `json:"albumPeak,omitempty"`

	Brainz Brainz `json:"-"`

	all *everything // nil unless every tag is wanted
}

// Brainz is what MusicBrainz calls the song, as taggers such as Picard write
// it. Only what looks like one of its numbers is here.
type Brainz struct {
	Recording    string   `json:"recording_mbid,omitempty"`
	Track        string   `json:"track_mbid,omitempty"` // the recording, on this release
	Release      string   `json:"release_mbid,omitempty"`
	ReleaseGroup string   `json:"release_group_mbid,omitempty"`
	Artists      []string `json:"artist_mbids,omitempty"`
}

// Tidy leaves only what looks like MusicBrainz's numbers.
func (b Brainz) Tidy() Brainz {
	one := func(s string) string { return strings.Join(numbersOf(s)[:min(1, len(numbersOf(s)))], "") }
	return Brainz{one(b.Recording), one(b.Track), one(b.Release), one(b.ReleaseGroup), numbersOf(strings.Join(b.Artists, ";"))}
}

// numbersOf finds MusicBrainz numbers in a tag: "a; b", or "a/b" in ID3v2.3.
func numbersOf(v string) (out []string) {
	for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '/' || r == ',' || r == ' ' || r == 0 }) {
		if s = strings.ToLower(s); isNumber(s) && len(out) < 100 {
			out = append(out, s)
		}
	}
	return out
}

func isNumber(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range []byte(s) {
		if dash := i == 8 || i == 13 || i == 18 || i == 23; dash != (c == '-') || !dash && !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// picture notes a picture of n bytes: the first one counts.
func (info *Info) picture(n int64) {
	info.Picture = true
	if info.PictureSize == 0 {
		info.PictureSize = n
	}
}

// more sets what files of several kinds keep under the same names.
func (info *Info) more(key, v string) {
	number := func(max float64) *float64 {
		s, _, _ := strings.Cut(strings.TrimSpace(v), " ") // "-7.03 dB"
		x, err := strconv.ParseFloat(s, 64)
		if err != nil || !(x > -max && x < max) {
			return nil
		}
		return &x
	}
	brainz := func(at *string) {
		if n := numbersOf(v); len(n) > 0 && *at == "" {
			*at = n[0]
		}
	}
	switch strings.ToUpper(key) {
	// What Vorbis comments call a track is the recording.
	case "MUSICBRAINZ_TRACKID", "MUSICBRAINZ TRACK ID":
		brainz(&info.Brainz.Recording)
	case "MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ RELEASE TRACK ID":
		brainz(&info.Brainz.Track)
	case "MUSICBRAINZ_ALBUMID", "MUSICBRAINZ ALBUM ID":
		brainz(&info.Brainz.Release)
	case "MUSICBRAINZ_RELEASEGROUPID", "MUSICBRAINZ RELEASE GROUP ID":
		brainz(&info.Brainz.ReleaseGroup)
	case "MUSICBRAINZ_ARTISTID", "MUSICBRAINZ ARTIST ID":
		if info.Brainz.Artists == nil {
			info.Brainz.Artists = numbersOf(v)
		}
	case "BPM", "TEMPO", "TBPM", "TBP":
		if x := number(1000); x != nil && *x > 0 && info.BPM == 0 {
			info.BPM = *x
		}
	case "ISRC", "TSRC", "TRC":
		// Several, or none: the first that looks like one.
		for _, s := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '/' || r == ',' || r == ' ' }) {
			if s = strings.ToUpper(strings.ReplaceAll(s, "-", "")); len(s) == 12 && info.ISRC == "" {
				info.ISRC = s
			}
		}
	case "COMPILATION", "TCMP", "TCP":
		info.Compilation = strings.TrimSpace(v) == "1"
	case "RELEASETYPE", "MUSICBRAINZ ALBUM TYPE", "MUSICBRAINZ_ALBUMTYPE":
		if info.ReleaseType == "" {
			info.ReleaseType = strings.ToLower(strings.TrimSpace(v))
		}
	case "REPLAYGAIN_TRACK_GAIN":
		info.TrackGain = number(100)
	case "REPLAYGAIN_TRACK_PEAK":
		info.TrackPeak = number(100)
	case "REPLAYGAIN_ALBUM_GAIN":
		info.AlbumGain = number(100)
	case "REPLAYGAIN_ALBUM_PEAK":
		info.AlbumPeak = number(100)
	}
}

var ErrNone = errors.New("not a music file Browsy can read")

const (
	maxField = 1 << 20 // one tag value (lyrics can be long)
	maxBoxes = 2000
)

// Read reads a music file's tags from r, a file of the given size.
func Read(r io.ReaderAt, size int64) (*Info, error) {
	info := &Info{}
	if err := read(r, size, info); err != nil {
		return nil, err
	}
	return info, nil
}

func read(r io.ReaderAt, size int64, info *Info) error {
	head := readAt(r, 0, 12, size)
	if len(head) < 4 {
		return ErrNone
	}
	var err error
	switch {
	case bytes.HasPrefix(head, []byte("ID3")):
		end := readID3v2(r, 0, size, info)
		// FLAC files sometimes carry an ID3 tag in front.
		if bytes.Equal(readAt(r, end, 4, size), []byte("fLaC")) {
			err = readFLAC(r, end, size, info)
		} else {
			readMPEG(r, end, size, info)
		}
		readID3v1(r, size, info)
	case bytes.HasPrefix(head, []byte("fLaC")):
		err = readFLAC(r, 0, size, info)
	case bytes.HasPrefix(head, []byte("OggS")):
		err = readOgg(r, size, info)
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		err = readMP4(r, size, info)
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		err = readWAV(r, size, info)
	case head[0] == 0xFF && head[1]&0xE0 == 0xE0:
		if !readMPEG(r, 0, size, info) {
			return ErrNone
		}
		readID3v1(r, size, info)
	default:
		return ErrNone
	}
	if err != nil {
		return err
	}
	if info.Bitrate == 0 && info.Duration > 0 {
		info.Bitrate = int(float64(size) * 8 / info.Duration / 1000)
	}
	return nil
}

// readAt reads n bytes at off, fewer at the end of the file, none outside it.
func readAt(r io.ReaderAt, off, n, size int64) []byte {
	if off < 0 || n <= 0 || off >= size {
		return nil
	}
	if n > size-off {
		n = size - off
	}
	if n > 64<<20 {
		return nil
	}
	b := make([]byte, n)
	m, _ := r.ReadAt(b, off)
	return b[:m]
}

// ---- ID3v2 ----

func synchsafe(b []byte) int64 {
	return int64(b[0]&0x7F)<<21 | int64(b[1]&0x7F)<<14 | int64(b[2]&0x7F)<<7 | int64(b[3]&0x7F)
}

// readID3v2 reads the tag at off and returns where the audio starts.
func readID3v2(r io.ReaderAt, off, size int64, info *Info) int64 {
	h := readAt(r, off, 10, size)
	if len(h) < 10 || string(h[:3]) != "ID3" {
		return off
	}
	ver, flags := h[3], h[5]
	tagSize := synchsafe(h[6:10])
	end := off + 10 + tagSize
	if flags&0x10 != 0 {
		end += 10 // footer
	}
	if ver < 2 || ver > 4 {
		return end
	}
	body := off + 10
	bodyEnd := off + 10 + tagSize
	if bodyEnd > size {
		bodyEnd = size
	}
	// Whole-tag unsynchronisation (old writers) shifts every frame: read the
	// tag into memory and undo it, when it isn't huge.
	if flags&0x80 != 0 && ver < 4 {
		if tagSize > 8<<20 {
			return end
		}
		b := unsync(readAt(r, body, bodyEnd-body, size))
		readID3Frames(bytes.NewReader(b), 0, int64(len(b)), ver, flags, info)
		return end
	}
	readID3Frames(r, body, bodyEnd, ver, flags, info)
	return end
}

func unsync(b []byte) []byte {
	return bytes.ReplaceAll(b, []byte{0xFF, 0x00}, []byte{0xFF})
}

func readID3Frames(r io.ReaderAt, pos, end int64, ver, flags byte, info *Info) {
	if flags&0x40 != 0 && ver >= 3 { // extended header
		h := readAt(r, pos, 4, end)
		if len(h) < 4 {
			return
		}
		if ver == 4 {
			pos += synchsafe(h)
		} else {
			pos += 4 + int64(binary.BigEndian.Uint32(h))
		}
	}
	idLen, hdrLen := int64(4), int64(10)
	if ver == 2 {
		idLen, hdrLen = 3, 6
	}
	for i := 0; i < maxBoxes && pos+hdrLen <= end; i++ {
		h := readAt(r, pos, hdrLen, end)
		if len(h) < int(hdrLen) || h[0] == 0 {
			return // padding
		}
		id := string(h[:idLen])
		var n int64
		var fflags byte
		switch ver {
		case 2:
			n = int64(h[3])<<16 | int64(h[4])<<8 | int64(h[5])
		case 3:
			n = int64(binary.BigEndian.Uint32(h[4:8]))
			fflags = h[9]
		default:
			// Some writers wrote plain sizes in 2.4 tags; a byte with its top
			// bit set can't be synchsafe.
			if h[4]|h[5]|h[6]|h[7] >= 0x80 {
				n = int64(binary.BigEndian.Uint32(h[4:8]))
			} else {
				n = synchsafe(h[4:8])
			}
			fflags = h[9]
		}
		start := pos + hdrLen
		pos = start + n
		if n <= 0 || pos > end {
			return
		}
		want := id3Wanted(id)
		if want == "" && info.all == nil {
			continue
		}
		if want == "picture" {
			info.picture(n)
			info.noteAPIC(r, start, n, end, ver == 2)
			continue
		}
		if n > maxField {
			info.note(id, "", bytesLong(n))
			continue
		}
		data := readAt(r, start, n, end)
		switch ver {
		case 3:
			if fflags&0xC0 != 0 { // compressed or encrypted
				continue
			}
			if fflags&0x20 != 0 && len(data) > 0 { // grouping
				data = data[1:]
			}
		case 4:
			if fflags&0x0C != 0 {
				continue
			}
			if fflags&0x01 != 0 { // data length indicator
				if len(data) < 4 {
					continue
				}
				data = data[4:]
			}
			if fflags&0x02 != 0 {
				data = unsync(data)
			}
		}
		info.noteID3(id, data)
		if want != "" {
			applyID3(want, data, info)
		}
	}
}

func id3Wanted(id string) string {
	switch id {
	case "TIT2", "TT2":
		return "title"
	case "TPE1", "TP1":
		return "artist"
	case "TALB", "TAL":
		return "album"
	case "TPE2", "TP2":
		return "albumArtist"
	case "TCOM", "TCM":
		return "composer"
	case "TCON", "TCO":
		return "genre"
	case "TRCK", "TRK":
		return "track"
	case "TPOS", "TPA":
		return "disc"
	case "TYER", "TYE", "TDRC", "TDOR", "TORY":
		return "year"
	case "TLEN", "TLE":
		return "length"
	case "COMM", "COM":
		return "comment"
	case "USLT", "ULT":
		return "lyrics"
	case "APIC", "PIC":
		return "picture"
	case "TBPM", "TBP", "TSRC", "TRC", "TCMP", "TCP":
		return id
	case "TXXX", "TXX":
		return "described"
	case "UFID", "UFI":
		return "identifier"
	}
	return ""
}

func applyID3(want string, data []byte, info *Info) {
	if len(data) < 1 {
		return
	}
	switch want {
	case "identifier": // whose it is, and it
		if whose, id, _ := bytes.Cut(data, []byte{0}); string(whose) == "http://musicbrainz.org" {
			info.more("MUSICBRAINZ_TRACKID", latin1(id))
		}
		return
	case "described": // encoding, name, value
		name, text := splitTerminated(data[1:], data[0])
		info.more(decodeID3(name, data[0]), strings.Join(splitValues(decodeID3(text, data[0])), "; "))
		return
	case "comment", "lyrics":
		// encoding, language (3), description, text
		if len(data) < 4 {
			return
		}
		enc := data[0]
		desc, text := splitTerminated(data[4:], enc)
		if decodeID3(desc, enc) != "" && want == "comment" {
			return // iTunes keeps its own data in described comments
		}
		v := strings.TrimSpace(decodeID3(text, enc))
		if want == "comment" && info.Comment == "" {
			info.Comment = v
		}
		if want == "lyrics" && info.Lyrics == "" {
			info.Lyrics = v
		}
		return
	}
	v := strings.Join(splitValues(decodeID3(data[1:], data[0])), "; ")
	if v == "" {
		return
	}
	switch want {
	case "title":
		info.Title = v
	case "artist":
		info.Artist = v
	case "album":
		info.Album = v
	case "albumArtist":
		info.AlbumArtist = v
	case "composer":
		info.Composer = v
	case "genre":
		info.Genre = genre(v)
	case "track":
		info.Track, info.TrackTotal = numberPair(v)
	case "disc":
		info.Disc, info.DiscTotal = numberPair(v)
	case "year":
		if info.Year == "" {
			info.Year = year(v)
		}
	case "length":
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 && info.Duration == 0 {
			info.Duration = float64(ms) / 1000
		}
	default:
		info.more(want, v)
	}
}

// splitTerminated splits b at the first string terminator of the encoding.
func splitTerminated(b []byte, enc byte) ([]byte, []byte) {
	if enc == 1 || enc == 2 {
		for i := 0; i+1 < len(b); i += 2 {
			if b[i] == 0 && b[i+1] == 0 {
				return b[:i], b[i+2:]
			}
		}
		return b, nil
	}
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i], b[i+1:]
	}
	return b, nil
}

func decodeID3(b []byte, enc byte) string {
	switch enc {
	case 0:
		return latin1(b)
	case 1, 2:
		return utf16String(b, enc == 2)
	default:
		return validUTF8(b)
	}
}

func latin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

func validUTF8(b []byte) string {
	return strings.ToValidUTF8(string(b), "�")
}

// utf16String decodes UTF-16 text, following a byte-order mark when there
// is one (each NUL-separated value may have its own).
func utf16String(b []byte, bigEndian bool) string {
	var out []uint16
	be := bigEndian
	for i := 0; i+1 < len(b); i += 2 {
		switch {
		case b[i] == 0xFF && b[i+1] == 0xFE:
			be = false
			continue
		case b[i] == 0xFE && b[i+1] == 0xFF:
			be = true
			continue
		}
		if be {
			out = append(out, uint16(b[i])<<8|uint16(b[i+1]))
		} else {
			out = append(out, uint16(b[i+1])<<8|uint16(b[i]))
		}
	}
	return string(utf16.Decode(out))
}

// splitValues splits the NUL-separated values of an ID3v2.4 frame.
func splitValues(s string) []string {
	var out []string
	for _, v := range strings.Split(s, "\x00") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// numberPair reads "3", "3/12" or "03 of 12".
func numberPair(s string) (int, int) {
	a, b, _ := strings.Cut(s, "/")
	n, _ := strconv.Atoi(strings.TrimSpace(a))
	t, _ := strconv.Atoi(strings.TrimSpace(b))
	if n < 0 || n > 100000 {
		n = 0
	}
	if t < 0 || t > 100000 {
		t = 0
	}
	return n, t
}

func year(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 4 {
		if _, err := strconv.Atoi(s[:4]); err == nil {
			return s[:4]
		}
	}
	return s
}

// The genres of ID3v1, which ID3v2 and MP4 files refer to by number.
var genres = strings.Split("Blues|Classic Rock|Country|Dance|Disco|Funk|Grunge|Hip-Hop|Jazz|Metal|New Age|Oldies|Other|Pop|R&B|Rap|Reggae|Rock|Techno|Industrial|Alternative|Ska|Death Metal|Pranks|Soundtrack|Euro-Techno|Ambient|Trip-Hop|Vocal|Jazz+Funk|Fusion|Trance|Classical|Instrumental|Acid|House|Game|Sound Clip|Gospel|Noise|Alternative Rock|Bass|Soul|Punk|Space|Meditative|Instrumental Pop|Instrumental Rock|Ethnic|Gothic|Darkwave|Techno-Industrial|Electronic|Pop-Folk|Eurodance|Dream|Southern Rock|Comedy|Cult|Gangsta|Top 40|Christian Rap|Pop/Funk|Jungle|Native American|Cabaret|New Wave|Psychedelic|Rave|Showtunes|Trailer|Lo-Fi|Tribal|Acid Punk|Acid Jazz|Polka|Retro|Musical|Rock & Roll|Hard Rock", "|")

// genre turns "(17)", "17" and "(17)Rock" into a name.
func genre(s string) string {
	if strings.HasPrefix(s, "(") {
		if i := strings.IndexByte(s, ')'); i > 0 {
			if rest := strings.TrimSpace(s[i+1:]); rest != "" {
				return rest
			}
			s = s[1:i]
		}
	}
	switch s {
	case "RX":
		return "Remix"
	case "CR":
		return "Cover"
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n >= 0 && n < len(genres) {
			return genres[n]
		}
		return ""
	}
	return s
}

// ---- ID3v1, at the end of the file ----

func readID3v1(r io.ReaderAt, size int64, info *Info) {
	b := readAt(r, size-128, 128, size)
	if len(b) < 128 || string(b[:3]) != "TAG" {
		return
	}
	field := func(b []byte) string {
		if i := bytes.IndexByte(b, 0); i >= 0 {
			b = b[:i]
		}
		return strings.TrimSpace(latin1(b))
	}
	if info.all != nil {
		for _, x := range []struct {
			name     string
			from, to int
		}{{"title", 3, 33}, {"artist", 33, 63}, {"album", 63, 93}, {"year", 93, 97}, {"comment", 97, 125}} {
			info.note("ID3v1 "+x.name, "", field(b[x.from:x.to]))
		}
		if b[125] == 0 && b[126] != 0 {
			info.note("ID3v1 track", "", strconv.Itoa(int(b[126])))
		}
		if int(b[127]) < len(genres) {
			info.note("ID3v1 genre", "", genres[b[127]])
		}
	}
	set := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	set(&info.Title, field(b[3:33]))
	set(&info.Artist, field(b[33:63]))
	set(&info.Album, field(b[63:93]))
	set(&info.Year, field(b[93:97]))
	if b[125] == 0 && b[126] != 0 {
		if info.Track == 0 {
			info.Track = int(b[126])
		}
		set(&info.Comment, field(b[97:125]))
	} else {
		set(&info.Comment, field(b[97:127]))
	}
	if info.Genre == "" && int(b[127]) < len(genres) {
		info.Genre = genres[b[127]]
	}
}

// ---- MPEG audio (MP3) ----

var (
	mpegRates = [3][3]int{{44100, 48000, 32000}, {22050, 24000, 16000}, {11025, 12000, 8000}}
	mpegBits  = [5][15]int{
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448}, // MPEG-1 layer I
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},    // MPEG-1 layer II
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},     // MPEG-1 layer III
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},    // MPEG-2 layer I
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},         // MPEG-2 layers II and III
	}
)

type mpegFrame struct {
	version  int // 0 MPEG-1, 1 MPEG-2, 2 MPEG-2.5
	layer    int // 1, 2, 3
	bitrate  int // kbit/s
	rate     int
	channels int
	length   int // bytes
	samples  int // per frame
}

func parseFrame(h []byte) (mpegFrame, bool) {
	var f mpegFrame
	if len(h) < 4 || h[0] != 0xFF || h[1]&0xE0 != 0xE0 {
		return f, false
	}
	switch (h[1] >> 3) & 3 {
	case 3:
		f.version = 0
	case 2:
		f.version = 1
	case 0:
		f.version = 2
	default:
		return f, false
	}
	layerBits := (h[1] >> 1) & 3
	if layerBits == 0 {
		return f, false
	}
	f.layer = 4 - int(layerBits)
	bi, ri := int(h[2]>>4), int((h[2]>>2)&3)
	if bi == 0 || bi == 15 || ri == 3 {
		return f, false
	}
	table := f.layer - 1
	if f.version > 0 {
		table = 3
		if f.layer > 1 {
			table = 4
		}
	}
	f.bitrate = mpegBits[table][bi]
	f.rate = mpegRates[f.version][ri]
	pad := int(h[2]>>1) & 1
	f.channels = 2
	if h[3]>>6 == 3 {
		f.channels = 1
	}
	switch {
	case f.layer == 1:
		f.samples = 384
		f.length = (12*f.bitrate*1000/f.rate + pad) * 4
	case f.layer == 3 && f.version > 0:
		f.samples = 576
		f.length = 72*f.bitrate*1000/f.rate + pad
	default:
		f.samples = 1152
		f.length = 144*f.bitrate*1000/f.rate + pad
	}
	return f, f.length > 4
}

// readMPEG finds the first audio frame from off on and works out the
// length: from the Xing, Info or VBRI header of variable-bitrate files, or
// from the size of constant-bitrate ones.
func readMPEG(r io.ReaderAt, off, size int64, info *Info) bool {
	buf := readAt(r, off, 64<<10, size)
	for i := 0; i+4 <= len(buf); i++ {
		if buf[i] != 0xFF {
			continue
		}
		f, ok := parseFrame(buf[i:])
		if !ok {
			continue
		}
		// The next frame must follow, unless the file ends first.
		next := off + int64(i+f.length)
		if nh := readAt(r, next, 4, size); len(nh) == 4 {
			if _, ok := parseFrame(nh); !ok {
				continue
			}
		}
		start := off + int64(i)
		info.Codec = "MP3"
		if f.layer == 2 {
			info.Codec = "MP2"
		} else if f.layer == 1 {
			info.Codec = "MP1"
		}
		info.SampleRate, info.Channels = f.rate, f.channels
		audio := size - start
		if t := readAt(r, size-128, 3, size); string(t) == "TAG" {
			audio -= 128
		}
		frames := vbrFrames(readAt(r, start, 200, size), f)
		if frames > 0 {
			info.Duration = float64(frames) * float64(f.samples) / float64(f.rate)
			if info.Duration > 0 {
				info.Bitrate = int(float64(audio) * 8 / info.Duration / 1000)
			}
		} else {
			// Some variable-bitrate files have no header that says so.
			rate := float64(f.bitrate)
			if x := meanBitrate(r, start, audio, size, f); x > 0 {
				rate = x
			}
			info.Bitrate = int(rate + 0.5)
			info.Duration = float64(audio) * 8 / (rate * 1000)
		}
		return true
	}
	return false
}

// meanBitrate looks at frames in a few places of the audio, in kbit/s; 0 if
// they are all as the first.
func meanBitrate(r io.ReaderAt, start, audio, size int64, first mpegFrame) float64 {
	const places, part = 10, 16 << 10
	var bytes, frames int
	same := true
	for n := range int64(places) {
		buf := readAt(r, start+audio*n/places, part, start+audio)
		for i := 0; i+4 <= len(buf); {
			f, ok := parseFrame(buf[i:])
			ok = ok && f.layer == first.layer && f.version == first.version && f.rate == first.rate
			if next := i + f.length; ok && next+4 <= len(buf) {
				_, ok = parseFrame(buf[next:])
			}
			if !ok {
				i++
				continue
			}
			same = same && f.bitrate == first.bitrate
			bytes += f.length
			frames++
			i += f.length
		}
	}
	if same || frames == 0 {
		return 0
	}
	return float64(bytes) * 8 * float64(first.rate) / (float64(frames) * float64(first.samples)) / 1000
}

func vbrFrames(b []byte, f mpegFrame) int64 {
	side := 32
	switch {
	case f.version == 0 && f.channels == 1:
		side = 17
	case f.version > 0 && f.channels == 2:
		side = 17
	case f.version > 0:
		side = 9
	}
	if x := 4 + side; len(b) >= x+12 && (string(b[x:x+4]) == "Xing" || string(b[x:x+4]) == "Info") {
		if binary.BigEndian.Uint32(b[x+4:x+8])&1 != 0 {
			return int64(binary.BigEndian.Uint32(b[x+8 : x+12]))
		}
	}
	if v := 36; len(b) >= v+18 && string(b[v:v+4]) == "VBRI" {
		return int64(binary.BigEndian.Uint32(b[v+14 : v+18]))
	}
	return 0
}

// ---- FLAC ----

func readFLAC(r io.ReaderAt, off, size int64, info *Info) error {
	info.Codec = "FLAC"
	pos := off + 4
	for i := 0; i < 128; i++ {
		h := readAt(r, pos, 4, size)
		if len(h) < 4 {
			break
		}
		last, typ := h[0]&0x80 != 0, h[0]&0x7F
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		body := pos + 4
		pos = body + n
		switch typ {
		case 0: // STREAMINFO
			b := readAt(r, body, 18, size)
			if len(b) == 18 {
				info.SampleRate = int(b[10])<<12 | int(b[11])<<4 | int(b[12]>>4)
				info.Channels = int((b[12]>>1)&7) + 1
				info.Bits = int((b[12]&1)<<4|b[13]>>4) + 1
				total := int64(b[13]&0x0F)<<32 | int64(binary.BigEndian.Uint32(b[14:18]))
				if info.SampleRate > 0 && total > 0 {
					info.Duration = float64(total) / float64(info.SampleRate)
				}
			}
		case 4: // VORBIS_COMMENT
			if n <= 4*maxField {
				vorbisComments(readAt(r, body, n, size), info)
			}
		case 6: // PICTURE
			info.picture(n)
			if info.all != nil {
				info.noteFLACPicture(readAt(r, body, min(n, 64<<10), size), io.NewSectionReader(r, body, n))
			}
		}
		if last || typ == 127 {
			break
		}
	}
	if info.SampleRate == 0 {
		return ErrNone
	}
	return nil
}

// vorbisComments reads the comment block of FLAC, Vorbis and Opus.
func vorbisComments(b []byte, info *Info) {
	u32 := func() (int, bool) {
		if len(b) < 4 {
			return 0, false
		}
		n := binary.LittleEndian.Uint32(b)
		b = b[4:]
		return int(n), n <= uint32(len(b))
	}
	n, ok := u32()
	if !ok {
		return
	}
	b = b[n:] // vendor
	count, ok := u32()
	if !ok && count > 0 {
		return
	}
	multi := map[string][]string{}
	for i := 0; i < count && i < 10000; i++ {
		n, ok := u32()
		if !ok {
			break
		}
		kv := b[:n]
		b = b[n:]
		info.noteVorbis(kv)
		k, v, found := bytes.Cut(kv, []byte("="))
		if !found {
			continue
		}
		key := strings.ToUpper(string(k))
		if key == "METADATA_BLOCK_PICTURE" || key == "COVERART" {
			info.picture(int64(len(v)))
			continue
		}
		if len(v) > maxField {
			continue
		}
		val := strings.TrimSpace(validUTF8(v))
		if val != "" {
			multi[key] = append(multi[key], val)
		}
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v := multi[k]; len(v) > 0 {
				return strings.Join(v, "; ")
			}
		}
		return ""
	}
	info.Title = get("TITLE")
	info.Artist = get("ARTIST")
	info.Album = get("ALBUM")
	info.AlbumArtist = get("ALBUMARTIST", "ALBUM ARTIST", "ALBUM_ARTIST")
	info.Composer = get("COMPOSER")
	info.Genre = get("GENRE")
	if y := get("DATE", "YEAR", "ORIGINALDATE"); y != "" {
		info.Year = year(y)
	}
	info.Track, info.TrackTotal = numberPair(get("TRACKNUMBER"))
	if t, _ := strconv.Atoi(get("TRACKTOTAL", "TOTALTRACKS")); t > 0 && t <= 100000 {
		info.TrackTotal = t
	}
	info.Disc, info.DiscTotal = numberPair(get("DISCNUMBER"))
	if t, _ := strconv.Atoi(get("DISCTOTAL", "TOTALDISCS")); t > 0 && t <= 100000 {
		info.DiscTotal = t
	}
	info.Comment = get("COMMENT", "DESCRIPTION")
	info.Lyrics = get("LYRICS", "UNSYNCEDLYRICS", "UNSYNCED LYRICS")
	for _, k := range []string{"BPM", "TEMPO", "ISRC", "COMPILATION", "RELEASETYPE", "MUSICBRAINZ_ALBUMTYPE",
		"MUSICBRAINZ_TRACKID", "MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ_ALBUMID", "MUSICBRAINZ_RELEASEGROUPID", "MUSICBRAINZ_ARTISTID", "REPLAYGAIN_TRACK_GAIN", "REPLAYGAIN_TRACK_PEAK", "REPLAYGAIN_ALBUM_GAIN", "REPLAYGAIN_ALBUM_PEAK"} {
		if v := get(k); v != "" {
			info.more(k, v)
		}
	}
}

// ---- Ogg (Vorbis and Opus) ----

func readOgg(r io.ReaderAt, size int64, info *Info) error {
	var serial uint32
	var packets [][]byte
	var cur []byte
	pos := int64(0)
	for page := 0; page < 512 && len(packets) < 2; page++ {
		h := readAt(r, pos, 27, size)
		if len(h) < 27 || string(h[:4]) != "OggS" {
			break
		}
		if page == 0 {
			serial = binary.LittleEndian.Uint32(h[14:18])
		}
		nseg := int64(h[26])
		segs := readAt(r, pos+27, nseg, size)
		if int64(len(segs)) < nseg {
			break
		}
		data := pos + 27 + nseg
		total := int64(0)
		for _, s := range segs {
			total += int64(s)
		}
		mine := binary.LittleEndian.Uint32(h[14:18]) == serial
		if mine {
			body := readAt(r, data, total, size)
			at := 0
			for _, s := range segs {
				if at+int(s) > len(body) {
					break
				}
				cur = append(cur, body[at:at+int(s)]...)
				at += int(s)
				if len(cur) > 4*maxField {
					return ErrNone
				}
				if s < 255 {
					packets = append(packets, cur)
					cur = nil
					if len(packets) == 2 {
						break
					}
				}
			}
		}
		pos = data + total
	}
	if len(packets) == 0 {
		return ErrNone
	}
	id := packets[0]
	preSkip, rate := int64(0), 0
	switch {
	case len(id) >= 16 && bytes.HasPrefix(id, []byte("\x01vorbis")):
		info.Codec = "Vorbis"
		info.Channels = int(id[11])
		rate = int(binary.LittleEndian.Uint32(id[12:16]))
		info.SampleRate = rate
		if len(id) >= 24 {
			if nominal := int32(binary.LittleEndian.Uint32(id[20:24])); nominal > 0 {
				info.Bitrate = int(nominal / 1000)
			}
		}
	case len(id) >= 16 && bytes.HasPrefix(id, []byte("OpusHead")):
		info.Codec = "Opus"
		info.Channels = int(id[9])
		preSkip = int64(binary.LittleEndian.Uint16(id[10:12]))
		info.SampleRate = int(binary.LittleEndian.Uint32(id[12:16]))
		rate = 48000 // Opus always counts at 48 kHz
	default:
		return ErrNone
	}
	if len(packets) == 2 {
		c := packets[1]
		switch {
		case bytes.HasPrefix(c, []byte("\x03vorbis")):
			vorbisComments(c[7:], info)
		case bytes.HasPrefix(c, []byte("OpusTags")):
			vorbisComments(c[8:], info)
		}
	}
	// The length is the position of the last page of the stream.
	if rate > 0 {
		tail := int64(64 << 10)
		if tail > size {
			tail = size
		}
		b := readAt(r, size-tail, tail, size)
		for i := len(b) - 27; i >= 0; i-- {
			if b[i] == 'O' && bytes.HasPrefix(b[i:], []byte("OggS")) && binary.LittleEndian.Uint32(b[i+14:i+18]) == serial {
				g := int64(binary.LittleEndian.Uint64(b[i+6 : i+14]))
				if g > preSkip {
					info.Duration = float64(g-preSkip) / float64(rate)
				}
				break
			}
		}
	}
	if info.Duration > 0 {
		info.Bitrate = int(float64(size) * 8 / info.Duration / 1000)
	}
	return nil
}

// ---- MP4 / M4A ----

type box struct {
	typ        string
	start, end int64 // the contents, after the header
}

func boxes(r io.ReaderAt, start, end, size int64) []box {
	var out []box
	for pos := start; pos+8 <= end && len(out) < maxBoxes; {
		h := readAt(r, pos, 16, size)
		if len(h) < 8 {
			break
		}
		n := int64(binary.BigEndian.Uint32(h))
		hdr := int64(8)
		switch n {
		case 0:
			n = end - pos
		case 1:
			if len(h) < 16 {
				return out
			}
			n = int64(binary.BigEndian.Uint64(h[8:16]))
			hdr = 16
		}
		if n < hdr || pos+n > end || pos+n < pos {
			break
		}
		out = append(out, box{string(h[4:8]), pos + hdr, pos + n})
		pos += n
	}
	return out
}

func child(r io.ReaderAt, b box, size int64, path ...string) (box, bool) {
	for _, typ := range path {
		found := false
		for _, c := range boxes(r, b.start, b.end, size) {
			if c.typ == typ {
				b, found = c, true
				break
			}
		}
		if !found {
			return box{}, false
		}
	}
	return b, true
}

func readMP4(r io.ReaderAt, size int64, info *Info) error {
	root := box{start: 0, end: size}
	moov, ok := child(r, root, size, "moov")
	if !ok {
		return ErrNone
	}
	if mvhd, ok := child(r, moov, size, "mvhd"); ok {
		b := readAt(r, mvhd.start, 32, size)
		var scale, dur uint64
		if len(b) >= 20 && b[0] == 0 {
			scale, dur = uint64(binary.BigEndian.Uint32(b[12:16])), uint64(binary.BigEndian.Uint32(b[16:20]))
		} else if len(b) >= 32 && b[0] == 1 {
			scale, dur = uint64(binary.BigEndian.Uint32(b[20:24])), binary.BigEndian.Uint64(b[24:32])
		}
		if scale > 0 {
			info.Duration = float64(dur) / float64(scale)
		}
	}
	for _, trak := range boxes(r, moov.start, moov.end, size) {
		if trak.typ != "trak" {
			continue
		}
		stsd, ok := child(r, trak, size, "mdia", "minf", "stbl", "stsd")
		if !ok {
			continue
		}
		entries := boxes(r, stsd.start+8, stsd.end, size)
		if len(entries) == 0 {
			continue
		}
		e := entries[0]
		codec := map[string]string{"mp4a": "AAC", "alac": "ALAC", "fLaC": "FLAC", "Opus": "Opus", "ac-3": "AC-3", "ec-3": "E-AC-3", ".mp3": "MP3"}[e.typ]
		if codec == "" {
			continue
		}
		info.Codec = codec
		if b := readAt(r, e.start, 28, size); len(b) == 28 {
			info.Channels = int(binary.BigEndian.Uint16(b[16:18]))
			info.Bits = int(binary.BigEndian.Uint16(b[18:20]))
			info.SampleRate = int(binary.BigEndian.Uint16(b[24:26]))
		}
		if codec != "ALAC" && codec != "FLAC" {
			info.Bits = 0 // not meaningful for lossy audio
		}
		break
	}
	if meta, ok := child(r, moov, size, "udta", "meta"); ok {
		// meta is a "full" box (4 bytes of version and flags) in MP4 files,
		// but not in QuickTime ones.
		if h := readAt(r, meta.start, 8, size); len(h) == 8 && string(h[4:8]) != "hdlr" {
			meta.start += 4
		}
		if ilst, ok := child(r, meta, size, "ilst"); ok {
			for _, item := range boxes(r, ilst.start, ilst.end, size) {
				mp4Item(r, item, size, info)
			}
		}
	}
	return nil
}

func mp4Item(r io.ReaderAt, item box, size int64, info *Info) {
	info.noteMP4(r, item, size)
	if item.typ == "covr" {
		info.picture(item.end - item.start)
		return
	}
	data, ok := child(r, item, size, "data")
	if !ok || data.end-data.start < 8 || data.end-data.start > maxField {
		return
	}
	b := readAt(r, data.start, data.end-data.start, size)
	if len(b) < 8 {
		return
	}
	v := b[8:]
	text := func() string { return strings.TrimSpace(validUTF8(v)) }
	pair := func() (int, int) {
		if len(v) < 6 {
			return 0, 0
		}
		return int(binary.BigEndian.Uint16(v[2:4])), int(binary.BigEndian.Uint16(v[4:6]))
	}
	switch item.typ {
	case "\xa9nam":
		info.Title = text()
	case "\xa9ART":
		info.Artist = text()
	case "\xa9alb":
		info.Album = text()
	case "aART":
		info.AlbumArtist = text()
	case "\xa9wrt":
		info.Composer = text()
	case "\xa9gen":
		info.Genre = text()
	case "gnre":
		if len(v) >= 2 {
			if n := int(binary.BigEndian.Uint16(v)); n > 0 && n <= len(genres) {
				info.Genre = genres[n-1]
			}
		}
	case "\xa9day":
		info.Year = year(text())
	case "trkn":
		info.Track, info.TrackTotal = pair()
	case "disk":
		info.Disc, info.DiscTotal = pair()
	case "\xa9cmt":
		info.Comment = text()
	case "\xa9lyr":
		info.Lyrics = text()
	case "tmpo":
		if len(v) >= 2 {
			info.BPM = float64(binary.BigEndian.Uint16(v))
		}
	case "cpil":
		info.Compilation = len(v) > 0 && v[0] != 0
	case "----": // a value with a name of its own
		name, ok := child(r, item, size, "name")
		if n := name.end - name.start; ok && n > 4 && n < 100 {
			key, val := string(readAt(r, name.start+4, n-4, size)), text()
			if strings.EqualFold(key, "MusicBrainz Artist Id") { // each in a value of its own
				for _, d := range boxes(r, data.end, item.end, size) {
					if more := readAt(r, d.start, min(d.end-d.start, 100), size); d.typ == "data" && len(more) > 8 {
						val += ";" + validUTF8(more[8:])
					}
				}
			}
			info.more(key, val)
		}
	}
}

// ---- WAV ----

func readWAV(r io.ReaderAt, size int64, info *Info) error {
	info.Codec = "WAV"
	byteRate := 0
	var dataSize int64
	pos := int64(12)
	for i := 0; i < 256 && pos+8 <= size; i++ {
		h := readAt(r, pos, 8, size)
		if len(h) < 8 {
			break
		}
		id, n := string(h[:4]), int64(binary.LittleEndian.Uint32(h[4:8]))
		body := pos + 8
		switch id {
		case "fmt ":
			b := readAt(r, body, 16, size)
			if len(b) == 16 {
				info.Channels = int(binary.LittleEndian.Uint16(b[2:4]))
				info.SampleRate = int(binary.LittleEndian.Uint32(b[4:8]))
				byteRate = int(binary.LittleEndian.Uint32(b[8:12]))
				info.Bits = int(binary.LittleEndian.Uint16(b[14:16]))
			}
		case "data":
			dataSize = n
			if body+n > size || n == 0xFFFFFFFF {
				dataSize = size - body
			}
		case "LIST":
			if n <= maxField {
				wavInfo(readAt(r, body, n, size), info)
			}
		case "id3 ", "ID3 ":
			readID3v2(r, body, body+n, info)
		}
		pos = body + n + n&1
	}
	if info.SampleRate == 0 {
		return ErrNone
	}
	if byteRate > 0 && dataSize > 0 {
		info.Duration = float64(dataSize) / float64(byteRate)
		info.Bitrate = byteRate * 8 / 1000
	}
	return nil
}

func wavInfo(b []byte, info *Info) {
	if len(b) < 4 || string(b[:4]) != "INFO" {
		return
	}
	b = b[4:]
	for len(b) >= 8 {
		id, n := string(b[:4]), int(binary.LittleEndian.Uint32(b[4:8]))
		if n > len(b)-8 {
			return
		}
		v := b[8 : 8+n]
		if i := bytes.IndexByte(v, 0); i >= 0 {
			v = v[:i]
		}
		s := strings.TrimSpace(validUTF8(v))
		info.note(id, wavLabels[id], s)
		switch id {
		case "INAM":
			info.Title = s
		case "IART":
			info.Artist = s
		case "IPRD":
			info.Album = s
		case "ICRD":
			info.Year = year(s)
		case "IGNR":
			info.Genre = s
		case "ITRK", "IPRT":
			info.Track, info.TrackTotal = numberPair(s)
		case "ICMT":
			info.Comment = s
		}
		adv := 8 + n + n&1
		if adv > len(b) {
			return
		}
		b = b[adv:]
	}
}
