package books

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
	"testing"
	"time"
)

// Files made to use up the disk, the memory or the processor.

// exthBomb is a Kindle book with this many details in its header.
func exthBomb(n int) []byte {
	rec := make([]byte, 16+232)
	copy(rec[16:], "MOBI")
	binary.BigEndian.PutUint32(rec[20:], 232)
	binary.BigEndian.PutUint32(rec[128:], 0x40)
	e := make([]byte, 12+8*n)
	copy(e, "EXTH")
	binary.BigEndian.PutUint32(e[8:], uint32(n))
	for i := range n {
		binary.BigEndian.PutUint32(e[12+8*i:], uint32(i+1000))
		binary.BigEndian.PutUint32(e[16+8*i:], 8)
	}
	rec = append(rec, e...)
	h := make([]byte, 78+8)
	copy(h[60:], "BOOKMOBI")
	binary.BigEndian.PutUint16(h[76:], 1)
	binary.BigEndian.PutUint32(h[78:], uint32(len(h)))
	return append(h, rec...)
}

// overlapping is an EPUB in which n names stand for the same bytes.
func overlapping(n, size int, opf string) []byte {
	var out bytes.Buffer
	le := binary.LittleEndian
	type ent struct {
		name           string
		off, size, crc uint32
	}
	var es []ent
	add := func(name string, data []byte) {
		es = append(es, ent{name, uint32(out.Len()), uint32(len(data)), crc32.ChecksumIEEE(data)})
		h := make([]byte, 30)
		copy(h, "PK\x03\x04")
		le.PutUint16(h[4:], 20)
		le.PutUint32(h[14:], crc32.ChecksumIEEE(data))
		le.PutUint32(h[18:], uint32(len(data)))
		le.PutUint32(h[22:], uint32(len(data)))
		le.PutUint16(h[26:], uint16(len(name)))
		out.Write(h)
		out.WriteString(name)
		out.Write(data)
	}
	add("META-INF/container.xml", []byte(`<container><rootfiles><rootfile full-path="b.opf"/></rootfiles></container>`))
	add("b.opf", []byte(opf))
	add("x00000", make([]byte, size))
	last := es[len(es)-1]
	for i := 1; i < n; i++ {
		e := last
		e.name = fmt.Sprintf("x%05d", i)
		es = append(es, e)
	}
	dir := out.Len()
	for _, e := range es {
		h := make([]byte, 46)
		copy(h, "PK\x01\x02")
		le.PutUint16(h[4:], 20)
		le.PutUint16(h[6:], 20)
		le.PutUint32(h[16:], e.crc)
		le.PutUint32(h[20:], e.size)
		le.PutUint32(h[24:], e.size)
		le.PutUint16(h[28:], uint16(len(e.name)))
		le.PutUint32(h[42:], e.off)
		out.Write(h)
		out.WriteString(e.name)
	}
	h := make([]byte, 22)
	copy(h, "PK\x05\x06")
	le.PutUint16(h[8:], uint16(len(es)))
	le.PutUint16(h[10:], uint16(len(es)))
	le.PutUint32(h[12:], uint32(out.Len()-dir))
	le.PutUint32(h[16:], uint32(dir))
	out.Write(h)
	return out.Bytes()
}

const smallOPF = `<package><metadata><title>T</title></metadata></package>`

func TestRewriteOverlapping(t *testing.T) {
	b := overlapping(2000, 1<<20, smallOPF)
	if err := rewriteEPUB(context.Background(), io.Discard, bytes.NewReader(b), int64(len(b)), Meta{Title: "Mine"}, nil); err == nil {
		t.Fatal("2 GB came out of 1 MB")
	}
	b = overlapping(1, 1<<10, smallOPF)
	if err := rewriteEPUB(context.Background(), io.Discard, bytes.NewReader(b), int64(len(b)), Meta{Title: "Mine"}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestManyDetails(t *testing.T) {
	m := Meta{Title: "Mine", Authors: []Author{{Name: "Z"}}}
	opf := func(creators, metas int) []byte {
		return []byte(`<package><metadata><title>T</title>` + strings.Repeat(`<creator id="a">X</creator>`, creators) + strings.Repeat(`<meta/>`, metas) + `</metadata></package>`)
	}
	if _, err := editOPF(opf(8000, 80000), m, false); err == nil {
		t.Fatal("88,000 details were gone through")
	}
	// As many as may be, and a title of many pieces.
	at := time.Now()
	if _, err := editOPF(opf(4000, 5000), m, false); err != nil {
		t.Fatal(err)
	}
	if _, err := editOPF([]byte(`<package><metadata><title>`+strings.Repeat(`<a/>`, 900_000)+`</title></metadata></package>`), m, false); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(at); d > 15*time.Second {
		t.Fatal("it took", d)
	}
}

func TestMobiManyDetails(t *testing.T) {
	b := exthBomb(1_000_000) // 8 MB
	if _, err := openMobi(bytes.NewReader(b), int64(len(b))); err == nil {
		t.Fatal("a header of 8 MB was read")
	}
	b = exthBomb(400_000)
	m, err := openMobi(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(m.exth) > maxDetails {
		t.Fatal(err, len(m.exth))
	}
}

func TestCoverSource(t *testing.T) {
	for id, want := range map[string]string{"ol:1": "openlibrary", "gb:x": "google", "at:https://is1-ssl.mzstatic.com/a.jpg": "apple", "at:https://i.gr-assets.com/a.jpg": "goodreads",
		"at:https://m.media-amazon.com/images/a.jpg": "audible"} {
		if got := coverSource(id); got != want {
			t.Errorf("%s: %s", id, got)
		}
	}
}
