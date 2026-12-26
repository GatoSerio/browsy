// Package extract reads the text of documents: for content search, and for
// previews of Office files that browsers cannot show.
package extract

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/GatoSerio/browsy/internal/xmlsafe"
	"github.com/GatoSerio/browsy/internal/ziplimit"
)

// Doc is a simplified Office document: enough to read it in the browser,
// not to reproduce its layout.
type Doc struct {
	Format    string  `json:"format"` // docx|xlsx|pptx|odt|ods|odp
	Blocks    []Block `json:"blocks,omitempty"`
	Sheets    []Sheet `json:"sheets,omitempty"`
	Slides    []Slide `json:"slides,omitempty"`
	Truncated bool    `json:"truncated"`

	left int // text still allowed, see maxText
}

// spend takes n bytes of text from the budget, or marks the document
// truncated when it is used up.
func (d *Doc) spend(n int) bool {
	if d.left -= n; d.left < 0 {
		d.Truncated = true
		return false
	}
	return true
}

type Block struct {
	Kind string     `json:"kind"` // p|h1..h6|li|table
	Runs []Run      `json:"runs,omitempty"`
	Rows [][]string `json:"rows,omitempty"`
}

type Run struct {
	Text string `json:"t"`
	B    bool   `json:"b,omitempty"`
	I    bool   `json:"i,omitempty"`
	U    bool   `json:"u,omitempty"`
}

type Sheet struct {
	Name      string     `json:"name"`
	Rows      [][]string `json:"rows"`
	Truncated bool       `json:"truncated"`
}

type Slide struct {
	Paragraphs []string `json:"paragraphs"`
}

var ErrUnsupported = errors.New("this document format cannot be previewed")

const (
	maxBlocks = 5000
	maxRows   = 1000
	maxCols   = 60
	maxSheets = 20
	maxSlides = 300
	maxShared = 200000 // shared strings kept from one workbook
	// Text kept from one document. Cells can repeat one shared string many
	// times, so this bounds the result, not just what is read.
	maxText   = 16 << 20
	maxSpaces = 1000 // one <text:s c=N>
)

// OfficeFormat returns the format name for a file name, or "".
func OfficeFormat(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".docx", ".docm":
		return "docx"
	case ".xlsx", ".xlsm":
		return "xlsx"
	case ".pptx", ".pptm":
		return "pptx"
	case ".odt":
		return "odt"
	case ".ods":
		return "ods"
	case ".odp":
		return "odp"
	}
	return ""
}

var (
	maxPartSize int64 = 16 << 20 // uncompressed bytes read from one zip entry
	// Uncompressed bytes read from all parts of one document together. A
	// small zip can unpack to far more, so this bounds the work per file.
	maxDocSize int64 = 64 << 20
)

// errTooBig ends reading a part once the document's byte budget is spent.
var errTooBig = errors.New("document too large to read in full")

// Office parses an Office Open XML or OpenDocument file. It stops early,
// with ctx's error, when ctx ends.
func Office(ctx context.Context, r io.ReaderAt, size int64, name string) (*Doc, error) {
	format := OfficeFormat(name)
	if format == "" {
		return nil, ErrUnsupported
	}
	zr, err := ziplimit.NewReader(r, size)
	if errors.Is(err, ziplimit.ErrTooMany) {
		return nil, errors.New("this " + format + " file lists too many parts to read")
	}
	if err != nil {
		return nil, errors.New("not a valid " + format + " file")
	}
	z := &zipFiles{ctx: ctx, files: map[string]*zip.File{}, opened: map[string]bool{}, left: maxDocSize}
	for _, f := range zr.File {
		z.files[f.Name] = f
	}
	d := &Doc{Format: format, left: maxText}
	switch format {
	case "docx":
		err = d.docx(z)
	case "xlsx":
		err = d.xlsx(z)
	case "pptx":
		err = d.pptx(z)
	default:
		err = d.odf(z)
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, cerr
	}
	if errors.Is(err, errTooBig) || errors.Is(err, xmlsafe.ErrLimit) {
		err = nil // keep what was read
	}
	if err != nil {
		return nil, err
	}
	if z.cut {
		d.Truncated = true
	}
	return d, nil
}

type zipFiles struct {
	ctx    context.Context
	files  map[string]*zip.File
	opened map[string]bool
	left   int64 // uncompressed bytes still allowed, see maxDocSize
	cut    bool  // a part was cut short by a limit
}

// open starts reading a part. Each part is read at most once, so a file
// that lists one big part many times costs no more than listing it once.
func (z *zipFiles) open(name string) (*xml.Decoder, func(), error) {
	f, ok := z.files[name]
	if !ok {
		return nil, nil, errors.New("missing part " + name)
	}
	if z.opened[name] {
		return nil, nil, errors.New("part listed twice: " + name)
	}
	z.opened[name] = true
	rc, err := f.Open()
	if err != nil {
		return nil, nil, err
	}
	// xmlsafe bounds nesting and attributes, which the decoder would
	// otherwise build up in memory however small the part.
	dec := xml.NewDecoder(&budgetReader{z: z, r: xmlsafe.NewReader(rc), part: maxPartSize})
	dec.Strict = false
	return dec, func() { rc.Close() }, nil
}

// budgetReader reads one part within its own and the document's limits,
// and checks the context as it goes.
type budgetReader struct {
	z    *zipFiles
	r    io.Reader
	part int64
}

func (b *budgetReader) Read(p []byte) (int, error) {
	if err := b.z.ctx.Err(); err != nil {
		return 0, err
	}
	if b.part <= 0 || b.z.left <= 0 {
		b.z.cut = true
		return 0, errTooBig
	}
	p = p[:min(int64(len(p)), b.part, b.z.left)]
	n, err := b.r.Read(p)
	b.part -= int64(n)
	b.z.left -= int64(n)
	if errors.Is(err, xmlsafe.ErrLimit) {
		b.z.cut = true
	}
	return n, err
}

func attr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

// relID returns the r:id attribute (a relationship id). Elements such as
// p:sldId also have a plain id attribute, so the namespace matters.
func relID(se xml.StartElement) string {
	for _, a := range se.Attr {
		if a.Name.Local == "id" && a.Name.Space != "" {
			return a.Value
		}
	}
	return ""
}

// on reports whether a w:b / w:i style toggle is switched on.
func on(se xml.StartElement) bool {
	v := attr(se, "val")
	return v == "" || (v != "0" && v != "false" && v != "none")
}

// ---- docx ----

func (d *Doc) docx(z *zipFiles) error {
	dec, done, err := z.open("word/document.xml")
	if err != nil {
		return err
	}
	defer done()

	type table struct {
		rows [][]string
		cell *strings.Builder
		full bool // past maxRows: later rows are dropped
	}
	var (
		tables       []*table
		para         *Block
		run          Run
		inRun, inRPr bool
		inT          bool
		paraKind     string
	)
	addText := func(t string) {
		if para == nil {
			return
		}
		if !d.spend(len(t)) {
			return
		}
		if len(tables) > 0 {
			tables[len(tables)-1].cell.WriteString(t)
			return
		}
		// Joining onto long runs would copy them again for every bit of text.
		n := len(para.Runs)
		if n > 0 && len(para.Runs[n-1].Text) < 4096 && para.Runs[n-1].B == run.B && para.Runs[n-1].I == run.I && para.Runs[n-1].U == run.U {
			para.Runs[n-1].Text += t
			return
		}
		r := run
		r.Text = t
		para.Runs = append(para.Runs, r)
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tbl":
				tables = append(tables, &table{cell: &strings.Builder{}})
			case "tr":
				if n := len(tables); n > 0 {
					if tb := tables[n-1]; len(tb.rows) < maxRows {
						tb.rows = append(tb.rows, nil)
					} else {
						tb.full, d.Truncated = true, true
					}
				}
			case "tc":
				if n := len(tables); n > 0 {
					tables[n-1].cell.Reset()
				}
			case "p":
				para, paraKind = &Block{}, "p"
				if n := len(tables); n > 0 && tables[n-1].cell.Len() > 0 {
					tables[n-1].cell.WriteString("\n")
				}
			case "pStyle":
				v := strings.ToLower(attr(t, "val"))
				switch {
				case v == "title":
					paraKind = "h1"
				case strings.HasPrefix(v, "heading") && len(v) == 8:
					if l := v[7]; l >= '1' && l <= '6' {
						paraKind = "h" + string(l)
					}
				case strings.HasPrefix(v, "list"):
					paraKind = "li"
				}
			case "numPr":
				if paraKind == "p" {
					paraKind = "li"
				}
			case "r":
				inRun, run = true, Run{}
			case "rPr":
				inRPr = inRun
			case "b":
				if inRPr {
					run.B = on(t)
				}
			case "i":
				if inRPr {
					run.I = on(t)
				}
			case "u":
				if inRPr {
					run.U = on(t)
				}
			case "t":
				inT = true
			case "tab":
				if inRun {
					addText("\t")
				}
			case "br", "cr":
				if inRun {
					addText("\n")
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inT = false
			case "rPr":
				inRPr = false
			case "r":
				inRun = false
			case "p":
				if para != nil && len(tables) == 0 {
					if len(d.Blocks) >= maxBlocks {
						d.Truncated = true
						return nil
					}
					para.Kind = paraKind
					if len(para.Runs) == 0 {
						para.Kind = "p" // an empty line
					}
					d.Blocks = append(d.Blocks, *para)
				}
				para = nil
			case "tc":
				if n := len(tables); n > 0 {
					tb := tables[n-1]
					if r := len(tb.rows); r > 0 && !tb.full && len(tb.rows[r-1]) < maxCols {
						tb.rows[r-1] = append(tb.rows[r-1], tb.cell.String())
					}
					tb.cell.Reset()
				}
			case "tbl":
				n := len(tables)
				if n == 0 {
					break
				}
				tb := tables[n-1]
				tables = tables[:n-1]
				if n > 1 { // nested table: flatten into the outer cell
					outer := tables[n-2]
					for _, row := range tb.rows {
						outer.cell.WriteString(strings.Join(row, " | ") + "\n")
					}
					break
				}
				if len(d.Blocks) >= maxBlocks {
					d.Truncated = true
					return nil
				}
				d.Blocks = append(d.Blocks, Block{Kind: "table", Rows: tb.rows})
			}
		case xml.CharData:
			if inT {
				addText(string(t))
			}
		}
	}
	d.Blocks = trimEmpty(d.Blocks)
	return nil
}

// trimEmpty drops runs of more than one empty paragraph.
func trimEmpty(bs []Block) []Block {
	out := bs[:0]
	for i, b := range bs {
		if b.Kind == "p" && len(b.Runs) == 0 && (i == 0 || (bs[i-1].Kind == "p" && len(bs[i-1].Runs) == 0)) {
			continue
		}
		out = append(out, b)
	}
	return out
}

// ---- xlsx ----

func (z *zipFiles) rels(name string) map[string]string {
	out := map[string]string{}
	dec, done, err := z.open(name)
	if err != nil {
		return out
	}
	defer done()
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
			out[attr(se, "Id")] = attr(se, "Target")
		}
	}
}

// relTarget resolves a relationship target against the folder of its part.
func relTarget(dir, target string) string {
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(target, "/")
	}
	return path.Clean(path.Join(dir, target))
}

func (d *Doc) xlsx(z *zipFiles) error {
	var shared []string
	if dec, done, err := z.open("xl/sharedStrings.xml"); err == nil {
		var sb strings.Builder
		inSI, inT, inRPh := false, false, false
	sharedLoop:
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			switch t := tok.(type) {
			case xml.StartElement:
				switch t.Name.Local {
				case "si":
					inSI = true
					sb.Reset()
				case "t":
					inT = true
				case "rPh": // phonetic hints: not part of the text
					inRPh = true
				}
			case xml.EndElement:
				switch t.Name.Local {
				case "si":
					inSI = false
					// Every entry costs memory even when empty, so count
					// entries and their text against the budget.
					if len(shared) >= maxShared || !d.spend(sb.Len()+16) {
						d.Truncated = true
						break sharedLoop
					}
					shared = append(shared, sb.String())
				case "t":
					inT = false
				case "rPh":
					inRPh = false
				}
			case xml.CharData:
				if inSI && inT && !inRPh && sb.Len()+len(t) <= d.left {
					sb.Write(t)
				}
			}
		}
		done()
	}

	dates := dateStyles(z)
	rels := z.rels("xl/_rels/workbook.xml.rels")
	type sheetRef struct{ name, part string }
	var sheets []sheetRef
	dec, done, err := z.open("xl/workbook.xml")
	if err != nil {
		return err
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sheet" {
			if target := rels[relID(se)]; target != "" {
				sheets = append(sheets, sheetRef{attr(se, "name"), relTarget("xl", target)})
			}
		}
	}
	done()

	for i, ref := range sheets {
		if i >= maxSheets {
			d.Truncated = true
			break
		}
		sh := Sheet{Name: ref.name, Rows: [][]string{}}
		if err := d.readSheet(z, ref.part, shared, dates, &sh); err != nil {
			continue
		}
		if sh.Truncated {
			d.Truncated = true
		}
		d.Sheets = append(d.Sheets, sh)
	}
	return nil
}

// colIndex turns "BC12" into 54 (zero-based column), or -1.
func colIndex(ref string) int {
	n := 0
	i := 0
	for ; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		n = n*26 + int(ref[i]-'A'+1)
	}
	if i == 0 {
		return -1
	}
	return n - 1
}

// dateStyles returns, for each cell style index, whether it shows a date.
func dateStyles(z *zipFiles) []bool {
	dec, done, err := z.open("xl/styles.xml")
	if err != nil {
		return nil
	}
	defer done()
	custom := map[string]bool{} // numFmtId → is a date format
	var out []bool
	inXfs := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "numFmt":
				custom[attr(t, "numFmtId")] = isDateFormat(attr(t, "formatCode"))
			case "cellXfs":
				inXfs = true
			case "xf":
				if inXfs {
					id := attr(t, "numFmtId")
					n, _ := strconv.Atoi(id)
					isDate, ok := custom[id]
					if !ok {
						isDate = (n >= 14 && n <= 22) || (n >= 45 && n <= 47)
					}
					out = append(out, isDate)
				}
			}
		case xml.EndElement:
			if t.Name.Local == "cellXfs" {
				inXfs = false
			}
		}
	}
}

// isDateFormat looks for day, month, year or hour codes outside quoted
// text and [color]/[condition] sections.
func isDateFormat(code string) bool {
	inQuote, inBracket := false, false
	for i := 0; i < len(code); i++ {
		c := code[i]
		switch {
		case c == '\\':
			i++
		case c == '"':
			inQuote = !inQuote
		case inQuote:
		case c == '[':
			inBracket = true
		case c == ']':
			inBracket = false
		case inBracket:
		case strings.IndexByte("dmyhDMYH", c) >= 0:
			return true
		}
	}
	return false
}

// cellNumber formats a numeric cell: dates as ISO dates, other numbers
// without float noise (0.1+0.2 shows as 0.3).
func cellNumber(v string, isDate bool) string {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return v
	}
	if isDate && f > 0 && f < 2958466 {
		// Excel's day 0 is 1899-12-30 (with its 1900 leap-year bug folded in).
		days := int64(f)
		secs := int64((f-float64(days))*86400 + 0.5)
		t := excelEpoch.AddDate(0, 0, int(days)).Add(time.Duration(secs) * time.Second)
		if secs == 0 {
			return t.Format("2006-01-02")
		}
		if days == 0 {
			return t.Format("15:04:05")
		}
		return t.Format("2006-01-02 15:04")
	}
	return strconv.FormatFloat(f, 'g', 15, 64)
}

var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

func (d *Doc) readSheet(z *zipFiles, part string, shared []string, dates []bool, sh *Sheet) error {
	dec, done, err := z.open(part)
	if err != nil {
		return err
	}
	defer done()
	var (
		row       []string
		rowNum    int
		col       int
		cellType  string
		cellDate  bool
		val       strings.Builder
		inV, inIS bool
		inCell    bool
	)
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				r, _ := strconv.Atoi(attr(t, "r"))
				if r == 0 {
					r = rowNum + 1
				}
				// Keep blank rows between data rows, up to a point.
				for rowNum+1 < r && len(sh.Rows) > 0 && r-rowNum < 20 {
					sh.Rows = append(sh.Rows, []string{})
					rowNum++
				}
				rowNum = r
				row = []string{}
				col = 0
			case "c":
				inCell = true
				if c := colIndex(attr(t, "r")); c >= 0 {
					col = c
				}
				cellType = attr(t, "t")
				st, err := strconv.Atoi(attr(t, "s"))
				cellDate = err == nil && st >= 0 && st < len(dates) && dates[st]
				val.Reset()
			case "v":
				inV = true
			case "is":
				inIS = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "is":
				inIS = false
			case "c":
				inCell = false
				s := val.String()
				switch cellType {
				case "s":
					if i, err := strconv.Atoi(s); err == nil && i >= 0 && i < len(shared) {
						s = shared[i]
					}
				case "b":
					if s == "1" {
						s = "TRUE"
					} else {
						s = "FALSE"
					}
				case "", "n":
					if s != "" {
						s = cellNumber(s, cellDate)
					}
				}
				if col < maxCols && s != "" {
					if !d.spend(len(s)) {
						sh.Truncated = true
						return nil
					}
					for len(row) < col {
						row = append(row, "")
					}
					row = append(row, s)
				}
				col++
			case "row":
				if len(sh.Rows) >= maxRows {
					sh.Truncated = true
					return nil
				}
				sh.Rows = append(sh.Rows, row)
			}
		case xml.CharData:
			if inCell && (inV || inIS) {
				val.Write(t)
			}
		}
	}
	for len(sh.Rows) > 0 && len(sh.Rows[len(sh.Rows)-1]) == 0 {
		sh.Rows = sh.Rows[:len(sh.Rows)-1]
	}
	return nil
}

// ---- pptx ----

func (d *Doc) pptx(z *zipFiles) error {
	rels := z.rels("ppt/_rels/presentation.xml.rels")
	dec, done, err := z.open("ppt/presentation.xml")
	if err != nil {
		return err
	}
	var parts []string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sldId" {
			if target := rels[relID(se)]; target != "" {
				parts = append(parts, relTarget("ppt", target))
			}
		}
	}
	done()
	for i, p := range parts {
		if z.ctx.Err() != nil {
			break
		}
		if i >= maxSlides {
			d.Truncated = true
			break
		}
		sl := Slide{Paragraphs: []string{}}
		if dec, done, err := z.open(p); err == nil {
			sl.Paragraphs = paragraphs(dec, "p", "t")
			done()
		}
		for _, p := range sl.Paragraphs {
			d.spend(len(p))
		}
		if d.left < 0 {
			break
		}
		d.Slides = append(d.Slides, sl)
	}
	return nil
}

// paragraphs collects the text of every pElem, reading only textElem
// contents, and skips empty ones.
func paragraphs(dec *xml.Decoder, pElem, textElem string) []string {
	out := []string{}
	var sb strings.Builder
	depth, inT := 0, false
	for {
		tok, err := dec.Token()
		if err != nil {
			return out
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case pElem:
				if depth == 0 {
					sb.Reset()
				}
				depth++
			case textElem:
				inT = true
			case "br":
				sb.WriteString("\n")
			}
		case xml.EndElement:
			switch t.Name.Local {
			case pElem:
				depth--
				if depth == 0 {
					if s := strings.TrimSpace(sb.String()); s != "" {
						out = append(out, s)
					}
				}
			case textElem:
				inT = false
			}
		case xml.CharData:
			if inT && depth > 0 {
				sb.Write(t)
			}
		}
	}
}

// ---- OpenDocument ----

func (d *Doc) odf(z *zipFiles) error {
	dec, done, err := z.open("content.xml")
	if err != nil {
		return err
	}
	defer done()

	type cellState struct {
		row     []string
		repeat  int
		buf     strings.Builder
		inCell  bool
		rowRep  int
		emptyRw int
	}
	var (
		textDepth int // inside text:p / text:h
		sb        strings.Builder
		kind      string
		listDepth int
		tableDep  int
		rows      [][]string
		sheet     *Sheet
		cs        cellState
		slide     *Slide
	)
	flushPara := func() {
		s := sb.String()
		switch {
		case tableDep > 0:
			if cs.buf.Len() > 0 {
				cs.buf.WriteString("\n")
			}
			cs.buf.WriteString(s)
		case slide != nil:
			if t := strings.TrimSpace(s); t != "" {
				slide.Paragraphs = append(slide.Paragraphs, t)
			}
		case d.Format == "odt":
			if len(d.Blocks) >= maxBlocks {
				d.Truncated = true
				return
			}
			b := Block{Kind: kind}
			if s != "" {
				b.Runs = []Run{{Text: s}}
			}
			d.Blocks = append(d.Blocks, b)
		}
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p", "h":
				if textDepth == 0 {
					sb.Reset()
					kind = "p"
					if t.Name.Local == "h" {
						l, _ := strconv.Atoi(attr(t, "outline-level"))
						kind = "h" + strconv.Itoa(min(max(l, 1), 6))
					} else if listDepth > 0 {
						kind = "li"
					}
				}
				textDepth++
			case "s":
				if textDepth > 0 {
					n, _ := strconv.Atoi(attr(t, "c"))
					n = min(max(n, 1), maxSpaces)
					if d.spend(n) {
						sb.WriteString(strings.Repeat(" ", n))
					}
				}
			case "tab":
				if textDepth > 0 {
					sb.WriteString("\t")
				}
			case "line-break":
				if textDepth > 0 {
					sb.WriteString("\n")
				}
			case "list":
				listDepth++
			case "page":
				if d.Format == "odp" {
					if len(d.Slides) >= maxSlides {
						d.Truncated = true
						return nil
					}
					slide = &Slide{Paragraphs: []string{}}
				}
			case "table":
				tableDep++
				if tableDep == 1 {
					rows = [][]string{}
					if d.Format == "ods" {
						sheet = &Sheet{Name: attr(t, "name"), Rows: [][]string{}}
					}
				}
			case "table-row":
				if tableDep == 1 {
					cs.row = []string{}
					cs.rowRep, _ = strconv.Atoi(attr(t, "number-rows-repeated"))
				}
			case "table-cell", "covered-table-cell":
				if tableDep == 1 {
					cs.inCell = true
					cs.buf.Reset()
					cs.repeat, _ = strconv.Atoi(attr(t, "number-columns-repeated"))
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p", "h":
				textDepth--
				if textDepth == 0 {
					flushPara()
				}
			case "list":
				listDepth--
			case "page":
				if slide != nil {
					d.Slides = append(d.Slides, *slide)
					slide = nil
				}
			case "table-cell", "covered-table-cell":
				if tableDep == 1 && cs.inCell {
					cs.inCell = false
					n := max(cs.repeat, 1)
					v := cs.buf.String()
					if v == "" && n > 1 {
						n = min(n, maxCols) // trailing filler cells
					}
					for i := 0; i < n && len(cs.row) < maxCols && d.spend(len(v)); i++ {
						cs.row = append(cs.row, v)
					}
				}
			case "table-row":
				if tableDep == 1 {
					for len(cs.row) > 0 && cs.row[len(cs.row)-1] == "" {
						cs.row = cs.row[:len(cs.row)-1]
					}
					n := max(cs.rowRep, 1)
					if len(cs.row) == 0 {
						// Blank rows: keep a few, they may separate data blocks.
						cs.emptyRw += n
						break
					}
					for ; cs.emptyRw > 0 && cs.emptyRw < 20; cs.emptyRw-- {
						rows = append(rows, []string{})
					}
					cs.emptyRw = 0
					for i := 0; i < min(n, 50); i++ {
						if i > 0 && !d.spend(rowLen(cs.row)) {
							break
						}
						if len(rows) >= maxRows {
							d.Truncated = true
							break
						}
						rows = append(rows, cs.row)
					}
				}
			case "table":
				tableDep--
				if tableDep == 0 {
					cs.emptyRw = 0
					if sheet != nil {
						sheet.Rows = rows
						if len(d.Sheets) < maxSheets {
							d.Sheets = append(d.Sheets, *sheet)
						} else {
							d.Truncated = true
						}
						sheet = nil
					} else if d.Format == "odt" {
						d.Blocks = append(d.Blocks, Block{Kind: "table", Rows: rows})
					} else if slide != nil {
						for _, r := range rows {
							slide.Paragraphs = append(slide.Paragraphs, strings.Join(r, " | "))
						}
					}
				}
			}
		case xml.CharData:
			if textDepth > 0 && d.spend(len(t)) {
				sb.Write(t)
			}
		}
	}
	d.Blocks = trimEmpty(d.Blocks)
	return nil
}

func rowLen(row []string) int {
	n := 0
	for _, c := range row {
		n += len(c)
	}
	return n
}

// PlainText flattens a document for the search index.
func (d *Doc) PlainText() string {
	var sb strings.Builder
	for _, b := range d.Blocks {
		for _, r := range b.Runs {
			sb.WriteString(r.Text)
		}
		for _, row := range b.Rows {
			sb.WriteString(strings.Join(row, " "))
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	for _, s := range d.Sheets {
		sb.WriteString(s.Name + "\n")
		for _, row := range s.Rows {
			sb.WriteString(strings.Join(row, " "))
			sb.WriteString("\n")
		}
	}
	for _, s := range d.Slides {
		for _, p := range s.Paragraphs {
			sb.WriteString(p + "\n")
		}
	}
	return sb.String()
}
