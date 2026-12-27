package mediatags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func aJPEG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 40))
	for i := range 1600 {
		img.Set(i%40, i/40, c)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// rewrite writes tags and looks at the result; it gives the new file.
func rewrite(t *testing.T, old []byte, e Edit) []byte {
	t.Helper()
	was := bytes.Clone(old)
	var out bytes.Buffer
	if err := Write(&out, bytes.NewReader(old), int64(len(old)), e); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(was, old) {
		t.Fatal("it changed what it was given")
	}
	if err := Same(bytes.NewReader(old), int64(len(old)), bytes.NewReader(out.Bytes()), int64(out.Len()), e); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

var everyField = map[string]string{"title": "Canção № 1", "artist": "Ana; Rui Lua", "album": "Mar; e Céu", "albumArtist": "Ana", "genre": "Fado; Pop",
	"year": "2021", "kind": "ep", "track": "7", "disc": "2", "bpm": "128"}

func kinds(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, n := range []string{"mp3", "flac", "m4a"} {
		b, err := os.ReadFile(filepath.Join("testdata", "song."+n))
		if err != nil {
			t.Fatal(err)
		}
		out[n] = b
	}
	mp3 := out["mp3"]
	_, frames, at, err := id3Frames(bytes.NewReader(mp3), int64(len(mp3)))
	if err != nil || len(frames) == 0 {
		t.Fatal(err)
	}
	audio := mp3[at:]
	out["bare mp3"] = audio
	v1 := append([]byte("TAG"), make([]byte, 125)...)
	copy(v1[3:], "Old title")
	copy(v1[33:], "Old artist")
	copy(v1[93:], "1970")
	v1[126], v1[127] = 4, 17
	out["mp3 with a short tag"] = slices.Concat(audio, v1)
	frame := func(ver byte, id string, flags byte, body []byte) []byte {
		if ver == 2 {
			return slices.Concat([]byte(id), []byte{0, byte(len(body) >> 8), byte(len(body))}, body)
		}
		h := append([]byte(id), 0, 0, 0, 0, 0, flags)
		if ver == 4 {
			putSynchsafe(h[4:], len(body))
		} else {
			binary.BigEndian.PutUint32(h[4:], uint32(len(body)))
		}
		return append(h, body...)
	}
	tag := func(ver, flags byte, body []byte) []byte {
		h := []byte{'I', 'D', '3', ver, 0, flags, 0, 0, 0, 0}
		putSynchsafe(h[6:], len(body))
		return slices.Concat(h, body, audio, v1)
	}
	pic := func(kind byte, b string) []byte {
		return slices.Concat([]byte("\x00image/png\x00"), []byte{kind, 0}, []byte(b))
	}
	many := func(ver byte) []byte {
		return slices.Concat(frame(ver, "TIT2", 0, []byte("\x00Old")), frame(ver, "TPE1", 0, []byte("\x01\xff\xfeO\x00l\x00")), frame(ver, "APIC", 0, pic(8, "the singer")),
			frame(ver, "APIC", 0, pic(3, "the front")), frame(ver, "TXXX", 0, []byte("\x00MusicBrainz Album Type\x00album")), frame(ver, "TXXX", 0, []byte("\x00ARTISTS\x00Old")),
			frame(ver, "TXXX", 0, []byte("\x00Mine\x00keep")), frame(ver, "PRIV", 0, []byte("who\x00\x01\x02\xff\x00\xe0")), frame(ver, "TRCK", 0, []byte("\x003/12")), frame(ver, "TORY", 0, []byte("\x001969")), make([]byte, 300))
	}
	out["mp3 2.3"], out["mp3 2.4"] = tag(3, 0, many(3)), tag(4, 0, many(4))
	out["mp3 2.3, unsynchronised"] = tag(3, 0x80, bytes.ReplaceAll(many(3), []byte{0xFF}, []byte{0xFF, 0}))
	out["mp3 2.3, with more in front"] = tag(3, 0x40, append([]byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0}, many(3)...))
	out["mp3 2.2"] = tag(2, 0, slices.Concat(frame(2, "TT2", 0, []byte("\x00Old")), frame(2, "PIC", 0, append([]byte("\x00PNG\x08\x00"), "the singer"...)), frame(2, "TXX", 0, []byte("\x00Mine\x00keep"))))
	flac := out["flac"]
	blocks, at, err := flacBlocks(bytes.NewReader(flac), int64(len(flac)))
	if err != nil {
		t.Fatal(err)
	}
	out["bare flac"] = slices.Concat([]byte("fLaC\x80\x00\x00\x22"), blocks[0].body, flac[at:])
	m4a := out["m4a"]
	as, _, err := atoms(m4a)
	if err != nil {
		t.Fatal(err)
	}
	// The box with the tags first, and last.
	for _, first := range []bool{true, false} {
		as := slices.Clone(as)
		slices.SortStableFunc(as, func(a, b atom) int {
			rank := func(a atom) int {
				switch {
				case a.typ == "ftyp":
					return 0
				case (a.typ == "moov") == first:
					return 1
				}
				return 2
			}
			return rank(a) - rank(b)
		})
		b := atomsBytes(as)
		from, was := bytes.Index(m4a, []byte("mdat")), 0
		is := bytes.Index(b, []byte("mdat"))
		start, end, _, err := moovOf(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		if err := eachChunk(b[start+8:end], func(at uint64) (uint64, error) { was++; return at + uint64(is) - uint64(from), nil }); err != nil || was == 0 {
			t.Fatal(err, was)
		}
		out["m4a, tags "+map[bool]string{true: "first", false: "last"}[first]] = b
	}
	return out
}

func TestWrite(t *testing.T) {
	red, blue := aJPEG(t, color.RGBA{200, 0, 0, 255}), aJPEG(t, color.RGBA{0, 0, 200, 255})
	for name, old := range kinds(t) {
		t.Run(name, func(t *testing.T) {
			rewrite(t, old, Edit{})
			for f, v := range everyField {
				one := rewrite(t, old, Edit{Set: map[string]string{f: v}})
				rewrite(t, one, Edit{Set: map[string]string{f: ""}})
				rewrite(t, old, Edit{Set: map[string]string{f: ""}})
			}
			all := rewrite(t, old, Edit{Set: everyField, Cover: red})
			info, tags, pictures, err := All(bytes.NewReader(all), int64(len(all)))
			if err != nil || info.Title != everyField["title"] || info.Artist != "Ana; Rui Lua" || info.Album != "Mar; e Céu" || info.Track != 7 || info.ReleaseType != "ep" || info.BPM != 128 {
				t.Fatalf("%+v %v", info, err)
			}
			if strings.Contains(string(old), "keep") && !slices.ContainsFunc(tags, func(x Tag) bool { return x.Name == "TXXX Mine" && x.Value == "keep" }) {
				t.Fatal(tags)
			}
			if strings.Contains(string(old), "the singer") && (len(pictures) != 2 || pictures[1].Kind != "Artist") {
				t.Fatal(pictures)
			}
			// Again, over what it wrote; and with nothing in it.
			again := rewrite(t, all, Edit{Set: map[string]string{"title": "B"}, Cover: blue})
			if bytes.Contains(again, red) || !bytes.Contains(again, blue) {
				t.Fatal("the covers")
			}
			none := maps.Clone(everyField)
			for f := range none {
				none[f] = ""
			}
			rewrite(t, all, Edit{Set: none})
		})
	}
}

// Same notices what Write could get wrong.
func TestSameNotices(t *testing.T) {
	e := Edit{Set: map[string]string{"title": "New"}}
	for name, old := range kinds(t) {
		b := rewrite(t, old, e)
		same := func(b []byte, e Edit) error {
			return Same(bytes.NewReader(old), int64(len(old)), bytes.NewReader(b), int64(len(b)), e)
		}
		if err := same(b, Edit{Set: map[string]string{"title": "Else"}}); !errors.Is(err, ErrDiffers) {
			t.Fatal(name, "another title:", err)
		}
		if err := same(b, Edit{}); !errors.Is(err, ErrDiffers) {
			t.Fatal(name, "a title nobody asked for:", err)
		}
		if err := same(rewrite(t, b, Edit{Set: map[string]string{"album": "Else"}}), e); !errors.Is(err, ErrDiffers) {
			t.Fatal(name, "another album:", err)
		}
		// One bit of the audio, near where it ends, and a byte less.
		at := len(b) - 300
		if strings.HasPrefix(name, "m4a") {
			at = bytes.Index(b, []byte("mdat")) + 100
		}
		x := bytes.Clone(b)
		x[at] ^= 1
		if err := same(x, e); err == nil {
			t.Fatal(name, "audio changed")
		}
		if err := same(slices.Delete(bytes.Clone(b), at, at+1), e); err == nil {
			t.Fatal(name, "audio cut")
		}
	}
	// Places of the audio left as they were.
	old := kinds(t)["m4a, tags first"]
	b := rewrite(t, old, Edit{Set: everyField})
	start, end, _, _ := moovOf(bytes.NewReader(b), int64(len(b)))
	eachChunk(b[start+8:end], func(at uint64) (uint64, error) { return at - 1, nil })
	if err := Same(bytes.NewReader(old), int64(len(old)), bytes.NewReader(b), int64(len(b)), Edit{Set: everyField}); err == nil {
		t.Fatal("the places")
	}
}

func TestWriteRefuses(t *testing.T) {
	try := func(b []byte, e Edit) error {
		return Write(&bytes.Buffer{}, bytes.NewReader(b), int64(len(b)), e)
	}
	title := Edit{Set: map[string]string{"title": "x"}}
	for _, n := range []string{"ogg", "opus", "wav"} {
		b, _ := os.ReadFile(filepath.Join("testdata", "song."+n))
		if err := try(b, title); !errors.Is(err, ErrKind) {
			t.Fatal(n, err)
		}
	}
	all := kinds(t)
	odd := map[string][]byte{}
	x := bytes.Clone(all["mp3 2.3"])
	copy(x[bytes.Index(x, []byte("PRIV")):], "pr v")
	odd["a name that isn't one"] = x
	x = bytes.Clone(all["mp3 2.3"])
	x[bytes.Index(x, []byte("1969"))+20] = 7
	odd["not padding"] = x
	odd["flac after an ID3 tag"] = append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), all["flac"]...)
	odd["in pieces"] = append(bytes.Clone(all["m4a"]), atom{"moof", nil}.bytes()...)
	x = bytes.Clone(all["m4a"])
	copy(x[bytes.Index(x, []byte("mdirappl")):], "ID32")
	odd["other tags"] = x
	for name, b := range odd {
		if err := try(b, title); !errors.Is(err, ErrOdd) && !errors.Is(err, ErrKind) {
			t.Fatal(name, err)
		}
	}
	if try(all["mp3"], Edit{Set: map[string]string{"lyrics": "x"}}) == nil || try(all["mp3"], Edit{Cover: []byte("no")}) == nil {
		t.Fatal("not a field, not a picture")
	}
}

// Broken files never make it panic, and what it writes from them is right or refused.
func FuzzWrite(f *testing.F) {
	for _, n := range []string{"mp3", "flac", "m4a"} {
		b, _ := os.ReadFile(filepath.Join("testdata", "song."+n))
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		e := Edit{Set: everyField}
		var out bytes.Buffer
		if Write(&out, bytes.NewReader(b), int64(len(b)), e) != nil {
			return
		}
		Same(bytes.NewReader(b), int64(len(b)), bytes.NewReader(out.Bytes()), int64(out.Len()), e)
	})
}
