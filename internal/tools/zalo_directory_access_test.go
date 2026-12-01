package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// fakeDirContacts implements just the ContactStore methods the tool uses.
type fakeDirContacts struct {
	store.ContactStore // any other method panics: the tool must not call it
	contacts           []store.ChannelContact
	merged, unmerged   int
}

//go:fix inline
func sp(s string) *string { return new(s) }

func (f *fakeDirContacts) ListContacts(_ context.Context, opts store.ContactListOpts) ([]store.ChannelContact, error) {
	var out []store.ChannelContact
	for _, c := range f.contacts {
		if opts.Search == "" || strings.Contains(strings.ToLower(strOr(c.DisplayName)), strings.ToLower(opts.Search)) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeDirContacts) GetContactsBySenderIDs(_ context.Context, ids []string) (map[string]store.ChannelContact, error) {
	out := map[string]store.ChannelContact{}
	for _, c := range f.contacts {
		for _, id := range ids {
			if c.SenderID == id {
				out[id] = c
			}
		}
	}
	return out, nil
}

func (f *fakeDirContacts) GetContactsByMergedID(_ context.Context, id uuid.UUID) ([]store.ChannelContact, error) {
	var out []store.ChannelContact
	for _, c := range f.contacts {
		if c.MergedID != nil && *c.MergedID == id {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeDirContacts) UpsertContact(_ context.Context, channelType, channelInstance, senderID, _, displayName, _, _, contactType, _, _ string) error {
	f.contacts = append(f.contacts, store.ChannelContact{ID: uuid.New(), ChannelType: channelType, ChannelInstance: new(channelInstance),
		SenderID: senderID, DisplayName: new(displayName), ContactType: contactType})
	return nil
}

func (f *fakeDirContacts) MergeContacts(_ context.Context, ids []uuid.UUID, tu uuid.UUID) error {
	for i := range f.contacts {
		for _, id := range ids {
			if f.contacts[i].ID == id {
				f.contacts[i].MergedID = &tu
				f.merged++
			}
		}
	}
	return nil
}

func (f *fakeDirContacts) UnmergeContacts(_ context.Context, ids []uuid.UUID) error {
	for i := range f.contacts {
		for _, id := range ids {
			if f.contacts[i].ID == id {
				f.contacts[i].MergedID = nil
				f.unmerged++
			}
		}
	}
	return nil
}

type dirFixture struct {
	tool     *DirectoryAccessTool
	contacts *fakeDirContacts
	owner    store.TenantUserData
	vy       store.TenantUserData
}

func newDirFixture() *dirFixture {
	person := func(code, name, level string) store.TenantUserData {
		meta, _ := json.Marshal(map[string]string{"level": level, "title": "T-" + code})
		return store.TenantUserData{ID: uuid.New(), UserID: code, DisplayName: new(name), Metadata: meta}
	}
	owner, phap, vy := person("HS0001", "Thành Phạm", "chu"), person("HS0006", "Pháp", "ceo"), person("HS0007", "Vỹ", "quan-ly")
	contact := func(uid, name, instance string, merged *uuid.UUID) store.ChannelContact {
		return store.ChannelContact{ID: uuid.New(), ChannelType: "zalo_personal", ChannelInstance: new(instance), SenderID: uid,
			DisplayName: new(name), ContactType: "user", MergedID: merged}
	}
	fc := &fakeDirContacts{contacts: []store.ChannelContact{
		contact("u-owner", "Thành Phạm", "zl", &owner.ID),
		contact("u-phap", "Pháp Trịnh", "zl", &phap.ID),
		contact("u-vy", "Vỹ Nguyễn", "zl", nil),
		contact("u-other-bot", "Vỹ Nguyễn", "another-bot", nil), // same person seen by a different bot account
	}}
	people := []store.TenantUserData{owner, phap, vy}
	tool := NewDirectoryAccessTool()
	tool.SetDirectoryAccessDeps(DirectoryAccessDeps{
		Contacts:   fc,
		ListPeople: func(context.Context, uuid.UUID) ([]store.TenantUserData, error) { return people, nil },
		ListGroupMembers: func(_ context.Context, _, chatID string) ([]channels.GroupMember, error) {
			if chatID != "g1" {
				return nil, nil
			}
			return []channels.GroupMember{{MemberID: "u-silent", Name: "Thảo (chưa nhắn)"}, {MemberID: "u-vy", Name: "Vỹ Nguyễn"}}, nil
		},
	})
	return &dirFixture{tool: tool, contacts: fc, owner: owner, vy: vy}
}

// ctxAs builds the context the agent loop provides: channel plus the person
// the SYSTEM resolved the sender to (nil = unverified).
func ctxAs(code, level, peerKind, chatID string) context.Context {
	ctx := WithToolChannel(context.Background(), "zl")
	ctx = WithToolChannelType(ctx, "zalo_personal")
	ctx = WithToolPeerKind(ctx, peerKind)
	ctx = WithToolChatID(ctx, chatID)
	if code != "" {
		ctx = store.WithVerifiedPerson(ctx, &store.VerifiedPerson{UserID: code, Level: level})
	}
	return ctx
}

func ownerCtx() context.Context { return ctxAs("HS0001", "chu", "direct", "u-owner") }

// run executes one call. A call with confirmed=true is played as the two
// turns a real conversation has: the preview in one, then the owner's reply
// carrying the code in the next. runRaw skips that, for tests about the gate.
func run(t *testing.T, f *dirFixture, ctx context.Context, args map[string]any) (map[string]any, *Result) {
	t.Helper()
	if c, _ := args["confirmed"].(bool); c {
		preview := map[string]any{}
		for k, v := range args {
			if k != "confirmed" {
				preview[k] = v
			}
		}
		out, _ := runRaw(t, f, WithRunTurn(ctx, "turn-preview", "làm đi"), preview)
		code, _ := out["confirm_code"].(string)
		return runRaw(t, f, WithRunTurn(ctx, "turn-answer", "ok "+code), args)
	}
	return runRaw(t, f, ctx, args)
}

func runRaw(t *testing.T, f *dirFixture, ctx context.Context, args map[string]any) (map[string]any, *Result) {
	t.Helper()
	res := f.tool.Execute(ctx, args)
	var out map[string]any
	_ = json.Unmarshal([]byte(res.ForLLM), &out)
	return out, res
}

func TestDirectoryAccess_OnlyVerifiedOwnerMayUseIt(t *testing.T) {
	for name, ctx := range map[string]context.Context{
		"unverified sender":    ctxAs("", "", "direct", "u-x"),
		"manager":              ctxAs("HS0007", "quan-ly", "direct", "u-vy"),
		"ceo":                  ctxAs("HS0006", "ceo", "direct", "u-phap"),
		"cron / no sender":     WithToolChannelType(WithToolChannel(context.Background(), "zl"), "zalo_personal"),
		"person with no level": ctxAs("HS0009", "", "direct", "u-t"),
	} {
		for _, action := range []string{"list", "find_account", "grant", "revoke"} {
			f := newDirFixture()
			_, res := run(t, f, ctx, map[string]any{"action": action, "person": "HS0007", "account_id": "u-vy", "confirmed": true})
			if !res.IsError || !strings.Contains(res.ForLLM, "access denied") {
				t.Errorf("%s / %s: expected access denied, got %q", name, action, res.ForLLM)
			}
			if f.contacts.merged+f.contacts.unmerged != 0 {
				t.Errorf("%s / %s: a change was made by a non-owner", name, action)
			}
		}
	}
}

func TestDirectoryAccess_GrantNeedsConfirmationThenLinks(t *testing.T) {
	f := newDirFixture()
	out, res := run(t, f, ownerCtx(), map[string]any{"action": "grant", "person": "hs0007", "account_id": "u-vy"})
	if res.IsError || out["status"] != "needs_confirmation" || out["account_name"] != "Vỹ Nguyễn" || out["person"] != "HS0007" {
		t.Fatalf("preview = %v (%s)", out, res.ForLLM)
	}
	if f.contacts.merged != 0 {
		t.Fatal("a preview must not change anything")
	}
	out, res = run(t, f, ownerCtx(), map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy", "confirmed": true})
	if res.IsError || out["status"] != "granted" || f.contacts.merged != 1 {
		t.Fatalf("grant = %v merged=%d", out, f.contacts.merged)
	}
	// The person now shows as having access, with that account.
	out, _ = run(t, f, ownerCtx(), map[string]any{"action": "list"})
	for _, p := range out["people"].([]any) {
		pm := p.(map[string]any)
		if pm["person"] == "HS0007" && pm["has_access"] != true {
			t.Errorf("HS0007 should have access after the grant: %v", pm)
		}
	}
	// Granting again is a no-op.
	out, _ = run(t, f, ownerCtx(), map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-vy", "confirmed": true})
	if out["status"] != "already_linked" || f.contacts.merged != 1 {
		t.Errorf("second grant = %v", out)
	}
}

func TestDirectoryAccess_RefusesAccountsItHasNotSeen(t *testing.T) {
	f := newDirFixture()
	for _, account := range []string{"9999999999", "u-other-bot", "u-silent"} { // invented, other bot's contact, group member of a group we are not in
		_, res := run(t, f, ownerCtx(), map[string]any{"action": "grant", "person": "HS0007", "account_id": account, "confirmed": true})
		if !res.IsError || f.contacts.merged != 0 {
			t.Errorf("account %q should be refused in a DM: %q", account, res.ForLLM)
		}
	}
}

func TestDirectoryAccess_GroupMemberCanBeGrantedFromThatGroup(t *testing.T) {
	f := newDirFixture()
	groupCtx := ctxAs("HS0001", "chu", "group", "g1")
	out, _ := run(t, f, groupCtx, map[string]any{"action": "find_account", "query": "thảo"})
	accounts := out["accounts"].([]any)
	if len(accounts) != 1 || accounts[0].(map[string]any)["account_id"] != "u-silent" || accounts[0].(map[string]any)["source"] != "group_member" {
		t.Fatalf("find_account in group = %v", out)
	}
	out, res := run(t, f, groupCtx, map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-silent", "confirmed": true})
	if res.IsError || out["status"] != "granted" || f.contacts.merged != 1 {
		t.Fatalf("grant of a group member = %v (%s)", out, res.ForLLM)
	}
}

func TestDirectoryAccess_NoPrivilegeEscalationOrLockout(t *testing.T) {
	f := newDirFixture()
	// Linking any account to the owner would make it an owner.
	_, res := run(t, f, ownerCtx(), map[string]any{"action": "grant", "person": "HS0001", "account_id": "u-vy", "confirmed": true})
	if !res.IsError || !strings.Contains(res.ForLLM, "owner-level") || f.contacts.merged != 0 {
		t.Errorf("grant to an owner must be refused: %q", res.ForLLM)
	}
	// The owner's own account cannot be unlinked from chat.
	_, res = run(t, f, ownerCtx(), map[string]any{"action": "revoke", "account_id": "u-owner", "confirmed": true})
	if !res.IsError || f.contacts.unmerged != 0 {
		t.Errorf("revoking an owner account must be refused: %q", res.ForLLM)
	}
	// An account linked to someone else is not silently re-pointed.
	_, res = run(t, f, ownerCtx(), map[string]any{"action": "grant", "person": "HS0007", "account_id": "u-phap", "confirmed": true})
	if !res.IsError || !strings.Contains(res.ForLLM, "already linked to HS0006") || f.contacts.merged != 0 {
		t.Errorf("re-pointing a linked account must be refused: %q", res.ForLLM)
	}
}

func TestDirectoryAccess_RevokeNeedsConfirmationThenUnlinks(t *testing.T) {
	f := newDirFixture()
	out, _ := run(t, f, ownerCtx(), map[string]any{"action": "revoke", "account_id": "u-phap"})
	if out["status"] != "needs_confirmation" || f.contacts.unmerged != 0 {
		t.Fatalf("revoke preview = %v", out)
	}
	out, _ = run(t, f, ownerCtx(), map[string]any{"action": "revoke", "account_id": "u-phap", "confirmed": true})
	if out["status"] != "revoked" || f.contacts.unmerged != 1 {
		t.Fatalf("revoke = %v", out)
	}
	out, _ = run(t, f, ownerCtx(), map[string]any{"action": "revoke", "account_id": "u-vy", "confirmed": true})
	if out["status"] != "not_linked" {
		t.Errorf("revoking an unlinked account = %v", out)
	}
}

func TestDirectoryAccess_FindAccountIsScopedToThisBot(t *testing.T) {
	f := newDirFixture()
	out, _ := run(t, f, ownerCtx(), map[string]any{"action": "find_account", "query": "vỹ"})
	accounts := out["accounts"].([]any)
	if len(accounts) != 1 || accounts[0].(map[string]any)["account_id"] != "u-vy" {
		t.Errorf("only this bot's contacts should be offered: %v", out)
	}
	out, _ = run(t, f, ownerCtx(), map[string]any{"action": "find_account", "query": "không có ai"})
	if out["count"] != float64(0) || out["hint"] == nil {
		t.Errorf("empty search should carry a hint: %v", out)
	}
}

func TestDirectoryAccess_GrantLevelsConfigurable(t *testing.T) {
	t.Setenv("GOCLAW_DIRECTORY_GRANT_LEVELS", "ceo, giam-doc")
	f := newDirFixture()
	if _, res := run(t, f, ownerCtx(), map[string]any{"action": "list"}); !res.IsError {
		t.Error(`level "chu" should no longer be allowed once the setting names other levels`)
	}
	if _, res := run(t, f, ctxAs("HS0006", "CEO", "direct", "u-phap"), map[string]any{"action": "list"}); res.IsError {
		t.Errorf("configured level should be allowed: %s", res.ForLLM)
	}
}
