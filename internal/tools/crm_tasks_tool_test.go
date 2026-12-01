package tools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

// taskServer stands in for Ant CRM's task module and records what was sent.
type taskServer struct {
	*httptest.Server
	calls  []string // "METHOD path"
	bodies map[string]map[string]any
	tasks  string // JSON array served by GET /tasks
}

const assignableJSON = `[
	{"id":"u2","fullName":"Nguyễn Mỹ Huy","personCode":"HS0011","linked":true},
	{"id":"u3","fullName":"Tạ Văn Thảo","personCode":null,"linked":false}]`

func newTaskServer(t *testing.T) *taskServer {
	t.Helper()
	s := &taskServer{bodies: map[string]map[string]any{}, tasks: `[]`}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		s.calls = append(s.calls, key)
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			s.bodies[key] = m
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/tasks/assignable":
			_, _ = w.Write([]byte(assignableJSON))
		case r.Method == http.MethodGet && r.URL.Path == "/tasks":
			_, _ = w.Write([]byte(`{"items":` + s.tasks + `,"scope":"me","pagination":{"total":2}}`))
		default:
			_, _ = w.Write([]byte(`{"changed":true,"task":{"id":"t1","no":128,"title":"Soạn báo giá"}}`))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *taskServer) called(key string) bool {
	for _, c := range s.calls {
		if c == key {
			return true
		}
	}
	return false
}

func taskTool(s *taskServer) *CRMTasksTool {
	return NewCRMTasksTool(CRMDeps{Client: antcrm.NewClient(s.URL, "test-key")})
}

// Giving work names a colleague; the CRM is sent their person code, taken
// from the list of people this caller may give work to.
func TestGivingWorkSendsTheColleaguesCode(t *testing.T) {
	s := newTaskServer(t)
	res := taskTool(s).Execute(crmCtx("HS0001"), map[string]any{
		"action": "create", "title": "Soạn báo giá", "assignee": "huy", "due": "2099-11-20", "category": "health",
	})
	if res.IsError {
		t.Fatalf("refused: %s", res.ForLLM)
	}
	body := s.bodies["POST /tasks"]
	if body["assigneeCode"] != "HS0011" {
		t.Errorf("assigneeCode = %v", body["assigneeCode"])
	}
	// A day with no time is sent as such, not as an invented midnight.
	if body["hasTime"] != false {
		t.Errorf("hasTime = %v; a bare date has no time", body["hasTime"])
	}
	// Work given to somebody is work, whatever category was said.
	if body["category"] != "work" {
		t.Errorf("given work was sent as %v", body["category"])
	}
}

// A colleague the CRM has not linked to the bot cannot be given work through
// it, and the refusal says why instead of "not found".
func TestAnUnlinkedColleagueIsRefusedInWords(t *testing.T) {
	s := newTaskServer(t)
	res := taskTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "create", "title": "x", "assignee": "Thảo"})
	if !res.IsError || !strings.Contains(res.ForLLM, "chưa nối mã nhân sự") {
		t.Errorf("want a refusal naming the missing link, got: %s", res.ForLLM)
	}
	if s.called("POST /tasks") {
		t.Errorf("a task was created anyway")
	}
}

// Deleting takes a second turn: a model talked into it cannot be the
// person's next message.
func TestDeletingATaskTakesASecondTurn(t *testing.T) {
	s := newTaskServer(t)
	s.tasks = `[{"id":"t1","no":128,"title":"Soạn báo giá","category":"work"}]`
	tool := taskTool(s)
	args := map[string]any{"action": "delete", "task": "128"}

	turn1 := WithRunTurn(crmCtx("HS0001"), "turn-1", "xoá việc 128")
	res := tool.Execute(turn1, args)
	if res.IsError || !strings.Contains(res.ForLLM, "needs_confirmation") {
		t.Fatalf("the first call did not preview: %s", res.ForLLM)
	}
	args["confirmed"] = true
	if res = tool.Execute(turn1, args); !res.IsError {
		t.Errorf("a same-turn confirmation was accepted")
	}
	if s.called("DELETE /tasks/t1") {
		t.Fatalf("the task was deleted without a second turn")
	}
	res = tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-2", "ừ xoá đi"), args)
	if res.IsError || !s.called("DELETE /tasks/t1") {
		t.Errorf("the confirmed delete did not go through: %s", res.ForLLM)
	}
}

// Words that fit two tasks are refused with both, by number.
func TestWordsFittingTwoTasksAreRefused(t *testing.T) {
	s := newTaskServer(t)
	s.tasks = `[{"id":"t1","no":128,"title":"Soạn báo giá A"},{"id":"t2","no":131,"title":"Soạn báo giá B"}]`
	res := taskTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "done", "task": "báo giá"})
	if !res.IsError || !strings.Contains(res.ForLLM, "#128") || !strings.Contains(res.ForLLM, "#131") {
		t.Errorf("want a refusal listing both, got: %s", res.ForLLM)
	}
	if s.called("POST /tasks/t1/done") || s.called("POST /tasks/t2/done") {
		t.Errorf("a task was closed on a guess")
	}
}

// Everybody in a group reads the reply. Private tasks are left out, and a
// phone number typed into a title is masked.
func TestAGroupReplyHidesPrivateTasksAndPhoneNumbers(t *testing.T) {
	s := newTaskServer(t)
	s.tasks = `[{"id":"t1","no":1,"title":"Báo giá chị Tú 039 4241433","category":"work"},
		{"id":"t2","no":2,"title":"Đi khám răng","category":"health"}]`
	res := taskTool(s).Execute(WithToolPeerKind(crmCtx("HS0011"), "group"), map[string]any{"action": "list"})
	if res.IsError {
		t.Fatalf("refused: %s", res.ForLLM)
	}
	if strings.Contains(res.ForLLM, "khám răng") {
		t.Errorf("a private task was shown in a group")
	}
	if strings.Contains(res.ForLLM, "4241433") || !strings.Contains(res.ForLLM, "433") {
		t.Errorf("the phone number was not masked: %s", res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "privacy") {
		t.Errorf("the reply does not say something was left out")
	}
}

// A run with nobody behind it — a schedule, a heartbeat — never reaches the
// task list.
func TestARunWithNoSenderNeverReachesTheTaskList(t *testing.T) {
	s := newTaskServer(t)
	res := taskTool(s).Execute(t.Context(), map[string]any{"action": "list"})
	if !res.IsError || len(s.calls) != 0 {
		t.Errorf("the CRM was called without a verified sender")
	}
}

// The reasons the task module refuses with each get their own advice.
func TestTaskRefusalsSayWhatToDo(t *testing.T) {
	for reason, want := range map[string]string{
		"cannot_assign":         "own department",
		"only_assigner_deletes": "Only the person who gave",
		"assignee_not_linked":   "not been linked",
	} {
		err := &antcrm.APIError{Status: 403, Code: antcrm.CodeForbiddenActor, Details: map[string]any{"reason": reason}}
		if got := taskErrorText(err); !strings.Contains(got, want) {
			t.Errorf("%s: %q lacks %q", reason, got, want)
		}
	}
}

// The owner's rule: a task is work unless the person's own message calls it
// personal. The model thinking it sounds personal is not enough to hide it
// from their manager.
func TestATaskIsWorkUnlessThePersonSaysPersonal(t *testing.T) {
	create := func(message string, args map[string]any) (map[string]any, *Result) {
		s := newTaskServer(t)
		args["action"] = "create"
		res := taskTool(s).Execute(WithRunTurn(crmCtx("HS0011"), "turn-1", message), args)
		return s.bodies["POST /tasks"], res
	}

	body, _ := create("nhắc em mai đi khám răng", map[string]any{"title": "Đi khám răng"})
	if body["category"] != "work" {
		t.Errorf("no category given: sent %v, want work", body["category"])
	}

	body, res := create("nhắc em mai đi khám răng", map[string]any{"title": "Đi khám răng", "category": "health"})
	if body["category"] != "work" || !strings.Contains(res.ForLLM, "category_note") {
		t.Errorf("the model chose health unasked: sent %v, note present=%v", body["category"], strings.Contains(res.ForLLM, "category_note"))
	}

	body, res = create("ghi việc cá nhân: mai đi khám răng", map[string]any{"title": "Đi khám răng", "category": "health"})
	if body["category"] != "health" || strings.Contains(res.ForLLM, "category_note") {
		t.Errorf("the person said personal: sent %v", body["category"])
	}

	// Typed without accents still counts; a word that merely contains the
	// letters does not.
	body, _ = create("viec ca nhan: di kham rang", map[string]any{"title": "x", "category": "health"})
	if body["category"] != "health" {
		t.Errorf("unaccented \"ca nhan\" was not recognised: %v", body["category"])
	}
	body, _ = create("báo cáo tài chính quý 4", map[string]any{"title": "x", "category": "finance"})
	if body["category"] != "work" {
		t.Errorf("a work task was filed as personal finance: %v", body["category"])
	}
}

// Somebody Ant CRM does not serve is sent to the gateway's own reminders,
// not turned away.
func TestSomebodyOutsideTheCRMIsPointedAtTheReminderBook(t *testing.T) {
	err := &antcrm.APIError{Status: 403, Code: antcrm.CodeActorNotLinked}
	if got := taskErrorText(err); !strings.Contains(got, "lich-nhac-hen") || !strings.Contains(got, "do not refuse") {
		t.Errorf("an unlinked person is not pointed at the reminder book: %q", got)
	}
}

// Seen live: the model put a new task's wording in "task" rather than
// "title", was told only "a task needs a title", and repeated the same call
// six times. On create the words can only be the title, so they are taken
// as one.
func TestANewTasksWordingIsAcceptedInEitherParameter(t *testing.T) {
	s := newTaskServer(t)
	res := taskTool(s).Execute(crmCtx("HS0001"), map[string]any{
		"action": "create", "task": "Ghé thăm ba và bay flycam ở vườn nhà", "due": "2099-11-15 17:00",
	})
	if res.IsError {
		t.Fatalf("refused: %s", res.ForLLM)
	}
	body := s.bodies["POST /tasks"]
	if body["title"] != "Ghé thăm ba và bay flycam ở vườn nhà" || body["hasTime"] != true {
		t.Errorf("sent title=%v hasTime=%v", body["title"], body["hasTime"])
	}

	// The wording filed under another name, or only as the description, is
	// taken as the title rather than bounced back for a retry.
	for _, args := range []map[string]any{
		{"action": "create", "step": "Duyệt báo giá căn 2PN", "due": "2099-11-18"},
		{"action": "create", "description": "Nâng cấp hạn mức thẻ VIB", "due": "2099-11-16 18:00"},
	} {
		if res := taskTool(s).Execute(crmCtx("HS0001"), args); res.IsError {
			t.Fatalf("%v refused: %s", args, res.ForLLM)
		}
	}
	if got := s.bodies["POST /tasks"]["title"]; got != "Nâng cấp hạn mức thẻ VIB" {
		t.Errorf("description was not used as the title: %v", got)
	}

	// With nothing to go on, the refusal names the parameter to fill.
	res = taskTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "create"})
	if !res.IsError || !strings.Contains(res.ForLLM, `"title"`) {
		t.Errorf("the refusal does not name the parameter: %s", res.ForLLM)
	}
}

// Several tasks from one message are read back first and filed only after
// the person's next message agrees — and only the list that was read back.
func TestSeveralTasksAreReadBackBeforeBeingFiled(t *testing.T) {
	var batch map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/tasks/assignable":
			_, _ = w.Write([]byte(assignableJSON))
		case "/tasks/batch":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &batch)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"created":1,"failed":1,"results":[
				{"index":0,"ok":true,"task":{"id":"t1","no":201,"title":"Gọi nhà thầu"}},
				{"index":1,"ok":false,"status":409,"error":{"code":"conflict","message":"x","details":{"reason":"too_many_overdue","count":11,"limit":10}}}]}`))
		}
	}))
	defer srv.Close()
	tool := NewCRMTasksTool(CRMDeps{Client: antcrm.NewClient(srv.URL, "k")})
	args := map[string]any{"action": "create_many", "items": []any{
		map[string]any{"title": "Gọi nhà thầu", "due": "2099-11-20 09:00", "assignee": "huy"},
		map[string]any{"title": "Nộp báo cáo thuế"},
	}}

	turn1 := WithRunTurn(crmCtx("HS0001"), "turn-1", "mai gọi nhà thầu, nộp báo cáo thuế")
	res := tool.Execute(turn1, args)
	if res.IsError || !strings.Contains(res.ForLLM, "needs_confirmation") || !strings.Contains(res.ForLLM, "Nguyễn Mỹ Huy") {
		t.Fatalf("the first call did not read the list back: %s", res.ForLLM)
	}
	args["confirmed"] = true
	if res = tool.Execute(turn1, args); !res.IsError || batch != nil {
		t.Fatalf("filed in the same turn as the preview")
	}

	// A different list is not what was agreed to.
	other := map[string]any{"action": "create_many", "confirmed": true, "items": []any{map[string]any{"title": "Việc khác hẳn"}}}
	if res = tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-2", "ok"), other); !res.IsError || batch != nil {
		t.Fatalf("a list that was never previewed was filed")
	}

	res = tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-3", "đúng rồi em"), args)
	if res.IsError {
		t.Fatalf("the agreed list was refused: %s", res.ForLLM)
	}
	items, _ := batch["items"].([]any)
	first, _ := items[0].(map[string]any)
	if len(items) != 2 || first["assigneeCode"] != "HS0011" || first["category"] != "work" {
		t.Errorf("batch body is wrong: %v", batch)
	}
	// One line went through and one did not; the reply says which and why.
	for _, want := range []string{`"filed_count":1`, "Nộp báo cáo thuế", "11 late tasks", "refused_note"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the reply lacks %q: %s", want, res.ForLLM)
		}
	}
}

// A task carried too long is not dropped without a reason, and the reason is
// recorded before the task goes.
func TestDroppingALongCarriedTaskNeedsAReason(t *testing.T) {
	s := newTaskServer(t)
	s.tasks = `[{"id":"t1","no":128,"title":"Việc tồn lâu","category":"work","needsDecision":true,"rescheduleCount":1}]`
	tool := taskTool(s)

	res := tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-1", "bỏ việc 128"), map[string]any{"action": "delete", "task": "128"})
	if !res.IsError || !strings.Contains(res.ForLLM, "reason") {
		t.Fatalf("dropped without asking why: %s", res.ForLLM)
	}
	args := map[string]any{"action": "delete", "task": "128", "reason": "khách huỷ"}
	tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-2", "bỏ vì khách huỷ"), args)
	args["confirmed"] = true
	res = tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-3", "ừ"), args)
	if res.IsError || !s.called("DELETE /tasks/t1") {
		t.Fatalf("the confirmed drop did not go through: %s", res.ForLLM)
	}
	if note := s.bodies["POST /tasks/t1/notes"]; note["text"] != "Bỏ việc: khách huỷ" {
		t.Errorf("the reason was not recorded: %v", note)
	}
}

// A listing marks a task that may not be quietly moved again.
func TestALongCarriedTaskIsMarkedInAListing(t *testing.T) {
	s := newTaskServer(t)
	s.tasks = `[{"id":"t1","no":128,"title":"Việc tồn lâu","category":"work","needsDecision":true,"rescheduleCount":2}]`
	res := taskTool(s).Execute(crmCtx("HS0001"), map[string]any{"action": "list"})
	if !strings.Contains(res.ForLLM, "needs_decision") || !strings.Contains(res.ForLLM, `"times_moved":2`) {
		t.Errorf("the listing does not mark it: %s", res.ForLLM)
	}
}

// Against a CRM that has no batch endpoint yet, an agreed list is still
// filed — one line at a time.
func TestAnAgreedListIsFiledEvenWithoutTheBatchEndpoint(t *testing.T) {
	var created []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/tasks/batch" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not_found"}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		created = append(created, m["title"].(string))
		_, _ = w.Write([]byte(`{"changed":true,"task":{"id":"t","no":1,"title":"x"}}`))
	}))
	defer srv.Close()
	tool := NewCRMTasksTool(CRMDeps{Client: antcrm.NewClient(srv.URL, "k")})
	args := map[string]any{"action": "create_many", "items": []any{
		map[string]any{"title": "Việc một"}, map[string]any{"title": "Việc hai"},
	}}
	tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-1", "x"), args)
	args["confirmed"] = true
	res := tool.Execute(WithRunTurn(crmCtx("HS0001"), "turn-2", "ok"), args)
	if res.IsError || len(created) != 2 || !strings.Contains(res.ForLLM, `"filed_count":2`) {
		t.Errorf("want both filed one by one, got %v: %s", created, res.ForLLM)
	}
}

// Telling the bot a task is done gets the next one suggested in the same
// reply, read from the CRM's day summary for that person.
func TestMarkingDoneSuggestsWhatComesNext(t *testing.T) {
	var digestAs string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/tasks/digest":
			digestAs = r.Header.Get("X-Ant-Acting-Person")
			_, _ = w.Write([]byte(`{"today":[{"id":"t1","no":128,"title":"Soạn báo giá"},{"id":"t2","no":131,"title":"Gửi hợp đồng","category":"work"}]}`))
		case r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"items":[{"id":"t1","no":128,"title":"Soạn báo giá","category":"work"}],"scope":"me","pagination":{"total":1}}`))
		default:
			_, _ = w.Write([]byte(`{"changed":true,"task":{"id":"t1","no":128,"title":"Soạn báo giá","status":"done"}}`))
		}
	}))
	defer srv.Close()
	res := NewCRMTasksTool(CRMDeps{Client: antcrm.NewClient(srv.URL, "k")}).
		Execute(crmCtx("HS0011"), map[string]any{"action": "done", "task": "128"})
	if res.IsError || digestAs != "HS0011" {
		t.Fatalf("refused or read as %q: %s", digestAs, res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "next_task") || !strings.Contains(res.ForLLM, "Gửi hợp đồng") || strings.Contains(res.ForLLM, `"next_task":{"done":false,"id":"t1"`) {
		t.Errorf("the reply does not suggest the next task: %s", res.ForLLM)
	}
}

// Starting the clock on one task stops the one that was running, and the
// reply says which and how long it ran.
func TestStartingAClockSaysWhatItStopped(t *testing.T) {
	var startBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/tasks/t1/start":
			raw, _ := io.ReadAll(r.Body)
			startBody = r.Header.Get("Content-Type") + " " + string(raw)
			_, _ = w.Write([]byte(`{"changed":true,"startedAt":"2026-11-20T09:00:00+07:00",
				"stopped":{"minutes":35,"task":{"id":"t0","no":120,"title":"Việc đang chạy trước"}},
				"task":{"id":"t1","no":128,"title":"Soạn báo giá","running":true}}`))
		case r.URL.Path == "/tasks/stop":
			_, _ = w.Write([]byte(`{"changed":false,"minutes":0,"task":null}`))
		default:
			_, _ = w.Write([]byte(`{"items":[{"id":"t1","no":128,"title":"Soạn báo giá","category":"work"}],"scope":"me","pagination":{"total":1}}`))
		}
	}))
	defer srv.Close()
	tool := NewCRMTasksTool(CRMDeps{Client: antcrm.NewClient(srv.URL, "k")})

	res := tool.Execute(crmCtx("HS0011"), map[string]any{"action": "start", "task": "128"})
	if res.IsError {
		t.Fatalf("refused: %s", res.ForLLM)
	}
	for _, want := range []string{`"started":true`, "clock_running", "#120 Việc đang chạy trước", `"minutes":35`} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the reply lacks %q: %s", want, res.ForLLM)
		}
	}
	// The CRM refuses a POST with no body, so an empty object goes with it.
	if startBody != "application/json {}" {
		t.Errorf("start was sent as %q", startBody)
	}

	res = tool.Execute(crmCtx("HS0011"), map[string]any{"action": "stop"})
	if res.IsError || !strings.Contains(res.ForLLM, `"stopped":false`) {
		t.Errorf("stopping with nothing running should say so: %s", res.ForLLM)
	}
}

// Time said in words is recorded as said; a figure outside one working day,
// or none at all, is asked about rather than guessed.
func TestLoggingTimeNeedsARealNumber(t *testing.T) {
	s := newTaskServer(t)
	s.tasks = `[{"id":"t1","no":128,"title":"Soạn báo giá","category":"work"}]`
	tool := taskTool(s)
	for _, bad := range []any{nil, float64(0), float64(600)} {
		res := tool.Execute(crmCtx("HS0011"), map[string]any{"action": "log_time", "task": "128", "minutes": bad})
		if !res.IsError || s.called("POST /tasks/t1/time") {
			t.Errorf("minutes=%v was accepted", bad)
		}
	}
	res := tool.Execute(WithRunTurn(crmCtx("HS0011"), "turn-1", "việc 128 em làm 45 phút"),
		map[string]any{"action": "log_time", "task": "128", "minutes": float64(45)})
	if res.IsError || s.bodies["POST /tasks/t1/time"]["minutes"] != float64(45) {
		t.Errorf("45 minutes was not recorded: %s", res.ForLLM)
	}
}

// A team summary is numbers for whoever leads the team; somebody who leads
// nobody is told so in words.
func TestATeamSummaryIsForWhoeverLeadsTheTeam(t *testing.T) {
	lead := true
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/crm/phong-ban":
			_, _ = w.Write([]byte(`{"items":[{"id":"d1","name":"HS_Phong_Kinh_Doanh","path":"HS / HS_Phong_Kinh_Doanh"},
				{"id":"d2","name":"HS_PKD_1","path":"HS / HS_Phong_Kinh_Doanh / HS_PKD_1"},{"id":"d3","name":"HS_Marketing","path":"HS / HS_Marketing"}]}`))
		case "/tasks/digest/team":
			asked = r.URL.Query().Get("departmentId")
			if !lead {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":"forbidden_actor","message":"x","details":{"reason":"not_team_lead"}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"date":"2026-11-20","department":{"id":"d3","name":"HS_Marketing"},
				"members":[{"fullName":"Huy","personCode":"HS0011","linked":true,"todayCount":3,"doneToday":1,"overdueCount":2,"needsDecisionCount":1}],
				"totals":{"memberCount":1,"todayCount":3,"doneToday":1,"overdueCount":2}}`))
		}
	}))
	defer srv.Close()
	tool := NewCRMTasksTool(CRMDeps{Client: antcrm.NewClient(srv.URL, "k")})

	res := tool.Execute(crmCtx("HS0001"), map[string]any{"action": "team", "department": "marketing"})
	if res.IsError || asked != "d3" {
		t.Fatalf("refused or asked for %q: %s", asked, res.ForLLM)
	}
	for _, want := range []string{`"name":"Huy"`, `"late":2`, `"need_a_decision":1`, "HS_Marketing"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the summary lacks %q: %s", want, res.ForLLM)
		}
	}
	// "kinh doanh" fits a department and the one under it: ask, do not pick.
	res = tool.Execute(crmCtx("HS0001"), map[string]any{"action": "team", "department": "pkd"})
	if res.IsError {
		t.Errorf("an unambiguous name was refused: %s", res.ForLLM)
	}
	res = tool.Execute(crmCtx("HS0001"), map[string]any{"action": "team", "department": "HS"})
	if !res.IsError || !strings.Contains(res.ForLLM, "Never pick") {
		t.Errorf("an ambiguous name was not refused: %s", res.ForLLM)
	}
	lead = false
	res = tool.Execute(crmCtx("HS0011"), map[string]any{"action": "team"})
	if !res.IsError || !strings.Contains(res.ForLLM, "does not lead a department") {
		t.Errorf("want a plain refusal for somebody who leads nobody: %s", res.ForLLM)
	}
}
