package fbsales

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
)

// CRMEntry enters a customer who left a phone number into Ant CRM (option B
// of 04/12/2026, off unless GOCLAW_FB_SALES_CRM=on). It runs beside the group
// report, never instead of it.
type CRMEntry struct {
	Client *antcrm.Client
	// Actor is the HS person code the CRM records as entering the customer.
	Actor string
	// Source is the CRM source category ("Facebook Messenger").
	Source string
	Zone   *time.Location
	Now    func() time.Time
}

// ErrNoCRMActor is returned when the entry is on but nobody is set to act.
var ErrNoCRMActor = errors.New("no acting person set for the Ant CRM entry")

func (e *CRMEntry) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Enter puts c's phone number into Ant CRM once and returns the customer's
// link. A customer already entered returns the link kept from then, without a
// call. "" with a nil error means there was nothing to do (no phone, or an
// entry already under way). c is updated with what was stored.
func (e *CRMEntry) Enter(ctx context.Context, s *Store, c *Conversation) (string, error) {
	if e == nil || e.Client == nil {
		return "", nil
	}
	if c.CRMCustomerID != "" {
		return c.CRMLink, nil
	}
	if strings.TrimSpace(e.Actor) == "" {
		return "", ErrNoCRMActor
	}
	now := e.now()
	stored, ok, err := s.ClaimCRM(ctx, c.PageID, c.PSID, now)
	if err != nil {
		return "", err
	}
	if !ok {
		if stored != nil && stored.CRMCustomerID != "" {
			c.CRMCustomerID, c.CRMLink, c.CRMEnteredAt = stored.CRMCustomerID, stored.CRMLink, stored.CRMEnteredAt
			return stored.CRMLink, nil
		}
		return "", nil
	}
	// The stored record is the latest (name, transcript, phone).
	conv := stored

	release := func() {
		_, _ = s.Update(ctx, conv.PageID, conv.PSID, func(x *Conversation) error {
			x.CRMClaimAt = time.Time{}
			return nil
		})
	}
	var prof *antcrm.Profile
	if p := (antcrm.Profile{Source: e.Source, Via: "text"}).Clean(now); !p.Empty() {
		prof = &p
	}
	res, err := e.Client.EnterByPhoneWithProfile(ctx, e.Actor, conv.Phone, strings.TrimSpace(conv.Name), "", prof)
	if err != nil {
		release()
		return "", fmt.Errorf("enter-by-phone: %w", err)
	}
	if res == nil || res.Customer == nil || res.Customer.ID == "" {
		release()
		return "", errors.New("enter-by-phone answered without a customer")
	}
	cust := res.Customer
	link := antcrm.CustomerLink(cust.ProfileURL, cust.ID)

	if _, err := s.Update(ctx, conv.PageID, conv.PSID, func(x *Conversation) error {
		x.CRMCustomerID, x.CRMLink, x.CRMEnteredAt, x.CRMClaimAt = cust.ID, link, now, time.Time{}
		return nil
	}); err != nil {
		// The CRM has the customer; a later capture would enter-by-phone
		// again, which finds the same customer — only the note may repeat.
		return link, fmt.Errorf("customer entered but not marked: %w", err)
	}
	c.CRMCustomerID, c.CRMLink, c.CRMEnteredAt = cust.ID, link, now

	if err := e.Client.AddNote(ctx, e.Actor, cust.ID, e.Note(conv), ""); err != nil {
		return link, fmt.Errorf("customer entered, note not filed: %w", err)
	}
	return link, nil
}

// Note is what is filed against the customer in Ant CRM.
func (e *CRMEntry) Note(c *Conversation) string {
	zone := e.Zone
	if zone == nil {
		zone = time.Local
	}
	var b strings.Builder
	b.WriteString("Khách từ fanpage Facebook (bot tư vấn nhập).")
	name := c.Name
	if name == "" {
		name = "(chưa rõ tên)"
	}
	fmt.Fprintf(&b, "\nTên Facebook: %s", name)
	src := SourceName(c)
	if ad := c.AdLabel(); ad != "" {
		src += " — " + ad
	}
	fmt.Fprintf(&b, "\nNguồn: %s", src)
	if !c.FirstCustomerAt.IsZero() {
		fmt.Fprintf(&b, "\nNhắn lần đầu: %s", c.FirstCustomerAt.In(zone).Format("15:04 02/01/2006"))
	}
	fmt.Fprintf(&b, "\nNgười tư vấn trên trang: %s", PersonaFor(c.PSID).Name)
	if len(c.Transcript) > 0 {
		b.WriteString("\n\nTrò chuyện gần nhất:")
		for _, l := range c.Transcript {
			b.WriteString("\n" + l)
		}
	}
	return b.String()
}
