package module

import (
	"path"
	"regexp"
	"strings"
)

var copyMark = regexp.MustCompile(`(?i)(^copy of |^c[oó]pia de |[ _-]+c[oó]p(y|ia)( ?\d+)?$|[ _-]*\((c[oó]p(y|ia)( ?\d+)?|\d{1,2})\)$)`)

// CopyNamed tells whether a file is called what programs call a copy: "Emma
// (copy).epub", "Emma (1).epub". Of two that are the same, the other stays.
func CopyNamed(p string) bool {
	name := path.Base(p)
	return copyMark.MatchString(strings.TrimSuffix(name, path.Ext(name)))
}
