package antcrm

import "strings"

// Notice is one message to send to one person.
type Notice struct {
	// PersonCode is the HS code to address on Zalo.
	PersonCode string
	// PersonName is that person's name. The code addresses the message; the
	// name is what the confirmation back to the orderer says, because a line
	// reading "Đã báo: HS0011" tells the person who gave the order nothing
	// they can check.
	PersonName string
	// Role says why this person is being told, so the wording can differ
	// between "you have been given this" and "this was taken off you".
	Role NoticeRole
	// Customer is the customer the change was about.
	Customer Customer
	// By names who made the change, for the message.
	By string
	// Reason is what the person who made the change said about it. Passing
	// it on matters: "giao khách này cho Huy, khách hỏi gói vay 70%" carries
	// an instruction, and dropping it leaves the salesperson to guess.
	Reason string
}

// NoticeRole is why somebody is being told about a change.
type NoticeRole string

const (
	RoleReceived    NoticeRole = "received" // the customer is now theirs
	RoleLost        NoticeRole = "lost"     // the customer was taken off them
	RoleAddedCare   NoticeRole = "added_care"
	RoleRemovedCare NoticeRole = "removed_care"
	RoleEntered     NoticeRole = "entered" // their customer entered the CRM
	RoleExited      NoticeRole = "exited"  // their customer left the CRM
)

// Recipients decides who should hear about one change.
//
// Two rules do most of the work here, and both exist because of a way this
// can go wrong rather than a feature anybody asked for:
//
//   - The person who made the change is never told about it. When they
//     ordered it through the bot they are mid-conversation and have been
//     answered already, and telling them again would be a loop. When they
//     did it on the CRM screen they are looking at the result — a message
//     saying "Phạm Chí Thành vừa giao khách Anh Phong cho anh/chị", sent to
//     Phạm Chí Thành, reads as though the bot was not paying attention. They
//     still get the confirmation of who else was reached; that is the one
//     message they have a use for.
//   - Somebody with no person code cannot be reached, so they are skipped.
//     Ant CRM only fills that in for people linked to this bot; the rest do
//     not use it and should not be messaged by it.
//
// ownAPIKeyID is this gateway's own key. An event caused by a DIFFERENT bot
// key is treated like any human change: its orders did not come from here, so
// nobody here has been told about it yet.
func Recipients(ev *Envelope, ownAPIKeyID string) []Notice {
	if ev == nil {
		return nil
	}
	d := ev.Data
	by := actorLabel(d.Actor)
	skip := orderedBy(d.Actor, ownAPIKeyID)
	if skip == "" && d.Actor.Type == "user" {
		skip = d.Actor.PersonCode
	}

	var out []Notice
	add := func(p *Person, role NoticeRole) {
		if p == nil || p.PersonCode == "" {
			return
		}
		if skip != "" && strings.EqualFold(p.PersonCode, skip) {
			return
		}
		out = append(out, Notice{
			PersonCode: p.PersonCode,
			PersonName: strings.TrimSpace(p.FullName),
			Role:       role,
			Customer:   d.Customer,
			By:         by,
			Reason:     strings.TrimSpace(d.Reason),
		})
	}

	switch ev.Event {
	case EventAssigned:
		add(d.Sau, RoleReceived)
		// The person it was taken from has to know, or they go on believing
		// the customer is still theirs.
		add(d.Truoc, RoleLost)
	case EventCareChanged:
		switch d.Change {
		case "added":
			add(d.User, RoleAddedCare)
		case "removed":
			add(d.User, RoleRemovedCare)
		}
	case EventEntered:
		add(d.Customer.Assignee, RoleEntered)
	case EventExited:
		add(d.Customer.Assignee, RoleExited)
	case EventStatusChanged:
		// A stage change is the assignee's own doing more often than not, and
		// the rule above already drops them when it is. Telling them when
		// somebody else moved their customer is the useful half.
		add(d.Customer.Assignee, RoleEntered)
	}
	return out
}

// orderedBy returns the person code whose own order caused this change, or ""
// when the change did not come from this gateway.
//
// Matching is by API key id rather than by the key's display name: a name can
// be edited in the CRM's settings screen, and that edit would silently stop
// the match — after which the bot would start replying to its own work.
func orderedBy(a Actor, ownAPIKeyID string) string {
	if a.Type != "bot" || a.OnBehalfOf == nil {
		return ""
	}
	if ownAPIKeyID == "" || !strings.EqualFold(a.APIKeyID, ownAPIKeyID) {
		// Another bot's key. Nobody here gave that order.
		return ""
	}
	return a.OnBehalfOf.PersonCode
}

// actorLabel is how the person who made a change is named in a message.
func actorLabel(a Actor) string {
	if a.OnBehalfOf != nil && a.OnBehalfOf.FullName != "" {
		return a.OnBehalfOf.FullName
	}
	if a.Name != "" {
		return a.Name
	}
	switch a.Type {
	case "system":
		return "hệ thống"
	default:
		return ""
	}
}
