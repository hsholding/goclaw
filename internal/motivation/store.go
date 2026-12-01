// Package motivation holds the "tạo động lực" feature: in the group chats the
// owner has switched it on for, the bot greets the group in the morning,
// speaks up when the chat has gone quiet, and answers somebody who sounds
// discouraged even though they did not address it.
//
// It is off everywhere until the owner turns it on for a group. Nothing in
// this package talks to a chat by itself: it decides WHETHER and WHO, and
// hands the wording to the agent.
package motivation

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// ConfigKey is where the per-group switch is kept in the system config
// store. One JSON object, so turning a group on needs no schema of its own.
const ConfigKey = "motivation.groups"

// KV is the slice of the system config store this package needs.
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// Group is one chat the feature is switched on for.
type Group struct {
	Channel string    `json:"channel"`
	ChatID  string    `json:"chat_id"`
	Name    string    `json:"name,omitempty"`
	By      string    `json:"by,omitempty"` // who switched it on
	Since   time.Time `json:"since"`
}

// Store remembers which groups the feature is on for. Reads are answered
// from memory — the channel asks on every group message — and a change is
// written through before it is acknowledged.
type Store struct {
	kv  KV
	key string // where the list is kept: ConfigKey unless built with NewStoreAt

	mu     sync.RWMutex
	loaded bool
	groups map[string]Group
}

func NewStore(kv KV) *Store { return NewStoreAt(kv, ConfigKey) }

// NewStoreAt is a per-group switch kept under another key, for a feature
// other than this one that is switched on group by group the same way.
func NewStoreAt(kv KV, configKey string) *Store {
	return &Store{kv: kv, key: configKey, groups: map[string]Group{}}
}

func key(channel, chatID string) string { return channel + "\x1f" + chatID }

func (s *Store) load(ctx context.Context) error {
	s.mu.RLock()
	done := s.loaded
	s.mu.RUnlock()
	if done {
		return nil
	}
	raw, err := s.kv.Get(ctx, s.key)
	var list []Group
	if err == nil && strings.TrimSpace(raw) != "" {
		if jErr := json.Unmarshal([]byte(raw), &list); jErr != nil {
			return jErr
		}
	}
	// A missing key is the ordinary first-run state: off everywhere.
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		for _, g := range list {
			s.groups[key(g.Channel, g.ChatID)] = g
		}
		s.loaded = true
	}
	return nil
}

// Enabled reports whether the feature is on for a chat. Any doubt — nothing
// stored, the store unreadable — is "off": speaking in a group nobody
// switched this on for is the one mistake this feature must not make.
func (s *Store) Enabled(ctx context.Context, channel, chatID string) bool {
	if s == nil || s.load(ctx) != nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.groups[key(channel, chatID)]
	return ok
}

// List returns the groups it is on for, by name.
func (s *Store) List(ctx context.Context) ([]Group, error) {
	if s == nil {
		return nil, errors.New("motivation: no store")
	}
	if err := s.load(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Group, 0, len(s.groups))
	for _, g := range s.groups {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name+out[i].ChatID < out[j].Name+out[j].ChatID })
	return out, nil
}

// Set switches the feature on or off for one chat and reports whether that
// changed anything.
func (s *Store) Set(ctx context.Context, g Group, on bool) (changed bool, err error) {
	if s == nil {
		return false, errors.New("motivation: no store")
	}
	if err := s.load(ctx); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(g.Channel, g.ChatID)
	_, was := s.groups[k]
	if was == on {
		return false, nil
	}
	next := make(map[string]Group, len(s.groups)+1)
	for kk, v := range s.groups {
		next[kk] = v
	}
	if on {
		next[k] = g
	} else {
		delete(next, k)
	}
	list := make([]Group, 0, len(next))
	for _, v := range next {
		list = append(list, v)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Channel+list[i].ChatID < list[j].Channel+list[j].ChatID })
	raw, err := json.Marshal(list)
	if err != nil {
		return false, err
	}
	if err := s.kv.Set(ctx, s.key, string(raw)); err != nil {
		return false, err
	}
	s.groups = next
	return true, nil
}

// active is the store the running gateway uses. It is set once at start-up
// and read by the channel, which sits below the code that builds the store.
var (
	activeMu sync.RWMutex
	active   *Store
)

// SetActive installs the store for this process.
func SetActive(s *Store) {
	activeMu.Lock()
	active = s
	activeMu.Unlock()
}

// Active returns the store for this process, or nil when the feature is not
// wired on this gateway.
func Active() *Store {
	activeMu.RLock()
	defer activeMu.RUnlock()
	return active
}

// On reports whether the feature is on for a chat in this process.
func On(ctx context.Context, channel, chatID string) bool {
	return Active().Enabled(ctx, channel, chatID)
}
