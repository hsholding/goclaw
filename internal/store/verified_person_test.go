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
