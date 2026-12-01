package personal

import (
	"log/slog"
	"sort"
	"unicode"
	"unicode/utf16"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/channels/chatcmd"
	"github.com/nextlevelbuilder/goclaw/internal/channels/zalo/personal/protocol"
)

// dispatchCommand recognises a slash command and forwards it to the gateway
// as a command rather than as something to answer.
//
// It reports whether the message was a command. The caller stops its normal
// handling when it was: a command must not be quoted, must not pull media
// down, must not show a typing indicator, and must not join the conversation
// history the model is later shown.
//
// Recognising the command here — in code, against a fixed registry — is the
// point of the exercise. The model used to be handed "/help" like any other
// message and answered from its own imagination, listing commands that did
// not exist. Now the registry is the only source of what the bot will answer.
func (c *Channel) dispatchCommand(text, senderID, threadID, messageID, senderName string, threadType protocol.ThreadType) bool {
	name, args, ok := chatcmd.Parse(text)
	if !ok {
		return false
	}

	peerKind := "direct"
	metadata := map[string]string{
		"message_id":            messageID,
		"platform":              channels.TypeZaloPersonal,
		"display_name":          channels.SanitizeDisplayName(senderName),
		chatcmd.MetaCommand:     name,
		chatcmd.MetaCommandArgs: args,
		chatcmd.MetaCommandRaw:  text,
	}
	if threadType == protocol.ThreadTypeGroup {
		peerKind = "group"
		metadata["group_id"] = threadID
	}

	slog.Info("zalo_personal: chat command",
		"command", name, "sender", senderID, "thread", threadID, "peer_kind", peerKind)

	// The access policy has already been enforced by the caller.
	c.HandleAuthorizedMessage(senderID, threadID, text, nil, metadata, peerKind)
	return true
}

// stripLeadingMentions removes the @mentions a group message opens with, so
// "@Khởi Tâm /viec" reads as the command "/viec".
//
// Only the spans Zalo itself reports as mentions are removed, and only while
// they sit at the very start of the text (one after another, with spaces
// between). Everything else is left exactly as typed. The earlier rule —
// drop everything from "@" up to the first "/" — could not tell a display
// name from a sentence, and turned "@Khởi Tâm bot để chạy 24/7 thì chạy bằng
// gì" into the command "/7".
//
// Mention offsets are UTF-16 code units, as Zalo clients count them.
func stripLeadingMentions(text string, mentions []*protocol.TMention) string {
	if len(mentions) == 0 {
		return text
	}
	units := utf16.Encode([]rune(text))
	spans := make([]*protocol.TMention, 0, len(mentions))
	for _, m := range mentions {
		if m != nil && m.Pos >= 0 && m.Len > 0 && m.Pos+m.Len <= len(units) {
			spans = append(spans, m)
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].Pos < spans[j].Pos })

	cur := 0
	skipSpace := func() {
		for cur < len(units) && units[cur] < 0xD800 && unicode.IsSpace(rune(units[cur])) {
			cur++
		}
	}
	skipSpace()
	start := cur
	for _, m := range spans {
		if m.Pos+m.Len <= cur {
			continue // a duplicate of a span already passed
		}
		if m.Pos != cur {
			break // text that is not a mention comes first
		}
		cur = m.Pos + m.Len
		skipSpace()
	}
	if cur == start {
		return text
	}
	return string(utf16.Decode(units[cur:]))
}
