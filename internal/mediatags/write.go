package mediatags

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Writing tags. What isn't asked to change is copied byte by byte: other
// tags, also those Browsy makes nothing of, other pictures, and the audio.
// A file with anything unexpected is refused, not guessed at.

// Edit is what to change in a file's tags.
type Edit struct {
	// Set has new values: title, artist, album, albumArtist, genre, year,
	// kind, track, disc and bpm. "" takes the tag out. Several artists or
	// genres are "A; B".
	Set map[string]string
	// Cover is a JPEG that replaces the front cover; nil leaves it.
	Cover []byte
}

var (
	// ErrKind: Browsy doesn't write tags in this kind of file.
	ErrKind = errors.New("tags can't be written in this kind of file")
	// ErrOdd: the file isn't made as expected, and stays as it is.
	ErrOdd = errors.New("this file's tags are made in an unusual way")
	// ErrDiffers: Same found something else than what was asked for.
	ErrDiffers = errors.New("the new file isn't as it should be")
)

// tagNames are the tags that say one thing.
type tagNames struct {
	id3   []string
	mp4   []string
	v1    string
	named []string // in Vorbis comments (the first is written), and names of their own in ID3 and MP4
	last  []string // read when there is nothing better: go too when it is taken out
}

var writes = map[string]tagNames{
	"title":       {[]string{"TIT2"}, []string{"\xa9nam"}, "title", []string{"TITLE"}, nil},
	"artist":      {[]string{"TPE1"}, []string{"\xa9ART"}, "artist", []string{"ARTIST", "ARTISTS"}, nil},
	"album":       {[]string{"TALB"}, []string{"\xa9alb"}, "album", []string{"ALBUM"}, nil},
	"albumArtist": {[]string{"TPE2"}, []string{"aART"}, "", []string{"ALBUMARTIST", "ALBUM ARTIST", "ALBUM_ARTIST", "ALBUMARTISTS"}, nil},
	"genre":       {[]string{"TCON"}, []string{"\xa9gen", "gnre"}, "genre", []string{"GENRE"}, nil},
	"year":        {[]string{"TYER", "TDRC"}, []string{"\xa9day"}, "year", []string{"DATE", "YEAR"}, []string{"TDOR", "TORY", "ORIGINALDATE"}},
	"kind":        {nil, nil, "", []string{"RELEASETYPE", "MUSICBRAINZ_ALBUMTYPE", "MUSICBRAINZ ALBUM TYPE"}, nil},
	"track":       {[]string{"TRCK"}, []string{"trkn"}, "track", []string{"TRACKNUMBER"}, nil},
	"disc":        {[]string{"TPOS"}, []string{"disk"}, "", []string{"DISCNUMBER"}, nil},
	"bpm":         {[]string{"TBPM"}, []string{"tmpo"}, "", []string{"BPM", "TEMPO", "TBPM", "TBP"}, nil},
}

// order in which new tags are written.
var writeOrder = []string{"title", "artist", "album", "albumArtist", "track", "disc", "year", "genre", "kind", "bpm"}

// replaces tells whether a tag is one of those that change. id is the tag's
// own name in ID3 and MP4, or "" for one that has a name given to it.
func (e *Edit) replaces(id, name string) bool {
	name = strings.ToUpper(name)
	for f, v := range e.Set {
		w := writes[f]
		if id != "" && (slices.Contains(w.id3, id) || slices.Contains(w.mp4, id)) || id == "" && slices.Contains(w.named, name) ||
			v == "" && (slices.Contains(w.last, id) || id == "" && slices.Contains(w.last, name)) {
			return true
		}
	}
	return false
}

func (e *Edit) check() error {
	for f, v := range e.Set {
		if _, ok := writes[f]; !ok {
			return fmt.Errorf("no such field: %s", f)
		}
		if strings.ContainsRune(v, 0) {
			return fmt.Errorf("%s: not text", f)
		}
	}
	if e.Cover != nil {
		if _, format, err := image.DecodeConfig(bytes.NewReader(e.Cover)); err != nil || format != "jpeg" {
			return errors.New("the cover isn't a JPEG")
		}
	}
	return nil
}

// valuesOf splits what can be several.
func valuesOf(field, v string) []string {
	switch field {
	case "artist", "albumArtist", "genre", "kind":
		var out []string
		for _, s := range strings.Split(v, ";") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return []string{v}
}

// Write writes r, a file of the given size, to w with other tags. The audio
// is the same. Look at the result with Same before using it.
func Write(w io.Writer, r io.ReaderAt, size int64, e Edit) error {
	if err := e.check(); err != nil {
		return err
	}
	info, err := Read(r, size)
	if err != nil {
		return err
	}
	switch kindOf(r, size, info) {
	case "mp3":
		return writeMP3(w, r, size, e, info)
	case "flac":
		return writeFLAC(w, r, size, e, info)
	case "mp4":
		return writeMP4(w, r, size, e, info)
	}
	return ErrKind
}

func kindOf(r io.ReaderAt, size int64, info *Info) string {
	head := readAt(r, 0, 12, size)
	switch {
	case bytes.HasPrefix(head, []byte("fLaC")):
		return "flac"
	case len(head) == 12 && string(head[4:8]) == "ftyp":
		return "mp4"
	case info.Codec == "MP3" && (bytes.HasPrefix(head, []byte("ID3")) || head[0] == 0xFF):
		return "mp3"
	}
	return ""
}

func copyRange(w io.Writer, r io.ReaderAt, from, to int64) error {
	n, err := io.Copy(w, io.NewSectionReader(r, from, to-from))
	if err == nil && n != to-from {
		err = io.ErrUnexpectedEOF
	}
	return err
}

func total(n string, of int) string {
	if of > 0 {
		return n + "/" + strconv.Itoa(of)
	}
	return n
}

// ---- MP3 ----

const maxTagRead = 60 << 20

type id3Frame struct {
	id    string // of four letters
	flags [2]byte
	body  []byte // as in the file
	data  []byte // without what its flags add; nil if that can't be undone
}

func validID(s string) bool {
	for i := range len(s) {
		if c := s[i]; (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			return false
		}
	}
	return s != ""
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// id3Frames reads every frame of the tag a file starts with, and tells its
// version (0: there is no tag) and where the audio starts. Unlike what
// reads tags to show them, it accepts nothing that it doesn't understand.
func id3Frames(r io.ReaderAt, size int64) (ver byte, out []id3Frame, audio int64, err error) {
	h := readAt(r, 0, 10, size)
	if len(h) < 10 || string(h[:3]) != "ID3" {
		return 0, nil, 0, nil
	}
	ver = h[3]
	flags := h[5]
	n := synchsafe(h[6:10])
	audio = 10 + n
	if h[6]|h[7]|h[8]|h[9] >= 0x80 || ver < 2 || ver > 4 || audio > size || n > maxTagRead {
		return 0, nil, 0, ErrOdd
	}
	b := readAt(r, 10, n, size)
	if int64(len(b)) != n {
		return 0, nil, 0, io.ErrUnexpectedEOF
	}
	if ver == 4 && flags&0x10 != 0 { // footer
		if f := readAt(r, audio, 3, size); string(f) != "3DI" {
			return 0, nil, 0, ErrOdd
		}
		audio += 10
	}
	if ver < 4 && flags&0x80 != 0 {
		b = unsync(b)
	}
	if ver == 2 && flags&0x40 != 0 { // compressed, in a way never defined
		return 0, nil, 0, ErrOdd
	}
	if ver > 2 && flags&0x40 != 0 { // extended header: sums and limits of the tag that was
		if len(b) < 4 {
			return 0, nil, 0, ErrOdd
		}
		skip := synchsafe(b)
		if ver == 3 {
			skip = 4 + int64(binary.BigEndian.Uint32(b))
		}
		if skip < 4 || skip > int64(len(b)) {
			return 0, nil, 0, ErrOdd
		}
		b = b[skip:]
	}
	hdr := 10
	if ver == 2 {
		hdr = 6
	}
	for len(b) > 0 {
		if b[0] == 0 {
			if !allZero(b) {
				return 0, nil, 0, ErrOdd
			}
			break // padding
		}
		if len(b) < hdr || len(out) >= maxBoxes {
			return 0, nil, 0, ErrOdd
		}
		f := id3Frame{id: string(b[:4])}
		var n int64
		switch ver {
		case 2:
			f.id = string(b[:3])
			n = int64(b[3])<<16 | int64(b[4])<<8 | int64(b[5])
		case 3:
			n = int64(binary.BigEndian.Uint32(b[4:8]))
			f.flags = [2]byte{b[8], b[9]}
		default:
			if b[4]|b[5]|b[6]|b[7] >= 0x80 { // see readID3Frames
				n = int64(binary.BigEndian.Uint32(b[4:8]))
			} else {
				n = synchsafe(b[4:8])
			}
			f.flags = [2]byte{b[8], b[9]}
		}
		if !validID(f.id) || n <= 0 || n > int64(len(b)-hdr) {
			return 0, nil, 0, ErrOdd
		}
		f.body = b[hdr : hdr+int(n)]
		b = b[hdr+int(n):]
		f.data = f.body
		switch {
		case ver == 2:
			id, ok := id3Old[f.id]
			if f.id == "PIC" {
				id, ok = "APIC", len(f.body) > 6
				if ok { // three letters for the type of picture
					mime := map[string]string{"JPG": "image/jpeg", "PNG": "image/png"}[strings.ToUpper(string(f.body[1:4]))]
					if mime == "" {
						return 0, nil, 0, ErrOdd
					}
					f.body = slices.Concat(f.body[:1], []byte(mime), []byte{0}, f.body[4:])
					f.data = f.body
				}
			}
			if id == "" && len(f.id) == 3 {
				id, ok = map[string]string{"TXX": "TXXX", "WXX": "WXXX"}[f.id]
			}
			if !ok {
				return 0, nil, 0, ErrOdd
			}
			f.id = id
		case ver == 3 && f.flags[1]&0xC0 != 0, ver == 4 && f.flags[1]&0x0C != 0: // compressed or encrypted
			f.data = nil
		case ver == 3 && f.flags[1]&0x20 != 0:
			f.data = f.data[1:]
		case ver == 4:
			if flags&0x80 != 0 && f.flags[1]&0x02 == 0 && bytes.Contains(f.body, []byte{0xFF, 0}) {
				return 0, nil, 0, ErrOdd // the tag says one thing and the frame another
			}
			skip := 0
			if f.flags[1]&0x40 != 0 {
				skip++
			}
			if f.flags[1]&0x01 != 0 {
				skip += 4
			}
			if skip > len(f.data) {
				return 0, nil, 0, ErrOdd
			}
			f.data = f.data[skip:]
			if f.flags[1]&0x02 != 0 {
				f.data = unsync(f.data)
			}
		}
		out = append(out, f)
	}
	return ver, out, audio, nil
}

// id3Goes tells whether a frame is replaced or taken out.
func (e *Edit) id3Goes(f id3Frame) bool {
	if f.id == "TXXX" {
		if len(f.data) < 1 {
			return false
		}
		name, _ := splitTerminated(f.data[1:], f.data[0])
		return e.replaces("", strings.Join(splitValues(decodeID3(name, f.data[0])), "; "))
	}
	if f.id == "APIC" {
		k, ok := apicKind(f.data)
		return e.Cover != nil && ok && isFront(k)
	}
	return e.replaces(f.id, "")
}

// isFront: covers are also kept as "other".
func isFront(kind uint32) bool { return kind == 3 || kind == 0 }

func apicKind(b []byte) (uint32, bool) {
	if len(b) < 4 {
		return 0, false
	}
	_, rest, ok := bytes.Cut(b[1:], []byte{0})
	if !ok || len(rest) < 1 {
		return 0, false
	}
	return uint32(rest[0]), true
}

func id3Text(ver byte, s string) []byte {
	if ver == 4 {
		return append([]byte{3}, s...)
	}
	for _, c := range s {
		if c >= 0x80 { // UTF-16: what people call Latin-1 differs from place to place
			b := []byte{1, 0xFF, 0xFE}
			for _, u := range utf16.Encode([]rune(s)) {
				b = append(b, byte(u), byte(u>>8))
			}
			return b
		}
	}
	return append([]byte{0}, s...)
}

func id3Named(ver byte, name, s string) []byte {
	b := id3Text(ver, s)
	if b[0] == 1 {
		head := append([]byte{1, 0xFF, 0xFE}, nil...)
		for _, c := range []byte(name) {
			head = append(head, c, 0)
		}
		return slices.Concat(head, []byte{0, 0}, b[1:])
	}
	return slices.Concat(b[:1], []byte(name), []byte{0}, b[1:])
}

func writeMP3(w io.Writer, r io.ReaderAt, size int64, e Edit, info *Info) error {
	ver, old, audio, err := id3Frames(r, size)
	if err != nil {
		return err
	}
	if next := readAt(r, audio, 4, size); audio > 0 && (string(next) == "fLaC" || bytes.HasPrefix(next, []byte("ID3"))) {
		return ErrOdd
	}
	// Only in the short tag at the end, or in none: a new one is in 2.4.
	switch ver {
	case 0:
		ver = 4
	case 2:
		ver = 3
	}
	var tag bytes.Buffer
	add := func(id string, flags [2]byte, body []byte) error {
		if len(body) > maxTagRead {
			return ErrOdd
		}
		h := make([]byte, 10)
		copy(h, id)
		if ver == 4 {
			putSynchsafe(h[4:], len(body))
		} else {
			binary.BigEndian.PutUint32(h[4:], uint32(len(body)))
		}
		h[8], h[9] = flags[0], flags[1]
		tag.Write(h)
		tag.Write(body)
		return nil
	}
	between := "; "
	if ver == 4 {
		between = "\x00"
	}
	for _, f := range writeOrder {
		v := e.Set[f]
		if v == "" {
			continue
		}
		s := strings.Join(valuesOf(f, v), between)
		switch f {
		case "track":
			s = total(v, info.TrackTotal)
		case "disc":
			s = total(v, info.DiscTotal)
		}
		id := "TXXX"
		if ids := writes[f].id3; len(ids) > 0 {
			id = ids[0]
		}
		if f == "year" && ver == 4 {
			id = "TDRC"
		}
		body := id3Text(ver, s)
		if id == "TXXX" {
			body = id3Named(ver, "MusicBrainz Album Type", s)
		}
		if err := add(id, [2]byte{}, body); err != nil {
			return err
		}
	}
	if e.Cover != nil {
		if err := add("APIC", [2]byte{}, slices.Concat([]byte("\x00image/jpeg\x00\x03\x00"), e.Cover)); err != nil {
			return err
		}
	}
	for _, f := range old {
		if !e.id3Goes(f) {
			if err := add(f.id, f.flags, f.body); err != nil {
				return err
			}
		}
	}
	// Room for a tagger to change things later without writing it all again.
	n := tag.Len() + 1024
	if was := int(audio) - 10; was >= tag.Len() && was <= n+64<<10 {
		n = was
	}
	if n >= 1<<28 {
		return ErrOdd
	}
	head := []byte{'I', 'D', '3', ver, 0, 0, 0, 0, 0, 0}
	putSynchsafe(head[6:], n)
	if _, err := w.Write(slices.Concat(head, tag.Bytes(), make([]byte, n-tag.Len()))); err != nil {
		return err
	}
	v1 := readAt(r, size-128, 128, size)
	if size-128 < audio || len(v1) < 128 || string(v1[:3]) != "TAG" {
		return copyRange(w, r, audio, size)
	}
	if err := copyRange(w, r, audio, size-128); err != nil {
		return err
	}
	_, err = w.Write(e.v1(v1))
	return err
}

func putSynchsafe(b []byte, n int) {
	b[0], b[1], b[2], b[3] = byte(n>>21&0x7F), byte(n>>14&0x7F), byte(n>>7&0x7F), byte(n&0x7F)
}

// v1 changes the short tag at the end of old MP3 files. What doesn't fit is
// cut: programs only look there when there is nothing better.
func (e *Edit) v1(old []byte) []byte {
	b := slices.Clone(old)
	for f, v := range e.Set {
		put := func(from, to int) {
			clear(b[from:to])
			for i, c := range []rune(v) {
				if from+i >= to {
					break
				}
				if c > 0xFF {
					c = '?'
				}
				b[from+i] = byte(c)
			}
		}
		switch f {
		case "title":
			put(3, 33)
		case "artist":
			put(33, 63)
		case "album":
			put(63, 93)
		case "year":
			put(93, 97)
		case "track":
			if n, _ := strconv.Atoi(v); b[125] == 0 {
				if n > 255 {
					n = 0
				}
				b[126] = byte(n)
			}
		case "genre":
			b[127] = 255
			for i, g := range genres {
				if strings.EqualFold(g, v) {
					b[127] = byte(i)
				}
			}
		}
	}
	return b
}

// ---- FLAC ----

type flacBlock struct {
	typ  byte
	body []byte
}

func flacBlocks(r io.ReaderAt, size int64) (out []flacBlock, audio int64, err error) {
	pos, all := int64(4), int64(0)
	for {
		h := readAt(r, pos, 4, size)
		if len(h) < 4 || len(out) >= 128 {
			return nil, 0, ErrOdd
		}
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		b := readAt(r, pos+4, n, size)
		if all += n; int64(len(b)) != n || all > 2*maxTagRead || h[0]&0x7F == 127 {
			return nil, 0, ErrOdd
		}
		out = append(out, flacBlock{h[0] & 0x7F, b})
		pos += 4 + n
		if h[0]&0x80 != 0 {
			break
		}
	}
	if s := readAt(r, pos, 2, size); out[0].typ != 0 || len(s) < 2 || s[0] != 0xFF || s[1]&0xFC != 0xF8 {
		return nil, 0, ErrOdd
	}
	return out, pos, nil
}

func (e *Edit) flacGoes(b flacBlock) bool {
	return b.typ == 6 && e.Cover != nil && len(b.body) > 4 && isFront(binary.BigEndian.Uint32(b.body))
}

func commentsOf(b []byte) (vendor []byte, out [][]byte, err error) {
	next := func() ([]byte, bool) {
		if len(b) < 4 {
			return nil, false
		}
		n := binary.LittleEndian.Uint32(b)
		if uint64(n) > uint64(len(b)-4) {
			return nil, false
		}
		v := b[4 : 4+n]
		b = b[4+n:]
		return v, true
	}
	vendor, ok := next()
	if !ok || len(b) < 4 {
		return nil, nil, ErrOdd
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if count > 10000 {
		return nil, nil, ErrOdd
	}
	for range count {
		kv, ok := next()
		if !ok {
			return nil, nil, ErrOdd
		}
		out = append(out, kv)
	}
	if !allZero(b) {
		return nil, nil, ErrOdd
	}
	return vendor, out, nil
}

func commentName(kv []byte) string {
	k, _, _ := bytes.Cut(kv, []byte("="))
	return string(k)
}

func (e *Edit) comments(old [][]byte, info *Info) (out [][]byte) {
	pairs := map[string]bool{} // "3/12"
	for _, kv := range old {
		name := commentName(kv)
		if !e.replaces("", name) {
			out = append(out, kv)
		} else if bytes.IndexByte(kv, '/') > 0 {
			pairs[strings.ToUpper(name)] = true
		}
	}
	for _, f := range writeOrder {
		if e.Set[f] == "" {
			continue
		}
		name := writes[f].named[0]
		for _, v := range valuesOf(f, e.Set[f]) {
			if f == "track" && pairs[name] {
				v = total(v, info.TrackTotal)
			}
			if f == "disc" && pairs[name] {
				v = total(v, info.DiscTotal)
			}
			out = append(out, []byte(name+"="+v))
		}
	}
	return out
}

func writeFLAC(w io.Writer, r io.ReaderAt, size int64, e Edit, info *Info) error {
	blocks, audio, err := flacBlocks(r, size)
	if err != nil {
		return err
	}
	vendor, comments, at := []byte("Browsy"), [][]byte(nil), -1
	for i, b := range blocks {
		if b.typ == 4 {
			if at >= 0 {
				return ErrOdd
			}
			at = i
			if vendor, comments, err = commentsOf(b.body); err != nil {
				return err
			}
		}
	}
	le := func(b []byte, n int) []byte { return binary.LittleEndian.AppendUint32(b, uint32(n)) }
	comments = e.comments(comments, info)
	body := append(le(nil, len(vendor)), vendor...)
	body = le(body, len(comments))
	for _, kv := range comments {
		body = append(le(body, len(kv)), kv...)
	}
	out := []flacBlock{}
	for i, b := range blocks {
		switch {
		case i == at:
			b.body = body
		case e.flacGoes(b):
			continue
		}
		out = append(out, b)
	}
	if at < 0 {
		out = slices.Insert(out, 1, flacBlock{4, body})
	}
	if e.Cover != nil {
		c, _, err := image.DecodeConfig(bytes.NewReader(e.Cover))
		if err != nil {
			return err
		}
		be := binary.BigEndian.AppendUint32
		p := append(be(be(nil, 3), 10), "image/jpeg"...)
		p = be(be(be(be(be(p, 0), uint32(c.Width)), uint32(c.Height)), 24), 0)
		p = append(be(p, uint32(len(e.Cover))), e.Cover...)
		// Before other pictures, after the text.
		i := slices.IndexFunc(out, func(b flacBlock) bool { return b.typ == 4 })
		if j := slices.IndexFunc(out, func(b flacBlock) bool { return b.typ == 6 }); j >= 0 && j < i {
			i = j - 1
		}
		out = slices.Insert(out, i+1, flacBlock{6, p})
	}
	if _, err := io.WriteString(w, "fLaC"); err != nil {
		return err
	}
	for i, b := range out {
		n := len(b.body)
		if n >= 1<<24 {
			return ErrOdd
		}
		h := []byte{b.typ, byte(n >> 16), byte(n >> 8), byte(n)}
		if i == len(out)-1 {
			h[0] |= 0x80
		}
		if _, err := w.Write(append(h, b.body...)); err != nil {
			return err
		}
	}
	return copyRange(w, r, audio, size)
}

// ---- MP4 ----

// atom is a box in memory: its type and what it has inside.
type atom struct {
	typ  string
	body []byte
}

func (a atom) bytes() []byte {
	b := make([]byte, 8, 8+len(a.body))
	binary.BigEndian.PutUint32(b, uint32(8+len(a.body)))
	copy(b[4:], a.typ)
	return append(b, a.body...)
}

func atomsBytes(as []atom) (out []byte) {
	for _, a := range as {
		out = append(out, a.bytes()...)
	}
	return out
}

// atoms splits b into boxes; end is what follows them, zeros in old files.
func atoms(b []byte) (out []atom, end []byte, err error) {
	for len(b) >= 8 {
		if len(out) >= maxBoxes {
			return nil, nil, ErrOdd
		}
		n, hdr := uint64(binary.BigEndian.Uint32(b)), uint64(8)
		switch n {
		case 0:
			if allZero(b) {
				return out, b, nil
			}
			n = uint64(len(b))
		case 1:
			if len(b) < 16 {
				return nil, nil, ErrOdd
			}
			n, hdr = binary.BigEndian.Uint64(b[8:]), 16
		}
		if n < hdr || n > uint64(len(b)) {
			return nil, nil, ErrOdd
		}
		out = append(out, atom{string(b[4:8]), b[hdr:n]})
		b = b[n:]
	}
	if !allZero(b) {
		return nil, nil, ErrOdd
	}
	return out, b, nil
}

// inside changes the first box of a type in b, or adds one.
func inside(b []byte, typ string, change func(body []byte, there bool) ([]byte, error)) ([]byte, error) {
	as, end, err := atoms(b)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(as, func(a atom) bool { return a.typ == typ })
	there := i >= 0
	if !there {
		as = append(as, atom{typ: typ})
		i = len(as) - 1
	}
	if as[i].body, err = change(as[i].body, there); err != nil {
		return nil, err
	}
	return append(atomsBytes(as), end...), nil
}

// moovOf finds the box with the tags, and refuses files in which other
// boxes would have to change with it.
func moovOf(r io.ReaderAt, size int64) (start, end int64, body []byte, err error) {
	pos := int64(0)
	for _, b := range boxes(r, 0, size, size) {
		switch b.typ {
		case "moof", "sidx", "mfra", "ssix", "meta":
			return 0, 0, nil, ErrOdd
		case "moov":
			if end != 0 {
				return 0, 0, nil, ErrOdd
			}
			start, end = pos, b.end
			if b.end-b.start > maxTagRead {
				return 0, 0, nil, ErrOdd
			}
			if body = readAt(r, b.start, b.end-b.start, size); int64(len(body)) != b.end-b.start {
				return 0, 0, nil, io.ErrUnexpectedEOF
			}
		}
		pos = b.end
	}
	if end == 0 {
		return 0, 0, nil, ErrOdd
	}
	return start, end, body, nil
}

// eachChunk goes through where every piece of audio is in the file, and
// lets it be changed.
func eachChunk(moov []byte, do func(at uint64) (uint64, error)) error {
	var walk func(b []byte, depth int) error
	walk = func(b []byte, depth int) error {
		if depth > deepest {
			return ErrOdd
		}
		as, _, err := atoms(b)
		if err != nil {
			return err
		}
		for _, a := range as {
			switch a.typ {
			case "mvex":
				return ErrOdd
			case "trak", "mdia", "minf", "stbl":
				if err := walk(a.body, depth+1); err != nil {
					return err
				}
			case "stco", "co64":
				if len(a.body) < 8 {
					return ErrOdd
				}
				long := 4
				if a.typ == "co64" {
					long = 8
				}
				n, list := uint64(binary.BigEndian.Uint32(a.body[4:])), a.body[8:]
				if n*uint64(long) > uint64(len(list)) {
					return ErrOdd
				}
				for i := range int(n) {
					x := list[i*long:]
					if long == 8 {
						at, err := do(binary.BigEndian.Uint64(x))
						if err != nil {
							return err
						}
						binary.BigEndian.PutUint64(x, at)
						continue
					}
					at, err := do(uint64(binary.BigEndian.Uint32(x)))
					if err != nil {
						return err
					}
					if at > math.MaxUint32 {
						return ErrOdd
					}
					binary.BigEndian.PutUint32(x, uint32(at))
				}
			}
		}
		return nil
	}
	return walk(moov, 0)
}

// metaStart: meta has 4 bytes of version in MP4 files, but not in QuickTime ones.
func metaStart(b []byte) int {
	if len(b) >= 8 && string(b[4:8]) == "hdlr" {
		return 0
	}
	return min(4, len(b))
}

func mp4Data(kind uint32, v []byte) atom {
	return atom{"data", append(binary.BigEndian.AppendUint32(nil, kind), append(make([]byte, 4), v...)...)}
}

func mp4Named(a atom) string {
	if a.typ != "----" {
		return ""
	}
	as, _, _ := atoms(a.body)
	for _, x := range as {
		if x.typ == "name" && len(x.body) > 4 {
			return string(x.body[4:])
		}
	}
	return ""
}

func (e *Edit) mp4Goes(a atom) bool {
	if a.typ == "covr" {
		return e.Cover != nil
	}
	if a.typ == "----" {
		return e.replaces("", mp4Named(a))
	}
	return e.replaces(a.typ, "")
}

func (e *Edit) ilst(b []byte, info *Info) ([]byte, error) {
	old, end, err := atoms(b)
	if err != nil {
		return nil, err
	}
	var as []atom
	for _, a := range old {
		if !e.mp4Goes(a) {
			as = append(as, a)
		}
	}
	pair := func(v string, of, end int) []byte {
		n, _ := strconv.Atoi(v)
		b := binary.BigEndian.AppendUint16([]byte{0, 0}, uint16(n))
		return append(binary.BigEndian.AppendUint16(b, uint16(min(of, math.MaxUint16))), make([]byte, end)...)
	}
	for _, f := range writeOrder {
		v := e.Set[f]
		if v == "" {
			continue
		}
		d := mp4Data(1, []byte(strings.Join(valuesOf(f, v), "; ")))
		switch f {
		case "track":
			d = mp4Data(0, pair(v, info.TrackTotal, 2))
		case "disc":
			d = mp4Data(0, pair(v, info.DiscTotal, 0))
		case "bpm": // a whole number, here
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || !(n > 0 && n < math.MaxUint16) {
				return nil, ErrOdd
			}
			d = mp4Data(21, binary.BigEndian.AppendUint16(nil, uint16(math.Round(n))))
		case "kind":
			as = append(as, atom{"----", slices.Concat(atom{"mean", []byte("\x00\x00\x00\x00com.apple.iTunes")}.bytes(), atom{"name", []byte("\x00\x00\x00\x00MusicBrainz Album Type")}.bytes(), d.bytes())})
			continue
		}
		as = append(as, atom{writes[f].mp4[0], d.bytes()})
	}
	if e.Cover != nil {
		as = append(as, atom{"covr", mp4Data(13, e.Cover).bytes()})
	}
	return append(atomsBytes(as), end...), nil
}

func writeMP4(w io.Writer, r io.ReaderAt, size int64, e Edit, info *Info) error {
	start, end, moov, err := moovOf(r, size)
	if err != nil {
		return err
	}
	now, err := inside(moov, "udta", func(udta []byte, _ bool) ([]byte, error) {
		return inside(udta, "meta", func(meta []byte, there bool) ([]byte, error) {
			if !there {
				meta = append(make([]byte, 4), atom{"hdlr", []byte("\x00\x00\x00\x00\x00\x00\x00\x00mdirappl\x00\x00\x00\x00\x00\x00\x00\x00\x00")}.bytes()...)
			}
			at := metaStart(meta)
			as, _, err := atoms(meta[at:])
			if err != nil {
				return nil, err
			}
			for _, a := range as {
				if a.typ == "hdlr" && (len(a.body) < 12 || string(a.body[8:12]) != "mdir") {
					return nil, ErrOdd // not iTunes' tags
				}
			}
			rest, err := inside(meta[at:], "ilst", func(b []byte, _ bool) ([]byte, error) { return e.ilst(b, info) })
			return slices.Concat(meta[:at], rest), err
		})
	})
	if err != nil {
		return err
	}
	if int64(len(now)) > 2*maxTagRead {
		return ErrOdd
	}
	// What comes after it moves.
	by := int64(len(now)) + 8 - (end - start)
	if err := eachChunk(now, func(at uint64) (uint64, error) {
		switch {
		case at < uint64(start):
			return at, nil
		case at < uint64(end) || at > uint64(size):
			return 0, ErrOdd
		}
		return uint64(int64(at) + by), nil
	}); err != nil {
		return err
	}
	if err := copyRange(w, r, 0, start); err != nil {
		return err
	}
	if _, err := w.Write(atom{"moov", now}.bytes()); err != nil {
		return err
	}
	return copyRange(w, r, end, size)
}
