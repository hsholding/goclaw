package antcrm

import (
	"encoding/json"
	"time"
)

// Event names Ant CRM sends for the customer module.
const (
	EventEntered       = "crm.entered"
	EventExited        = "crm.exited"
	EventAssigned      = "crm.assigned"
	EventStatusChanged = "crm.status_changed"
	EventCareChanged   = "crm.care_changed"
)

// Person is one side of a change: who had the customer, who has it now.
//
// PersonCode is the HS code the gateway needs in order to reach somebody on
// Zalo. Ant CRM holds the mapping, so a person it has not linked to this bot
// arrives without one — and cannot be messaged. That is the right outcome:
// somebody who does not use the bot should not be messaged by it.
type Person struct {
	UserID     string `json:"userId"`
	FullName   string `json:"fullName"`
	PersonCode string `json:"personCode,omitempty"`
}

// UnmarshalJSON accepts a person's name, and their user id, under either key.
//
// Ant CRM sends "fullName" in truoc/sau/assignee but "name" inside
// actor.onBehalfOf. Reading only one of them is a silent failure: the field
// comes back empty, the code falls through to a fallback, and the
// salesperson is told "API: GoClaw Khởi Tâm vừa giao cho anh/chị" instead of
// the name of the colleague who actually assigned the customer.
//
// The same goes for the id: webhooks say "userId", but the customer block of
// the read and write API says "id". Read as "userId" only, every customer
// looked unassigned — the lead follow-up closed all five of its first
// numbers as "moved to somebody else" within ten minutes of going live.
func (p *Person) UnmarshalJSON(data []byte) error {
	var raw struct {
		UserID     string `json:"userId"`
		ID         string `json:"id"`
		FullName   string `json:"fullName"`
		Name       string `json:"name"`
		PersonCode string `json:"personCode"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.UserID, p.PersonCode = raw.UserID, raw.PersonCode
	if p.UserID == "" {
		p.UserID = raw.ID
	}
	p.FullName = raw.FullName
	if p.FullName == "" {
		p.FullName = raw.Name
	}
	return nil
}

// Actor is who caused the change. When a bot made the change on somebody's
// behalf, OnBehalfOf names the person who gave the order.
type Actor struct {
	Type     string `json:"type"` // user | bot | system
	UserID   string `json:"userId"`
	Name     string `json:"name"`
	APIKeyID string `json:"apiKeyId"`
	// PersonCode is filled when a PERSON made the change and Ant CRM has
	// them linked to this bot, so the change can be confirmed back to them.
	PersonCode string  `json:"personCode"`
	OnBehalfOf *Person `json:"onBehalfOf"`
}

// Batch groups the events of one bulk operation. Changing fifty customers
// sends fifty events sharing an id, so they can be answered with one message
// instead of fifty.
type Batch struct {
	ID   string `json:"id"`
	Size int    `json:"size"`
}

// Customer is the slice of the customer block this package needs. The full
// block is kept as raw JSON for anything downstream.
type Customer struct {
	ID       string `json:"id"`
	FullName string `json:"fullName"`
	CRMName  string `json:"crmName"`
	// Phone lets somebody act on a notice without opening anything first.
	Phone    string  `json:"phone"`
	Assignee *Person `json:"assignee"`
	// ProfileURL is the CRM's own short link to this customer.
	ProfileURL string `json:"profileUrl"`
}

// Name is what to call the customer in a message.
func (c Customer) Name() string {
	if c.CRMName != "" {
		return Clean(c.CRMName, maxNameLen)
	}
	return Clean(c.FullName, maxNameLen)
}

// Envelope is one webhook delivery.
type Envelope struct {
	Event string `json:"event"`
	Data  Data   `json:"data"`
}

// Data is the body of an event.
type Data struct {
	OccurredAt time.Time `json:"occurredAt"`
	Batch      *Batch    `json:"batch"`
	Actor      Actor     `json:"actor"`
	Customer   Customer  `json:"customer"`

	// crm.assigned
	Truoc *Person `json:"truoc"`
	Sau   *Person `json:"sau"`
	// crm.status_changed carries {id, name} on the same two keys, so they are
	// parsed separately rather than squeezed into Person.
	Reason string `json:"reason"`

	// crm.entered
	Reentered bool   `json:"reentered"`
	Via       string `json:"via"`

	// crm.care_changed
	Change string  `json:"change"` // added | removed
	User   *Person `json:"user"`
}

// StatusChange is the before/after of crm.status_changed.
type StatusChange struct {
	Truoc *Stage `json:"truoc"`
	Sau   *Stage `json:"sau"`
}

// Stage is one step of the sales pipeline.
type Stage struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ParseEnvelope reads a delivery body.
func ParseEnvelope(body []byte) (*Envelope, error) {
	var e Envelope
	if err := json.Unmarshal(body, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// ParseStatusChange reads the two stage fields of crm.status_changed, which
// share key names with the person fields of crm.assigned.
func ParseStatusChange(body []byte) (*StatusChange, error) {
	var wrapper struct {
		Data StatusChange `json:"data"`
	}
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, err
	}
	return &wrapper.Data, nil
}

// jsonUnmarshal is a tiny indirection so the appointment parser does not need
// its own encoding/json import.
func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
