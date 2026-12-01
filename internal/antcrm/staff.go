package antcrm

import (
	"context"
	"errors"
	"net/http"
)

// Scopes for adding a member of staff from chat.
const (
	// ScopeUsersWrite creates a member of staff by phone number.
	ScopeUsersWrite = "users:write"
	// ScopeActorsPropose sends a link between a directory code and a CRM
	// account for the owner to approve. Without approval it grants nothing.
	ScopeActorsPropose = "actors:propose"
	// ScopeActorsLink is what lets that link take effect without the owner
	// opening the CRM settings screen. Asked for on 2026-11-23; until the CRM
	// has it, a link stays a proposal.
	ScopeActorsLink = "actors:link"
)

// PermissionGroup is a set of CRM permissions a member of staff can be given.
// Assignable is the CRM's own verdict on whether an API key may hand it out:
// a group that can edit staff, groups, departments, settings or webhooks is
// not, because whoever holds it can promote themselves.
type PermissionGroup struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Assignable   bool     `json:"assignable"`
	AdminModules []string `json:"adminModules"`
}

// PermissionGroups lists the permission groups in use.
func (c *Client) PermissionGroups(ctx context.Context) ([]PermissionGroup, error) {
	var out struct {
		Items []PermissionGroup `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/crm/nhom-quyen", "", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// NewStaff is everything the CRM accepts when a member of staff is added.
// There is deliberately no role, department role or password here: the CRM
// refuses the first two, and makes and sends the password itself, so this
// gateway never holds one.
type NewStaff struct {
	Phone             string `json:"phone"`
	FullName          string `json:"fullName"`
	DepartmentID      string `json:"departmentId"`
	PermissionGroupID string `json:"permissionGroupId"`
}

// StaffUser is a member of staff as the CRM returns them after an add.
type StaffUser struct {
	ID         string `json:"id"`
	FullName   string `json:"fullName"`
	Phone      string `json:"phone"`
	IsActive   bool   `json:"isActive"`
	Role       string `json:"role"`
	Department *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"department"`
	PermissionGroup *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"permissionGroup"`
}

// LoginMessage says whether the CRM's sign-in details reached the new person.
type LoginMessage struct {
	Sent                bool   `json:"sent"`
	Channel             string `json:"channel"` // "strangers": it sits under Zalo's "Người lạ"
	FallbackSentToAdmin bool   `json:"fallbackSentToAdmin"`
	Error               string `json:"error"`
}

// StaffResult is the answer to an add. Created false means the phone number
// already belonged to a member of staff: nothing about them was changed, and
// User shows what they have, which may differ from what was asked for.
type StaffResult struct {
	Created      bool          `json:"created"`
	User         StaffUser     `json:"user"`
	ZaloName     string        `json:"zaloName"`
	LoginMessage *LoginMessage `json:"loginMessage"`
}

// CreateStaff adds a member of staff by phone number, on behalf of
// actingPerson, who needs the CRM's "add staff" permission. Calling it again
// with the same number is safe: the CRM returns the person it already has.
func (c *Client) CreateStaff(ctx context.Context, actingPerson string, in NewStaff) (*StaffResult, error) {
	var out StaffResult
	if err := c.do(ctx, http.MethodPost, "/crm/nhan-su", actingPerson, nil, in, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Results of sending a link between a directory code and a CRM account.
const (
	LinkLinked         = "linked"          // in effect now
	LinkAlreadyLinked  = "already_linked"  // was already in effect
	LinkPending        = "pending"         // waiting for the owner to approve it in the CRM
	LinkRejectedBefore = "rejected_before" // the owner turned this exact link down earlier
)

// LinkActor ties a directory code to a CRM account for this API key, so the
// gateway can act in the CRM on that person's behalf.
//
// Whether it takes effect at once is the CRM's decision, not this call's: a
// key trusted to link gets LinkLinked, any other gets LinkPending and the
// owner approves it on the CRM's settings screen. actingPerson is who asked.
func (c *Client) LinkActor(ctx context.Context, actingPerson, personCode, displayName, userID, note string) (string, error) {
	body := map[string]any{"items": []map[string]any{{
		"personCode":  personCode,
		"displayName": displayName,
		"candidates":  []map[string]any{{"userId": userID, "score": 100}},
		"note":        note,
	}}}
	var out struct {
		Items []struct {
			PersonCode string   `json:"personCode"`
			Result     string   `json:"result"`
			Reason     string   `json:"reason"`
			Dropped    []string `json:"dropped"`
		} `json:"items"`
	}
	if err := c.do(ctx, http.MethodPut, "/actor-proposals", actingPerson, nil, body, &out); err != nil {
		return "", err
	}
	if len(out.Items) != 1 {
		return "", errors.New("antcrm: the CRM did not say what happened to the link")
	}
	it := out.Items[0]
	switch it.Result {
	case LinkLinked, LinkAlreadyLinked, LinkRejectedBefore:
		return it.Result, nil
	case "created", "updated", "unchanged":
		if len(it.Dropped) > 0 {
			// The one account offered was not accepted, so what is waiting
			// for approval is a link to nobody.
			return "", errors.New("antcrm: the CRM does not accept that account for a link (not in this organisation, or no longer active)")
		}
		return LinkPending, nil
	default:
		reason := it.Reason
		if reason == "" {
			reason = it.Result
		}
		return "", errors.New("antcrm: the CRM refused the link: " + Clean(reason, 200))
	}
}
