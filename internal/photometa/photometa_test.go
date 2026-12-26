package photometa

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// A small TIFF block as cameras write it: IFD0 with the camera, an EXIF IFD
// with the exposure, and a GPS IFD (Lisbon).
func exifBlock(order binary.ByteOrder) []byte {
	type tag struct {
		id    uint16
		typ   uint16
		count uint32
		value []byte // inline or out-of-line, decided below
	}
	u16 := func(v uint16) []byte { b := make([]byte, 2); order.PutUint16(b, v); return b }
	u32 := func(v uint32) []byte { b := make([]byte, 4); order.PutUint32(b, v); return b }
	rat := func(vs ...[2]uint32) []byte {
		var b []byte
		for _, v := range vs {
			b = append(b, u32(v[0])...)
			b = append(b, u32(v[1])...)
		}
		return b
	}
	str := func(s string) tag { return tag{typ: 2, count: uint32(len(s) + 1), value: append([]byte(s), 0)} }
	named := func(id uint16, t tag) tag { t.id = id; return t }

	var buf bytes.Buffer
	if order == binary.LittleEndian {
		buf.WriteString("II*\x00")
	} else {
		buf.WriteString("MM\x00*")
	}
	buf.Write(u32(8))
	// Writes an IFD at the current end, its long values after it; returns where it starts.
	write := func(tags []tag, patch map[uint16]*int) int {
		start := buf.Len()
		extra := start + 2 + len(tags)*12 + 4
		var tail []byte
		buf.Write(u16(uint16(len(tags))))
		for _, t := range tags {
			buf.Write(u16(t.id))
			buf.Write(u16(t.typ))
			buf.Write(u32(t.count))
			if p, ok := patch[t.id]; ok {
				*p = buf.Len() // the offset of a sub-IFD is filled in later
				buf.Write(u32(0))
				continue
			}
			if len(t.value) <= 4 {
				v := append([]byte(nil), t.value...)
				for len(v) < 4 {
					v = append(v, 0)
				}
				buf.Write(v)
			} else {
				buf.Write(u32(uint32(extra + len(tail))))
				tail = append(tail, t.value...)
			}
		}
		buf.Write(u32(0))
		buf.Write(tail)
		return start
	}
	var exifAt, gpsAt int
	write([]tag{
		named(0x010F, str("Canon")),
		named(0x0110, str("Canon EOS R6")),
		{id: 0x0112, typ: 3, count: 1, value: u16(6)},
		{id: 0x8769, typ: 4, count: 1},
		{id: 0x8825, typ: 4, count: 1},
	}, map[uint16]*int{0x8769: &exifAt, 0x8825: &gpsAt})
	exif := write([]tag{
		{id: 0x829A, typ: 5, count: 1, value: rat([2]uint32{1, 250})},
		{id: 0x829D, typ: 5, count: 1, value: rat([2]uint32{28, 10})},
		{id: 0x8827, typ: 3, count: 1, value: u16(400)},
		named(0x9003, str("2024:05:01 12:30:05")),
		named(0x9011, str("+01:00")),
		{id: 0x9209, typ: 3, count: 1, value: u16(16)},
		{id: 0x920A, typ: 5, count: 1, value: rat([2]uint32{50, 1})},
		{id: 0xA002, typ: 4, count: 1, value: u32(6000)},
		{id: 0xA003, typ: 4, count: 1, value: u32(4000)},
		named(0xA434, str("RF24-105mm F4 L IS USM")),
	}, nil)
	gps := write([]tag{
		{id: 1, typ: 2, count: 2, value: []byte("N\x00")},
		{id: 2, typ: 5, count: 3, value: rat([2]uint32{38, 1}, [2]uint32{42, 1}, [2]uint32{3600, 100})},
		{id: 3, typ: 2, count: 2, value: []byte("W\x00")},
		{id: 4, typ: 5, count: 3, value: rat([2]uint32{9, 1}, [2]uint32{8, 1}, [2]uint32{2400, 100})},
		{id: 6, typ: 5, count: 1, value: rat([2]uint32{120, 1})},
	}, nil)
	b := buf.Bytes()
	order.PutUint32(b[exifAt:], uint32(exif))
	order.PutUint32(b[gpsAt:], uint32(gps))
	return b
}

func check(t *testing.T, name string, data []byte, wantW, wantH int) {
	t.Helper()
	info, err := Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if info.Make != "Canon" || info.Model != "Canon EOS R6" || info.Lens != "RF24-105mm F4 L IS USM" {
		t.Errorf("%s: camera %q %q, lens %q", name, info.Make, info.Model, info.Lens)
	}
	if info.Taken != "2024-05-01T12:30:05" || info.Offset != "+01:00" {
		t.Errorf("%s: taken %q %q", name, info.Taken, info.Offset)
	}
	if info.Exposure != "1/250" || info.FNumber != 2.8 || info.ISO != 400 || info.FocalLength != 50 || info.Flash == nil || *info.Flash {
		t.Errorf("%s: exposure %q f/%v ISO %d %vmm flash %v", name, info.Exposure, info.FNumber, info.ISO, info.FocalLength, info.Flash)
	}
	if info.Orientation != 6 {
		t.Errorf("%s: orientation %d", name, info.Orientation)
	}
	if info.Latitude == nil || *info.Latitude != 38.71 || info.Longitude == nil || *info.Longitude != -9.14 || info.Altitude == nil || *info.Altitude != 120 {
		t.Errorf("%s: place %v %v %v", name, info.Latitude, info.Longitude, info.Altitude)
	}
	if info.Width != wantW || info.Height != wantH {
		t.Errorf("%s: size %dx%d, want %dx%d", name, info.Width, info.Height, wantW, wantH)
	}
}

func TestContainers(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		block := exifBlock(order)

		// JPEG: APP1 with the block, then a frame header saying 3000x2000.
		var j bytes.Buffer
		j.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
		binary.Write(&j, binary.BigEndian, uint16(len(block)+8))
		j.WriteString("Exif\x00\x00")
		j.Write(block)
		j.Write([]byte{0xFF, 0xC0, 0, 11, 8})
		binary.Write(&j, binary.BigEndian, uint16(2000))
		binary.Write(&j, binary.BigEndian, uint16(3000))
		j.Write([]byte{1, 1, 0x11, 0, 0xFF, 0xDA, 0, 2, 0xFF, 0xD9})
		check(t, "jpeg", j.Bytes(), 3000, 2000)

		// A TIFF file (as RAW formats are) is the block itself.
		check(t, "tiff", block, 6000, 4000)

		// PNG with an eXIf chunk.
		var p bytes.Buffer
		p.WriteString("\x89PNG\r\n\x1a\n")
		chunk := func(typ string, data []byte) {
			binary.Write(&p, binary.BigEndian, uint32(len(data)))
			p.WriteString(typ)
			p.Write(data)
			p.Write([]byte{0, 0, 0, 0}) // CRC, not checked
		}
		ihdr := make([]byte, 13)
		binary.BigEndian.PutUint32(ihdr, 640)
		binary.BigEndian.PutUint32(ihdr[4:], 480)
		chunk("IHDR", ihdr)
		chunk("eXIf", block)
		chunk("IEND", nil)
		check(t, "png", p.Bytes(), 640, 480)

		// WebP with an EXIF chunk.
		var w bytes.Buffer
		w.WriteString("RIFF\x00\x00\x00\x00WEBPEXIF")
		binary.Write(&w, binary.LittleEndian, uint32(len(block)))
		w.Write(block)
		if len(block)%2 == 1 {
			w.WriteByte(0)
		}
		check(t, "webp", w.Bytes(), 6000, 4000)

		check(t, "heic", heic(block), 4032, 3024)
	}
}

// A HEIC skeleton: ftyp, then meta with the Exif item, its location and the image size.
func heic(block []byte) []byte {
	be := binary.BigEndian
	mk := func(typ string, parts ...[]byte) []byte {
		body := bytes.Join(parts, nil)
		out := make([]byte, 8, 8+len(body))
		be.PutUint32(out, uint32(8+len(body)))
		copy(out[4:], typ)
		return append(out, body...)
	}
	u16 := func(v uint16) []byte { b := make([]byte, 2); be.PutUint16(b, v); return b }
	u32 := func(v uint32) []byte { b := make([]byte, 4); be.PutUint32(b, v); return b }
	full := func(version byte) []byte { return []byte{version, 0, 0, 0} }

	ftyp := mk("ftyp", []byte("heic"), u32(0), []byte("mif1heic"))
	infe := mk("infe", full(2), u16(2), u16(0), []byte("Exif"), []byte{0})
	iinf := mk("iinf", full(0), u16(1), infe)
	ispe := mk("ispe", full(0), u32(4032), u32(3024))
	iprp := mk("iprp", mk("ipco", ispe))
	item := append(u32(0), block...) // offset of the TIFF header within the item
	// iloc v0: offset and length 4 bytes, no base offset; one item, one extent.
	ilocFor := func(off uint32) []byte {
		return mk("iloc", full(0), []byte{0x44, 0x00}, u16(1), u16(2), u16(0), u16(1), u32(off), u32(uint32(len(item))))
	}
	metaFor := func(off uint32) []byte { return mk("meta", full(0), iinf, ilocFor(off), iprp) }
	off := uint32(len(ftyp) + len(metaFor(0)) + 8) // after ftyp, meta and the mdat header
	return bytes.Join([][]byte{ftyp, metaFor(off), mk("mdat", item)}, nil)
}

func TestHostileFiles(t *testing.T) {
	block := exifBlock(binary.LittleEndian)
	// Every truncation of a valid file reads without panicking.
	for i := 0; i < len(block); i++ {
		Read(bytes.NewReader(block[:i]), int64(i))
	}
	// An IFD that points at itself is read once.
	loop := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x69\x87\x04\x00\x01\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00\x00")
	Read(bytes.NewReader(loop), int64(len(loop)))
	if _, err := Read(bytes.NewReader([]byte("hello")), 5); err != ErrNone {
		t.Errorf("text: %v", err)
	}
}

func TestExposure(t *testing.T) {
	for v, want := range map[float64]string{1.0 / 250: "1/250", 1.0 / 3: "1/3", 0.5: "1/2", 0.8: "0.8", 2: "2", 2.5: "2.5", 30: "30"} {
		if got := exposure(v); got != want {
			t.Errorf("exposure(%v) = %q, want %q", v, got, want)
		}
	}
}
