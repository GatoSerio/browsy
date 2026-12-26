package module

import (
	"net/mail"
	"net/url"
	"strings"
)

// IsContact: a web or e-mail address that fits in a comment of a header.
func IsContact(s string) bool {
	if len(s) > 200 || strings.ContainsFunc(s, func(c rune) bool { return c <= ' ' || c > '~' || strings.ContainsRune(`()<>\";,`, c) }) {
		return false
	}
	if u, err := url.Parse(s); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
		return u.Host != "" && u.User == nil
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s
}
