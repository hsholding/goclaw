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
	if _, ok := body["category"]; ok {
		t.Errorf("a category was sent with given work: %v", body["category"])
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
