// Package leads hands out "số nóng" — fresh marketing leads — to salespeople
// in a group chat, and follows up until each one has been acted on.
//
// A leader posts the numbers in the group and asks the bot to share them out.
// A number the leader names a salesperson for goes to that person; the rest
// go round the group's rotation, one each in turn. Every number is put into
// Ant CRM and handed to its salesperson there, so the CRM is where the work
// is recorded and where the follow-up looks.
//
// Then the clock runs: ten minutes with nothing recorded on the CRM and the
// salesperson gets a private reminder; thirty minutes after that, the group
// hears about it and the leader who gave the number is tagged. Each evening
// the leaders named for the group get a report of who received what and how
// far each customer has got.
//
// The model only reads the numbers out of the chat. Whose turn it is, the
// CRM writes, the wording of the group message, the tags and the timers are
// all here, in code: an earlier version left the 8 pm report to the model,
// which promised it and then had nothing that would ever send it.
package leads

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Keys in the system config store. Plain JSON, so the feature needs no
// schema of its own.
const (
	GroupsKey = "leads.groups"
	LogKey    = "leads.log"
	// InboxKey holds distribution orders queued from outside a conversation
	// — numbers given while the feature was not running, replayed by an
	// operator. The watcher picks them up on its next pass.
	InboxKey = "leads.inbox"
)

// keepFor is how long hand-overs are remembered. The follow-up is done within
// the hour and the report covers a day; a week leaves room to look back.
const keepFor = 7 * 24 * time.Hour

// KV is the slice of the system config store this package needs. A missing
// key must come back as "" with no error.
type KV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
}

// Member is one salesperson in a group's rotation.
type Member struct {
	// UserID is the person's Ant CRM user id — what a hand-over is made to,
	// and the key that survives a change of name or nick.
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	// PausedOn takes the person out of the rotation for one day
	// (YYYY-MM-DD in Vietnam time); Paused until somebody resumes them.
	PausedOn string `json:"paused_on,omitempty"`
	Paused   bool   `json:"paused,omitempty"`
}

// Off reports whether the member sits out on the given day.
func (m Member) Off(date string) bool { return m.Paused || (m.PausedOn != "" && m.PausedOn == date) }

// Group is one chat where numbers are shared out.
type Group struct {
	Channel string   `json:"channel"`
	ChatID  string   `json:"chat_id"`
	Name    string   `json:"name,omitempty"`
	Members []Member `json:"members"`
	// Last is the CRM user id of whoever took the last number handed out by
	// rotation. The next number goes to the member after them. A number the
	// leader gave to somebody by name does not move it.
	Last string `json:"last,omitempty"`
	// ReportTo are the HS codes of the people who get the evening report.
	ReportTo  []string  `json:"report_to,omitempty"`
	UpdatedBy string    `json:"updated_by,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Member returns the member with the given CRM user id.
func (g *Group) Member(userID string) (Member, bool) {
	for _, m := range g.Members {
		if m.UserID == userID {
			return m, true
		}
	}
	return Member{}, false
}

// Assignment is one number handed to one salesperson.
type Assignment struct {
	ID        string `json:"id"`
	Channel   string `json:"channel"`
	ChatID    string `json:"chat_id"`
	GroupName string `json:"group_name,omitempty"`

	CustomerID   string `json:"customer_id"`
	CustomerName string `json:"customer_name"`
	CustomerNo   int    `json:"customer_no,omitempty"`
	Link         string `json:"link,omitempty"`
	// PhoneTail is the last three digits — enough to tell two customers
	// apart in a group message, not enough to call anybody.
	PhoneTail string `json:"phone_tail,omitempty"`

	SaleUserID string `json:"sale_user_id"`
	SaleName   string `json:"sale_name"`
	// ByCode is the HS code of the leader who gave the number. The CRM is
	// read as them during the follow-up, and they are the one tagged.
	ByCode string `json:"by_code"`
	ByName string `json:"by_name"`
	// At is when the bot handed the number over; the follow-up clock starts
	// here.
	At time.Time `json:"at"`
	// GivenAt is when the leader gave the number, when that was earlier —
	// a number replayed from before the feature ran. Messages show it.
	GivenAt *time.Time `json:"given_at,omitempty"`
	// Rotated is true when the number went by turn, false when the leader
	// named the salesperson.
	Rotated bool `json:"rotated,omitempty"`
	// StageID is the pipeline stage the customer was at when handed over.
	// Moving it is one of the ways a salesperson records progress.
	StageID string `json:"stage_id,omitempty"`

	RemindedAt  *time.Time `json:"reminded_at,omitempty"`
	EscalatedAt *time.Time `json:"escalated_at,omitempty"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
	// Closed says why the follow-up stopped early: "updated" (the
	// salesperson recorded something), "moved" (the customer went to
	// somebody else), "exited" (taken out of the CRM).
	Closed string `json:"closed,omitempty"`
}

// Given is when the leader gave the number, for messages.
func (a Assignment) Given() time.Time {
	if a.GivenAt != nil {
		return *a.GivenAt
	}
	return a.At
}

// Open reports whether the follow-up still has something to do.
func (a Assignment) Open() bool { return a.Closed == "" && a.EscalatedAt == nil }

// Store keeps the groups and the hand-overs. Every call reads the stored
// value afresh, so an order queued from outside is seen on the next pass;
// one mutex orders the read-modify-write cycles inside this process.
type Store struct {
	kv KV
	mu sync.Mutex
	// now is replaced in tests.
	now func() time.Time
}

func NewStore(kv KV) *Store { return &Store{kv: kv, now: time.Now} }

func groupKey(channel, chatID string) string { return channel + "\x1f" + chatID }

func (s *Store) readJSON(ctx context.Context, key string, v any) error {
	raw, err := s.kv.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("read %s: %w", key, err)
	}
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("read %s: %w", key, err)
	}
	return nil
}

func (s *Store) writeJSON(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := s.kv.Set(ctx, key, string(raw)); err != nil {
		return fmt.Errorf("save %s: %w", key, err)
	}
	return nil
}

func (s *Store) groups(ctx context.Context) ([]Group, error) {
	var list []Group
	err := s.readJSON(ctx, GroupsKey, &list)
	return list, err
}

// Groups lists every group set up for sharing out numbers.
func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.groups(ctx)
}

// Group returns one group, or nil when it is not set up.
func (s *Store) Group(ctx context.Context, channel, chatID string) (*Group, error) {
	list, err := s.Groups(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Channel == channel && list[i].ChatID == chatID {
			return &list[i], nil
		}
	}
	return nil, nil
}

// EditGroup changes one group under the lock. create allows a group that
// does not exist yet; fn sees a zero Group with only Channel and ChatID set.
func (s *Store) EditGroup(ctx context.Context, channel, chatID string, create bool, fn func(*Group) error) (*Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.groups(ctx)
	if err != nil {
		return nil, err
	}
	idx := -1
	for i := range list {
		if groupKey(list[i].Channel, list[i].ChatID) == groupKey(channel, chatID) {
			idx = i
		}
	}
	if idx < 0 {
		if !create {
			return nil, ErrNoGroup
		}
		list = append(list, Group{Channel: channel, ChatID: chatID})
		idx = len(list) - 1
	}
	g := list[idx]
	if err := fn(&g); err != nil {
		return nil, err
	}
	g.UpdatedAt = s.now()
	list[idx] = g
	if err := s.writeJSON(ctx, GroupsKey, list); err != nil {
		return nil, err
	}
	return &g, nil
}

// ErrNoGroup is returned for a chat that has no rotation set up.
var ErrNoGroup = fmt.Errorf("this group has no rotation set up")

func (s *Store) assignments(ctx context.Context) ([]Assignment, error) {
	var list []Assignment
	err := s.readJSON(ctx, LogKey, &list)
	return list, err
}

// Assignments lists the remembered hand-overs, oldest first.
func (s *Store) Assignments(ctx context.Context) ([]Assignment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.assignments(ctx)
}

// EditAssignments changes the hand-over log under the lock. Entries older
// than a week are dropped on the way out.
func (s *Store) EditAssignments(ctx context.Context, fn func([]Assignment) ([]Assignment, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.assignments(ctx)
	if err != nil {
		return err
	}
	list, err = fn(list)
	if err != nil {
		return err
	}
	cutoff := s.now().Add(-keepFor)
	kept := list[:0]
	for _, a := range list {
		if a.At.After(cutoff) {
			kept = append(kept, a)
		}
	}
	return s.writeJSON(ctx, LogKey, kept)
}

// Request is a distribution order queued from outside a conversation.
type Request struct {
	Channel string `json:"channel"`
	ChatID  string `json:"chat_id"`
	ByCode  string `json:"by_code"`
	ByName  string `json:"by_name"`
	Leads   []Lead `json:"leads"`
	// GivenAt is when the leader gave these numbers, if long before now.
	GivenAt *time.Time `json:"given_at,omitempty"`
	// Silent records the hand-overs without posting in the group — for
	// numbers the salespeople already have and have worked on.
	Silent bool `json:"silent,omitempty"`
	// DumpRecent, when set, hands out nothing: the group's last N messages
	// are read back from the platform into RecentKey, so an operator can
	// see numbers given before the bot could read them.
	DumpRecent int `json:"dump_recent,omitempty"`
	// BackfillProfiles, when set, hands out nothing: every customer in the
	// hand-over log gets the Zalo profile of their number filled in on the
	// CRM, where still empty.
	BackfillProfiles bool `json:"backfill_profiles,omitempty"`
}

// RecentKey is where a DumpRecent request leaves what it read. The operator
// deletes it after use: it holds customers' phone numbers.
const RecentKey = "leads.recent"

// TakeInbox returns the queued orders and empties the queue.
func (s *Store) TakeInbox(ctx context.Context) ([]Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []Request
	if err := s.readJSON(ctx, InboxKey, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	if err := s.kv.Set(ctx, InboxKey, "[]"); err != nil {
		return nil, fmt.Errorf("empty %s: %w", InboxKey, err)
	}
	return list, nil
}
