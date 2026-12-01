package antcrm

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Appointment statuses the CRM reports.
const (
	ApptScheduled = "scheduled"
	ApptOverdue   = "overdue"
	ApptDone      = "done"
	ApptCancelled = "cancelled"
	ApptNoShow    = "no_show"
)

// Appointment events the CRM sends.
const (
	EventApptCreated = "crm.appointment_created"
	EventApptChanged = "crm.appointment_changed"
)

// Appointment is one scheduled contact with a customer.
type Appointment struct {
	ID          string       `json:"id"`
	CustomerID  string       `json:"customerId"`
	At          time.Time    `json:"at"`
	Title       string       `json:"title"`
	Type        string       `json:"type"` // call | message | meeting | follow_up
	Status      string       `json:"status"`
	DurationMin int          `json:"durationMin"`
	Location    *string      `json:"location"`
	Note        *string      `json:"note"`
	Source      string       `json:"source"`
	Assignee    *Person      `json:"assignee"`
	Customer    ApptCustomer `json:"customer"`
	CreatedAt   time.Time    `json:"createdAt"`
}

// ApptCustomer is the slice of the customer carried with an appointment.
type ApptCustomer struct {
	ID       string  `json:"id"`
	FullName string  `json:"fullName"`
	CRMName  *string `json:"crmName"`
	Phone    string  `json:"phone"`
	// ProfileURL is the CRM's short link, when it sends one here.
	ProfileURL string `json:"profileUrl"`
}

// Name is what to call the customer in a reminder.
func (c ApptCustomer) Name() string {
	if c.CRMName != nil && strings.TrimSpace(*c.CRMName) != "" {
		return Clean(*c.CRMName, maxNameLen)
	}
	return Clean(c.FullName, maxNameLen)
}

// Open reports whether an appointment is still something to turn up to.
func (a Appointment) Open() bool {
	return a.Status == ApptScheduled || a.Status == ApptOverdue
}

// AppointmentQuery selects a window of appointments.
type AppointmentQuery struct {
	From, To   time.Time
	AssigneeID string // "me" means the acting person
	Status     string // comma separated; empty = scheduled,overdue
	Limit      int
}

// Appointments lists what is coming up, within the acting person's scope.
//
// The window is bounded by the CRM at 31 days, so a caller asking for more
// gets a refusal rather than a silently truncated answer.
func (c *Client) Appointments(ctx context.Context, actingPerson string, q AppointmentQuery) ([]Appointment, error) {
	v := url.Values{}
	if !q.From.IsZero() {
		v.Set("from", q.From.Format(time.RFC3339))
	}
	if !q.To.IsZero() {
		v.Set("to", q.To.Format(time.RFC3339))
	}
	if q.AssigneeID != "" {
		v.Set("assigneeId", q.AssigneeID)
	}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}

	var out struct {
		Items []Appointment `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/crm/lich-hen", actingPerson, v, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// CustomerAppointments lists one customer's appointments.
func (c *Client) CustomerAppointments(ctx context.Context, actingPerson, customerID string) ([]Appointment, error) {
	var out struct {
		Items []Appointment `json:"items"`
	}
	path := "/crm/customers/" + url.PathEscape(customerID) + "/lich-hen"
	if err := c.do(ctx, http.MethodGet, path, actingPerson, nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// apptEnvelope is the appointment half of a webhook delivery.
type apptEnvelope struct {
	Data struct {
		Change      string       `json:"change"` // rescheduled | done | cancelled | no_show | reopened | deleted
		Via         string       `json:"via"`    // "action_link" when the sale tapped the link in a Zalo message
		Appointment *Appointment `json:"appointment"`
		Truoc       *struct {
			At time.Time `json:"at"`
		} `json:"truoc"`
	} `json:"data"`
}

// ViaActionLink marks a change the salesperson made by tapping a link in the
// reminder the CRM sent them, rather than on the CRM screen. It is the signal
// that they are on their phone, in a chat, and can be asked how it went.
const ViaActionLink = "action_link"

// ParseAppointmentEvent reads the appointment-specific parts of a delivery.
func ParseAppointmentEvent(body []byte) (change, via string, appt *Appointment, wasAt *time.Time, err error) {
	var e apptEnvelope
	if err := jsonUnmarshal(body, &e); err != nil {
		return "", "", nil, nil, err
	}
	if e.Data.Truoc != nil && !e.Data.Truoc.At.IsZero() {
		t := e.Data.Truoc.At
		wasAt = &t
	}
	return e.Data.Change, e.Data.Via, e.Data.Appointment, wasAt, nil
}
