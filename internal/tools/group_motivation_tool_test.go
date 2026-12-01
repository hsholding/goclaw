package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/motivation"
)

type motKV struct{ m map[string]string }

func (k *motKV) Get(_ context.Context, key string) (string, error) {
	if v, ok := k.m[key]; ok {
		return v, nil
	}
	return "", errors.New("not found")
}

func (k *motKV) Set(_ context.Context, key, value string) error {
	k.m[key] = value
	return nil
}

func motivationTool() (*GroupMotivationTool, *motivation.Store) {
	s := motivation.NewStore(&motKV{m: map[string]string{}})
	return NewGroupMotivationTool(GroupMotivationDeps{
		Store: s,
		Groups: func(context.Context, string) ([]GroupRef, error) {
			return []GroupRef{{ID: "g1", Name: "HS Phòng Kinh Doanh"}, {ID: "g2", Name: "HS Marketing"}, {ID: "g3", Name: "HS Kinh Doanh 2"}}, nil
		},
	}), s
}

// Only the owner flips the switch. Anybody else saying "bật" in the group
// changes nothing, whatever the model made of their message.
func TestOnlyTheOwnerSwitchesMotivation(t *testing.T) {
	tool, s := motivationTool()
	for name, ctx := range map[string]context.Context{
		"a manager":           ctxAs("HS0008", "quan-ly", "group", "g1"),
		"the ceo":             ctxAs("HS0006", "ceo", "group", "g1"),
		"nobody recognisable": ctxAs("", "", "group", "g1"),
	} {
		res := tool.Execute(ctx, map[string]any{"action": "on"})
		if !res.IsError || s.Enabled(context.Background(), "zl", "g1") {
			t.Errorf("%s switched it on", name)
		}
		if res = tool.Execute(ctx, map[string]any{"action": "list"}); !res.IsError {
			t.Errorf("%s was shown where it is on", name)
		}
	}
}

// Said in a group, it means that group. It is off until then.
func TestTheOwnerSwitchesTheGroupTheyAreIn(t *testing.T) {
	tool, s := motivationTool()
	ctx := ctxAs("HS0001", "chu", "group", "g1")
	if s.Enabled(ctx, "zl", "g1") {
		t.Fatal("on before anybody switched it on")
	}
	res := tool.Execute(ctx, map[string]any{"action": "on"})
	if res.IsError || !s.Enabled(ctx, "zl", "g1") || s.Enabled(ctx, "zl", "g2") {
		t.Fatalf("switching on in the group: %s", res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "HS Phòng Kinh Doanh") {
		t.Errorf("the reply does not name the group: %s", res.ForLLM)
	}
	res = tool.Execute(ctx, map[string]any{"action": "off"})
	if res.IsError || s.Enabled(ctx, "zl", "g1") {
		t.Errorf("switching off: %s", res.ForLLM)
	}
}

// From a private chat the group has to be named, and a name that fits two
// groups is asked about rather than guessed.
func TestFromAPrivateChatTheGroupIsNamed(t *testing.T) {
	tool, s := motivationTool()
	dm := ownerCtx()
	if res := tool.Execute(dm, map[string]any{"action": "on"}); !res.IsError {
		t.Errorf("a private chat with no group named was accepted")
	}
	res := tool.Execute(dm, map[string]any{"action": "on", "group": "kinh doanh"})
	if !res.IsError || !strings.Contains(res.ForLLM, "Never pick") {
		t.Errorf("an ambiguous name was not refused: %s", res.ForLLM)
	}
	res = tool.Execute(dm, map[string]any{"action": "on", "group": "marketing"})
	if res.IsError || !s.Enabled(dm, "zl", "g2") {
		t.Fatalf("naming the group from a private chat: %s", res.ForLLM)
	}
	res = tool.Execute(dm, map[string]any{"action": "list"})
	if !strings.Contains(res.ForLLM, "HS Marketing") || strings.Contains(res.ForLLM, "Kinh Doanh") {
		t.Errorf("the list is wrong: %s", res.ForLLM)
	}
}

// Seen live: the owner said "tám đặt đồ ăn" for a group named
// "HS - Tám - Đặt Đồ Ăn Chung 🐷" and was told no such group exists.
func TestAGroupIsFoundByTheWordsPeopleSay(t *testing.T) {
	s := motivation.NewStore(&motKV{m: map[string]string{}})
	tool := NewGroupMotivationTool(GroupMotivationDeps{Store: s, Groups: func(context.Context, string) ([]GroupRef, error) {
		return []GroupRef{{ID: "g9", Name: "HS - Tám - Đặt Đồ Ăn Chung 🐷"}, {ID: "g2", Name: "HS Marketing"}}, nil
	}})
	res := tool.Execute(ownerCtx(), map[string]any{"action": "on", "group": "tám đặt đồ ăn"})
	if res.IsError || !s.Enabled(context.Background(), "zl", "g9") {
		t.Errorf("the group was not found by its words: %s", res.ForLLM)
	}
}

// Seen live: asked to "try it on somebody at random", the model picked a
// name out of the directory itself, sent the message with a plain-text
// "@name", and then reported a different person and different words to the
// owner. Trying is now the system's job: it draws the person and the reply
// names exactly who was drawn.
func TestTryingIsDoneByTheSystemAndReportedTruthfully(t *testing.T) {
	s := motivation.NewStore(&motKV{m: map[string]string{}})
	var triedIn string
	tool := NewGroupMotivationTool(GroupMotivationDeps{
		Store: s,
		Groups: func(context.Context, string) ([]GroupRef, error) {
			return []GroupRef{{ID: "g9", Name: "HS Tám"}}, nil
		},
		Try: func(_ context.Context, g motivation.Group) (motivation.Member, error) {
			triedIn = g.ChatID
			return motivation.Member{PersonCode: "HS0010", Name: "Nguyễn Trọng Ngoán", AccountName: "Nguyễn Trọng Ngoán"}, nil
		},
	})
	owner := ownerCtx()

	// Off: nothing is sent.
	res := tool.Execute(owner, map[string]any{"action": "try", "group": "tám"})
	if !res.IsError || triedIn != "" {
		t.Fatalf("tried in a group where it is off: %s", res.ForLLM)
	}
	tool.Execute(owner, map[string]any{"action": "on", "group": "tám"})
	res = tool.Execute(owner, map[string]any{"action": "try", "group": "tám"})
	if res.IsError || triedIn != "g9" {
		t.Fatalf("trying failed: %s", res.ForLLM)
	}
	for _, want := range []string{"Nguyễn Trọng Ngoán", "KHÔNG tự gửi", "KHÔNG trích"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the reply lacks %q: %s", want, res.ForLLM)
		}
	}
	// Not for anybody but the owner.
	triedIn = ""
	res = tool.Execute(ctxAs("HS0008", "quan-ly", "group", "g9"), map[string]any{"action": "try"})
	if !res.IsError || triedIn != "" {
		t.Errorf("somebody other than the owner set it off")
	}
}
