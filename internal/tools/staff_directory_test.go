package tools

import (
	"strings"
	"testing"
)

func directory() []DirectoryPerson {
	return []DirectoryPerson{
		{Code: "HS0001", Name: "Thành Phạm", Level: "chu"},
		{Code: "HS0006", Name: "Trịnh Minh Pháp", Level: "ceo"},
		{Code: "HS0007", Name: "Vỹ", Level: "quan-ly"},
		{Code: "HS0008", Name: "Mai Điệp", Level: "quan-ly"},
		{Code: "HS0009", Name: "Tạ Văn Thảo", Level: "nhan-vien"},
		{Code: "HS0010", Name: "Ngoán", Level: "nhan-vien"},
	}
}

func TestAPersonCodeAlwaysWins(t *testing.T) {
	// The code is the identity the system assigns. Nothing typed in a message
	// may override it.
	for _, in := range []string{"HS0009", "hs0009", " HS0009 "} {
		p, err := ResolvePerson(directory(), in)
		if err != nil {
			t.Fatalf("ResolvePerson(%q): %v", in, err)
		}
		if p.Code != "HS0009" {
			t.Errorf("ResolvePerson(%q) = %s, want HS0009", in, p.Code)
		}
	}
}

func TestANameIsFoundHoweverItIsTyped(t *testing.T) {
	cases := map[string]string{
		"Tạ Văn Thảo":     "HS0009",
		"ta van thao":     "HS0009",
		"TA VAN THAO":     "HS0009",
		"Thảo":            "HS0009",
		"thao":            "HS0009",
		"Mai Điệp":        "HS0008",
		"mai diep":        "HS0008",
		"Điệp":            "HS0008",
		"diep":            "HS0008",
		"Ngoán":           "HS0010",
		"ngoan":           "HS0010",
		"Trịnh Minh Pháp": "HS0006",
		"Pháp":            "HS0006",
	}
	for in, want := range cases {
		p, err := ResolvePerson(directory(), in)
		if err != nil {
			t.Errorf("ResolvePerson(%q): %v", in, err)
			continue
		}
		if p.Code != want {
			t.Errorf("ResolvePerson(%q) = %s, want %s", in, p.Code, want)
		}
	}
}

func TestAnUnknownNameIsRefusedWithTheRealList(t *testing.T) {
	_, err := ResolvePerson(directory(), "Hào")
	if err == nil {
		t.Fatal("an unknown name resolved to somebody")
	}
	// The agent needs the actual directory to ask a sensible question back.
	if !strings.Contains(err.Error(), "HS0009") {
		t.Errorf("the refusal did not list who is known: %v", err)
	}
}

func TestAnAmbiguousNameIsNeverGuessedAt(t *testing.T) {
	people := []DirectoryPerson{
		{Code: "HS0020", Name: "Nguyễn Văn Anh"},
		{Code: "HS0021", Name: "Trần Thị Anh"},
	}
	_, err := ResolvePerson(people, "Anh")
	if err == nil {
		t.Fatal("an ambiguous name was resolved; work would go to the wrong person")
	}
	for _, code := range []string{"HS0020", "HS0021"} {
		if !strings.Contains(err.Error(), code) {
			t.Errorf("the refusal did not name candidate %s: %v", code, err)
		}
	}
}

func TestAPartialNameDoesNotMatchInsideAnotherWord(t *testing.T) {
	people := []DirectoryPerson{
		{Code: "HS0030", Name: "Thanh Hà"},
		{Code: "HS0031", Name: "An Nhiên"},
	}
	// "an" is a whole word of "An Nhiên" but only a fragment of "Thanh".
	p, err := ResolvePerson(people, "An")
	if err != nil {
		t.Fatalf("ResolvePerson(An): %v", err)
	}
	if p.Code != "HS0031" {
		t.Errorf("got %s, want HS0031 — a fragment of another name must not match", p.Code)
	}
}

func TestNamingNobodyIsAnError(t *testing.T) {
	for _, in := range []string{"", "   "} {
		if _, err := ResolvePerson(directory(), in); err == nil {
			t.Errorf("ResolvePerson(%q) resolved to somebody", in)
		}
	}
}

func TestOverseerLevelsAreTheConfiguredOnes(t *testing.T) {
	for _, level := range []string{"chu", "owner", "ceo", "quan-ly", "CHU", " ceo "} {
		if !IsTaskOverseer(level) {
			t.Errorf("IsTaskOverseer(%q) = false, want true", level)
		}
	}
	for _, level := range []string{"nhan-vien", "", "khach", "intern"} {
		if IsTaskOverseer(level) {
			t.Errorf("IsTaskOverseer(%q) = true; only configured levels may see everyone", level)
		}
	}
}

func TestTheFenceIsTheCallersOwnCode(t *testing.T) {
	if got := taskVisibilityFence(DirectoryPerson{Code: "HS0009", Level: "nhan-vien"}); got != "HS0009" {
		t.Errorf("fence = %q, want HS0009", got)
	}
	if got := taskVisibilityFence(DirectoryPerson{Code: "HS0001", Level: "chu"}); got != "" {
		t.Errorf("fence = %q, want empty for an overseer", got)
	}
}
