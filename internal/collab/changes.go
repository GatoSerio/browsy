// Package collab keeps a text that several editors change at once, in the
// way CodeMirror's collab extension expects from its central authority:
// changes are taken in order, each against the latest version, and every
// editor catches up from the list of changes.
//
// Positions and lengths count UTF-16 code units, as JavaScript strings do,
// so the text is kept as []uint16.
package collab

import (
	"encoding/json"
	"errors"
	"unicode/utf16"
)

// Changes is a CodeMirror ChangeSet, from its JSON form: each section
// either keeps len units of the old text or replaces them with ins.
type Changes []section

type section struct {
	len     int
	replace bool
	ins     []uint16
}

var errBadChanges = errors.New("invalid changes")

// ParseChanges reads ChangeSet.toJSON(): a number keeps that many units,
// [n] deletes n, and [n, "line", "line"...] replaces n with the lines,
// joined with newlines.
func ParseChanges(raw json.RawMessage) (Changes, error) {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, errBadChanges
	}
	out := make(Changes, 0, len(parts))
	for _, p := range parts {
		var n int
		if json.Unmarshal(p, &n) == nil {
			if n < 0 {
				return nil, errBadChanges
			}
			out = append(out, section{len: n})
			continue
		}
		var arr []json.RawMessage
		if json.Unmarshal(p, &arr) != nil || len(arr) == 0 || json.Unmarshal(arr[0], &n) != nil || n < 0 {
			return nil, errBadChanges
		}
		s := section{len: n, replace: true}
		for i, l := range arr[1:] {
			var line string
			if json.Unmarshal(l, &line) != nil {
				return nil, errBadChanges
			}
			if i > 0 {
				s.ins = append(s.ins, '\n')
			}
			s.ins = append(s.ins, utf16.Encode([]rune(line))...)
		}
		out = append(out, s)
	}
	return out, nil
}

// LenBefore is the length of the text the changes apply to.
func (c Changes) LenBefore() int {
	n := 0
	for _, s := range c {
		n += s.len
	}
	return n
}

// Apply returns the changed text. The changes must cover all of it.
func (c Changes) Apply(doc []uint16) ([]uint16, error) {
	if c.LenBefore() != len(doc) {
		return nil, errBadChanges
	}
	out := make([]uint16, 0, len(doc))
	pos := 0
	for _, s := range c {
		if s.replace {
			out = append(out, s.ins...)
		} else {
			out = append(out, doc[pos:pos+s.len]...)
		}
		pos += s.len
	}
	return out, nil
}

// MapPos moves a position in the old text to the new one. Where text is
// inserted or replaced right at pos, assoc < 0 keeps it before the new
// text and assoc > 0 puts it after.
func (c Changes) MapPos(pos, assoc int) int {
	a, b := 0, 0 // position in the old and the new text
	for _, s := range c {
		end := a + s.len
		if !s.replace {
			if pos < end {
				return b + pos - a
			}
			a, b = end, b+s.len
			continue
		}
		if pos > end {
			a, b = end, b+len(s.ins)
			continue
		}
		if pos == end && s.len > 0 {
			return b + len(s.ins) // just after a replaced range
		}
		if assoc < 0 {
			return b
		}
		return b + len(s.ins)
	}
	return b
}
