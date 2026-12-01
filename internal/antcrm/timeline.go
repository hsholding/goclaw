package antcrm

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TimelineEntry is one line of a customer's history in the CRM: a note, a
// stage change, an appointment, a hand-over, or something a sync did.
//
// The lead follow-up reads it to answer one question — has the salesperson
// done anything with this customer since it was handed to them — so the
// fields kept are the ones that say WHO did WHAT and WHEN.
type TimelineEntry struct {
	ID         string    `json:"id"`
	OccurredAt time.Time `json:"occurredAt"`
	// Type is the CRM's own word: "ghi-chu" (a note), "lich-hen" (an
	// appointment), "ban-giao" (a hand-over), "su-kien" (anything else,
	// including stage changes).
	Type string `json:"type"`
	// ActorType is "user" for a person on the CRM screen, "bot" for an API
	// key (OnBehalfOf then names the person who gave the order), "system"
	// for syncs and automations.
	ActorType  string         `json:"actorType"`
	Actor      *TimelineActor `json:"actor"`
	OnBehalfOf *TimelineActor `json:"onBehalfOf"`
	Summary    string         `json:"summary"`
	Detail     *string        `json:"detail"`
}

// TimelineActor is who did something.
type TimelineActor struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
}

// By reports whether the entry was made by the given CRM user — on the CRM
// screen, or through a bot on their behalf. A system entry is nobody's.
//
// The CRM names the person behind a bot entry in two ways: a stage change
// or hand-over carries them in onBehalfOf (actor null), but a note filed
// through the bot carries them in actor (onBehalfOf null) — seen on
// 2026-11-26. Reading only onBehalfOf made every note a salesperson asked
// the bot to file count as nobody's: the lead follow-up nudged people who
// had in fact written their update.
func (e TimelineEntry) By(userID string) bool {
	if userID == "" {
		return false
	}
	switch e.ActorType {
	case "user":
		return e.Actor != nil && e.Actor.UserID == userID
	case "bot":
		if e.OnBehalfOf != nil {
			return e.OnBehalfOf.UserID == userID
		}
		return e.Actor != nil && e.Actor.UserID == userID
	}
	return false
}

// DetailText is the entry's detail, or "".
func (e TimelineEntry) DetailText() string {
	if e.Detail == nil {
		return ""
	}
	return strings.TrimSpace(*e.Detail)
}

// Timeline returns a customer's most recent history, newest first, as the
// acting person may see it.
func (c *Client) Timeline(ctx context.Context, actingPerson, customerID string, limit int) ([]TimelineEntry, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	v := url.Values{}
	v.Set("limit", strconv.Itoa(limit))
	var out struct {
		Items []TimelineEntry `json:"items"`
	}
	path := "/crm/customers/" + url.PathEscape(customerID) + "/dong-thoi-gian"
	if err := c.do(ctx, http.MethodGet, path, actingPerson, v, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// StaffMember is somebody on the CRM's department tree.
type StaffMember struct {
	UserID   string `json:"userId"`
	FullName string `json:"fullName"`
	// PersonCode is set only for people Ant CRM has linked to this bot.
	PersonCode string `json:"personCode"`
	IsActive   *bool  `json:"isActive"`
}

// Active reports whether the person still works here. The heads and deputies
// of a department arrive without the flag; they count as active.
func (m StaffMember) Active() bool { return m.IsActive == nil || *m.IsActive }

// Staff lists everybody on the department tree, each once.
//
// It is the one read that gives, for every member of staff, both the CRM
// user id a hand-over needs and the HS code the bot reaches them by.
func (c *Client) Staff(ctx context.Context) ([]StaffMember, error) {
	var out struct {
		Items []struct {
			Head     *StaffMember  `json:"head"`
			Deputies []StaffMember `json:"deputies"`
			Members  []StaffMember `json:"members"`
		} `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/crm/phong-ban", "", nil, nil, &out); err != nil {
		return nil, err
	}
	seen := map[string]int{}
	var staff []StaffMember
	add := func(m StaffMember) {
		if m.UserID == "" {
			return
		}
		if i, ok := seen[m.UserID]; ok {
			// The same person can be head of one department and member of
			// another; keep whatever the fuller record says.
			if staff[i].PersonCode == "" {
				staff[i].PersonCode = m.PersonCode
			}
			if m.IsActive != nil {
				staff[i].IsActive = m.IsActive
			}
			return
		}
		seen[m.UserID] = len(staff)
		staff = append(staff, m)
	}
	for _, d := range out.Items {
		if d.Head != nil {
			add(*d.Head)
		}
		for _, m := range d.Deputies {
			add(m)
		}
		for _, m := range d.Members {
			add(m)
		}
	}
	return staff, nil
}
