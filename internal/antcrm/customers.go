package antcrm

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// CustomerURLPath is where a customer's profile lives in the CRM web app.
// Messages carry this link so a sale can open the record rather than retype
// what the bot said.
const CustomerURLPath = "/crm/%s/ho-so"

// CustomerLink is the link to put in a chat message for a customer.
//
// The CRM hands out a short one with every customer block (profileUrl,
// ending in the customer's number). That is the one to use: a link built
// here from the customer's id works too, but it is forty characters of
// identifier in the middle of a chat line, and it was what went out for as
// long as this side ignored the field. The long form is kept only for the
// places where the CRM sends no profileUrl at all.
func CustomerLink(profileURL, id string) string {
	u := strings.TrimSpace(profileURL)
	if strings.HasPrefix(u, "https://") && len(u) <= 200 && !strings.ContainsAny(u, " \t\n\r\"<>") {
		return u
	}
	if id == "" {
		return ""
	}
	return CustomerLinkBase + fmt.Sprintf(CustomerURLPath, id)
}

// CRMCustomer is one customer as the CRM returns it.
type CRMCustomer struct {
	ID              string     `json:"id"`
	FullName        string     `json:"fullName"`
	CRMName         *string    `json:"crmName"`
	Phone           string     `json:"phone"`
	PhoneNormalized string     `json:"phoneNormalized"`
	Source          *string    `json:"source"`
	InCRM           bool       `json:"inCrm"`
	CRMEnteredAt    *time.Time `json:"crmEnteredAt"`
	// CRMExitedAt and CRMExitReason are set on a customer who has been taken
	// OUT of the CRM. That is not a deletion: they are still in the address
	// book, the chat and the notes. Reading them is what stops the bot
	// answering "no such customer" about somebody who plainly exists.
	CRMExitedAt     *time.Time   `json:"crmExitedAt"`
	CRMExitReason   *string      `json:"crmExitReason"`
	CRMStatus       *Stage       `json:"crmStatus"`
	Nhom            *Category    `json:"nhom"`
	DuAn            *Category    `json:"duAn"`
	Assignee        *Person      `json:"assignee"`
	CungCham        []CareMember `json:"cungCham"`
	LastInboundAt   *time.Time   `json:"lastInboundAt"`
	LastOutboundAt  *time.Time   `json:"lastOutboundAt"`
	NextAppointment *time.Time   `json:"nextAppointmentAt"`
	// ProfileURL is the CRM's own short link to this customer.
	ProfileURL string `json:"profileUrl"`
	// CustomerNo is the customer's number, given when they first enter the
	// CRM and never reused. Nil for somebody who has never been in it.
	CustomerNo *int `json:"customerNo"`
	// Profile fields (§6.19): read to know which are still empty.
	ZaloGlobalID *string `json:"zaloGlobalId"`
	AvatarURL    *string `json:"avatarUrl"`
	Gender       *string `json:"gender"`
	BirthDate    *string `json:"birthDate"`
	BirthYear    *int    `json:"birthYear"`
	Province     *string `json:"province"`
	AddressLine  *string `json:"addressLine"`
}

// Name is what to call this customer in a reply.
func (c CRMCustomer) Name() string {
	if c.CRMName != nil && strings.TrimSpace(*c.CRMName) != "" {
		return Clean(*c.CRMName, maxNameLen)
	}
	return Clean(c.FullName, maxNameLen)
}

// CareMember is somebody sharing the care of a customer.
type CareMember struct {
	UserID     string `json:"userId"`
	FullName   string `json:"fullName"`
	Role       string `json:"role"` // primary | collaborator
	PersonCode string `json:"personCode"`
}

// Category is a group or a project.
type Category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CustomerPage is one page of a listing.
//
// The count lives under `pagination`, not at the top level. Reading it from
// the wrong place is silently wrong rather than broken: "how many customers
// does Thảo have" would answer zero while the list underneath showed twelve.
type CustomerPage struct {
	Items      []CRMCustomer `json:"items"`
	Pagination Pagination    `json:"pagination"`
	ActingUser *Person       `json:"actingUser"`
}

// Pagination is how many there are in total, and whether more follow.
type Pagination struct {
	Total   int  `json:"total"`
	Limit   int  `json:"limit"`
	Offset  int  `json:"offset"`
	HasMore bool `json:"hasMore"`
}

// CustomerQuery narrows a listing. Every field is optional.
type CustomerQuery struct {
	Search      string
	AssigneeID  string
	CRMStatusID string
	NhomID      string
	DuAnID      string
	Offset      int
	Limit       int
	// IncludeExited widens the search to customers who have left the CRM.
	// Off by default, matching the CRM: a normal listing is of live work.
	IncludeExited bool
}

func (q CustomerQuery) values() url.Values {
	v := url.Values{}
	set := func(k, s string) {
		if s = strings.TrimSpace(s); s != "" {
			v.Set(k, s)
		}
	}
	set("q", q.Search)
	set("assigneeId", q.AssigneeID)
	set("crmStatusId", q.CRMStatusID)
	set("nhomId", q.NhomID)
	set("duAnId", q.DuAnID)
	if q.IncludeExited {
		v.Set("includeExited", "true")
	}
	if q.Offset > 0 {
		v.Set("offset", strconv.Itoa(q.Offset))
	}
	limit := q.Limit
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	v.Set("limit", strconv.Itoa(limit))
	return v
}

// ListCustomers returns the customers the acting person may see. The CRM
// applies that person's own scope, so this never returns somebody else's
// customers just because the API key is powerful.
func (c *Client) ListCustomers(ctx context.Context, actingPerson string, q CustomerQuery) (*CustomerPage, error) {
	var page CustomerPage
	if err := c.do(ctx, http.MethodGet, "/crm/customers", actingPerson, q.values(), nil, &page); err != nil {
		return nil, err
	}
	return &page, nil
}

// GetCustomer returns one customer in full.
func (c *Client) GetCustomer(ctx context.Context, actingPerson, id string) (*CRMCustomer, error) {
	var out CRMCustomer
	if err := c.do(ctx, http.MethodGet, "/crm/customers/"+url.PathEscape(id), actingPerson, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Stages returns the sales pipeline. The bot turns what somebody said into a
// real stage id with this rather than guessing one.
func (c *Client) Stages(ctx context.Context) ([]Stage, error) {
	var out struct {
		Items []Stage `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/crm/stages", "", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// Categories returns the groups and projects an admin has defined.
func (c *Client) Categories(ctx context.Context) (nhom, duAn []Category, err error) {
	var out struct {
		Nhom []Category `json:"nhom"`
		DuAn []Category `json:"duAn"`
	}
	if err := c.do(ctx, http.MethodGet, "/crm/danh-muc", "", nil, nil, &out); err != nil {
		return nil, nil, err
	}
	return out.Nhom, out.DuAn, nil
}

// CRMUser is a member of staff as the CRM knows them.
type CRMUser struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	IsActive bool   `json:"isActive"`
}

// Users lists staff. Used to turn a name somebody said into a real user id —
// and to refuse when a name matches more than one of them.
func (c *Client) Users(ctx context.Context) ([]CRMUser, error) {
	var out struct {
		Items []CRMUser `json:"items"`
		Users []CRMUser `json:"users"`
	}
	v := url.Values{}
	v.Set("limit", "200")
	if err := c.do(ctx, http.MethodGet, "/users", "", v, nil, &out); err != nil {
		return nil, err
	}
	if len(out.Items) > 0 {
		return out.Items, nil
	}
	return out.Users, nil
}
