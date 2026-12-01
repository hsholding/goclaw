package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// DirectoryAccessTool lets the business owner grant or revoke a person's
// access to the bot from inside the chat, on channels that use the
// "directory" policy (only senders linked to a person in the tenant directory
// may talk to the bot).
//
// Granting access = linking a platform account (a Zalo uid) to a person in the
// directory, which is what the dashboard's Contacts page does. The tool is a
// privileged action, so every guard is enforced here, in code — none of it is
// left to the model's judgement:
//
//   - Caller: only a sender the SYSTEM resolved to a directory person whose
//     level is a grant level (GOCLAW_DIRECTORY_GRANT_LEVELS, default
//     "chu,owner") may use it. The identity comes from the platform sender ID,
//     never from a name or from message text. Runs without a verified sender
//     (cron, heartbeat, sub-agents) are refused.
//   - Account: the account being linked must be one the bot has actually
//     seen on this channel (a recorded contact) or a member of the current
//     group. An ID that merely appears in a message is not accepted.
//   - No privilege escalation: an account can never be linked to a person
//     holding a grant level, and such a person's accounts cannot be unlinked
//     here. Both stay dashboard-only, so nobody can be made an owner — and the
//     owner cannot be locked out — through chat.
//   - No silent re-pointing: an account already linked to someone else must be
//     revoked first.
//   - Two steps: grant/revoke only take effect with confirmed=true; without
//     it the tool returns exactly what would change, so the owner can be asked.
type DirectoryAccessTool struct {
	deps DirectoryAccessDeps
}

// DirectoryAccessDeps are the collaborators wired in at gateway start-up.
type DirectoryAccessDeps struct {
	Contacts store.ContactStore
	// ListPeople returns the tenant's directory (tenant_users).
	ListPeople func(ctx context.Context, tenantID uuid.UUID) ([]store.TenantUserData, error)
	// Tenants is the directory itself, needed to add somebody to it. Nil
	// leaves the tool able to link accounts but not to create people — which
	// is how it behaved before this existed.
	Tenants store.TenantStore
	// MigrateUserData moves per-user data from the account IDs to the person
	// when a link is made (same step the dashboard merge performs). Optional.
	MigrateUserData func(ctx context.Context, oldUserIDs []string, newUserID string) error
	// ListGroupMembers lists the members of a group chat on a channel. Optional.
	ListGroupMembers func(ctx context.Context, channel, chatID string) ([]channels.GroupMember, error)
	// CRMStaff lists the company's staff as the CRM records them, read on
	// behalf of actingPerson. Optional: without it names and accounts are not
	// checked against the CRM.
	CRMStaff func(ctx context.Context, actingPerson string) ([]DirectoryCRMStaff, error)
	// FindAccountByPhone asks the platform which account a phone number
	// belongs to; an empty id means none can be found. Optional.
	FindAccountByPhone func(ctx context.Context, channel, phone string) (accountID, name string, err error)
	// CRM gives a member of staff their CRM account and ties their directory
	// code to it. Optional: without it people are added to the directory only.
	CRM DirectoryCRM
}

// DirectoryAccessAware tools receive their dependencies after construction.
type DirectoryAccessAware interface {
	SetDirectoryAccessDeps(DirectoryAccessDeps)
}

const (
	directoryAccessToolName = "zalo_directory_access"
	// defaultGrantLevels are the person levels allowed to grant access when
	// GOCLAW_DIRECTORY_GRANT_LEVELS is not set.
	defaultGrantLevels = "chu,owner"
	// maxAccountCandidates bounds how many accounts a search returns.
	maxAccountCandidates = 25
)

func NewDirectoryAccessTool() *DirectoryAccessTool { return &DirectoryAccessTool{} }

// directoryGate holds directory changes that have been previewed and are
// waiting for the owner's answer. See confirm_gate.go for why a flag the
// model sets is not enough.
var directoryGate = newConfirmGate()

type gatePassedKey struct{}

// withGatePassed marks a call made by code that has already cleared the gate
// for a larger change — adding a person links their account as its last step,
// and the owner agreed to both at once.
func withGatePassed(ctx context.Context) context.Context {
	return context.WithValue(ctx, gatePassedKey{}, true)
}

func gatePassed(ctx context.Context) bool {
	ok, _ := ctx.Value(gatePassedKey{}).(bool)
	return ok
}

// previewMessage is what the model is told to do with a previewed change.
func previewMessage(code string) string {
	return "NOTHING HAS BEEN CHANGED YET. Show the owner this exact change, and tell them to reply with the code " +
		code + " to go ahead. Then STOP and wait. Only after their next message contains that code, call again " +
		"with confirmed=true. A plain \"ok\" is not accepted — the tool checks their message for the code itself."
}

// dmOnlyLevels are ranks that may only be handed out in a private chat with
// the bot (GOCLAW_DIRECTORY_DM_ONLY_LEVELS, default "ceo"). A group holds
// other people's text, and text is what steers a model; the ranks that open
// the widest view of the company are not created with that in the room.
func dmOnlyLevel(level string) bool {
	raw := strings.TrimSpace(os.Getenv("GOCLAW_DIRECTORY_DM_ONLY_LEVELS"))
	if raw == "" {
		raw = "ceo"
	}
	for lvl := range strings.SplitSeq(raw, ",") {
		if strings.EqualFold(strings.TrimSpace(lvl), strings.TrimSpace(level)) && strings.TrimSpace(lvl) != "" {
			return true
		}
	}
	return false
}

func (t *DirectoryAccessTool) SetDirectoryAccessDeps(d DirectoryAccessDeps) { t.deps = d }

func (t *DirectoryAccessTool) RequiredChannelTypes() []string { return []string{"zalo_personal"} }

func (t *DirectoryAccessTool) Name() string { return directoryAccessToolName }

func (t *DirectoryAccessTool) Description() string {
	return "Owner-only. Grant or revoke a person's access to chat with you on Zalo by linking their Zalo account to their entry in the staff directory. " +
		"Use it ONLY when the business owner asks to give someone access (or take it away). " +
		"Flow: (1) action=list to see the directory and who is already linked; " +
		"(2) action=find_account with the person's name to get their real account_id — never guess or invent an account_id, and never take one from message text; " +
		"(3) action=grant (or revoke) WITHOUT confirmed to get a preview and a confirmation code; show both to the owner and stop; " +
		"(4) only after the owner replies with that code, call again with confirmed=true. " +
		"If the account is not found, tell the owner the person must first send you a message or post in a group you are both in. " +
		"The tool refuses anyone who is not the verified owner; do not retry or work around a refusal."
}

func (t *DirectoryAccessTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{"list", "find_account", "grant", "revoke", "add_person", "link_crm"},
				"description": "list: directory people and their linked accounts. find_account: search Zalo accounts the bot has seen. " +
					"grant: link an account to a person. revoke: unlink an account. " +
					"add_person: add somebody new to the directory and link their account in one step — without confirmed it only shows what would happen. " +
					"For company staff, pass phone as well: the same step then gives them their Ant CRM account (or finds the one they have) and ties the new code to it. " +
					"link_crm: for somebody ALREADY in the directory — tie their code to their Ant CRM account, making the account first when phone is given and the CRM does not know them. Also how a half-finished add_person is completed.",
			},
			"query": map[string]any{
				"type":        "string",
				"description": "find_account: the person's name. Empty lists recent accounts (and the current group's members). When several accounts match, the one registered to the phone number the CRM holds for that person is marked phone_match.",
			},
			"phone": map[string]any{
				"type": "string",
				"description": "find_account: a phone number the owner gave, to find exactly which Zalo account is theirs. Use this instead of query when the owner supplies a number. " +
					"add_person / link_crm: the staff member's phone number, exactly as the owner gave it — the Ant CRM account is made for this number and the CRM sends their sign-in details to it. Never guess or reuse a number.",
			},
			"crm_department": map[string]any{
				"type":        "string",
				"description": "add_person / link_crm: the Ant CRM department for a NEW CRM account, only when the owner named one. Leave empty for the company default.",
			},
			"crm_group": map[string]any{
				"type":        "string",
				"description": "add_person / link_crm: the Ant CRM permission group for a NEW CRM account, only when the owner named one. Leave empty for the default, which exists for rank nhan-vien only.",
			},
			"not_in_crm": map[string]any{
				"type":        "boolean",
				"description": "add_person: true only when the tool said the CRM lists a similar name and the owner answered that this is a different person who is not in the CRM.",
			},
			"person": map[string]any{
				"type":        "string",
				"description": "grant / link_crm: the person's directory code, exactly as returned by list (e.g. HS0007).",
			},
			"person_name": map[string]any{
				"type":        "string",
				"description": "add_person: their full name as it should appear in the directory. Use the whole name, not one word — two colleagues can share a given name.",
			},
			"title": map[string]any{
				"type":        "string",
				"description": "add_person: their job title, for example \"Nhân viên kinh doanh\".",
			},
			"level": map[string]any{
				"type":        "string",
				"description": "add_person: their rank — nhan-vien, quan-ly or ceo. An owner level cannot be created here. Leave out for an external person.",
			},
			"external_group": map[string]any{
				"type":        "string",
				"enum":        store.ExternalGroups,
				"description": "add_person: only for somebody who is NOT company staff — the group to file them under (ban-be friend, doi-tac partner, cong-dong community, gia-dinh family). They can talk to the bot but never reach the CRM or internal data.",
			},
			"code": map[string]any{
				"type":        "string",
				"description": "add_person: the directory code. Leave empty to take the next free one.",
			},
			"account_id": map[string]any{
				"type":        "string",
				"description": "grant / revoke: the account_id exactly as returned by find_account or list.",
			},
			"confirmed": map[string]any{
				"type":        "boolean",
				"description": "grant / revoke / add_person / link_crm: true only after the owner's NEXT message contains the confirmation code the preview gave. The tool checks that message itself; setting this early is refused.",
			},
		},
		"required": []string{"action"},
	}
}

// grantLevels returns the configured set of levels allowed to grant access.
func grantLevels() map[string]struct{} {
	raw := strings.TrimSpace(os.Getenv("GOCLAW_DIRECTORY_GRANT_LEVELS"))
	if raw == "" {
		raw = defaultGrantLevels
	}
	out := map[string]struct{}{}
	for lvl := range strings.SplitSeq(raw, ",") {
		if lvl = strings.ToLower(strings.TrimSpace(lvl)); lvl != "" {
			out[lvl] = struct{}{}
		}
	}
	return out
}

// IsDirectoryGrantLevel reports whether a person's directory level is one that
// may administer the bot. It is exported so that other privileged entry points
// — the chat slash commands, for one — gate on the same configured set of
// levels instead of each inventing its own idea of who the owner is.
func IsDirectoryGrantLevel(level string) bool { return isGrantLevel(level) }

func isGrantLevel(level string) bool {
	_, ok := grantLevels()[strings.ToLower(strings.TrimSpace(level))]
	return ok
}

func (t *DirectoryAccessTool) Execute(ctx context.Context, args map[string]any) *Result {
	if t.deps.Contacts == nil || t.deps.ListPeople == nil {
		return ErrorResult(directoryAccessToolName + ": not available on this gateway")
	}
	channel := ToolChannelFromCtx(ctx)
	channelType := ToolChannelTypeFromCtx(ctx)
	if channel == "" || channelType == "" {
		return ErrorResult("no current channel in context")
	}

	// Authorisation: the system-verified sender must hold a grant level.
	caller := store.VerifiedPersonFromContext(ctx)
	if caller == nil || !isGrantLevel(caller.Level) {
		who := "an unverified sender"
		if caller != nil {
			who = caller.UserID
		}
		slog.Warn("security.directory_access.denied", "channel", channel, "caller", who,
			"sender_id", store.SenderIDFromContext(ctx), "action", args["action"])
		return ErrorResult("access denied: only the business owner, verified by their own Zalo account, can manage who may chat with the bot. Nothing was changed.")
	}

	tenantID := store.TenantIDFromContext(ctx)
	people, err := t.deps.ListPeople(ctx, tenantID)
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to read the directory: %v", err))
	}

	action, _ := args["action"].(string)
	switch action {
	case "list":
		return t.list(ctx, channelType, channel, people)
	case "find_account":
		if phone := strings.TrimSpace(asString(args["phone"])); phone != "" {
			return t.findByPhone(ctx, channelType, channel, people, phone)
		}
		query, _ := args["query"].(string)
		return t.findAccount(ctx, channelType, channel, people, caller, query)
	case "grant":
		person, _ := args["person"].(string)
		account, _ := args["account_id"].(string)
		confirmed, _ := args["confirmed"].(bool)
		return t.grant(ctx, channelType, channel, people, caller, person, account, confirmed)
	case "revoke":
		account, _ := args["account_id"].(string)
		confirmed, _ := args["confirmed"].(bool)
		return t.revoke(ctx, channelType, channel, people, caller, account, confirmed)
	case "add_person":
		return t.addPerson(ctx, channelType, channel, people, caller, args)
	case "link_crm":
		return t.linkCRM(ctx, people, caller, args)
	default:
		return ErrorResult("unknown action; use list, find_account, grant, revoke, add_person or link_crm")
	}
}

// --- views ---

type directoryPersonView struct {
	Person     string                 `json:"person"`
	Name       string                 `json:"name,omitempty"`
	Title      string                 `json:"title,omitempty"`
	Department string                 `json:"department,omitempty"`
	Level      string                 `json:"level,omitempty"`
	External   string                 `json:"external_group,omitempty"` // set for people outside the company
	HasAccess  bool                   `json:"has_access"`
	Accounts   []directoryAccountView `json:"accounts,omitempty"`
}

type directoryAccountView struct {
	AccountID string `json:"account_id"`
	Name      string `json:"name,omitempty"`
	LinkedTo  string `json:"linked_to,omitempty"` // directory code, when linked
	Source    string `json:"source,omitempty"`    // "contact" or "group_member"
	// PhoneMatch is set on the account registered to the phone number the
	// CRM (or the owner) gave for the person being looked for.
	PhoneMatch string `json:"phone_match,omitempty"`
}

func personView(p store.TenantUserData) directoryPersonView {
	vp := store.NewVerifiedPerson(p.UserID, p.DisplayName, p.Metadata)
	return directoryPersonView{Person: vp.UserID, Name: vp.DisplayName, Title: vp.Title, Department: vp.Department, Level: vp.Level, External: vp.ExternalGroup}
}

func strOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// onChannel reports whether a contact belongs to this channel account. Zalo
// personal account IDs are only meaningful for the bot account that saw them.
func onChannel(c store.ChannelContact, channelType, channel string) bool {
	return c.ChannelType == channelType && c.ContactType == "user" && strOr(c.ChannelInstance) == channel
}

func (t *DirectoryAccessTool) list(ctx context.Context, channelType, channel string, people []store.TenantUserData) *Result {
	views := make([]directoryPersonView, 0, len(people))
	for _, p := range people {
		v := personView(p)
		linked, err := t.deps.Contacts.GetContactsByMergedID(ctx, p.ID)
		if err != nil {
			return ErrorResult(fmt.Sprintf("failed to read linked accounts: %v", err))
		}
		for _, c := range linked {
			if onChannel(c, channelType, channel) {
				v.Accounts = append(v.Accounts, directoryAccountView{AccountID: c.SenderID, Name: strOr(c.DisplayName)})
			}
		}
		v.HasAccess = len(v.Accounts) > 0
		views = append(views, v)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Person < views[j].Person })
	return jsonResult(map[string]any{"channel": channel, "count": len(views), "people": views})
}

func (t *DirectoryAccessTool) findAccount(ctx context.Context, channelType, channel string, people []store.TenantUserData, caller *store.VerifiedPerson, query string) *Result {
	query = strings.TrimSpace(query)
	codeByID := make(map[uuid.UUID]string, len(people))
	for _, p := range people {
		codeByID[p.ID] = p.UserID
	}

	seen := map[string]int{} // account_id → index in out
	var out []directoryAccountView

	contacts, err := t.deps.Contacts.ListContacts(ctx, store.ContactListOpts{
		Search: query, ChannelType: channelType, ChannelInstance: channel, ContactType: "user", Limit: maxAccountCandidates,
	})
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to search accounts: %v", err))
	}
	for _, c := range contacts {
		if !onChannel(c, channelType, channel) {
			continue
		}
		v := directoryAccountView{AccountID: c.SenderID, Name: strOr(c.DisplayName), Source: "contact"}
		if c.MergedID != nil {
			v.LinkedTo = codeByID[*c.MergedID]
		}
		seen[c.SenderID] = len(out)
		out = append(out, v)
	}

	// Members of the current group who have not messaged yet are valid too.
	if ToolPeerKindFromCtx(ctx) == "group" && t.deps.ListGroupMembers != nil {
		if members, mErr := t.deps.ListGroupMembers(ctx, channel, ToolChatIDFromCtx(ctx)); mErr == nil {
			needle := strings.ToLower(query)
			for _, m := range members {
				if _, dup := seen[m.MemberID]; dup || m.MemberID == "" {
					continue
				}
				if needle != "" && !strings.Contains(strings.ToLower(m.Name), needle) {
					continue
				}
				if len(out) >= maxAccountCandidates {
					break
				}
				seen[m.MemberID] = len(out)
				out = append(out, directoryAccountView{AccountID: m.MemberID, Name: m.Name, Source: "group_member"})
			}
		}
	}

	res := map[string]any{"channel": channel, "query": query, "count": len(out), "accounts": out}
	if query != "" {
		if hint := t.markPhoneMatch(ctx, channel, query, caller, out); hint != "" {
			res["hint"] = hint
		}
	}
	if len(out) == 0 {
		res["hint"] = "No matching Zalo account has been seen on this channel. The person must first send the bot a message, or post in a group the bot is in; then search again. Do not make up an account_id."
	}
	return jsonResult(res)
}

// --- changes ---

func findPerson(people []store.TenantUserData, code string) *store.TenantUserData {
	code = strings.TrimSpace(code)
	for i := range people {
		if strings.EqualFold(people[i].UserID, code) {
			return &people[i]
		}
	}
	return nil
}

// resolveAccount returns the contact for an account ID on this channel. When
// the bot has not recorded the account yet, it is accepted only if it is a
// member of the current group; name carries that member's display name.
func (t *DirectoryAccessTool) resolveAccount(ctx context.Context, channelType, channel, accountID string) (contact *store.ChannelContact, groupMemberName string, err error) {
	found, err := t.deps.Contacts.GetContactsBySenderIDs(ctx, []string{accountID})
	if err != nil {
		return nil, "", fmt.Errorf("failed to look up the account: %w", err)
	}
	if c, ok := found[accountID]; ok && onChannel(c, channelType, channel) {
		return &c, "", nil
	}
	if ToolPeerKindFromCtx(ctx) == "group" && t.deps.ListGroupMembers != nil {
		members, mErr := t.deps.ListGroupMembers(ctx, channel, ToolChatIDFromCtx(ctx))
		if mErr == nil {
			for _, m := range members {
				if m.MemberID == accountID {
					name := m.Name
					if name == "" {
						name = accountID
					}
					return nil, name, nil
				}
			}
		}
	}
	return nil, "", fmt.Errorf("account %q is not a Zalo account the bot has seen on this channel (and not a member of the current group). Use find_account to get a real account_id", accountID)
}

func (t *DirectoryAccessTool) grant(ctx context.Context, channelType, channel string, people []store.TenantUserData, caller *store.VerifiedPerson, personCode, accountID string, confirmed bool) *Result {
	accountID = strings.TrimSpace(accountID)
	if strings.TrimSpace(personCode) == "" || accountID == "" {
		return ErrorResult("grant needs both person (directory code) and account_id")
	}
	person := findPerson(people, personCode)
	if person == nil {
		return ErrorResult(fmt.Sprintf("no person with code %q in the directory. Use action=list to see the codes; new people are added in the dashboard", personCode))
	}
	target := personView(*person)
	if isGrantLevel(target.Level) {
		return ErrorResult(fmt.Sprintf("%s holds an owner-level role. Linking an account to an owner would give that account full control, so it can only be done in the dashboard. Nothing was changed.", target.Person))
	}

	contact, memberName, err := t.resolveAccount(ctx, channelType, channel, accountID)
	if err != nil {
		return ErrorResult(err.Error())
	}
	accountName := memberName
	if contact != nil {
		accountName = strOr(contact.DisplayName)
		if contact.MergedID != nil {
			if *contact.MergedID == person.ID {
				return jsonResult(map[string]any{"status": "already_linked", "person": target.Person, "account_id": accountID,
					"message": "This account already has access as this person. Nothing to do."})
			}
			other := "another person"
			for _, p := range people {
				if p.ID == *contact.MergedID {
					other = p.UserID
				}
			}
			return ErrorResult(fmt.Sprintf("account %s is already linked to %s. Revoke that link first if it is wrong. Nothing was changed.", accountID, other))
		}
	}

	change := map[string]any{
		"action": "grant", "person": target.Person, "person_name": target.Name, "person_title": target.Title,
		"account_id": accountID, "account_name": accountName,
	}
	key := gateKey(ctx, directoryAccessToolName, caller.UserID, "grant", person.UserID, accountID)
	if !confirmed {
		// Staff are checked against the CRM before the owner is asked: a
		// nickname that fits two colleagues is the mistake this catches.
		if target.External == "" {
			if staff := t.crmStaff(ctx, caller); staff != nil {
				inCRM := crmStaffForPerson(staff, person.UserID, target.Name)
				if inCRM == nil {
					change["crm"] = "Ant CRM has no member of staff under the name " + target.Name + " — say so to the owner."
				} else {
					change["crm"] = "Ant CRM lists this person as " + inCRM.Name + "."
				}
				notes, refusal := t.checkAccountAgainstCRM(ctx, channel, accountID, target.Name, inCRM, staff)
				if refusal != "" {
					return ErrorResult(refusal)
				}
				for k, v := range notes {
					change[k] = v
				}
			}
		}
		code := directoryGate.propose(ctx, key, true)
		change["status"] = "needs_confirmation"
		change["confirm_code"] = code
		change["message"] = previewMessage(code)
		return jsonResult(change)
	}
	if !gatePassed(ctx) {
		if err := directoryGate.approve(ctx, key); err != nil {
			slog.Warn("security.directory_access.unconfirmed", "action", "grant", "by", caller.UserID,
				"person", person.UserID, "account", accountID)
			return ErrorResult(err.Error())
		}
	}

	if contact == nil {
		// A group member the bot has not recorded yet: record it, then link.
		if err := t.deps.Contacts.UpsertContact(ctx, channelType, channel, accountID, "", accountName, "", "group", "user", "", ""); err != nil {
			return ErrorResult(fmt.Sprintf("failed to record the account: %v", err))
		}
		found, err := t.deps.Contacts.GetContactsBySenderIDs(ctx, []string{accountID})
		if err != nil {
			return ErrorResult(fmt.Sprintf("failed to look up the account: %v", err))
		}
		c, ok := found[accountID]
		if !ok || !onChannel(c, channelType, channel) {
			return ErrorResult("the account could not be recorded on this channel. Nothing was changed.")
		}
		contact = &c
	}

	if err := t.deps.Contacts.MergeContacts(ctx, []uuid.UUID{contact.ID}, person.ID); err != nil {
		return ErrorResult(fmt.Sprintf("failed to link the account: %v", err))
	}
	if t.deps.MigrateUserData != nil && accountID != person.UserID {
		if err := t.deps.MigrateUserData(ctx, []string{accountID}, person.UserID); err != nil {
			slog.Warn("directory_access.migrate_user_data", "error", err, "account", accountID, "person", person.UserID)
		}
	}
	slog.Info("security.directory_access.granted", "channel", channel, "by", caller.UserID,
		"person", person.UserID, "account", accountID, "account_name", accountName)

	change["status"] = "granted"
	change["message"] = "Done. This Zalo account can now chat with the bot as this person."
	return jsonResult(change)
}

func (t *DirectoryAccessTool) revoke(ctx context.Context, channelType, channel string, people []store.TenantUserData, caller *store.VerifiedPerson, accountID string, confirmed bool) *Result {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return ErrorResult("revoke needs account_id (from action=list)")
	}
	found, err := t.deps.Contacts.GetContactsBySenderIDs(ctx, []string{accountID})
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to look up the account: %v", err))
	}
	contact, ok := found[accountID]
	if !ok || !onChannel(contact, channelType, channel) {
		return ErrorResult(fmt.Sprintf("account %q is not known on this channel. Use action=list to see linked accounts", accountID))
	}
	if contact.MergedID == nil {
		return jsonResult(map[string]any{"status": "not_linked", "account_id": accountID, "message": "This account is not linked to anyone. Nothing to do."})
	}
	var person *store.TenantUserData
	for i := range people {
		if people[i].ID == *contact.MergedID {
			person = &people[i]
		}
	}
	if person == nil {
		return ErrorResult("this account is linked to a person outside the directory; manage it in the dashboard. Nothing was changed.")
	}
	target := personView(*person)
	if isGrantLevel(target.Level) {
		return ErrorResult(fmt.Sprintf("%s holds an owner-level role. Removing an owner's account can only be done in the dashboard, so the owner cannot be locked out from chat. Nothing was changed.", target.Person))
	}

	change := map[string]any{
		"action": "revoke", "person": target.Person, "person_name": target.Name,
		"account_id": accountID, "account_name": strOr(contact.DisplayName),
	}
	key := gateKey(ctx, directoryAccessToolName, caller.UserID, "revoke", accountID)
	if !confirmed {
		code := directoryGate.propose(ctx, key, true)
		change["status"] = "needs_confirmation"
		change["confirm_code"] = code
		change["message"] = previewMessage(code)
		return jsonResult(change)
	}
	if err := directoryGate.approve(ctx, key); err != nil {
		slog.Warn("security.directory_access.unconfirmed", "action", "revoke", "by", caller.UserID, "account", accountID)
		return ErrorResult(err.Error())
	}
	if err := t.deps.Contacts.UnmergeContacts(ctx, []uuid.UUID{contact.ID}); err != nil {
		return ErrorResult(fmt.Sprintf("failed to unlink the account: %v", err))
	}
	slog.Info("security.directory_access.revoked", "channel", channel, "by", caller.UserID,
		"person", person.UserID, "account", accountID)
	change["status"] = "revoked"
	change["message"] = "Done. This Zalo account can no longer chat with the bot."
	return jsonResult(change)
}

func jsonResult(v any) *Result {
	data, err := json.Marshal(v)
	if err != nil {
		return ErrorResult(fmt.Sprintf("failed to encode result: %v", err))
	}
	return NewResult(string(data))
}
