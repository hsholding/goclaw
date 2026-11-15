package tools

import (
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

func at(now time.Time, days int) *time.Time {
	t := now.AddDate(0, 0, days)
	return &t
}

func cust(name, stage string, lastOut, nextAppt *time.Time) antcrm.CRMCustomer {
	c := antcrm.CRMCustomer{FullName: name, LastOutboundAt: lastOut, NextAppointment: nextAppt}
	if stage != "" {
		c.CRMStatus = &antcrm.Stage{Name: stage}
	}
	return c
}

// An appointment has a time attached and the rest do not, so it goes first —
// and the soonest of those goes first of all.
func TestWhatHappensSoonestComesFirst(t *testing.T) {
	now := time.Now()
	items := []antcrm.CRMCustomer{
		cust("Bỏ quên lâu", "Ấm", at(now, -30), nil),
		cust("Hẹn ngày kia", "Nóng", at(now, -1), at(now, 2)),
		cust("Hẹn mai", "Nóng", at(now, -1), at(now, 1)),
		cust("Chưa liên hệ", "Tiếp cận", nil, nil),
	}
	d := buildDigest(items, len(items), now)
	top, _ := d["needs_attention"].([]map[string]any)
	if len(top) < 3 {
		t.Fatalf("only %d items ranked: %v", len(top), top)
	}
	want := []string{"Hẹn mai", "Hẹn ngày kia"}
	for i, w := range want {
		if top[i]["name"] != w {
			t.Errorf("position %d = %v, want %q (full order: %v)", i, top[i]["name"], w, top)
		}
	}
	// Somebody never contacted outranks somebody contacted long ago: there
	// is no relationship there at all yet.
	if top[2]["name"] != "Chưa liên hệ" {
		t.Errorf("position 2 = %v, want the never-contacted one", top[2]["name"])
	}
}

// Somebody spoken to today is not owed anything, so they do not belong on a
// list of things to do.
func TestSomebodyContactedTodayIsNotOnTheList(t *testing.T) {
	now := time.Now()
	items := []antcrm.CRMCustomer{
		cust("Vừa nhắn xong", "Ấm", at(now, 0), nil),
		cust("Bỏ quên", "Ấm", at(now, -8), nil),
	}
	d := buildDigest(items, len(items), now)
	top, _ := d["needs_attention"].([]map[string]any)
	for _, e := range top {
		if e["name"] == "Vừa nhắn xong" {
			t.Errorf("somebody contacted today is being chased: %v", top)
		}
	}
	if len(top) != 1 || top[0]["why"] != "8 ngày chưa liên hệ" {
		t.Errorf("got %v, want one entry saying 8 days", top)
	}
}

// The stage breakdown is what replaces the wall of names.
func TestTheBreakdownCountsEveryStage(t *testing.T) {
	now := time.Now()
	items := []antcrm.CRMCustomer{
		cust("A", "Nóng", nil, nil), cust("B", "Nóng", nil, nil),
		cust("C", "Ấm", nil, nil), cust("D", "", nil, nil),
	}
	d := buildDigest(items, 4, now)
	stages, _ := d["by_stage"].([]map[string]any)
	got := map[string]int{}
	for _, st := range stages {
		got[st["stage"].(string)] = st["count"].(int)
	}
	for stage, want := range map[string]int{"Nóng": 2, "Ấm": 1, "Chưa phân giai đoạn": 1} {
		if got[stage] != want {
			t.Errorf("%s = %d, want %d (all: %v)", stage, got[stage], want, got)
		}
	}
}

// Only one page comes back, so the breakdown cannot claim to cover the rest.
func TestABreakdownOverOnePageSaysSo(t *testing.T) {
	now := time.Now()
	items := []antcrm.CRMCustomer{cust("A", "Nóng", nil, nil)}
	d := buildDigest(items, 40, now)
	if d["note"] == nil {
		t.Error("a partial breakdown does not admit it is partial")
	}
	if d["total"] != 40 {
		t.Errorf("total = %v, want the real 40", d["total"])
	}
}
