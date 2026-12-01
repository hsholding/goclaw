package agent

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nextlevelbuilder/goclaw/internal/bootstrap"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// writerPromptStore holds file_writer rows for one group scope and evaluates
// them with the stores' precedence: individual deny, individual allow,
// wildcard deny, wildcard allow.
type writerPromptStore struct {
	store.ConfigPermissionStore
	rows []store.ConfigPermission
}

func (s *writerPromptStore) ListFileWriters(_ context.Context, _ uuid.UUID, scope string) ([]store.ConfigPermission, error) {
	var out []store.ConfigPermission
	for _, r := range s.rows {
		if r.Scope == scope && r.Permission == "allow" {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *writerPromptStore) CheckPermission(ctx context.Context, agentID uuid.UUID, scope, configType, userID string) (bool, error) {
	return s.CheckPermissionAny(ctx, agentID, scope, configType, []string{userID})
}

func (s *writerPromptStore) CheckPermissionAny(ctx context.Context, agentID uuid.UUID, scope, configType string, ids []string) (bool, error) {
	v, err := s.PermissionVerdictAny(ctx, agentID, scope, configType, ids)
	return v == store.PermissionAllow, err
}

func (s *writerPromptStore) PermissionVerdictAny(_ context.Context, _ uuid.UUID, scope, configType string, ids []string) (store.PermissionVerdict, error) {
	var indDeny, indAllow, allDeny, allAllow bool
	for _, r := range s.rows {
		if (r.Scope != "*" && r.Scope != scope) || r.ConfigType != configType {
			continue
		}
		switch {
		case r.UserID == "*" && r.Permission == "deny":
			allDeny = true
		case r.UserID == "*":
			allAllow = true
		case slices.Contains(ids, r.UserID) && r.Permission == "deny":
			indDeny = true
		case slices.Contains(ids, r.UserID):
			indAllow = true
		}
	}
	switch {
	case indDeny:
		return store.PermissionDeny, nil
	case indAllow:
		return store.PermissionAllow, nil
	case allDeny:
		return store.PermissionDeny, nil
	case allAllow:
		return store.PermissionAllow, nil
	}
	return store.PermissionNoRule, nil
}

func TestBuildGroupWriterPrompt(t *testing.T) {
	const group = "group:zlkhoitam:2912506114347299391"
	row := func(user, perm string) store.ConfigPermission {
		return store.ConfigPermission{Scope: group, ConfigType: store.ConfigTypeFileWriter, UserID: user, Permission: perm}
	}
	files := []bootstrap.ContextFile{{Path: bootstrap.AgentsFile}, {Path: bootstrap.SoulFile}, {Path: bootstrap.IdentityFile}}
	linked := store.WithVerifiedPerson(context.Background(), &store.VerifiedPerson{UserID: "HS0006", DisplayName: "Trịnh Minh Pháp"})

	cases := []struct {
		name        string
		ctx         context.Context
		rows        []store.ConfigPermission
		sender      string
		channelType string
		wantWriter  bool
		wantHint    string // substring expected in a non-writer prompt
	}{
		{name: "group granted to everyone", ctx: context.Background(), rows: []store.ConfigPermission{row("*", "allow")},
			sender: "111|Pháp", channelType: channels.TypeZaloPersonal, wantWriter: true},
		{name: "grant keyed by the linked person code", ctx: linked, rows: []store.ConfigPermission{row("HS0006", "allow")},
			sender: "111", channelType: channels.TypeZaloPersonal, wantWriter: true},
		{name: "individual deny beats everyone-allow", ctx: context.Background(), rows: []store.ConfigPermission{row("*", "allow"), row("111", "deny")},
			sender: "111", channelType: channels.TypeZaloPersonal, wantHint: "dashboard"},
		{name: "someone else is the writer (zalo has no command)", ctx: context.Background(), rows: []store.ConfigPermission{row("222", "allow")},
			sender: "111", channelType: channels.TypeZaloPersonal, wantHint: "Do not suggest any command"},
		{name: "someone else is the writer (telegram)", ctx: context.Background(), rows: []store.ConfigPermission{row("222", "allow")},
			sender: "111", channelType: channels.TypeTelegram, wantHint: "/addwriter"},
		{name: "dashboard admin bypasses grants", ctx: store.WithRole(context.Background(), "admin"), rows: []store.ConfigPermission{row("222", "allow")},
			sender: "111", channelType: channels.TypeZaloPersonal, wantWriter: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := &Loop{configPermStore: &writerPromptStore{rows: tc.rows}, agentUUID: uuid.New()}
			prompt, got := l.buildGroupWriterPrompt(tc.ctx, group, tc.sender, tc.channelType, files)

			if tc.wantWriter {
				if !strings.Contains(prompt, "CURRENT SENDER IS A FILE WRITER") || strings.Contains(prompt, "NOT A FILE WRITER") {
					t.Fatalf("expected writer prompt, got:\n%s", prompt)
				}
				if len(got) != len(files) {
					t.Fatalf("writer must keep all context files, got %d of %d", len(got), len(files))
				}
				return
			}
			if !strings.Contains(prompt, "NOT A FILE WRITER") || !strings.Contains(prompt, tc.wantHint) {
				t.Fatalf("expected non-writer prompt with %q, got:\n%s", tc.wantHint, prompt)
			}
			if tc.channelType != channels.TypeTelegram && strings.Contains(prompt, "addwriter") {
				t.Fatalf("%s has no addwriter command, prompt must not suggest it:\n%s", tc.channelType, prompt)
			}
			if len(got) != 1 || got[0].Path != bootstrap.IdentityFile {
				t.Fatalf("non-writer must lose AGENTS.md and SOUL.md, got %v", got)
			}
		})
	}

	t.Run("everyone grant is shown by name, not as a user", func(t *testing.T) {
		l := &Loop{configPermStore: &writerPromptStore{rows: []store.ConfigPermission{row("*", "allow")}}, agentUUID: uuid.New()}
		prompt, _ := l.buildGroupWriterPrompt(context.Background(), group, "111", channels.TypeZaloPersonal, files)
		if !strings.Contains(prompt, "File writers: everyone in this group") || strings.Contains(prompt, "User *") {
			t.Fatalf("unexpected roster:\n%s", prompt)
		}
	})

	// Leaders may write files; only the owner may touch rules and cron.
	split := []store.ConfigPermission{
		row("HS0001", "allow"), row("HS0006", "allow"),
		{Scope: "*", ConfigType: store.ConfigTypeContextFiles, UserID: "*", Permission: "deny"},
		{Scope: "*", ConfigType: store.ConfigTypeContextFiles, UserID: "HS0001", Permission: "allow"},
		{Scope: "*", ConfigType: store.ConfigTypeCron, UserID: "*", Permission: "deny"},
		{Scope: "*", ConfigType: store.ConfigTypeCron, UserID: "HS0001", Permission: "allow"},
	}
	t.Run("leader writes files but is told rules and cron are off limits", func(t *testing.T) {
		l := &Loop{configPermStore: &writerPromptStore{rows: split}, agentUUID: uuid.New()}
		prompt, got := l.buildGroupWriterPrompt(linked, group, "111", channels.TypeZaloPersonal, files)
		for _, want := range []string{"CURRENT SENDER IS A FILE WRITER", "may NOT change the agent's rules", "may NOT create, change or remove cron jobs"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("missing %q in:\n%s", want, prompt)
			}
		}
		if strings.Contains(prompt, "modify agent config") || len(got) != len(files) {
			t.Fatalf("leader must not be offered config changes and keeps all files; files=%d prompt:\n%s", len(got), prompt)
		}
	})
	t.Run("owner is told everything is allowed", func(t *testing.T) {
		owner := store.WithVerifiedPerson(context.Background(), &store.VerifiedPerson{UserID: "HS0001", DisplayName: "Thành Phạm"})
		l := &Loop{configPermStore: &writerPromptStore{rows: split}, agentUUID: uuid.New()}
		prompt, _ := l.buildGroupWriterPrompt(owner, group, "222", channels.TypeZaloPersonal, files)
		if !strings.Contains(prompt, "modify agent config, and manage cron jobs") || strings.Contains(prompt, "may NOT") {
			t.Fatalf("owner prompt wrong:\n%s", prompt)
		}
	})

	t.Run("no grants in the group adds nothing", func(t *testing.T) {
		l := &Loop{configPermStore: &writerPromptStore{}, agentUUID: uuid.New()}
		prompt, got := l.buildGroupWriterPrompt(context.Background(), group, "111", channels.TypeZaloPersonal, files)
		if prompt != "" || len(got) != len(files) {
			t.Fatalf("expected no section and all files, got %q and %d files", prompt, len(got))
		}
	})
}
