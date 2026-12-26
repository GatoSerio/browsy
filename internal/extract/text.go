package extract

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxTextFile = 4 << 20   // text files larger than this are only partly read
	MaxDocFile  = 100 << 20 // PDFs and Office files larger than this are skipped
	MaxChars    = 256 << 10 // text kept per file for the search index
)

var ErrNoText = errors.New("no text in this file")

var pdftotext, _ = exec.LookPath("pdftotext")

// Searchable reports whether Text can read this kind of file.
func Searchable(name, kind string) bool {
	switch kind {
	case "text":
		return true
	case "pdf":
		return pdftotext != ""
	case "document":
		return OfficeFormat(name) != ""
	}
	return false
}

// Text returns the readable text of a file for the search index.
func Text(ctx context.Context, abs, name, kind string) (string, error) {
	f, err := os.Open(abs)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	var s string
	switch kind {
	case "text":
		buf, err := io.ReadAll(io.LimitReader(f, MaxTextFile))
		if err != nil {
			return "", err
		}
		if bytes.IndexByte(buf[:min(len(buf), 8192)], 0) >= 0 {
			return "", ErrNoText // binary with a text extension
		}
		s = string(bytes.ToValidUTF8(buf, []byte(" ")))
	case "pdf":
		if info.Size() > MaxDocFile || pdftotext == "" {
			return "", ErrNoText
		}
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		// The first 50 pages are plenty to find a document again.
		cmd := exec.CommandContext(cctx, pdftotext, "-q", "-l", "50", "-enc", "UTF-8", "-nopgbrk", abs, "-")
		var out bytes.Buffer
		cmd.Stdout = &limitWriter{w: &out, n: MaxChars * 2}
		if err := cmd.Run(); err != nil && out.Len() == 0 {
			return "", errors.New("pdftotext failed")
		}
		s = strings.ToValidUTF8(out.String(), " ")
	case "document":
		if info.Size() > MaxDocFile {
			return "", ErrNoText
		}
		d, err := Office(ctx, f, info.Size(), name)
		if err != nil {
			return "", err
		}
		s = d.PlainText()
	default:
		return "", ErrNoText
	}
	s = squeeze(s)
	if len(s) > MaxChars {
		s = s[:MaxChars]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	if strings.TrimSpace(s) == "" {
		return "", ErrNoText
	}
	return s, nil
}

// squeeze collapses runs of whitespace so the stored text stays small.
func squeeze(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return len(p), nil // discard the rest without failing the command
	}
	k := min(len(p), l.n)
	l.n -= k
	_, err := l.w.Write(p[:k])
	return len(p), err
}

// Snippet returns up to about width characters of text around the first of
// the terms (lowercase), with an ellipsis where it was cut.
func Snippet(text string, terms []string, width int) string {
	lower := strings.ToLower(text)
	at := -1
	for _, t := range terms {
		if t == "" {
			continue
		}
		if i := strings.Index(lower, t); i >= 0 && (at < 0 || i < at) {
			at = i
		}
	}
	if at < 0 {
		at = 0
	}
	start := max(0, at-width/3)
	end := min(len(text), start+width)
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}
	out := text[start:end]
	if start > 0 {
		if i := strings.IndexByte(out, ' '); i >= 0 && i < 20 {
			out = out[i+1:]
		}
		out = "…" + out
	}
	if end < len(text) {
		out += "…"
	}
	return out
}

// Ext is the lowercase extension without the dot.
func Ext(name string) string { return strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".") }
