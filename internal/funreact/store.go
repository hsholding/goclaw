// Package funreact is a group chat's "chế độ vui": in the groups the owner
// switches it on for, the bot now and then drops a reaction on a message
// nobody addressed to it — a "Dạ 💗" on an "ok", a "𝗦𝗛𝗢𝗪" on a photo of
// lunch, a "Hông nè" on a question.
//
// It is off in every group until the owner turns it on, and it never writes
// anything: a reaction is the whole of what it does. This package decides
// WHETHER a message gets one and WHICH; the channel sends it.
package funreact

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
// store: one JSON list, so switching a group on needs no schema of its own.
const ConfigKey = "fun_reactions.groups"

// KV is the slice of the system config store this package needs.
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// Group is one chat the feature is on for.
type Group struct {
	Channel string    `json:"channel"`
	ChatID  string    `json:"chat_id"`
	Name    string    `json:"name,omitempty"`
	Level   Level     `json:"level"`
	By      string    `json:"by,omitempty"` // who switched it on
	Since   time.Time `json:"since"`
}

// Store remembers which groups the feature is on for. Reads come from memory
// — the channel asks on every unaddressed group message — and a change is
// written through before it is acknowledged.
type Store struct {
	kv KV

	mu     sync.RWMutex
	loaded bool
	groups map[string]Group
}

func NewStore(kv KV) *Store { return &Store{kv: kv, groups: map[string]Group{}} }

func key(channel, chatID string) string { return channel + "\x1f" + chatID }

func (s *Store) load(ctx context.Context) error {
	s.mu.RLock()
	done := s.loaded
	s.mu.RUnlock()
	if done {
		return nil
	}
	raw, err := s.kv.Get(ctx, ConfigKey)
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
			if !g.Level.Valid() {
				g.Level = LevelMedium
			}
			s.groups[key(g.Channel, g.ChatID)] = g
		}
		s.loaded = true
	}
	return nil
}

// Get returns the group's entry when the feature is on for it. Any doubt —
// nothing stored, the store unreadable — is "off".
func (s *Store) Get(ctx context.Context, channel, chatID string) (Group, bool) {
	if s == nil || s.load(ctx) != nil {
		return Group{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, ok := s.groups[key(channel, chatID)]
	return g, ok
}

// List returns the groups it is on for, by name.
func (s *Store) List(ctx context.Context) ([]Group, error) {
	if s == nil {
		return nil, errors.New("funreact: no store")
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

// Change is what a Set did.
type Change int

const (
	Unchanged    Change = iota // already in the asked-for state
	TurnedOn                   // was off
	LevelChanged               // was on at another level
	TurnedOff                  // was on
)

// Set switches the feature on (at g.Level) or off for one chat.
func (s *Store) Set(ctx context.Context, g Group, on bool) (Change, error) {
	if s == nil {
		return Unchanged, errors.New("funreact: no store")
	}
	if err := s.load(ctx); err != nil {
		return Unchanged, err
	}
	if on && !g.Level.Valid() {
		g.Level = LevelMedium
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := key(g.Channel, g.ChatID)
	prev, was := s.groups[k]
	var change Change
	switch {
	case on && !was:
		change = TurnedOn
	case on && prev.Level != g.Level:
		change = LevelChanged
		g.Since = prev.Since
	case !on && was:
		change = TurnedOff
	default:
		return Unchanged, nil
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
		return Unchanged, err
	}
	if err := s.kv.Set(ctx, ConfigKey, string(raw)); err != nil {
		return Unchanged, err
	}
	s.groups = next
	return change, nil
}

// The running gateway's store and settings. Set once at start-up and read by
// the channel, which sits below the code that builds them.
var (
	activeMu  sync.RWMutex
	active    *Store
	ownerFn   func(level string) bool
	tablePath string
)

// Setup installs the store for this process, the test for "this person runs
// the bot" (their tease-free reactions), and the optional file that replaces
// the built-in reaction list.
func Setup(s *Store, isOwnerLevel func(level string) bool, reactionsFile string) {
	activeMu.Lock()
	active, ownerFn, tablePath = s, isOwnerLevel, reactionsFile
	activeMu.Unlock()
}

// Active returns the store for this process, or nil when the feature is not
// wired on this gateway.
func Active() *Store {
	activeMu.RLock()
	defer activeMu.RUnlock()
	return active
}

// IsOwnerLevel reports whether a directory level belongs to whoever runs the
// bot.
func IsOwnerLevel(level string) bool {
	activeMu.RLock()
	f := ownerFn
	activeMu.RUnlock()
	return f != nil && f(level)
}

// ReactionsFile is the file that replaces the built-in list, if any.
func ReactionsFile() string {
	activeMu.RLock()
	defer activeMu.RUnlock()
	return tablePath
}
