package tools

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// DirectoryCRM is the part of the company CRM the directory tool writes to:
// giving a member of staff a CRM account, and tying their directory code to
// it so the bot can work in the CRM on their behalf.
//
// Every method that changes something takes actingPerson — the verified
// sender's directory code. The CRM checks that person's own permissions, so
// this cannot do more than they could on the CRM's screen.
type DirectoryCRM interface {
	// Placement turns the department and permission group the owner named
	// into the CRM's own. Empty names take the configured defaults; the
	// default group is only used when defaultGroupOK. The error is written
	// for the model and lists what can be chosen.
	Placement(ctx context.Context, department, group string, defaultGroupOK bool) (CRMPlacement, error)
	// CreateStaff adds a member of staff by phone number. Safe to repeat.
	CreateStaff(ctx context.Context, actingPerson, phone, fullName string, at CRMPlacement) (*CRMNewStaff, error)
	// Link ties a directory code to a CRM account. It returns one of the
	// CRMLink* values; the error is written for the model.
	Link(ctx context.Context, actingPerson, code, name, userID string) (string, error)
}

// CRMPlacement is where a new member of staff goes in the CRM.
type CRMPlacement struct {
	DepartmentID   string
	DepartmentPath string
	GroupID        string
	GroupName      string
}

// CRMNewStaff is what the CRM answered to an add.
type CRMNewStaff struct {
	UserID string
	Name   string
	// Created is false when the phone number already belonged to a member of
	// staff. Nothing about them was changed; Department and Group are what
	// they already have.
	Created    bool
	Active     bool
	Department string
	Group      string
	ZaloName   string
	// LoginSent reports whether the CRM's sign-in details reached them;
	// LoginUnderStrangers that the message sits under Zalo's "Người lạ".
	LoginSent           bool
	LoginUnderStrangers bool
	LoginSentToAdmin    bool
}

// What tying a code to a CRM account came to.
const (
	CRMLinkLinked         = "linked"
	CRMLinkAlreadyLinked  = "already_linked"
	CRMLinkPending        = "pending"
	CRMLinkRejectedBefore = "rejected_before"
)

// crmPlan is what a directory change will do on the CRM side. It is worked
// out for the preview and again at confirmation, from the same arguments.
type crmPlan struct {
	existing *DirectoryCRMStaff // tie the code to this account
	create   bool               // or make a new account by phone
	phone    string
	place    CRMPlacement
	note     string // why nothing will be done, when nothing will
}

func (p crmPlan) active() bool { return p.existing != nil || p.create }

// samePhone compares two phone numbers by their last nine digits, so
// 0938576031 and 84938576031 are one number.
func samePhone(a, b string) bool {
	a, b = phoneDigits(a), phoneDigits(b)
	if a == "" || b == "" {
		return false
	}
	return a[len(a)-9:] == b[len(b)-9:]
}

func crmStaffByPhone(staff []DirectoryCRMStaff, phone string) *DirectoryCRMStaff {
	for i := range staff {
		if samePhone(staff[i].Phone, phone) {
			return &staff[i]
		}
	}
	return nil
}

// crmFingerprint is the CRM half of a pending change's key, so a confirmation
// only releases the phone number, department and group that were shown.
func crmFingerprint(phone, department, group string) []string {
	if phone == "" && department == "" && group == "" {
		return nil
	}
	return []string{"crm", phoneDigits(phone), foldPersonName(department), foldPersonName(group)}
}

// planCRM decides what happens in the CRM for a member of staff.
//
// inCRM is who the directory name already is in the CRM, if anybody. A phone
// number is the only thing that may create an account, and a number the CRM
// already holds is never used to create a second one: with trustPhone the
// code is tied to that number's owner, without it the mismatch is refused.
func (t *DirectoryAccessTool) planCRM(
	ctx context.Context, staff []DirectoryCRMStaff, inCRM *DirectoryCRMStaff,
	code, level, phone, department, group string, trustPhone bool,
) (crmPlan, string) {
	if t.deps.CRM == nil || staff == nil {
		if phone != "" {
			return crmPlan{}, "the CRM is not reachable from this gateway right now, so no CRM account can be made. Leave phone out to add them to the directory only, or try again later. Nothing was changed."
		}
		return crmPlan{}, ""
	}
	if phone != "" && phoneDigits(phone) == "" {
		return crmPlan{}, fmt.Sprintf("%q is not a phone number. Nothing was changed.", phone)
	}
	if byPhone := crmStaffByPhone(staff, phone); byPhone != nil && byPhone != inCRM {
		if !trustPhone || inCRM != nil {
			return crmPlan{}, fmt.Sprintf(
				"that phone number belongs to %s in Ant CRM, who is not the person named here. Ask the owner which is right. Nothing was changed.", byPhone.Name)
		}
		inCRM = byPhone
	}
	if inCRM != nil {
		switch {
		case inCRM.ID == "":
			return crmPlan{note: "In Ant CRM already, but the CRM did not say which account — tie the code to it on the CRM's API settings screen."}, ""
		case phone != "" && inCRM.Phone != "" && !samePhone(inCRM.Phone, phone):
			return crmPlan{}, fmt.Sprintf(
				"Ant CRM has %s under a different phone number than the one given. Ask the owner which is right. Nothing was changed.", inCRM.Name)
		case inCRM.PersonCode != "" && !strings.EqualFold(inCRM.PersonCode, code):
			return crmPlan{note: fmt.Sprintf(
				"Ant CRM already ties %s to code %s. Tell the owner to fix that on the CRM's API settings screen — it is not changed from chat.",
				inCRM.Name, strings.ToUpper(inCRM.PersonCode))}, ""
		}
		return crmPlan{existing: inCRM}, ""
	}
	if phone == "" {
		return crmPlan{note: "No Ant CRM account will be made: give their phone number (phone) to make one and tie the code to it."}, ""
	}
	place, err := t.deps.CRM.Placement(ctx, department, group, level == "nhan-vien")
	if err != nil {
		return crmPlan{}, err.Error() + " Nothing was changed."
	}
	return crmPlan{create: true, phone: phone, place: place}, ""
}

// describe is the CRM half of a preview.
func (p crmPlan) describe(code string) string {
	switch {
	case p.existing != nil:
		return fmt.Sprintf(
			"WILL TIE %s to the existing Ant CRM account %s, so the bot can work in the CRM on their behalf with that account's permissions. Their CRM account itself is not changed.",
			code, p.existing.Name)
	case p.create:
		return fmt.Sprintf(
			"WILL CREATE an Ant CRM account for phone %s — department %s, permission group %s, ordinary member. The CRM sends their sign-in details to that number on Zalo. "+
				"Then %s is tied to the account, so the bot can work in the CRM on their behalf.",
			p.phone, p.place.DepartmentPath, p.place.GroupName, code)
	}
	return p.note
}

// applyCRM carries out the CRM half and writes what happened into out. It
// never undoes the directory change that came before it: a person who exists
// in one system and not yet the other is said out loud, and finished later
// with action=link_crm.
func (t *DirectoryAccessTool) applyCRM(ctx context.Context, caller *store.VerifiedPerson, p crmPlan, code, name string, out map[string]any) {
	if !p.active() {
		if p.note != "" {
			out["crm_account"] = p.note
		}
		return
	}
	retry := fmt.Sprintf(" The directory entry stays as it is. Tell the owner exactly this; to try again use action=link_crm with person=%s.", code)
	userID, crmName := "", name
	var lines []string
	if p.create {
		res, err := t.deps.CRM.CreateStaff(ctx, caller.UserID, p.phone, name, p.place)
		if err != nil {
			slog.Warn("directory_access.crm_create_failed", "by", caller.UserID, "code", code, "error", err)
			out["crm_warning"] = "The Ant CRM account was NOT made: " + err.Error() + "." + retry
			return
		}
		slog.Info("security.directory_access.crm_staff_added", "by", caller.UserID, "code", code, "created", res.Created)
		userID, crmName = res.UserID, res.Name
		switch {
		case !res.Created:
			line := fmt.Sprintf("That phone number already belonged to %s in Ant CRM (department %s, group %s) — nothing about their account was changed.",
				res.Name, orDash(res.Department), orDash(res.Group))
			if !res.Active {
				line += " Their CRM account is switched OFF; the owner has to switch it on in the CRM."
			}
			lines = append(lines, line)
		default:
			line := fmt.Sprintf("Ant CRM account made for %s (department %s, group %s).", res.Name, orDash(res.Department), orDash(res.Group))
			switch {
			case res.LoginSent && res.LoginUnderStrangers:
				line += " Their sign-in details were sent on Zalo and sit under \"Người lạ\" — tell them to look there."
			case res.LoginSent:
				line += " Their sign-in details were sent to them on Zalo."
			case res.LoginSentToAdmin:
				line += " Their sign-in details did NOT reach them; the CRM sent a copy to the administrator instead."
			default:
				line += " Their sign-in details did NOT reach them — the owner has to press \"Gửi lại thông tin đăng nhập\" on the CRM's staff screen."
			}
			if res.ZaloName != "" {
				line += " Zalo name of that number: " + res.ZaloName + "."
			}
			lines = append(lines, line)
		}
	} else {
		userID, crmName = p.existing.ID, p.existing.Name
	}

	link, err := t.deps.CRM.Link(ctx, caller.UserID, code, name, userID)
	if err != nil {
		slog.Warn("directory_access.crm_link_failed", "by", caller.UserID, "code", code, "error", err)
		out["crm_account"] = strings.Join(lines, " ")
		out["crm_warning"] = fmt.Sprintf("%s was NOT tied to the Ant CRM account of %s: %s.%s", code, crmName, err.Error(), retry)
		return
	}
	slog.Info("security.directory_access.crm_linked", "by", caller.UserID, "code", code, "result", link)
	switch link {
	case CRMLinkLinked, CRMLinkAlreadyLinked:
		lines = append(lines, fmt.Sprintf("%s is tied to the Ant CRM account of %s — the bot can work in the CRM for them now.", code, crmName))
	case CRMLinkRejectedBefore:
		lines = append(lines, fmt.Sprintf(
			"%s is NOT tied to %s: the owner turned this exact link down earlier in the CRM. To change that they add it by hand on the CRM's API settings screen.", code, crmName))
	default:
		lines = append(lines, fmt.Sprintf(
			"%s → %s is waiting for ONE more step that only the owner can do: open Ant CRM, Cài đặt → API cho bot → Người thay mặt, and press Duyệt. Until then the bot cannot work in the CRM for them. Say this plainly.",
			code, crmName))
	}
	out["crm_link"] = link
	out["crm_account"] = strings.Join(lines, " ")
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// linkCRM gives somebody who is already in the directory their place in the
// CRM: it ties their code to the CRM account they have, or — given a phone
// number the CRM does not know — makes the account first.
//
// It is also how a half-finished add is completed: the directory entry was
// made, the CRM did not answer, and nothing is retried behind anybody's back.
func (t *DirectoryAccessTool) linkCRM(
	ctx context.Context, people []store.TenantUserData, caller *store.VerifiedPerson, args map[string]any,
) *Result {
	if t.deps.CRM == nil {
		return ErrorResult("this gateway is not connected to a CRM")
	}
	code := strings.ToUpper(strings.TrimSpace(asString(args["person"])))
	if code == "" {
		return ErrorResult("who? give their directory code in person, exactly as action=list returns it")
	}
	var row *store.TenantUserData
	for i := range people {
		if strings.EqualFold(strings.TrimSpace(people[i].UserID), code) {
			row = &people[i]
			break
		}
	}
	if row == nil {
		return ErrorResult(fmt.Sprintf("nobody in the directory has code %s. Use action=list.", code))
	}
	person := store.NewVerifiedPerson(code, row.DisplayName, row.Metadata)
	switch {
	case person.ExternalGroup != "":
		return ErrorResult(fmt.Sprintf("%s is an external person (%s). People outside the company never reach the CRM. Nothing was changed.", code, person.ExternalGroup))
	case isGrantLevel(person.Level):
		return ErrorResult("an owner-level person is tied to the CRM on the CRM's own settings screen, not from chat. Nothing was changed.")
	}
	name := person.DisplayName

	staff := t.crmStaff(ctx, caller)
	if staff == nil {
		return ErrorResult("the CRM did not answer, so nothing can be checked or changed right now. Try again in a moment.")
	}
	for i := range staff {
		if staff[i].PersonCode != "" && strings.EqualFold(staff[i].PersonCode, code) {
			return jsonResult(map[string]any{
				"status":  "already_linked",
				"message": fmt.Sprintf("%s is already tied to the Ant CRM account of %s. Nothing to do.", code, staff[i].Name),
			})
		}
	}

	phone := strings.TrimSpace(asString(args["phone"]))
	department := strings.TrimSpace(asString(args["crm_department"]))
	group := strings.TrimSpace(asString(args["crm_group"]))

	exact, partial := matchCRMStaff(staff, name)
	if exact == nil && phone == "" && len(partial) > 0 {
		return ErrorResult(fmt.Sprintf(
			"the directory calls %s %q; Ant CRM has no account under exactly that name, but has: %s. Ask the owner whether one of them is this person and for their phone number, then call again with phone. Nothing was changed.",
			code, name, crmStaffNames(partial)))
	}
	plan, refusal := t.planCRM(ctx, staff, exact, code, person.Level, phone, department, group, true)
	if refusal != "" {
		return ErrorResult(refusal)
	}
	if !plan.active() {
		return ErrorResult(plan.note + " Nothing was changed.")
	}

	out := map[string]any{"code": code, "name": name, "crm_account": plan.describe(code)}
	if plan.existing != nil && foldPersonName(plan.existing.Name) != foldPersonName(name) {
		out["name_differs"] = fmt.Sprintf("The directory says %q, Ant CRM says %q — matched by phone number. Point this out.", name, plan.existing.Name)
	}
	key := gateKey(ctx, directoryAccessToolName, caller.UserID,
		append([]string{"link_crm", code}, crmFingerprint(phone, department, group)...)...)
	if !asBool(args["confirmed"]) {
		confirmCode := directoryGate.propose(ctx, key, true)
		out["status"] = "needs_confirmation"
		out["confirm_code"] = confirmCode
		out["message"] = previewMessage(confirmCode)
		return jsonResult(out)
	}
	if err := directoryGate.approve(ctx, key); err != nil {
		slog.Warn("security.directory_access.unconfirmed", "action", "link_crm", "by", caller.UserID, "code", code)
		return ErrorResult(err.Error())
	}
	delete(out, "crm_account")
	t.applyCRM(ctx, caller, plan, code, name, out)
	out["status"] = "done"
	return jsonResult(out)
}

// CRMDepartmentOption is a CRM department a new member of staff can go into.
type CRMDepartmentOption struct{ ID, Name, Path string }

// CRMGroupOption is a CRM permission group. Assignable is the CRM's verdict
// on whether it may be handed out through the API at all.
type CRMGroupOption struct {
	ID, Name   string
	Assignable bool
}

// MatchCRMPlacement finds the department and permission group the owner
// named among those the CRM has. Nothing is guessed: a name that fits none,
// or more than one, is an error listing what can be chosen — a wrong group is
// wrong permissions, and a wrong department opens somebody else's customers.
func MatchCRMPlacement(depts []CRMDepartmentOption, groups []CRMGroupOption, department, group string) (CRMPlacement, error) {
	var place CRMPlacement

	paths := make([]string, 0, len(depts))
	var deptHits []CRMDepartmentOption
	want := foldPersonName(department)
	for _, d := range depts {
		paths = append(paths, d.Path)
		if want != "" && (foldPersonName(d.Path) == want || foldPersonName(d.Name) == want) {
			deptHits = append(deptHits, d)
		}
	}
	switch {
	case want == "":
		return place, fmt.Errorf("which Ant CRM department do they go in? Ask the owner, then pass crm_department. The CRM has: %s.", strings.Join(paths, "; "))
	case len(deptHits) == 0:
		return place, fmt.Errorf("Ant CRM has no department called %q. It has: %s. Ask the owner which.", department, strings.Join(paths, "; "))
	case len(deptHits) > 1:
		return place, fmt.Errorf("Ant CRM has more than one department called %q. Ask the owner which, and pass its full path: %s.", department, strings.Join(paths, "; "))
	}
	place.DepartmentID, place.DepartmentPath = deptHits[0].ID, deptHits[0].Path

	var open []string
	var groupHit *CRMGroupOption
	want = foldPersonName(group)
	for i, g := range groups {
		if g.Assignable {
			open = append(open, g.Name)
		}
		if want != "" && foldPersonName(g.Name) == want && groupHit == nil {
			groupHit = &groups[i]
		}
	}
	switch {
	case want == "":
		return place, fmt.Errorf("which Ant CRM permission group do they get? Ask the owner, then pass crm_group. It can be one of: %s.", strings.Join(open, ", "))
	case groupHit == nil:
		return place, fmt.Errorf("Ant CRM has no permission group called %q. It can be one of: %s. Ask the owner which.", group, strings.Join(open, ", "))
	case !groupHit.Assignable:
		return place, fmt.Errorf("permission group %q carries administrative rights and cannot be given from chat — the owner sets it on the CRM's staff screen. From chat it can be one of: %s.", groupHit.Name, strings.Join(open, ", "))
	}
	place.GroupID, place.GroupName = groupHit.ID, groupHit.Name
	return place, nil
}
