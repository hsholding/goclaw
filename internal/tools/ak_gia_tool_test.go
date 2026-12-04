package tools

import (
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Staff-only values that must never reach a customer.
var akGiaSecrets = []string{"Sàn Bí Mật", "Nguyễn Đại Lý", "ak.internal", "Đã xác nhận", "2.795.000.000", "Bearer", "test-key"}

const akGiaFixture = `{
 "project":"DỰ ÁN A&K TOWER","syncedAt":"2026-11-18T03:00:00Z","source":{"ok":true,"closed":false},
 "summary":{"present":8,"byStatus":{"Available":6,"Deposited":1}},
 "units":[
  {"code":"A.12.07","towerName":"Akira (Tháp A)","floor":"12","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3,"netM2":60.1},"direction":"Đông Nam","view":"Hồ bơi","price":{"exVat":2800000000,"incVat":3080000000,"perM2ExVat":42879020},
   "allocatedAgent":"Nguyễn Đại Lý","link":"https://ak.internal/can/A.12.07"},
  {"code":"A.08.07","towerName":"Akira (Tháp A)","floor":"08","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3,"netM2":60.1},"direction":"Đông Nam","price":{"exVat":2790000000,"incVat":3069000000,"perM2ExVat":42725880,
   "fastPayment":[{"label":"Nhanh 95%","discountPct":2.82,"priceIncVat":2982454200}]}},
  {"code":"A.09.07","towerName":"Akira (Tháp A)","floor":"09","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3},"direction":"Đông Nam","price":{"exVat":2795000000,"fastPayment":[{"label":"Nhanh","discountPct":3,"priceIncVat":2700000000}]},"priceProvisional":true},
  {"code":"A.10.07","towerName":"Akira (Tháp A)","floor":"10","status":"Deposited","statusLabel":"Đã xác nhận","available":false,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3},"direction":"Tây Bắc","price":{"exVat":2700000000},"holder":"Sàn Bí Mật"},
  {"code":"B.05.03","towerName":"Koki (Tháp B)","floor":"05","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":62},"direction":"Tây Nam","price":{"exVat":2650000000,"incVat":2915000000}},
  {"code":"A.11.07","towerName":"Akira (Tháp A)","floor":"11","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":70},"direction":"Đông Nam","price":{"exVat":3100000000,"incVat":3410000000}},
  {"code":"A.07.02","towerName":"Akira (Tháp A)","floor":"07","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"1PN+","area":{"grossM2":48.5,"netM2":44.2},"direction":"Bắc","price":{"exVat":1990000000,"incVat":2189000000,"perM2ExVat":41030927}},
  {"code":"B.03.01","towerName":"Koki (Tháp B)","floor":"03","status":"Available","statusLabel":"Đang mở bán","available":true,"present":false,
   "bedLabel":"Studio","area":{"grossM2":32},"price":{"exVat":1200000000}}
 ]}`

func akGiaServer(t *testing.T, seen *[]*http.Request, workspace string) *AKGiaTool {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r)
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(akGiaFixture))
	}))
	t.Cleanup(srv.Close)
	tool := NewAKGiaTool(srv.URL, "test-key", workspace)
	tool.now = func() time.Time { return time.Date(2026, 11, 18, 3, 5, 0, 0, time.UTC) }
	return tool
}

func assertNoAKSecrets(t *testing.T, out string) {
	t.Helper()
	for _, s := range akGiaSecrets {
		if strings.Contains(out, s) {
			t.Errorf("customer answer leaks %q:\n%s", s, out)
		}
	}
}

func TestAKGiaExactUnitForAnyCaller(t *testing.T) {
	var seen []*http.Request
	tool := akGiaServer(t, &seen, "")

	// No verified person at all: a stranger on Messenger.
	res := tool.Execute(context.Background(), map[string]any{"unit": "a-8-7"})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}
	if got := seen[0].URL.RawQuery; got != "all=1" {
		t.Errorf("an exact unit must ask for the whole cart, sent %q", got)
	}
	out := res.ForLLM
	for _, want := range []string{
		"Căn A.08.07", "Akira (Tháp A)", "tầng 08", "2PN", "65,3 m² tim tường / 60,1 m² thông thủy", "hướng Đông Nam",
		"Tình trạng: đang mở bán", "trước VAT: 2.790.000.000 đ", "gồm VAT: 3.069.000.000 đ", "đơn giá 42.725.880 đ/m²",
		"Nhanh 95% −2,82% → 2.982.454.200 đ",
		"giá niêm yết", "phone number", "as of 10:00 ngày 18/11/2026",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "out of date") {
		t.Errorf("fresh data must not carry the stale warning:\n%s", out)
	}
	assertNoAKSecrets(t, out)
}

func TestAKGiaHeldUnitSuggestsNearestOpenSameType(t *testing.T) {
	var seen []*http.Request
	tool := akGiaServer(t, &seen, "")

	out := tool.Execute(context.Background(), map[string]any{"unit": "A.10.07"}).ForLLM
	for _, want := range []string{"Căn A.10.07", "Tình trạng: đã có khách giữ chỗ", "không còn mở bán", "B.05.03", "A.08.07", "A.12.07"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// 3.1 tỷ is farther than the three picked; 1PN+ is another type; the
	// held unit's own price is not quoted.
	for _, absent := range []string{"A.11.07", "A.07.02", "A.09.07", "2.700.000.000"} {
		if strings.Contains(out, absent) {
			t.Errorf("%s should not be offered:\n%s", absent, out)
		}
	}
	assertNoAKSecrets(t, out)

	if out := tool.Execute(context.Background(), map[string]any{"unit": "Z.99.99"}).ForLLM; !strings.Contains(out, "Không có căn mã Z.99.99") {
		t.Errorf("unknown code: %s", out)
	}
}

func TestAKGiaHidesProvisionalPrices(t *testing.T) {
	var seen []*http.Request
	tool := akGiaServer(t, &seen, "")

	out := tool.Execute(context.Background(), map[string]any{"unit": "A.09.07"}).ForLLM
	if !strings.Contains(out, "giá đang được chủ đầu tư cập nhật") {
		t.Errorf("a provisional price must be announced as being updated:\n%s", out)
	}
	for _, absent := range []string{"2.795.000.000", "2.700.000.000", "Nhanh"} {
		if strings.Contains(out, absent) {
			t.Errorf("provisional figure %q leaked:\n%s", absent, out)
		}
	}

	// In a list without a price range it appears, without a number, last.
	out = tool.Execute(context.Background(), map[string]any{"bed": "2pn", "tower": "Akira", "limit": float64(10)}).ForLLM
	a08, a12, a11, a09 := strings.Index(out, "A.08.07"), strings.Index(out, "A.12.07"), strings.Index(out, "A.11.07"), strings.Index(out, "A.09.07")
	if a08 < 0 || a08 > a12 || a12 > a11 || a11 > a09 {
		t.Errorf("want A.08.07, A.12.07, A.11.07 then the provisional A.09.07:\n%s", out)
	}
	if strings.Contains(out, "B.05.03") || strings.Contains(out, "A.10.07") {
		t.Errorf("tower filter / held unit leaked into the list:\n%s", out)
	}
	assertNoAKSecrets(t, out)

	// With a price range it cannot be placed, so it is left out.
	out = tool.Execute(context.Background(), map[string]any{"bed": "2PN", "min_price": float64(2700000000), "max_price": float64(2850000000)}).ForLLM
	if strings.Contains(out, "A.09.07") || !strings.Contains(out, "Đang mở bán khớp yêu cầu: 2 căn") {
		t.Errorf("price range result:\n%s", out)
	}
}

func TestAKGiaListLimitAndStaleWarning(t *testing.T) {
	var seen []*http.Request
	tool := akGiaServer(t, &seen, "")
	tool.now = func() time.Time { return time.Date(2026, 11, 18, 4, 0, 0, 0, time.UTC) }

	out := tool.Execute(context.Background(), map[string]any{"limit": float64(2)}).ForLLM
	if seen[0].URL.Query().Get("status") != "Available" {
		t.Errorf("a list must ask only for open units, sent %q", seen[0].URL.RawQuery)
	}
	if !strings.Contains(out, "Đang mở bán khớp yêu cầu: 6 căn (mô tả 2 căn đầu") {
		t.Errorf("count/limit line wrong:\n%s", out)
	}
	if strings.Contains(out, "B.03.01") {
		t.Errorf("a unit no longer on the cart must not be listed:\n%s", out)
	}
	if !strings.Contains(out, "out of date") || !strings.Contains(out, "must be confirmed") {
		t.Errorf("an hour-old sync must carry the warning:\n%s", out)
	}
	assertNoAKSecrets(t, out)
}

func TestAKGiaSheetIsADecodablePNG(t *testing.T) {
	var seen []*http.Request
	ws := t.TempDir()
	tool := akGiaServer(t, &seen, ws)

	res := tool.Execute(context.Background(), map[string]any{"bed": "2pn", "sheet": true})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}
	if len(res.Media) != 1 {
		t.Fatalf("expected one image, got %d:\n%s", len(res.Media), res.ForLLM)
	}
	m := res.Media[0]
	if m.MimeType != "image/png" || filepath.Dir(m.Path) != filepath.Join(ws, "exports") ||
		m.Filename != "bang-gia-ak-tower-20261118-1000.png" {
		t.Errorf("media = %+v", m)
	}
	f, err := os.Open(m.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("not a PNG: %v", err)
	}
	// Open 2PN units: A.08.07, A.12.07, A.11.07, B.05.03, A.09.07 (provisional, "Đang cập nhật").
	if b := img.Bounds(); b.Dx() != akSheetWidth || b.Dy() != akSheetHeight(5) {
		t.Errorf("size %dx%d, want %dx%d", b.Dx(), b.Dy(), akSheetWidth, akSheetHeight(5))
	}
	if !strings.Contains(res.ForLLM, "do NOT send it again") {
		t.Errorf("the model must be told the image is on its way:\n%s", res.ForLLM)
	}
	assertNoAKSecrets(t, res.ForLLM)

	// A second sheet does not overwrite the first.
	res2 := tool.Execute(context.Background(), map[string]any{"bed": "2pn", "sheet": true})
	if len(res2.Media) != 1 || res2.Media[0].Path == m.Path {
		t.Errorf("second sheet: %+v", res2.Media)
	}
}

func TestAKGiaSheetCapsRows(t *testing.T) {
	rows := make([]akCartUnit, 0, 40)
	for i := range 40 {
		u := akCartUnit{Code: "A.0" + string(rune('0'+i%10)) + ".01", BedLabel: "2PN", Direction: "Tây Bắc - Đông Bắc - Đông Nam", Available: true, Present: true}
		u.Price.ExVat, u.Price.IncVat = 12345678900, 13580246790
		rows = append(rows, u)
	}
	ws := t.TempDir()
	tool := NewAKGiaTool("https://x", "k", ws)
	media, _ := tool.makeSheet(context.Background(), rows, time.Time{}, false, true, "")
	if media == nil {
		t.Fatal("no sheet")
	}
	f, _ := os.Open(media.Path)
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil || cfg.Height != akSheetHeight(akGiaSheetMaxRows) {
		t.Errorf("height %d (err %v), want %d", cfg.Height, err, akSheetHeight(akGiaSheetMaxRows))
	}
}

func TestNormalizeAKCode(t *testing.T) {
	for in, want := range map[string]string{
		"A.07.02": "A.07.02", "a-07-02": "A.07.02", "A-7-2": "A.07.02", "b 12 05": "B.12.05", "A0702": "A.07.02", "A07.02": "A.07.02",
	} {
		if got := normalizeAKCode(in); got != want {
			t.Errorf("normalizeAKCode(%q) = %q, want %q", in, got, want)
		}
	}
	if NewAKGiaTool("", "k", "") != nil || NewAKGiaTool("https://x", " ", "") != nil {
		t.Error("a tool without a URL or a key must not exist")
	}
}
