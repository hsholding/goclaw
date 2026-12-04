package fbsales

import (
	"context"
	"strings"
	"time"
)

// Daily report claims: "fbsales.daily.<date>.<page id>", so the 08:00 report
// goes out once a day per page even when the gateway restarts in between.
const (
	dailyPrefix = "fbsales.daily."
	dailyKeep   = 14 * 24 * time.Hour
)

func dailyKey(date, pageID string) string { return dailyPrefix + date + "." + pageID }

// ClaimDaily reserves the daily report of a page for a date ("2006-01-02").
// It is false when the report was already claimed.
func (s *Store) ClaimDaily(ctx context.Context, date, pageID string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := dailyKey(date, pageID)
	raw, err := s.kv.Get(ctx, k)
	if err != nil || raw != "" {
		return false, err
	}
	return true, s.kv.Set(ctx, k, now.UTC().Format(time.RFC3339))
}

// ReleaseDaily gives a claim back after the report could not be built or
// queued, so the next tick tries again.
func (s *Store) ReleaseDaily(ctx context.Context, date, pageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.kv.Delete(ctx, dailyKey(date, pageID))
}

// PruneDaily drops daily claims older than two weeks.
func (s *Store) PruneDaily(ctx context.Context, now time.Time) {
	all, err := s.kv.List(ctx)
	if err != nil {
		return
	}
	for k, raw := range all {
		if !strings.HasPrefix(k, dailyPrefix) {
			continue
		}
		if at, err := time.Parse(time.RFC3339, raw); err == nil && now.Sub(at) > dailyKeep {
			_ = s.kv.Delete(ctx, k)
		}
	}
}

// crmClaimFor is how long an unfinished Ant CRM entry blocks another try.
const crmClaimFor = 10 * time.Minute

// ClaimCRM reserves the Ant CRM entry of a customer. It is false when the
// customer was already entered, has no phone yet, or another entry started
// less than crmClaimFor ago. The conversation returned is the stored one.
func (s *Store) ClaimCRM(ctx context.Context, pageID, psid string, now time.Time) (*Conversation, bool, error) {
	var ok bool
	c, err := s.Update(ctx, pageID, psid, func(c *Conversation) error {
		if c.CRMCustomerID != "" || c.Phone == "" ||
			(!c.CRMClaimAt.IsZero() && now.Sub(c.CRMClaimAt) < crmClaimFor) {
			return nil
		}
		c.CRMClaimAt = now
		ok = true
		return nil
	})
	return c, ok, err
}
