package tools

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// Office documents (Excel, PowerPoint, Word) are read in-process: the files
// are zip archives of XML, so no extractor binary, no shell and no model call
// is needed. Nothing inside the file is executed — formulas are shown with the
// value the file last saved, macros are ignored.

const (
	mimeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	mimeXLSM = "application/vnd.ms-excel.sheet.macroEnabled.12"
	mimePPTX = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
)

// officeKind names what an Office file is, judged by its bytes rather than
// the name or the mime a chat app reported.
type officeKind string

const (
	officeNone   officeKind = ""
	officeXLSX   officeKind = "xlsx"
	officePPTX   officeKind = "pptx"
	officeDOCX   officeKind = "docx"
	officeLegacy officeKind = "legacy" // .xls/.ppt/.doc, or a password-protected file
)

// officeMaxTextBytes bounds what one read returns. It is well under the
// generic 500KB text cap: a whole workbook in one answer floods the model's
// context, so big sheets are read a range at a time instead.
const officeMaxTextBytes = 80 * 1024

// officeDefaultSheetRows is how many rows of each sheet a read shows when no
// range was asked for; officeMaxRowSpan bounds an explicit range.
const (
	officeDefaultSheetRows = 300
	officeMaxRowSpan       = 2000
)

// Zip limits: a small file may unpack into gigabytes. Each part, and the
// archive as a whole, stops being read past these.
const (
	officeMaxPartBytes  = 64 << 20
	officeMaxTotalBytes = 256 << 20
)

var (
	oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	zipMagic = []byte("PK\x03\x04")
)

// errOfficeLegacy is returned for an old binary or password-protected file.
var errOfficeLegacy = errors.New("old binary Office format or password-protected file")

// isOfficeCandidate reports whether a mime may hide an Office file worth
// sniffing. Chat apps often send these as octet-stream or zip.
func isOfficeCandidate(mime string) bool {
	switch mime {
	case mimeXLSX, mimeXLSM, mimePPTX, mimeDOCX,
		"application/vnd.ms-excel", "application/vnd.ms-powerpoint", "application/msword",
		"application/octet-stream", "application/zip", "application/x-zip-compressed", "":
		return true
	}
	return false
}

// detectOffice looks at the bytes. A zip is only an Office file if it holds
// the part that defines one. ext is the file name's extension, lower or upper.
func detectOffice(mime, ext string, data []byte) officeKind {
	if !isOfficeCandidate(mime) {
		return officeNone
	}
	if bytes.HasPrefix(data, oleMagic) {
		// The OLE container is used by .xls/.ppt/.doc and by encrypted
		// OOXML; only call it Office when the name or the mime says so.
		switch strings.ToLower(ext) {
		case ".xls", ".xlsx", ".xlsm", ".ppt", ".pptx", ".doc", ".docx":
			return officeLegacy
		}
		if mime == "application/octet-stream" || mime == "" || mime == "application/zip" || mime == "application/x-zip-compressed" {
			return officeNone
		}
		return officeLegacy
	}
	if !bytes.HasPrefix(data, zipMagic) {
		return officeNone
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return officeNone
	}
	for _, f := range zr.File {
		switch f.Name {
		case "xl/workbook.xml":
			return officeXLSX
		case "ppt/presentation.xml":
			return officePPTX
		case "word/document.xml":
			return officeDOCX
		}
	}
	return officeNone
}

// officeRequest narrows a spreadsheet read.
type officeRequest struct {
	Sheet   string // one sheet by name; empty means every sheet
	FromRow int    // 1-based, inclusive; 0 means from the top
	ToRow   int    // 1-based, inclusive; 0 means the default span
}

// parseRowRange reads "301-600", "301-" or "450".
func parseRowRange(s string) (from, to int, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, nil
	}
	a, b, isRange := strings.Cut(s, "-")
	from, err = strconv.Atoi(strings.TrimSpace(a))
	if err != nil || from < 1 {
		return 0, 0, fmt.Errorf("rows must look like \"301-600\"")
	}
	if !isRange {
		return from, from, nil
	}
	if strings.TrimSpace(b) == "" {
		return from, 0, nil
	}
	to, err = strconv.Atoi(strings.TrimSpace(b))
	if err != nil || to < from {
		return 0, 0, fmt.Errorf("rows must look like \"301-600\"")
	}
	return from, to, nil
}

// extractOffice turns an Office file into plain text for the model.
func extractOffice(data []byte, kind officeKind, req officeRequest) (string, error) {
	switch kind {
	case officeLegacy:
		return "", errOfficeLegacy
	case officeXLSX:
		return extractXLSX(data, req)
	case officePPTX:
		return extractPPTX(data)
	case officeDOCX:
		return extractDOCX(data)
	}
	return "", ErrParserUnsupported
}

// --- shared output buffer ---

// officeOut collects text up to officeMaxTextBytes.
type officeOut struct {
	b    strings.Builder
	full bool
}

func (o *officeOut) line(s string) bool {
	if o.full {
		return false
	}
	if o.b.Len()+len(s)+1 > officeMaxTextBytes {
		o.full = true
		return false
	}
	o.b.WriteString(s)
	o.b.WriteByte('\n')
	return true
}

// note appends a closing remark even when the limit was reached, so the
// model always learns what it did not see.
func (o *officeOut) note(s string) {
	o.b.WriteString("\n")
	o.b.WriteString(s)
	o.b.WriteByte('\n')
}

func (o *officeOut) String() string { return strings.TrimRight(o.b.String(), "\n") }

// officeCell keeps a cell on one line and out of the column separator.
func officeCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "|", "/")
	return strings.TrimSpace(s)
}

// --- Excel ---

// excelSerialFirst and excelSerialLast bound the bare numbers that may be a
// date typed into a plain-number cell: 01/01/2020 to 31/12/2035.
const (
	excelSerialFirst = 43831
	excelSerialLast  = 49674
)

// excelCell prints one Excel cell. A cell formatted as a date already comes
// out as a date. A date typed into a plain-number cell (WPS files do this,
// 2026-11-25: "đến ngày 46207") is stored and shown as its serial number, so
// a bare whole number in the range of recent dates gets the date it would be
// added after it — "46207 [as a date: 04/07/2026]" — and the reader, who sees
// the column header, judges. Numbers with any formatting ("46,207") are left
// alone: their format says they are not dates.
func excelCell(s string) string {
	s = officeCell(s)
	if len(s) != 5 { // every serial in the range has five digits
		return s
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < excelSerialFirst || n > excelSerialLast {
		return s
	}
	d := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
	return s + " [as a date: " + d.Format("02/01/2006") + "]"
}

type sheetInfo struct {
	name   string
	hidden bool
	rows   int // last row with any value
	cols   int // widest row
}

func extractXLSX(data []byte, req officeRequest) (string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{
		UnzipSizeLimit:    officeMaxTotalBytes,
		UnzipXMLSizeLimit: 16 << 20,
	})
	if err != nil {
		if errors.Is(err, excelize.ErrWorkbookPassword) || errors.Is(err, excelize.ErrWorkbookFileFormat) {
			return "", errOfficeLegacy
		}
		return "", fmt.Errorf("cannot open the workbook: %w", err)
	}
	defer f.Close()

	names := f.GetSheetList()
	if len(names) == 0 {
		return "", ErrParserEmpty
	}
	if req.Sheet == "" && req.FromRow > 0 {
		if len(names) != 1 {
			return "", fmt.Errorf("rows needs a sheet name too; the sheets are: %s", quoteList(names))
		}
		req.Sheet = names[0]
	}
	if req.Sheet != "" {
		found := ""
		for _, n := range names {
			if strings.EqualFold(strings.TrimSpace(n), strings.TrimSpace(req.Sheet)) {
				found = n
				break
			}
		}
		if found == "" {
			return "", fmt.Errorf("no sheet named %q; the sheets are: %s", req.Sheet, quoteList(names))
		}
		req.Sheet = found
	}

	// First pass: the size of every sheet, so the overview is honest about
	// what is not shown.
	infos := make([]sheetInfo, 0, len(names))
	for _, n := range names {
		info := sheetInfo{name: n}
		if visible, err := f.GetSheetVisible(n); err == nil {
			info.hidden = !visible
		}
		if err := scanSheet(f, n, func(row int, cells []string) bool {
			info.rows = row
			info.cols = max(info.cols, len(cells))
			return true
		}); err != nil {
			return "", fmt.Errorf("cannot read sheet %q: %w", n, err)
		}
		infos = append(infos, info)
	}

	var out officeOut
	out.line(fmt.Sprintf("Excel workbook, %d sheet(s):", len(infos)))
	for _, s := range infos {
		h := ""
		if s.hidden {
			h = " (hidden)"
		}
		out.line(fmt.Sprintf("- %q%s: %d rows × %d columns", s.name, h, s.rows, s.cols))
	}

	var notShown []string
	for _, s := range infos {
		if req.Sheet != "" && s.name != req.Sheet {
			continue
		}
		if out.full {
			if s.rows > 0 {
				notShown = append(notShown, fmt.Sprintf("sheet %q, all %d rows (sheet=%q rows=\"1-%d\")",
					s.name, s.rows, s.name, min(s.rows, officeDefaultSheetRows)))
			}
			continue
		}
		from, to := 1, min(s.rows, officeDefaultSheetRows)
		if req.FromRow > 0 {
			from = req.FromRow
			switch {
			case req.ToRow == 0:
				to = from + officeDefaultSheetRows - 1
			case req.ToRow-from+1 > officeMaxRowSpan:
				to = from + officeMaxRowSpan - 1
			default:
				to = req.ToRow
			}
			to = min(to, s.rows)
		}
		out.line("")
		if s.rows == 0 {
			out.line(fmt.Sprintf("=== Sheet %q: empty ===", s.name))
			continue
		}
		if from > s.rows {
			out.line(fmt.Sprintf("=== Sheet %q has only %d rows ===", s.name, s.rows))
			continue
		}
		out.line(fmt.Sprintf("=== Sheet %q — rows %d–%d of %d (first column is the row number) ===", s.name, from, to, s.rows))
		last := from - 1
		if err := scanSheet(f, s.name, func(row int, cells []string) bool {
			if row < from {
				return true
			}
			if row > to {
				return false
			}
			parts := make([]string, 0, len(cells)+1)
			parts = append(parts, strconv.Itoa(row))
			for _, c := range cells {
				parts = append(parts, excelCell(c))
			}
			if !out.line(strings.Join(parts, " | ")) {
				return false
			}
			last = row
			return true
		}); err != nil {
			return "", fmt.Errorf("cannot read sheet %q: %w", s.name, err)
		}
		if out.full || to < s.rows {
			next := max(last+1, from)
			if out.full || next <= s.rows {
				notShown = append(notShown, fmt.Sprintf("sheet %q rows %d–%d (sheet=%q rows=\"%d-%d\")",
					s.name, next, s.rows, s.name, next, min(s.rows, next+officeDefaultSheetRows-1)))
			}
		}
	}
	if len(notShown) > 0 {
		out.note("[Not shown yet: " + strings.Join(notShown, "; ") +
			". Call read_document again with those sheet and rows values to read more. Formulas show the value last saved in the file.]")
	}
	return out.String(), nil
}

// scanSheet walks a sheet row by row (row numbers are 1-based and include
// empty rows) until fn returns false.
func scanSheet(f *excelize.File, sheet string, fn func(row int, cells []string) bool) error {
	rows, err := f.Rows(sheet)
	if err != nil {
		return err
	}
	defer rows.Close()
	row := 0
	for rows.Next() {
		row++
		cells, err := rows.Columns()
		if err != nil {
			return err
		}
		if !anyValue(cells) {
			continue
		}
		if !fn(row, cells) {
			return nil
		}
	}
	return rows.Error()
}

func anyValue(cells []string) bool {
	for _, c := range cells {
		if strings.TrimSpace(c) != "" {
			return true
		}
	}
	return false
}

func quoteList(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = strconv.Quote(n)
	}
	return strings.Join(q, ", ")
}

// --- zip helpers for PowerPoint and Word ---

type officeZip struct {
	files map[string]*zip.File
	read  int64
}

func openOfficeZip(data []byte) (*officeZip, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a readable Office file: %w", err)
	}
	z := &officeZip{files: make(map[string]*zip.File, len(zr.File))}
	for _, f := range zr.File {
		z.files[f.Name] = f
	}
	return z, nil
}

// part returns one file from the archive, refusing oversized content.
func (z *officeZip) part(name string) ([]byte, error) {
	f, ok := z.files[name]
	if !ok {
		return nil, fmt.Errorf("missing part %s", name)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, officeMaxPartBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > officeMaxPartBytes {
		return nil, fmt.Errorf("part %s is too large", name)
	}
	z.read += int64(len(b))
	if z.read > officeMaxTotalBytes {
		return nil, errors.New("the file unpacks to too much data")
	}
	return b, nil
}

type relationship struct {
	ID     string `xml:"Id,attr"`
	Type   string `xml:"Type,attr"`
	Target string `xml:"Target,attr"`
}

// rels reads the relationships of part (e.g. ppt/slides/slide1.xml) keyed by
// id, with targets resolved to archive paths.
func (z *officeZip) rels(part string) map[string]relationship {
	dir, file := path.Split(part)
	b, err := z.part(dir + "_rels/" + file + ".rels")
	if err != nil {
		return nil
	}
	var doc struct {
		Rels []relationship `xml:"Relationship"`
	}
	if xml.Unmarshal(b, &doc) != nil {
		return nil
	}
	out := make(map[string]relationship, len(doc.Rels))
	for _, r := range doc.Rels {
		if strings.HasPrefix(r.Target, "/") {
			r.Target = strings.TrimPrefix(r.Target, "/")
		} else {
			r.Target = path.Clean(path.Join(dir, r.Target))
		}
		out[r.ID] = r
	}
	return out
}

// --- PowerPoint ---

func extractPPTX(data []byte) (string, error) {
	z, err := openOfficeZip(data)
	if err != nil {
		return "", err
	}
	pres, err := z.part("ppt/presentation.xml")
	if err != nil {
		return "", err
	}
	// Slide order is the order in presentation.xml, not the file names.
	var doc struct {
		Slides []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sldIdLst>sldId"`
	}
	if err := xml.Unmarshal(pres, &doc); err != nil {
		return "", fmt.Errorf("cannot read the presentation: %w", err)
	}
	rels := z.rels("ppt/presentation.xml")

	var out officeOut
	out.line(fmt.Sprintf("PowerPoint presentation, %d slide(s).", len(doc.Slides)))
	stoppedAt := 0
	for i, s := range doc.Slides {
		rel, ok := rels[s.RID]
		if !ok {
			continue
		}
		b, err := z.part(rel.Target)
		if err != nil {
			continue
		}
		slide := parseDrawingML(b)
		header := fmt.Sprintf("--- Slide %d", i+1)
		if slide.hidden {
			header += " (hidden)"
		}
		if slide.pictures > 0 {
			header += fmt.Sprintf(" · %d picture(s), not read", slide.pictures)
		}
		out.line("")
		if !out.line(header + " ---") {
			stoppedAt = i + 1
			break
		}
		for _, l := range slide.lines {
			out.line(l)
		}
		for _, nr := range z.rels(rel.Target) {
			if !strings.HasSuffix(nr.Type, "/notesSlide") {
				continue
			}
			if nb, err := z.part(nr.Target); err == nil {
				if notes := parseDrawingML(nb); len(notes.lines) > 0 {
					out.line("Notes: " + strings.Join(notes.lines, " / "))
				}
			}
		}
		if out.full {
			stoppedAt = i + 1
			break
		}
	}
	if stoppedAt > 0 {
		out.note(fmt.Sprintf("[Stopped inside slide %d of %d: the text limit was reached.]", stoppedAt, len(doc.Slides)))
	}
	return out.String(), nil
}

type drawingText struct {
	lines    []string
	pictures int
	hidden   bool
}

// parseDrawingML pulls the text out of a slide or notes part: one line per
// paragraph, table rows as "a | b | c", titles marked with "#". Fields
// (slide numbers, dates) are skipped.
func parseDrawingML(b []byte) drawingText {
	var res drawingText
	dec := xml.NewDecoder(bytes.NewReader(b))
	var (
		para     strings.Builder
		cell     strings.Builder
		rowCells []string
		inField  int
		inCell   bool
		shape    []string
		isTitle  bool
		inShape  int
	)
	flushShape := func() {
		for i, l := range shape {
			if i == 0 && isTitle {
				l = "# " + l
			}
			res.lines = append(res.lines, l)
		}
		shape = nil
		isTitle = false
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "sld":
				for _, a := range t.Attr {
					if a.Name.Local == "show" && (a.Value == "0" || a.Value == "false") {
						res.hidden = true
					}
				}
			case "sp":
				inShape++
			case "ph":
				for _, a := range t.Attr {
					if a.Name.Local == "type" && (a.Value == "title" || a.Value == "ctrTitle") {
						isTitle = true
					}
				}
			case "pic":
				res.pictures++
			case "fld":
				inField++
			case "tr":
				rowCells = nil
			case "tc":
				inCell = true
				cell.Reset()
			case "p":
				para.Reset()
			case "t":
				if inField > 0 {
					continue
				}
				var s string
				if err := dec.DecodeElement(&s, &t); err == nil {
					if inCell {
						cell.WriteString(s)
					} else {
						para.WriteString(s)
					}
				}
			case "br":
				if inCell {
					cell.WriteString(" ")
				} else {
					para.WriteString(" ")
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "fld":
				inField--
			case "p":
				if inCell {
					if cell.Len() > 0 {
						cell.WriteString(" ")
					}
					continue
				}
				if line := strings.TrimSpace(para.String()); line != "" {
					if inShape > 0 {
						shape = append(shape, line)
					} else {
						res.lines = append(res.lines, line)
					}
				}
				para.Reset()
			case "tc":
				rowCells = append(rowCells, officeCell(cell.String()))
				inCell = false
			case "tr":
				if anyValue(rowCells) {
					res.lines = append(res.lines, strings.Join(rowCells, " | "))
				}
			case "sp":
				inShape--
				if inShape == 0 {
					flushShape()
				}
			}
		}
	}
	flushShape()
	return res
}

// --- Word ---

func extractDOCX(data []byte) (string, error) {
	z, err := openOfficeZip(data)
	if err != nil {
		return "", err
	}
	b, err := z.part("word/document.xml")
	if err != nil {
		return "", err
	}
	var out officeOut
	dec := xml.NewDecoder(bytes.NewReader(b))
	var (
		para     strings.Builder
		heading  bool
		rowCells []string
		cell     strings.Builder
		depth    int // table nesting
	)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tbl":
				depth++
			case "tr":
				if depth == 1 {
					rowCells = nil
				}
			case "tc":
				if depth == 1 {
					cell.Reset()
				}
			case "p":
				para.Reset()
				heading = false
			case "pStyle":
				for _, a := range t.Attr {
					if a.Name.Local == "val" && (strings.HasPrefix(strings.ToLower(a.Value), "heading") || strings.EqualFold(a.Value, "Title")) {
						heading = true
					}
				}
			case "t":
				var s string
				if err := dec.DecodeElement(&s, &t); err == nil {
					para.WriteString(s)
				}
			case "tab":
				para.WriteString("\t")
			case "br", "cr":
				para.WriteString(" ")
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p":
				line := strings.TrimSpace(para.String())
				para.Reset()
				if line == "" {
					continue
				}
				if depth > 0 {
					if cell.Len() > 0 {
						cell.WriteString(" ")
					}
					cell.WriteString(line)
					continue
				}
				if heading {
					line = "# " + line
				}
				if !out.line(line) {
					return truncatedDoc(&out), nil
				}
			case "tc":
				if depth == 1 {
					rowCells = append(rowCells, officeCell(cell.String()))
				}
			case "tr":
				if depth == 1 && anyValue(rowCells) {
					if !out.line(strings.Join(rowCells, " | ")) {
						return truncatedDoc(&out), nil
					}
				}
			case "tbl":
				depth--
			}
		}
	}
	if strings.TrimSpace(out.String()) == "" {
		return "", ErrParserEmpty
	}
	return out.String(), nil
}

func truncatedDoc(out *officeOut) string {
	out.note("[... stopped here: the text limit was reached ...]")
	return out.String()
}
