package mediatags

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"testing"
)

// The files in testdata were made with ffmpeg: one second (a quarter for
// WAV) of a 440 Hz tone, tagged the same way, some with cover art.
func TestRealFiles(t *testing.T) {
	cases := []struct {
		file, codec      string
		picture, comment bool
		rate             int
	}{
		{"song.mp3", "MP3", true, false, 8000}, // ffmpeg writes the comment as TXXX in ID3v2.3
		{"song.flac", "FLAC", true, true, 8000},
		{"song.opus", "Opus", false, true, 48000},
		{"song.m4a", "AAC", true, true, 8000},
		{"song.ogg", "Vorbis", false, true, 8000},
		{"song.wav", "WAV", false, true, 8000},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			b, err := os.ReadFile("testdata/" + c.file)
			if err != nil {
				t.Fatal(err)
			}
			info, err := Read(bytes.NewReader(b), int64(len(b)))
			if err != nil {
				t.Fatal(err)
			}
			if info.Title != "Canção do Mar" || info.Artist != "Dulce Pontes" || info.Album != "Lágrimas" || info.Genre != "Fado" || info.Year != "1993" {
				t.Errorf("tags: %+v", info)
			}
			if info.Track != 3 || info.TrackTotal != 12 {
				t.Errorf("track: %d/%d", info.Track, info.TrackTotal)
			}
			if c.file != "song.wav" && (info.AlbumArtist != "Vários" || info.Disc != 1 || info.DiscTotal != 2) {
				t.Errorf("album artist and disc: %+v", info)
			}
			if info.Codec != c.codec || info.SampleRate != c.rate || info.Channels != 1 || info.Picture != c.picture {
				t.Errorf("audio: %+v", info)
			}
			if c.comment && info.Comment != "Remaster" {
				t.Errorf("comment %q", info.Comment)
			}
			want := 1.0 // MP3 counts its encoder padding too
			if c.file == "song.wav" {
				want = 0.25
			}
			if math.Abs(info.Duration-want) > 0.2 || info.Bitrate <= 0 {
				t.Errorf("duration %v, bitrate %d", info.Duration, info.Bitrate)
			}
		})
	}
}

func TestLyricsAndLength(t *testing.T) {
	b, _ := os.ReadFile("testdata/song.flac")
	info, err := Read(bytes.NewReader(b), int64(len(b)))
	if err != nil || info.Lyrics != "Fui bailar no meu batel" || info.Bits != 16 {
		t.Fatalf("%v %+v", err, info)
	}
}

// A hand-made ID3v2.4 tag: UTF-8 with several values, a numbered genre,
// UTF-16 lyrics with a description, and an ID3v1 tag that fills a gap.
func TestID3v24(t *testing.T) {
	frame := func(id string, data []byte) []byte {
		n := len(data)
		h := []byte(id)
		h = append(h, byte(n>>21&0x7F), byte(n>>14&0x7F), byte(n>>7&0x7F), byte(n&0x7F), 0, 0)
		return append(h, data...)
	}
	utf16le := func(s string) []byte {
		out := []byte{0xFF, 0xFE}
		for _, r := range s {
			out = append(out, byte(r), byte(r>>8))
		}
		return out
	}
	var body []byte
	body = append(body, frame("TIT2", append([]byte{3}, "Olá"...))...)
	body = append(body, frame("TPE1", append([]byte{3}, "Ana\x00Rui"...))...)
	body = append(body, frame("TCON", append([]byte{0}, "(17)"...))...)
	lyr := append([]byte{1, 'p', 'o', 'r'}, utf16le("x")...)
	lyr = append(lyr, 0, 0)
	lyr = append(lyr, utf16le("Linha um")...)
	body = append(body, frame("USLT", lyr)...)
	body = append(body, make([]byte, 32)...) // padding
	n := len(body)
	tag := append([]byte{'I', 'D', '3', 4, 0, 0, byte(n >> 21 & 0x7F), byte(n >> 14 & 0x7F), byte(n >> 7 & 0x7F), byte(n & 0x7F)}, body...)

	v1 := make([]byte, 128)
	copy(v1, "TAG")
	copy(v1[63:], "Old album")
	v1[126] = 7
	v1[127] = 255
	file := append(tag, v1...)

	info, err := Read(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "Olá" || info.Artist != "Ana; Rui" || info.Genre != "Rock" || info.Lyrics != "Linha um" || info.Album != "Old album" || info.Track != 7 {
		t.Fatalf("%+v", info)
	}
}

func TestMPEGLength(t *testing.T) {
	// 100 constant-bitrate frames of MPEG-1 layer III, 128 kbit/s, 44.1 kHz.
	h := []byte{0xFF, 0xFB, 0x90, 0x00}
	f, ok := parseFrame(h)
	if !ok || f.length != 417 || f.bitrate != 128 || f.rate != 44100 {
		t.Fatalf("%+v", f)
	}
	var file []byte
	for i := 0; i < 100; i++ {
		fr := make([]byte, f.length)
		copy(fr, h)
		file = append(file, fr...)
	}
	info, err := Read(bytes.NewReader(file), int64(len(file)))
	if err != nil || info.Codec != "MP3" || info.Bitrate != 128 || math.Abs(info.Duration-float64(len(file))*8/128000) > 0.001 {
		t.Fatalf("%v %+v", err, info)
	}
	// With a Xing header saying 1000 frames, the length comes from there.
	xing := append([]byte("Xing"), 0, 0, 0, 1)
	xing = binary.BigEndian.AppendUint32(xing, 1000)
	copy(file[4+32:], xing)
	info, _ = Read(bytes.NewReader(file), int64(len(file)))
	if math.Abs(info.Duration-1000*1152/44100.0) > 0.001 {
		t.Fatalf("xing: %v", info.Duration)
	}
}

func TestVariableLength(t *testing.T) {
	// Without a header that tells: it starts at 128 kbit/s and goes on at 32.
	var file []byte
	add := func(h []byte, n int) {
		f, _ := parseFrame(h)
		for range n {
			fr := make([]byte, f.length)
			copy(fr, h)
			file = append(file, fr...)
		}
	}
	add([]byte{0xFF, 0xFB, 0x90, 0x00}, 10)
	add([]byte{0xFF, 0xFB, 0x10, 0x00}, 5000)
	info, err := Read(bytes.NewReader(file), int64(len(file)))
	if want := 5010 * 1152 / 44100.0; err != nil || math.Abs(info.Duration-want) > want/20 || info.Bitrate > 36 {
		t.Fatalf("%v %+v, want %v", err, info, want)
	}
}

func TestGenre(t *testing.T) {
	for in, want := range map[string]string{"(17)": "Rock", "17": "Rock", "(17)Indie": "Indie", "Fado": "Fado", "RX": "Remix", "999": ""} {
		if got := genre(in); got != want {
			t.Errorf("genre(%q) = %q, want %q", in, got, want)
		}
	}
}

// Every cut-short version of every file is read without a panic, and
// random bytes aren't taken for music.
func TestHostile(t *testing.T) {
	files := []string{"song.mp3", "song.flac", "song.opus", "song.m4a", "song.ogg", "song.wav"}
	for _, name := range files {
		b, _ := os.ReadFile("testdata/" + name)
		for n := 0; n < len(b); n += 1 + n/50 {
			Read(bytes.NewReader(b[:n]), int64(n))
			// Claimed size larger than the data, as if the file shrank.
			Read(bytes.NewReader(b[:n]), int64(len(b)))
		}
		// Corrupt bytes in the header region.
		for i := 0; i < 400 && i < len(b); i++ {
			c := append([]byte(nil), b...)
			c[i] ^= 0xFF
			Read(bytes.NewReader(c), int64(len(c)))
		}
	}
	if _, err := Read(bytes.NewReader([]byte("hello, world")), 12); err != ErrNone {
		t.Fatalf("text: %v", err)
	}
	// An MP4 box that claims to contain itself forever.
	loop := []byte{0, 0, 0, 16, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0, 0, 0, 0, 8, 'm', 'o', 'o', 'v'}
	if _, err := Read(bytes.NewReader(loop), int64(len(loop))); err != nil && err != ErrNone {
		t.Fatal(err)
	}
}
