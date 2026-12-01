package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

var directoryCRMClient = sync.OnceValue(newAntCRMClient)

// directoryCRMStaff lists the CRM's active staff for the directory tool:
// full name and phone from the user list, plus the directory code the CRM
// already holds for each. Nil with no error when this gateway has no CRM.
func directoryCRMStaff(ctx context.Context, actingPerson string) ([]tools.DirectoryCRMStaff, error) {
	crm := directoryCRMClient()
	if crm == nil {
		return nil, nil
	}
	users, err := crm.Users(ctx)
	if err != nil {
		return nil, err
	}
	codes := map[string]string{}
	if linked, lErr := crm.AssignableTo(ctx, actingPerson); lErr != nil {
		// The names and phones still make the check worth doing.
		slog.Warn("directory crm staff: person codes unavailable", "error", lErr)
	} else {
		for _, p := range linked {
			if p.Linked && p.PersonCode != "" {
				codes[p.ID] = p.PersonCode
			}
		}
	}
	out := make([]tools.DirectoryCRMStaff, 0, len(users))
	for _, u := range users {
		if !u.IsActive || u.FullName == "" {
			continue
		}
		out = append(out, tools.DirectoryCRMStaff{
			ID:         u.ID,
			Name:       antcrm.Clean(u.FullName, 80),
			Phone:      u.Phone,
			PersonCode: codes[u.ID],
		})
	}
	return out, nil
}

// Where a member of staff added from chat goes in the CRM when the owner
// names neither. Both are names as the CRM shows them; unset means the owner
// is asked every time.
const (
	AntCRMStaffDepartmentEnv = "GOCLAW_ANTCRM_STAFF_DEPARTMENT"
	AntCRMStaffGroupEnv      = "GOCLAW_ANTCRM_STAFF_GROUP"
)

// directoryCRM is the directory tool's way into the CRM for adding staff.
type directoryCRM struct{ crm *antcrm.Client }

// newDirectoryCRM returns nil when this gateway has no CRM, which leaves the
// directory tool adding people to the directory only.
func newDirectoryCRM() tools.DirectoryCRM {
	crm := directoryCRMClient()
	if crm == nil {
		return nil
	}
	return directoryCRM{crm: crm}
}

func (d directoryCRM) Placement(ctx context.Context, department, group string, defaultGroupOK bool) (tools.CRMPlacement, error) {
	if department == "" {
		department = strings.TrimSpace(os.Getenv(AntCRMStaffDepartmentEnv))
	}
	if group == "" && defaultGroupOK {
		group = strings.TrimSpace(os.Getenv(AntCRMStaffGroupEnv))
	}
	depts, err := d.crm.Departments(ctx)
	if err != nil {
		return tools.CRMPlacement{}, crmStaffError("the CRM's departments could not be read", err)
	}
	groups, err := d.crm.PermissionGroups(ctx)
	if err != nil {
		return tools.CRMPlacement{}, crmStaffError("the CRM's permission groups could not be read", err)
	}
	do := make([]tools.CRMDepartmentOption, 0, len(depts))
	for _, x := range depts {
		do = append(do, tools.CRMDepartmentOption{ID: x.ID, Name: antcrm.Clean(x.Name, 80), Path: antcrm.Clean(x.Path, 160)})
	}
	gro := make([]tools.CRMGroupOption, 0, len(groups))
	for _, x := range groups {
		gro = append(gro, tools.CRMGroupOption{ID: x.ID, Name: antcrm.Clean(x.Name, 80), Assignable: x.Assignable})
	}
	return tools.MatchCRMPlacement(do, gro, department, group)
}

func (d directoryCRM) CreateStaff(ctx context.Context, actingPerson, phone, fullName string, at tools.CRMPlacement) (*tools.CRMNewStaff, error) {
	res, err := d.crm.CreateStaff(ctx, actingPerson, antcrm.NewStaff{
		Phone: phone, FullName: fullName, DepartmentID: at.DepartmentID, PermissionGroupID: at.GroupID,
	})
	if err != nil {
		return nil, crmStaffError("the CRM refused", err)
	}
	out := &tools.CRMNewStaff{
		UserID:   res.User.ID,
		Name:     antcrm.Clean(res.User.FullName, 80),
		Created:  res.Created,
		Active:   res.User.IsActive,
		ZaloName: antcrm.Clean(res.ZaloName, 80),
	}
	if res.User.Department != nil {
		out.Department = antcrm.Clean(res.User.Department.Name, 80)
	}
	if res.User.PermissionGroup != nil {
		out.Group = antcrm.Clean(res.User.PermissionGroup.Name, 80)
	}
	if m := res.LoginMessage; m != nil {
		out.LoginSent = m.Sent
		out.LoginUnderStrangers = m.Channel == "strangers"
		out.LoginSentToAdmin = m.FallbackSentToAdmin
	}
	if out.UserID == "" {
		return nil, errors.New("the CRM answered without saying which account it made")
	}
	return out, nil
}

func (d directoryCRM) Link(ctx context.Context, actingPerson, code, name, userID string) (string, error) {
	res, err := d.crm.LinkActor(ctx, actingPerson, code, name, userID, "Gửi từ Zalo theo lệnh của "+actingPerson)
	if err != nil {
		return "", crmStaffError("the CRM refused", err)
	}
	return res, nil
}

// crmStaffReasons says in plain words what the CRM's refusals mean for
// somebody adding staff. Anything not listed is passed on as the CRM put it.
var crmStaffReasons = map[string]string{
	"phone_no_zalo":        "that phone number has no Zalo account, so the CRM cannot send sign-in details and makes nobody",
	"invalid_phone":        "the CRM does not accept that as a phone number",
	"invalid_name":         "the CRM wants a full name of 2 to 100 characters",
	"phone_taken":          "that phone number is already an account in another organisation on the CRM",
	"zalo_taken":           "the Zalo account of that number is already tied to another member of staff in the CRM",
	"race":                 "two adds for the same number ran at once — try once more",
	"missing_grant":        "the person giving the order does not have the CRM's \"Thêm nhân viên\" permission",
	"inactive":             "the CRM account of the person giving the order is switched off",
	"group_not_assignable": "that permission group carries administrative rights and cannot be given through the bot",
	"department_not_found": "the CRM no longer has that department",
	"group_not_found":      "the CRM no longer has that permission group",
}

// crmStaffError turns a CRM refusal into one line for the model.
func crmStaffError(what string, err error) error {
	var ae *antcrm.APIError
	if !errors.As(err, &ae) {
		return fmt.Errorf("%s: the CRM could not be reached (%v)", what, err)
	}
	switch ae.Code {
	case antcrm.CodeForbiddenScope:
		return fmt.Errorf("%s: this bot's CRM key is not allowed to do that (forbidden_scope) — the owner grants it on the CRM's API settings screen", what)
	case antcrm.CodeActorNotLinked:
		return fmt.Errorf("%s: the person giving the order is not tied to a CRM account", what)
	case "nick_not_connected":
		return fmt.Errorf("%s: the Zalo account the CRM sends sign-in details from is offline, so nobody was made — try again once it is back", what)
	case "upstream_rejected":
		return fmt.Errorf("%s: Zalo did not answer when the CRM looked the number up, so nobody was made — try again in a minute", what)
	}
	if plain, ok := crmStaffReasons[antcrm.DetailReason(err)]; ok {
		return fmt.Errorf("%s: %s", what, plain)
	}
	return fmt.Errorf("%s: %s %s", what, ae.Code, antcrm.Clean(ae.Message, 200))
}
