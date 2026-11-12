package personal

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/config"
)

// reactionIcons runs a full "thinking → status" cycle on one message and
// returns the reaction icons sent to Zalo, in order ("" = remove).
func reactionIcons(t *testing.T, cfg config.ZaloPersonalConfig, final string) []string {
	t.Helper()
	f, sess := newFakeSendServer(t, func(int, string) int { return 0 })
	ch := newTestChannel(t, cfg)
	ch.sess = sess
	msg := cachedText("100", "u1", "me")
	msg.CliMsgID = "200"
	ch.msgCache.put("u1", protocol.ThreadTypeUser, msg)

	ctx := context.Background()
	if err := ch.OnReactionEvent(ctx, "u1", "100", "thinking"); err != nil {
		t.Fatal(err)
	}
	if err := ch.OnReactionEvent(ctx, "u1", "100", "tool"); err != nil { // still working: no second reaction
		t.Fatal(err)
	}
	if err := ch.OnReactionEvent(ctx, "u1", "100", final); err != nil {
		t.Fatal(err)
	}

	var icons []string
	for i, p := range f.params {
		if !strings.HasSuffix(f.paths[i], "/reaction") {
			t.Fatalf("unexpected request %s", f.paths[i])
		}
		list, _ := p["react_list"].([]any)
		if len(list) != 1 {
			t.Fatalf("react_list = %v", p["react_list"])
		}
		var m struct {
			RIcon string `json:"rIcon"`
			RType int    `json:"rType"`
		}
		_ = json.Unmarshal([]byte(list[0].(map[string]any)["message"].(string)), &m)
		if (m.RIcon == "") != (m.RType == -1) {
			t.Errorf("icon %q sent with rType %d", m.RIcon, m.RType)
		}
		icons = append(icons, m.RIcon)
	}
	return icons
}

func TestStatusReaction_RemovedWhenDoneByDefault(t *testing.T) {
	got := reactionIcons(t, config.ZaloPersonalConfig{ReactionLevel: "full", ReactionEmoji: "👀"}, "done")
	if strings.Join(got, ",") != "👀," {
		t.Errorf("reactions sent = %q, want add 👀 then remove", got)
	}
}

func TestStatusReaction_ChangedWhenDone(t *testing.T) {
	cfg := config.ZaloPersonalConfig{ReactionLevel: "full", ReactionEmoji: "👀", ReactionDoneMode: "change", ReactionDoneEmoji: "/-heart"}
	got := reactionIcons(t, cfg, "done")
	if strings.Join(got, ",") != "👀,,/-heart" {
		t.Errorf("reactions sent = %q, want add 👀, remove, add /-heart", got)
	}
}

func TestStatusReaction_ChangeModeDefaultsToOK(t *testing.T) {
	cfg := config.ZaloPersonalConfig{ReactionLevel: "full", ReactionDoneMode: "change", ReactionDoneEmoji: "not-an-emoji"}
	got := reactionIcons(t, cfg, "done")
	if strings.Join(got, ",") != protocol.ReactionLike+",,"+protocol.ReactionOK {
		t.Errorf("reactions sent = %q", got)
	}
}

func TestStatusReaction_SameIconIsLeftInPlace(t *testing.T) {
	cfg := config.ZaloPersonalConfig{ReactionLevel: "full", ReactionEmoji: "/-heart", ReactionDoneMode: "change", ReactionDoneEmoji: "/-heart"}
	got := reactionIcons(t, cfg, "done")
	if strings.Join(got, ",") != "/-heart" {
		t.Errorf("reactions sent = %q, want the single reaction kept", got)
	}
}

func TestStatusReaction_ErrorAlwaysRemoves(t *testing.T) {
	cfg := config.ZaloPersonalConfig{ReactionLevel: "full", ReactionEmoji: "👀", ReactionDoneMode: "change", ReactionDoneEmoji: "/-heart"}
	got := reactionIcons(t, cfg, "error")
	if strings.Join(got, ",") != "👀," {
		t.Errorf("reactions sent = %q, want the reaction removed after a failed run", got)
	}
}

func TestStatusReaction_OffSendsNothing(t *testing.T) {
	if got := reactionIcons(t, config.ZaloPersonalConfig{ReactionDoneMode: "change"}, "done"); len(got) != 0 {
		t.Errorf("reactions sent with the feature off: %q", got)
	}
}
