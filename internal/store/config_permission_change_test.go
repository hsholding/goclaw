package store

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// ruleStore evaluates rows with the stores' precedence (individual deny,
// individual allow, wildcard deny, wildcard allow) and their scope wildcards.
type ruleStore struct {
	ConfigPermissionStore
	rows []ConfigPermission
}

func ruleMatch(pattern, value string) bool {
	if pattern == "*" || pattern == value {
		return true
	}
	return strings.HasSuffix(pattern, ":*") && strings.HasPrefix(value, strings.TrimSuffix(pattern, "*"))
}

func (s *ruleStore) PermissionVerdictAny(_ context.Context, _ uuid.UUID, scope, configType string, ids []string) (PermissionVerdict, error) {
	var indDeny, indAllow, allDeny, allAllow bool
	for _, r := range s.rows {
		if !ruleMatch(r.Scope, scope) || !ruleMatch(r.ConfigType, configType) {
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
		return PermissionDeny, nil
	case indAllow:
		return PermissionAllow, nil
	case allDeny:
		return PermissionDeny, nil
	case allAllow:
		return PermissionAllow, nil
	}
	return PermissionNoRule, nil
}

func (s *ruleStore) CheckPermissionAny(ctx context.Context, agentID uuid.UUID, scope, configType string, ids []string) (bool, error) {
	v, err := s.PermissionVerdictAny(ctx, agentID, scope, configType, ids)
	return v == PermissionAllow, err
}

func (s *ruleStore) CheckPermission(ctx context.Context, agentID uuid.UUID, scope, configType, userID string) (bool, error) {
	return s.CheckPermissionAny(ctx, agentID, scope, configType, []string{userID})
}

// The HS Holding setup: leaders may write files in every group of the
// channel, but only the owner (HS0001) may change the agent's rules or cron —
// in groups and in direct chats.
func TestConfigChangeSplitFromFileWriter(t *testing.T) {
	agentID := uuid.New()
	const groupScope = "group:zlkhoitam:2912506114347299391"
	rule := func(scope, configType, user, perm string) ConfigPermission {
		return ConfigPermission{Scope: scope, ConfigType: configType, UserID: user, Permission: perm}
	}
	split := &ruleStore{rows: []ConfigPermission{
		rule("group:zlkhoitam:*", ConfigTypeFileWriter, "HS0001", "allow"),
		rule("group:zlkhoitam:*", ConfigTypeFileWriter, "HS0006", "allow"),
		rule("*", ConfigTypeContextFiles, "*", "deny"),
		rule("*", ConfigTypeContextFiles, "HS0001", "allow"),
		rule("*", ConfigTypeCron, "*", "deny"),
		rule("*", ConfigTypeCron, "HS0001", "allow"),
	}}
	legacy := &ruleStore{rows: []ConfigPermission{rule(groupScope, ConfigTypeFileWriter, "*", "allow")}}

	ctxFor := func(chat, sender, person string) context.Context {
		ctx := WithTenantID(context.Background(), MasterTenantID)
		ctx = WithAgentID(ctx, agentID)
		ctx = WithUserID(ctx, chat)
		if sender != "" {
			ctx = WithSenderID(ctx, sender)
		}
		if person != "" {
			ctx = WithVerifiedPerson(ctx, &VerifiedPerson{UserID: person})
		}
		return ctx
	}
	owner := func(chat string) context.Context { return ctxFor(chat, "4061538075732622991", "HS0001") }
	ceo := func(chat string) context.Context { return ctxFor(chat, "1597724360621656952|Minh Pháp", "HS0006") }
	stranger := func(chat string) context.Context { return ctxFor(chat, "999", "") }

	type gate func(context.Context, ConfigPermissionStore) error
	cases := []struct {
		name  string
		ctx   context.Context
		store ConfigPermissionStore
		gate  gate
		allow bool
	}{
		// Writing files follows file_writer in every group of the channel.
		{"owner writes files in a group", owner(groupScope), split, CheckFileWriterPermission, true},
		{"ceo writes files in a group", ceo(groupScope), split, CheckFileWriterPermission, true},
		{"ceo writes files in another group", ceo("group:zlkhoitam:42"), split, CheckFileWriterPermission, true},
		{"stranger cannot write files", stranger(groupScope), split, CheckFileWriterPermission, false},

		// Rules and cron: the explicit deny beats the ceo's file_writer grant.
		{"owner edits rules in a group", owner(groupScope), split, CheckContextFilePermission, true},
		{"ceo cannot edit rules in a group", ceo(groupScope), split, CheckContextFilePermission, false},
		{"owner manages cron in a group", owner(groupScope), split, CheckCronPermission, true},
		{"ceo cannot manage cron in a group", ceo(groupScope), split, CheckCronPermission, false},

		// Direct chats: an explicit deny applies there too.
		{"owner edits rules in a direct chat", owner("4061538075732622991"), split, CheckContextFilePermission, true},
		{"ceo cannot edit rules in a direct chat", ceo("1597724360621656952"), split, CheckContextFilePermission, false},
		{"owner manages cron in a direct chat", owner("4061538075732622991"), split, CheckCronPermission, true},
		{"ceo cannot manage cron in a direct chat", ceo("1597724360621656952"), split, CheckCronPermission, false},
		{"cron-direct system turn is not blocked", ctxFor("HS0001", "", ""), split, CheckCronPermission, true},

		// Without context_files / cron rules nothing changes: file writers keep
		// full mutation access in groups, direct chats stay open.
		{"legacy: file writer edits rules", ceo(groupScope), legacy, CheckContextFilePermission, true},
		{"legacy: file writer manages cron", ceo(groupScope), legacy, CheckCronPermission, true},
		{"legacy: direct chat edits rules", ceo("1597724360621656952"), legacy, CheckContextFilePermission, true},
		{"legacy: direct chat manages cron", ceo("1597724360621656952"), legacy, CheckCronPermission, true},
		{"legacy: system turn in a group still denied", ctxFor(groupScope, "", ""), legacy, CheckCronPermission, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.gate(tc.ctx, tc.store)
			if tc.allow && err != nil {
				t.Fatalf("expected allowed, got %v", err)
			}
			if !tc.allow && err == nil {
				t.Fatal("expected denied, got allowed")
			}
		})
	}

	t.Run("dashboard admin bypasses the deny", func(t *testing.T) {
		ctx := WithRole(ceo("1597724360621656952"), "admin")
		if err := CheckCronPermission(ctx, split); err != nil {
			t.Fatalf("admin role must bypass, got %v", err)
		}
	})
}

// Shell commands through chat: only the owner, in groups and direct chats;
// background runs (no person sender) keep the shell.
func TestCheckExecPermission(t *testing.T) {
	agentID := uuid.New()
	ownerOnly := &ruleStore{rows: []ConfigPermission{
		{Scope: "*", ConfigType: ConfigTypeExec, UserID: "*", Permission: "deny"},
		{Scope: "*", ConfigType: ConfigTypeExec, UserID: "HS0001", Permission: "allow"},
	}}
	noRules := &ruleStore{}
	ctxFor := func(chat, sender, person string) context.Context {
		ctx := WithAgentID(WithTenantID(context.Background(), MasterTenantID), agentID)
		ctx = WithUserID(ctx, chat)
		if sender != "" {
			ctx = WithSenderID(ctx, sender)
		}
		if person != "" {
			ctx = WithVerifiedPerson(ctx, &VerifiedPerson{UserID: person})
		}
		return ctx
	}
	const group = "group:zlkhoitam:2912506114347299391"
	cases := []struct {
		name  string
		ctx   context.Context
		store ConfigPermissionStore
		allow bool
	}{
		{"owner in a group", ctxFor(group, "4061538075732622991", "HS0001"), ownerOnly, true},
		{"owner in a direct chat", ctxFor("4061538075732622991", "4061538075732622991", "HS0001"), ownerOnly, true},
		{"ceo in a group", ctxFor(group, "1597724360621656952", "HS0006"), ownerOnly, false},
		{"ceo in a direct chat", ctxFor("1597724360621656952", "1597724360621656952", "HS0006"), ownerOnly, false},
		{"unlinked stranger", ctxFor(group, "999", ""), ownerOnly, false},
		{"cron run (no sender)", ctxFor("system", "", ""), ownerOnly, true},
		{"system notification", ctxFor(group, "notification:progress", ""), ownerOnly, true},
		{"no exec rules: unchanged", ctxFor(group, "1597724360621656952", "HS0006"), noRules, true},
		{"dashboard admin", WithRole(ctxFor(group, "1597724360621656952", "HS0006"), "admin"), ownerOnly, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckExecPermission(tc.ctx, tc.store)
			if tc.allow != (err == nil) {
				t.Fatalf("allow=%v, got err=%v", tc.allow, err)
			}
		})
	}
	if !ValidConfigType(ConfigTypeExec) {
		t.Fatal("exec must be a valid config type for the API and UI")
	}
}

// A store without the verdict extension keeps the old behaviour: a refusal
// counts as "no rule", so file writers fall back to full access in groups.
func TestCallerPermissionVerdictWithoutExtension(t *testing.T) {
	f := &fakePermStore{} // CheckPermission false, CheckPermissionAny true
	ctx := WithVerifiedPerson(context.Background(), &VerifiedPerson{UserID: "HS0006"})
	v, err := CallerPermissionVerdict(ctx, f, uuid.New(), "group:x:1", ConfigTypeCron, "uid-1")
	if err != nil || v != PermissionAllow {
		t.Fatalf("linked sender via CheckPermissionAny: got %v %v", v, err)
	}
	v, err = CallerPermissionVerdict(context.Background(), f, uuid.New(), "group:x:1", ConfigTypeCron, "uid-2")
	if err != nil || v != PermissionNoRule {
		t.Fatalf("refusal must read as no rule: got %v %v", v, err)
	}
}
