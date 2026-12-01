package personal

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
	"github.com/nextlevelbuilder/goclaw/internal/careask"
	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Offline mode (GOCLAW_ZALO_OFFLINE=1) runs the channel without ever touching
// Zalo: no login, no listener, and everything the agent "sends" is kept in
// memory instead of going out. It exists for an evaluation copy of a bot — a
// second gateway on a snapshot of the data — where test messages are injected
// as if a given person had written them (EvalInject) and the replies are read
// back (EvalDrain). A gateway in this mode can message nobody.
//
// Never set it on a production gateway: the bot would go silent, and the
// inject endpoint lets an admin token speak as any Zalo account.
func offlineMode() bool { return os.Getenv("GOCLAW_ZALO_OFFLINE") == "1" }

type offlineState struct {
	mu     sync.Mutex
	on     bool
	outbox map[string][]string // chat ID → texts "sent" there, oldest first
}

// startOffline marks the channel running without a session.
func (c *Channel) startOffline() {
	c.offline.mu.Lock()
	c.offline.on = true
	c.offline.outbox = make(map[string][]string)
	c.offline.mu.Unlock()
	c.SetRunning(true)
	slog.Warn("zalo_personal: OFFLINE mode — not connected to Zalo, outgoing messages are kept in memory", "channel", c.Name())
}

func (c *Channel) isOffline() bool {
	c.offline.mu.Lock()
	defer c.offline.mu.Unlock()
	return c.offline.on
}

// sendOffline records an outbound message instead of sending it.
func (c *Channel) sendOffline(ctx context.Context, msg bus.OutboundMessage) error {
	chatID, err := c.resolvePersonTarget(ctx, msg.ChatID)
	if err != nil {
		return err
	}
	var parts []string
	for _, m := range msg.Media {
		parts = append(parts, "[file: "+m.URL+"] "+m.Caption)
	}
	if strings.TrimSpace(msg.Content) != "" {
		parts = append(parts, msg.Content)
	}
	if len(parts) == 0 {
		return nil
	}
	c.offline.mu.Lock()
	c.offline.outbox[chatID] = append(c.offline.outbox[chatID], strings.Join(parts, "\n"))
	c.offline.mu.Unlock()
	return nil
}

// EvalInject delivers text to the agent as if senderID had written it in the
// direct chat (kind "direct", threadID = senderID) or in group threadID (kind
// "group"; the message is treated as addressed to the bot). Offline mode only.
func (c *Channel) EvalInject(senderID, senderName, threadID, kind, chatTitle, text string) error {
	if !c.isOffline() {
		return fmt.Errorf("this zalo_personal channel is not in offline mode")
	}
	if senderID == "" || strings.TrimSpace(text) == "" {
		return fmt.Errorf("sender_id and text are required")
	}
	if senderName == "" {
		senderName = senderID
	}
	ctx := store.WithTenantID(context.Background(), c.TenantID())
	metadata := map[string]string{
		"message_id":   fmt.Sprintf("eval-%d", time.Now().UnixNano()),
		"platform":     channels.TypeZaloPersonal,
		"display_name": channels.SanitizeDisplayName(senderName),
	}
	switch kind {
	case "direct":
		threadID = senderID
		if cc := c.ContactCollector(); cc != nil {
			cc.EnsureContact(ctx, c.Type(), c.Name(), senderID, senderID, senderName, "", "direct", "user", "", "")
		}
		// A slash command takes the same path as on Zalo, so the commands can
		// be tried on the evaluation copy too.
		if c.dispatchCommand(text, senderID, threadID, metadata["message_id"], senderName, protocol.ThreadTypeUser) {
			return nil
		}
		if note, ok := careask.Route(ctx, c.Name(), threadID, senderID, false, true, text); ok {
			text += note
		}
		c.HandleAuthorizedMessage(senderID, threadID, text, nil, metadata, "direct")
	case "group":
		if threadID == "" {
			return fmt.Errorf("chat_id is required for a group message")
		}
		if cc := c.ContactCollector(); cc != nil {
			cc.EnsureContact(ctx, c.Type(), c.Name(), senderID, senderID, senderName, "", "group", "user", "", "")
		}
		metadata["group_id"] = threadID
		if chatTitle != "" {
			metadata["chat_title"] = chatTitle
		}
		if note, ok := careask.Route(ctx, c.Name(), threadID, senderID, true, true, text); ok {
			text += note
		}
		c.HandleMessage(senderID, threadID, fmt.Sprintf("[From: %s]\n%s", senderName, text), nil, metadata, "group")
	default:
		return fmt.Errorf(`kind must be "direct" or "group"`)
	}
	return nil
}

// EvalDrain returns and clears what was "sent" to chatID since the last call.
// With an empty chatID it drains every chat, each line prefixed by its chat.
func (c *Channel) EvalDrain(chatID string) []string {
	c.offline.mu.Lock()
	defer c.offline.mu.Unlock()
	if chatID != "" {
		out := c.offline.outbox[chatID]
		delete(c.offline.outbox, chatID)
		return out
	}
	var out []string
	for id, msgs := range c.offline.outbox {
		for _, m := range msgs {
			out = append(out, "["+id+"] "+m)
		}
	}
	c.offline.outbox = make(map[string][]string)
	return out
}
