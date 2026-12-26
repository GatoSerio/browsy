package extract

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A presentation that lists one big slide part many times must read it
// once, not once per listing.
func TestPptxSameSlideReadOnce(t *testing.T) {
	var ids, rels strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&ids, `<p:sldId xmlns:r="r" r:id="rId%d"/>`, i)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Target="slides/slide1.xml"/>`, i)
	}
	r := makeZip(t, map[string]string{
		"ppt/presentation.xml":            "<p:presentation><p:sldIdLst>" + ids.String() + "</p:sldIdLst></p:presentation>",
		"ppt/_rels/presentation.xml.rels": "<Relationships>" + rels.String() + "</Relationships>",
		"ppt/slides/slide1.xml":           "<s>" + strings.Repeat("<a/>", (8<<20)/4) + "<a:p><a:t>hi</a:t></a:p></s>",
	})
	start := time.Now()
	d, err := Office(context.Background(), r, r.Size(), "a.pptx")
	if err != nil {
		t.Fatal(err)
	}
	// Reading the 8 MB part 300 times takes minutes.
	if el := time.Since(start); el > 20*time.Second {
		t.Fatalf("took %v", el)
	}
	n := 0
	for _, s := range d.Slides {
		n += len(s.Paragraphs)
	}
	if n != 1 {
		t.Fatalf("slide text read %d times", n)
	}
}

// All parts of one document share one budget of uncompressed bytes.
func TestOfficeDocumentByteBudget(t *testing.T) {
	old := maxDocSize
	maxDocSize = 640 << 10
	t.Cleanup(func() { maxDocSize = old })
	files := map[string]string{}
	var sheets, rels strings.Builder
	filler := strings.Repeat("<a/>", (100<<10)/4)
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&sheets, `<sheet name="S%d" r:id="rId%d" xmlns:r="r"/>`, i, i)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Target="worksheets/sheet%d.xml"/>`, i, i)
		files[fmt.Sprintf("xl/worksheets/sheet%d.xml", i)] = `<worksheet><sheetData>` + filler +
			fmt.Sprintf(`<row r="1"><c r="A1" t="inlineStr"><is><t>sheet%d</t></is></c></row>`, i) + `</sheetData></worksheet>`
	}
	files["xl/workbook.xml"] = `<workbook><sheets>` + sheets.String() + `</sheets></workbook>`
	files["xl/_rels/workbook.xml.rels"] = `<Relationships>` + rels.String() + `</Relationships>`
	r := makeZip(t, files)
	d, err := Office(context.Background(), r, r.Size(), "x.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, s := range d.Sheets {
		if len(s.Rows) > 0 {
			read++
		}
	}
	// 640 KB covers six 100 KB sheets, not twelve.
	if read == 0 || read > 6 || !d.Truncated {
		t.Fatalf("read %d of 12 sheets, truncated=%v", read, d.Truncated)
	}
}

// One part is cut at maxPartSize.
func TestOfficePartCap(t *testing.T) {
	old := maxPartSize
	maxPartSize = 64 << 10
	t.Cleanup(func() { maxPartSize = old })
	r := makeZip(t, map[string]string{"word/document.xml": "<w:document><w:body>" +
		strings.Repeat("<a/>", int(maxPartSize+1024)/4) + `<w:p><w:r><w:t>late</w:t></w:r></w:p></w:body></w:document>`})
	d, err := Office(context.Background(), r, r.Size(), "x.docx")
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated || strings.Contains(d.PlainText(), "late") {
		t.Fatalf("truncated=%v text=%q", d.Truncated, d.PlainText())
	}
}

// Millions of empty shared strings used to take hundreds of MB.
func TestXlsxSharedStringsBounded(t *testing.T) {
	ss := "<sst>" + strings.Repeat("<si/>", (16<<20)/5-10) + "</sst>"
	r := makeZip(t, map[string]string{"xl/workbook.xml": `<workbook/>`, "xl/sharedStrings.xml": ss})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	d, err := Office(context.Background(), r, r.Size(), "a.xlsx")
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Truncated {
		t.Fatal("not truncated")
	}
	// The decoder still allocates per token; the list itself must stay small.
	t.Logf("allocated %d MB", (after.TotalAlloc-before.TotalAlloc)>>20)
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 100<<20 {
		t.Fatalf("allocated %d MB", grew>>20)
	}
}

func TestOfficeStopsOnContext(t *testing.T) {
	r := makeZip(t, map[string]string{"word/document.xml": "<w:document><w:body>" +
		strings.Repeat("<w:p><w:r><w:t>x</w:t></w:r></w:p>", 100000) + "</w:body></w:document>"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Office(ctx, r, r.Size(), "x.docx"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
