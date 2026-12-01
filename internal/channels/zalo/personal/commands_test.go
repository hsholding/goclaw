package personal

import (
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

func mention(pos, n int) *protocol.TMention {
	return &protocol.TMention{UID: "bot", Pos: pos, Len: n}
}

// "@Khởi Tâm" is 9 UTF-16 code units: Vietnamese letters are single units.
const botTag = "@Khởi Tâm"

func TestStripLeadingMentions(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		mentions []*protocol.TMention
		want     string
	}{
		{"mention then command", botTag + " /model 2", []*protocol.TMention{mention(0, 9)}, "/model 2"},
		{"mention then question", botTag + " bot để chạy 24/7 thì chạy bằng j vậy", []*protocol.TMention{mention(0, 9)}, "bot để chạy 24/7 thì chạy bằng j vậy"},
		{"two mentions in a row", botTag + " @Thành /viec", []*protocol.TMention{mention(10, 6), mention(0, 9)}, "/viec"},
		{"leading space", "  " + botTag + " /help", []*protocol.TMention{mention(2, 9)}, "/help"},
		{"mention not at the start", "hỏi " + botTag + " /model", []*protocol.TMention{mention(4, 9)}, "hỏi " + botTag + " /model"},
		// An emoji is two UTF-16 units; the span must be counted that way.
		{"emoji in display name", "@Bot😀 /help", []*protocol.TMention{mention(0, 6)}, "/help"},
		{"no mentions", "/help", nil, "/help"},
		{"span out of range is ignored", botTag + " /help", []*protocol.TMention{mention(0, 99)}, botTag + " /help"},
		{"nil mention is ignored", botTag + " /help", []*protocol.TMention{nil, mention(0, 9)}, "/help"},
	}
	for _, tc := range cases {
		if got := stripLeadingMentions(tc.text, tc.mentions); got != tc.want {
			t.Errorf("%s: stripLeadingMentions(%q) = %q, want %q", tc.name, tc.text, got, tc.want)
		}
	}
}

// The reported bug, end to end: a question to the bot that contains "24/7"
// must reach the model, not come back as an unknown command.
func TestGroupQuestionWithSlashIsNotACommand(t *testing.T) {
	text := botTag + " bot để chạy 24/7 thì chạy bằng j vậy"
	if name, _, ok := chatcmd.Parse(stripLeadingMentions(text, []*protocol.TMention{mention(0, 9)})); ok {
		t.Fatalf("question parsed as command %q", name)
	}
}

func TestGroupCommandAfterMentionStillWorks(t *testing.T) {
	text := botTag + " /viec"
	name, _, ok := chatcmd.Parse(stripLeadingMentions(text, []*protocol.TMention{mention(0, 9)}))
	if !ok || name != chatcmd.CmdWork {
		t.Fatalf("Parse = (%q, %v), want %q", name, ok, chatcmd.CmdWork)
	}
}
