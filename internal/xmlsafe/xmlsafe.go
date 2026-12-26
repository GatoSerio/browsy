// Package xmlsafe guards encoding/xml against documents shaped to use a lot
// of memory: deeply nested elements (the decoder keeps a stack entry, and
// often a namespace scope, per open element) and elements with a great many
// attributes (the decoder builds all of them before returning the element).
//
// The checks run on the raw bytes, before the decoder sees them, so the
// memory is never spent. A Reader passes the input through unchanged and
// fails with ErrLimit once a limit is passed.
package xmlsafe

import (
	"errors"
	"io"
)

// ErrLimit is returned once the input passes one of the limits.
var ErrLimit = errors.New("xml: document is too deeply nested, has too many attributes or has a declaration")

var (
	// MaxDepth is the deepest element nesting allowed. Office documents
	// rarely go past 30.
	MaxDepth = 256
	// MaxAttrs is the most attributes allowed on one element.
	MaxAttrs = 256
	// MaxTotalAttrs is the most attributes allowed in one document.
	MaxTotalAttrs = 4 << 20
)

type state uint8

const (
	text    state = iota
	lt            // just after "<"
	tag           // in a start or end tag
	quote         // in a quoted attribute value
	bang          // after "<!": comment or CDATA (declarations are refused)
	comment       // <!-- ... -->
	cdata         // <![CDATA[ ... ]]>
	pi            // <? ... ?>
)

// Reader checks an XML byte stream as it is read.
type Reader struct {
	r   io.Reader
	err error

	st     state
	q      byte   // quote character in state quote
	end    bool   // the tag is an end tag
	prev   byte   // previous byte inside a tag, outside quotes
	inWord bool   // inside a name in a tag
	words  int    // names in the current tag: the element's, then attributes
	bangs  []byte // bytes after "<!", to tell comments and CDATA apart
	last2  [2]byte

	depth int
	total int
}

// NewReader returns a Reader that checks r against the package limits.
func NewReader(r io.Reader) *Reader {
	return &Reader{r: r}
}

// Depth is the current element nesting, as seen in the bytes read so far.
func (x *Reader) Depth() int { return x.depth }

func (x *Reader) Read(p []byte) (int, error) {
	if x.err != nil {
		return 0, x.err
	}
	n, err := x.r.Read(p)
	for i := 0; i < n; i++ {
		if !x.step(p[i]) {
			x.err = ErrLimit
			return i, ErrLimit
		}
	}
	return n, err
}

// step takes one byte and reports whether the input is still within limits.
func (x *Reader) step(c byte) bool {
	switch x.st {
	case text:
		if c == '<' {
			x.st = lt
		}
	case lt:
		switch c {
		case '/':
			x.startTag(true)
		case '!':
			x.st, x.bangs = bang, x.bangs[:0]
		case '?':
			x.st, x.last2 = pi, [2]byte{}
		default:
			x.startTag(false)
			return x.inTag(c)
		}
	case tag:
		return x.inTag(c)
	case quote:
		if c == x.q {
			x.st = tag
		}
	case bang:
		x.bangs = append(x.bangs, c)
		s := string(x.bangs)
		switch {
		case s == "--":
			x.st, x.last2 = comment, [2]byte{}
		case s == "[CDATA[":
			x.st, x.last2 = cdata, [2]byte{}
		case len(s) < 2 && s == "-"[:len(s)], len(s) < 7 && s == "[CDATA["[:len(s)]:
			// may still become a comment or CDATA
		default:
			// A declaration (<!DOCTYPE ...>, <!ENTITY ...>): the decoder
			// reads quoted parts and nested <...> inside it in ways a
			// byte scan can't follow, so text after it could hide
			// nesting from these checks. The documents read here (Office,
			// OpenDocument, EPUB package files, WebDAV bodies) have none.
			return false
		}
	case comment:
		if c == '>' && x.last2 == [2]byte{'-', '-'} {
			x.st = text
		}
		x.last2 = [2]byte{x.last2[1], c}
	case cdata:
		if c == '>' && x.last2 == [2]byte{']', ']'} {
			x.st = text
		}
		x.last2 = [2]byte{x.last2[1], c}
	case pi:
		if c == '>' && x.last2[1] == '?' {
			x.st = text
		}
		x.last2 = [2]byte{x.last2[1], c}
	}
	return true
}

func (x *Reader) startTag(end bool) {
	x.st, x.end, x.prev, x.inWord, x.words = tag, end, 0, false, 0
}

// inTag takes one byte of a start or end tag, outside quoted values.
// Names are counted rather than "=" signs: the decoder, not being strict,
// also takes attributes without a value.
func (x *Reader) inTag(c byte) bool {
	defer func() { x.prev = c }()
	switch c {
	case '>':
		x.st = text
		switch {
		case x.end:
			if x.depth > 0 {
				x.depth--
			}
		case x.prev == '/': // <a/>
		default:
			if x.depth++; x.depth > MaxDepth {
				return false
			}
		}
	case '"', '\'':
		x.st, x.q, x.inWord = quote, c, false
	case ' ', '\t', '\r', '\n', '=', '/':
		x.inWord = false
	default:
		if !x.inWord {
			x.inWord = true
			if x.words++; x.words > 1 {
				x.total++
				if x.words-1 > MaxAttrs || x.total > MaxTotalAttrs {
					return false
				}
			}
		}
	}
	return true
}
