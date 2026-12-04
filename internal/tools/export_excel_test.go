package tools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestExportExcelBuildsAndDeliversWorkbook(t *testing.T) {
	ws := t.TempDir()
	tool := NewExportExcelTool(ws)
	res := tool.Execute(context.Background(), map[string]any{
		"filename": "Báo cáo cuối ngày 13/11.xlsx",
		"caption":  "Báo cáo hôm nay",
		"sheets": []any{
			map[string]any{
				"name":    "Khách: mới?",
				"headers": []any{"Mã", "Tên", "Điện thoại", "Số tiền", "Ghi chú"},
				"rows": []any{
					[]any{"KH-004", "Lê Đức", "0844441116", 1500000.0, "=HYPERLINK(\"http://x\")"},
					[]any{"KH-005", "Tính Nguyễn", "0906683566", nil, true},
				},
			},
			map[string]any{"name": "Khách: mới?", "headers": []any{"A"}, "rows": []any{}},
		},
	})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}
	if len(res.Media) != 1 {
		t.Fatalf("expected one attachment, got %d", len(res.Media))
	}
	m := res.Media[0]
	if filepath.Dir(m.Path) != filepath.Join(ws, "exports") {
		t.Fatalf("file must be saved under exports/, got %s", m.Path)
	}
	if m.Filename != "Báo cáo cuối ngày 13-11.xlsx" || m.Caption != "Báo cáo hôm nay" || m.MimeType != exportExcelMime {
		t.Fatalf("unexpected media %+v", m)
	}

	f, err := excelize.OpenFile(m.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) != 2 || sheets[0] != "Khách- mới-" || sheets[1] != "Khách- mới- (2)" {
		t.Fatalf("sheet names: %v", sheets)
	}
	get := func(cell string) string {
		v, err := f.GetCellValue(sheets[0], cell)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if get("A1") != "Mã" || get("C2") != "0844441116" || get("D2") != "1500000" || get("E3") != "TRUE" {
		t.Fatalf("cells: A1=%q C2=%q D2=%q E3=%q", get("A1"), get("C2"), get("D2"), get("E3"))
	}
	// Text that looks like a formula stays text.
	if formula, _ := f.GetCellFormula(sheets[0], "E2"); formula != "" || !strings.HasPrefix(get("E2"), "=HYPERLINK") {
		t.Fatalf("E2 must be plain text, formula=%q value=%q", formula, get("E2"))
	}
	if typ, _ := f.GetCellType(sheets[0], "D2"); typ != excelize.CellTypeNumber && typ != excelize.CellTypeUnset {
		t.Fatalf("amount must be numeric, got type %v", typ)
	}
}

func TestExportExcelNeverOverwritesOrEscapes(t *testing.T) {
	ws := t.TempDir()
	tool := NewExportExcelTool(ws)
	args := map[string]any{
		"filename": "../../etc/passwd",
		"sheets":   []any{map[string]any{"headers": []any{"x"}, "rows": []any{[]any{1.0}}}},
	}
	first := tool.Execute(context.Background(), args)
	second := tool.Execute(context.Background(), args)
	if first.IsError || second.IsError {
		t.Fatalf("errors: %s / %s", first.ForLLM, second.ForLLM)
	}
	for _, r := range []*Result{first, second} {
		if filepath.Dir(r.Media[0].Path) != filepath.Join(ws, "exports") {
			t.Fatalf("escaped exports/: %s", r.Media[0].Path)
		}
	}
	if first.Media[0].Filename != "etc-passwd.xlsx" || second.Media[0].Filename != "etc-passwd (2).xlsx" {
		t.Fatalf("names: %s, %s", first.Media[0].Filename, second.Media[0].Filename)
	}
}

func TestExportExcelRejectsBadInput(t *testing.T) {
	tool := NewExportExcelTool(t.TempDir())
	tooMany := make([]any, exportExcelMaxSheets+1)
	for i := range tooMany {
		tooMany[i] = map[string]any{"headers": []any{"a"}, "rows": []any{}}
	}
	cases := map[string]map[string]any{
		"no sheets":        {"filename": "x"},
		"too many sheets":  {"filename": "x", "sheets": tooMany},
		"row not an array": {"filename": "x", "sheets": []any{map[string]any{"headers": []any{"a"}, "rows": []any{"oops"}}}},
		"no columns":       {"filename": "x", "sheets": []any{map[string]any{"rows": []any{}}}},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			if res := tool.Execute(context.Background(), args); !res.IsError {
				t.Fatalf("expected an error, got %s", res.ForLLM)
			}
		})
	}
}

func TestWriteExcelFileKeepsPhoneAsText(t *testing.T) {
	dir := t.TempDir()
	sheets := []ExcelSheet{
		{Name: "Khách", Headers: []string{"Tên", "SĐT", "Số lần"}, Rows: [][]any{{"An", "0912345678", 3}}},
		{Name: "Tổng hợp", Headers: []string{"Mục", "Giá trị"}, Rows: [][]any{{"Tổng", 1}}},
	}
	p1, err := WriteExcelFile(dir, "fb khach 04/12", sheets)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := WriteExcelFile(dir, "fb khach 04/12", sheets)
	if err != nil || p1 == p2 {
		t.Fatalf("second write must get a new name: %s %s %v", p1, p2, err)
	}
	f, err := excelize.OpenFile(p1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if got := f.GetSheetList(); len(got) != 2 || got[0] != "Khách" || got[1] != "Tổng hợp" {
		t.Fatalf("sheets = %v", got)
	}
	if v, _ := f.GetCellValue("Khách", "B2"); v != "0912345678" {
		t.Fatalf("phone = %q", v)
	}
	if typ, _ := f.GetCellType("Khách", "B2"); typ == excelize.CellTypeNumber {
		t.Fatal("phone must be stored as text")
	}
	if v, _ := f.GetCellValue("Khách", "C2"); v != "3" {
		t.Fatalf("count = %q", v)
	}
}
