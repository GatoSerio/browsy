// Package photometa reads what a camera writes into a photo (EXIF): when it
// was taken, the camera and lens, the exposure and where it was taken. It
// reads JPEG, TIFF and the camera RAW formats built on TIFF (DNG, CR2, NEF,
// ARW, ORF, RW2…), HEIC/HEIF/AVIF, Canon CR3, PNG and WebP, with nothing but
// the standard library, and reads only the few kilobytes it needs.
//
// Files are read defensively: every offset is checked, loops are bounded,
// and a broken or hostile file gives an error or less information, never a
// panic or a long read.
package photometa

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

// Info is what a photo says about itself. Empty fields are left out.
type Info struct {
	Taken        string   `json:"taken,omitempty"`       // "2024-05-01T12:30:05", local time where it was taken
	Offset       string   `json:"offset,omitempty"`      // "+01:00", when the camera wrote one
	Make         string   `json:"make,omitempty"`        // "Apple"
	Model        string   `json:"model,omitempty"`       // "iPhone 15 Pro"
	Lens         string   `json:"lens,omitempty"`        // "iPhone 15 Pro back triple camera 6.765mm f/1.78"
	FocalLength  float64  `json:"focalLength,omitempty"` // mm
	Focal35      int      `json:"focal35,omitempty"`     // mm, as on a full-frame camera
	FNumber      float64  `json:"fNumber,omitempty"`
	Exposure     string   `json:"exposure,omitempty"` // "1/250", "2.5" (seconds)
	ISO          int      `json:"iso,omitempty"`
	Bias         float64  `json:"bias,omitempty"` // exposure compensation, EV
	Flash        *bool    `json:"flash,omitempty"`
	Width        int      `json:"width,omitempty"`
	Height       int      `json:"height,omitempty"`
	Orientation  int      `json:"orientation,omitempty"`
	Software     string   `json:"software,omitempty"`
	Artist       string   `json:"artist,omitempty"`
	Copyright    string   `json:"copyright,omitempty"`
	Description  string   `json:"description,omitempty"`
	Latitude     *float64 `json:"latitude,omitempty"`
	Longitude    *float64 `json:"longitude,omitempty"`
	Altitude     *float64 `json:"altitude,omitempty"` // metres above sea level
	ImgDirection *float64 `json:"direction,omitempty"`
}

var ErrNone = errors.New("no photo information in this file")

// Read reads a photo's information from r, a file of the given size.
func Read(r io.ReaderAt, size int64) (*Info, error) {
	head := make([]byte, 16)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	info := &Info{}
	var err error
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8}):
		err = readJPEG(r, size, info)
	case isTIFF(head):
		err = readTIFF(io.NewSectionReader(r, 0, size), info, true)
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		err = readISOBMFF(r, size, info)
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		err = readPNG(r, size, info)
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		err = readWebP(r, size, info)
	default:
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	if *info == (Info{}) {
		return nil, ErrNone
	}
	return info, nil
}

func isTIFF(h []byte) bool {
	if len(h) < 4 {
		return false
	}
	switch string(h[:4]) {
	case "II*\x00", "MM\x00*", "IIRO", "IIRS", "MMOR", "IIU\x00": // TIFF, Olympus ORF, Panasonic RW2
		return true
	}
	return false
}

// ---- Containers ----

const maxScan = 4 << 20 // the metadata is near the start; never look further

func readJPEG(r io.ReaderAt, size int64, info *Info) error {
	pos := int64(2)
	found := false
	for i := 0; i < 200 && pos+4 <= size && pos < maxScan; i++ {
		var m [4]byte
		if _, err := r.ReadAt(m[:], pos); err != nil {
			break
		}
		if m[0] != 0xFF {
			break
		}
		marker := m[1]
		if marker == 0xD8 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 || marker == 0xFF {
			pos += 2
			continue
		}
		if marker == 0xD9 || marker == 0xDA { // end, or start of the image data
			break
		}
		length := int64(binary.BigEndian.Uint16(m[2:]))
		if length < 2 {
			break
		}
		body := pos + 4
		switch {
		case marker == 0xE1 && !found && length > 8:
			var id [6]byte
			if _, err := r.ReadAt(id[:], body); err == nil && string(id[:]) == "Exif\x00\x00" {
				if readTIFF(io.NewSectionReader(r, body+6, length-8), info, false) == nil {
					found = true
				}
			}
		case marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC:
			// Start of frame: the real size of the image.
			var f [5]byte
			if _, err := r.ReadAt(f[:], body); err == nil {
				info.Height = int(binary.BigEndian.Uint16(f[1:3]))
				info.Width = int(binary.BigEndian.Uint16(f[3:5]))
			}
		}
		pos = body + length - 2
	}
	return nil
}

func readPNG(r io.ReaderAt, size int64, info *Info) error {
	pos := int64(8)
	for i := 0; i < 1000 && pos+8 <= size && pos < maxScan*4; i++ {
		var h [8]byte
		if _, err := r.ReadAt(h[:], pos); err != nil {
			break
		}
		n := int64(binary.BigEndian.Uint32(h[:4]))
		typ := string(h[4:])
		switch typ {
		case "IHDR":
			var d [8]byte
			if _, err := r.ReadAt(d[:], pos+8); err == nil {
				info.Width = int(binary.BigEndian.Uint32(d[:4]))
				info.Height = int(binary.BigEndian.Uint32(d[4:]))
			}
		case "eXIf":
			return readTIFF(io.NewSectionReader(r, pos+8, n), info, false)
		case "IDAT", "IEND":
			return nil
		}
		pos += 12 + n
	}
	return nil
}

func readWebP(r io.ReaderAt, size int64, info *Info) error {
	pos := int64(12)
	for i := 0; i < 100 && pos+8 <= size && pos < maxScan*4; i++ {
		var h [8]byte
		if _, err := r.ReadAt(h[:], pos); err != nil {
			break
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		switch string(h[:4]) {
		case "VP8X":
			var d [10]byte
			if _, err := r.ReadAt(d[:], pos+8); err == nil {
				info.Width = 1 + int(uint32(d[4])|uint32(d[5])<<8|uint32(d[6])<<16)
				info.Height = 1 + int(uint32(d[7])|uint32(d[8])<<8|uint32(d[9])<<16)
			}
		case "EXIF":
			sec := io.NewSectionReader(r, pos+8, n)
			// Some writers keep the JPEG-style "Exif\0\0" prefix.
			var id [6]byte
			if _, err := sec.ReadAt(id[:], 0); err == nil && string(id[:]) == "Exif\x00\x00" {
				sec = io.NewSectionReader(r, pos+14, n-6)
			}
			return readTIFF(sec, info, false)
		}
		pos += 8 + n + n%2
	}
	return nil
}

// box is one ISO base media box: its type and where its contents are.
type box struct {
	typ        string
	start, end int64 // the contents, after the header
}

func boxes(r io.ReaderAt, start, end int64) []box {
	var out []box
	for pos := start; pos+8 <= end && len(out) < 1000; {
		var h [16]byte
		if _, err := r.ReadAt(h[:8], pos); err != nil {
			break
		}
		size := int64(binary.BigEndian.Uint32(h[:4]))
		hdr := int64(8)
		if size == 1 {
			if _, err := r.ReadAt(h[8:16], pos+8); err != nil {
				break
			}
			size = int64(binary.BigEndian.Uint64(h[8:16]))
			hdr = 16
		} else if size == 0 {
			size = end - pos
		}
		if size < hdr || pos+size > end {
			break
		}
		out = append(out, box{typ: string(h[4:8]), start: pos + hdr, end: pos + size})
		pos += size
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

// HEIC, HEIF and AVIF keep EXIF as an item of the meta box; Canon CR3 keeps
// its TIFF blocks in a uuid box inside moov.
func readISOBMFF(r io.ReaderAt, size int64, info *Info) error {
	top := boxes(r, 0, size)
	if moov, ok := find(top, "moov"); ok {
		for _, b := range boxes(r, moov.start, moov.end) {
			if b.typ != "uuid" || b.end-b.start < 16 {
				continue
			}
			var id [16]byte
			if _, err := r.ReadAt(id[:], b.start); err != nil || fmt.Sprintf("%x", id) != "85c0b687820f11e08111f4ce462b6a48" {
				continue
			}
			for _, c := range boxes(r, b.start+16, b.end) {
				if c.typ == "CMT1" || c.typ == "CMT2" || c.typ == "CMT4" {
					_ = readTIFF(io.NewSectionReader(r, c.start, c.end-c.start), info, c.typ == "CMT1")
				}
			}
			return nil
		}
	}
	meta, ok := find(top, "meta")
	if !ok {
		return nil
	}
	inner := boxes(r, meta.start+4, meta.end) // meta is a full box: 4 bytes of version and flags
	exifID, found := exifItem(r, inner)
	if !found {
		return nil
	}
	off, length, ok := itemLocation(r, inner, exifID)
	if !ok || length < 8 || off+length > size {
		return nil
	}
	// The item starts with the offset of the TIFF header within it.
	var skip [4]byte
	if _, err := r.ReadAt(skip[:], off); err != nil {
		return nil
	}
	s := int64(binary.BigEndian.Uint32(skip[:]))
	if 4+s >= length {
		return nil
	}
	if err := readTIFF(io.NewSectionReader(r, off+4+s, length-4-s), info, false); err != nil {
		return err
	}
	// The image's own size (ispe) wins over EXIF's, which editors don't always update.
	if iprp, ok := find(inner, "iprp"); ok {
		best := 0
		if ipco, ok := find(boxes(r, iprp.start, iprp.end), "ipco"); ok {
			// The largest image extent is the photo; smaller ones are tiles and thumbnails.
			for _, b := range boxes(r, ipco.start, ipco.end) {
				var d [12]byte
				if b.typ == "ispe" && b.end-b.start >= 12 {
					if _, err := r.ReadAt(d[:], b.start); err == nil {
						w, h := int(binary.BigEndian.Uint32(d[4:8])), int(binary.BigEndian.Uint32(d[8:12]))
						if w*h > best {
							best = w * h
							info.Width, info.Height = w, h
						}
					}
				}
			}
		}
	}
	return nil
}

func exifItem(r io.ReaderAt, meta []box) (uint32, bool) {
	iinf, ok := find(meta, "iinf")
	if !ok {
		return 0, false
	}
	var v [1]byte
	if _, err := r.ReadAt(v[:], iinf.start); err != nil {
		return 0, false
	}
	first := iinf.start + 6 // version, flags, 16-bit count
	if v[0] != 0 {
		first = iinf.start + 8 // 32-bit count
	}
	for _, e := range boxes(r, first, iinf.end) {
		if e.typ != "infe" {
			continue
		}
		var d [12]byte
		if _, err := r.ReadAt(d[:], e.start); err != nil {
			continue
		}
		switch d[0] { // version
		case 2:
			if string(d[8:12]) == "Exif" {
				return uint32(binary.BigEndian.Uint16(d[4:6])), true
			}
		case 3:
			var t [4]byte
			if _, err := r.ReadAt(t[:], e.start+10); err == nil && string(t[:]) == "Exif" {
				return binary.BigEndian.Uint32(d[4:8]), true
			}
		}
	}
	return 0, false
}

func itemLocation(r io.ReaderAt, meta []box, id uint32) (int64, int64, bool) {
	iloc, ok := find(meta, "iloc")
	if !ok || iloc.end-iloc.start > 1<<20 {
		return 0, 0, false
	}
	buf := make([]byte, iloc.end-iloc.start)
	if _, err := r.ReadAt(buf, iloc.start); err != nil {
		return 0, 0, false
	}
	p := 0
	need := func(n int) bool { return p+n <= len(buf) }
	num := func(n int) uint64 {
		var v uint64
		for i := 0; i < n; i++ {
			v = v<<8 | uint64(buf[p+i])
		}
		p += n
		return v
	}
	if !need(6) {
		return 0, 0, false
	}
	version := buf[0]
	p = 4
	offSize, lenSize := int(buf[p]>>4), int(buf[p]&15)
	baseSize, idxSize := int(buf[p+1]>>4), int(buf[p+1]&15)
	p += 2
	if version < 1 {
		idxSize = 0
	}
	var count uint64
	if version < 2 {
		if !need(2) {
			return 0, 0, false
		}
		count = num(2)
	} else {
		if !need(4) {
			return 0, 0, false
		}
		count = num(4)
	}
	for i := uint64(0); i < count && i < 10000; i++ {
		idBytes := 2
		if version == 2 {
			idBytes = 4
		}
		if !need(idBytes) {
			return 0, 0, false
		}
		itemID := uint32(num(idBytes))
		method := 0
		if version == 1 || version == 2 {
			if !need(2) {
				return 0, 0, false
			}
			method = int(num(2) & 15)
		}
		if !need(2 + baseSize + 2) {
			return 0, 0, false
		}
		p += 2 // data reference index
		base := num(baseSize)
		extents := int(num(2))
		var off, length uint64
		for e := 0; e < extents; e++ {
			if !need(idxSize + offSize + lenSize) {
				return 0, 0, false
			}
			p += idxSize
			o, l := num(offSize), num(lenSize)
			if e == 0 {
				off, length = o, l
			}
		}
		if itemID == id {
			if method != 0 || off > math.MaxInt64/2 || length > 64<<20 {
				return 0, 0, false
			}
			return int64(base + off), int64(length), true
		}
	}
	return 0, 0, false
}

// ---- TIFF and EXIF ----

type tiff struct {
	r     io.ReaderAt
	size  int64
	order binary.ByteOrder
	seen  map[int64]bool
}

func readTIFF(r *io.SectionReader, info *Info, main bool) error {
	var h [8]byte
	if _, err := r.ReadAt(h[:], 0); err != nil {
		return ErrNone
	}
	t := &tiff{r: r, size: r.Size(), seen: map[int64]bool{}}
	switch string(h[:2]) {
	case "II":
		t.order = binary.LittleEndian
	case "MM":
		t.order = binary.BigEndian
	default:
		return ErrNone
	}
	ifd0 := int64(t.order.Uint32(h[4:]))
	tags := t.ifd(ifd0)
	if tags == nil {
		return ErrNone
	}
	t.apply(tags, info, main)
	if off, ok := tags[0x8769]; ok {
		t.apply(t.ifd(int64(t.long(off))), info, false)
	}
	if off, ok := tags[0x8825]; ok {
		t.gps(t.ifd(int64(t.long(off))), info)
	}
	return nil
}

// entry is a raw IFD entry: its type, count, and its value or where it is.
type entry struct {
	typ   uint16
	count uint32
	data  []byte // the value bytes (at most 64 KB)
}

func (t *tiff) ifd(off int64) map[uint16]entry {
	if off < 8 || off+2 > t.size || t.seen[off] || len(t.seen) > 16 {
		return nil
	}
	t.seen[off] = true
	var nb [2]byte
	if _, err := t.r.ReadAt(nb[:], off); err != nil {
		return nil
	}
	n := int(t.order.Uint16(nb[:]))
	if n == 0 || n > 1000 || off+2+int64(n)*12 > t.size {
		return nil
	}
	raw := make([]byte, n*12)
	if _, err := t.r.ReadAt(raw, off+2); err != nil {
		return nil
	}
	out := make(map[uint16]entry, n)
	sizes := map[uint16]int{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8, 11: 4, 12: 8}
	for i := 0; i < n; i++ {
		e := raw[i*12 : i*12+12]
		tag := t.order.Uint16(e)
		typ := t.order.Uint16(e[2:])
		count := t.order.Uint32(e[4:])
		unit, ok := sizes[typ]
		if !ok || count == 0 {
			continue
		}
		total := int64(unit) * int64(count)
		if total > 64<<10 {
			continue
		}
		var data []byte
		if total <= 4 {
			data = append([]byte(nil), e[8:8+total]...)
		} else {
			at := int64(t.order.Uint32(e[8:]))
			if at < 0 || at+total > t.size {
				continue
			}
			data = make([]byte, total)
			if _, err := t.r.ReadAt(data, at); err != nil {
				continue
			}
		}
		out[tag] = entry{typ: typ, count: count, data: data}
	}
	return out
}

func (t *tiff) long(e entry) uint32 {
	switch {
	case e.typ == 3 && len(e.data) >= 2:
		return uint32(t.order.Uint16(e.data))
	case len(e.data) >= 4:
		return t.order.Uint32(e.data)
	}
	return 0
}

func (t *tiff) str(e entry) string {
	if e.typ != 2 && e.typ != 7 {
		return ""
	}
	s := string(bytes.TrimRight(e.data, "\x00 "))
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// rationals returns the value(s) of a RATIONAL or SRATIONAL entry.
func (t *tiff) rationals(e entry) []float64 {
	if e.typ != 5 && e.typ != 10 {
		if e.typ == 3 || e.typ == 4 {
			return []float64{float64(t.long(e))}
		}
		return nil
	}
	var out []float64
	for i := 0; i+8 <= len(e.data) && len(out) < 8; i += 8 {
		var num, den float64
		if e.typ == 10 {
			num, den = float64(int32(t.order.Uint32(e.data[i:]))), float64(int32(t.order.Uint32(e.data[i+4:])))
		} else {
			num, den = float64(t.order.Uint32(e.data[i:])), float64(t.order.Uint32(e.data[i+4:]))
		}
		if den == 0 {
			out = append(out, 0)
			continue
		}
		out = append(out, num/den)
	}
	return out
}

func (t *tiff) apply(tags map[uint16]entry, info *Info, main bool) {
	set := func(dst *string, tag uint16) {
		if e, ok := tags[tag]; ok && *dst == "" {
			*dst = t.str(e)
		}
	}
	set(&info.Make, 0x010F)
	set(&info.Model, 0x0110)
	set(&info.Software, 0x0131)
	set(&info.Artist, 0x013B)
	set(&info.Copyright, 0x8298)
	set(&info.Description, 0x010E)
	set(&info.Lens, 0xA434)
	if e, ok := tags[0x0112]; ok && info.Orientation == 0 {
		if o := int(t.long(e)); o >= 1 && o <= 8 {
			info.Orientation = o
		}
	}
	// IFD0's size is the photo's in a TIFF or RAW only; in a JPEG it is often a thumbnail's.
	if main && info.Width == 0 {
		if w, ok := tags[0x0100]; ok {
			if h, ok := tags[0x0101]; ok {
				info.Width, info.Height = int(t.long(w)), int(t.long(h))
			}
		}
	}
	if info.Width == 0 {
		if w, ok := tags[0xA002]; ok {
			if h, ok := tags[0xA003]; ok {
				info.Width, info.Height = int(t.long(w)), int(t.long(h))
			}
		}
	}
	for _, tag := range []uint16{0x9003, 0x9004, 0x0132} { // taken, digitised, changed
		if e, ok := tags[tag]; ok && info.Taken == "" {
			info.Taken = exifTime(t.str(e))
		}
	}
	if e, ok := tags[0x9011]; ok && info.Offset == "" {
		if s := t.str(e); len(s) == 6 && (s[0] == '+' || s[0] == '-') && s[3] == ':' {
			info.Offset = s
		}
	}
	if e, ok := tags[0x829A]; ok && info.Exposure == "" {
		if v := t.rationals(e); len(v) > 0 && v[0] > 0 {
			info.Exposure = exposure(v[0])
		}
	}
	if e, ok := tags[0x829D]; ok && info.FNumber == 0 {
		if v := t.rationals(e); len(v) > 0 && v[0] > 0 && v[0] < 200 {
			info.FNumber = math.Round(v[0]*10) / 10
		}
	}
	for _, tag := range []uint16{0x8827, 0x8833} { // ISO, then the newer recommended exposure index
		if e, ok := tags[tag]; ok && info.ISO == 0 {
			info.ISO = int(t.long(e))
		}
	}
	if e, ok := tags[0x9204]; ok && info.Bias == 0 {
		if v := t.rationals(e); len(v) > 0 && math.Abs(v[0]) < 20 {
			info.Bias = math.Round(v[0]*100) / 100
		}
	}
	if e, ok := tags[0x9209]; ok && info.Flash == nil {
		fired := t.long(e)&1 == 1
		info.Flash = &fired
	}
	if e, ok := tags[0x920A]; ok && info.FocalLength == 0 {
		if v := t.rationals(e); len(v) > 0 && v[0] > 0 && v[0] < 10000 {
			info.FocalLength = math.Round(v[0]*10) / 10
		}
	}
	if e, ok := tags[0xA405]; ok && info.Focal35 == 0 {
		info.Focal35 = int(t.long(e))
	}
	if info.Lens == "" {
		set(&info.Lens, 0xFDEA) // DNG lens model
	}
	if e, ok := tags[0xA433]; ok && info.Lens != "" {
		// The lens maker, when the model doesn't already say it.
		if mk := t.str(e); mk != "" && !strings.HasPrefix(strings.ToLower(info.Lens), strings.ToLower(mk)) && !strings.EqualFold(mk, info.Make) {
			info.Lens = mk + " " + info.Lens
		}
	}
}

func (t *tiff) gps(tags map[uint16]entry, info *Info) {
	coord := func(ref, val uint16, neg string) *float64 {
		e, ok := tags[val]
		if !ok {
			return nil
		}
		v := t.rationals(e)
		if len(v) == 0 {
			return nil
		}
		d := v[0]
		if len(v) >= 3 {
			d = v[0] + v[1]/60 + v[2]/3600
		}
		if r, ok := tags[ref]; ok && strings.EqualFold(t.str(r), neg) {
			d = -d
		}
		d = math.Round(d*1e6) / 1e6
		return &d
	}
	lat := coord(1, 2, "S")
	lon := coord(3, 4, "W")
	// 0,0 is a camera that had no fix, not a photo taken off the coast of Africa.
	if lat != nil && lon != nil && math.Abs(*lat) <= 90 && math.Abs(*lon) <= 180 && (*lat != 0 || *lon != 0) {
		info.Latitude, info.Longitude = lat, lon
		if e, ok := tags[6]; ok {
			if v := t.rationals(e); len(v) > 0 {
				a := math.Round(v[0])
				if r, ok := tags[5]; ok && len(r.data) > 0 && r.data[0] == 1 {
					a = -a
				}
				info.Altitude = &a
			}
		}
		if e, ok := tags[17]; ok {
			if v := t.rationals(e); len(v) > 0 && v[0] >= 0 && v[0] <= 360 {
				d := math.Round(v[0])
				info.ImgDirection = &d
			}
		}
	}
}

// exifTime turns "2024:05:01 12:30:05" into "2024-05-01T12:30:05".
func exifTime(s string) string {
	if len(s) < 19 || s[4] != ':' || s[7] != ':' || s[13] != ':' || s[16] != ':' || strings.HasPrefix(s, "0000") {
		return ""
	}
	for _, i := range []int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18} {
		if s[i] < '0' || s[i] > '9' {
			return ""
		}
	}
	return s[:4] + "-" + s[5:7] + "-" + s[8:10] + "T" + s[11:19]
}

// exposure writes a shutter speed as cameras show it: 1/250, 1/2, 0.8, 2.
func exposure(v float64) string {
	if v > 0.5 {
		return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".")
	}
	return fmt.Sprintf("1/%d", int(math.Round(1/v)))
}
