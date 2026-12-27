package mediatags

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Same looks at what Write made: the new file must say what was asked for,
// and be the old one in all else. The audio is compared to its last byte.
func Same(old io.ReaderAt, oldSize int64, now io.ReaderAt, nowSize int64, e Edit) error {
	was, wasTags, wasPictures, err := All(old, oldSize)
	if err != nil {
		return err
	}
	is, isTags, isPictures, err := All(now, nowSize)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDiffers, err)
	}
	kind := kindOf(old, oldSize, was)
	if kind != kindOf(now, nowSize, is) {
		return fmt.Errorf("%w: another kind of file", ErrDiffers)
	}
	switch kind {
	case "mp3":
		err = sameMP3(old, oldSize, now, nowSize, &e)
	case "flac":
		err = sameFLAC(old, oldSize, now, nowSize, &e)
	case "mp4":
		err = sameMP4(old, oldSize, now, nowSize)
	default:
		return ErrKind
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDiffers, err)
	}

	// Every tag that wasn't to change, by name and value.
	rest := func(tags []Tag) (out []string) {
		for _, t := range tags {
			if !e.shown(t.Name) {
				out = append(out, longName(t.Name)+"="+t.Value)
			}
		}
		slices.Sort(out)
		return out
	}
	if a, b := rest(wasTags), rest(isTags); !slices.Equal(a, b) {
		return fmt.Errorf("%w: other tags changed", ErrDiffers)
	}
	others := func(ps []Picture) (out []Picture) {
		for _, p := range ps {
			if e.Cover == nil || kind != "mp4" && p.Kind != pictureKinds[3] && p.Kind != pictureKinds[0] {
				out = append(out, p)
			}
		}
		return out
	}
	if !slices.Equal(others(wasPictures), others(isPictures)) {
		return fmt.Errorf("%w: other pictures changed", ErrDiffers)
	}
	if e.Cover != nil && (len(isPictures) == 0 || isPictures[0].Size != int64(len(e.Cover)) || !is.Picture) {
		return fmt.Errorf("%w: the cover", ErrDiffers)
	}

	// What it says, read as the library reads it.
	want := *was
	for f, v := range e.Set {
		switch f {
		case "title":
			want.Title = v
		case "artist":
			want.Artist = v
		case "album":
			want.Album = v
		case "albumArtist":
			want.AlbumArtist = v
		case "genre":
			want.Genre = v
		case "year":
			want.Year = v
		case "kind":
			want.ReleaseType = v
		case "track":
			want.Track, _ = strconv.Atoi(v)
			if v == "" {
				want.TrackTotal = is.TrackTotal
			}
		case "disc":
			want.Disc, _ = strconv.Atoi(v)
			if v == "" {
				want.DiscTotal = is.DiscTotal
			}
		case "bpm":
			want.BPM, _ = strconv.ParseFloat(v, 64)
			if kind == "mp4" {
				want.BPM = math.Round(want.BPM)
			}
		}
	}
	got := *is
	if math.Abs(got.Duration-want.Duration) > 0.001 {
		return fmt.Errorf("%w: it is longer or shorter", ErrDiffers)
	}
	got.Duration, got.Bitrate, got.all = want.Duration, want.Bitrate, want.all // the rate may be a sum from the file's size
	got.PictureSize = want.PictureSize                                         // looked at above; this one counts what goes before it
	if e.Cover != nil {
		got.Picture = want.Picture
	}
	if !reflect.DeepEqual(got, want) {
		a, b := reflect.ValueOf(got), reflect.ValueOf(want)
		for i := range a.NumField() {
			if a.Type().Field(i).IsExported() && !reflect.DeepEqual(a.Field(i).Interface(), b.Field(i).Interface()) {
				return fmt.Errorf("%w: %s is %v, not %v", ErrDiffers, a.Type().Field(i).Name, a.Field(i), b.Field(i))
			}
		}
	}
	return nil
}

// longName writes the names of ID3v2.2 as later ones do.
func longName(name string) string {
	id, more, some := strings.Cut(name, " ")
	if x, ok := id3Old[id]; ok {
		id = x
	} else if id == "TXX" || id == "WXX" {
		id += "X"
	}
	if some {
		return id + " " + more
	}
	return id
}

// shown tells whether a tag, named as All does, is one of those that change.
func (e *Edit) shown(name string) bool {
	name = longName(name)
	if v1, ok := strings.CutPrefix(name, "ID3v1 "); ok {
		for f := range e.Set {
			if writes[f].v1 == v1 {
				return true
			}
		}
		return false
	}
	if n, ok := strings.CutPrefix(name, "TXXX "); ok {
		return e.replaces("", n)
	}
	return e.replaces(strings.ReplaceAll(name, "©", "\xa9"), "") || e.replaces("", name)
}

func sameBytes(a io.ReaderAt, aFrom, aTo int64, b io.ReaderAt, bFrom, bTo int64) error {
	if aTo-aFrom != bTo-bFrom {
		return fmt.Errorf("the audio has %d bytes, not %d", bTo-bFrom, aTo-aFrom)
	}
	x, y := make([]byte, 1<<20), make([]byte, 1<<20)
	for n := aTo - aFrom; n > 0; {
		m := min(n, int64(len(x)))
		if _, err := a.ReadAt(x[:m], aFrom); err != nil && err != io.EOF {
			return err
		}
		if _, err := b.ReadAt(y[:m], bFrom); err != nil && err != io.EOF {
			return err
		}
		if !bytes.Equal(x[:m], y[:m]) {
			return fmt.Errorf("the audio isn't the same")
		}
		n, aFrom, bFrom = n-m, aFrom+m, bFrom+m
	}
	return nil
}

func sameMP3(old io.ReaderAt, oldSize int64, now io.ReaderAt, nowSize int64, e *Edit) error {
	ver, a, aAt, err := id3Frames(old, oldSize)
	if err != nil {
		return err
	}
	_, b, bAt, err := id3Frames(now, nowSize)
	if err != nil {
		return err
	}
	goes := func(f id3Frame) bool { return e.id3Goes(f) }
	a, b = slices.DeleteFunc(a, goes), slices.DeleteFunc(b, goes)
	if !slices.EqualFunc(a, b, func(x, y id3Frame) bool {
		return x.id == y.id && x.flags == y.flags && bytes.Equal(x.body, y.body)
	}) {
		return fmt.Errorf("other tags (ID3v2.%d) changed", ver)
	}
	end := func(r io.ReaderAt, size, at int64) int64 {
		if t := readAt(r, size-128, 3, size); size-128 >= at && string(t) == "TAG" {
			return size - 128
		}
		return size
	}
	return sameBytes(old, aAt, end(old, oldSize, aAt), now, bAt, end(now, nowSize, bAt))
}

func sameFLAC(old io.ReaderAt, oldSize int64, now io.ReaderAt, nowSize int64, e *Edit) error {
	a, aAt, err := flacBlocks(old, oldSize)
	if err != nil {
		return err
	}
	b, bAt, err := flacBlocks(now, nowSize)
	if err != nil {
		return err
	}
	text := func(bs []flacBlock) (out [][]byte, err error) {
		for _, x := range bs {
			if x.typ == 4 {
				var vendor []byte
				if vendor, out, err = commentsOf(x.body); err != nil {
					return nil, err
				}
				out = slices.DeleteFunc(out, func(kv []byte) bool { return e.replaces("", commentName(kv)) })
				_ = vendor
			}
		}
		return out, nil
	}
	x, err := text(a)
	if err != nil {
		return err
	}
	y, err := text(b)
	if err != nil {
		return err
	}
	if !slices.EqualFunc(x, y, bytes.Equal) {
		return fmt.Errorf("other tags changed")
	}
	goes := func(x flacBlock) bool { return x.typ == 4 || e.flacGoes(x) }
	if !slices.EqualFunc(slices.DeleteFunc(a, goes), slices.DeleteFunc(b, goes), func(x, y flacBlock) bool { return x.typ == y.typ && bytes.Equal(x.body, y.body) }) {
		return fmt.Errorf("other parts changed")
	}
	return sameBytes(old, aAt, oldSize, now, bAt, nowSize)
}

func sameMP4(old io.ReaderAt, oldSize int64, now io.ReaderAt, nowSize int64) error {
	aFrom, aTo, a, err := moovOf(old, oldSize)
	if err != nil {
		return err
	}
	bFrom, bTo, b, err := moovOf(now, nowSize)
	if err != nil {
		return err
	}
	// All around the box with the tags.
	if err := sameBytes(old, 0, aFrom, now, 0, bFrom); err != nil {
		return err
	}
	if err := sameBytes(old, aTo, oldSize, now, bTo, nowSize); err != nil {
		return err
	}
	// Every piece of audio is where the file says: the same bytes are there.
	places := func(moov []byte) (out []int64, err error) {
		err = eachChunk(moov, func(at uint64) (uint64, error) {
			out = append(out, int64(at))
			return at, nil
		})
		return out, err
	}
	x, err := places(a)
	if err != nil {
		return err
	}
	y, err := places(b)
	if err != nil {
		return err
	}
	if len(x) != len(y) {
		return fmt.Errorf("pieces of audio are missing")
	}
	for i := range x {
		n := min(64, oldSize-x[i])
		if n < 1 || y[i] < 0 || !bytes.Equal(readAt(old, x[i], n, oldSize), readAt(now, y[i], n, nowSize)) {
			return fmt.Errorf("the audio isn't where it should be")
		}
	}
	// And the rest of that box.
	k, err := mp4Bones(a)
	if err != nil {
		return err
	}
	l, err := mp4Bones(b)
	if err != nil {
		return err
	}
	if !slices.Equal(k, l) {
		return fmt.Errorf("other parts changed")
	}
	return nil
}

// deepest is how far inside one another boxes may be: a real file has five.
const deepest = 10

// mp4Bones lists what is in moov but the tags and the places of the audio.
func mp4Bones(moov []byte) (out []string, err error) {
	var walk func(path string, b []byte) error
	walk = func(path string, b []byte) error {
		if strings.Count(path, "/") > deepest {
			return ErrOdd
		}
		as, _, err := atoms(b)
		if err != nil {
			return err
		}
		for _, a := range as {
			p := path + "/" + a.typ
			switch a.typ {
			case "trak", "mdia", "minf", "stbl":
				err = walk(p, a.body)
			case "udta":
				if path != "" { // a track's own
					out = append(out, p+"="+string(a.body))
					break
				}
				err = walk(p, a.body)
			case "meta":
				if path != "/udta" {
					out = append(out, p+"="+string(a.body))
					break
				}
				err = walk(p, a.body[metaStart(a.body):])
			case "ilst", "hdlr":
				if path != "/udta/meta" {
					out = append(out, p+"="+string(a.body))
				}
			case "stco", "co64":
				out = append(out, p+"="+string(a.body[:min(8, len(a.body))]))
			default:
				out = append(out, p+"="+string(a.body))
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	err = walk("", moov)
	return out, err
}
