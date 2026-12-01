package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// workbook builds a two-sheet workbook: 350 customers and a hidden sheet.
func workbook(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	const s = "Khách hàng"
	if err := f.SetSheetName("Sheet1", s); err != nil {
		t.Fatal(err)
	}
	_ = f.SetSheetRow(s, "A1", &[]any{"Tên", "SĐT", "Ghi chú", "Ngày"})
	for i := 2; i <= 351; i++ {
		_ = f.SetSheetRow(s, fmt.Sprintf("A%d", i), &[]any{fmt.Sprintf("Khách %d", i-1), fmt.Sprintf("09%08d", i)})
	}
	_ = f.SetCellValue(s, "C2", "gọi lại\nsáng mai | gấp")
	_ = f.SetCellValue(s, "D2", 46349) // a date serial
	style, _ := f.NewStyle(&excelize.Style{NumFmt: 14})
	_ = f.SetCellStyle(s, "D2", "D2", style)
	if _, err := f.NewSheet("Ẩn"); err != nil {
		t.Fatal(err)
	}
	_ = f.SetCellValue("Ẩn", "A1", "lương")
	_ = f.SetSheetVisible("Ẩn", false)
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipOf(t *testing.T, parts map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range parts {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const (
	nsA = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	nsP = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	nsR = `xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	nsW = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
)

// presentation has two slides whose file names run opposite to their order.
func presentation(t *testing.T) []byte {
	return zipOf(t, map[string]string{
		"ppt/presentation.xml": `<p:presentation ` + nsP + ` ` + nsR + `><p:sldIdLst>
			<p:sldId id="256" r:id="rId7"/><p:sldId id="257" r:id="rId8"/></p:sldIdLst></p:presentation>`,
		"ppt/_rels/presentation.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
			<Relationship Id="rId7" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide2.xml"/>
			<Relationship Id="rId8" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/>
		</Relationships>`,
		"ppt/slides/slide2.xml": `<p:sld ` + nsP + ` ` + nsA + `><p:cSld><p:spTree>
			<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:txBody><a:p><a:r><a:t>Bảng giá A&amp;K Tower</a:t></a:r></a:p></p:txBody></p:sp>
			<p:sp><p:txBody><a:p><a:r><a:t>Căn 2PN từ </a:t></a:r><a:r><a:t>3,2 tỷ</a:t></a:r></a:p><a:p><a:fld type="slidenum"><a:t>1</a:t></a:fld></a:p></p:txBody></p:sp>
			<p:graphicFrame><a:graphic><a:graphicData><a:tbl>
				<a:tr><a:tc><a:txBody><a:p><a:r><a:t>Loại</a:t></a:r></a:p></a:txBody></a:tc><a:tc><a:txBody><a:p><a:r><a:t>Giá</a:t></a:r></a:p></a:txBody></a:tc></a:tr>
				<a:tr><a:tc><a:txBody><a:p><a:r><a:t>2PN</a:t></a:r></a:p></a:txBody></a:tc><a:tc><a:txBody><a:p><a:r><a:t>3,2 tỷ</a:t></a:r></a:p></a:txBody></a:tc></a:tr>
			</a:tbl></a:graphicData></a:graphic></p:graphicFrame>
			<p:pic/></p:spTree></p:cSld></p:sld>`,
		"ppt/slides/_rels/slide2.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
			<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/notesSlide" Target="../notesSlides/notesSlide1.xml"/>
		</Relationships>`,
		"ppt/notesSlides/notesSlide1.xml": `<p:notes ` + nsP + ` ` + nsA + `><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>Nhấn mạnh chính sách chiết khấu</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:notes>`,
		"ppt/slides/slide1.xml": `<p:sld ` + nsP + ` ` + nsA + ` show="0"><p:cSld><p:spTree>
			<p:sp><p:txBody><a:p><a:r><a:t>Cảm ơn</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`,
	})
}

func wordDoc(t *testing.T) []byte {
	return zipOf(t, map[string]string{
		"word/document.xml": `<w:document ` + nsW + `><w:body>
			<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Hợp đồng đặt cọc</w:t></w:r></w:p>
			<w:p><w:r><w:t xml:space="preserve">Bên A: </w:t></w:r><w:r><w:tab/><w:t>Công ty HS</w:t></w:r></w:p>
			<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Đợt</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>Số tiền</w:t></w:r></w:p></w:tc></w:tr>
			<w:tr><w:tc><w:p><w:r><w:t>1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>50 triệu</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
		</w:body></w:document>`,
	})
}

func TestDetectOfficeLooksAtTheBytes(t *testing.T) {
	ole := append([]byte{}, oleMagic...)
	cases := []struct {
		name, mime, ext string
		data            []byte
		want            officeKind
	}{
		{"xlsx sent as octet-stream", "application/octet-stream", ".xlsx", workbook(t), officeXLSX},
		{"pptx", mimePPTX, ".pptx", presentation(t), officePPTX},
		{"docx", mimeDOCX, ".docx", wordDoc(t), officeDOCX},
		{"old .xls given the new mime", mimeXLSX, ".xls", ole, officeLegacy},
		{"old .xls as octet-stream", "application/octet-stream", ".xls", ole, officeLegacy},
		{"an unnamed OLE blob", "application/octet-stream", "", ole, officeNone},
		{"a plain zip", "application/zip", ".zip", zipOf(t, map[string]string{"a.txt": "x"}), officeNone},
		{"a pdf", "application/pdf", ".pdf", []byte("%PDF-1.4"), officeNone},
	}
	for _, c := range cases {
		if got := detectOffice(c.mime, c.ext, c.data); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestExcelIsReadSheetBySheet(t *testing.T) {
	text, err := extractXLSX(workbook(t), officeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"Khách hàng": 351 rows × 4 columns`,
		`"Ẩn" (hidden): 1 rows × 1 columns`,
		"1 | Tên | SĐT | Ghi chú | Ngày",
		"2 | Khách 1 | 0900000002 | gọi lại sáng mai / gấp | ",
		"300 | Khách 299",
		`rows 301–351`,
		`rows="301-351"`,
		"1 | lương",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "301 | Khách 300") {
		t.Error("rows past the default window were shown")
	}
	if strings.Contains(text, "| 46349") {
		t.Error("a date was shown as its serial number")
	}
}

func TestExcelReadsTheRangeAskedFor(t *testing.T) {
	text, err := extractXLSX(workbook(t), officeRequest{Sheet: "khách hàng", FromRow: 340, ToRow: 345})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "340 | Khách 339") || !strings.Contains(text, "345 | Khách 344") || strings.Contains(text, "346 | ") {
		t.Errorf("range not respected:\n%s", text)
	}
	if strings.Contains(text, "lương") {
		t.Error("another sheet's rows leaked into a one-sheet read")
	}
	if _, err := extractXLSX(workbook(t), officeRequest{Sheet: "Không có"}); err == nil || !strings.Contains(err.Error(), `"Khách hàng"`) {
		t.Errorf("an unknown sheet must name the real ones: %v", err)
	}
	if _, err := extractXLSX(workbook(t), officeRequest{FromRow: 2}); err == nil {
		t.Error("rows without a sheet in a two-sheet workbook must be refused")
	}
}

func TestPowerPointIsReadInSlideOrder(t *testing.T) {
	text, err := extractPPTX(presentation(t))
	if err != nil {
		t.Fatal(err)
	}
	first := strings.Index(text, "# Bảng giá A&K Tower")
	second := strings.Index(text, "Cảm ơn")
	if first < 0 || second < 0 || first > second {
		t.Fatalf("slides out of order or missing:\n%s", text)
	}
	for _, want := range []string{
		"--- Slide 1 · 1 picture(s), not read ---",
		"Căn 2PN từ 3,2 tỷ",
		"Loại | Giá",
		"2PN | 3,2 tỷ",
		"Notes: Nhấn mạnh chính sách chiết khấu",
		"--- Slide 2 (hidden) ---",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\n1\n") {
		t.Error("the slide-number field was read as text")
	}
}

func TestWordIsReadWithHeadingsAndTables(t *testing.T) {
	text, err := extractDOCX(wordDoc(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# Hợp đồng đặt cọc", "Bên A: \tCông ty HS", "Đợt | Số tiền", "1 | 50 triệu"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestRowRangeParsing(t *testing.T) {
	for in, want := range map[string][2]int{"": {0, 0}, "301-600": {301, 600}, "450": {450, 450}, " 10 - 20 ": {10, 20}, "5-": {5, 0}} {
		from, to, err := parseRowRange(in)
		if err != nil || from != want[0] || to != want[1] {
			t.Errorf("%q: got %d-%d %v", in, from, to, err)
		}
	}
	for _, bad := range []string{"0-5", "a-b", "9-3"} {
		if _, _, err := parseRowRange(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// read_document reads Office files itself, and only for the company's people.
func TestReadDocumentReadsOfficeFilesForStaffOnly(t *testing.T) {
	workspace := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(workspace, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("khach.xlsx", workbook(t))
	write("cu.xls", append(append([]byte{}, oleMagic...), make([]byte, 64)...))
	tool := NewReadDocumentTool(emptyRegistry(), nil)
	base := WithToolWorkspace(context.Background(), workspace)
	base = store.WithAgentID(base, uuid.New())
	as := func(p *store.VerifiedPerson) context.Context {
		c := store.WithSenderID(base, "3660131393823819935")
		if p != nil {
			c = store.WithVerifiedPerson(c, p)
		}
		return c
	}
	staff := as(&store.VerifiedPerson{UserID: "HS0016", Level: "nhan-vien"})

	res := tool.Execute(staff, map[string]any{"prompt": "đọc", "path": "khach.xlsx", "sheet": "Khách hàng", "rows": "2-3"})
	if res.IsError || !strings.Contains(res.ForLLM, "2 | Khách 1") || res.Usage != nil {
		t.Fatalf("staff read failed: %+v", res)
	}
	res = tool.Execute(staff, map[string]any{"prompt": "đọc", "path": "cu.xls"})
	if !res.IsError || !strings.Contains(res.ForLLM, "Save As") {
		t.Errorf("an old .xls must ask for a resave: %s", res.ForLLM)
	}
	for name, c := range map[string]context.Context{
		"a stranger":         as(nil),
		"an outsider":        as(&store.VerifiedPerson{UserID: "HS0012", ExternalGroup: "ban-be"}),
		"a former colleague": as(&store.VerifiedPerson{UserID: "HS0020", Level: "nghi-viec"}),
	} {
		if res := tool.Execute(c, map[string]any{"prompt": "đọc", "path": "khach.xlsx"}); !res.IsError || strings.Contains(res.ForLLM, "Khách 1") {
			t.Errorf("%s read a company file: %s", name, res.ForLLM)
		}
	}
	// A background job (no sender) may read.
	if res := tool.Execute(base, map[string]any{"prompt": "đọc", "path": "khach.xlsx"}); res.IsError {
		t.Errorf("background read refused: %s", res.ForLLM)
	}
}

// A date typed into a plain-number cell shows its serial; the date it would
// be is added beside it. Formatted numbers and real date cells are untouched.
func TestExcelBareSerialGetsItsDate(t *testing.T) {
	f := excelize.NewFile()
	f.SetCellValue("Sheet1", "A1", "Ngày")
	f.SetCellValue("Sheet1", "A2", 46207) // General: how WPS stored "04/07/2026"
	f.SetCellValue("Sheet1", "B2", 46207)
	thousands, _ := f.NewStyle(&excelize.Style{NumFmt: 3}) // #,##0
	f.SetCellStyle("Sheet1", "B2", "B2", thousands)
	f.SetCellValue("Sheet1", "C2", 46207)
	date, _ := f.NewStyle(&excelize.Style{NumFmt: 14})
	f.SetCellStyle("Sheet1", "C2", "C2", date)
	f.SetCellValue("Sheet1", "D2", 1500000) // a price, not a date
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	out, err := extractXLSX(buf.Bytes(), officeRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "2 | 46207 [as a date: 04/07/2026] | 46,207 | 07-04-26 | 1500000") {
		t.Errorf("row 2 not as expected:\n%s", out)
	}
}
