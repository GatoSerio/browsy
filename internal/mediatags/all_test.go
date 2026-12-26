package mediatags

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestAll(t *testing.T) {
	for file, want := range map[string][]string{
		"song.mp3":  {"TIT2/Title=Canção do Mar", "TPE2/Album artist=Vários", "TRCK/Track=3/12", "TXXX comment/=Remaster"},
		"song.flac": {"title/=Canção do Mar", "description/=Remaster"},
		"song.opus": {"title/=Canção do Mar"},
		"song.ogg":  {"title/=Canção do Mar"},
		"song.m4a":  {"©nam/Title=Canção do Mar", "trkn/Track=3/12", "disk/Disc=1/2"},
		"song.wav":  {"INAM/Title=Canção do Mar"},
	} {
		b, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		info, tags, pictures, err := All(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, x := range tags {
			got = append(got, x.Name+"/"+x.Label+"="+x.Value)
		}
		all := "\n" + strings.ToLower(strings.Join(got, "\n")) + "\n"
		for _, w := range want {
			if !strings.Contains(all, "\n"+strings.ToLower(w)+"\n") {
				t.Errorf("%s: no %q in %s", file, w, all)
			}
		}
		if info.Title != "Canção do Mar" || info.Picture != (len(pictures) == 1) {
			t.Errorf("%s: %+v %+v", file, info, pictures)
		}
		for _, p := range pictures {
			if p.Width == 0 || p.Height == 0 || p.Size == 0 || !strings.HasPrefix(p.Type, "image/") {
				t.Errorf("%s: %+v", file, p)
			}
		}
	}
}

// Every frame that isn't plain text, and the words around a picture.
func TestAllID3(t *testing.T) {
	var frames bytes.Buffer
	frame := func(id, v string) {
		frames.WriteString(id)
		n := len(v)
		frames.Write([]byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f), 0, 0})
		frames.WriteString(v)
	}
	frame("TPE1", "\x03Ana\x00Rui")
	frame("TKEY", "\x03Am")
	frame("TXXX", "\x03MusicBrainz Album Type\x00album\x00live")
	frame("WXXX", "\x03home\x00https://example.com/")
	frame("USLT", "\x03por\x00Lá\nlá")
	frame("UFID", "http://musicbrainz.org\x00abc-1")
	frame("PRIV", "someone\x00\x01\x02\x03")
	frame("POPM", "me\x00\xc4\x00\x00")
	frame("APIC", "\x03image/jpeg\x00\x04the back\x00not a picture")
	n := frames.Len()
	b := append([]byte("ID3\x04\x00\x00"), byte(n>>21&0x7f), byte(n>>14&0x7f), byte(n>>7&0x7f), byte(n&0x7f))
	b = append(b, frames.Bytes()...)
	info, tags, pictures, err := All(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range tags {
		got = append(got, x.Name+"="+x.Value)
	}
	if s := strings.Join(got, "|"); s != "TPE1=Ana; Rui|TKEY=Am|TXXX MusicBrainz Album Type=album; live|WXXX home=https://example.com/|USLT=Lá\nlá|UFID http://musicbrainz.org=abc-1|PRIV someone=(3 bytes)|POPM me=196 of 255" {
		t.Fatal(s)
	}
	if info.ReleaseType != "album; live" {
		t.Fatalf("%+v", info)
	}
	if len(pictures) != 1 || pictures[0] != (Picture{Kind: "Back cover", Type: "image/jpeg", About: "the back", Size: 13}) {
		t.Fatalf("%+v", pictures)
	}
}

// Broken files give less, never a panic.
func TestAllHostile(t *testing.T) {
	for _, file := range []string{"song.mp3", "song.flac", "song.opus", "song.ogg", "song.m4a", "song.wav"} {
		b, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < min(len(b), 4000); i++ {
			for _, x := range []byte{0, 0x7f, 0xff} {
				old := b[i]
				b[i] = x
				All(bytes.NewReader(b), int64(len(b)))
				b[i] = old
			}
			All(bytes.NewReader(b[:i]), int64(i))
		}
	}
}
