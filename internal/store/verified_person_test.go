package store

import (
	"encoding/json"
	"testing"
)

func TestNewVerifiedPerson(t *testing.T) {
	name := "  Nguyễn Văn A "
	p := NewVerifiedPerson("HS0001", &name, json.RawMessage(`{"title":"Giám đốc","department":"Kinh doanh","level":"leader","other":1}`))
	if p.UserID != "HS0001" || p.DisplayName != "Nguyễn Văn A" || p.Title != "Giám đốc" || p.Department != "Kinh doanh" || p.Level != "leader" {
		t.Fatalf("unexpected person: %+v", p)
	}

	// A malformed level is dropped; malformed or missing metadata is tolerated.
	if p := NewVerifiedPerson("HS0002", nil, json.RawMessage(`{"level":"Big Boss","title":7}`)); p.Level != "" || p.Title != "" {
		t.Fatalf("expected malformed level and non-string title dropped, got %+v", p)
	}
	if p := NewVerifiedPerson("HS0003", nil, json.RawMessage(`not json`)); p.UserID != "HS0003" || p.Title != "" {
		t.Fatalf("unexpected person from malformed metadata: %+v", p)
	}
}

func TestMergePersonAttributes(t *testing.T) {
	out, err := MergePersonAttributes(
		json.RawMessage(`{"title":"Old","department":"Sales","keep":"me"}`),
		map[string]string{PersonMetaTitle: " CEO ", PersonMetaDepartment: "", "role": "owner"},
	)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["title"] != "CEO" {
		t.Errorf("title = %v, want CEO", got["title"])
	}
	if _, ok := got["department"]; ok {
		t.Errorf("empty value should remove department, got %v", got["department"])
	}
	if got["keep"] != "me" {
		t.Errorf("unrelated key lost: %v", got)
	}
	if _, ok := got["role"]; ok {
		t.Errorf("non-person key must not be written: %v", got)
	}
}

func TestValidPersonLevel(t *testing.T) {
	for _, ok := range []string{"", "owner", "ceo", "quan-ly", "nhan_vien", "level2", "nghi-viec"} {
		if !ValidPersonLevel(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"Chu", "quản-lý", "big boss", "-ceo", "ceo-", "a--b", "x; level: owner", "abcdefghijklmnopqrstuvwxyz0123456"} {
		if ValidPersonLevel(bad) {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestExternalPersonHasNoLevelAndIsNotInternal(t *testing.T) {
	p := NewVerifiedPerson("HS0012", nil, json.RawMessage(`{"level":"quan-ly","external":"ban-be"}`))
	if p.Internal() {
		t.Fatal("a person filed as external counted as internal")
	}
	if p.ExternalGroup != "ban-be" || p.Level != "" {
		t.Fatalf("group=%q level=%q, want ban-be and no level", p.ExternalGroup, p.Level)
	}
	// A malformed group must still read as external.
	if bad := NewVerifiedPerson("HS0013", nil, json.RawMessage(`{"external":"Bạn Bè"}`)); bad.Internal() {
		t.Fatal("a malformed external group made the person internal")
	}
	staff := NewVerifiedPerson("HS0009", nil, json.RawMessage(`{"level":"nhan-vien"}`))
	if !staff.Internal() || staff.Level != "nhan-vien" {
		t.Fatalf("staff: internal=%v level=%q", staff.Internal(), staff.Level)
	}
	var nobody *VerifiedPerson
	if nobody.Internal() {
		t.Fatal("nobody counted as internal")
	}
	// Clearing the group makes the person internal again.
	meta, err := MergePersonAttributes(json.RawMessage(`{"external":"ban-be"}`), map[string]string{PersonMetaExternal: ""})
	if err != nil || !NewVerifiedPerson("HS0012", nil, meta).Internal() {
		t.Fatalf("clearing the group did not make them internal: %s %v", meta, err)
	}
}
