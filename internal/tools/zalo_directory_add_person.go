package tools

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// codePattern is the shape of a directory code: letters then digits, e.g.
// HS0011. The code is the identity everything else keys on — the CRM mapping,
// the task list, every log line — so a malformed one is refused rather than
// tidied up.
var codePattern = regexp.MustCompile(`^[A-Z]{1,6}[0-9]{1,6}$`)

var codeParts = regexp.MustCompile(`^([A-Z]+)([0-9]+)$`)

// addPerson adds somebody to the directory, then links the Zalo account they
// talk to the bot from.
//
// This is the only action here that creates an identity rather than pointing
// at one, so it is the most dangerous thing this tool can do. Three guards
// carry most of the weight, and all three are in code:
//
//   - Owner-only, already enforced by Execute from the verified sender.
//   - It cannot create somebody at an owner level. Without that, this becomes
//     a way to mint a second owner and link an account to them — the very
//     thing `grant` already refuses.
//   - A name close to somebody already listed stops everything. Two people
//     here are both called Vỹ; picking the wrong one quietly is how the CRM
//     mapping went wrong earlier today.
//
// The linking half is not reimplemented: once the person exists, this calls
// `grant`, which already handles a member who is only known from a group,
// refuses an account linked to somebody else, and blocks escalation.
func (t *DirectoryAccessTool) addPerson(
	ctx context.Context, channelType, channel string,
	people []store.TenantUserData, caller *store.VerifiedPerson,
	args map[string]any,
) *Result {
	// Checked before anything else, so the refusal does not depend on what
	// else is or is not configured.
	if lvl := strings.ToLower(strings.TrimSpace(asString(args["level"]))); dmOnlyLevel(lvl) && ToolPeerKindFromCtx(ctx) == "group" {
		return ErrorResult(fmt.Sprintf(
			"rank %q can only be given in a private chat with the bot, not in a group. Ask the owner to message you directly. Nothing was changed.", lvl))
	}
	if t.deps.Tenants == nil {
		return ErrorResult("this gateway cannot add people to the directory; add them in the dashboard instead")
	}
	profiles, ok := t.deps.Tenants.(store.TenantUserProfileStore)
	if !ok {
		return ErrorResult("this gateway cannot set a person's rank; add them in the dashboard instead")
	}
	tenantID := store.TenantIDFromContext(ctx)
	dir := DirectoryPeople(people)

	name := strings.TrimSpace(asString(args["person_name"]))
	if name == "" {
		return ErrorResult("who is being added? give their full name")
	}
	if len(strings.Fields(name)) < 2 {
		// One word is not a name here. The directory already holds two people
		// who share a given name, and a one-word entry is precisely what made
		// them impossible to tell apart.
		return ErrorResult(fmt.Sprintf(
			"%q is only one word — use the full name, so this person can be told apart from colleagues who share it", name))
	}

	// Somebody outside the company is filed under a group and has no rank.
	external := strings.ToLower(strings.TrimSpace(asString(args["external_group"])))
	if external != "" && !slices.Contains(store.ExternalGroups, external) {
		return ErrorResult(fmt.Sprintf("%q is not a group for external people — use one of: %s",
			external, strings.Join(store.ExternalGroups, ", ")))
	}

	level := strings.ToLower(strings.TrimSpace(asString(args["level"])))
	switch {
	case external != "" && level != "":
		return ErrorResult("an external person has no company rank — leave level out, or leave external_group out if they are staff")
	case external != "":
		// no rank to check
	case level == "":
		return ErrorResult("what rank? use nhan-vien, quan-ly or ceo — or external_group if they are not company staff")
	case !store.ValidPersonLevel(level):
		return ErrorResult(fmt.Sprintf("%q is not a valid rank", level))
	case IsDirectoryGrantLevel(level):
		return ErrorResult("an owner-level person cannot be created from chat — that would be a way to mint a second owner. Do it in the dashboard.")
	}

	// Staff are named the way the CRM names them. A Zalo nickname ("Hoàng
	// Phú") is not what goes in the directory when the CRM knows the person
	// as "Hoàng Văn Phú" — two lists that spell one person two ways is how
	// people stop being matched across them.
	var staff []DirectoryCRMStaff
	var inCRM *DirectoryCRMStaff
	crmNote := ""
	if external == "" {
		if staff = t.crmStaff(ctx, caller); staff != nil {
			exact, partial := matchCRMStaff(staff, name)
			switch {
			case exact != nil:
				inCRM, name = exact, exact.Name
				crmNote = "Ant CRM lists this person as " + exact.Name + "."
			case asBool(args["not_in_crm"]) || len(partial) == 0:
				crmNote = "NOT in the Ant CRM staff list under this name — say so to the owner before they confirm."
			case len(partial) == 1:
				return ErrorResult(fmt.Sprintf(
					"Ant CRM lists this person as %q. Call again with person_name set to exactly that, so the directory and the CRM carry the same full name. "+
						"Only if the owner says this is somebody else who is not in the CRM, call again with not_in_crm=true. Nothing was changed.",
					partial[0].Name))
			default:
				return ErrorResult(fmt.Sprintf(
					"Ant CRM has several members of staff that %q could be: %s. Ask the owner which one, then use that full name. Nothing was changed.",
					name, crmStaffNames(partial)))
			}
			if inCRM != nil && inCRM.PersonCode != "" {
				if _, listed := FindPersonByCode(dir, strings.ToUpper(inCRM.PersonCode)); listed {
					return ErrorResult(fmt.Sprintf(
						"Ant CRM already ties %s to directory code %s, and that code is in the directory. Link their account with action=grant instead. Nothing was changed.",
						inCRM.Name, strings.ToUpper(inCRM.PersonCode)))
				}
			}
		}
	}

	if clash := similarPeople(dir, name); len(clash) > 0 {
		return ErrorResult(fmt.Sprintf(
			"the directory already has %s. Is this the same person? If so, link their account to that code with action=grant; if not, give a name that tells them apart. Do not call again with the same name: ask the owner which it is first. Nothing was changed.",
			personList(clash)))
	}

	title := strings.TrimSpace(asString(args["title"]))
	accountID := strings.TrimSpace(asString(args["account_id"]))

	// The CRM half: staff only. Somebody outside the company never gets
	// there, so a phone number given for them is refused rather than dropped.
	phone := strings.TrimSpace(asString(args["phone"]))
	crmDept := strings.TrimSpace(asString(args["crm_department"]))
	crmGroup := strings.TrimSpace(asString(args["crm_group"]))
	if external != "" && (phone != "" || crmDept != "" || crmGroup != "") {
		return ErrorResult("an external person gets no CRM account — leave phone, crm_department and crm_group out. Nothing was changed.")
	}
	crmKey := crmFingerprint(phone, crmDept, crmGroup)

	// A code the tool picks is promised to this person from the preview until
	// the answer: several people previewed in one message each get their own
	// code, and the one confirmed second still gets the code the owner was
	// shown. The pending change is therefore keyed without the code.
	autoKey := gateKey(ctx, directoryAccessToolName, caller.UserID,
		append([]string{"add_person", "", foldPersonName(name), level, external, title, accountID}, crmKey...)...)
	promised, promisedToOthers := directoryGate.reservation(autoKey)

	code := strings.ToUpper(strings.TrimSpace(asString(args["code"])))
	key := autoKey
	switch {
	case code == "" || code == promised:
		code = promised
		if _, taken := FindPersonByCode(dir, code); code == "" || taken {
			code = nextFreeCode(dir, promisedToOthers)
		}
	default:
		key = gateKey(ctx, directoryAccessToolName, caller.UserID,
			append([]string{"add_person", code, foldPersonName(name), level, external, title, accountID}, crmKey...)...)
	}
	if !codePattern.MatchString(code) {
		return ErrorResult(fmt.Sprintf("%q is not a valid code — letters then digits, like HS0011", code))
	}
	if _, taken := FindPersonByCode(dir, code); taken {
		return ErrorResult(fmt.Sprintf("code %s already belongs to somebody. Leave the code out to take the next free one.", code))
	}

	// Check the account before creating anybody, so a bad account id does not
	// leave a half-made person behind.
	accountName := ""
	if accountID != "" {
		contact, memberName, err := t.resolveAccount(ctx, channelType, channel, accountID)
		if err != nil {
			return ErrorResult(err.Error())
		}
		accountName = memberName
		if contact != nil {
			accountName = strOr(contact.DisplayName)
			if contact.MergedID != nil {
				return ErrorResult(fmt.Sprintf(
					"account %s is already linked to somebody in the directory. Revoke that link first if it really changed hands. Nothing was changed.", accountID))
			}
		}
	}

	var plan crmPlan
	if external == "" {
		var refusal string
		if plan, refusal = t.planCRM(ctx, staff, inCRM, code, level, phone, crmDept, crmGroup, false); refusal != "" {
			return ErrorResult(refusal)
		}
	}

	draft := map[string]any{
		"code": code, "name": name, "level": level,
	}
	if crmNote != "" {
		draft["crm"] = crmNote
	}
	if d := plan.describe(code); d != "" {
		draft["crm_account"] = d
	}
	if accountID != "" && staff != nil && !asBool(args["confirmed"]) {
		notes, refusal := t.checkAccountAgainstCRM(ctx, channel, accountID, name, inCRM, staff)
		if refusal != "" {
			return ErrorResult(refusal)
		}
		for k, v := range notes {
			draft[k] = v
		}
	}
	if external != "" {
		delete(draft, "level")
		draft["external_group"] = external
	}
	if title != "" {
		draft["title"] = title
	}
	if accountID != "" {
		draft["account_id"] = accountID
		draft["account_name"] = accountName
	}

	// Without confirmation this only reports what would happen. Creating a
	// person is not something to do on one reading of one sentence.
	if !asBool(args["confirmed"]) {
		confirmCode := directoryGate.propose(ctx, key, true)
		directoryGate.reserve(key, code)
		draft["status"] = "needs_confirmation"
		draft["confirm_code"] = confirmCode
		draft["message"] = previewMessage(confirmCode) +
			" Show all of it: the code, the full name, the rank (or, for an external person, the group), the Zalo account" +
			" and, when crm_account is there, what happens in Ant CRM."
		return jsonResult(draft)
	}
	if err := directoryGate.approve(ctx, key); err != nil {
		slog.Warn("security.directory_access.unconfirmed", "action", "add_person", "by", caller.UserID,
			"code", code, "level", level)
		return ErrorResult(err.Error())
	}

	created, err := t.deps.Tenants.CreateTenantUserReturning(ctx, tenantID, code, name, store.TenantRoleViewer)
	if err != nil {
		return ErrorResult("could not add them to the directory: " + err.Error())
	}

	attrs := map[string]string{store.PersonMetaLevel: level}
	if external != "" {
		attrs = map[string]string{store.PersonMetaExternal: external}
	}
	if title != "" {
		attrs[store.PersonMetaTitle] = title
	}
	meta, mErr := store.MergePersonAttributes(created.Metadata, attrs)
	if mErr == nil {
		_, mErr = profiles.SetTenantUserProfile(ctx, tenantID, created.ID, nil, meta)
	}
	draft["created"] = true
	delete(draft, "crm_account") // that was the plan; what happened is written below
	slog.Info("security.directory_access.person_added", "by", caller.UserID, "code", code, "level", level, "external", external)
	if mErr != nil {
		// They exist but without a rank, which means every later permission
		// check treats them as the narrowest possible person. Say so.
		draft["warning"] = "Added, but the rank and title were not saved: " + mErr.Error() +
			". Set them in the dashboard before relying on what this person may see."
		return jsonResult(draft)
	}

	if accountID == "" {
		draft["linked"] = false
		draft["message"] = fmt.Sprintf("%s was added. No Zalo account linked yet — use action=grant when they message.", code)
		t.applyCRM(ctx, caller, plan, code, name, draft)
		return jsonResult(draft)
	}

	// Reuse grant for the linking half: it already records an account only
	// known from a group, and refuses one that belongs to somebody else.
	refreshed, lErr := t.deps.ListPeople(ctx, tenantID)
	if lErr != nil {
		refreshed = append(people, *created)
	}
	linkRes := t.grant(withGatePassed(ctx), channelType, channel, refreshed, caller, code, accountID, true)
	if linkRes != nil && linkRes.IsError {
		// The person exists; only the link failed. Never undo the row — it
		// may already be on somebody's screen.
		draft["linked"] = false
		draft["warning"] = fmt.Sprintf("%s was added, but linking the Zalo account failed: %s. Link it with action=grant.",
			code, linkRes.ForLLM)
		if external == "" {
			t.applyCRM(ctx, caller, plan, code, name, draft)
		}
		return jsonResult(draft)
	}
	draft["linked"] = true
	if external != "" {
		draft["message"] = fmt.Sprintf("%s was added as an external person (%s) and their Zalo account is linked.", code, external)
		return jsonResult(draft)
	}
	draft["message"] = fmt.Sprintf("%s was added and their Zalo account is linked.", code)
	t.applyCRM(ctx, caller, plan, code, name, draft)
	if _, said := draft["crm_account"]; !said && draft["crm_warning"] == nil {
		draft["message"] = fmt.Sprintf("%s was added and their Zalo account is linked. Tell the owner to link %s to the CRM as well.", code, code)
	}
	return jsonResult(draft)
}

// nextFreeCode returns the lowest unused code following the prefix and width
// already in use, so a directory of HS0001..HS0010 yields HS0011. Codes
// promised to people still waiting for confirmation count as used.
func nextFreeCode(people []DirectoryPerson, promised []string) string {
	prefix, width, highest := "HS", 4, 0
	codes := make([]string, 0, len(people)+len(promised))
	for _, p := range people {
		codes = append(codes, p.Code)
	}
	codes = append(codes, promised...)
	for _, c := range codes {
		m := codeParts.FindStringSubmatch(strings.ToUpper(c))
		if m == nil {
			continue
		}
		prefix, width = m[1], len(m[2])
		if n, err := strconv.Atoi(m[2]); err == nil && n > highest {
			highest = n
		}
	}
	return fmt.Sprintf("%s%0*d", prefix, width, highest+1)
}

// similarPeople returns directory entries whose name shares all its words
// with the one being added, in either direction — "Vỹ" against "Vi Văn Vỹ",
// or the reverse.
//
// Deliberately broad: a false stop costs one question, a false pass costs a
// duplicate person that nobody notices until the numbers disagree.
func similarPeople(people []DirectoryPerson, name string) []DirectoryPerson {
	want := foldPersonName(name)
	if want == "" {
		return nil
	}
	var out []DirectoryPerson
	for _, p := range people {
		have := foldPersonName(p.Name)
		if have == "" {
			continue
		}
		if nameContainsWords(have, want) || nameContainsWords(want, have) {
			out = append(out, p)
		}
	}
	return out
}

func asBool(v any) bool {
	b, _ := v.(bool)
	return b
}
