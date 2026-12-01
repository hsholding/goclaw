package bootstrap

import "testing"

func TestDropBackgroundOnlyFiles(t *testing.T) {
	names := func(fs []ContextFile) string {
		out := ""
		for _, f := range fs {
			out += f.Path + " "
		}
		return out
	}
	full := []ContextFile{{AgentsFile, "rules"}, {AgentsTaskFile, "task"}, {AgentsCoreFile, "core"}, {HeartbeatFile, "hb"}, {SoulFile, "soul"}}
	if got := names(DropBackgroundOnlyFiles(full)); got != "AGENTS.md SOUL.md " {
		t.Fatalf("chat prompt keeps background files: %q", got)
	}
	// No AGENTS.md: the reduced rule sets are all the agent has, keep them.
	lean := []ContextFile{{AgentsTaskFile, "task"}, {AgentsCoreFile, "core"}, {HeartbeatFile, "hb"}}
	if got := names(DropBackgroundOnlyFiles(lean)); got != "AGENTS_TASK.md AGENTS_CORE.md " {
		t.Fatalf("reduced rules dropped with nothing to replace them: %q", got)
	}
}
