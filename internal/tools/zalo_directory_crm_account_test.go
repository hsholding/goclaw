package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeCRM records what the directory tool asked the CRM to do.
type fakeCRM struct {
	created   []string // phone numbers accounts were made for
	linked    []string // "code→userID"
	link      string   // what Link answers; "" means linked
	createErr error
	linkErr   error
}

func (c *fakeCRM) Placement(_ context.Context, department, group string, defaultGroupOK bool) (CRMPlacement, error) {
	if department == "" {
		department = "Phòng Kinh Doanh"
	}
	if group == "" && defaultGroupOK {
		group = "Sale"
	}
	return MatchCRMPlacement(
		[]CRMDepartmentOption{{ID: "d1", Name: "Phòng Kinh Doanh", Path: "HS / Phòng Kinh Doanh"}, {ID: "d2", Name: "Marketing", Path: "HS / Marketing"}},
		[]CRMGroupOption{{ID: "g1", Name: "Sale", Assignable: true}, {ID: "g2", Name: "Admin"}, {ID: "g3", Name: "Trưởng phòng", Assignable: true}},
		department, group)
}

func (c *fakeCRM) CreateStaff(_ context.Context, _, phone, fullName string, at CRMPlacement) (*CRMNewStaff, error) {
	if c.createErr != nil {
		return nil, c.createErr
	}
	c.created = append(c.created, phone)
	return &CRMNewStaff{UserID: "new-1", Name: fullName, Created: true, Active: true,
		Department: at.DepartmentPath, Group: at.GroupName, LoginSent: true, LoginUnderStrangers: true}, nil
}

func (c *fakeCRM) Link(_ context.Context, _, code, _, userID string) (string, error) {
	if c.linkErr != nil {
		return "", c.linkErr
	}
	c.linked = append(c.linked, code+"→"+userID)
	if c.link == "" {
		return CRMLinkLinked, nil
	}
	return c.link, nil
}

// crmAccountFixture is crmFixture with a CRM that can be written to, and
// staff the CRM has ids for.
func crmAccountFixture(t *testing.T) (*dirFixture, *fakeCRM) {
	t.Helper()
	f, _ := crmFixture(t, nil)
	crm := &fakeCRM{}
	f.tool.deps.CRM = crm
	f.tool.deps.CRMStaff = func(context.Context, string) ([]DirectoryCRMStaff, error) {
		return []DirectoryCRMStaff{
			{ID: "crm-vy", Name: "Vi Văn Vỹ", Phone: "84901000007"},
			{ID: "crm-phu", Name: "Hoàng Văn Phú", Phone: "84903000009"},
		}, nil
	}
	return f, crm
}

func TestAddingStaffWithAPhoneMakesTheirCRMAccountAndTiesTheCode(t *testing.T) {
	f, crm := crmAccountFixture(t)
	args := map[string]any{"action": "add_person", "person_name": "Lê Thị Mới", "level": "nhan-vien", "phone": "0938 576 031"}

	preview, res := runRaw(t, f, WithRunTurn(ownerCtx(), "t1", "thêm nhân viên"), args)
	if res.IsError || !strings.Contains(preview["crm_account"].(string), "WILL CREATE") ||
		!strings.Contains(preview["crm_account"].(string), "HS / Phòng Kinh Doanh") {
		t.Fatalf("the preview does not say what happens in the CRM: %q %v", res.ForLLM, preview)
	}
	if len(crm.created)+len(crm.linked) != 0 {
		t.Fatal("the CRM was written to before the owner answered")
	}

	args["confirmed"] = true
	out, res := runRaw(t, f, WithRunTurn(ownerCtx(), "t2", "ok "+preview["confirm_code"].(string)), args)
	if res.IsError || out["crm_link"] != CRMLinkLinked {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
	code := out["code"].(string)
	if len(crm.created) != 1 || len(crm.linked) != 1 || crm.linked[0] != code+"→new-1" {
		t.Fatalf("created %v linked %v", crm.created, crm.linked)
	}
	if !strings.Contains(out["crm_account"].(string), "Người lạ") {
		t.Fatalf("the owner is not told where the sign-in message went: %v", out["crm_account"])
	}
}

// A confirmation releases the phone number that was shown, not another one.
func TestTheConfirmationCoversThePhoneNumberThatWasShown(t *testing.T) {
	f, crm := crmAccountFixture(t)
	args := map[string]any{"action": "add_person", "person_name": "Lê Thị Mới", "level": "nhan-vien", "phone": "0938576031"}
	preview, _ := runRaw(t, f, WithRunTurn(ownerCtx(), "t1", "thêm"), args)

	args["phone"], args["confirmed"] = "0900000000", true
	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "t2", "ok "+preview["confirm_code"].(string)), args)
	if !res.IsError || len(crm.created) != 0 {
		t.Fatalf("an account was made for a number the owner never saw: %q", res.ForLLM)
	}
}

func TestStaffTheCRMAlreadyHasAreTiedNotMadeAgain(t *testing.T) {
	f, crm := crmAccountFixture(t)
	out, res := run(t, f, ownerCtx(), map[string]any{
		"action": "add_person", "person_name": "Hoàng Văn Phú", "level": "nhan-vien", "confirmed": true})
	if res.IsError || len(crm.created) != 0 || len(crm.linked) != 1 || !strings.HasSuffix(crm.linked[0], "→crm-phu") {
		t.Fatalf("got %q created %v linked %v", res.ForLLM, crm.created, crm.linked)
	}
	if !strings.Contains(out["crm_account"].(string), "is tied to") {
		t.Fatalf("got %v", out["crm_account"])
	}
}

func TestAPhoneNumberBelongingToSomebodyElseInTheCRMIsRefused(t *testing.T) {
	f, crm := crmAccountFixture(t)
	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "t1", "thêm"), map[string]any{
		"action": "add_person", "person_name": "Lê Thị Mới", "level": "nhan-vien", "phone": "0903000009"})
	if !res.IsError || !strings.Contains(res.ForLLM, "Hoàng Văn Phú") || len(crm.created) != 0 {
		t.Fatalf("got %q", res.ForLLM)
	}
}

func TestOnlyTheOrdinaryRankGetsTheDefaultGroupAndAdminGroupsAreRefused(t *testing.T) {
	f, _ := crmAccountFixture(t)
	turn := WithRunTurn(ownerCtx(), "t1", "thêm")
	_, res := runRaw(t, f, turn, map[string]any{
		"action": "add_person", "person_name": "Lê Thị Mới", "level": "quan-ly", "phone": "0938576031"})
	if !res.IsError || !strings.Contains(res.ForLLM, "crm_group") {
		t.Fatalf("a manager was given the salesperson's default group: %q", res.ForLLM)
	}
	_, res = runRaw(t, f, turn, map[string]any{
		"action": "add_person", "person_name": "Lê Thị Mới", "level": "quan-ly", "phone": "0938576031", "crm_group": "admin"})
	if !res.IsError || !strings.Contains(res.ForLLM, "administrative") {
		t.Fatalf("an administrative group was accepted: %q", res.ForLLM)
	}
}

func TestExternalPeopleNeverReachTheCRM(t *testing.T) {
	f, crm := crmAccountFixture(t)
	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "t1", "thêm"), map[string]any{
		"action": "add_person", "person_name": "Trần Thị Bạn", "external_group": "ban-be", "phone": "0938576031"})
	if !res.IsError {
		t.Fatalf("got %q", res.ForLLM)
	}
	out, res := run(t, f, ownerCtx(), map[string]any{
		"action": "add_person", "person_name": "Trần Thị Bạn", "external_group": "ban-be", "confirmed": true})
	if res.IsError || out["crm_account"] != nil || len(crm.created)+len(crm.linked) != 0 {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
}

// The directory entry is never undone, and nothing is retried silently.
func TestACRMFailureLeavesThePersonAndSaysHowToFinish(t *testing.T) {
	f, crm := crmAccountFixture(t)
	crm.createErr = errors.New("the CRM refused: that phone number has no Zalo account")
	out, res := run(t, f, ownerCtx(), map[string]any{
		"action": "add_person", "person_name": "Lê Thị Mới", "level": "nhan-vien", "phone": "0938576031", "confirmed": true})
	if res.IsError || out["created"] != true {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
	warn, _ := out["crm_warning"].(string)
	if !strings.Contains(warn, "no Zalo account") || !strings.Contains(warn, "link_crm") {
		t.Fatalf("got %q", warn)
	}
}

func TestALinkWaitingForApprovalIsSaidPlainly(t *testing.T) {
	f, crm := crmAccountFixture(t)
	crm.link = CRMLinkPending
	out, res := run(t, f, ownerCtx(), map[string]any{
		"action": "add_person", "person_name": "Hoàng Văn Phú", "level": "nhan-vien", "confirmed": true})
	if res.IsError || out["crm_link"] != CRMLinkPending || !strings.Contains(out["crm_account"].(string), "Duyệt") {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
}

func TestLinkCRMTiesSomebodyAlreadyInTheDirectory(t *testing.T) {
	f, crm := crmAccountFixture(t)
	// HS0007 is "Vỹ" in the directory; only the phone says which Vỹ.
	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "t1", "nối"), map[string]any{"action": "link_crm", "person": "HS0007"})
	if !res.IsError || !strings.Contains(res.ForLLM, "Vi Văn Vỹ") {
		t.Fatalf("a one-word name was matched without a phone number: %q", res.ForLLM)
	}
	out, res := run(t, f, ownerCtx(), map[string]any{"action": "link_crm", "person": "HS0007", "phone": "0901000007", "confirmed": true})
	if res.IsError || len(crm.linked) != 1 || crm.linked[0] != "HS0007→crm-vy" || len(crm.created) != 0 {
		t.Fatalf("got %q linked %v created %v", res.ForLLM, crm.linked, crm.created)
	}
	if out["name_differs"] == nil {
		t.Fatal("the owner is not told the two names differ")
	}
}

func TestLinkCRMRefusesTheOwnerAndNeedsConfirmation(t *testing.T) {
	f, crm := crmAccountFixture(t)
	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "t1", "nối"), map[string]any{"action": "link_crm", "person": "HS0001", "confirmed": true})
	if !res.IsError {
		t.Fatalf("the owner's code was tied from chat: %q", res.ForLLM)
	}
	_, res = runRaw(t, f, WithRunTurn(ownerCtx(), "t2", "nối"), map[string]any{
		"action": "link_crm", "person": "HS0007", "phone": "0901000007", "confirmed": true})
	if !res.IsError || len(crm.linked) != 0 {
		t.Fatalf("a link went through without a preview: %q", res.ForLLM)
	}
	manager := ctxAs("HS0007", "quan-ly", "direct", "u-vy")
	_, res = runRaw(t, f, WithRunTurn(manager, "t3", "nối"), map[string]any{"action": "link_crm", "person": "HS0007"})
	if !res.IsError || !strings.Contains(res.ForLLM, "access denied") {
		t.Fatalf("somebody other than the owner used link_crm: %q", res.ForLLM)
	}
}

func TestMatchCRMPlacementGuessesNothing(t *testing.T) {
	depts := []CRMDepartmentOption{{ID: "a", Name: "Kinh Doanh", Path: "HS / Kinh Doanh"}, {ID: "b", Name: "Kinh Doanh", Path: "HS / Chi nhánh / Kinh Doanh"}}
	groups := []CRMGroupOption{{ID: "g", Name: "Sale", Assignable: true}}
	if _, err := MatchCRMPlacement(depts, groups, "kinh doanh", "Sale"); err == nil {
		t.Fatal("one of two departments with the same name was picked")
	}
	p, err := MatchCRMPlacement(depts, groups, "hs / chi nhanh / kinh doanh", "sale")
	if err != nil || p.DepartmentID != "b" || p.GroupID != "g" {
		t.Fatalf("got %+v %v", p, err)
	}
	if _, err := MatchCRMPlacement(depts, groups, "", "Sale"); err == nil {
		t.Fatal("a department was chosen without being named")
	}
}
