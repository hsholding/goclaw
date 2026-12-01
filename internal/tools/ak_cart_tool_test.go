package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

const akCartFixture = `{
 "project":"DỰ ÁN A&K TOWER","syncedAt":"2026-11-18T03:00:00Z","source":{"ok":true,"closed":false},
 "summary":{"present":4,"byStatus":{"Available":3,"Deposited":1},"towers":[{"name":"Akira (Tháp A)","available":3,"total":4}]},
 "count":4,
 "units":[
  {"code":"A.12.07","towerName":"Akira (Tháp A)","floor":"12","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3,"netM2":60.1},"direction":"Đông Nam","price":{"exVat":2800000000,"incVat":3080000000,"perM2ExVat":42879020,"fastPayment":[]},"link":"https://ak.example/can/A.12.07"},
  {"code":"A.08.07","towerName":"Akira (Tháp A)","floor":"08","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3,"netM2":60.1},"direction":"Đông Nam","price":{"exVat":2790000000,"incVat":3069000000,"perM2ExVat":42725880,
   "fastPayment":[{"code":"N3","label":"Nhanh 95%","discountPct":2.82,"priceIncVat":2982454200}]},"link":"https://ak.example/can/A.08.07"},
  {"code":"A.09.07","towerName":"Akira (Tháp A)","floor":"09","status":"Available","statusLabel":"Đang mở bán","available":true,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3},"direction":"Đông Nam","price":{"exVat":2795000000},"priceProvisional":true},
  {"code":"A.10.07","towerName":"Akira (Tháp A)","floor":"10","status":"Deposited","statusLabel":"Đã xác nhận","available":false,"present":true,
   "bedLabel":"2PN","area":{"grossM2":65.3},"direction":"Tây Bắc","price":{"exVat":2700000000},"holder":"Sàn Bí Mật"}
 ]}`

func akCartServer(t *testing.T, seen *[]*http.Request) *AKCartTool {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r)
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(akCartFixture))
	}))
	t.Cleanup(srv.Close)
	tool := NewAKCartTool(srv.URL, "test-key")
	tool.now = func() time.Time { return time.Date(2026, 11, 18, 3, 5, 0, 0, time.UTC) }
	return tool
}

func akInternal() context.Context {
	return store.WithVerifiedPerson(context.Background(), &store.VerifiedPerson{UserID: "HS0003"})
}

func TestAKCartNeedsAnInternalVerifiedPerson(t *testing.T) {
	var seen []*http.Request
	tool := akCartServer(t, &seen)

	for name, ctx := range map[string]context.Context{
		"no sender": context.Background(),
		"external": store.WithVerifiedPerson(context.Background(),
			&store.VerifiedPerson{UserID: "HS0012", ExternalGroup: "ban-be"}),
	} {
		if res := tool.Execute(ctx, map[string]any{}); !res.IsError {
			t.Errorf("%s: got an answer, want a refusal", name)
		}
	}
	if len(seen) != 0 {
		t.Fatalf("the cart was called %d time(s) for people who may not read it", len(seen))
	}
}

func TestAKCartSuggestsOnlyOfferableConfirmedUnits(t *testing.T) {
	var seen []*http.Request
	tool := akCartServer(t, &seen)

	res := tool.Execute(akInternal(), map[string]any{
		"tower": "a", "bed": "2PN", "max_price": float64(2800000000), "direction": "đông nam",
	})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}
	q := seen[0].URL.Query()
	if q.Get("status") != "Available" || q.Get("tower") != "A" || q.Get("bed") != "2PN" {
		t.Errorf("query sent to the cart = %q", seen[0].URL.RawQuery)
	}
	out := res.ForLLM
	if strings.Contains(out, "test-key") {
		t.Fatal("the API key leaked into the tool result")
	}
	first, second := strings.Index(out, "A.08.07"), strings.Index(out, "A.12.07")
	if first < 0 || second < 0 || first > second {
		t.Errorf("want A.08.07 then A.12.07 by price, got:\n%s", out)
	}
	for _, absent := range []string{"A.09.07", "A.10.07", "Sàn Bí Mật"} {
		if strings.Contains(out, absent) {
			t.Errorf("%s should not be in a suggestion list:\n%s", absent, out)
		}
	}
	for _, want := range []string{"Matching: 2", "2.790.000.000 đ", "Nhanh 95% −2,82% → 2.982.454.200 đ", "Left out: 1", "65,3 m²"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "WARNING") {
		t.Errorf("fresh data must not carry the stale warning:\n%s", out)
	}
}

func TestAKCartLooksUpOneUnitWhateverItsStatus(t *testing.T) {
	var seen []*http.Request
	tool := akCartServer(t, &seen)

	res := tool.Execute(akInternal(), map[string]any{"code": "a.10.07", "tower": "B"})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}
	if got := seen[0].URL.RawQuery; got != "all=1" {
		t.Errorf("a code lookup must ask for the whole cart, sent %q", got)
	}
	for _, want := range []string{"A.10.07", "CANNOT be offered", "Internal: held by Sàn Bí Mật"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("missing %q in:\n%s", want, res.ForLLM)
		}
	}

	res = tool.Execute(akInternal(), map[string]any{"code": "A.09.07"})
	if !strings.Contains(res.ForLLM, "PRICE NOT CONFIRMED") {
		t.Errorf("a provisional price must be flagged:\n%s", res.ForLLM)
	}
	res = tool.Execute(akInternal(), map[string]any{"code": "Z.99.99"})
	if !strings.Contains(res.ForLLM, "No apartment with code Z.99.99") {
		t.Errorf("unknown code: %s", res.ForLLM)
	}
}

func TestAKCartWarnsWhenTheDataIsOld(t *testing.T) {
	var seen []*http.Request
	tool := akCartServer(t, &seen)
	tool.now = func() time.Time { return time.Date(2026, 11, 18, 4, 0, 0, 0, time.UTC) }

	res := tool.Execute(akInternal(), map[string]any{})
	if !strings.Contains(res.ForLLM, "WARNING") {
		t.Errorf("an hour-old sync must carry the warning:\n%s", res.ForLLM)
	}
}

func TestAKCartExplainsAServerThatIsNotSetUp(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	res := NewAKCartTool(srv.URL, "k").Execute(akInternal(), map[string]any{})
	if !res.IsError || !strings.Contains(res.ForLLM, "not switched on") {
		t.Errorf("got %q", res.ForLLM)
	}
	if NewAKCartTool("", "k") != nil || NewAKCartTool("https://x", " ") != nil {
		t.Error("a tool without a URL or a key must not exist")
	}
}
