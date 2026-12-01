package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// crmFixture is the directory fixture with a CRM behind it: two colleagues
// who share the given name Vỹ, and a salesman the directory does not have.
func crmFixture(t *testing.T, phoneToAccount map[string]string) (*dirFixture, *int) {
	t.Helper()
	phoneLookups.Lock()
	phoneLookups.m = map[string]phoneLookup{}
	phoneLookups.Unlock()

	f := newDirFixture()
	lookups := 0
	tenants := &fakeDirTenants{people: []store.TenantUserData{f.owner, f.vy}}
	f.tool.SetDirectoryAccessDeps(DirectoryAccessDeps{
		Contacts:   f.contacts,
		Tenants:    tenants,
		ListPeople: func(context.Context, uuid.UUID) ([]store.TenantUserData, error) { return tenants.people, nil },
		CRMStaff: func(context.Context, string) ([]DirectoryCRMStaff, error) {
			return []DirectoryCRMStaff{
				{Name: "Vi Văn Vỹ", Phone: "0901 000 007", PersonCode: "HS0007"},
				{Name: "Đặng Văn Vỹ", Phone: "0902.000.008"},
				{Name: "Hoàng Văn Phú", Phone: "0903000009"},
			}, nil
		},
		FindAccountByPhone: func(_ context.Context, _, phone string) (string, string, error) {
			lookups++
			return phoneToAccount[phone], "Zalo " + phone, nil
		},
	})
	return f, &lookups
}

// The mistake this exists for: the nickname "Vỹ" was linked to the director
// when the account was the salesman's.
func TestAnAccountBelongingToANamesakeIsRefused(t *testing.T) {
	f, _ := crmFixture(t, map[string]string{"0902000008": "u-vy"})
	_, res := runRaw(t, f, WithRunTurn(ownerCtx(), "crm-1", "cho Vỹ vào bot"),
		map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy"})
	if !res.IsError || !strings.Contains(res.ForLLM, "Đặng Văn Vỹ") {
		t.Fatalf("the salesman's account was offered as the director's: %q", res.ForLLM)
	}
}

func TestThePhoneOnFileConfirmsTheAccount(t *testing.T) {
	f, lookups := crmFixture(t, map[string]string{"0901000007": "u-vy"})
	out, res := runRaw(t, f, WithRunTurn(ownerCtx(), "crm-2", "cho Vỹ vào bot"),
		map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy"})
	if res.IsError || !strings.HasPrefix(out["phone_check"].(string), "VERIFIED") {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
	if _, warned := out["same_given_name"]; warned {
		t.Errorf("a verified account needs no namesake warning: %v", out)
	}
	if *lookups != 1 {
		t.Errorf("made %d phone lookups, want 1 (a verified account is not checked against namesakes)", *lookups)
	}
	if strings.Contains(res.ForLLM, "0901") {
		t.Error("a phone number leaked into the tool result")
	}
}

// No phone evidence either way: the owner is told there are two of them.
func TestANicknameThatFitsTwoColleaguesIsFlagged(t *testing.T) {
	f, _ := crmFixture(t, nil)
	out, res := runRaw(t, f, WithRunTurn(ownerCtx(), "crm-3", "cho Vỹ vào bot"),
		map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy"})
	if res.IsError {
		t.Fatalf("unexpected refusal: %q", res.ForLLM)
	}
	if note, _ := out["same_given_name"].(string); !strings.Contains(note, "Đặng Văn Vỹ") {
		t.Errorf("the namesake was not mentioned: %v", out)
	}
}

func TestANewPersonTakesTheNameTheCRMHas(t *testing.T) {
	f, _ := crmFixture(t, nil)
	turn := WithRunTurn(ownerCtx(), "crm-4", "thêm Phú")
	_, res := runRaw(t, f, turn, map[string]any{"action": "add_person", "person_name": "Hoàng Phú", "level": "nhan-vien"})
	if !res.IsError || !strings.Contains(res.ForLLM, `"Hoàng Văn Phú"`) {
		t.Fatalf("the nickname was accepted as the name: %q", res.ForLLM)
	}
	out, res := runRaw(t, f, turn, map[string]any{"action": "add_person", "person_name": "hoàng văn phú", "level": "nhan-vien"})
	if res.IsError || out["name"] != "Hoàng Văn Phú" {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
	// Somebody the CRM has never heard of is still addable, and said to be so.
	out, res = runRaw(t, f, turn, map[string]any{"action": "add_person", "person_name": "Lê Thị Mới", "level": "nhan-vien"})
	if res.IsError || !strings.Contains(out["crm"].(string), "NOT in the Ant CRM") {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
	// The CRM already ties the director to a code the directory has.
	_, res = runRaw(t, f, turn, map[string]any{"action": "add_person", "person_name": "Vi Văn Vỹ", "level": "quan-ly"})
	if !res.IsError {
		t.Errorf("a person the CRM ties to an existing code was offered as new: %q", res.ForLLM)
	}
}

func TestAPhoneNumberFindsTheAccount(t *testing.T) {
	f, _ := crmFixture(t, map[string]string{"0909750004": "u-vy"})
	out, res := runRaw(t, f, WithRunTurn(ownerCtx(), "crm-5", "x"),
		map[string]any{"action": "find_account", "phone": "0909.75.0004"})
	if res.IsError || !strings.Contains(res.ForLLM, `"account_id":"u-vy"`) || !strings.Contains(res.ForLLM, `"source":"contact"`) {
		t.Fatalf("got %q %v", res.ForLLM, out)
	}
	out, res = runRaw(t, f, WithRunTurn(ownerCtx(), "crm-5", "x"),
		map[string]any{"action": "find_account", "phone": "0911222333"})
	if res.IsError || out["count"].(float64) != 0 {
		t.Fatalf("an unknown number: %q %v", res.ForLLM, out)
	}
}
