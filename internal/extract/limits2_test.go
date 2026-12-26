package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// allocated returns the bytes fn allocates, after a GC so earlier tests
// don't count.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

const memLimit = 64 << 20

// Deeply nested elements in any part used to take ~600 MB from a 16 KB
// file: the decoder keeps a stack entry (and namespace scope) per open
// element.
func TestOfficeDeepNesting(t *testing.T) {
	deep := func(open string) string { return strings.Repeat(open, (16<<20)/len(open)) }
	cases := []struct {
		name  string
		files map[string]string
	}{
		{"a.docx", map[string]string{"word/document.xml": "<w:document><w:body>" + deep("<a>")}},
		{"b.docx", map[string]string{"word/document.xml": "<w:document><w:body>" + deep("<w:tbl>")}},
		{"c.docx", map[string]string{"word/document.xml": "<w:document><w:body>" + deep(`<a xmlns:x="y">`)}},
		{"a.xlsx", map[string]string{"xl/workbook.xml": `<workbook/>`, "xl/sharedStrings.xml": "<sst>" + deep("<a>")}},
		{"b.xlsx", map[string]string{"xl/workbook.xml": "<workbook>" + deep("<a>")}},
		{"a.pptx", map[string]string{"ppt/presentation.xml": "<p>" + deep("<a>")}},
		{"a.ods", map[string]string{"content.xml": "<x>" + deep("<a>")}},
		{"a.odt", map[string]string{"content.xml": "<x>" + deep("<text:p>")}},
		{"a.odp", map[string]string{"content.xml": "<x>" + deep("<draw:page>")}},
	}
	for _, c := range cases {
		r := makeZip(t, c.files)
		var d *Doc
		var err error
		n := allocated(func() { d, err = Office(context.Background(), r, r.Size(), c.name) })
		t.Logf("%s (%d KB): allocated %d MB", c.name, r.Size()>>10, n>>20)
		if n > memLimit {
			t.Errorf("%s: allocated %d MB", c.name, n>>20)
		}
		if err == nil && !d.Truncated {
			t.Errorf("%s: not marked truncated", c.name)
		}
	}
}

// One element with millions of attributes: the decoder builds them all
// before returning the element.
func TestOfficeManyAttrs(t *testing.T) {
	for _, attr := range []string{`a=""`, `a`} { // the decoder also takes bare names
		var sb strings.Builder
		sb.WriteString("<w:document><w:body><w:p ")
		for sb.Len() < 16<<20-100 {
			sb.WriteString(attr + " ")
		}
		sb.WriteString("/></w:body></w:document>")
		r := makeZip(t, map[string]string{"word/document.xml": sb.String()})
		n := allocated(func() { Office(context.Background(), r, r.Size(), "a.docx") })
		t.Logf("%q: allocated %d MB", attr, n>>20)
		if n > memLimit {
			t.Errorf("%q: allocated %d MB", attr, n>>20)
		}
	}
}

// Normal documents still read in full with the limits in place.
func TestOfficeNormalNestingReads(t *testing.T) {
	inner := strings.Repeat("<w:sdt><w:sdtContent>", 40) + `<w:p><w:r><w:t>deep</w:t></w:r></w:p>` + strings.Repeat("</w:sdtContent></w:sdt>", 40)
	r := makeZip(t, map[string]string{"word/document.xml": `<w:document xmlns:w="w"><w:body>` + inner + `</w:body></w:document>`})
	d, err := Office(context.Background(), r, r.Size(), "a.docx")
	if err != nil {
		t.Fatal(err)
	}
	if d.Truncated || !strings.Contains(d.PlainText(), "deep") {
		t.Fatalf("got %+v", d)
	}
}

// A zip whose central directory lists ~1M entries used ~330 MB in
// zip.NewReader, before any of the document's budgets applied.
func TestOfficeManyZipEntries(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < 1000000; i++ {
		zw.CreateRaw(&zip.FileHeader{Name: fmt.Sprint(i), Method: zip.Store})
	}
	zw.Close()
	b := buf.Bytes()
	var err error
	n := allocated(func() { _, err = Office(context.Background(), bytes.NewReader(b), int64(len(b)), "a.docx") })
	t.Logf("%d MB zip: allocated %d MB, err %v", len(b)>>20, n>>20, err)
	if n > memLimit {
		t.Errorf("allocated %d MB", n>>20)
	}
	if err == nil {
		t.Error("no error")
	}
}

// go test -fuzz FuzzOffice ./internal/extract
func FuzzOffice(f *testing.F) {
	f.Add([]byte(docxBody), uint8(0))
	f.Add([]byte(`<sst><si><t>a</t></si>`+strings.Repeat("<a>", 300)), uint8(1))
	f.Add([]byte(`<x><office:body><table:table><table:table-row><table:table-cell><text:p>a<text:s c="3"/></text:p></table:table-cell></table:table-row></table:table></office:body></x>`), uint8(4))
	f.Fuzz(func(t *testing.T, body []byte, k uint8) {
		names := []string{"a.docx", "a.xlsx", "a.pptx", "a.odt", "a.ods", "a.odp"}
		parts := []string{"word/document.xml", "xl/sharedStrings.xml", "ppt/presentation.xml", "content.xml", "content.xml", "content.xml"}
		i := int(k) % len(names)
		files := map[string]string{parts[i]: string(body)}
		switch i {
		case 1:
			files["xl/workbook.xml"] = `<workbook xmlns:r="r"><sheets><sheet name="a" r:id="rId1"/></sheets></workbook>`
			files["xl/_rels/workbook.xml.rels"] = `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`
			files["xl/worksheets/sheet1.xml"] = string(body)
		case 2:
			files["ppt/_rels/presentation.xml.rels"] = `<Relationships><Relationship Id="rId1" Target="slides/slide1.xml"/></Relationships>`
			files["ppt/slides/slide1.xml"] = string(body)
		}
		r := makeZip(t, files)
		Office(context.Background(), r, r.Size(), names[i])
		Office(context.Background(), bytes.NewReader(body), int64(len(body)), names[i])
	})
}
