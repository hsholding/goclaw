package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

// fakeCRMRoutes answers by path and records the notes filed.
type fakeCRMRoutes struct {
	mu     sync.Mutex
	routes map[string]string // "GET /crm/customers/c1" → body
	status map[string]int
	notes  []string // customer paths a note was posted to
}

func newFakeCRMRoutes(t *testing.T) (*fakeCRMRoutes, *CRMTool) {
	t.Helper()
	f := &fakeCRMRoutes{routes: map[string]string{}, status: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		key := r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/ghi-chu") {
			f.notes = append(f.notes, r.URL.Path)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if st, ok := f.status[key]; ok {
			w.WriteHeader(st)
		}
		body, ok := f.routes[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":{"code":"not_found","message":"x"}}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return f, NewCRMTool(CRMDeps{Client: antcrm.NewClient(srv.URL, "test-key")})
}

func (f *fakeCRMRoutes) filed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.notes...)
}

// Customer #1122 as it stood at 13:43 on 27/11/2026: given to Thảo at 11:17,
// the leader's hand-over note on it, nothing from Thảo yet.
const nganKien = `{"id":"c1122","fullName":"Ngân Kiển","phone":"0859300971","inCrm":true,"customerNo":1122,
	"crmEnteredAt":"2026-11-27T04:14:29Z","crmStatus":{"id":"s-moi","name":"Mới"},
	"assignee":{"userId":"u-thao","fullName":"Tạ Văn Thảo"}}`

const nganKienTimeline = `{"items":[
	{"id":"e5","occurredAt":"2026-11-27T06:39:41Z","type":"su-kien","actorType":"bot","onBehalfOf":{"userId":"u-phap","name":"Trịnh Minh Pháp"},"summary":"sửa thông tin — Ảnh đại diện: — → ảnh Zalo"},
	{"id":"e4","occurredAt":"2026-11-27T04:17:38Z","type":"ghi-chu","actorType":"bot","actor":{"userId":"u-phap","name":"Trịnh Minh Pháp"},"summary":"ghi chú (qua bot)","detail":"Số nóng anh Pháp giao. Khách hỏi khi nào nhận nhà. SĐT 0859300971"},
	{"id":"e3","occurredAt":"2026-11-27T04:17:31Z","type":"su-kien","actorType":"bot","onBehalfOf":{"userId":"u-phap","name":"Trịnh Minh Pháp"},"summary":"chuyển người phụ trách sang Tạ Văn Thảo"},
	{"id":"e2","occurredAt":"2026-11-27T04:14:29Z","type":"su-kien","actorType":"bot","onBehalfOf":{"userId":"u-phap","name":"Trịnh Minh Pháp"},"summary":"đưa khách vào CRM"}
]}`

func getCustomer(t *testing.T, tool *CRMTool, ctx context.Context) map[string]any {
	t.Helper()
	res := tool.Execute(ctx, map[string]any{"action": "get", "customer": "1122"})
	if res.IsError {
		t.Fatalf("get failed: %s", res.ForLLM)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, res.ForLLM)
	}
	return m
}

// The answer that started this: "Ghi chú: chưa có" about a customer whose
// record held a note. `get` now carries the notes, read from the CRM.
func TestGetCarriesTheCustomersNotes(t *testing.T) {
	f, tool := newFakeCRMRoutes(t)
	f.routes["GET /crm/customers/1122"] = nganKien
	f.routes["GET /crm/customers/c1122/dong-thoi-gian"] = nganKienTimeline

	m := getCustomer(t, tool, crmCtx("HS0001"))
	note, ok := m["last_note"].(map[string]any)
	if !ok || note["by"] != "Trịnh Minh Pháp" || !strings.Contains(note["text"].(string), "khi nào nhận nhà") {
		t.Fatalf("last_note = %v, want the leader's note", m["last_note"])
	}
	act := m["assignee_activity"].(map[string]any)
	if act["updated"] != false || act["has_had_it_since"] != "11:17 27/11" {
		t.Errorf("assignee_activity = %v, want not updated since 11:17 27/11", act)
	}
	raw, _ := json.Marshal(m["history"])
	if strings.Contains(string(raw), "sửa thông tin") {
		t.Errorf("profile edits crowd the history: %s", raw)
	}
	if !strings.Contains(m["history_say"].(string), "last_note") {
		t.Errorf("no instruction on reading the history: %v", m["history_say"])
	}
}

// A note the salesperson asked the bot to file is theirs, and counts.
func TestANoteFiledThroughTheBotCountsForTheAssignee(t *testing.T) {
	f, tool := newFakeCRMRoutes(t)
	f.routes["GET /crm/customers/1122"] = nganKien
	f.routes["GET /crm/customers/c1122/dong-thoi-gian"] = strings.Replace(nganKienTimeline, `{"items":[`,
		`{"items":[{"id":"e6","occurredAt":"2026-11-27T04:18:50Z","type":"ghi-chu","actorType":"bot","actor":{"userId":"u-thao","name":"Tạ Văn Thảo"},"summary":"ghi chú (qua bot)","detail":"Khách ở Quận 8, mua để ở."},`, 1)

	m := getCustomer(t, tool, crmCtx("HS0001"))
	act := m["assignee_activity"].(map[string]any)
	if act["updated"] != true {
		t.Fatalf("assignee_activity = %v, want updated", act)
	}
	last := act["last_update"].(map[string]any)
	if last["at"] != "11:18 27/11" || last["by"] != "Tạ Văn Thảo" {
		t.Errorf("last_update = %v", last)
	}
}

// When the history cannot be read the answer must not turn into "no notes".
func TestAnUnreadableHistoryIsNeverReadAsNoNotes(t *testing.T) {
	f, tool := newFakeCRMRoutes(t)
	f.routes["GET /crm/customers/1122"] = nganKien
	f.routes["GET /crm/customers/c1122/dong-thoi-gian"] = `{"error":{"code":"internal","message":"x"}}`
	f.status["GET /crm/customers/c1122/dong-thoi-gian"] = 500

	m := getCustomer(t, tool, crmCtx("HS0001"))
	if m["history"] != "unavailable" || !strings.Contains(m["history_say"].(string), "KHÔNG được nói") {
		t.Fatalf("history = %v / %v", m["history"], m["history_say"])
	}
	if _, has := m["last_note"]; has {
		t.Errorf("last_note present although nothing was read: %v", m["last_note"])
	}
}

func TestPhonesInsideNotesAreHiddenInAGroup(t *testing.T) {
	f, tool := newFakeCRMRoutes(t)
	f.routes["GET /crm/customers/1122"] = nganKien
	f.routes["GET /crm/customers/c1122/dong-thoi-gian"] = nganKienTimeline

	m := getCustomer(t, tool, WithToolPeerKind(crmCtx("HS0001"), "group"))
	raw, _ := json.Marshal(m)
	if strings.Contains(string(raw), "0859300971") {
		t.Errorf("a full phone number reached a group answer: %s", raw)
	}
}

// Duy Hoàng, the customer from three days earlier the model filed onto.
const duyHoang = `{"id":"c1023","fullName":"Duy Hoàng","phone":"0901234567","inCrm":true,"customerNo":1023,
	"crmEnteredAt":"2026-11-20T02:00:00Z","assignee":{"userId":"u-thao","fullName":"Tạ Văn Thảo"}}`

func noteCtx(runID, text string) context.Context {
	return WithRunTurn(crmCtx("HS0009"), runID, text)
}

// The message of 27/11 named nobody. The note must not land anywhere until
// the salesperson says which customer.
func TestANoteForACustomerTheMessageDidNotNameAsksFirst(t *testing.T) {
	f, tool := newFakeCRMRoutes(t)
	f.routes["GET /crm/customers/1023"] = duyHoang
	f.routes["GET /crm/phong-ban"] = `{"items":[{"members":[{"userId":"u-thao","fullName":"Tạ Văn Thảo","personCode":"HS0009"}]}]}`
	f.routes["GET /crm/customers"] = `{"items":[` + duyHoang + `,` + nganKien + `],"pagination":{"total":2}}`

	msg := "[From: Tạ Văn Thảo]\nNote giúp a khách ở Q8 mua để ở, quan tâm căn Hộ 3PN báo giá thấy cao đang hướng 2PN vs 1PN+"
	res := tool.Execute(noteCtx("run-1", msg), map[string]any{"action": "note", "customer": "1023", "text": "Khách ở Quận 8"})
	if res.IsError {
		t.Fatalf("expected a question, got an error: %s", res.ForLLM)
	}
	if got := f.filed(); len(got) != 0 {
		t.Fatalf("a note was filed on a guessed customer: %v", got)
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(res.ForLLM), &m)
	if m["status"] != "needs_customer" {
		t.Fatalf("status = %v: %s", m["status"], res.ForLLM)
	}
	recent, _ := json.Marshal(m["recent_customers"])
	if !strings.Contains(string(recent), "Ngân Kiển") || strings.Contains(string(recent), "Duy Hoàng") {
		t.Errorf("recent_customers = %s, want the newest other customer and not the guess again", recent)
	}

	// A "yes" in the same turn is refused; in the next one it files.
	if res := tool.Execute(noteCtx("run-1", msg), map[string]any{"action": "note", "customer": "1023", "text": "Khách ở Quận 8", "confirmed": true}); !res.IsError {
		t.Fatal("a confirmation in the same turn was accepted")
	}
	res = tool.Execute(noteCtx("run-2", "đúng rồi em"), map[string]any{"action": "note", "customer": "1023", "text": "Khách ở Quận 8", "confirmed": true})
	if res.IsError {
		t.Fatalf("confirmed note refused: %s", res.ForLLM)
	}
	if got := f.filed(); len(got) != 1 || !strings.HasSuffix(got[0], "/1023/ghi-chu") {
		t.Errorf("notes filed = %v, want one on 1023", got)
	}
}

func TestANoteForANamedCustomerGoesStraightThrough(t *testing.T) {
	for name, msg := range map[string]string{
		"name without marks": "note khach ngan kien chu k phai duy hoang",
		"name with marks":    "Note giúp a chị Kiển: khách ở Q8",
		"customer number":    "khách 1122 hẹn mai qua nhà mẫu",
		"phone tail":         "khách số đuôi 971 hẹn mai",
		"whole phone":        "ghi chú cho 0859 300 971 nhé",
	} {
		t.Run(name, func(t *testing.T) {
			f, tool := newFakeCRMRoutes(t)
			f.routes["GET /crm/customers/1122"] = nganKien
			res := tool.Execute(noteCtx("run-1", msg), map[string]any{"action": "note", "customer": "1122", "text": "Khách ở Quận 8 — " + name})
			if res.IsError || len(f.filed()) != 1 {
				t.Fatalf("note not filed (%v): %s", f.filed(), res.ForLLM)
			}
		})
	}
}

// Who sent the message, whom it replies to and the bot's own name are not the
// customer, even when a word of the customer's name is in them.
func TestSendersAndMentionsDoNotNameTheCustomer(t *testing.T) {
	c := antcrm.CRMCustomer{ID: "c1", FullName: "Thảo Tâm"}
	for _, msg := range []string{
		"[From: Tạ Văn Thảo]\nnote giúp a khách hẹn mai",
		"@Khởi Tâm note giúp khách hẹn mai",
		"[Chat messages since your last reply - for context]\n  Tạ Văn Thảo [13:40]: ok\n[Your current message]\nnote giúp",
	} {
		if customerNamedIn(msg, c) {
			t.Errorf("%q was read as naming %s", msg, c.FullName)
		}
	}
	if !customerNamedIn("[From: Tạ Văn Thảo]\nkhách Thảo Tâm hẹn mai", c) {
		t.Error("the customer's whole name was not recognised")
	}
}

// Moving a customer "because the salesperson did nothing" shows what the
// record says first.
func TestAHandOverPreviewShowsWhatTheCurrentCarerRecorded(t *testing.T) {
	f, tool := newFakeCRMRoutes(t)
	f.routes["GET /crm/customers/1122"] = nganKien
	f.routes["GET /crm/customers/c1122/dong-thoi-gian"] = nganKienTimeline
	f.routes["GET /users"] = `{"items":[{"id":"u-vy","fullName":"Đặng Văn Vỹ","isActive":true}]}`

	res := tool.Execute(WithRunTurn(crmCtx("HS0001"), "run-1", "chuyển khách 1122 sang Vỹ"),
		map[string]any{"action": "assign", "customer": "1122", "colleague": "Đặng Văn Vỹ"})
	if res.IsError {
		t.Fatalf("preview failed: %s", res.ForLLM)
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(res.ForLLM), &m)
	act, ok := m["current_assignee_activity"].(map[string]any)
	if !ok || act["updated"] != false || act["assignee"] != "Tạ Văn Thảo" {
		t.Fatalf("current_assignee_activity = %v", m["current_assignee_activity"])
	}
	if !strings.Contains(m["message"].(string), "current_assignee_activity") {
		t.Errorf("the preview does not ask for the activity to be mentioned: %v", m["message"])
	}
}
