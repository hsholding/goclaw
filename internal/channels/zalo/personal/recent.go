package personal

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// maxRecent bounds one read of a group's history.
const maxRecent = 100

// RecentGroupMessages reads a group's last messages from Zalo, oldest first,
// through the session the channel is already running on — no second login.
//
// Contact cards come out as name and phone, exactly as a live card does, so
// a card sent before cards could be read is readable now.
func (c *Channel) RecentGroupMessages(ctx context.Context, chatID string, count int) ([]channels.RecentMessage, error) {
	api := c.API()
	if api == nil {
		return nil, fmt.Errorf("zalo_personal: not connected")
	}
	if count <= 0 || count > maxRecent {
		count = 40
	}
	raw, err := api.GetGroupChatHistory(ctx, protocol.GetGroupChatHistoryParams{GroupID: chatID, Count: &count})
	if err != nil {
		return nil, err
	}
	return c.renderHistory(ctx, raw)
}

func (c *Channel) renderHistory(ctx context.Context, raw json.RawMessage) ([]channels.RecentMessage, error) {
	var page struct {
		GroupMsgs []struct {
			Data   protocol.TMessage `json:"data"`
			IsSelf bool              `json:"isSelf"`
		} `json:"groupMsgs"`
	}
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, fmt.Errorf("zalo_personal: read group history: %w", err)
	}
	out := make([]channels.RecentMessage, 0, len(page.GroupMsgs))
	for _, gm := range page.GroupMsgs {
		m := gm.Data
		text := strings.TrimSpace(m.Content.Text())
		if text == "" {
			text = m.Content.AttachmentText()
		}
		if text == "" {
			continue
		}
		sender := m.DName
		if gm.IsSelf {
			sender = "Khởi Tâm (bot)"
		} else if c.BaseChannel != nil {
			sender = c.speakerName(ctx, m.UIDFrom, m.DName)
		}
		var at time.Time
		if ms, err := strconv.ParseInt(m.TS, 10, 64); err == nil && ms > 0 {
			at = time.UnixMilli(ms)
		}
		out = append(out, channels.RecentMessage{SenderID: m.UIDFrom, Sender: sender, At: at, Text: text})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}
