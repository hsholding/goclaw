package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func taiLieuWorkspace(t *testing.T, catalog string) string {
	t.Helper()
	ws := t.TempDir()
	for _, f := range []string{"dulieu/drive/CĂN DIEN HINH/STUDIO_AKIRA 01.png", "phap-ly/gpxd.pdf"} {
		p := filepath.Join(ws, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, TaiLieuCatalogFile), []byte(catalog), 0o644); err != nil {
		t.Fatal(err)
	}
	return ws
}

// rewriteCatalog replaces the catalogue and bumps its mtime so the change is
// seen even on filesystems with coarse timestamps.
func rewriteCatalog(t *testing.T, ws, body string, bump time.Duration) {
	t.Helper()
	p := filepath.Join(ws, TaiLieuCatalogFile)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(bump)
	_ = os.Chtimes(p, later, later)
}

const taiLieuTestCatalog = `[
 {"key":"mat-bang-studio","title":"Mặt bằng căn Studio","kind":"image","path":"dulieu/drive/CĂN DIEN HINH/STUDIO_AKIRA 01.png","when":"khách hỏi căn studio"},
 {"key":"gpxd","title":"Giấy phép xây dựng","kind":"file","path":"phap-ly/gpxd.pdf","when":"khách hỏi pháp lý"},
 {"key":"thoat","title":"Escape","kind":"file","path":"../outside.pdf","when":"x"},
 {"key":"tuyet-doi","title":"Abs","kind":"file","path":"/etc/hosts","when":"x"},
 {"key":"video","title":"Video dự án","kind":"video","url":"https://example.com/v.mp4","when":"khách muốn xem video"}
]`

func TestGuiTaiLieu_DescriptionListsCatalogue(t *testing.T) {
	ws := taiLieuWorkspace(t, taiLieuTestCatalog)
	tool := NewSendDocumentsTool(ws, "")
	d := tool.Description()
	for _, want := range []string{"mat-bang-studio: Mặt bằng căn Studio — khách hỏi căn studio", "gpxd: Giấy phép xây dựng"} {
		if !strings.Contains(d, want) {
			t.Errorf("description missing %q:\n%s", want, d)
		}
	}
	rewriteCatalog(t, ws, `[{"key":"moi","title":"Tài liệu mới","path":"phap-ly/gpxd.pdf"}]`, time.Minute)
	d = tool.Description()
	if !strings.Contains(d, "moi: Tài liệu mới") || strings.Contains(d, "gpxd:") {
		t.Errorf("description not refreshed:\n%s", d)
	}
}

func TestGuiTaiLieu_MissingCatalogue(t *testing.T) {
	tool := NewSendDocumentsTool(t.TempDir(), "")
	if d := tool.Description(); !strings.Contains(d, "(none yet)") {
		t.Errorf("description = %s", d)
	}
	if res := tool.Execute(context.Background(), map[string]any{"key": "gpxd"}); !res.IsError {
		t.Errorf("want error, got %+v", res)
	}
}

func TestGuiTaiLieu_MediaReturned(t *testing.T) {
	ws := taiLieuWorkspace(t, taiLieuTestCatalog)
	tool := NewSendDocumentsTool(ws, "")
	res := tool.Execute(context.Background(), map[string]any{
		"key":  []any{"mat-bang-studio", "gpxd", "video"},
		"note": "Dạ em gửi anh mặt bằng và giấy phép",
	})
	if res.IsError {
		t.Fatalf("error: %s", res.ForLLM)
	}
	if len(res.Media) != 2 {
		t.Fatalf("media = %d, want 2", len(res.Media))
	}
	if res.Media[0].Caption != "Dạ em gửi anh mặt bằng và giấy phép" || res.Media[1].Caption != "" {
		t.Errorf("captions = %q, %q", res.Media[0].Caption, res.Media[1].Caption)
	}
	if res.Media[0].MimeType != "image/png" || res.Media[1].MimeType != "application/pdf" {
		t.Errorf("mime = %q, %q", res.Media[0].MimeType, res.Media[1].MimeType)
	}
	if filepath.Base(res.Media[0].Path) != "STUDIO_AKIRA 01.png" {
		t.Errorf("path = %q", res.Media[0].Path)
	}
	if !strings.Contains(res.ForLLM, "https://example.com/v.mp4") {
		t.Errorf("link entry should be returned as text: %s", res.ForLLM)
	}
}

func TestGuiTaiLieu_UnknownKeyRefused(t *testing.T) {
	ws := taiLieuWorkspace(t, taiLieuTestCatalog)
	res := NewSendDocumentsTool(ws, "").Execute(context.Background(), map[string]any{"key": []any{"gpxd", "bang-gia-moi"}})
	if !res.IsError || !strings.Contains(res.ForLLM, "bang-gia-moi") || len(res.Media) != 0 {
		t.Fatalf("want refusal naming the key, got %+v", res)
	}
}

func TestGuiTaiLieu_PathEscapeRefused(t *testing.T) {
	ws := taiLieuWorkspace(t, taiLieuTestCatalog)
	_ = os.WriteFile(filepath.Join(filepath.Dir(ws), "outside.pdf"), []byte("x"), 0o644)
	tool := NewSendDocumentsTool(ws, "")
	for _, k := range []string{"thoat", "tuyet-doi"} {
		res := tool.Execute(context.Background(), map[string]any{"key": k})
		if !res.IsError || len(res.Media) != 0 {
			t.Errorf("%s: want refusal, got %+v", k, res)
		}
	}
	// A symlink inside the workspace that points outside it.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.pdf"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, "phap-ly", "lien-ket")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	rewriteCatalog(t, ws, `[{"key":"sym","title":"s","path":"phap-ly/lien-ket/secret.pdf"}]`, 2*time.Minute)
	res := tool.Execute(context.Background(), map[string]any{"key": "sym"})
	if !res.IsError || len(res.Media) != 0 {
		t.Errorf("symlink escape: want refusal, got %+v", res)
	}
}

func TestGuiTaiLieu_ExampleCatalogueParses(t *testing.T) {
	cat := parseTaiLieuCatalog(filepath.Join("..", "..", "docs", "examples", "tai-lieu-gui-khach.example.json"))
	if cat.err != nil {
		t.Fatal(cat.err)
	}
	if len(cat.entries) != 8 {
		t.Fatalf("entries = %d, want 8", len(cat.entries))
	}
	for _, e := range cat.entries {
		if filepath.IsAbs(e.Path) || strings.Contains(e.Path, "..") {
			t.Errorf("%s: bad path %q", e.Key, e.Path)
		}
	}
}

func TestGuiTaiLieu_MaxPerCall(t *testing.T) {
	ws := taiLieuWorkspace(t, taiLieuTestCatalog)
	res := NewSendDocumentsTool(ws, "").Execute(context.Background(), map[string]any{"key": "a,b,c,d,e"})
	if !res.IsError || !strings.Contains(res.ForLLM, "at most 4") {
		t.Fatalf("want limit error, got %+v", res)
	}
}
