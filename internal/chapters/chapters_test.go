package chapters

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"unicode/utf16"
)

// ---- MP4 builders ----

func mp4Box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	b := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(b, uint32(8+len(body)))
	copy(b[4:], typ)
	return append(b, body...)
}

func u32(vs ...uint32) []byte {
	b := make([]byte, 4*len(vs))
	for i, v := range vs {
		binary.BigEndian.PutUint32(b[i*4:], v)
	}
	return b
}

func u64(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

func textSample(s string) []byte {
	b := make([]byte, 2)
	binary.BigEndian.PutUint16(b, uint16(len(s)))
	return append(b, s...)
}

// mp4File builds an MP4 with an audio track pointing at a text chapter
// track (timescale 1000), whose samples sit in mdat, and optionally a chpl.
func mp4File(titles []string, durations []uint32, chpl []byte) []byte {
	ftyp := mp4Box("ftyp", []byte("M4B "), u32(0), []byte("M4B isom"))
	// Samples: one chunk per sample.
	var mdatBody []byte
	var sizes []uint32
	var rel []uint32
	for _, t := range titles {
		s := textSample(t)
		rel = append(rel, uint32(len(mdatBody)))
		sizes = append(sizes, uint32(len(s)))
		mdatBody = append(mdatBody, s...)
	}
	mdat := mp4Box("mdat", mdatBody)
	build := func(mdatAt uint32) []byte {
		var total uint32
		for _, d := range durations {
			total += d
		}
		mvhd := mp4Box("mvhd", u32(0, 0, 0, 1000, total), make([]byte, 80))
		audio := mp4Box("trak",
			mp4Box("tkhd", u32(0, 0, 0, 1, 0, total)),
			mp4Box("tref", mp4Box("chap", u32(2))),
			mp4Box("mdia", mp4Box("mdhd", u32(0, 0, 0, 44100, total*44)), mp4Box("hdlr", u32(0, 0), []byte("soun"))),
		)
		var stts []byte
		stts = append(stts, u32(0, uint32(len(durations)))...)
		for _, d := range durations {
			stts = append(stts, u32(1, d)...)
		}
		stsz := append(u32(0, 0, uint32(len(sizes))), u32(sizes...)...)
		stsc := u32(0, 1, 1, 1, 1)
		var offs []uint32
		for _, o := range rel {
			offs = append(offs, mdatAt+8+o)
		}
		stco := append(u32(0, uint32(len(offs))), u32(offs...)...)
		text := mp4Box("trak",
			mp4Box("tkhd", u32(0, 0, 0, 2, 0, total)),
			mp4Box("mdia",
				mp4Box("mdhd", u32(0, 0, 0, 1000, total)),
				mp4Box("hdlr", u32(0, 0), []byte("text")),
				mp4Box("minf", mp4Box("stbl", mp4Box("stts", stts), mp4Box("stsz", stsz), mp4Box("stsc", stsc), mp4Box("stco", stco))),
			),
		)
		kids := [][]byte{mvhd, audio}
		if len(titles) > 0 {
			kids = append(kids, text)
		}
		if chpl != nil {
			kids = append(kids, mp4Box("udta", mp4Box("chpl", chpl)))
		}
		return mp4Box("moov", kids...)
	}
	// moov after ftyp, then mdat: work out where mdat lands.
	moov := build(0)
	moov = build(uint32(len(ftyp) + len(moov)))
	return bytes.Join([][]byte{ftyp, moov, mdat}, nil)
}

func chplBody(entries []Chapter) []byte {
	b := append(u32(0x01000000, 0), byte(len(entries)))
	for _, e := range entries {
		b = append(b, u64(uint64(e.Start*1e7))...)
		b = append(b, byte(len(e.Title)))
		b = append(b, e.Title...)
	}
	return b
}

func read(t *testing.T, b []byte) *Info {
	t.Helper()
	info, err := Read(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func same(t *testing.T, got []Chapter, want []Chapter) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d chapters %+v, want %d %+v", len(got), got, len(want), want)
	}
	for i := range got {
		if math.Abs(got[i].Start-want[i].Start) > 1e-6 || math.Abs(got[i].End-want[i].End) > 1e-6 || got[i].Title != want[i].Title {
			t.Errorf("chapter %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestMP4ChapterTrack(t *testing.T) {
	b := mp4File([]string{"Opening", "", "The end"}, []uint32{60000, 90500, 30000}, nil)
	info := read(t, b)
	if math.Abs(info.Duration-180.5) > 1e-9 {
		t.Errorf("duration = %v", info.Duration)
	}
	same(t, info.Chapters, []Chapter{
		{Start: 0, End: 60, Title: "Opening"},
		{Start: 60, End: 150.5, Title: "Chapter 2"},
		{Start: 150.5, End: 180.5, Title: "The end"},
	})
}

func TestMP4UTF16Title(t *testing.T) {
	u := utf16.Encode([]rune("Capítulo ✓"))
	s := []byte{0xFE, 0xFF}
	for _, c := range u {
		s = binary.BigEndian.AppendUint16(s, c)
	}
	if got := sampleText(append(binary.BigEndian.AppendUint16(nil, uint16(len(s))), s...)); got != "Capítulo ✓" {
		t.Errorf("got %q", got)
	}
}

func TestMP4Nero(t *testing.T) {
	b := mp4File(nil, []uint32{100000}, chplBody([]Chapter{{Start: 0, Title: "One"}, {Start: 42.5, Title: "Two"}}))
	info := read(t, b)
	same(t, info.Chapters, []Chapter{{Start: 0, End: 42.5, Title: "One"}, {Start: 42.5, End: 100, Title: "Two"}})
}

func TestMP4TrackPreferredOverNero(t *testing.T) {
	b := mp4File([]string{"A", "B"}, []uint32{1000, 1000}, chplBody([]Chapter{{Start: 0, Title: "Nero"}}))
	same(t, read(t, b).Chapters, []Chapter{{Start: 0, End: 1, Title: "A"}, {Start: 1, End: 2, Title: "B"}})
}

func TestMP4NoChapters(t *testing.T) {
	info := read(t, mp4File(nil, []uint32{5000}, nil))
	if len(info.Chapters) != 0 || info.Duration != 5 {
		t.Errorf("%+v", info)
	}
}

// ---- Matroska builders ----

func ebmlID(id uint32) []byte {
	switch {
	case id > 0xFFFFFF:
		return u32(id)
	case id > 0xFFFF:
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	case id > 0xFF:
		return []byte{byte(id >> 8), byte(id)}
	}
	return []byte{byte(id)}
}

func el(id uint32, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	// An 8-byte size, as some muxers write.
	size := u64(uint64(len(body)))
	size[0] = 0x01
	return append(append(ebmlID(id), size...), body...)
}

func uel(id uint32, v uint64) []byte { return el(id, u64(v)) }

func fel(id uint32, v float64) []byte { return el(id, u64(math.Float64bits(v))) }

func atom(startNS uint64, title string, extra ...[]byte) []byte {
	parts := [][]byte{uel(idTimeStart, startNS), el(idDisplay, el(idString, []byte(title)), el(0x437C, []byte("eng")))}
	return el(idAtom, append(parts, extra...)...)
}

func mkvFile(chapters []byte, chaptersAfterCluster bool) []byte {
	head := el(idEBML, el(0x4282, []byte("matroska")))
	info := el(idInfo, uel(idTimecode, 1000000), fel(idDuration, 300000)) // 300 s
	cluster := el(idCluster, uel(0xE7, 0), el(0xA3, make([]byte, 64)))
	var body []byte
	if chaptersAfterCluster {
		// SeekHead first, pointing past the cluster.
		seekLen := len(el(idSeekHead, el(idSeek, el(idSeekID, ebmlID(idChapters)), uel(idSeekPos, 0))))
		pos := uint64(seekLen + len(info) + len(cluster))
		seek := el(idSeekHead, el(idSeek, el(idSeekID, ebmlID(idChapters)), uel(idSeekPos, pos)))
		body = bytes.Join([][]byte{seek, info, cluster, chapters}, nil)
	} else {
		body = bytes.Join([][]byte{info, chapters, cluster}, nil)
	}
	return append(head, el(idSegment, body)...)
}

func TestMKVChapters(t *testing.T) {
	ch := el(idChapters, el(idEdition,
		atom(0, "Intro"),
		atom(10_000_000_000, "Hidden", uel(idFlagHidden, 1)),
		atom(95_500_000_000, "Middle"),
		atom(200_000_000_000, "Credits"),
	))
	for _, after := range []bool{false, true} {
		info := read(t, mkvFile(ch, after))
		if info.Duration != 300 {
			t.Errorf("duration %v", info.Duration)
		}
		same(t, info.Chapters, []Chapter{
			{Start: 0, End: 95.5, Title: "Intro"},
			{Start: 95.5, End: 200, Title: "Middle"},
			{Start: 200, End: 300, Title: "Credits"},
		})
	}
}

func TestMKVDefaultEdition(t *testing.T) {
	ch := el(idChapters,
		el(idEdition, atom(0, "First edition")),
		el(idEdition, uel(idEdDefault, 1), atom(0, "Default"), atom(5_000_000_000, "Next")),
	)
	same(t, read(t, mkvFile(ch, false)).Chapters, []Chapter{{Start: 0, End: 5, Title: "Default"}, {Start: 5, End: 300, Title: "Next"}})
}

func TestNotMedia(t *testing.T) {
	for _, b := range [][]byte{nil, []byte("hello world, not a film"), {0x1a, 0x45}} {
		if _, err := Read(bytes.NewReader(b), int64(len(b))); err != ErrNone {
			t.Errorf("%q: err = %v", b, err)
		}
	}
}

// Cut-off and corrupted files give fewer chapters, never a panic.
func TestBrokenFiles(t *testing.T) {
	files := [][]byte{
		mp4File([]string{"A", "B", "C"}, []uint32{1, 2, 3}, chplBody([]Chapter{{Start: 1, Title: "x"}})),
		mkvFile(el(idChapters, el(idEdition, atom(0, "A"), atom(1, "B"))), true),
	}
	for _, f := range files {
		for n := 0; n < len(f); n += 3 {
			b := f[:n]
			Read(bytes.NewReader(b), int64(len(b)))
		}
		for i := 0; i < len(f); i += 2 {
			b := bytes.Clone(f)
			b[i] ^= 0xFF
			Read(bytes.NewReader(b), int64(len(b)))
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add(mp4File([]string{"A", "B"}, []uint32{1000, 1000}, chplBody([]Chapter{{Start: 0, Title: "N"}})))
	f.Add(mkvFile(el(idChapters, el(idEdition, atom(0, "A"))), true))
	f.Fuzz(func(t *testing.T, b []byte) {
		info, err := Read(bytes.NewReader(b), int64(len(b)))
		if err == nil && len(info.Chapters) > maxChapters {
			t.Fatal("too many chapters")
		}
	})
}
