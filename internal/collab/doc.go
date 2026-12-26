package collab

import (
	"encoding/json"
	"errors"
	"unicode/utf16"
)

// Update is one editor's change, as @codemirror/collab sends it.
type Update struct {
	ClientID string          `json:"clientID"`
	Changes  json.RawMessage `json:"changes"`
	parsed   Changes
}

// keep is how many recent updates a Doc remembers. An editor further
// behind than that has to open the text again.
const keep = 5000

// ErrTooLong is returned when changes would make the text longer than MaxLen.
var ErrTooLong = errors.New("the text would be too long")

// Doc is the shared text and the changes made to it since it was opened.
// It does no locking: its owner does.
type Doc struct {
	MaxLen  int // in UTF-16 units; 0 is no limit
	text    []uint16
	base    int // version of updates[0]
	updates []Update
}

func NewDoc(text string) *Doc {
	return &Doc{text: utf16.Encode([]rune(text))}
}

// Version is the number of changes made since the Doc was made.
func (d *Doc) Version() int { return d.base + len(d.updates) }

func (d *Doc) String() string { return string(utf16.Decode(d.text)) }

// Push applies updates made against version. ok is false, and nothing
// changes, when version is not the latest: the editor must catch up with
// Since first and send its changes again. An error means the updates don't
// fit the text (or make it too long); nothing changes then either.
func (d *Doc) Push(version int, ups []Update) (ok bool, err error) {
	if version != d.Version() {
		return false, nil
	}
	text := d.text
	parsed := make([]Update, 0, len(ups))
	for _, u := range ups {
		c, err := ParseChanges(u.Changes)
		if err != nil {
			return false, err
		}
		if text, err = c.Apply(text); err != nil {
			return false, err
		}
		if d.MaxLen > 0 && len(text) > d.MaxLen {
			return false, ErrTooLong
		}
		u.parsed = c
		parsed = append(parsed, u)
	}
	d.text = text
	d.updates = append(d.updates, parsed...)
	if over := len(d.updates) - keep; over > 0 {
		d.updates = append([]Update(nil), d.updates[over:]...)
		d.base += over
	}
	return true, nil
}

// Since returns the updates after version. ok is false when version is
// newer than the Doc's, or so old that they are no longer kept.
func (d *Doc) Since(version int) (ups []Update, ok bool) {
	if version < d.base || version > d.Version() {
		return nil, false
	}
	return d.updates[version-d.base:], true
}

// MapPos moves a position in the text at version to the latest version.
func (d *Doc) MapPos(pos, version, assoc int) (int, bool) {
	ups, ok := d.Since(version)
	if !ok {
		return 0, false
	}
	for _, u := range ups {
		pos = u.parsed.MapPos(pos, assoc)
	}
	return min(max(pos, 0), len(d.text)), true
}
