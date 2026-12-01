package antcrm

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// WriteResult is what every write endpoint answers with.
//
// Changed is the field that makes a retry safe: a command that changed
// nothing writes no log and sends no webhook, so the bot can resend after a
// dropped connection without telling anybody twice.
type WriteResult struct {
	Changed  bool         `json:"changed"`
	Result   string       `json:"result"` // enter/enter-by-phone only
	Customer *CRMCustomer `json:"customer"`
	// Profile and Warnings answer a write that carried a profile (§6.19).
	Profile  *ProfileResult `json:"profile,omitempty"`
	Warnings []Warning      `json:"warnings,omitempty"`
	// ProfileError is set when the profile was refused as malformed and the
	// write went through without it.
	ProfileError string `json:"-"`
}

// SetStage moves a customer to another step of the sales pipeline.
//
// This writes crmStatusId — the sales step a person decides — not statusId,
// which the CRM computes from Zalo activity and overwrites. Writing the wrong
// one looks like it worked and then silently reverts.
func (c *Client) SetStage(ctx context.Context, actingPerson, customerID, stageID string) (*WriteResult, error) {
	body := map[string]any{"crmStatusId": nilIfEmpty(stageID)}
	return c.write(ctx, http.MethodPatch, "/crm/customers/"+url.PathEscape(customerID)+"/crm-status", actingPerson, body)
}

// Assign hands a customer to another salesperson. previousOwner decides what
// happens to the one who had it: "cocare" keeps them on as a joint carer,
// "remove" takes them off.
func (c *Client) Assign(ctx context.Context, actingPerson, customerID, assigneeID, reason, previousOwner string) (*WriteResult, error) {
	body := map[string]any{"assigneeId": assigneeID}
	if reason != "" {
		body["reason"] = reason
	}
	if previousOwner != "" {
		body["previousOwner"] = previousOwner
	}
	return c.write(ctx, http.MethodPatch, "/crm/customers/"+url.PathEscape(customerID)+"/assignee", actingPerson, body)
}

// AddCarer puts another salesperson alongside the one looking after a customer.
func (c *Client) AddCarer(ctx context.Context, actingPerson, customerID, userID string) (*WriteResult, error) {
	return c.write(ctx, http.MethodPost, "/crm/customers/"+url.PathEscape(customerID)+"/cung-cham",
		actingPerson, map[string]any{"userId": userID})
}

// RemoveCarer takes a joint carer off a customer.
func (c *Client) RemoveCarer(ctx context.Context, actingPerson, customerID, userID string) (*WriteResult, error) {
	path := "/crm/customers/" + url.PathEscape(customerID) + "/cung-cham/" + url.PathEscape(userID)
	return c.write(ctx, http.MethodDelete, path, actingPerson, nil)
}

// Enter brings a customer into the CRM.
func (c *Client) Enter(ctx context.Context, actingPerson, customerID, stageID string) (*WriteResult, error) {
	body := map[string]any{}
	if stageID != "" {
		body["crmStatusId"] = stageID
	}
	return c.write(ctx, http.MethodPost, "/crm/customers/"+url.PathEscape(customerID)+"/enter", actingPerson, body)
}

// EnterByPhone brings a customer in by phone number, creating them if the
// number is new.
//
// A number matching more than one customer comes back as a conflict carrying
// the candidates, so the bot can ask which one rather than pick.
func (c *Client) EnterByPhone(ctx context.Context, actingPerson, phone, fullName, stageID string) (*WriteResult, error) {
	body := map[string]any{"phone": phone}
	if fullName != "" {
		body["fullName"] = fullName
	}
	if stageID != "" {
		body["crmStatusId"] = stageID
	}
	return c.write(ctx, http.MethodPost, "/crm/customers/enter-by-phone", actingPerson, body)
}

// Exit takes a customer out of the CRM. The record stays; only its place in
// the pipeline ends.
func (c *Client) Exit(ctx context.Context, actingPerson, customerID, reason, note string) (*WriteResult, error) {
	body := map[string]any{"lyDo": reason}
	if note != "" {
		body["ghiChu"] = note
	}
	return c.write(ctx, http.MethodPost, "/crm/customers/"+url.PathEscape(customerID)+"/exit", actingPerson, body)
}

// AddNote files what a salesperson said against the customer's record, so it
// is visible to everybody who opens the CRM rather than living only in the
// bot's memory.
// appointmentID is optional; when given, the note is filed against that
// meeting rather than loose on the customer, so opening the appointment shows
// what happened at it.
func (c *Client) AddNote(ctx context.Context, actingPerson, customerID, text, appointmentID string) error {
	body := map[string]any{"noiDung": text}
	if appointmentID != "" {
		body["lichHenId"] = appointmentID
	}
	return c.doOnce(ctx, http.MethodPost, "/crm/customers/"+url.PathEscape(customerID)+"/ghi-chu",
		actingPerson, nil, body, nil, true)
}

// ScheduleAppointment books a callback. at must carry a timezone, or the CRM
// cannot know which 3pm was meant.
func (c *Client) ScheduleAppointment(ctx context.Context, actingPerson, customerID string, at time.Time, title, apptType string, durationMin int, note string) (*Appointment, error) {
	body := map[string]any{"at": at.Format(time.RFC3339)}
	if title != "" {
		body["title"] = title
	}
	if apptType != "" {
		body["type"] = apptType
	}
	if durationMin > 0 {
		body["durationMin"] = durationMin
	}
	if note != "" {
		body["note"] = note
	}
	var out struct {
		Appointment *Appointment `json:"appointment"`
	}
	path := "/crm/customers/" + url.PathEscape(customerID) + "/lich-hen"
	if err := c.doOnce(ctx, http.MethodPost, path, actingPerson, nil, body, &out, true); err != nil {
		return nil, err
	}
	return out.Appointment, nil
}

// UpdateAppointment moves an appointment, or closes it off.
func (c *Client) UpdateAppointment(ctx context.Context, actingPerson, apptID string, at *time.Time, status, note string) (*Appointment, error) {
	body := map[string]any{}
	if at != nil {
		body["at"] = at.Format(time.RFC3339)
	}
	if status != "" {
		body["status"] = status
	}
	if note != "" {
		body["note"] = note
	}
	var out struct {
		Appointment *Appointment `json:"appointment"`
	}
	if err := c.do(ctx, http.MethodPatch, "/crm/lich-hen/"+url.PathEscape(apptID), actingPerson, nil, body, &out); err != nil {
		return nil, err
	}
	return out.Appointment, nil
}

func (c *Client) write(ctx context.Context, method, path, actingPerson string, body any) (*WriteResult, error) {
	var out WriteResult
	if err := c.do(ctx, method, path, actingPerson, nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Candidates returns the customers a phone number matched, when the CRM
// refused because more than one did. The bot asks which, rather than picking.
func Candidates(err error) []ApptCustomer {
	var ae *APIError
	if !asAPIError(err, &ae) || ae.Details == nil {
		return nil
	}
	raw, ok := ae.Details["candidates"].([]any)
	if !ok {
		return nil
	}
	out := make([]ApptCustomer, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		c := ApptCustomer{}
		if s, ok := m["id"].(string); ok {
			c.ID = s
		}
		if s, ok := m["fullName"].(string); ok {
			c.FullName = s
		}
		if s, ok := m["phone"].(string); ok {
			c.Phone = s
		}
		out = append(out, c)
	}
	return out
}
