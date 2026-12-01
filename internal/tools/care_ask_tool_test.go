package tools

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/careask"
	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

func careAskTool(roster careask.Roster) (*CareAskTool, *careask.Game) {
	kv := &motKV{m: map[string]string{}}
	g := careask.New(motivation.NewStoreAt(kv, careask.SwitchKey), nil, kv, "HS0001", time.UTC)
	g.Roster = func(context.Context, motivation.Group) (careask.Roster, error) { return roster, nil }
	return NewCareAskTool(CareAskDeps{
		Game: g,
		Groups: func(context.Context, string) ([]GroupRef, error) {
			return []GroupRef{{ID: "g1", Name: "Admin A&K Tower"}}, nil
		},
	}), g
}

var staffRoster = careask.Roster{Members: []careask.Member{{PersonCode: "HS0010", Name: "Phong", CRMUserID: "u1", AccountID: "z1", AccountName: "Phong"}}}

// The game speaks in a group unprompted: only the owner switches it.
func TestOnlyTheOwnerSwitchesCareAsk(t *testing.T) {
	tool, g := careAskTool(staffRoster)
	for name, ctx := range map[string]context.Context{
		"a manager":           ctxAs("HS0008", "quan-ly", "group", "g1"),
		"nobody recognisable": ctxAs("", "", "group", "g1"),
	} {
		for _, action := range []string{"on", "try", "today", "list"} {
			if res := tool.Execute(ctx, map[string]any{"action": action}); !res.IsError {
				t.Errorf("%s could %s", name, action)
			}
		}
	}
	if g.Switch.Enabled(context.Background(), "zl", "g1") {
		t.Fatal("switched on by somebody who is not the owner")
	}
	res := tool.Execute(ctxAs("HS0001", "chu", "group", "g1"), map[string]any{"action": "on"})
	if res.IsError || !g.Switch.Enabled(context.Background(), "zl", "g1") {
		t.Fatalf("the owner could not switch it on: %s", res.ForLLM)
	}
}

// Not in a group with people from outside the company.
func TestCareAskRefusesAGroupWithOutsiders(t *testing.T) {
	r := staffRoster
	r.Outsiders = []string{"Chị Nhung"}
	tool, g := careAskTool(r)
	res := tool.Execute(ctxAs("HS0001", "chu", "group", "g1"), map[string]any{"action": "on"})
	if !res.IsError || !strings.Contains(res.ForLLM, "Chị Nhung") || g.Switch.Enabled(context.Background(), "zl", "g1") {
		t.Fatalf("switched on with an outsider in the group: %s", res.ForLLM)
	}
}

// Help is passed on only for a customer the person was asked about.
func TestCareAskHelpNeedsAQuestion(t *testing.T) {
	tool, _ := careAskTool(staffRoster)
	res := tool.Execute(ctxAs("HS0010", "nhan-vien", "group", "g1"), map[string]any{"action": "help", "customer": "#1087", "text": "cần hỗ trợ"})
	if !res.IsError || !strings.Contains(res.ForLLM, "not passed on") {
		t.Fatalf("help passed on with no question asked: %s", res.ForLLM)
	}
}
