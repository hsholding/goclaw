package fbsales

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// KV is the small key-value store conversations live in (system_configs,
// pinned to the master tenant, as the lead hand-out does).
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
	List(ctx context.Context) (map[string]string, error)
}

const keyPrefix = "fbsales.conv."

// keepFor is how long a finished or silent conversation is kept.
const keepFor = 30 * 24 * time.Hour

// Store keeps one record per customer, so a restart neither forgets who a
// person is talking to nor repeats a chase.
type Store struct {
	kv KV
	mu sync.Mutex // one writer at a time: webhook and scheduler share records
}

func NewStore(kv KV) *Store { return &Store{kv: kv} }

func key(pageID, psid string) string { return keyPrefix + pageID + "." + psid }

// Update loads a conversation (a new one if none), lets fn change it, and
// saves it. fn runs under the store's lock.
func (s *Store) Update(ctx context.Context, pageID, psid string, fn func(c *Conversation) error) (*Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &Conversation{PageID: pageID, PSID: psid, Source: "inbox"}
	raw, err := s.kv.Get(ctx, key(pageID, psid))
	if err != nil {
		return nil, err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), c); err != nil {
			return nil, err
		}
		c.fillName()
	}
	if err := fn(c); err != nil {
		return nil, err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return c, s.kv.Set(ctx, key(pageID, psid), string(b))
}

// Get returns a conversation, or nil when there is none.
func (s *Store) Get(ctx context.Context, pageID, psid string) (*Conversation, error) {
	raw, err := s.kv.Get(ctx, key(pageID, psid))
	if err != nil || raw == "" {
		return nil, err
	}
	c := &Conversation{}
	if err := json.Unmarshal([]byte(raw), c); err != nil {
		return nil, err
	}
	c.fillName()
	return c, nil
}

// List returns every conversation of a page, dropping ones that have been
// silent past keepFor.
func (s *Store) List(ctx context.Context, pageID string, now time.Time) ([]*Conversation, error) {
	all, err := s.kv.List(ctx)
	if err != nil {
		return nil, err
	}
	prefix := keyPrefix + pageID + "."
	var out []*Conversation
	var errs []error
	for k, raw := range all {
		if strings.HasPrefix(k, replyPrefix+pageID+".") {
			// Comment-reply claims: Meta's private-reply window is 7 days, so
			// older claims can go.
			if at, err := time.Parse(time.RFC3339, raw); err != nil || now.Sub(at) > replyKeep {
				_ = s.kv.Delete(ctx, k)
			}
			continue
		}
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		c := &Conversation{}
		if err := json.Unmarshal([]byte(raw), c); err != nil {
			errs = append(errs, err)
			continue
		}
		c.fillName()
		last := c.LastCustomerAt
		if c.LastBotAt.After(last) {
			last = c.LastBotAt
		}
		if now.Sub(last) > keepFor {
			_ = s.kv.Delete(ctx, k)
			continue
		}
		out = append(out, c)
	}
	return out, errors.Join(errs...)
}

// Private replies to comments. Meta lets the page write privately once per
// comment; the owner wants at most one per person per post a day. These
// claims are kept apart from conversations because the commenter's PSID is
// only known once the private reply has gone out.
const (
	replyPrefix = "fbsales.pr."
	replyKeep   = 8 * 24 * time.Hour
)

func commentKey(pageID, commentID string) string {
	return replyPrefix + pageID + ".c." + commentID
}

func personPostKey(pageID, userID, postID string) string {
	return replyPrefix + pageID + ".u." + userID + "." + postID
}

// ClaimComment reserves the private reply to a comment. It is false when the
// comment was already claimed, or when the same person (userID is the
// commenter's id as the feed reports it) was claimed on the same post less
// than `within` ago.
func (s *Store) ClaimComment(ctx context.Context, pageID, commentID, userID, postID string, now time.Time, within time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ck := commentKey(pageID, commentID)
	raw, err := s.kv.Get(ctx, ck)
	if err != nil {
		return false, err
	}
	if raw != "" {
		return false, nil
	}
	uk := ""
	if userID != "" && postID != "" {
		uk = personPostKey(pageID, userID, postID)
		prev, err := s.kv.Get(ctx, uk)
		if err != nil {
			return false, err
		}
		if at, err := time.Parse(time.RFC3339, prev); err == nil && now.Sub(at) < within {
			return false, nil
		}
	}
	stamp := now.UTC().Format(time.RFC3339)
	if err := s.kv.Set(ctx, ck, stamp); err != nil {
		return false, err
	}
	if uk != "" {
		if err := s.kv.Set(ctx, uk, stamp); err != nil {
			return false, err
		}
	}
	return true, nil
}

// CommentClaimed reports whether the page already took a comment.
func (s *Store) CommentClaimed(ctx context.Context, pageID, commentID string) (bool, error) {
	raw, err := s.kv.Get(ctx, commentKey(pageID, commentID))
	return raw != "", err
}

// HasReportedPhone reports whether any page's customer with this number
// (0xxxxxxxxx) has already been reported to the group.
func (s *Store) HasReportedPhone(ctx context.Context, phone string) (bool, error) {
	all, err := s.kv.List(ctx)
	if err != nil {
		return false, err
	}
	for k, raw := range all {
		if !strings.HasPrefix(k, keyPrefix) || !strings.Contains(raw, phone) {
			continue
		}
		var c Conversation
		if json.Unmarshal([]byte(raw), &c) == nil && c.Phone == phone && c.Reported {
			return true, nil
		}
	}
	return false, nil
}
