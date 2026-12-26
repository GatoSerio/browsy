package mediatags

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/jpeg" // to tell how big pictures are
	_ "image/png"
	"io"
	"strings"
)

// Tag is one thing a file says, as it says it.
type Tag struct {
	Name  string `json:"name"`            // as in the file: "TIT2", "ALBUMARTIST", "©nam"
	Label string `json:"label,omitempty"` // what that is, for names only programs know
	Value string `json:"value"`
}

// Picture is a picture inside a file.
type Picture struct {
	Kind   string `json:"kind"` // "Front cover"
	Type   string `json:"type,omitempty"`
	About  string `json:"about,omitempty"`
	Size   int64  `json:"size"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

const (
	maxTags  = 2000
	maxValue = 100_000 // characters
)

type everything struct {
	tags     []Tag
	pictures []Picture
}

// All is Read with every tag and picture the file has, also those Browsy
// makes nothing of.
func All(r io.ReaderAt, size int64) (*Info, []Tag, []Picture, error) {
	info := &Info{all: &everything{tags: []Tag{}, pictures: []Picture{}}}
	if err := read(r, size, info); err != nil {
		return nil, nil, nil, err
	}
	return info, info.all.tags, info.all.pictures, nil
}

// note keeps a tag, if all of them are wanted.
func (info *Info) note(name, label, value string) {
	if info.all == nil || len(info.all.tags) >= maxTags {
		return
	}
	value = strings.TrimSpace(strings.ReplaceAll(value, "\x00", ""))
	if r := []rune(value); len(r) > maxValue {
		value = string(r[:maxValue]) + "…"
	}
	if value != "" {
		info.all.tags = append(info.all.tags, Tag{validUTF8([]byte(name)), label, value})
	}
}

func (info *Info) notePicture(p Picture, start io.Reader) {
	if info.all == nil || len(info.all.pictures) >= 100 {
		return
	}
	if start != nil {
		if c, format, err := image.DecodeConfig(start); err == nil {
			p.Width, p.Height, p.Type = c.Width, c.Height, "image/"+format
		}
	}
	info.all.pictures = append(info.all.pictures, p)
}

func bytesLong(n int64) string { return fmt.Sprintf("(%d bytes)", n) }

// ---- ID3 ----

var id3Labels = map[string]string{
	"TIT1": "Grouping", "TIT2": "Title", "TIT3": "Subtitle", "TPE1": "Artist", "TPE2": "Album artist", "TPE3": "Conductor", "TPE4": "Remixed by",
	"TALB": "Album", "TRCK": "Track", "TPOS": "Disc", "TYER": "Year", "TDRC": "Recorded", "TDRL": "Released", "TDOR": "First released", "TORY": "First released",
	"TDAT": "Date", "TCON": "Genre", "TCOM": "Composer", "TEXT": "Lyrics by", "TOLY": "First lyrics by", "TOPE": "First artist", "TOAL": "First album",
	"TBPM": "BPM", "TKEY": "Key", "TMOO": "Mood", "TLAN": "Language", "TLEN": "Length in ms", "TSRC": "ISRC", "TPUB": "Label", "TCOP": "Copyright", "TPRO": "Produced",
	"TENC": "Encoded by", "TSSE": "Encoder", "TDEN": "Encoded", "TDTG": "Tagged", "TCMP": "Compilation", "TMED": "Medium", "TSST": "Disc title",
	"TSOP": "Artist, for sorting", "TSOA": "Album, for sorting", "TSOT": "Title, for sorting", "TSO2": "Album artist, for sorting", "TSOC": "Composer, for sorting",
	"TIPL": "People involved", "IPLS": "People involved", "TMCL": "Musicians", "MVNM": "Movement", "MVIN": "Movement number", "TFLT": "File type", "TOFN": "First file name",
	"COMM": "Comment", "USLT": "Lyrics", "SYLT": "Lyrics with times", "UFID": "Identifier", "POPM": "Rating", "PCNT": "Plays", "PRIV": "Private", "MCDI": "CD identifier", "GEOB": "Attached file", "CHAP": "Chapter", "CTOC": "Chapters",
}

// The three-letter names of ID3v2.2.
var id3Old = map[string]string{
	"TT1": "TIT1", "TT2": "TIT2", "TT3": "TIT3", "TP1": "TPE1", "TP2": "TPE2", "TP3": "TPE3", "TP4": "TPE4", "TAL": "TALB", "TRK": "TRCK", "TPA": "TPOS",
	"TYE": "TYER", "TOR": "TORY", "TDA": "TDAT", "TCO": "TCON", "TCM": "TCOM", "TXT": "TEXT", "TBP": "TBPM", "TKE": "TKEY", "TLA": "TLAN", "TLE": "TLEN",
	"TRC": "TSRC", "TPB": "TPUB", "TCR": "TCOP", "TEN": "TENC", "TSS": "TSSE", "TCP": "TCMP", "TMT": "TMED", "COM": "COMM", "ULT": "USLT", "UFI": "UFID", "POP": "POPM", "CNT": "PCNT", "MCI": "MCDI", "GEO": "GEOB", "IPL": "IPLS",
}

func (info *Info) noteID3(id string, data []byte) {
	if info.all == nil || len(data) == 0 {
		return
	}
	long := id
	if x, ok := id3Old[id]; ok {
		long = x
	}
	label := id3Labels[long]
	text := func(b []byte, enc byte) string { return strings.Join(splitValues(decodeID3(b, enc)), "; ") }
	switch {
	case id == "TXXX" || id == "TXX" || id == "WXXX" || id == "WXX":
		name, v := splitTerminated(data[1:], data[0])
		value := ""
		if id[0] == 'W' {
			value = latin1(v)
		} else {
			value = text(v, data[0])
		}
		info.note(id+" "+text(name, data[0]), "", value)
	case long == "COMM" || long == "USLT":
		if len(data) < 4 {
			return
		}
		about, v := splitTerminated(data[4:], data[0])
		name := id
		if s := text(about, data[0]); s != "" {
			name += " " + s
		}
		if lang := strings.Trim(latin1(data[1:4]), "\x00 "); lang != "" && lang != "XXX" {
			label += " (" + lang + ")"
		}
		info.note(name, label, decodeID3(v, data[0]))
	case long == "UFID" || long == "PRIV":
		owner, v, _ := bytes.Cut(data, []byte{0})
		value := bytesLong(int64(len(v)))
		if printable(v) {
			value = string(v)
		}
		info.note(id+" "+latin1(owner), label, value)
	case long == "POPM":
		who, v, _ := bytes.Cut(data, []byte{0})
		if len(v) > 0 {
			info.note(strings.TrimSpace(id+" "+latin1(who)), label, fmt.Sprintf("%d of 255", v[0]))
		}
	case id[0] == 'T' || long == "IPLS" || long == "MVNM" || long == "MVIN":
		v := text(data[1:], data[0])
		if long == "TCON" {
			v = genre(v)
		}
		info.note(id, label, v)
	case id[0] == 'W':
		info.note(id, label, latin1(data))
	default:
		info.note(id, label, bytesLong(int64(len(data))))
	}
}

func printable(b []byte) bool {
	for _, c := range b {
		if c < ' ' || c > '~' {
			return false
		}
	}
	return len(b) > 0
}

var pictureKinds = strings.Split("Other|Icon|Other icon|Front cover|Back cover|Leaflet|Disc|Lead artist|Artist|Conductor|Band|Composer|Lyricist|Recording location|During recording|During performance|From a film|A bright coloured fish|Illustration|Band logo|Publisher logo", "|")

func pictureKind(n uint32) string {
	if int64(n) < int64(len(pictureKinds)) {
		return pictureKinds[n]
	}
	return pictureKinds[0]
}

// noteAPIC reads what goes before a picture: encoding, type, kind and words.
func (info *Info) noteAPIC(r io.ReaderAt, start, n, end int64, old bool) {
	if info.all == nil {
		return
	}
	b := readAt(r, start, min(n, 4096), end)
	if len(b) < 6 {
		return
	}
	enc, rest := b[0], b[1:]
	typ := ""
	if old { // three letters
		typ, rest = "image/"+strings.ToLower(latin1(rest[:3])), rest[3:]
	} else {
		m, after, ok := bytes.Cut(rest, []byte{0})
		if !ok || len(after) < 2 {
			return
		}
		typ, rest = latin1(m), after
	}
	p := Picture{Kind: pictureKind(uint32(rest[0])), Type: typ}
	about, data := splitTerminated(rest[1:], enc)
	p.About = strings.TrimSpace(decodeID3(about, enc))
	before := int64(len(b) - len(data))
	p.Size = n - before
	info.notePicture(p, io.NewSectionReader(r, start+before, max(p.Size, 0)))
}

// ---- FLAC, Vorbis and Opus ----

// noteFLACPicture reads what goes before a picture; b is the start of the block.
func (info *Info) noteFLACPicture(b []byte, start io.ReaderAt) {
	if info.all == nil {
		return
	}
	at := 0
	u32 := func() uint32 {
		if at+4 > len(b) {
			at = len(b) + 1
			return 0
		}
		n := binary.BigEndian.Uint32(b[at:])
		at += 4
		return n
	}
	text := func() string {
		n := int64(u32())
		if int64(at)+n > int64(len(b)) {
			at = len(b) + 1
			return ""
		}
		s := string(b[at : at+int(n)])
		at += int(n)
		return strings.TrimSpace(validUTF8([]byte(s)))
	}
	p := Picture{Kind: pictureKind(u32())}
	p.Type, p.About = text(), text()
	w, h := u32(), u32()
	u32() // colours
	u32()
	p.Size = int64(u32())
	if at > len(b) {
		return
	}
	if w < 1<<16 && h < 1<<16 {
		p.Width, p.Height = int(w), int(h)
	}
	if start == nil {
		info.notePicture(p, nil)
		return
	}
	info.notePicture(p, io.NewSectionReader(start, int64(at), p.Size))
}

func (info *Info) noteVorbis(kv []byte) {
	if info.all == nil {
		return
	}
	k, v, ok := bytes.Cut(kv, []byte("="))
	if !ok {
		return
	}
	switch strings.ToUpper(string(k)) {
	case "METADATA_BLOCK_PICTURE":
		if b, err := base64.StdEncoding.DecodeString(string(v)); err == nil {
			info.noteFLACPicture(b, bytes.NewReader(b))
		}
	case "COVERART":
		info.notePicture(Picture{Kind: "Front cover", Size: int64(len(v)) * 3 / 4}, base64.NewDecoder(base64.StdEncoding, bytes.NewReader(v)))
	default:
		info.note(string(k), "", validUTF8(v))
	}
}

// ---- MP4 ----

var mp4Labels = map[string]string{
	"\xa9nam": "Title", "\xa9ART": "Artist", "aART": "Album artist", "\xa9alb": "Album", "\xa9wrt": "Composer", "\xa9gen": "Genre", "gnre": "Genre", "\xa9day": "Date", "trkn": "Track", "disk": "Disc",
	"\xa9cmt": "Comment", "\xa9lyr": "Lyrics", "tmpo": "BPM", "cpil": "Compilation", "\xa9too": "Encoder", "cprt": "Copyright", "\xa9grp": "Grouping", "desc": "Description", "ldes": "Long description",
	"sonm": "Title, for sorting", "soar": "Artist, for sorting", "soaa": "Album artist, for sorting", "soal": "Album, for sorting", "soco": "Composer, for sorting", "pgap": "No gap", "rtng": "Explicit", "stik": "Kind", "purd": "Bought", "apID": "Bought by", "cnID": "iTunes song", "atID": "iTunes artist", "plID": "iTunes album", "geID": "iTunes genre", "sfID": "iTunes country",
}

func (info *Info) noteMP4(r io.ReaderAt, item box, size int64) {
	if info.all == nil {
		return
	}
	name, label := validUTF8([]byte(strings.ReplaceAll(item.typ, "\xa9", "©"))), mp4Labels[item.typ]
	var values []string
	for _, b := range boxes(r, item.start, item.end, size) {
		n := b.end - b.start
		if b.typ == "name" && n > 4 && n < 1000 {
			name = validUTF8(readAt(r, b.start+4, n-4, size))
		}
		if b.typ != "data" || n < 8 {
			continue
		}
		if item.typ == "covr" {
			info.notePicture(Picture{Kind: "Front cover", Size: n - 8}, io.NewSectionReader(r, b.start+8, n-8))
			continue
		}
		if n > maxField {
			values = append(values, bytesLong(n-8))
			continue
		}
		d := readAt(r, b.start, n, size)
		if len(d) < 8 {
			continue
		}
		v := d[8:]
		kind := binary.BigEndian.Uint32(d) & 0xFFFFFF
		switch {
		case (item.typ == "trkn" || item.typ == "disk") && len(v) >= 6:
			values = append(values, fmt.Sprintf("%d/%d", binary.BigEndian.Uint16(v[2:]), binary.BigEndian.Uint16(v[4:])))
		case item.typ == "gnre" && len(v) >= 2:
			values = append(values, genre(fmt.Sprint(int(binary.BigEndian.Uint16(v))-1)))
		case kind == 1:
			values = append(values, validUTF8(v))
		case len(v) > 0 && len(v) <= 8 && (kind == 21 || kind == 22 || kind == 0):
			var x uint64
			for _, c := range v {
				x = x<<8 | uint64(c)
			}
			values = append(values, fmt.Sprint(x))
		default:
			values = append(values, bytesLong(int64(len(v))))
		}
	}
	info.note(name, label, strings.Join(values, "; "))
}

// ---- WAV ----

var wavLabels = map[string]string{"INAM": "Title", "IART": "Artist", "IPRD": "Album", "ICRD": "Date", "IGNR": "Genre", "ITRK": "Track", "IPRT": "Track", "ICMT": "Comment", "ISFT": "Encoder", "ICOP": "Copyright", "IENG": "Engineer", "ILNG": "Language"}
