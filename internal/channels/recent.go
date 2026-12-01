package channels

import (
	"context"
	"time"
)

// RecentMessage is one message read back from a chat's history on the
// platform — what was said, by whom, when — rendered the way the agent sees
// live messages (a Zalo contact card as "[Danh thiếp Zalo: name · SĐT …]").
type RecentMessage struct {
	SenderID string
	Sender   string
	At       time.Time
	Text     string
}

// RecentGroupReader is implemented by channels that can read a group's
// recent messages from the platform itself, not from what the gateway
// happened to keep. It is how numbers given before a fix, or while the bot
// was restarting, are found again.
type RecentGroupReader interface {
	RecentGroupMessages(ctx context.Context, chatID string, count int) ([]RecentMessage, error)
}
