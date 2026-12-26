package chapters

import (
	"encoding/binary"
	"io"
	"unicode/utf16"
)

// MP4 (ISO base media) files keep chapters in one of two ways, often both:
//
//   - A QuickTime chapter track: a text track that another track points to
//     with tref/chap. Each sample is a chapter's title, and the sample's
//     time in that track is when the chapter starts. iTunes, Apple Books,
//     ffmpeg and most audiobook tools write it.
//   - Nero's "chpl" box in moov/udta: a list of start times and titles.

const (
	maxBoxes = 2000
	maxTable = 1 << 20 // bytes of one sample table of a chapter track
	maxChpl  = 1 << 20
)

type box struct {
	typ        string
	start, end int64 // the box's content, after its header
}

// boxes lists the boxes between start and end.
func boxes(r io.ReaderAt, start, end int64) []box {
	var out []box
	for off := start; off+8 <= end && len(out) < maxBoxes; {
		h := readAt(r, off, 16, end)
		if len(h) < 8 {
			break
		}
		size := int64(binary.BigEndian.Uint32(h))
		hdr := int64(8)
		switch size {
		case 0:
			size = end - off
		case 1:
			if len(h) < 16 {
				return out
			}
			size = int64(binary.BigEndian.Uint64(h[8:]))
			hdr = 16
		}
		if size < hdr || size > end-off {
			break
		}
		out = append(out, box{typ: string(h[4:8]), start: off + hdr, end: off + size})
		off += size
	}
	return out
}

func find(bs []box, typ string) (box, bool) {
	for _, b := range bs {
		if b.typ == typ {
			return b, true
		}
	}
	return box{}, false
}

// content reads a box's content, up to max bytes.
func content(r io.ReaderAt, b box, max int64) []byte {
	n := b.end - b.start
	if n > max {
		n = max
	}
	return readAt(r, b.start, n, b.end)
}

type track struct {
	id        uint32
	chap      []uint32 // tracks holding this one's chapters
	timescale uint32
	handler   string
	stbl      []box
}

func readMP4(r io.ReaderAt, size int64) (*Info, error) {
	info := &Info{}
	moov, ok := find(boxes(r, 0, size), "moov")
	if !ok {
		return info, nil
	}
	kids := boxes(r, moov.start, moov.end)
	if mvhd, ok := find(kids, "mvhd"); ok {
		b := content(r, mvhd, 32)
		var scale uint32
		var dur uint64
		if len(b) >= 20 && b[0] == 0 {
			scale, dur = binary.BigEndian.Uint32(b[12:]), uint64(binary.BigEndian.Uint32(b[16:]))
		} else if len(b) >= 32 && b[0] == 1 {
			scale, dur = binary.BigEndian.Uint32(b[20:]), binary.BigEndian.Uint64(b[24:])
		}
		if scale > 0 && dur != 0xFFFFFFFF && dur != 1<<64-1 {
			info.Duration = float64(dur) / float64(scale)
		}
	}

	var tracks []track
	for _, t := range kids {
		if t.typ != "trak" || len(tracks) >= 64 {
			continue
		}
		tracks = append(tracks, readTrak(r, t))
	}
	want := map[uint32]bool{}
	for _, t := range tracks {
		for _, id := range t.chap {
			want[id] = true
		}
	}
	for _, t := range tracks {
		if want[t.id] && t.id != 0 {
			if cs := trackChapters(r, t, size); len(cs) > 0 {
				info.Chapters = cs
				return info, nil
			}
		}
	}

	if udta, ok := find(kids, "udta"); ok {
		if chpl, ok := find(boxes(r, udta.start, udta.end), "chpl"); ok {
			info.Chapters = readChpl(content(r, chpl, maxChpl))
		}
	}
	return info, nil
}

func readTrak(r io.ReaderAt, trak box) track {
	var t track
	kids := boxes(r, trak.start, trak.end)
	if tkhd, ok := find(kids, "tkhd"); ok {
		b := content(r, tkhd, 24)
		if len(b) >= 16 && b[0] == 0 {
			t.id = binary.BigEndian.Uint32(b[12:])
		} else if len(b) >= 24 && b[0] == 1 {
			t.id = binary.BigEndian.Uint32(b[20:])
		}
	}
	if tref, ok := find(kids, "tref"); ok {
		for _, ref := range boxes(r, tref.start, tref.end) {
			if ref.typ != "chap" {
				continue
			}
			b := content(r, ref, 4*64)
			for i := 0; i+4 <= len(b); i += 4 {
				t.chap = append(t.chap, binary.BigEndian.Uint32(b[i:]))
			}
		}
	}
	mdia, ok := find(kids, "mdia")
	if !ok {
		return t
	}
	mk := boxes(r, mdia.start, mdia.end)
	if mdhd, ok := find(mk, "mdhd"); ok {
		b := content(r, mdhd, 24)
		if len(b) >= 16 && b[0] == 0 {
			t.timescale = binary.BigEndian.Uint32(b[12:])
		} else if len(b) >= 24 && b[0] == 1 {
			t.timescale = binary.BigEndian.Uint32(b[20:])
		}
	}
	if hdlr, ok := find(mk, "hdlr"); ok {
		if b := content(r, hdlr, 12); len(b) >= 12 {
			t.handler = string(b[8:12])
		}
	}
	if minf, ok := find(mk, "minf"); ok {
		if stbl, ok := find(boxes(r, minf.start, minf.end), "stbl"); ok {
			t.stbl = boxes(r, stbl.start, stbl.end)
		}
	}
	return t
}

// trackChapters reads a QuickTime chapter track: each sample's time and title.
func trackChapters(r io.ReaderAt, t track, size int64) []Chapter {
	if t.timescale == 0 {
		return nil
	}
	table := func(typ string) []byte {
		b, ok := find(t.stbl, typ)
		if !ok {
			return nil
		}
		return content(r, b, maxTable)
	}
	// Sample durations.
	stts := table("stts")
	var starts []float64
	if len(stts) >= 8 {
		n := int(binary.BigEndian.Uint32(stts[4:]))
		var at uint64
		for i := 0; i < n && 8+i*8+8 <= len(stts) && len(starts) < maxChapters; i++ {
			count := binary.BigEndian.Uint32(stts[8+i*8:])
			delta := binary.BigEndian.Uint32(stts[12+i*8:])
			for j := uint32(0); j < count && len(starts) < maxChapters; j++ {
				starts = append(starts, float64(at)/float64(t.timescale))
				at += uint64(delta)
			}
		}
	}
	// Sample sizes.
	stsz := table("stsz")
	var sizes []uint32
	if len(stsz) >= 12 {
		fixed := binary.BigEndian.Uint32(stsz[4:])
		n := int(binary.BigEndian.Uint32(stsz[8:]))
		for i := 0; i < n && i < maxChapters; i++ {
			if fixed != 0 {
				sizes = append(sizes, fixed)
			} else if 12+i*4+4 <= len(stsz) {
				sizes = append(sizes, binary.BigEndian.Uint32(stsz[12+i*4:]))
			} else {
				break
			}
		}
	}
	// Chunk offsets.
	var chunks []int64
	if b := table("stco"); len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b[4:]))
		for i := 0; i < n && 8+i*4+4 <= len(b) && i < maxChapters; i++ {
			chunks = append(chunks, int64(binary.BigEndian.Uint32(b[8+i*4:])))
		}
	} else if b := table("co64"); len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b[4:]))
		for i := 0; i < n && 8+i*8+8 <= len(b) && i < maxChapters; i++ {
			chunks = append(chunks, int64(binary.BigEndian.Uint64(b[8+i*8:])))
		}
	}
	// Samples per chunk.
	type run struct{ first, per uint32 }
	var runs []run
	if b := table("stsc"); len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b[4:]))
		for i := 0; i < n && 8+i*12+12 <= len(b) && i < maxChapters; i++ {
			runs = append(runs, run{binary.BigEndian.Uint32(b[8+i*12:]), binary.BigEndian.Uint32(b[12+i*12:])})
		}
	}
	if len(runs) == 0 {
		runs = []run{{1, 1}}
	}

	var out []Chapter
	sample := 0
	for ci := 0; ci < len(chunks) && sample < len(starts) && sample < len(sizes); ci++ {
		per := uint32(1)
		for _, rn := range runs {
			if uint64(rn.first) <= uint64(ci+1) {
				per = rn.per
			}
		}
		off := chunks[ci]
		for j := uint32(0); j < per && sample < len(starts) && sample < len(sizes); j++ {
			sz := int64(sizes[sample])
			out = append(out, Chapter{Start: starts[sample], Title: sampleText(readAt(r, off, min(sz, 2+maxTitle*2), size))})
			off += sz
			sample++
		}
	}
	return out
}

// sampleText reads a text sample: a 16-bit length, then the text in UTF-8
// or, after a byte-order mark, UTF-16.
func sampleText(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	n := int(binary.BigEndian.Uint16(b))
	b = b[2:]
	if n < len(b) {
		b = b[:n]
	}
	return decodeText(b)
}

func decodeText(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xFE && b[1] == 0xFF || b[0] == 0xFF && b[1] == 0xFE) {
		be := b[0] == 0xFE
		b = b[2:]
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			if be {
				u = append(u, binary.BigEndian.Uint16(b[i:]))
			} else {
				u = append(u, binary.LittleEndian.Uint16(b[i:]))
			}
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}

// readChpl reads Nero's chapter list: version and flags, four more bytes
// in version 1, a count, then for each chapter its start in units of 100
// ns, the title's length in bytes and the title.
func readChpl(b []byte) []Chapter {
	if len(b) < 5 {
		return nil
	}
	p := 4
	if b[0] == 1 {
		p += 4
	}
	if p >= len(b) {
		return nil
	}
	n := int(b[p])
	p++
	var out []Chapter
	for i := 0; i < n && p+9 <= len(b); i++ {
		start := binary.BigEndian.Uint64(b[p:])
		l := int(b[p+8])
		p += 9
		if p+l > len(b) {
			break
		}
		out = append(out, Chapter{Start: float64(start) / 1e7, Title: string(b[p : p+l])})
		p += l
	}
	return out
}
