// Package chapters reads the chapters of films and audiobooks: from MP4,
// M4A, M4B and MOV files (a QuickTime chapter track, or Nero's "chpl" list)
// and from Matroska and WebM files (the Chapters element), with nothing but
// the standard library, and reads only the parts it needs.
//
// Files are read defensively: every offset is checked, loops are bounded,
// and a broken or hostile file gives an error or fewer chapters, never a
// panic or a long read.
package chapters

import (
	"errors"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Chapter is one chapter; times are in seconds from the start.
type Chapter struct {
	Start float64 `json:"start"`
	End   float64 `json:"end,omitempty"`
	Title string  `json:"title"`
}

// Info is what a file says about its chapters.
type Info struct {
	Duration float64   `json:"duration,omitempty"` // seconds, when the file says
	Chapters []Chapter `json:"chapters"`
}

var ErrNone = errors.New("not a file Browsy can read chapters from")

const (
	maxChapters = 1000
	maxTitle    = 512 // bytes
)

// Read reads the chapters of r, a file of the given size. A file of a
// known kind without chapters gives an Info with none.
func Read(r io.ReaderAt, size int64) (*Info, error) {
	head := make([]byte, 12)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	var info *Info
	var err error
	switch {
	case len(head) >= 8 && isMP4Box(string(head[4:8])):
		info, err = readMP4(r, size)
	case len(head) >= 4 && string(head[:4]) == "\x1a\x45\xdf\xa3":
		info, err = readMKV(r, size)
	default:
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	info.Chapters = tidy(info.Chapters, info.Duration)
	return info, nil
}

func isMP4Box(t string) bool {
	switch t {
	case "ftyp", "moov", "mdat", "free", "skip", "wide", "pnot":
		return true
	}
	return false
}

// tidy sorts chapters, drops those past the end or at the same time as
// another, sets their ends and gives untitled ones a name.
func tidy(cs []Chapter, duration float64) []Chapter {
	sort.SliceStable(cs, func(i, j int) bool { return cs[i].Start < cs[j].Start })
	out := []Chapter{}
	for _, c := range cs {
		if c.Start < 0 || c.Start != c.Start || (duration > 0 && c.Start >= duration) {
			continue
		}
		if len(out) > 0 && c.Start-out[len(out)-1].Start < 0.001 {
			continue
		}
		c.Title = cleanTitle(c.Title)
		out = append(out, c)
		if len(out) == maxChapters {
			break
		}
	}
	for i := range out {
		next := duration
		if i+1 < len(out) {
			next = out[i+1].Start
		}
		if next > out[i].Start && (out[i].End <= out[i].Start || out[i].End > next) {
			out[i].End = next
		}
		if out[i].End <= out[i].Start {
			out[i].End = 0
		}
		if out[i].Title == "" {
			out[i].Title = "Chapter " + strconv.Itoa(i+1)
		}
	}
	return out
}

func cleanTitle(s string) string {
	if len(s) > maxTitle {
		s = s[:maxTitle]
	}
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// readAt reads n bytes at off, or fewer at the end of the file.
func readAt(r io.ReaderAt, off, n, size int64) []byte {
	if off < 0 || off >= size || n <= 0 {
		return nil
	}
	if off+n > size {
		n = size - off
	}
	b := make([]byte, n)
	m, _ := r.ReadAt(b, off)
	return b[:m]
}
