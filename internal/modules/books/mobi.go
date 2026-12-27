package books

import (
	"bytes"
	"cmp"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/encoding/charmap"
)

// Kindle's own formats. A file is a list of records: a header, the text in
// compressed pieces, indexes, and the pictures. There are two kinds: the old
// one (MOBI) is one long page in Mobipocket's own HTML; the new one (KF8:
// AZW3) is an EPUB taken apart, and put together again here. A .mobi can have
// both, the new one after the old.

const (
	maxRecord = 64 << 20
	// Of the record with the header: real ones have a few KB, and some tens
	// of details.
	maxHeader  = 4 << 20
	maxDetails = 10000
	maxPages   = 128 << 20
	none       = 1<<32 - 1
)

var errMobi = errors.New("damaged, or not a Kindle book")

func isKindle(format string) bool { return format == "mobi" || format == "azw3" }

type mobi struct {
	r        io.ReaderAt
	offs     []int64
	start    int // record the book's own numbers count from
	pictures int // record of the first picture
	head     []byte
	kf8      bool
	exth     map[uint32][][]byte
}

// be16 and be32 read a number, 0 if it isn't there.
func be16(b []byte, at int) int {
	if at < 0 || at+2 > len(b) {
		return 0
	}
	return int(binary.BigEndian.Uint16(b[at:]))
}

func be32(b []byte, at int) int {
	if at < 0 || at+4 > len(b) {
		return 0
	}
	return int(binary.BigEndian.Uint32(b[at:]))
}

func openMobi(r io.ReaderAt, size int64) (*mobi, error) {
	head := make([]byte, 78)
	if _, err := r.ReadAt(head, 0); err != nil || string(head[60:68]) != "BOOKMOBI" {
		return nil, errMobi
	}
	n := be16(head, 76)
	list := make([]byte, 8*n)
	if _, err := r.ReadAt(list, 78); err != nil || n == 0 {
		return nil, errMobi
	}
	m := &mobi{r: r}
	for i := range n {
		at := int64(be32(list, 8*i))
		if at > size || i > 0 && at < m.offs[i-1] {
			return nil, errMobi
		}
		m.offs = append(m.offs, at)
	}
	m.offs = append(m.offs, size)
	if err := m.use(0); err != nil {
		return nil, err
	}
	m.pictures = be32(m.head, 108)
	if !m.kf8 {
		if x := m.exth[121]; len(x) > 0 && len(x[0]) == 4 && be32(x[0], 0) != none {
			old := *m
			if m.use(be32(x[0], 0)) != nil || !m.kf8 {
				*m = old
			}
		}
	}
	return m, nil
}

// use reads the header in a record.
func (m *mobi) use(start int) error {
	if start >= 0 && start+1 < len(m.offs) && m.offs[start+1]-m.offs[start] > maxHeader {
		return errMobi
	}
	b, err := m.absolute(start)
	if err != nil {
		return err
	}
	if len(b) < 132 || string(b[16:20]) != "MOBI" {
		return errMobi
	}
	end := 16 + be32(b, 20)
	if end > len(b) || end < 132 {
		return errMobi
	}
	m.start, m.head, m.kf8, m.exth = start, b[:end], be32(b, 36) >= 8, map[uint32][][]byte{}
	if x := b[end:]; be32(b, 128)&0x40 != 0 && len(x) >= 12 && string(x[:4]) == "EXTH" {
		at := 12
		for range min(be32(x, 8), maxDetails) {
			n := be32(x, at+4)
			if n < 8 || at+n > len(x) {
				break
			}
			kind := uint32(be32(x, at))
			m.exth[kind] = append(m.exth[kind], x[at+8:at+n])
			at += n
		}
	}
	if len(m.exth[503]) == 0 { // the title is after the rest
		if at, n := be32(b, 84), be32(b, 88); n > 0 && n < 2000 && at+n <= len(b) {
			m.exth[503] = [][]byte{b[at : at+n]}
		}
	}
	return nil
}

func (m *mobi) absolute(i int) ([]byte, error) {
	if i < 0 || i+1 >= len(m.offs) || m.offs[i+1]-m.offs[i] > maxRecord {
		return nil, errMobi
	}
	b := make([]byte, m.offs[i+1]-m.offs[i])
	if _, err := m.r.ReadAt(b, m.offs[i]); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b, nil
}

func (m *mobi) record(i int) ([]byte, error) { return m.absolute(m.start + i) }

// index is a record's number in the header, or -1.
func (m *mobi) index(at int) int {
	if n := be32(m.head, at); at+4 <= len(m.head) && n != none {
		return n
	}
	return -1
}

func (m *mobi) locked() bool { return be16(m.head, 12) != 0 }

// decode is text of the book as UTF-8.
func (m *mobi) decode(b []byte) string {
	if be32(m.head, 28) != 65001 {
		if s, err := charmap.Windows1252.NewDecoder().Bytes(b); err == nil {
			b = s
		}
	}
	return strings.ToValidUTF8(string(b), "\ufffd")
}

// ---- its details ----

// Windows' numbers for the languages most likely to be missing by name.
var oldLanguages = map[int]string{4: "zh", 6: "da", 7: "de", 9: "en", 10: "es", 12: "fr", 16: "it", 17: "ja", 19: "nl", 20: "no", 21: "pl", 22: "pt", 25: "ru", 29: "sv"}

func (m *mobi) meta() Meta {
	get := func(kind uint32) string {
		if x := m.exth[kind]; len(x) > 0 {
			return m.decode(x[0])
		}
		return ""
	}
	out := Meta{Title: line(unescape(get(503))), Publisher: line(unescape(get(101))), Description: plain(get(103)), ISBN: isbn13(get(104)), Year: yearOf(get(106)), Language: get(524)}
	if out.Language == "" {
		out.Language = oldLanguages[be32(m.head, 92)&0xff]
	}
	for _, a := range m.exth[100] {
		out.Authors = append(out.Authors, splitAuthors(unescape(m.decode(a)), true)...)
	}
	return out
}

// cover is the cover's number among the pictures, or -1.
func (m *mobi) cover() int {
	if x := m.exth[201]; len(x) > 0 && len(x[0]) == 4 && be32(x[0], 0) != none {
		return be32(x[0], 0)
	}
	return -1
}

func (m *mobi) coverPicture() ([]byte, error) {
	if n := m.cover(); n >= 0 {
		b, ext := m.resource(n)
		if ext != "" {
			return b, nil
		}
	}
	return nil, errCover
}

// ---- its text ----

func (m *mobi) text() ([]byte, error) {
	if m.locked() {
		return nil, errDRM
	}
	var unpack func([]byte) ([]byte, error)
	switch be16(m.head, 0) {
	case 1:
		unpack = func(b []byte) ([]byte, error) { return b, nil }
	case 2:
		unpack = palmDoc
	case 17480:
		h, err := m.huffman()
		if err != nil {
			return nil, err
		}
		unpack = h.unpack
	default:
		return nil, errMobi
	}
	flags := 0
	if len(m.head) >= 244 {
		flags = be32(m.head, 240)
	}
	var out []byte
	for i := range be16(m.head, 8) {
		b, err := m.record(i + 1)
		if err != nil {
			return nil, err
		}
		if b, err = unpack(withoutTail(b, flags)); err != nil {
			return nil, err
		}
		if out = append(out, b...); len(out) > maxPages {
			return nil, errors.New("too long")
		}
	}
	return out, nil
}

// withoutTail drops what is after the text in its record.
func withoutTail(b []byte, flags int) []byte {
	for range bits.OnesCount16(uint16(flags) &^ 1) {
		n := 0 // its own length, readable from the end
		for _, c := range b[max(0, len(b)-4):] {
			if c&0x80 != 0 {
				n = 0
			}
			n = n<<7 | int(c&0x7f)
		}
		b = b[:max(0, len(b)-n)]
	}
	if flags&1 != 0 && len(b) > 0 {
		b = b[:max(0, len(b)-int(b[len(b)-1]&3)-1)]
	}
	return b
}

func palmDoc(b []byte) ([]byte, error) {
	out := make([]byte, 0, 4096)
	for i := 0; i < len(b); {
		c := b[i]
		i++
		switch {
		case c >= 1 && c <= 8:
			end := min(i+int(c), len(b))
			out = append(out, b[i:end]...)
			i = end
		case c < 0x80:
			out = append(out, c)
		case c >= 0xc0:
			out = append(out, ' ', c^0x80)
		case i < len(b):
			x := int(c)<<8 | int(b[i])
			i++
			back := x >> 3 & 0x7ff
			if back == 0 || back > len(out) {
				return nil, errMobi
			}
			for range x&7 + 3 { // it may overlap itself
				out = append(out, out[len(out)-back])
			}
		}
	}
	return out, nil
}

// huff is the other compression: codes of up to 32 bits, for phrases that
// are themselves compressed.
type huff struct {
	quick    [256]uint32
	min, max [33]uint64
	phrases  []phrase
}

type phrase struct {
	b     []byte
	plain bool
	busy  bool
}

func (m *mobi) huffman() (*huff, error) {
	at, n := be32(m.head, 112), be32(m.head, 116)
	b, err := m.record(at)
	if err != nil {
		return nil, err
	}
	q, l := be32(b, 8), be32(b, 12)
	if string(b[:min(4, len(b))]) != "HUFF" || q+1024 > len(b) || l+256 > len(b) {
		return nil, errMobi
	}
	h := &huff{}
	for i := range h.quick {
		h.quick[i] = uint32(be32(b, q+4*i))
	}
	for i := 1; i <= 32; i++ {
		h.min[i] = uint64(be32(b, l+8*(i-1))) << (32 - i)
		h.max[i] = uint64(be32(b, l+8*(i-1)+4)+1)<<(32-i) - 1
	}
	for i := 1; i < n; i++ {
		if b, err = m.record(at + i); err != nil {
			return nil, err
		}
		if len(b) < 16 || string(b[:4]) != "CDIC" || be32(b, 12) > 16 {
			return nil, errMobi
		}
		for j := range min(1<<be32(b, 12), be32(b, 8)-len(h.phrases)) {
			o := 16 + be16(b, 16+2*j)
			x := be16(b, o)
			end := o + 2 + x&0x7fff
			if end > len(b) {
				return nil, errMobi
			}
			h.phrases = append(h.phrases, phrase{b: b[o+2 : end], plain: x&0x8000 != 0})
		}
	}
	return h, nil
}

func (h *huff) unpack(b []byte) ([]byte, error) { return h.expand(b, 0) }

func (h *huff) expand(b []byte, depth int) ([]byte, error) {
	if depth > 32 {
		return nil, errMobi
	}
	var out []byte
	left := len(b) * 8
	for at := 0; ; {
		var x uint64 // the next 32 bits, and up to 7 more
		for i := range 5 {
			x <<= 8
			if at/8+i < len(b) {
				x |= uint64(b[at/8+i])
			}
		}
		code := x >> (8 - at%8) & 0xffffffff
		e := h.quick[code>>24]
		n, top := int(e&0x1f), uint64(e>>8+1)
		if e&0x80 != 0 {
			if n == 0 {
				return nil, errMobi
			}
			top = top<<(32-n) - 1
		} else {
			for n = max(n, 1); n <= 32 && code < h.min[n]; n++ {
			}
			if n > 32 {
				return nil, errMobi
			}
			top = h.max[n]
		}
		if at += n; at > left {
			return out, nil
		}
		i := (top - code) >> (32 - n)
		if top < code || i >= uint64(len(h.phrases)) {
			return nil, errMobi
		}
		p := &h.phrases[i]
		if !p.plain {
			if p.busy { // made of itself
				return nil, errMobi
			}
			p.busy = true
			s, err := h.expand(p.b, depth+1)
			if err != nil {
				return nil, err
			}
			p.b, p.plain = s, true
		}
		if out = append(out, p.b...); len(out) > 1<<20 {
			return nil, errMobi
		}
	}
}

// ---- its indexes ----

type indexed struct {
	name string
	tags map[int][]int
}

func (e indexed) tag(kind, i int) int {
	if v := e.tags[kind]; i < len(v) {
		return v[i]
	}
	return -1
}

// readIndex reads the index in a record and the ones after it; label finds
// the texts it points to.
func (m *mobi) readIndex(at int) (all []indexed, label func(int) string, err error) {
	head, err := m.record(at)
	if err != nil {
		return nil, nil, err
	}
	if len(head) < 56 || string(head[:4]) != "INDX" {
		return nil, nil, errMobi
	}
	tagx := be32(head, 4)
	if tagx+12 > len(head) || string(head[tagx:tagx+4]) != "TAGX" {
		return nil, nil, errMobi
	}
	end := tagx + be32(head, tagx+4)
	controls := be32(head, tagx+8)
	if end > len(head) || end < tagx+12 || controls > 64 {
		return nil, nil, errMobi
	}
	table := head[tagx+12 : end]
	n := be32(head, 24)
	for i := range n {
		b, err := m.record(at + 1 + i)
		if err != nil {
			return nil, nil, err
		}
		idxt := be32(b, 20)
		if len(b) < 56 || string(b[:4]) != "INDX" || idxt+4 > len(b) {
			return nil, nil, errMobi
		}
		for j := range be32(b, 24) {
			from, to := be16(b, idxt+4+2*j), be16(b, idxt+6+2*j)
			if j == be32(b, 24)-1 {
				to = idxt
			}
			if from == 0 || from >= to || to > len(b) || from+1+int(b[from]) > to {
				return nil, nil, errMobi
			}
			name := b[from+1 : from+1+int(b[from])]
			tags, err := readTags(table, controls, b[from+1+len(name):to])
			if err != nil {
				return nil, nil, err
			}
			if all = append(all, indexed{string(name), tags}); len(all) > 1<<20 {
				return nil, nil, errMobi
			}
		}
	}
	var texts [][]byte
	for i := range min(be32(head, 52), 1000) {
		b, err := m.record(at + 1 + n + i)
		if err != nil {
			return nil, nil, err
		}
		texts = append(texts, b)
	}
	return all, func(o int) string {
		if i := o >> 16; o >= 0 && i < len(texts) && o&0xffff < len(texts[i]) {
			b := texts[i][o&0xffff:]
			if n, rest, ok := varint(b); ok && n <= len(rest) {
				return line(unescape(m.decode(rest[:n])))
			}
		}
		return ""
	}, nil
}

func varint(b []byte) (n int, rest []byte, ok bool) {
	for i, c := range b[:min(len(b), 5)] {
		n = n<<7 | int(c&0x7f)
		if c&0x80 != 0 {
			return n, b[i+1:], true
		}
	}
	return 0, nil, false
}

// readTags reads an entry's numbers: control bytes say which tags of the
// table it has, and how many of each.
func readTags(table []byte, controls int, b []byte) (map[int][]int, error) {
	if len(b) < controls {
		return nil, errMobi
	}
	type want struct{ tag, count, size, each int }
	var wants []want
	control, rest := b[:controls], b[controls:]
	for ; len(table) >= 4; table = table[4:] {
		mask := table[2]
		if table[3] == 1 {
			if len(control) > 0 {
				control = control[1:]
			}
			continue
		}
		if len(control) == 0 || mask == 0 || control[0]&mask == 0 {
			continue
		}
		w := want{tag: int(table[0]), each: int(table[1]), count: int(control[0]&mask) >> bits.TrailingZeros8(mask)}
		if control[0]&mask == mask && bits.OnesCount8(mask) > 1 {
			var ok bool
			if w.size, rest, ok = varint(rest); !ok {
				return nil, errMobi
			}
			w.count = 0
		}
		wants = append(wants, w)
	}
	out := map[int][]int{}
	for _, w := range wants {
		stop := len(rest) - w.size
		for i := 0; w.count > 0 && i < w.count*w.each || w.count == 0 && len(rest) > stop; i++ {
			n, r, ok := varint(rest)
			if !ok {
				return nil, errMobi
			}
			out[w.tag], rest = append(out[w.tag], n), r
		}
	}
	return out, nil
}

// ---- its pictures and fonts ----

// resource is a picture or a font by its number, from 0; ext is "" if there
// is none.
func (m *mobi) resource(i int) (b []byte, ext string) {
	b, err := m.absolute(m.pictures + i)
	if err != nil || i < 0 {
		return nil, ""
	}
	has := func(s string) bool { return bytes.HasPrefix(b, []byte(s)) }
	switch {
	case has("\xff\xd8\xff"):
		return b, "jpg"
	case has("\x89PNG\r\n"):
		return b, "png"
	case has("GIF8"):
		return b, "gif"
	case has("BM"):
		return b, "bmp"
	case has("RIFF") && len(b) > 12 && string(b[8:12]) == "WEBP":
		return b, "webp"
	case has("FONT"):
		return font(b)
	}
	return nil, ""
}

func font(b []byte) ([]byte, string) {
	size, flags, from, n, at := be32(b, 4), be32(b, 8), be32(b, 12), be32(b, 16), be32(b, 20)
	if from > len(b) || at+n > len(b) || size > maxRecord {
		return nil, ""
	}
	data := bytes.Clone(b[from:])
	if flags&2 != 0 && n > 0 {
		for i := range data[:min(len(data), 1040)] {
			data[i] ^= b[at+i%n]
		}
	}
	if flags&1 != 0 {
		z, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, ""
		}
		if data, err = io.ReadAll(io.LimitReader(z, int64(size))); err != nil {
			return nil, ""
		}
	}
	if bytes.HasPrefix(data, []byte("OTTO")) {
		return data, "otf"
	}
	return data, "ttf"
}

// ---- made into an EPUB ----

var mediaTypes = map[string]string{"xhtml": "application/xhtml+xml", "css": "text/css", "svg": "image/svg+xml", "jpg": "image/jpeg", "png": "image/png", "gif": "image/gif", "bmp": "image/bmp", "webp": "image/webp", "ttf": "application/x-font-ttf", "otf": "application/vnd.ms-opentype"}

type tocLine struct {
	label, href string
	depth       int
}

type rebuilt struct {
	*mobi
	pages []string       // in reading order
	files map[string]int // other files in it → their resource, or flow
	flows [][]byte
	toc   []tocLine
}

func (e *rebuilt) picture(i int) string {
	_, ext := e.resource(i)
	if ext == "" {
		return ""
	}
	name := fmt.Sprintf("file%04d.%s", i+1, ext)
	e.files[name] = i
	return name
}

func pageName(i int) string { return fmt.Sprintf("part%04d.xhtml", i+1) }

// mobiToEPUB writes a Kindle book as an EPUB; the same book is always the
// same EPUB, as places in it depend on that.
func mobiToEPUB(r io.ReaderAt, size int64, w io.Writer) error {
	m, err := openMobi(r, size)
	if err != nil {
		return err
	}
	raw, err := m.text()
	if err != nil {
		return err
	}
	if bytes.HasPrefix(raw, []byte("%MOP")) {
		return errors.New("a PDF made into a Kindle book")
	}
	e := &rebuilt{mobi: m, files: map[string]int{}}
	if m.kf8 {
		err = e.fromKF8(raw)
	} else {
		err = e.fromOld(raw)
	}
	if err != nil {
		return err
	}
	if len(e.pages) == 0 {
		return errors.New("no text in it")
	}
	return e.write(w)
}

// section is one file of a KF8 book, put together.
type section struct {
	from int // where it starts, as positions are counted
	b    []byte
	put  map[int]string // ids to put in it, by where
}

type fragment struct{ at, file int }

func (e *rebuilt) fromKF8(raw []byte) error {
	e.flows = [][]byte{raw}
	if at := e.index(192); at > 0 {
		b, err := e.record(at)
		if err == nil && len(b) > 12 && string(b[:4]) == "FDST" {
			e.flows = nil
			for i := range be32(b, 8) {
				from, to := be32(b, 12+8*i), be32(b, 16+8*i)
				if from > to || to > len(raw) || 20+8*i > len(b) {
					return errMobi
				}
				e.flows = append(e.flows, raw[from:to])
			}
		}
	}
	if len(e.flows) == 0 {
		return errMobi
	}
	text := e.flows[0]
	var skeletons, pieces []indexed
	var err error
	if at := e.index(252); at > 0 {
		if skeletons, _, err = e.readIndex(at); err != nil {
			return err
		}
	}
	if at := e.index(248); at > 0 && len(skeletons) > 0 {
		if pieces, _, err = e.readIndex(at); err != nil {
			return err
		}
	}
	var all []*section
	var fragments []fragment
	if len(skeletons) == 0 {
		all = []*section{{b: text}}
	}
	for _, s := range skeletons {
		n, from, size := s.tag(1, 0), s.tag(6, 0), s.tag(6, 1)
		at := from + size
		if from < 0 || size < 0 || at > len(text) || n < 0 || len(fragments)+n > len(pieces) {
			return errMobi
		}
		x := &section{from: from}
		// The pieces go in the skeleton one after another, at places counted
		// with those before in it. Mostly each at the end of the last.
		out := bytes.Clone(text[from:at])
		for _, p := range pieces[len(fragments) : len(fragments)+n] {
			where, err := strconv.Atoi(p.name)
			size := p.tag(6, 1)
			if err != nil || size < 0 || at+size > len(text) || where < from || where-from > len(out) {
				return errMobi
			}
			out = slices.Insert(out, where-from, text[at:at+size]...)
			at += size
			fragments = append(fragments, fragment{where, len(all)})
		}
		x.b = out
		all = append(all, x)
	}

	// Links say a piece and how far in it: those places get an id.
	spots := map[[2]int]string{} // → "part0001.xhtml#id"
	aim := func(fid, off int) string {
		if fid < 0 || off < 0 || fid >= len(fragments) {
			return ""
		}
		if h, ok := spots[[2]int{fid, off}]; ok {
			return h
		}
		f := fragments[fid]
		href, x := pageName(f.file), all[f.file]
		if at, id := idAt(x.b, f.at-x.from+off); at > 0 {
			if id == "" {
				if id = x.put[at]; id == "" {
					id = fmt.Sprintf("spot-%d-%d", fid, off)
					if x.put == nil {
						x.put = map[int]string{}
					}
					x.put[at] = id
				}
			}
			href += "#" + id
		}
		spots[[2]int{fid, off}] = href
		return href
	}
	for _, x := range all {
		for _, l := range kindlePos.FindAllSubmatch(x.b, -1) {
			aim(base32(l[1]), base32(l[2]))
		}
	}
	e.contents(func(x indexed) string { return aim(x.tag(6, 0), x.tag(6, 1)) })
	for _, x := range all {
		var b []byte
		last := 0
		for _, at := range sortedKeys(x.put) {
			b = append(append(b, x.b[last:at]...), ` id="`+x.put[at]+`"`...)
			last = at
		}
		b = append(b, x.b[last:]...)
		b = kindleAid.ReplaceAll(b, nil)
		b = kindlePos.ReplaceAllFunc(b, func(s []byte) []byte {
			l := kindlePos.FindSubmatch(s)
			return []byte(aim(base32(l[1]), base32(l[2])))
		})
		e.pages = append(e.pages, asXHTML(e.decode(e.linked(b))))
	}
	return nil
}

var (
	kindlePos  = regexp.MustCompile(`kindle:pos:fid:([0-9A-V]+):off:([0-9A-V]+)`)
	kindleFile = regexp.MustCompile(`kindle:(embed|flow):([0-9A-V]+)(?:\?mime=([a-z0-9/+.-]*))?`)
	kindleAid  = regexp.MustCompile(` aid="[0-9A-V]+"`)
	idAttr     = regexp.MustCompile(`\s(?:id|ID)\s*=\s*["']([^"'<>&\s]+)["']`)
	startTag   = regexp.MustCompile(`<([A-Za-z][A-Za-z0-9:]*)[^<>]*>`)
)

func base32(b []byte) int {
	n, err := strconv.ParseInt(string(b), 32, 32)
	if err != nil {
		return -1
	}
	return int(n)
}

func sortedKeys[K cmp.Ordered, V any](m map[K]V) []K {
	var out []K
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// linked points a page's links to pictures and styles at the files they get.
func (e *rebuilt) linked(b []byte) []byte {
	return kindleFile.ReplaceAllFunc(b, func(s []byte) []byte {
		x := kindleFile.FindSubmatch(s)
		n := base32(x[2])
		if string(x[1]) == "embed" {
			return []byte(e.picture(n - 1))
		}
		if n < 1 || n >= len(e.flows) {
			return nil
		}
		ext := "css"
		if bytes.Contains(x[3], []byte("svg")) {
			ext = "svg"
		}
		name := fmt.Sprintf("flow%04d.%s", n, ext)
		if _, ok := e.files[name]; !ok {
			e.files[name] = -n
			e.flows[n] = e.linked(e.flows[n])
		}
		return []byte(name)
	})
}

// idAt finds the element at a place: where an id can go in it, and the one
// it has.
func idAt(b []byte, at int) (int, string) {
	if at < 0 || at > len(b) {
		return 0, ""
	}
	if i := bytes.LastIndexByte(b[:at], '<'); i > bytes.LastIndexByte(b[:at], '>') {
		at = i
	}
	for {
		x := startTag.FindSubmatchIndex(b[at:])
		if x == nil {
			return 0, ""
		}
		switch strings.ToLower(string(b[at+x[2] : at+x[3]])) {
		case "html", "head", "title", "meta", "link", "style", "script":
			at += x[1]
			continue
		}
		if id := idAttr.FindSubmatch(b[at+x[0] : at+x[1]]); id != nil {
			return at + x[3], string(id[1])
		}
		return at + x[3], ""
	}
}

// contents reads the table of contents.
func (e *rebuilt) contents(href func(indexed) string) {
	at := e.index(244)
	if at <= 0 {
		return
	}
	all, label, err := e.readIndex(at)
	if err != nil { // the book is there without it
		return
	}
	// Entries come by level; each says which it is inside.
	inside := map[int][]int{}
	for i, x := range all {
		p := x.tag(21, 0)
		if p >= len(all) || p == i {
			p = -1
		}
		inside[p] = append(inside[p], i)
	}
	done := make([]bool, len(all))
	var add func(parent, depth int)
	add = func(parent, depth int) {
		for _, i := range inside[parent] {
			if done[i] || depth > 20 {
				continue
			}
			done[i] = true
			if h, name := href(all[i]), label(all[i].tag(3, 0)); h != "" && name != "" {
				e.toc = append(e.toc, tocLine{name, h, depth})
			}
			add(i, depth+1)
		}
	}
	add(-1, 0)
}

var (
	pageBreak = regexp.MustCompile(`(?i)<\s*/?\s*mbp:pagebreak[^>]*>`)
	toBreak   = regexp.MustCompile(`(?i)^(?:\s|</[^>]*>)*<\s*mbp:pagebreak[^>]*>`)
	filePos   = regexp.MustCompile(`(?i)\sfilepos\s*=\s*["']?(\d+)`)
	anyTag    = regexp.MustCompile(`<[^>]*>`)
	pictureIn = regexp.MustCompile(`(?i)<(img|image|svg)\b`)
	guideTOC  = regexp.MustCompile(`(?i)<reference\b[^>]*\btype\s*=\s*["']?toc\b[^>]*>`)
	linkTo    = regexp.MustCompile(`(?is)<a\b[^>]*\sfilepos\s*=\s*["']?(\d+)[^>]*>(.*?)</a>`)
)

// fromOld cuts the one long page of an old book at its page breaks.
func (e *rebuilt) fromOld(raw []byte) error {
	wanted := map[int]bool{}
	place := func(s []byte) int {
		if n, err := strconv.Atoi(string(s)); err == nil && n < len(raw) {
			return n
		}
		return -1
	}
	for _, x := range filePos.FindAllSubmatch(raw, -1) {
		if n := place(x[1]); n >= 0 {
			wanted[n] = true
		}
	}
	e.contents(func(x indexed) string { // now only for the places
		if n := x.tag(1, 0); n >= 0 && n < len(raw) {
			wanted[n] = true
		}
		return ""
	})
	// Where each place's anchor goes: not in a tag, nor before a break.
	put := map[int][]int{}
	for _, n := range sortedKeys(wanted) {
		at := n
		if i := bytes.LastIndexByte(raw[:at], '<'); i > bytes.LastIndexByte(raw[:at], '>') {
			at = i
		}
		for {
			x := toBreak.FindIndex(raw[at:])
			if x == nil {
				break
			}
			at += x[1]
		}
		put[at] = append(put[at], n)
	}
	var cuts [][2]int
	from := 0
	for _, x := range append(pageBreak.FindAllIndex(raw, -1), []int{len(raw), len(raw)}) {
		// A page with nothing on it goes with the next.
		if b := raw[from:x[0]]; pictureIn.Match(b) || len(bytes.TrimSpace(anyTag.ReplaceAll(b, nil))) > 0 {
			cuts = append(cuts, [2]int{from, x[0]})
			from = x[1]
		}
	}
	where := map[int]string{}
	spots := sortedKeys(put)
	var pages [][]byte
	for i, c := range cuts {
		var b []byte
		last := c[0]
		for _, at := range spots {
			// The last page also takes what is after it.
			if at < c[0] || at > c[1] || at == c[1] && i+1 < len(cuts) && cuts[i+1][0] == at || last > at {
				continue
			}
			b = append(b, raw[last:at]...)
			for _, n := range put[at] {
				if where[n] == "" {
					b = fmt.Appendf(b, `<a id="spot-%d"></a>`, n)
					where[n] = fmt.Sprintf("%s#spot-%d", pageName(i), n)
				}
			}
			last = at
		}
		pages = append(pages, append(b, raw[last:c[1]]...))
	}
	link := func(s string) string {
		n, err := strconv.Atoi(s)
		if err != nil {
			return ""
		}
		return where[n]
	}
	for _, b := range pages {
		e.pages = append(e.pages, oldXHTML(e.decode(b), link, func(s string) string {
			n, err := strconv.Atoi(s)
			if err != nil {
				return ""
			}
			return e.picture(n - 1)
		}))
	}
	e.contents(func(x indexed) string { return where[x.tag(1, 0)] })
	if len(e.toc) == 0 {
		// Without a list, the page of contents is one.
		if x := guideTOC.Find(raw); x != nil {
			if p := filePos.FindSubmatch(x); p != nil && place(p[1]) >= 0 {
				rest := raw[place(p[1]):]
				if x := toBreak.FindIndex(rest); x != nil {
					rest = rest[x[1]:]
				}
				if x := pageBreak.FindIndex(rest); x != nil {
					rest = rest[:x[0]]
				}
				for _, x := range linkTo.FindAllSubmatch(rest, 5000) {
					if h, name := link(string(x[1])), line(unescape(e.decode(anyTag.ReplaceAll(x[2], nil)))); h != "" && name != "" {
						e.toc = append(e.toc, tocLine{label: name, href: h})
					}
				}
			}
		}
	}
	return nil
}
