package personal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/config"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// sendersStore is a ContactStore stub that only lists a person's accounts.
type sendersStore struct {
	store.ContactStore
	byPerson map[string][]store.PersonSender
}

func (s *sendersStore) ListSendersByPerson(_ context.Context, _, personUserID string) ([]store.PersonSender, error) {
	return s.byPerson[personUserID], nil
}

func TestResolvePersonTarget(t *testing.T) {
	const botUID = "BOT-NEW"
	now := time.Now()
	ch := newTestChannel(t, config.ZaloPersonalConfig{})
	ch.sess = &protocol.Session{UID: botUID}
	ch.SetContactCollector(store.NewContactCollector(&sendersStore{byPerson: map[string][]store.PersonSender{
		// Seen from the current account and, earlier, from a previous one.
		"HS0001": {
			{SenderID: "uid-under-old-bot", Metadata: map[string]string{metaZaloViewerUID: "BOT-OLD"}, LastSeenAt: now},
			{SenderID: "uid-under-new-bot", Metadata: map[string]string{metaZaloViewerUID: botUID}, LastSeenAt: now.Add(-time.Hour)},
		},
		// Only ever seen from a previous account.
		"HS0006": {{SenderID: "stale-uid", Metadata: map[string]string{metaZaloViewerUID: "BOT-OLD"}, LastSeenAt: now}},
	}}, nil))
	ctx := store.WithTenantID(context.Background(), uuid.New())

	// A plain uid passes through untouched.
	if got, err := ch.resolvePersonTarget(ctx, "123456"); err != nil || got != "123456" {
		t.Fatalf("plain uid: got %q, %v", got, err)
	}

	// The uid under the current account wins even though the stale one was seen more recently.
	if got, err := ch.resolvePersonTarget(ctx, "person:HS0001"); err != nil || got != "uid-under-new-bot" {
		t.Fatalf("person with a current account: got %q, %v", got, err)
	}

	// A uid from a previous bot account must never be used.
	if got, err := ch.resolvePersonTarget(ctx, "person:HS0006"); err == nil || got != "" {
		t.Fatalf("stale-only person should not resolve, got %q", got)
	} else if !strings.Contains(err.Error(), "has not messaged this Zalo account yet") {
		t.Fatalf("unexpected error: %v", err)
	}

	// Unknown person, and an empty code.
	if _, err := ch.resolvePersonTarget(ctx, "person:HS9999"); err == nil || !strings.Contains(err.Error(), "no Zalo account linked") {
		t.Fatalf("unknown person: %v", err)
	}
	if _, err := ch.resolvePersonTarget(ctx, "person:"); err == nil {
		t.Fatal("empty person code should fail")
	}
}
