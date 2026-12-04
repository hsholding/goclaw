package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

// Limits keep one call from producing a workbook that is slow to build or
// too large to send through a chat channel.
const (
	exportExcelMaxSheets    = 10
	exportExcelMaxRows      = 20000
	exportExcelMaxCols      = 100
	exportExcelMaxCells     = 200000
	exportExcelMaxCellRunes = 32767 // Excel's own cell text limit
	exportExcelMaxNameRunes = 80
	exportExcelDir          = "exports"
	exportExcelMime         = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

// ExportExcelTool builds an .xlsx workbook from table data the model passes
// as JSON and delivers it in the current chat. It exists so spreadsheets
// never need the shell: the model supplies the data, Go writes the file.
// Output goes only to <workspace>/exports/ under a sanitised name and never
// overwrites an existing file.
type ExportExcelTool struct {
	workspace string
}

// NewExportExcelTool creates an ExportExcelTool bound to the given workspace.
func NewExportExcelTool(workspace string) *ExportExcelTool {
	return &ExportExcelTool{workspace: workspace}
}

func (t *ExportExcelTool) Name() string { return "export_excel" }

func (t *ExportExcelTool) Description() string {
	return "Create an Excel (.xlsx) file from table data and send it as an attachment in the current chat. " +
		"Use this for every spreadsheet/Excel request instead of exec or Python. Pass the data as JSON: one or more sheets, " +
		"each with column headers and rows. The file is saved under exports/ in the workspace and delivered automatically — " +
		"do NOT send it again with send_file or message. Pass phone numbers, IDs and codes as strings so leading zeros survive; " +
		"pass amounts as numbers. Text is stored as text (a value starting with = is not run as a formula)."
}

func (t *ExportExcelTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"filename": map[string]any{
				"type":        "string",
				"description": "File name without folder, e.g. \"Bao cao cuoi ngay 13-11\". .xlsx is added.",
			},
			"sheets": map[string]any{
				"type":        "array",
				"description": fmt.Sprintf("Sheets in order (1-%d).", exportExcelMaxSheets),
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name": map[string]any{
							"type":        "string",
							"description": "Sheet tab name (max 31 characters).",
						},
						"headers": map[string]any{
							"type":        "array",
							"description": "Column titles for the first row.",
							"items":       map[string]any{"type": "string"},
						},
						"rows": map[string]any{
							"type":        "array",
							"description": "Data rows; each row is an array of cell values (string, number, boolean or null).",
							"items":       map[string]any{"type": "array", "items": map[string]any{}},
						},
					},
					"required": []string{"headers", "rows"},
				},
			},
			"caption": map[string]any{
				"type":        "string",
				"description": "Optional text sent with the file.",
			},
		},
		"required": []string{"filename", "sheets"},
	}
}

type exportSheet struct {
	name    string
	headers []string
	rows    [][]any
}

func (t *ExportExcelTool) Execute(ctx context.Context, args map[string]any) *Result {
	if IsDelegationArtifactRun(ctx) {
		return ErrorResult("delegation files are published only after the delegated run completes")
	}
	filename, _ := args["filename"].(string)
	caption, _ := args["caption"].(string)
	sheets, err := parseExportSheets(args["sheets"])
	if err != nil {
		return ErrorResult(err.Error())
	}
	base := sanitizeExportFilename(filename)

	workspace := ToolWorkspaceFromCtx(ctx)
	if workspace == "" {
		workspace = t.workspace
	}
	if workspace == "" {
		return ErrorResult("no workspace to save the file in")
	}
	dir := filepath.Join(workspace, exportExcelDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return ErrorResult(fmt.Sprintf("failed to create %s: %v", exportExcelDir, err))
	}
	path, err := reserveExportPath(dir, base)
	if err != nil {
		return ErrorResult(err.Error())
	}

	rowCount, err := writeExcelWorkbook(path, sheets)
	if err != nil {
		_ = os.Remove(path)
		return ErrorResult(fmt.Sprintf("failed to build the Excel file: %v", err))
	}

	media := bus.MediaFile{Path: path, Filename: filepath.Base(path), MimeType: exportExcelMime, Caption: caption}
	if dm := DeliveredMediaFromCtx(ctx); dm != nil {
		dm.Mark(path)
	}
	rel := filepath.ToSlash(filepath.Join(exportExcelDir, filepath.Base(path)))
	result := SilentResult(fmt.Sprintf(
		"Excel file created: %s (%d sheet(s), %d data row(s)). It will be delivered to the user automatically — do NOT send it again.",
		rel, len(sheets), rowCount))
	result.Media = []bus.MediaFile{media}
	result.Deliverable = rel
	return result
}

// parseExportSheets validates the model's JSON against the limits above.
func parseExportSheets(raw any) ([]exportSheet, error) {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil, errors.New("sheets is required: an array with at least one sheet")
	}
	if len(list) > exportExcelMaxSheets {
		return nil, fmt.Errorf("too many sheets: %d (max %d)", len(list), exportExcelMaxSheets)
	}
	out := make([]exportSheet, 0, len(list))
	used := map[string]bool{}
	cells := 0
	for i, item := range list {
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("sheet %d must be an object with headers and rows", i+1)
		}
		s := exportSheet{name: uniqueSheetName(sanitizeSheetName(fmt.Sprint(valueOr(obj["name"], ""))), i+1, used)}
		if hs, ok := obj["headers"].([]any); ok {
			for _, h := range hs {
				s.headers = append(s.headers, cellText(h))
			}
		}
		rows, _ := obj["rows"].([]any)
		if len(rows) > exportExcelMaxRows {
			return nil, fmt.Errorf("sheet %q has %d rows (max %d)", s.name, len(rows), exportExcelMaxRows)
		}
		width := len(s.headers)
		for r, row := range rows {
			vals, ok := row.([]any)
			if !ok {
				return nil, fmt.Errorf("sheet %q row %d must be an array of cell values", s.name, r+1)
			}
			width = max(width, len(vals))
			cells += len(vals)
			s.rows = append(s.rows, vals)
		}
		if width == 0 {
			return nil, fmt.Errorf("sheet %q has no columns: give headers or rows", s.name)
		}
		if width > exportExcelMaxCols {
			return nil, fmt.Errorf("sheet %q has %d columns (max %d)", s.name, width, exportExcelMaxCols)
		}
		cells += len(s.headers)
		if cells > exportExcelMaxCells {
			return nil, fmt.Errorf("too much data: more than %d cells in total", exportExcelMaxCells)
		}
		out = append(out, s)
	}
	return out, nil
}

// writeExcelWorkbook writes the sheets to path and returns the data row count.
func writeExcelWorkbook(path string, sheets []exportSheet) (int, error) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	headerStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true},
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"#E7E6E6"}},
	})
	if err != nil {
		return 0, err
	}

	total := 0
	for i, s := range sheets {
		if i == 0 {
			if err := f.SetSheetName(f.GetSheetName(0), s.name); err != nil {
				return 0, err
			}
		} else if _, err := f.NewSheet(s.name); err != nil {
			return 0, err
		}

		widths := make([]int, 0, len(s.headers))
		track := func(col, runes int) {
			for len(widths) <= col {
				widths = append(widths, 0)
			}
			widths[col] = max(widths[col], runes)
		}

		next := 1
		if len(s.headers) > 0 {
			header := make([]any, len(s.headers))
			for c, h := range s.headers {
				header[c] = h
				track(c, utf8.RuneCountInString(h))
			}
			if err := f.SetSheetRow(s.name, "A1", &header); err != nil {
				return 0, err
			}
			last, _ := excelize.CoordinatesToCellName(len(s.headers), 1)
			if err := f.SetCellStyle(s.name, "A1", last, headerStyle); err != nil {
				return 0, err
			}
			next = 2
		}
		for _, row := range s.rows {
			vals := make([]any, len(row))
			for c, v := range row {
				vals[c] = cellValue(v)
				track(c, utf8.RuneCountInString(fmt.Sprint(valueOr(vals[c], ""))))
			}
			cell, _ := excelize.CoordinatesToCellName(1, next)
			if err := f.SetSheetRow(s.name, cell, &vals); err != nil {
				return 0, err
			}
			next++
			total++
		}

		for c, w := range widths {
			col, _ := excelize.ColumnNumberToName(c + 1)
			if err := f.SetColWidth(s.name, col, col, float64(min(max(w+2, 8), 60))); err != nil {
				return 0, err
			}
		}
		if len(s.headers) > 0 {
			if err := f.SetPanes(s.name, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
				return 0, err
			}
			if len(s.rows) > 0 {
				last, _ := excelize.CoordinatesToCellName(len(s.headers), next-1)
				if err := f.AutoFilter(s.name, "A1:"+last, nil); err != nil {
					return 0, err
				}
			}
		}
	}
	return total, f.SaveAs(path)
}

// cellValue maps a JSON value to what excelize should store. Strings stay
// strings (excelize never turns a string into a formula), objects and arrays
// are written as JSON text.
func cellValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return truncateRunes(x, exportExcelMaxCellRunes)
	case float64, bool, int, int64:
		return x
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return truncateRunes(fmt.Sprint(x), exportExcelMaxCellRunes)
		}
		return truncateRunes(string(b), exportExcelMaxCellRunes)
	}
}

func cellText(v any) string {
	if s, ok := cellValue(v).(string); ok {
		return s
	}
	return fmt.Sprint(valueOr(cellValue(v), ""))
}

func valueOr(v, fallback any) any {
	if v == nil {
		return fallback
	}
	return v
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// sanitizeExportFilename keeps letters (Vietnamese included), digits and a
// few separators, so the name cannot climb out of exports/ or hide an
// extension.
func sanitizeExportFilename(name string) string {
	name = strings.TrimSpace(name)
	if ext := filepath.Ext(name); strings.EqualFold(ext, ".xlsx") {
		name = strings.TrimSuffix(name, ext)
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '-', r == '_', r == '(', r == ')':
			b.WriteRune(r)
		case r == ' ', r == '.', r == ',':
			b.WriteRune(' ')
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	out = strings.Trim(out, "-_ ")
	out = truncateRunes(out, exportExcelMaxNameRunes)
	if out == "" {
		out = "export"
	}
	return out
}

// reserveExportPath picks a free name — "x.xlsx", then "x (2).xlsx"… — and
// creates it exclusively so two runs cannot claim the same file.
func reserveExportPath(dir, base string) (string, error) {
	return reserveExportPathExt(dir, base, ".xlsx")
}

// reserveExportPathExt is reserveExportPath for any extension (".png"…).
func reserveExportPathExt(dir, base, ext string) (string, error) {
	for n := 1; n <= 100; n++ {
		name := base + ext
		if n > 1 {
			name = fmt.Sprintf("%s (%d)%s", base, n, ext)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err == nil {
			_ = f.Close()
			return path, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("cannot create the file: %v", err)
		}
	}
	return "", fmt.Errorf("too many files named %q in %s", base, exportExcelDir)
}

// sanitizeSheetName applies Excel's sheet-name rules: no : \ / ? * [ ],
// not blank, at most 31 characters, no leading or trailing apostrophe.
func sanitizeSheetName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`:\/?*[]`, r) || unicode.IsControl(r) {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.Trim(name, "' ")
	return truncateRunes(name, 31)
}

func uniqueSheetName(name string, index int, used map[string]bool) string {
	if name == "" {
		name = fmt.Sprintf("Sheet%d", index)
	}
	candidate := name
	for n := 2; used[strings.ToLower(candidate)]; n++ {
		suffix := fmt.Sprintf(" (%d)", n)
		candidate = truncateRunes(name, 31-utf8.RuneCountInString(suffix)) + suffix
	}
	used[strings.ToLower(candidate)] = true
	return candidate
}

// ExcelMimeType is the media type of the .xlsx files written here.
const ExcelMimeType = exportExcelMime

// ExcelSheet is one sheet for WriteExcelFile. Cells may be strings (always
// stored as text, so a phone number keeps its leading 0), numbers, bools or
// nil.
type ExcelSheet struct {
	Name    string
	Headers []string
	Rows    [][]any
}

// WriteExcelFile writes the sheets as a new workbook in dir, named after name
// (sanitised; "x (2).xlsx" when "x.xlsx" exists — never an overwrite), and
// returns its path. It is the export_excel writer for background jobs that
// have no tool call to hang the file on.
func WriteExcelFile(dir, name string, sheets []ExcelSheet) (string, error) {
	if len(sheets) == 0 {
		return "", errors.New("no sheets")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	used := map[string]bool{}
	out := make([]exportSheet, 0, len(sheets))
	for i, s := range sheets {
		out = append(out, exportSheet{
			name:    uniqueSheetName(sanitizeSheetName(s.Name), i+1, used),
			headers: s.Headers,
			rows:    s.Rows,
		})
	}
	path, err := reserveExportPath(dir, sanitizeExportFilename(name))
	if err != nil {
		return "", err
	}
	if _, err := writeExcelWorkbook(path, out); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
