//go:build integration

// Writing files and changing the agent's rules/cron are separate rights: an
// explicit context_files / cron deny is not overridden by file_writer, and it
// also applies in direct chats. Grants are keyed by person code and follow the
// person to any account linked to them (VerifiedPerson).
package integration

import (
	"context"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/store"
	"github.com/nextlevelbuilder/goclaw/internal/store/pg"
)

func TestConfigChangeSplitFromFileWriter_PG(t *testing.T) {
	db := testDB(t)
	pg.InitSqlx(db)
	tenantID, agentID := seedTenantAgent(t, db)
	permStore := pg.NewPGConfigPermissionStore(db)

	grant := func(scope, configType, user, perm string) {
		t.Helper()
		if err := permStore.Grant(tenantCtx(tenantID), &store.ConfigPermission{
			AgentID: agentID, Scope: scope, ConfigType: configType, UserID: user, Permission: perm, GrantedBy: strPtr("test-admin"),
		}); err != nil {
			t.Fatalf("Grant %s/%s/%s: %v", configType, user, perm, err)
		}
	}
	for _, person := range []string{"HS0001", "HS0006"} {
		grant("group:zlkhoitam:*", store.ConfigTypeFileWriter, person, "allow")
	}
	for _, ct := range []string{store.ConfigTypeContextFiles, store.ConfigTypeCron} {
		grant("*", ct, "*", "deny")
		grant("*", ct, "HS0001", "allow")
	}

	ctxFor := func(chat, sender, person string) context.Context {
		ctx := store.WithTenantID(context.Background(), tenantID)
		ctx = store.WithAgentID(ctx, agentID)
		ctx = store.WithUserID(ctx, chat)
		ctx = store.WithSenderID(ctx, sender)
		return store.WithVerifiedPerson(ctx, &store.VerifiedPerson{UserID: person})
	}
	const group = "group:zlkhoitam:2912506114347299391"
	owner, ceo := ctxFor(group, "4061538075732622991", "HS0001"), ctxFor(group, "1597724360621656952", "HS0006")
	ownerDM, ceoDM := ctxFor("4061538075732622991", "4061538075732622991", "HS0001"), ctxFor("1597724360621656952", "1597724360621656952", "HS0006")

	expect := func(name string, err error, allowed bool) {
		t.Helper()
		if allowed && err != nil {
			t.Errorf("%s: expected allowed, got %v", name, err)
		}
		if !allowed && err == nil {
			t.Errorf("%s: expected denied", name)
		}
	}
	expect("ceo writes files in a group", store.CheckFileWriterPermission(ceo, permStore), true)
	expect("ceo cannot edit rules in a group", store.CheckContextFilePermission(ceo, permStore), false)
	expect("ceo cannot manage cron in a group", store.CheckCronPermission(ceo, permStore), false)
	expect("ceo cannot edit rules in a direct chat", store.CheckContextFilePermission(ceoDM, permStore), false)
	expect("ceo cannot manage cron in a direct chat", store.CheckCronPermission(ceoDM, permStore), false)
	expect("owner writes files in a group", store.CheckFileWriterPermission(owner, permStore), true)
	expect("owner edits rules in a group", store.CheckContextFilePermission(owner, permStore), true)
	expect("owner manages cron in a group", store.CheckCronPermission(owner, permStore), true)
	expect("owner edits rules in a direct chat", store.CheckContextFilePermission(ownerDM, permStore), true)
	expect("owner manages cron in a direct chat", store.CheckCronPermission(ownerDM, permStore), true)
}
