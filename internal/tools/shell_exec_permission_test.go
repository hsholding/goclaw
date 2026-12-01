package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// denyExecStore denies exec to everyone (an explicit rule).
type denyExecStore struct{ store.ConfigPermissionStore }

func (denyExecStore) PermissionVerdictAny(_ context.Context, _ uuid.UUID, _, configType string, _ []string) (store.PermissionVerdict, error) {
	if configType == store.ConfigTypeExec {
		return store.PermissionDeny, nil
	}
	return store.PermissionNoRule, nil
}

func TestExecToolHonoursPerPersonDeny(t *testing.T) {
	ws := t.TempDir()
	base := store.WithAgentID(store.WithTenantID(context.Background(), store.MasterTenantID), uuid.New())
	base = store.WithUserID(base, "group:zlkhoitam:1")
	person := store.WithSenderID(base, "1597724360621656952")

	parent := NewExecTool(ws, true)
	parent.SetConfigPermStore(denyExecStore{})

	res := parent.Execute(person, map[string]any{"command": "echo hi"})
	if !res.IsError || !strings.Contains(res.ForLLM, "may not make the agent run shell commands") {
		t.Fatalf("person must be refused, got: %s", res.ForLLM)
	}

	// Background runs carry no sender and keep the shell.
	if res := parent.Execute(base, map[string]any{"command": "echo hi"}); res.IsError {
		t.Fatalf("background run must not be blocked: %s", res.ForLLM)
	}

	// A subagent's freshly built exec tool inherits the gate.
	child := NewExecTool(ws, true)
	child.InheritSecurityPolicy(parent)
	if res := child.Execute(person, map[string]any{"command": "echo hi"}); !res.IsError {
		t.Fatal("subagent exec must be refused for the same person")
	}
}

func TestSubagentFileToolsInheritPermissionStore(t *testing.T) {
	ps := denyExecStore{}
	w, pw := NewWriteFileTool(t.TempDir(), true), NewWriteFileTool(t.TempDir(), true)
	pw.SetConfigPermStore(ps)
	w.InheritPathPolicy(pw)
	if w.permStore == nil {
		t.Fatal("subagent write_file must keep the group file-writer gate")
	}
	r, pr := NewReadFileTool(t.TempDir(), true), NewReadFileTool(t.TempDir(), true)
	pr.SetConfigPermStore(ps)
	r.InheritPathPolicy(pr)
	if r.permStore == nil {
		t.Fatal("subagent read_file must keep the group read restriction")
	}
}
