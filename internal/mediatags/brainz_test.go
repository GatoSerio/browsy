package mediatags

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestBrainz(t *testing.T) {
	id := func(c string) string {
		return strings.Repeat(c, 8) + "-" + strings.Repeat(c, 4) + "-" + strings.Repeat(c, 4) + "-" + strings.Repeat(c, 4) + "-" + strings.Repeat(c, 12)
	}
	want := Brainz{id("a"), id("b"), id("c"), id("d"), []string{id("e"), id("f")}}
	is := func(kind string, got, want Brainz) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %+v", kind, got)
		}
	}

	for _, ver := range []byte{3, 4} {
		var body []byte
		frame := func(name, v string) { body = append(body, rawFrame(name, v)...) }
		frame("UFID", "http://someone.example\x00"+id("9"))
		frame("UFID", "http://musicbrainz.org\x00"+strings.ToUpper(id("a")))
		frame("TXXX", "\x03MusicBrainz Release Track Id\x00"+id("b"))
		frame("TXXX", "\x03MusicBrainz Album Id\x00"+id("c"))
		frame("TXXX", "\x03MusicBrainz Release Group Id\x00"+id("d"))
		frame("TXXX", "\x03MusicBrainz Artist Id\x00"+id("e")+map[byte]string{3: "/", 4: "\x00"}[ver]+id("f"))
		info := &Info{}
		readID3Frames(bytes.NewReader(body), 0, int64(len(body)), ver, 0, info)
		is("ID3", info.Brainz, want)
	}

	comments := func(kv ...string) *Info {
		b := binary.LittleEndian.AppendUint32(nil, 0)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(kv)))
		for _, s := range kv {
			b = append(binary.LittleEndian.AppendUint32(b, uint32(len(s))), s...)
		}
		info := &Info{}
		vorbisComments(b, info)
		return info
	}
	is("Vorbis", comments("MUSICBRAINZ_TRACKID="+id("a"), "MUSICBRAINZ_RELEASETRACKID="+id("b"), "musicbrainz_albumid="+id("c"),
		"MUSICBRAINZ_RELEASEGROUPID="+id("d"), "MUSICBRAINZ_ARTISTID="+id("e"), "MUSICBRAINZ_ARTISTID="+id("f")).Brainz, want)
	is("nonsense", comments("MUSICBRAINZ_TRACKID=1234", "MUSICBRAINZ_ALBUMID="+strings.Repeat("a", 36), "MUSICBRAINZ_ARTISTID=x"+id("e")).Brainz, Brainz{})

	named := func(name string, vals ...string) atom {
		b := append(atom{"mean", []byte("\x00\x00\x00\x00com.apple.iTunes")}.bytes(), atom{"name", []byte("\x00\x00\x00\x00" + name)}.bytes()...)
		for _, v := range vals {
			b = append(b, mp4Data(1, []byte(v)).bytes()...)
		}
		return atom{"----", b}
	}
	info := &Info{}
	for _, a := range []atom{named("MusicBrainz Track Id", id("a")), named("MusicBrainz Release Track Id", id("b")), named("MusicBrainz Album Id", id("c")),
		named("MusicBrainz Release Group Id", id("d")), named("MusicBrainz Artist Id", id("e"), id("f"))} {
		b := a.bytes()
		mp4Item(bytes.NewReader(b), box{"----", 8, int64(len(b))}, int64(len(b)), info)
	}
	is("MP4", info.Brainz, want)

	b, err := os.ReadFile("testdata/song.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if info, err = Read(bytes.NewReader(b), int64(len(b))); err != nil {
		t.Fatal(err)
	}
	is("none", info.Brainz, Brainz{})
}

func rawFrame(name, v string) []byte {
	n := len(v) // under 128: the same number in 2.3 and 2.4
	if n > 127 {
		panic("too long")
	}
	return append(append([]byte(name), 0, 0, 0, byte(n), 0, 0), v...)
}
