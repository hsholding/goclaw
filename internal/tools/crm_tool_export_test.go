package tools

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

// The whole list is read page by page with each customer's latest note, in
// one call, and comes back as a workbook: a summary, then a sheet per
// salesperson with phone numbers kept as text.
func TestExportWritesEveryCustomerWithTheLatestNote(t *testing.T) {
	var lists, notes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Ant-Acting-Person") != "HS0006" {
			t.Errorf("acting person %q", r.Header.Get("X-Ant-Acting-Person"))
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/dong-thoi-gian"):
			notes.Add(1)
			_, _ = w.Write([]byte(`{"items":[{"id":"e0","occurredAt":"2026-11-28T10:00:00+07:00","type":"doi-giai-doan","summary":"x"},
				{"id":"e1","occurredAt":"2026-11-27T09:00:00+07:00","type":"ghi-chu","summary":"ghi chú","detail":"Khách hẹn xem nhà mẫu","actor":{"name":"Đặng Văn Vỹ"}}]}`))
		case r.URL.Path == "/crm/customers":
			lists.Add(1)
			if r.URL.Query().Get("offset") == "" {
				_, _ = w.Write([]byte(`{"items":[
					{"id":"a","customerNo":12,"fullName":"Khách A","phone":"0901234567","crmStatus":{"name":"Mới"},"assignee":{"fullName":"Đặng Văn Vỹ"}},
					{"id":"b","customerNo":13,"fullName":"Khách B","phone":"0907654321","crmStatus":{"name":"Ấm"},"assignee":{"fullName":"Lương Văn Long"}}],
					"pagination":{"total":3,"hasMore":true}}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"id":"c","customerNo":14,"fullName":"Khách C","phone":"0911111111","crmStatus":{"name":"Mới"},"assignee":{"fullName":"Đặng Văn Vỹ"}}],
				"pagination":{"total":3,"hasMore":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ws := t.TempDir()
	ctx := WithToolWorkspace(crmCtx("HS0006"), ws)
	res := NewCRMTool(CRMDeps{Client: antcrm.NewClient(srv.URL, "k")}).Execute(ctx, map[string]any{"action": "export"})
	if res.IsError {
		t.Fatalf("export failed: %s", res.ForLLM)
	}
	if lists.Load() != 2 || notes.Load() != 3 {
		t.Fatalf("want 2 list pages and 3 note reads, got %d and %d", lists.Load(), notes.Load())
	}
	if len(res.Media) != 1 || !strings.Contains(res.ForLLM, "3 customers") {
		t.Fatalf("want one file for 3 customers: %s", res.ForLLM)
	}
	f, err := excelize.OpenFile(res.Media[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got := f.GetSheetList(); len(got) != 3 || got[0] != "Tổng hợp" || got[1] != "Đặng Văn Vỹ" {
		t.Fatalf("sheets %v", got)
	}
	rows, _ := f.GetRows("Đặng Văn Vỹ")
	if len(rows) != 3 || rows[1][2] != "0911111111" || rows[1][8] != "Khách hẹn xem nhà mẫu" || rows[1][10] != "Đặng Văn Vỹ" {
		t.Fatalf("salesperson sheet: %v", rows)
	}
	if filepath.Dir(res.Media[0].Path) != filepath.Join(ws, "exports") {
		t.Errorf("file saved outside exports/: %s", res.Media[0].Path)
	}
}

// A file of phone numbers is never made in a group chat.
func TestExportIsRefusedInAGroup(t *testing.T) {
	s := newCRMServer(t)
	ctx := WithToolPeerKind(WithToolWorkspace(crmCtx("HS0006"), t.TempDir()), "group")
	res := crmTool(s).Execute(ctx, map[string]any{"action": "export"})
	if !res.IsError || !strings.Contains(res.ForLLM, "private chat") {
		t.Fatalf("want a refusal in a group, got %s", res.ForLLM)
	}
	if s.lastPath != "" {
		t.Errorf("the CRM was read before refusing: %s", s.lastPath)
	}
}
