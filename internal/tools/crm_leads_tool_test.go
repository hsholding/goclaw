package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/leads"
)

type leadsKVMem struct{ m map[string]string }

func (k *leadsKVMem) Get(_ context.Context, key string) (string, error) { return k.m[key], nil }
func (k *leadsKVMem) Set(_ context.Context, key, value string) error {
	k.m[key] = value
	return nil
}

// leadsCRM creates every number as a new customer owned by whoever acts.
type leadsCRM struct {
	n       int
	byID    map[string]*antcrm.CRMCustomer
	assigns []string
}

func (f *leadsCRM) UpdateProfile(context.Context, string, string, antcrm.Profile) (*antcrm.WriteResult, error) {
	return &antcrm.WriteResult{}, nil
}

func (f *leadsCRM) EnterByPhoneWithProfile(_ context.Context, acting, phone, name, _ string, _ *antcrm.Profile) (*antcrm.WriteResult, error) {
	f.n++
	c := &antcrm.CRMCustomer{ID: fmt.Sprintf("c%d", f.n), FullName: name, Phone: phone, InCRM: true,
		Assignee: &antcrm.Person{UserID: "u-" + acting, PersonCode: acting}}
	if f.byID == nil {
		f.byID = map[string]*antcrm.CRMCustomer{}
	}
	f.byID[c.ID] = c
	return &antcrm.WriteResult{Changed: true, Result: "created", Customer: c}, nil
}

func (f *leadsCRM) Assign(_ context.Context, acting, id, to, _, _ string) (*antcrm.WriteResult, error) {
	f.assigns = append(f.assigns, acting+":"+id+"->"+to)
	f.byID[id].Assignee = &antcrm.Person{UserID: to}
	return &antcrm.WriteResult{Changed: true, Customer: f.byID[id]}, nil
}

func (f *leadsCRM) AddNote(context.Context, string, string, string, string) error { return nil }

func (f *leadsCRM) GetCustomer(_ context.Context, _, id string) (*antcrm.CRMCustomer, error) {
	return f.byID[id], nil
}

func (f *leadsCRM) Timeline(context.Context, string, string, int) ([]antcrm.TimelineEntry, error) {
	return nil, nil
}

func leadsFixture() (*CRMLeadsTool, *leadsCRM, *[]string) {
	crm := &leadsCRM{}
	st := leads.NewStore(&leadsKVMem{m: map[string]string{}})
	r := leads.Roster{People: []leads.Person{
		{UserID: "u-HS0006", Name: "Trịnh Minh Pháp", Code: "HS0006", Nick: "Minh Pháp"},
		{UserID: "u-long", Name: "Lương Văn Long", Code: "HS0016", Nick: "Văn Long"},
		{UserID: "u-phu", Name: "Hoàng Văn Phú", Code: "HS0015", Nick: "Hoàng Phú"},
	}}
	w := leads.NewWatcher(st, crm, func(context.Context, leads.Group) (leads.Roster, error) { return r, nil }, antcrm.Zone)
	var posts []string
	w.PostGroup = func(_ context.Context, _, _, text string) error {
		posts = append(posts, text)
		return nil
	}
	tool := NewCRMLeadsTool(CRMLeadsDeps{Watcher: w, Leaders: []string{"HS0006", "HS0008"}})
	return tool, crm, &posts
}

func TestOnlyLeadersShareOutNumbers(t *testing.T) {
	tool, crm, posts := leadsFixture()
	args := map[string]any{"action": "distribute", "leads": []any{map[string]any{"name": "A", "phone": "0900000001"}}}
	for name, ctx := range map[string]context.Context{
		"a salesperson":       ctxAs("HS0016", "nhan-vien", "group", "g1"),
		"a manager not named": ctxAs("HS0007", "quan-ly", "group", "g1"),
		"nobody recognisable": ctxAs("", "", "group", "g1"),
	} {
		if res := tool.Execute(ctx, args); !res.IsError {
			t.Errorf("%s shared out numbers", name)
		}
	}
	if len(crm.assigns) != 0 || len(*posts) != 0 {
		t.Fatal("nothing may reach the CRM or the group for a refused caller")
	}
	if res := tool.Execute(ctxAs("HS0006", "ceo", "direct", "u1"), args); !res.IsError || !strings.Contains(res.ForLLM, "no group has a rotation") {
		t.Fatalf("privately, with no rotation anywhere, it must say so: %+v", res)
	}
}

func TestALeaderSetsUpTheRotationAndSharesOut(t *testing.T) {
	tool, crm, posts := leadsFixture()
	ctx := ctxAs("HS0006", "ceo", "group", "g1")
	args := map[string]any{"action": "distribute", "leads": []any{map[string]any{"name": "A", "phone": "0900000001"}}}
	if res := tool.Execute(ctx, args); !res.IsError || !strings.Contains(res.ForLLM, "no rotation") {
		t.Fatalf("before set-up it must say there is no rotation: %+v", res)
	}
	if res := tool.Execute(ctx, map[string]any{"action": "set_members", "names": []any{"Văn Long", "anh Phú"}}); res.IsError {
		t.Fatalf("set_members: %s", res.ForLLM)
	}
	res := tool.Execute(ctx, map[string]any{"action": "distribute", "leads": []any{
		map[string]any{"name": "A", "phone": "0900000001"},
		map[string]any{"name": "B", "phone": "0900000002"},
		map[string]any{"name": "C", "phone": "0900000003", "sale": "@Văn Long"},
	}})
	if res.IsError {
		t.Fatalf("distribute: %s", res.ForLLM)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.ForLLM), &out); err != nil {
		t.Fatal(err)
	}
	if out["handed_out"].(float64) != 3 || !strings.Contains(out["reply"].(string), "NO_REPLY") {
		t.Fatalf("unexpected result: %v", out)
	}
	want := []string{"HS0006:c1->u-long", "HS0006:c2->u-phu", "HS0006:c3->u-long"}
	if strings.Join(crm.assigns, " ") != strings.Join(want, " ") {
		t.Fatalf("hand-overs %v, want %v", crm.assigns, want)
	}
	if len(*posts) != 1 || !strings.Contains((*posts)[0], "@Hoàng Phú") {
		t.Fatalf("one hand-out message expected: %v", *posts)
	}
	// "Hôm nay Long nghỉ": the next number skips him.
	if res := tool.Execute(ctx, map[string]any{"action": "pause", "name": "Long"}); res.IsError {
		t.Fatalf("pause: %s", res.ForLLM)
	}
	tool.Execute(ctx, map[string]any{"action": "distribute", "leads": []any{map[string]any{"name": "D", "phone": "0900000004"}}})
	if last := crm.assigns[len(crm.assigns)-1]; last != "HS0006:c4->u-phu" {
		t.Fatalf("a paused member got a number: %s", last)
	}
}

func TestALeaderCanReadTheGroupBack(t *testing.T) {
	tool, _, _ := leadsFixture()
	tool.deps.Recent = func(context.Context, string, string, int) ([]channels.RecentMessage, error) {
		return []channels.RecentMessage{{Sender: "Trịnh Minh Pháp", Text: "[Danh thiếp Zalo: Vietpham · SĐT 0912345678]"}}, nil
	}
	if res := tool.Execute(ctxAs("HS0016", "nhan-vien", "group", "g1"), map[string]any{"action": "recent"}); !res.IsError {
		t.Fatal("a salesperson must not read the group back through this tool")
	}
	res := tool.Execute(ctxAs("HS0006", "ceo", "group", "g1"), map[string]any{"action": "recent"})
	if res.IsError || !strings.Contains(res.ForLLM, "SĐT 0912345678") {
		t.Fatalf("leader read: %+v", res)
	}
}

// Leaders forward numbers privately. They go to the group's rotation and the
// hand-out is posted in the group, not in the private chat.
func TestALeaderCanShareOutFromAPrivateChat(t *testing.T) {
	tool, crm, posts := leadsFixture()
	group := ctxAs("HS0006", "ceo", "group", "g1")
	tool.Execute(group, map[string]any{"action": "set_members", "names": []any{"Văn Long", "anh Phú"}})
	dm := ctxAs("HS0006", "ceo", "direct", "u-phap")
	if res := tool.Execute(dm, map[string]any{"action": "on_duty", "names": []any{"Phú"}}); res.IsError {
		t.Fatalf("on_duty: %s", res.ForLLM)
	}
	res := tool.Execute(dm, map[string]any{"action": "distribute", "leads": []any{
		map[string]any{"name": "A", "phone": "0900000001"},
		map[string]any{"name": "B", "phone": "0900000002"},
	}})
	if res.IsError || strings.Contains(res.ForLLM, "NO_REPLY") {
		t.Fatalf("a private order must be answered privately: %+v", res)
	}
	if want := "HS0006:c1->u-phu HS0006:c2->u-phu"; strings.Join(crm.assigns, " ") != want {
		t.Fatalf("only the one on duty should get numbers: %v", crm.assigns)
	}
	if len(*posts) == 0 || !strings.Contains((*posts)[len(*posts)-1], "@Hoàng Phú") {
		t.Fatalf("the hand-out must be posted in the group: %v", *posts)
	}
}

// On 27/11/2026 the refusal below was followed by a hand-out through
// crm_customers, which nothing then followed up. Every refusal says not to.
func TestARefusedHandOutForbidsGivingTheNumberByHand(t *testing.T) {
	tool, crm, _ := leadsFixture()
	for _, g := range []string{"g1", "g2"} {
		tool.Execute(ctxAs("HS0006", "ceo", "group", g), map[string]any{"action": "set_members", "names": []any{"Văn Long"}})
	}
	res := tool.Execute(ctxAs("HS0006", "ceo", "direct", "u-phap"), map[string]any{"action": "distribute", "leads": []any{
		map[string]any{"name": "A", "phone": "0900000001"},
	}})
	if !res.IsError || !strings.Contains(res.ForLLM, "several groups") {
		t.Fatalf("want the which-group refusal, got %+v", res)
	}
	if !strings.Contains(res.ForLLM, "not with crm_customers") {
		t.Errorf("the refusal does not forbid a hand-out by hand: %s", res.ForLLM)
	}
	if len(crm.assigns) != 0 {
		t.Errorf("numbers were handed out: %v", crm.assigns)
	}
}
