package tools

import (
	"strings"
	"testing"
)

func dirPeople() []DirectoryPerson {
	return []DirectoryPerson{
		{Code: "HS0001", Name: "Thành Phạm", Level: "chu"},
		{Code: "HS0006", Name: "Trịnh Minh Pháp", Level: "ceo"},
		{Code: "HS0007", Name: "Vi Văn Vỹ", Level: "quan-ly"},
		{Code: "HS0010", Name: "Nguyễn Trọng Ngoán", Level: "nhan-vien"},
	}
}

// The code is what the CRM mapping, the task list and every log line key on.
// Reusing one, or inventing an odd shape, breaks all three at once.
func TestTheNextCodeContinuesTheExistingRun(t *testing.T) {
	if got := nextFreeCode(dirPeople(), nil); got != "HS0011" {
		t.Errorf("nextFreeCode = %q, want HS0011", got)
	}
	// Gaps in the middle are left alone: codes map to real paperwork, so
	// filling a hole would hand somebody a predecessor's number.
	gappy := []DirectoryPerson{{Code: "HS0001"}, {Code: "HS0009"}}
	if got := nextFreeCode(gappy, nil); got != "HS0010" {
		t.Errorf("nextFreeCode with gaps = %q, want HS0010", got)
	}
	// Width is taken from what is already in use.
	wide := []DirectoryPerson{{Code: "EMP000042"}}
	if got := nextFreeCode(wide, nil); got != "EMP000043" {
		t.Errorf("nextFreeCode = %q, want EMP000043", got)
	}
	// An empty directory still produces something usable.
	if got := nextFreeCode(nil, nil); got != "HS0001" {
		t.Errorf("nextFreeCode(empty) = %q, want HS0001", got)
	}
}

// Two people here are both called Vỹ. Adding a second row for somebody
// already listed splits their history in two, and nobody notices until the
// numbers disagree — so a close name stops everything.
func TestANameCloseToSomebodyListedIsCaught(t *testing.T) {
	people := dirPeople()
	cases := []string{
		"Vi Văn Vỹ",              // exactly the same
		"vi van vy",              // same, no diacritics
		"Vỹ",                     // a subset of a listed name
		"Trịnh Minh Pháp",        // exactly the same
		"Nguyễn Trọng Ngoán Văn", // a superset
	}
	for _, name := range cases {
		if got := similarPeople(people, name); len(got) == 0 {
			t.Errorf("%q was not flagged as close to anybody listed", name)
		}
	}
}

// Stopping on every name would make the action useless, so somebody
// genuinely new must get through.
func TestAGenuinelyNewNamePasses(t *testing.T) {
	people := dirPeople()
	for _, name := range []string{"Nguyễn Mỹ Huy", "Lương Văn Long", "Đặng Văn Vỹ"} {
		if got := similarPeople(people, name); len(got) != 0 {
			t.Errorf("%q was wrongly flagged against %v", name, got)
		}
	}
}

// "Đặng Văn Vỹ" must not collide with "Vi Văn Vỹ": they share two words but
// neither contains the other, and they are two different people.
func TestTwoColleaguesSharingWordsAreNotConfused(t *testing.T) {
	people := []DirectoryPerson{{Code: "HS0007", Name: "Vi Văn Vỹ"}}
	if got := similarPeople(people, "Đặng Văn Vỹ"); len(got) != 0 {
		t.Errorf("Đặng Văn Vỹ was treated as Vi Văn Vỹ: %v", got)
	}
}

func TestCodeShapeIsChecked(t *testing.T) {
	for _, ok := range []string{"HS0011", "A1", "EMP000042"} {
		if !codePattern.MatchString(ok) {
			t.Errorf("%q should be a valid code", ok)
		}
	}
	for _, bad := range []string{"", "hs0011", "HS 0011", "HS-0011", "0011", "HS", "HS0011X"} {
		if codePattern.MatchString(bad) {
			t.Errorf("%q should be refused as a code", bad)
		}
	}
}

// The refusal has to name who it clashed with, or the owner cannot decide
// whether it is the same person.
func TestTheClashNamesWhoItClashedWith(t *testing.T) {
	got := personList(similarPeople(dirPeople(), "Vỹ"))
	if !strings.Contains(got, "HS0007") || !strings.Contains(got, "Vi Văn Vỹ") {
		t.Errorf("the clash does not identify the person: %q", got)
	}
}
