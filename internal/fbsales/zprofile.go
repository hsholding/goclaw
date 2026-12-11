package fbsales

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// zProfile is a Windows PC that watches the page inbox in a browser and
// sends each conversation it sees (owner, 11/12/2026). Its customers are kept
// in the same table as the bot's: merged into the bot's record when they are
// surely the same person, otherwise kept as their own record under a PSID
// that starts with ZPrefix.

// ZPrefix starts the key of a customer only zProfile knows. Such a record
// never had a Messenger message the bot saw, so it is never chased or
// written to (LastCustomerAt stays zero).
const ZPrefix = "zp_"

// Where the phone number came from.
const (
	PhoneFromCustomer = "khách để lại"
	PhoneFromZProfile = "zProfile tự lấy"
)

// What a zProfile delivery should tell the group.
const (
	ZReportPhone    = "phone"    // a number nobody reported yet
	ZReportLink     = "link"     // no number yet: staff write via Facebook
	ZReportReturned = "returned" // a reported customer wrote again after ZReturnAfter
)

// ZReturnAfter is how long a reported customer must have been quiet for a
// new message to count as "coming back".
const ZReturnAfter = 30 * 24 * time.Hour

// zMaybeWindow is how close the bot's and zProfile's times must be for a
// same-name customer to be flagged as possibly the same person.
const zMaybeWindow = 15 * time.Minute

// ZInput is one delivery from zProfile, already checked.
type ZInput struct {
	ThreadID   string
	ThreadLink string
	UID        string
	FBLink     string
	Name       string
	NameFB     string
	// Phone is normalised (0xxxxxxxxx) or "".
	Phone            string
	Carrier          string
	CustomerMessages []string
	PageLastMessage  string
	At               time.Time
}

// ZOutcome is what Ingest found and what the group should hear.
type ZOutcome struct {
	PageID string
	PSID   string
	// Merged is true when the delivery joined a customer the bot already had.
	Merged bool
	// Report is ZReportPhone, ZReportLink, ZReportReturned or "" (nothing).
	Report string
	// ReportedBefore is when this customer or number was reported, for
	// "returned" and for the "already reported" answer.
	ReportedBefore time.Time
	// MaybeSame names a bot customer with the same name who wrote at about
	// the same time: possibly the same person, not merged.
	MaybeSame string
	Conv      *Conversation
}

// ZPageID reads the page from a Business Suite link (asset_id), or "".
func ZPageID(threadLink string) string {
	u, err := url.Parse(strings.TrimSpace(threadLink))
	if err != nil {
		return ""
	}
	if id := u.Query().Get("asset_id"); fbUserIDRe.MatchString(id) {
		return id
	}
	return ""
}

// PhoneSourceOf says whether the customer wrote the number in their messages
// or zProfile found it some other way.
func PhoneSourceOf(phone string, customerMessages []string) string {
	for _, m := range customerMessages {
		if FindPhone(m) == phone {
			return PhoneFromCustomer
		}
	}
	return PhoneFromZProfile
}

// IsZOnly reports whether only zProfile knows this customer.
func (c *Conversation) IsZOnly() bool { return strings.HasPrefix(c.PSID, ZPrefix) }

// AnyPhone is the customer's number, given or found by zProfile.
func (c *Conversation) AnyPhone() string {
	if c.Phone != "" {
		return c.Phone
	}
	return c.ZPhone
}

// WasReported reports whether the group heard about this customer, and when
// (zero time for an old bot report made before the time was kept).
func (c *Conversation) WasReported() (bool, time.Time) {
	switch {
	case !c.ReportedAt.IsZero():
		return true, c.ReportedAt
	case c.Reported:
		return true, c.PhoneAt
	case !c.LinkReportedAt.IsZero():
		return true, c.LinkReportedAt
	}
	return false, time.Time{}
}

// IngestZProfile stores one zProfile delivery on the page and decides what
// the group should hear. It finds the customer by, in order: a record that
// zProfile already sent with this thread, the bot customer whose pasted
// Facebook link has this ID, the same phone number, and the same name whose
// conversation holds, word for word, the page's last message zProfile saw
// (the bot writes each chase for one customer, so the text identifies them).
// A same name at about the same time, without that, is only flagged
// (MaybeSame), never merged.
func (s *Store) IngestZProfile(ctx context.Context, pageID string, in ZInput, now time.Time) (*ZOutcome, error) {
	all, err := s.kv.List(ctx)
	if err != nil {
		return nil, err
	}
	prefix := keyPrefix + pageID + "."
	var byThread, byUID, byPhone, phoneReported *Conversation
	var sameName, sameText []*Conversation
	name := strings.ToLower(strings.TrimSpace(in.Name))
	pageLast := zNorm(in.PageLastMessage)
	for k, raw := range all {
		if !strings.HasPrefix(k, keyPrefix) {
			continue
		}
		c := &Conversation{}
		if json.Unmarshal([]byte(raw), c) != nil {
			continue
		}
		samePage := strings.HasPrefix(k, prefix)
		if in.Phone != "" && c.AnyPhone() == in.Phone {
			if c.Reported || !c.ReportedAt.IsZero() {
				phoneReported = c
			}
			if samePage && byPhone == nil {
				byPhone = c
			}
		}
		if !samePage {
			continue
		}
		switch {
		case in.ThreadID != "" && c.ZThreadID == in.ThreadID:
			byThread = c
		case in.ThreadID != "" && !c.IsZOnly() && c.FBUserID == in.ThreadID,
			in.UID != "" && !c.IsZOnly() && c.FBUserID == in.UID:
			byUID = c
		}
		if name != "" && !c.IsZOnly() && strings.ToLower(strings.TrimSpace(c.Name)) == name {
			switch {
			case saidByPage(c, pageLast):
				sameText = append(sameText, c)
			case near(c, in.At):
				sameName = append(sameName, c)
			}
		}
	}
	var byText *Conversation
	if len(sameText) == 1 {
		byText = sameText[0]
	}

	target := byThread
	if target == nil {
		target = byUID
	}
	if target == nil {
		target = byPhone
	}
	if target == nil {
		target = byText
	}
	out := &ZOutcome{PageID: pageID}
	psid := ZPrefix + in.ThreadID
	if target != nil {
		psid = target.PSID
		out.Merged = !target.IsZOnly()
	}
	if target == nil && len(sameName) == 1 {
		out.MaybeSame = sameName[0].PSID
	}
	// A zProfile-only record may later be matched to the bot's customer
	// (staff pasted the link, or the number turned up there): the bot's
	// record wins and the zProfile one is folded into it.
	var fold *Conversation
	if byThread != nil && byThread.IsZOnly() {
		if byUID != nil {
			fold, psid, out.Merged = byThread, byUID.PSID, true
		} else if byPhone != nil && !byPhone.IsZOnly() {
			fold, psid, out.Merged = byThread, byPhone.PSID, true
		} else if byText != nil {
			fold, psid, out.Merged = byThread, byText.PSID, true
		}
	}

	c, err := s.Update(ctx, pageID, psid, func(c *Conversation) error {
		if fold != nil {
			mergeZ(c, fold)
		}
		prevLast := c.ZLastMsgAt
		if prevLast.IsZero() {
			prevLast = c.LastCustomerAt
		}
		if c.PageID == "" {
			c.PageID = pageID
		}
		if c.Source == "" {
			c.Source = "zprofile"
		}
		if c.Name == "" {
			c.SetName(in.Name)
		}
		c.ZThreadID = in.ThreadID
		if in.ThreadLink != "" {
			c.ZThreadLink = in.ThreadLink
		}
		if in.UID != "" {
			c.ZUID = in.UID
		}
		if c.FBUserID == "" && in.UID != "" {
			c.FBUserID = in.UID
		}
		if c.FBLink == "" && in.ThreadLink != "" {
			if _, ok := ParseFBLink(in.ThreadLink); ok {
				c.FBLink = in.ThreadLink
			}
		}
		if in.FBLink != "" {
			c.ZProfileLink = in.FBLink
		}
		if c.ZFirstSeenAt.IsZero() {
			c.ZFirstSeenAt = now
		}
		c.ZSeenAt = now
		if in.At.After(c.ZLastMsgAt) {
			c.ZLastMsgAt = in.At
		}
		if c.IsZOnly() && c.FirstCustomerAt.IsZero() {
			c.FirstCustomerAt = in.At
		}
		if out.MaybeSame != "" {
			c.ZMaybeSame = out.MaybeSame
		}
		if len(in.CustomerMessages) > 0 {
			c.ZMessages = in.CustomerMessages
		}
		if in.PageLastMessage != "" {
			c.ZPageLast = in.PageLastMessage
		}
		if in.Phone != "" && c.AnyPhone() == "" {
			src := PhoneSourceOf(in.Phone, in.CustomerMessages)
			c.PhoneSource, c.Carrier = src, in.Carrier
			// A number the customer wrote stops the bot's chase, as when they
			// write it to the bot; one zProfile found itself does not.
			if src == PhoneFromCustomer || c.IsZOnly() {
				c.Phone, c.PhoneAt = in.Phone, now
			} else {
				c.ZPhone = in.Phone
			}
		}

		reported, at := c.WasReported()
		if phoneReported != nil && !reported {
			reported, at = phoneReported.WasReported()
			if at.IsZero() {
				at = phoneReported.PhoneAt
			}
		}
		out.ReportedBefore = at
		hasPhone := c.AnyPhone() != ""
		switch {
		case hasPhone && c.ReportedAt.IsZero() && !c.Reported && phoneReported == nil:
			out.Report = ZReportPhone
		case !hasPhone && !reported:
			out.Report = ZReportLink
		case reported && !prevLast.IsZero() && in.At.Sub(prevLast) >= ZReturnAfter &&
			(c.ReturnedAt.IsZero() || in.At.Sub(c.ReturnedAt) >= ZReturnAfter):
			out.Report = ZReportReturned
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if fold != nil {
		_ = s.kv.Delete(ctx, key(pageID, fold.PSID))
	}
	out.PSID, out.Conv = c.PSID, c
	return out, nil
}

// MarkZReported records that the group heard about the customer.
func (s *Store) MarkZReported(ctx context.Context, pageID, psid, kind string, now time.Time) error {
	_, err := s.Update(ctx, pageID, psid, func(c *Conversation) error {
		switch kind {
		case ZReportPhone:
			c.ReportedAt = now
			if c.Phone != "" {
				c.Reported = true
			}
		case ZReportLink:
			c.LinkReportedAt = now
		case ZReportReturned:
			c.ReturnedAt = now
		}
		return nil
	})
	return err
}

// zTextMin is the shortest page message that may identify a customer: a
// "Dạ" or "Vâng ạ" is said to everyone.
const zTextMin = 40

// zNorm folds a message for comparison: no Markdown stars, single spaces,
// lower case, at most 120 runes (the transcript keeps 300, zProfile may cut).
func zNorm(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(s, "*", "")), " "))
	s = strings.TrimSuffix(s, "…")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	return s
}

// saidByPage reports whether the bot or staff wrote this message to the
// customer, as far as the transcript remembers.
func saidByPage(c *Conversation, norm string) bool {
	if len([]rune(norm)) < zTextMin {
		return false
	}
	for _, line := range c.Transcript {
		text, ok := strings.CutPrefix(line, "Bot: ")
		if !ok {
			text, ok = strings.CutPrefix(line, "Nhân viên: ")
		}
		if !ok {
			continue
		}
		t := zNorm(text)
		n := min(len([]rune(t)), len([]rune(norm)))
		if n >= zTextMin && string([]rune(t)[:n]) == string([]rune(norm)[:n]) {
			return true
		}
	}
	return false
}

// near reports whether the bot saw the customer write about when zProfile
// says they did.
func near(c *Conversation, at time.Time) bool {
	for _, t := range []time.Time{c.FirstCustomerAt, c.LastCustomerAt} {
		if !t.IsZero() && t.Sub(at).Abs() <= zMaybeWindow {
			return true
		}
	}
	return false
}

// mergeZ copies what only the zProfile record knew into the bot's record.
func mergeZ(c, z *Conversation) {
	if c.ZFirstSeenAt.IsZero() || (!z.ZFirstSeenAt.IsZero() && z.ZFirstSeenAt.Before(c.ZFirstSeenAt)) {
		c.ZFirstSeenAt = z.ZFirstSeenAt
	}
	if c.LinkReportedAt.IsZero() {
		c.LinkReportedAt = z.LinkReportedAt
	}
	if c.ReportedAt.IsZero() && !z.ReportedAt.IsZero() {
		c.ReportedAt = z.ReportedAt
		c.Reported = c.Reported || c.Phone != ""
	}
	if c.AnyPhone() == "" && z.Phone != "" {
		c.PhoneSource, c.Carrier = z.PhoneSource, z.Carrier
		if z.PhoneSource == PhoneFromCustomer {
			c.Phone, c.PhoneAt = z.Phone, z.PhoneAt
		} else {
			c.ZPhone = z.Phone
		}
	}
}
