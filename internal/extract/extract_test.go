package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeZip(t *testing.T, files map[string]string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

const docxBody = `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>
<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Trip report</w:t></w:r></w:p>
<w:p><w:r><w:t xml:space="preserve">Plain and </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>bold</w:t></w:r><w:r><w:rPr><w:b w:val="0"/></w:rPr><w:t> text</w:t></w:r></w:p>
<w:p></w:p><w:p></w:p><w:p></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/></w:numPr></w:pPr><w:r><w:t>First item</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Name</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Qty</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>Apples</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>3</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:delText>deleted</w:delText><w:t>After table</w:t></w:r></w:p>
</w:body></w:document>`

func TestDocx(t *testing.T) {
	r := makeZip(t, map[string]string{"word/document.xml": docxBody})
	d, err := Office(context.Background(), r, r.Size(), "report.docx")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, b := range d.Blocks {
		kinds = append(kinds, b.Kind)
	}
	if got := strings.Join(kinds, ","); got != "h1,p,p,li,table,p" {
		t.Fatalf("kinds = %s", got)
	}
	p := d.Blocks[1]
	if len(p.Runs) != 3 || !p.Runs[1].B || p.Runs[1].Text != "bold" || p.Runs[2].B || p.Runs[0].Text != "Plain and " {
		t.Fatalf("runs = %+v", p.Runs)
	}
	tb := d.Blocks[4]
	if len(tb.Rows) != 2 || tb.Rows[1][0] != "Apples" || tb.Rows[1][1] != "3" {
		t.Fatalf("table = %+v", tb.Rows)
	}
	text := d.PlainText()
	if strings.Contains(text, "deleted") || !strings.Contains(text, "After table") || !strings.Contains(text, "Apples") {
		t.Fatalf("text = %q", text)
	}
}

func TestXlsx(t *testing.T) {
	r := makeZip(t, map[string]string{
		"xl/workbook.xml": `<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>
			<sheet name="Budget" sheetId="1" r:id="rId1"/><sheet name="Empty" sheetId="2" r:id="rId2"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="/xl/worksheets/sheet2.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><t>Item</t></si><si><r><t>Co</t></r><r><t>st</t></r></si><si><t>Rent</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<worksheet><sheetData>
			<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c></row>
			<row r="3"><c r="A3" t="s"><v>2</v></c><c r="C3"><v>950.5</v></c><c r="D3" t="b"><v>1</v></c><c r="E3" t="inlineStr"><is><t>note</t></is></c></row>
		</sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml": `<worksheet><sheetData/></worksheet>`,
	})
	d, err := Office(context.Background(), r, r.Size(), "budget.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Sheets) != 2 || d.Sheets[0].Name != "Budget" || d.Sheets[1].Name != "Empty" {
		t.Fatalf("sheets = %+v", d.Sheets)
	}
	rows := d.Sheets[0].Rows
	if len(rows) != 3 || rows[0][1] != "Cost" || len(rows[1]) != 0 {
		t.Fatalf("rows = %q", rows)
	}
	if got := strings.Join(rows[2], "|"); got != "Rent||950.5|TRUE|note" {
		t.Fatalf("row 3 = %q", got)
	}
}

func TestPptx(t *testing.T) {
	r := makeZip(t, map[string]string{
		"ppt/presentation.xml":            `<p:presentation xmlns:p="p" xmlns:r="r"><p:sldIdLst><p:sldId id="257" r:id="rId3"/><p:sldId id="256" r:id="rId2"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships><Relationship Id="rId2" Target="slides/slide1.xml"/><Relationship Id="rId3" Target="slides/slide2.xml"/></Relationships>`,
		"ppt/slides/slide1.xml":           `<p:sld xmlns:a="a" xmlns:p="p"><a:p><a:r><a:t>Second</a:t></a:r></a:p></p:sld>`,
		"ppt/slides/slide2.xml":           `<p:sld xmlns:a="a" xmlns:p="p"><a:p><a:r><a:t>Hello </a:t></a:r><a:r><a:t>world</a:t></a:r></a:p><a:p></a:p><a:p><a:r><a:t>Point</a:t></a:r></a:p></p:sld>`,
	})
	d, err := Office(context.Background(), r, r.Size(), "deck.pptx")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Slides) != 2 || strings.Join(d.Slides[0].Paragraphs, "/") != "Hello world/Point" || d.Slides[1].Paragraphs[0] != "Second" {
		t.Fatalf("slides = %+v", d.Slides)
	}
}

func TestODF(t *testing.T) {
	odt := makeZip(t, map[string]string{"content.xml": `<office:document-content xmlns:office="o" xmlns:text="t" xmlns:table="tb"><office:body><office:text>
		<text:h text:outline-level="2">Minutes</text:h>
		<text:p>One<text:s text:c="2"/>two<text:tab/>three</text:p>
		<text:list><text:list-item><text:p>Item</text:p></text:list-item></text:list>
		<table:table><table:table-row><table:table-cell><text:p>a</text:p></table:table-cell><table:table-cell table:number-columns-repeated="2"><text:p>b</text:p></table:table-cell></table:table-row></table:table>
	</office:text></office:body></office:document-content>`})
	d, err := Office(context.Background(), odt, odt.Size(), "minutes.odt")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Blocks) != 4 || d.Blocks[0].Kind != "h2" || d.Blocks[1].Runs[0].Text != "One  two\tthree" || d.Blocks[2].Kind != "li" {
		t.Fatalf("blocks = %+v", d.Blocks)
	}
	if got := strings.Join(d.Blocks[3].Rows[0], ","); got != "a,b,b" {
		t.Fatalf("table row = %q", got)
	}

	ods := makeZip(t, map[string]string{"content.xml": `<office:document-content xmlns:office="o" xmlns:text="t" xmlns:table="tb"><office:body><office:spreadsheet>
		<table:table table:name="Sheet1">
			<table:table-row><table:table-cell><text:p>x</text:p></table:table-cell><table:table-cell table:number-columns-repeated="16380"/></table:table-row>
			<table:table-row table:number-rows-repeated="1048570"><table:table-cell table:number-columns-repeated="16384"/></table:table-row>
		</table:table></office:spreadsheet></office:body></office:document-content>`})
	d, err = Office(context.Background(), ods, ods.Size(), "data.ods")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Sheets) != 1 || len(d.Sheets[0].Rows) != 1 || len(d.Sheets[0].Rows[0]) != 1 {
		t.Fatalf("sheets = %+v", d.Sheets)
	}
}

func TestBadFiles(t *testing.T) {
	r := bytes.NewReader([]byte("not a zip"))
	if _, err := Office(context.Background(), r, r.Size(), "x.docx"); err == nil {
		t.Fatal("expected error")
	}
	if _, err := Office(context.Background(), r, r.Size(), "x.doc"); err != ErrUnsupported {
		t.Fatalf("err = %v", err)
	}
	z := makeZip(t, map[string]string{"other.xml": "<a/>"})
	if _, err := Office(context.Background(), z, z.Size(), "x.docx"); err == nil {
		t.Fatal("expected missing part error")
	}
}

func TestText(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "notes.txt")
	os.WriteFile(p, []byte("Hello\n\n  wide   world\tagain"), 0o644)
	s, err := Text(context.Background(), p, "notes.txt", "text")
	if err != nil || s != "Hello wide world again" {
		t.Fatalf("text = %q, %v", s, err)
	}
	bin := filepath.Join(dir, "fake.txt")
	os.WriteFile(bin, []byte("abc\x00def"), 0o644)
	if _, err := Text(context.Background(), bin, "fake.txt", "text"); err != ErrNoText {
		t.Fatalf("binary: %v", err)
	}
	docx := filepath.Join(dir, "r.docx")
	z := makeZip(t, map[string]string{"word/document.xml": docxBody})
	buf := make([]byte, z.Size())
	z.ReadAt(buf, 0)
	os.WriteFile(docx, buf, 0o644)
	s, err = Text(context.Background(), docx, "r.docx", "document")
	if err != nil || !strings.Contains(s, "Trip report") || !strings.Contains(s, "Apples 3") {
		t.Fatalf("docx text = %q, %v", s, err)
	}
}

func TestSnippet(t *testing.T) {
	text := strings.Repeat("lorem ipsum ", 30) + "the needle is here " + strings.Repeat("dolor sit ", 30)
	s := Snippet(text, []string{"needle"}, 60)
	if !strings.Contains(s, "needle") || !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") {
		t.Fatalf("snippet = %q", s)
	}
}

func TestOfficeBombs(t *testing.T) {
	// One <text:s> asking for a billion spaces.
	odt := makeZip(t, map[string]string{"content.xml": `<office:document-content xmlns:office="o" xmlns:text="t"><office:body><office:text>
		<text:p>a<text:s text:c="1000000000"/>b</text:p></office:text></office:body></office:document-content>`})
	d, err := Office(context.Background(), odt, odt.Size(), "x.odt")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(d.Blocks[0].Runs[0].Text); n > maxSpaces+2 {
		t.Fatalf("paragraph is %d bytes", n)
	}

	// One big shared string used by every cell.
	big := strings.Repeat("x", 1<<20)
	var sheet strings.Builder
	sheet.WriteString(`<worksheet><sheetData>`)
	for r := 1; r <= 100; r++ {
		fmt.Fprintf(&sheet, `<row r="%d">`, r)
		for c := 0; c < 50; c++ {
			sheet.WriteString(`<c t="s"><v>0</v></c>`)
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	xlsx := makeZip(t, map[string]string{
		"xl/sharedStrings.xml":       `<sst><si><t>` + big + `</t></si></sst>`,
		"xl/workbook.xml":            `<workbook><sheets><sheet name="S" r:id="rId1" xmlns:r="r"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   sheet.String(),
	})
	d, err = Office(context.Background(), xlsx, xlsx.Size(), "x.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, s := range d.Sheets {
		for _, r := range s.Rows {
			for _, c := range r {
				total += len(c)
			}
		}
	}
	if !d.Truncated || total > maxText {
		t.Fatalf("kept %d bytes of text, truncated=%v", total, d.Truncated)
	}
}
