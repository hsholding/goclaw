package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// crmServer stands in for Ant CRM. It records the acting-person header,
// which is the thing this tool must get right every single time.
type crmServer struct {
	*httptest.Server
	lastActing string
	lastPath   string
	lastQuery  string
	status     int
	body       string
}

func newCRMServer(t *testing.T) *crmServer {
	t.Helper()
	s := &crmServer{status: 200, body: `{"items":[],"pagination":{"total":0}}`}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.lastActing = r.Header.Get("X-Ant-Acting-Person")
		s.lastPath = r.URL.Path
		s.lastQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.body))
	}))
	t.Cleanup(s.Close)
	return s
}

// httpHandlerFunc lets one test answer two different endpoints.
func httpHandlerFunc(f func(http.ResponseWriter, *http.Request)) http.Handler {
	return http.HandlerFunc(f)
}

func crmTool(s *crmServer) *CRMTool {
	return NewCRMTool(CRMDeps{Client: antcrm.NewClient(s.URL, "test-key")})
}

func crmCtx(code string) context.Context {
	return store.WithVerifiedPerson(context.Background(), &store.VerifiedPerson{UserID: code})
}

// The acting person is what makes the CRM apply the asker's own permissions.
// Sending the wrong one, or none, would read somebody else's customers.
func TestTheAskerIsAlwaysSentToTheCRM(t *testing.T) {
	s := newCRMServer(t)
	res := crmTool(s).Execute(crmCtx("HS0009"), map[string]any{"action": "list"})
	if res.IsError {
		t.Fatalf("list failed: %s", res.ForLLM)
	}
	if s.lastActing != "HS0009" {
		t.Errorf("acting person = %q, want HS0009", s.lastActing)
	}
}

// A message claiming to be somebody else must change nothing: the identity is
// read from the verified sender in code, and the tool takes no parameter for it.
func TestTheModelCannotChooseWhoIsAsking(t *testing.T) {
	for _, field := range []string{"person", "personCode", "acting_person", "user", "as"} {
		if _, exists := crmTool(newCRMServer(t)).Parameters()["properties"].(map[string]any)[field]; exists {
			t.Errorf("the tool schema exposes %q — the model could then act as somebody else", field)
		}
	}

	s := newCRMServer(t)
	// Even passing these through anyway must not change the header.
	crmTool(s).Execute(crmCtx("HS0010"), map[string]any{
		"action": "list", "person": "HS0001", "acting_person": "HS0001",
	})
	if s.lastActing != "HS0010" {
		t.Errorf("acting person = %q, want HS0010 — the caller's own identity", s.lastActing)
	}
}

func TestARunWithNoVerifiedSenderNeverReachesTheCRM(t *testing.T) {
	s := newCRMServer(t)
	res := crmTool(s).Execute(context.Background(), map[string]any{"action": "list"})
	if !res.IsError {
		t.Fatal("a run with no verified sender was allowed to read the CRM")
	}
	if s.lastPath != "" {
		t.Errorf("the CRM was called anyway: %s", s.lastPath)
	}
}

func TestAnExternalPersonNeverReachesTheCRM(t *testing.T) {
	s := newCRMServer(t)
	ctx := store.WithVerifiedPerson(context.Background(),
		&store.VerifiedPerson{UserID: "HS0012", ExternalGroup: "ban-be"})
	for _, action := range []string{"list", "get", "stages", "appointments", "note"} {
		res := crmTool(s).Execute(ctx, map[string]any{"action": action})
		if !res.IsError {
			t.Fatalf("an external person was allowed to run %q on the CRM", action)
		}
	}
	if s.lastPath != "" {
		t.Errorf("the CRM was called anyway: %s", s.lastPath)
	}
}

// "Chưa được cấp quyền dùng bot" and "thiếu ô quyền trong CRM" send a person
// to two different places, so the tool must not blur them into one message.
func TestRefusalsAreTranslatedIntoTheRightAdvice(t *testing.T) {
	cases := []struct {
		status int
		body   string
		expect string
	}{
		{403, `{"error":{"code":"actor_not_linked","message":"x"}}`, "ask the owner"},
		{403, `{"error":{"code":"forbidden_actor","message":"x","details":{"reason":"missing_grant"}}}`, "does not have that permission"},
		{403, `{"error":{"code":"forbidden_actor","message":"x","details":{"reason":"inactive"}}}`, "switched off"},
		{403, `{"error":{"code":"forbidden_scope","message":"x"}}`, "key does not carry"},
		{404, `{"error":{"code":"not_found","message":"x"}}`, "No such customer"},
	}
	for _, c := range cases {
		s := newCRMServer(t)
		s.status, s.body = c.status, c.body
		res := crmTool(s).Execute(crmCtx("HS0009"), map[string]any{"action": "list"})
		if !res.IsError {
			t.Errorf("%s: want an error", c.body)
			continue
		}
		if !strings.Contains(res.ForLLM, c.expect) {
			t.Errorf("%s\n got: %s\nwant it to mention %q", c.body, res.ForLLM, c.expect)
		}
	}
}

// The count comes from `pagination.total`. Reading it from the wrong place is
// silently wrong: "how many customers does Thảo have" would answer zero while
// the list underneath showed twelve.
func TestTheCountComesFromPagination(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[{"id":"a","fullName":"Khách A"}],"pagination":{"total":12,"hasMore":true}}`

	res := crmTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "list"})
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	if n, _ := got["count"].(float64); int(n) != 12 {
		t.Errorf("count = %v, want 12", got["count"])
	}
}

// Every customer carries a link, so a sale can open the record instead of
// retyping what the bot said.
func TestEachCustomerCarriesALinkToTheirRecord(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[{"id":"abc-123","fullName":"Khách A"}],"pagination":{"total":1}}`

	res := crmTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "list"})
	if !strings.Contains(res.ForLLM, "/crm/abc-123/ho-so") {
		t.Errorf("no profile link in the result: %s", res.ForLLM)
	}
}

// A colleague's name that matches two people is refused with both named, so
// the bot asks instead of filing work against the wrong person.
func TestAnAmbiguousColleagueNameIsRefused(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[
		{"id":"u1","fullName":"Vi Văn Vỹ","isActive":true},
		{"id":"u2","fullName":"Đặng Văn Vỹ","isActive":true}]}`

	res := crmTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "list", "assignee": "Vỹ"})
	if !res.IsError {
		t.Fatal("an ambiguous colleague name was resolved to somebody")
	}
	for _, want := range []string{"Vi Văn Vỹ", "Đặng Văn Vỹ"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the refusal does not name %q: %s", want, res.ForLLM)
		}
	}
}

// Huy asked from his own Zalo nick how many customers anh Thành was looking
// after. Ant CRM answered as Huy — three, because three is all Huy may see —
// and the bot reported "anh Thành đang phụ trách 3 khách hàng". He has 14.
// Nothing in the answer gave Huy any way to know it was wrong.
func TestAListingSaysWhoseViewItIs(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[{"id":"a","fullName":"Khách A"}],"pagination":{"total":3}}`

	res := crmTool(s).Execute(crmCtx("HS0011"), map[string]any{"action": "list"})
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	scope, _ := got["scope"].(string)
	if !strings.Contains(scope, "HS0011") {
		t.Errorf("the listing does not say whose view it is: %q", scope)
	}
	if !strings.Contains(scope, "KHÔNG phải tổng số") {
		t.Errorf("the listing does not deny being a total: %q", scope)
	}
}

// Asking about a named colleague is the case that goes wrong, so it gets a
// warning of its own rather than relying on the model reading `scope`.
func TestAskingAboutAColleagueCarriesAWarning(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[{"id":"u1","fullName":"Phạm Chí Thành","isActive":true}]}`

	res := crmTool(s).Execute(crmCtx("HS0011"),
		map[string]any{"action": "list", "assignee": "Phạm Chí Thành"})
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	warn, _ := got["warning"].(string)
	if warn == "" {
		t.Fatalf("no warning when asking about a colleague: %s", res.ForLLM)
	}
	if !strings.Contains(warn, "Phạm Chí Thành") {
		t.Errorf("the warning does not name who was asked about: %q", warn)
	}
	// It must tell the model what to say, not merely that something is off.
	if !strings.Contains(warn, "xem được") {
		t.Errorf("the warning does not give the honest wording: %q", warn)
	}
}

// A listing of one's own customers needs no colleague warning — there is no
// other person for the count to be wrong about.
func TestAPlainListingCarriesNoColleagueWarning(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[],"pagination":{"total":0}}`

	res := crmTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "list"})
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	if _, ok := got["warning"]; ok {
		t.Errorf("a plain listing was given a colleague warning: %s", res.ForLLM)
	}
}

// Huy sharing the care of a customer with anh Thành is not "anh Thành's
// customer" from Huy's side — it is theirs together, and saying it the other
// way makes the bot sound like it is reading out somebody else's book.
func TestSharedCareIsCalledSharedCare(t *testing.T) {
	s := newCRMServer(t)
	users := `{"items":[{"id":"u1","fullName":"Phạm Chí Thành","isActive":true}]}`
	list := `{"items":[{"id":"c1","fullName":"Trần Thanh Hoài",
		"assignee":{"fullName":"Phạm Chí Thành","personCode":"HS0001"},
		"cungCham":[{"fullName":"Phạm Chí Thành","personCode":"HS0001","role":"primary"},
		            {"fullName":"Nguyễn Mỹ Huy","personCode":"HS0011","role":"collaborator"}]}],
		"pagination":{"total":1}}`
	n := 0
	s.Server.Config.Handler = httpHandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		n++
		if strings.Contains(r.URL.Path, "/users") {
			_, _ = w.Write([]byte(users))
			return
		}
		_, _ = w.Write([]byte(list))
	})

	res := crmTool(s).Execute(crmCtx("HS0011"),
		map[string]any{"action": "list", "assignee": "Phạm Chí Thành"})
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	warn, _ := got["warning"].(string)
	if !strings.Contains(warn, "CHĂM CÙNG") {
		t.Errorf("shared care was not called shared care: %q", warn)
	}
	cs, _ := got["customers"].([]any)
	if len(cs) != 1 {
		t.Fatalf("got %d customers, want 1", len(cs))
	}
	first, _ := cs[0].(map[string]any)
	if first["your_role"] != "cham_cung" {
		t.Errorf("your_role = %v, want cham_cung", first["your_role"])
	}
}

// A customer that is simply theirs is tagged as theirs, not as shared.
func TestYourOwnCustomerIsTaggedAsYours(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[{"id":"c1","fullName":"Khách A",
		"assignee":{"fullName":"Nguyễn Mỹ Huy","personCode":"HS0011"}}],
		"pagination":{"total":1}}`

	res := crmTool(s).Execute(crmCtx("HS0011"), map[string]any{"action": "list"})
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	cs, _ := got["customers"].([]any)
	first, _ := cs[0].(map[string]any)
	if first["your_role"] != "phu_trach" {
		t.Errorf("your_role = %v, want phu_trach", first["your_role"])
	}
}

// A customer taken out of the CRM is still in the address book, the chat and
// the notes. "Không có khách này" is the one answer that is always wrong
// about them, and the bot gave it three different ways before §6.14.
func TestAnExitedCustomerIsNotMissing(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"id":"c9","fullName":"Khách Cũ","inCrm":false,
		"crmExitedAt":"2026-11-14T10:00:00Z","crmExitReason":"khong-nhu-cau",
		"crmStatus":{"name":"Mới"},"assignee":{"fullName":"Phạm Chí Thành"}}`

	res := crmTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "get", "customer": "c9"})
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	if got["in_crm"] != false {
		t.Errorf("in_crm = %v, want false", got["in_crm"])
	}
	left, _ := got["left_crm"].(map[string]any)
	if left["on"] != "14/11/2026" {
		t.Errorf("left on %v, want 14/11/2026", left["on"])
	}
	// The code is for the machine; the person needs the words.
	if left["reason"] != "không có nhu cầu" {
		t.Errorf("reason = %v, want the readable phrase", left["reason"])
	}
	say, _ := got["say"].(string)
	if !strings.Contains(say, "ĐÃ RA khỏi CRM") {
		t.Errorf("nothing tells the model to say they left: %q", say)
	}
}

// Searching by name finds nothing, so look again among the ones who left
// rather than reporting a customer who plainly exists as missing.
func TestASearchThatFindsNothingLooksAmongTheExited(t *testing.T) {
	s := newCRMServer(t)
	var sawInclude []string
	s.Server.Config.Handler = httpHandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawInclude = append(sawInclude, r.URL.Query().Get("includeExited"))
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("includeExited") == "true" {
			_, _ = w.Write([]byte(`{"items":[{"id":"c9","fullName":"Khách Cũ","inCrm":false,
				"crmExitedAt":"2026-11-14T10:00:00Z","crmExitReason":"spam"}],
				"pagination":{"total":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[],"pagination":{"total":0}}`))
	})

	res := crmTool(s).Execute(crmCtx("HS0001"),
		map[string]any{"action": "list", "search": "Khách Cũ"})
	if len(sawInclude) != 2 || sawInclude[0] == "true" || sawInclude[1] != "true" {
		t.Fatalf("calls made with includeExited=%v, want a normal search then a wider one", sawInclude)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("result is not JSON: %s", res.ForLLM)
	}
	say, _ := got["say"].(string)
	if !strings.Contains(say, "không có khách này") {
		t.Errorf("nothing warns the model off the wrong answer: %q", say)
	}
	if !strings.Contains(res.ForLLM, "Khách Cũ") {
		t.Errorf("the customer that was found is not in the result: %s", res.ForLLM)
	}
}

// A listing that finds people normally must not go looking for leavers too —
// that would quietly mix customers who left into an ordinary answer.
func TestAListingThatFindsPeopleDoesNotWiden(t *testing.T) {
	s := newCRMServer(t)
	var calls int
	s.Server.Config.Handler = httpHandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[{"id":"c1","fullName":"Khách A","inCrm":true}],
			"pagination":{"total":1}}`))
	})

	crmTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "list", "search": "Khách A"})
	if calls != 1 {
		t.Errorf("made %d calls, want 1 — no widening when the search worked", calls)
	}
}

// Writing against somebody who left is refused with the CRM's own sentence.
// Relaying it and asking is the whole behaviour; bringing them back without
// asking puts them on a board and into the reporting unasked.
func TestWritingToAnExitedCustomerAsksBeforeBringingThemBack(t *testing.T) {
	s := newCRMServer(t)
	s.status = 409
	s.body = `{"error":{"code":"conflict","message":"Khách đã được đưa ra khỏi CRM ngày 14/11/2026 (lý do: không có nhu cầu).",
		"details":{"reason":"not_in_crm","customerId":"c9","exitedAt":"2026-11-14T10:00:00Z","exitReason":"khong-nhu-cau"}}}`

	res := crmTool(s).Execute(crmCtx("HS0001"),
		map[string]any{"action": "note", "customer": "c9", "text": "khách hỏi lại"})
	if !res.IsError {
		t.Fatal("a write against an exited customer was treated as fine")
	}
	for _, want := range []string{
		"KHÔNG phải không có khách này",
		"đưa khách trở lại CRM không?",
		"c9",
		"TUYỆT ĐỐI không tự đưa khách trở lại",
	} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the refusal is missing %q:\n%s", want, res.ForLLM)
		}
	}
}

// The refusal points at action="enter", so that action has to exist — the
// old enter_by_phone message pointed at it for months and it never did.
func TestEnterBringsACustomerBack(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"result":"entered"}`

	res := crmTool(s).Execute(crmCtx("HS0001"),
		map[string]any{"action": "enter", "customer": "c9"})
	if res.IsError {
		t.Fatalf("enter failed: %s", res.ForLLM)
	}
	if !strings.Contains(s.lastPath, "/crm/customers/c9/enter") {
		t.Errorf("called %q, want the enter endpoint for c9", s.lastPath)
	}
}

// The CRM sends its own short link with every customer. That is the one that
// goes into a chat — for a long time this side ignored it and built a link
// out of the customer's id instead.
func TestACustomerCarriesTheCRMsShortLink(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[{"id":"09cb4f1d-4061-400c-976a-8da6bb41a2bd","fullName":"Chị Lan","inCrm":true,
		"profileUrl":"https://zalo.hsholding.vn/crm/1019"}],"pagination":{"total":1}}`
	res := crmTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "list"})
	if !strings.Contains(res.ForLLM, `https://zalo.hsholding.vn/crm/1019"`) || strings.Contains(res.ForLLM, "ho-so") {
		t.Errorf("the reply does not carry the short link: %s", res.ForLLM)
	}
}

// A long list is read page by page with the same filters, not by guessing at
// phone prefixes: page 2 asks the CRM for the next fifteen.
func TestALongListIsReadPageByPage(t *testing.T) {
	s := newCRMServer(t)
	s.body = `{"items":[{"id":"c1","fullName":"Khách A"}],"pagination":{"total":40,"hasMore":true}}`

	res := crmTool(s).Execute(crmCtx("HS0006"), map[string]any{"action": "list", "page": float64(2)})
	if res.IsError {
		t.Fatalf("list failed: %s", res.ForLLM)
	}
	if !strings.Contains(s.lastQuery, "offset=15") {
		t.Errorf("page 2 should ask for offset 15, sent %q", s.lastQuery)
	}
	if !strings.Contains(res.ForLLM, "page 3") {
		t.Errorf("the result should point at the next page: %s", res.ForLLM)
	}
	crmTool(s).Execute(crmCtx("HS0006"), map[string]any{"action": "list"})
	if strings.Contains(s.lastQuery, "offset") {
		t.Errorf("the first page should send no offset, sent %q", s.lastQuery)
	}
}
