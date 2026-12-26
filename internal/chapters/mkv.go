package chapters

import (
	"encoding/binary"
	"io"
	"math"
	"math/bits"
)

// Matroska (MKV, MKA, WebM) keeps chapters in the segment's Chapters
// element: editions, each a list of chapter atoms with a start time in
// nanoseconds and a title per language. Chapters usually come before the
// first cluster; when they don't, the SeekHead says where they are.

const (
	idEBML        = 0x1A45DFA3
	idSegment     = 0x18538067
	idSeekHead    = 0x114D9B74
	idSeek        = 0x4DBB
	idSeekID      = 0x53AB
	idSeekPos     = 0x53AC
	idInfo        = 0x1549A966
	idTimecode    = 0x2AD7B1
	idDuration    = 0x4489
	idChapters    = 0x1043A770
	idEdition     = 0x45B9
	idEdDefault   = 0x45DB
	idEdHidden    = 0x45BD
	idAtom        = 0xB6
	idTimeStart   = 0x91
	idTimeEnd     = 0x92
	idFlagHidden  = 0x98
	idFlagEnabled = 0x4598
	idDisplay     = 0x80
	idString      = 0x85
	idCluster     = 0x1F43B675

	maxElement  = 4 << 20 // bytes of the Chapters, Info or SeekHead element
	maxTopLevel = 256
	unknownSize = -1
)

// vint reads an EBML variable-length number. For IDs the length marker is
// kept; for sizes it is removed and all ones means "unknown".
func vint(b []byte, id bool) (val int64, n int, ok bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	n = bits.LeadingZeros8(b[0]) + 1
	if n > 8 || (id && n > 4) || len(b) < n {
		return 0, 0, false
	}
	var v uint64
	first := uint64(b[0])
	if !id {
		first &= 0xFF >> n
	}
	v = first
	allOnes := first == uint64(0xFF>>n)
	for i := 1; i < n; i++ {
		v = v<<8 | uint64(b[i])
		if b[i] != 0xFF {
			allOnes = false
		}
	}
	if !id && allOnes {
		return unknownSize, n, true
	}
	if v > math.MaxInt64 {
		return 0, 0, false
	}
	return int64(v), n, true
}

type element struct {
	id         int64
	start, end int64 // content; end is -1 for an unknown size
}

// header reads the element header at off in the file.
func header(r io.ReaderAt, off, size int64) (element, bool) {
	h := readAt(r, off, 12, size)
	id, n, ok := vint(h, true)
	if !ok {
		return element{}, false
	}
	sz, m, ok := vint(h[n:], false)
	if !ok {
		return element{}, false
	}
	e := element{id: id, start: off + int64(n+m), end: unknownSize}
	if sz != unknownSize {
		if sz > size-e.start {
			sz = size - e.start // a cut-off file: read what is there
		}
		e.end = e.start + sz
	}
	return e, true
}

// children parses the elements inside b.
func children(b []byte, fn func(id int64, data []byte)) {
	for p, count := 0, 0; p < len(b) && count < 100000; count++ {
		id, n, ok := vint(b[p:], true)
		if !ok {
			return
		}
		sz, m, ok := vint(b[p+n:], false)
		if !ok || sz == unknownSize {
			return
		}
		start := p + n + m
		if sz > int64(len(b)-start) {
			return
		}
		fn(id, b[start:start+int(sz)])
		p = start + int(sz)
	}
}

func uintOf(b []byte) uint64 {
	if len(b) > 8 {
		return 0
	}
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

func floatOf(b []byte) float64 {
	switch len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	}
	return 0
}

func readMKV(r io.ReaderAt, size int64) (*Info, error) {
	info := &Info{}
	ebml, ok := header(r, 0, size)
	if !ok || ebml.id != idEBML || ebml.end < 0 {
		return info, nil
	}
	// The segment follows the EBML header (perhaps after some Void).
	var seg element
	found := false
	for off, i := ebml.end, 0; off < size && i < 16; i++ {
		e, ok := header(r, off, size)
		if !ok {
			break
		}
		if e.id == idSegment {
			seg, found = e, true
			break
		}
		if e.end < 0 {
			break
		}
		off = e.end
	}
	if !found {
		return info, nil
	}
	segEnd := seg.end
	if segEnd < 0 {
		segEnd = size
	}
	read := func(e element) []byte {
		if e.end < 0 || e.end-e.start > maxElement {
			return nil
		}
		return readAt(r, e.start, e.end-e.start, size)
	}

	var chaps, inf []byte
	seek := map[int64]int64{}
	for off, i := seg.start, 0; off < segEnd && i < maxTopLevel; i++ {
		e, ok := header(r, off, size)
		if !ok {
			break
		}
		switch e.id {
		case idSeekHead:
			children(read(e), func(id int64, d []byte) {
				if id != idSeek {
					return
				}
				var sid, pos int64 = 0, -1
				children(d, func(id int64, v []byte) {
					switch id {
					case idSeekID:
						sid = int64(uintOf(v))
					case idSeekPos:
						pos = int64(uintOf(v))
					}
				})
				if pos >= 0 && (sid == idChapters || sid == idInfo) {
					seek[sid] = pos
				}
			})
		case idInfo:
			inf = read(e)
		case idChapters:
			chaps = read(e)
		}
		if e.id == idCluster || e.end < 0 || (chaps != nil && inf != nil) {
			break
		}
		off = e.end
	}
	at := func(id int64) []byte {
		pos, ok := seek[id]
		if !ok || pos < 0 || pos > size-seg.start {
			return nil
		}
		e, ok := header(r, seg.start+pos, size)
		if !ok || e.id != id {
			return nil
		}
		return read(e)
	}
	if inf == nil {
		inf = at(idInfo)
	}
	if chaps == nil {
		chaps = at(idChapters)
	}

	scale := uint64(1000000)
	var dur float64
	children(inf, func(id int64, d []byte) {
		switch id {
		case idTimecode:
			if v := uintOf(d); v > 0 {
				scale = v
			}
		case idDuration:
			dur = floatOf(d)
		}
	})
	if dur > 0 && !math.IsInf(dur, 0) && !math.IsNaN(dur) {
		info.Duration = dur * float64(scale) / 1e9
	}
	info.Chapters = mkvChapters(chaps)
	return info, nil
}

// mkvChapters reads the default edition (or the first shown one).
func mkvChapters(b []byte) []Chapter {
	var best []Chapter
	bestDefault := false
	children(b, func(id int64, ed []byte) {
		if id != idEdition || bestDefault {
			return
		}
		var def, hidden bool
		var cs []Chapter
		children(ed, func(id int64, d []byte) {
			switch id {
			case idEdDefault:
				def = uintOf(d) == 1
			case idEdHidden:
				hidden = uintOf(d) == 1
			case idAtom:
				if c, ok := mkvAtom(d); ok && len(cs) < maxChapters {
					cs = append(cs, c)
				}
			}
		})
		if hidden || len(cs) == 0 {
			return
		}
		if def || best == nil {
			best, bestDefault = cs, def
		}
	})
	return best
}

func mkvAtom(b []byte) (Chapter, bool) {
	var c Chapter
	var hidden bool
	enabled := true
	children(b, func(id int64, d []byte) {
		switch id {
		case idTimeStart:
			c.Start = float64(uintOf(d)) / 1e9
		case idTimeEnd:
			c.End = float64(uintOf(d)) / 1e9
		case idFlagHidden:
			hidden = uintOf(d) == 1
		case idFlagEnabled:
			enabled = uintOf(d) != 0
		case idDisplay:
			if c.Title == "" {
				children(d, func(id int64, s []byte) {
					if id == idString && c.Title == "" {
						c.Title = string(s)
					}
				})
			}
		}
	})
	return c, !hidden && enabled
}
