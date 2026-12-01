package agent

import (
	"strings"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/providers"
)

// A run stopped for looping must not hide the answer it had already written.
func TestStuckReplyKeepsTheDraft(t *testing.T) {
	pending := []providers.Message{
		{Role: "assistant", Content: "Dạ em đã tạo 7 hồ sơ khách.", ToolCalls: []providers.ToolCall{{ID: "1", Name: "crm_customers"}}},
		{Role: "tool", Content: "refused"},
		{Role: "assistant", Content: "", ToolCalls: []providers.ToolCall{{ID: "2", Name: "crm_customers"}}},
		{Role: "tool", Content: "refused"},
	}
	got := stuckReply("STUCK", pending)
	if !strings.HasPrefix(got, "Dạ em đã tạo 7 hồ sơ khách.") || strings.Contains(got, "STUCK") {
		t.Errorf("draft not kept: %q", got)
	}
	if got := stuckReply("STUCK", []providers.Message{{Role: "tool", Content: "x"}}); got != "STUCK" {
		t.Errorf("without a draft the stuck sentence is used: %q", got)
	}
}
