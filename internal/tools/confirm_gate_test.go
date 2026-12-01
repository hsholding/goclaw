package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// The whole point of the gate: a model that was talked into it can set
// confirmed=true, but it cannot be the owner's next message.
func TestConfirmingInTheSameTurnAsThePreviewIsRefused(t *testing.T) {
	f := newDirFixture()
	turn := WithRunTurn(ownerCtx(), "turn-1", "cho Vỹ vào bot đi")
	args := map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy"}

	out, _ := runRaw(t, f, turn, args)
	code, _ := out["confirm_code"].(string)
	if code == "" {
		t.Fatalf("the preview handed out no code: %v", out)
	}

	args["confirmed"] = true
	_, res := runRaw(t, f, turn, args)
	if !res.IsError || !strings.Contains(res.ForLLM, "NEXT message") {
		t.Errorf("same-turn confirmation was not refused: %q", res.ForLLM)
	}
	if f.contacts.merged != 0 {
		t.Errorf("an account was linked without the owner answering")
	}
}

// "ok" from the owner is not enough for a change that hands out access, and
// neither is a code that only appears somewhere the owner did not type it.
func TestTheOwnersReplyMustCarryTheCode(t *testing.T) {
	f := newDirFixture()
	args := map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy"}
	out, _ := runRaw(t, f, WithRunTurn(ownerCtx(), "turn-1", "cho Vỹ vào bot"), args)
	code, _ := out["confirm_code"].(string)

	args["confirmed"] = true
	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "turn-2", "ok em"), args)
	if !res.IsError || f.contacts.merged != 0 {
		t.Fatalf("a reply without the code was accepted: %q", res.ForLLM)
	}
	// The code buried inside a longer number is not the code.
	_, res = runRaw(t, f, WithRunTurn(ownerCtx(), "turn-3", "gọi 09"+code+"88 nhé"), args)
	if !res.IsError || f.contacts.merged != 0 {
		t.Fatalf("a code inside a phone number was accepted: %q", res.ForLLM)
	}
	_, res = runRaw(t, f, WithRunTurn(ownerCtx(), "turn-4", code), args)
	if res.IsError || f.contacts.merged != 1 {
		t.Errorf("the owner typed the code and it was refused: %q", res.ForLLM)
	}
}

// Approving one change must never release a different one.
func TestACodeOnlyReleasesTheChangeItWasGivenFor(t *testing.T) {
	f := newDirFixture()
	out, _ := runRaw(t, f, WithRunTurn(ownerCtx(), "turn-1", "x"),
		map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy"})
	code, _ := out["confirm_code"].(string)

	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "turn-2", code),
		map[string]any{"action": "revoke", "account_id": "u-phap", "confirmed": true})
	if !res.IsError || f.contacts.unmerged != 0 {
		t.Errorf("a code for one change released another: %q", res.ForLLM)
	}
}

// A group holds other people's text. The widest rank is not created there.
func TestTheWidestRankIsNotHandedOutInAGroup(t *testing.T) {
	f := newDirFixture()
	_, res := runRaw(t, f, WithRunTurn(ctxAs("HS0001", "chu", "group", "g1"), "turn-1", "x"),
		map[string]any{"action": "add_person", "person_name": "Lê Văn Mới", "level": "ceo", "account_id": "u-silent"})
	if !res.IsError || !strings.Contains(res.ForLLM, "private chat") {
		t.Errorf("a ceo was offered in a group: %q", res.ForLLM)
	}
}

// --- CRM hand-overs ---

type handoverServer struct {
	*httptest.Server
	patches atomic.Int32
	notes   atomic.Int32
}

func newHandoverServer(t *testing.T) *handoverServer {
	t.Helper()
	s := &handoverServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/users":
			_, _ = w.Write([]byte(`{"items":[{"id":"u2","fullName":"Tạ Văn Thảo","isActive":true}]}`))
		case r.Method == http.MethodPatch:
			s.patches.Add(1)
			_, _ = w.Write([]byte(`{"changed":true}`))
		case strings.HasSuffix(r.URL.Path, "/ghi-chu"):
			s.notes.Add(1)
			_, _ = w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/lich-hen"):
			_, _ = w.Write([]byte(`{"items":[]}`))
		case r.URL.Path == "/crm/customers":
			_, _ = w.Write([]byte(`{"items":[{"id":"c1","fullName":"Anh Phong","phone":"0901111234","inCrm":true}],"pagination":{"total":1}}`))
		default:
			_, _ = w.Write([]byte(`{"id":"c1","fullName":"Anh Phong","phone":"0901111234","inCrm":true,
				"assignee":{"fullName":"Nguyễn Mỹ Huy","personCode":"HS0011"}}`))
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *handoverServer) tool() *CRMTool {
	return NewCRMTool(CRMDeps{Client: antcrm.NewClient(s.URL, "test-key")})
}

func crmTurn(code, chat, turn string) context.Context {
	return WithRunTurn(WithToolChatID(crmCtx(code), chat), turn, "…")
}

// Handing a customer over messages a colleague, and that cannot be taken
// back. The first call must change nothing.
func TestAHandoverIsDescribedBeforeItIsDone(t *testing.T) {
	s := newHandoverServer(t)
	args := map[string]any{"action": "assign", "customer": "c1", "colleague": "Thảo"}

	res := s.tool().Execute(crmTurn("HS0001", "dm-a", "turn-1"), args)
	if res.IsError || !strings.Contains(res.ForLLM, "needs_confirmation") {
		t.Fatalf("no preview: %q", res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "Anh Phong") || !strings.Contains(res.ForLLM, "Nguyễn Mỹ Huy") {
		t.Errorf("the preview does not name the customer and who has them: %s", res.ForLLM)
	}
	if s.patches.Load() != 0 {
		t.Fatalf("the customer was handed over by the preview")
	}

	args["confirmed"] = true
	res = s.tool().Execute(crmTurn("HS0001", "dm-a", "turn-1"), args)
	if !res.IsError || s.patches.Load() != 0 {
		t.Fatalf("a same-turn confirmation handed the customer over: %q", res.ForLLM)
	}

	res = s.tool().Execute(crmTurn("HS0001", "dm-a", "turn-2"), args)
	if res.IsError || s.patches.Load() != 1 {
		t.Errorf("the next turn's confirmation did not go through: %q", res.ForLLM)
	}
}

// Everybody in a group reads the reply, including colleagues the CRM would
// not show this customer to.
func TestPhoneNumbersAreMaskedInAGroup(t *testing.T) {
	s := newHandoverServer(t)
	group := WithToolPeerKind(crmCtx("HS0011"), "group")
	for _, action := range []map[string]any{
		{"action": "list"},
		{"action": "get", "customer": "c1"},
	} {
		res := s.tool().Execute(group, action)
		if strings.Contains(res.ForLLM, "0901111234") {
			t.Errorf("%v: the full number reached a group: %s", action["action"], res.ForLLM)
		}
		if !strings.Contains(res.ForLLM, "234") || !strings.Contains(res.ForLLM, "privacy") {
			t.Errorf("%v: expected a masked number and a privacy note: %s", action["action"], res.ForLLM)
		}
	}
	// In a private chat the number is whole.
	res := s.tool().Execute(crmCtx("HS0011"), map[string]any{"action": "get", "customer": "c1"})
	if !strings.Contains(res.ForLLM, "0901111234") {
		t.Errorf("the number was masked in a private chat: %s", res.ForLLM)
	}
}

// The model calling twice must not put the same words on the record twice.
func TestTheSameNoteIsNotFiledTwice(t *testing.T) {
	s := newHandoverServer(t)
	args := map[string]any{"action": "note", "customer": "c-note-once", "text": "khách hẹn tuần sau"}
	for range 2 {
		if res := s.tool().Execute(crmCtx("HS0011"), args); res.IsError {
			t.Fatalf("note failed: %s", res.ForLLM)
		}
	}
	if got := s.notes.Load(); got != 1 {
		t.Errorf("the CRM received the note %d times, want 1", got)
	}
}

// An appointment in the past is never reminded, and the reply looks fine.
func TestAnAppointmentInThePastIsRefused(t *testing.T) {
	s := newHandoverServer(t)
	res := s.tool().Execute(crmCtx("HS0011"), map[string]any{
		"action": "schedule", "customer": "c1", "at": "2020-01-01 09:00"})
	if !res.IsError || !strings.Contains(res.ForLLM, "already passed") {
		t.Errorf("a past appointment was booked: %s", res.ForLLM)
	}
}

// "15:00" means three in the afternoon in Vietnam whatever the machine thinks.
func TestTimesAreReadInTheCompanyZone(t *testing.T) {
	at, err := parseAppointmentTime("2030-06-01 15:00")
	if err != nil {
		t.Fatal(err)
	}
	if got := at.UTC().Format(time.RFC3339); got != "2030-06-01T08:00:00Z" {
		t.Errorf("15:00 was read as %s UTC, want 08:00", got)
	}
}

// The owner names several new people in one message. Each preview must show
// its own directory code, repeating a preview must not change the code the
// owner is already looking at, and each person must end up with the code
// that was shown for them.
func TestSeveralPeoplePreviewedTogetherKeepTheirOwnCodes(t *testing.T) {
	f := newDirFixture()
	tenants := &fakeDirTenants{people: []store.TenantUserData{f.owner, f.vy}}
	f.tool.SetDirectoryAccessDeps(DirectoryAccessDeps{
		Contacts:   f.contacts,
		Tenants:    tenants,
		ListPeople: func(context.Context, uuid.UUID) ([]store.TenantUserData, error) { return tenants.people, nil },
	})
	phu := map[string]any{"action": "add_person", "person_name": "Hoàng Văn Phú", "level": "nhan-vien"}
	phong := map[string]any{"action": "add_person", "person_name": "Nguyễn Cửu Tấn Phong", "level": "nhan-vien"}

	turn1 := WithRunTurn(ownerCtx(), "batch-1", "thêm Phú và Phong")
	outPhu, _ := runRaw(t, f, turn1, phu)
	outPhong, _ := runRaw(t, f, turn1, phong)
	codePhu, codePhong := outPhu["code"].(string), outPhong["code"].(string)
	if codePhu == "" || codePhu == codePhong {
		t.Fatalf("two people were shown the same directory code: %q and %q", codePhu, codePhong)
	}
	again, _ := runRaw(t, f, turn1, phu)
	if again["confirm_code"] != outPhu["confirm_code"] || again["code"] != codePhu {
		t.Errorf("repeating the preview changed what the owner was shown: %v then %v", outPhu, again)
	}

	reply := outPhu["confirm_code"].(string) + " " + outPhong["confirm_code"].(string)
	turn2 := WithRunTurn(ownerCtx(), "batch-2", reply)
	// Confirmed in the opposite order, once echoing the code and once not.
	phong["confirmed"], phong["code"] = true, codePhong
	phu["confirmed"] = true
	donePhong, res := runRaw(t, f, turn2, phong)
	if res.IsError || donePhong["code"] != codePhong {
		t.Fatalf("Phong: %q %v", res.ForLLM, donePhong)
	}
	donePhu, res := runRaw(t, f, turn2, phu)
	if res.IsError || donePhu["code"] != codePhu {
		t.Fatalf("Phú: %q %v", res.ForLLM, donePhu)
	}
}

// fakeDirTenants is the directory as far as adding a person needs it.
type fakeDirTenants struct {
	store.TenantStore
	people []store.TenantUserData
}

func (f *fakeDirTenants) CreateTenantUserReturning(_ context.Context, _ uuid.UUID, userID, displayName, _ string) (*store.TenantUserData, error) {
	p := store.TenantUserData{ID: uuid.New(), UserID: userID, DisplayName: &displayName}
	f.people = append(f.people, p)
	return &p, nil
}

func (f *fakeDirTenants) SetTenantUserProfile(_ context.Context, _, id uuid.UUID, _ *string, metadata json.RawMessage) (*store.TenantUserData, error) {
	for i := range f.people {
		if f.people[i].ID == id {
			f.people[i].Metadata = metadata
			return &f.people[i], nil
		}
	}
	return nil, sql.ErrNoRows
}
