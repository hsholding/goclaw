package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// staffFakeStore embeds the interface so any method this test does not set
// panics loudly if a code path reaches the database when it should have
// refused earlier.
type staffFakeStore struct {
	store.TeamStore
	lastQuery store.TeamTaskPersonQuery
	tasks     []store.TeamTaskData
	created   *store.TeamTaskData
}

func (f *staffFakeStore) ListPersonTasks(_ context.Context, q store.TeamTaskPersonQuery) ([]store.TeamTaskData, error) {
	f.lastQuery = q
	return f.tasks, nil
}

func (f *staffFakeStore) CountPersonTasks(_ context.Context, q store.TeamTaskPersonQuery) (int, error) {
	f.lastQuery = q
	return len(f.tasks), nil
}

func (f *staffFakeStore) CreateTask(_ context.Context, task *store.TeamTaskData) error {
	task.ID = store.GenNewID()
	task.Identifier = "T-001-aaaa"
	f.created = task
	return nil
}

var staffTeamID = uuid.MustParse("11111111-1111-1111-1111-111111111111")

// staffTestPeople mirrors the shape of a real directory: codes are the identity,
// levels decide who may look at whose work.
func staffTestPeople() []store.TenantUserData {
	name := func(s string) *string { return &s }
	meta := func(level, dept string) json.RawMessage {
		return json.RawMessage(`{"level":"` + level + `","department":"` + dept + `"}`)
	}
	return []store.TenantUserData{
		{UserID: "HS0001", DisplayName: name("Thành Phạm"), Metadata: meta("chu", "Ban giám đốc")},
		{UserID: "HS0006", DisplayName: name("Trịnh Minh Pháp"), Metadata: meta("ceo", "Ban điều hành")},
		{UserID: "HS0009", DisplayName: name("Tạ Văn Thảo"), Metadata: meta("nhan-vien", "")},
		{UserID: "HS0010", DisplayName: name("Ngoán"), Metadata: meta("nhan-vien", "")},
	}
}

func staffTestTool(f *staffFakeStore, notify func(context.Context, string, string) error) *StaffTasksTool {
	return NewStaffTasksTool(StaffTasksDeps{
		Teams: f,
		ResolveTeam: func(context.Context) (uuid.UUID, error) {
			return staffTeamID, nil
		},
		ListPeople: func(context.Context, uuid.UUID) ([]store.TenantUserData, error) {
			return staffTestPeople(), nil
		},
		Notify: notify,
	})
}

// staffCtxAs builds a context carrying the person the SYSTEM resolved, which is
// the only identity these tools trust.
func staffCtxAs(code, level string) context.Context {
	return store.WithVerifiedPerson(context.Background(), &store.VerifiedPerson{
		UserID: code, Level: level,
	})
}

func TestARunWithNoVerifiedSenderCannotTouchAnyonesTasks(t *testing.T) {
	// Cron runs, heartbeats and sub-agents have no person behind them. If they
	// could read tasks, "what is on my plate" would answer for whoever the
	// model last had in mind.
	tool := staffTestTool(&staffFakeStore{}, nil)
	res := tool.Execute(context.Background(), map[string]any{"action": "list"})
	if !res.IsError {
		t.Fatalf("a run with no verified sender was allowed to list tasks: %s", res.ForLLM)
	}
}

func TestAnEmployeeOnlySeesTasksTheyAreAPartyTo(t *testing.T) {
	f := &staffFakeStore{}
	tool := staffTestTool(f, nil)

	res := tool.Execute(staffCtxAs("HS0009", "nhan-vien"), map[string]any{"action": "list"})
	if res.IsError {
		t.Fatalf("listing own tasks failed: %s", res.ForLLM)
	}
	if f.lastQuery.Involving != "HS0009" {
		t.Errorf("the visibility fence was not applied: Involving = %q, want %q",
			f.lastQuery.Involving, "HS0009")
	}
}

func TestAnEmployeeCannotAskForEveryonesTasks(t *testing.T) {
	f := &staffFakeStore{}
	tool := staffTestTool(f, nil)

	res := tool.Execute(staffCtxAs("HS0009", "nhan-vien"), map[string]any{
		"action": "list", "scope": "all",
	})
	if !res.IsError {
		t.Fatalf("an employee was shown the whole company's tasks: %s", res.ForLLM)
	}
	if f.lastQuery.TeamID != uuid.Nil {
		t.Error("the refusal still reached the database; it must be decided before the query")
	}
}

func TestAnOverseerSeesEveryonesTasks(t *testing.T) {
	for _, level := range []string{"chu", "ceo", "quan-ly"} {
		f := &staffFakeStore{}
		tool := staffTestTool(f, nil)
		res := tool.Execute(staffCtxAs("HS0001", level), map[string]any{
			"action": "list", "scope": "all",
		})
		if res.IsError {
			t.Fatalf("level %q was refused the full picture: %s", level, res.ForLLM)
		}
		if f.lastQuery.Involving != "" {
			t.Errorf("level %q was fenced to %q; an overseer should see everyone",
				level, f.lastQuery.Involving)
		}
	}
}

func TestAPersonWithNoLevelGetsTheNarrowView(t *testing.T) {
	// A directory row with no level is someone nobody has placed yet. Missing
	// data must lose visibility, never grant it.
	f := &staffFakeStore{}
	tool := staffTestTool(f, nil)
	res := tool.Execute(staffCtxAs("HS0009", ""), map[string]any{"action": "list", "scope": "all"})
	if !res.IsError {
		t.Fatalf("a person with no level was treated as an overseer: %s", res.ForLLM)
	}
}

func TestAskingWhatIGaveSomeoneQueriesBothSides(t *testing.T) {
	f := &staffFakeStore{}
	tool := staffTestTool(f, nil)

	res := tool.Execute(staffCtxAs("HS0001", "chu"), map[string]any{
		"action": "list", "scope": "given", "person": "Thảo",
	})
	if res.IsError {
		t.Fatalf("listing what I gave Thao failed: %s", res.ForLLM)
	}
	if f.lastQuery.Requester != "HS0001" {
		t.Errorf("Requester = %q, want the person asking (HS0001)", f.lastQuery.Requester)
	}
	if f.lastQuery.Assignee != "HS0009" {
		t.Errorf("Assignee = %q, want Thao (HS0009)", f.lastQuery.Assignee)
	}
}

func TestATaskIsNeverCreatedForAGuessedPerson(t *testing.T) {
	f := &staffFakeStore{}
	tool := staffTestTool(f, nil)

	// "Nguyen" matches nobody in this directory.
	res := tool.Execute(staffCtxAs("HS0001", "chu"), map[string]any{
		"action": "create", "person": "Nguyen", "subject": "làm báo giá",
	})
	if !res.IsError {
		t.Fatalf("a task was created for a person who does not exist: %s", res.ForLLM)
	}
	if f.created != nil {
		t.Fatal("the task was written to the database despite the unknown assignee")
	}
}

func TestCreatingATaskRecordsBothSidesAndTheDeadline(t *testing.T) {
	f := &staffFakeStore{}
	var notified, notifiedText string
	tool := staffTestTool(f, func(_ context.Context, code, text string) error {
		notified, notifiedText = code, text
		return nil
	})

	res := tool.Execute(staffCtxAs("HS0001", "chu"), map[string]any{
		"action": "create", "person": "HS0009",
		"subject": "làm báo giá cho khách A", "due": "2026-12-01",
	})
	if res.IsError {
		t.Fatalf("create failed: %s", res.ForLLM)
	}
	if f.created == nil {
		t.Fatal("nothing was written")
	}
	if f.created.AssigneeUserID != "HS0009" {
		t.Errorf("assignee = %q, want HS0009", f.created.AssigneeUserID)
	}
	if f.created.UserID != "HS0001" {
		t.Errorf("requester = %q, want HS0001 — without it, 'what did I give out' cannot work",
			f.created.UserID)
	}
	if f.created.DueAt == nil {
		t.Fatal("the deadline was dropped")
	}
	// A bare date means the end of that day, not midnight at its start.
	if h := f.created.DueAt.Hour(); h != 23 {
		t.Errorf("a bare date landed at %02d:00; a deadline of 'the 1st' means end of the 1st", h)
	}
	if notified != "HS0009" {
		t.Errorf("notified %q, want HS0009", notified)
	}
	if !strings.Contains(notifiedText, "làm báo giá cho khách A") {
		t.Errorf("the notice did not say what the task is: %q", notifiedText)
	}
}

func TestNobodyIsMessagedWhenNotificationsAreOff(t *testing.T) {
	// Notify is nil until the owner turns proactive messaging on. Creating a
	// task must still work; it just stays quiet.
	f := &staffFakeStore{}
	tool := staffTestTool(f, nil)
	res := tool.Execute(staffCtxAs("HS0001", "chu"), map[string]any{
		"action": "create", "person": "HS0009", "subject": "x",
	})
	if res.IsError {
		t.Fatalf("create failed with notifications off: %s", res.ForLLM)
	}
}

func TestAnEmployeeCannotReadATaskByGuessingItsID(t *testing.T) {
	other := store.GenNewID()
	f := &staffFakeStore{}
	f.TeamStore = nil
	tool := staffTestTool(f, nil)

	// find() goes through GetTask, which the fake does not implement; the
	// point here is that the identifier path never returns someone else's
	// task, because the fence is part of the lookup query.
	f.tasks = []store.TeamTaskData{{
		BaseModel:      store.BaseModel{ID: other},
		Identifier:     "T-002-bbbb",
		AssigneeUserID: "HS0010",
		UserID:         "HS0006",
	}}
	res := tool.Execute(staffCtxAs("HS0009", "nhan-vien"), map[string]any{
		"action": "get", "task": "T-003-cccc",
	})
	if !res.IsError {
		t.Fatalf("a task the caller may not see was returned: %s", res.ForLLM)
	}
	if f.lastQuery.Involving != "HS0009" {
		t.Errorf("the lookup was not fenced: Involving = %q", f.lastQuery.Involving)
	}
}

func TestParseDueRefusesWhatItCannotRead(t *testing.T) {
	// A silently wrong deadline is worse than no deadline.
	for _, in := range []string{"next tuesday", "01/12/2026", "", "tomorrow"} {
		if _, err := parseDue(in); err == nil {
			t.Errorf("parseDue(%q) was accepted; it must be refused rather than guessed", in)
		}
	}
	for _, in := range []string{"2026-12-01", "2026-12-01 17:30", "2026-12-01T17:30"} {
		if _, err := parseDue(in); err != nil {
			t.Errorf("parseDue(%q) failed: %v", in, err)
		}
	}
}

func TestADeadlineKeepsTheLocalDayItWasWrittenFor(t *testing.T) {
	ts, err := parseDue("2026-12-01 09:00")
	if err != nil {
		t.Fatal(err)
	}
	if ts.Location() != time.Local {
		t.Errorf("deadline parsed in %v, want local time — otherwise a 9am deadline moves", ts.Location())
	}
	if y, m, d := ts.Date(); y != 2026 || m != time.December || d != 1 {
		t.Errorf("got %v, want 2026-12-01", ts)
	}
}
